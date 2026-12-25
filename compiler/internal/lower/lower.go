// Copyright 2026 Feng Tao (Nate)
//
// SPDX-License-Identifier: Apache-2.0
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package lower lowers the checked AST and `check.Facts` into typed IR.
//
// Resolved types, name bindings, ownership transfers, and call targets are consumed
// directly from `check.Facts` without re-running semantic inference. Any unexpected
// invariant violation or unsupported construct produces a compile-time error rather
// than emitting unchecked code.
package lower

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/runtime"
)

// minInt64 guards `MinInt64 / -1` and `MinInt64 % -1`, which trap in hardware on x86-64.
const minInt64 = int64(-9223372036854775807 - 1)

// entryFn is the IR entry function symbol. User identifiers cannot contain dots.
const entryFn = "nef.main"

// releaseTopFn is the standalone IR routine that releases top-level owned static slots
// in reverse initialization order, invoked both on normal program completion and by `exit`.
const releaseTopFn = "nef.release_top"

// recordSlots is the number of 8-byte frame slots reserved for an exception-handler /
// frame-cleanup chain node (`runtime.hnd*`: landing PC, rbp, rsp, prev link, kind).
const recordSlots = 5

// Built-in runtime error codes (>= 10000; 0..9999 are reserved for user error codes),
// sourced from `internal/runtime` to avoid duplicating literals across packages.
const (
	codeUnbox    = runtime.CodeUnbox    // Type mismatch on `as` unbox
	codeRange    = runtime.CodeRange    // Value out of range for `byte` (`as byte`, `byte` `++`/`--`)
	codeOverflow = runtime.CodeOverflow // Signed 64-bit integer overflow or invalid shift count
	codeDivZero  = runtime.CodeDivZero  // Integer division or remainder by zero
	codeIndex    = runtime.CodeIndex    // Subscript or slice index out of bounds
	codeKey      = runtime.CodeNoKey    // Missing dictionary key
	codeMutate   = runtime.CodeMutate   // Collection modified during `for ... in` iteration
	codeNull     = runtime.CodeNullRef  // Null reference dereference
)

// builtinMsg maps built-in error codes emitted directly by lowered IR to their runtime
// messages (deduplicated in the static string pool and matched with `internal/runtime`).
var builtinMsg = map[int]string{
	codeUnbox:    "type mismatch on unbox",
	codeRange:    "value out of range for byte",
	codeOverflow: "integer overflow",
	codeDivZero:  "division by zero",
	codeIndex:    "index out of bounds",
	codeKey:      "key not found",
	codeMutate:   "collection modified during iteration",
	codeNull:     "null reference dereference",
}

// Runtime type tags stored in the 8-byte heap block header and compared by `is` / `as`.
// Built-in primitives and containers occupy fixed low IDs; user-defined named types
// (`class`, `struct`, `enum`) are assigned deterministically in sorted name order starting
// at `firstNamedTag`.
const (
	tagBool = iota + 1
	tagByte
	tagUnicode
	tagInt
	tagFloat
	tagStr
	tagList
	tagDict
	tagSet
	tagBytes // Must match `tagBytes` in `internal/runtime/bytes.go`.
	firstNamedTag
)

type L struct {
	p     *ir.Prog
	f     *check.Facts
	files []*ast.File
	entry string
	// pkgFacades maps `(importerFile, importPath)` keys to resolved package facade file paths.
	pkgFacades map[string]string
	// pkgRoots maps each source file path to its package root prefix (empty for project files).
	pkgRoots map[string]string
	glob     map[*ast.Decl]ir.G
	gcount   int
	// funcFile and funcGlobals record the defining file and its top-level global map for
	// every function and method so omitted default-argument expressions lower in callee scope.
	funcFile    map[string]string
	funcGlobals map[string]map[string]ir.G
	args        ir.G // Static slot holding top-level command-line `args` (`list<string>`).
	msgID       map[string]ir.S
	tags        map[string]int64
	// objKind records whether each canonical named type is a Struct, Class, or Enum.
	// tagTab is the descriptor ID of the `object` runtime type tag table (-1 until requested).
	objKind map[string]check.Kind
	tagTab  ir.D
	// topOwns records top-level static slots released in reverse initialization order by `nef.release_top`.
	topOwns []own
	// freshBack memoizes whether a function returns a uniquely owned heap allocation;
	// checkingBack breaks recursive call cycles conservatively (`false`).
	freshBack    map[string]bool
	checkingBack map[string]bool
	// json holds static slots shared by synthesized `nef.json.*` routines.
	json *jstate
	// tvFns maps a canonical target type key to the synthesized `nef.json.to_value.N` routine
	// that reads a JSON tree into that type. Reserved before emitting the body so recursive
	// class/struct shapes can call back without regenerating themselves forever.
	tvFns map[string]string
	// debug enables statement-level `ir.Dbg` checkpoints with monotonic program-wide IDs.
	debug bool
	dbgID int
}

// Run lowers a checked program into typed IR.
func Run(prog *check.Program, f *check.Facts) (*ir.Prog, error) {
	l := &L{p: &ir.Prog{Entry: entryFn, Debug: prog.Debug}, f: f, files: prog.Files, entry: prog.Entry,
		pkgFacades: prog.PkgFacades,
		pkgRoots:   prog.PkgRoots,
		glob:       map[*ast.Decl]ir.G{}, msgID: map[string]ir.S{},
		funcFile: map[string]string{}, funcGlobals: map[string]map[string]ir.G{},
		objKind: map[string]check.Kind{}, tagTab: -1, tvFns: map[string]string{},
		freshBack: map[string]bool{}, checkingBack: map[string]bool{}, debug: prog.Debug}
	l.buildTags()
	order, err := l.execOrder()
	if err != nil {
		return nil, err
	}
	// Assign static slots in topological initialization order (imported files before entry).
	for _, file := range order {
		for _, s := range file.Stmts {
			if d, ok := s.(*ast.Decl); ok {
				l.glob[d] = ir.G(l.gcount)
				l.gcount++
			}
		}
	}
	// Reserve the implicit entry-file `args` static slot after all user top-level declarations.
	l.args = ir.G(l.gcount)
	l.gcount++
	// Synthesize `nef.print` and `nef.json.*` upfront, and pre-declare `nef.destroy` and
	// `nef.release_top` so user code can reference them before all descriptors and top-level
	// owners are collected. `buildDestroy` runs once lowering finishes so only descriptor kinds
	// actually present in the program pull in OS-handle or JSON teardown routines.
	buildPrint(l)
	l.p.Func(destroyFn)
	ensureJSON(l)
	l.p.Func(releaseTopFn)

	var errs []Error
	// Pre-register defining files and top-level global maps for all non-generic functions,
	// methods, generic class method instances, and generic callable instances before lowering
	// any function body so default arguments always resolve against the callee's file scope.
	for _, file := range l.files {
		g := l.fileGlobals(file)
		for _, d := range file.Defs {
			switch x := d.(type) {
			case *ast.Func:
				if len(x.TypeParams) > 0 {
					continue
				}
				l.funcFile[l.symKey(file, x.NameText)] = file.Path
				l.funcGlobals[l.symKey(file, x.NameText)] = g
			case *ast.Object:
				if len(x.TypeParams) > 0 {
					continue
				}
				owner := l.symKey(file, x.NameText)
				for _, m := range x.Methods {
					l.funcFile[owner+"."+m.NameText] = file.Path
					l.funcGlobals[owner+"."+m.NameText] = g
				}
			}
		}
	}
	// Register instantiated generic class methods in sorted name order for deterministic output.
	for _, name := range l.instanceNames() {
		inst := l.f.Instances[name]
		g := l.fileGlobals(inst.File)
		for _, m := range inst.Methods {
			l.funcFile[name+"."+m.NameText] = inst.File.Path
			l.funcGlobals[name+"."+m.NameText] = g
		}
	}
	// Register instantiated generic functions and generic methods (`twice<int>`, `Cell<int>.take<int>`).
	for _, name := range l.instFuncNames() {
		inst := l.f.InstFuncs[name]
		l.funcFile[name] = inst.File.Path
		l.funcGlobals[name] = l.fileGlobals(inst.File)
	}
	for _, file := range l.files {
		g := l.fileGlobals(file)
		for _, d := range file.Defs {
			switch x := d.(type) {
			case *ast.Func:
				if len(x.TypeParams) > 0 {
					continue // Uninstantiated generic templates are not lowered directly.
				}
				if err := l.function(file, "", x, g); err != nil {
					errs = addLowerError(errs, err, file.Path, x.NameText)
				}
			case *ast.Object:
				if len(x.TypeParams) > 0 {
					continue // Lowered per concrete instance below.
				}
				for _, m := range x.Methods {
					if err := l.function(file, l.symKey(file, x.NameText), m, g); err != nil {
						errs = addLowerError(errs, err, file.Path, m.NameText)
					}
				}
			}
		}
	}
	// Lower method bodies for each monomorphized generic class instance (`Box<int>`, `Box<string>`).
	for _, name := range l.instanceNames() {
		inst := l.f.Instances[name]
		g := l.fileGlobals(inst.File)
		for _, m := range inst.Methods {
			if err := l.function(inst.File, name, m, g); err != nil {
				errs = addLowerError(errs, err, inst.File.Path, m.NameText)
			}
		}
	}
	// Lower monomorphized generic functions and generic methods.
	for _, name := range l.instFuncNames() {
		inst := l.f.InstFuncs[name]
		if err := l.function(inst.File, inst.Owner, inst.Fn, l.fileGlobals(inst.File)); err != nil {
			errs = addLowerError(errs, err, inst.File.Path, inst.Fn.NameText)
		}
	}
	// Lower each file's top-level statements into `nef.top.<path>` and invoke them in order from `nef.main`.
	main := l.p.Func(entryFn)
	c := &fc{l: l, name: entryFn, f: main}
	c.open()
	// Initialize Winsock once before running any top-level code (cleaned up inside `@exit`).
	main.Emit(&ir.Call{Fn: "@winsock_start", FT: []ir.T{}})
	// Install the root uncaught-exception handler so uncaught throws print the diagnostic
	// and stack trace, run `nef.release_top` once, and terminate cleanly.
	uncaught := main.Fresh()
	main.Emit(&ir.PushHandler{Catch: uncaught, Default: true})
	for _, file := range order {
		top := "nef.top." + file.Path
		tf := l.p.Func(top)
		tc := &fc{l: l, f: tf, name: top, glob: l.fileGlobals(file), filePath: file.Path}
		tc.open()
		if file.Path == l.entry {
			// Populate entry-file `args` (`list<string>`) from the OS command line and register it
			// first in `topOwns` so reverse teardown releases it last.
			h := tf.Temp()
			tf.Emit(&ir.Call{D: h, HasD: true, Fn: "@args", FT: []ir.T{}, RT: ir.TInt})
			tf.Emit(&ir.Mov{D: l.args, S: h, T: ir.TInt})
			argsDesc, err := l.descOf(check.Type{Kind: check.List, Name: "list",
				Args: []check.Type{{Kind: check.Str, Name: "string"}}})
			if err == nil {
				l.topOwns = append(l.topOwns, own{slot: l.args, desc: argsDesc})
			}
		}
		for _, s := range file.Stmts {
			if err := tc.stmt(s); err != nil {
				errs = addLowerError(errs, err, file.Path, "top-level statement")
			}
		}
		tc.endFrame()
		main.Emit(&ir.Call{Fn: top, FT: []ir.T{}})
	}
	// Emit `nef.release_top`: release all owned top-level static slots in reverse initialization order.
	// `@release_begin` sets the per-thread reentrancy flag so a throw during top-level teardown
	// will not re-enter `nef.release_top`.
	release := l.p.Func(releaseTopFn)
	release.Emit(&ir.Call{Fn: "@release_begin", FT: []ir.T{}})
	(&fc{l: l, f: release, name: releaseTopFn}).destroyAll(l.topOwns)
	release.Emit(&ir.Ret{})
	buildDestroy(l)
	// Normal completion: pop the root exception handler, run top-level teardown, and exit 0.
	main.Emit(&ir.PopHandler{})
	main.Emit(&ir.Call{Fn: releaseTopFn, FT: []ir.T{}})
	c.close()
	main.Emit(&ir.Call{Fn: "@exit", Args: []ir.Val{ir.K(0)}, FT: []ir.T{ir.TInt}})
	main.Emit(&ir.Ret{})
	// Root uncaught-exception landing pad: save error code and message before outgoing calls,
	// print the uncaught diagnostic and call stack, run `nef.release_top` unless already active,
	// and exit the main thread with status 1 via `@thread_exit`.
	main.Emit(&ir.Lbl{At: uncaught})
	errCode := main.Temp()
	errMsg := main.Temp()
	main.Emit(&ir.Catch{D: errCode, E: errMsg})
	main.Emit(&ir.Call{Fn: "@put_errline", Args: []ir.Val{errCode, errMsg},
		FT: []ir.T{ir.TInt}})
	main.Emit(&ir.Call{Fn: "@trace_print", FT: []ir.T{}})
	busy := main.Temp()
	releaseNow := main.Fresh()
	skipRelease := main.Fresh()
	main.Emit(&ir.Call{D: busy, HasD: true, Fn: "@release_begin", FT: []ir.T{}, RT: ir.TInt})
	main.Emit(&ir.Jz{V: busy, To: releaseNow})
	main.Emit(&ir.Jump{To: skipRelease})
	main.Emit(&ir.Lbl{At: releaseNow})
	main.Emit(&ir.Call{Fn: releaseTopFn, FT: []ir.T{}})
	main.Emit(&ir.Lbl{At: skipRelease})
	main.Emit(&ir.Call{Fn: "@thread_exit", Args: []ir.Val{ir.K(1), errCode},
		FT: []ir.T{ir.TInt, ir.TInt}})
	main.Emit(&ir.Ret{})

	// Populate the `object` runtime type tag table once all reachable descriptors are known.
	if err := l.fillTagTable(); err != nil {
		return nil, err
	}

	l.p.Globals = l.gcount // Includes hidden compiler static slots allocated during lowering.

	if len(errs) > 0 {
		return nil, Errors(sortErrors(dedupeErrors(errs)))
	}
	return l.p, nil
}

// symKey returns the package-qualified canonical symbol key for `name` declared in `file`.
func (l *L) symKey(file *ast.File, name string) string {
	return check.QualKey(l.pkgRoots[file.Path], name)
}

// buildTags assigns deterministic runtime type tags to all named structs, classes,
// enums, generic instances, and built-in structs (`Calendar`, `Response`).
func (l *L) buildTags() {
	var names []string
	seen := map[string]bool{}
	for _, file := range l.files {
		for _, d := range file.Defs {
			var n string
			switch x := d.(type) {
			case *ast.Object:
				n = l.symKey(file, x.NameText)
				l.objKind[n] = check.Struct
				if x.Kind == "class" {
					l.objKind[n] = check.Class
				}
			case *ast.Enum:
				if len(x.TypeParams) > 0 {
					continue
				}
				n = l.symKey(file, x.NameText)
				if _, isTagged := l.f.TaggedEnums[n]; isTagged {
					l.objKind[n] = check.TaggedEnum
				} else {
					l.objKind[n] = check.Enum
				}
			}
			if n != "" && !seen[n] {
				seen[n] = true
				names = append(names, n)
			}
		}
	}
	// Include monomorphized generic instances from `Facts.Instances`.
	for n, inst := range l.f.Instances {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
		l.objKind[n] = inst.Kind
	}
	// Include all tagged data enums (including monomorphized generic enums such as Option<int>).
	for n := range l.f.TaggedEnums {
		if !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
		l.objKind[n] = check.TaggedEnum
	}
	// Register built-in struct types (`Calendar`, `Response`, `ProcessResult`) for boxing, printing, and destruction.
	if !seen["Calendar"] {
		seen["Calendar"] = true
		names = append(names, "Calendar")
		l.objKind["Calendar"] = check.Struct
	}
	if !seen["Response"] {
		seen["Response"] = true
		names = append(names, "Response")
		l.objKind["Response"] = check.Struct
	}
	if !seen["ProcessResult"] {
		seen["ProcessResult"] = true
		names = append(names, "ProcessResult")
		l.objKind["ProcessResult"] = check.Struct
	}
	sort.Strings(names)
	l.tags = map[string]int64{}
	for i, n := range names {
		l.tags[n] = firstNamedTag + int64(i)
	}
}

// instanceNames returns canonical generic type instance names in sorted order.
func (l *L) instanceNames() []string {
	out := make([]string, 0, len(l.f.Instances))
	for n := range l.f.Instances {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// instFuncNames returns canonical generic function and method instance names in sorted order.
func (l *L) instFuncNames() []string {
	out := make([]string, 0, len(l.f.InstFuncs))
	for n := range l.f.InstFuncs {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// tagOf returns the runtime type tag stored in heap block headers for `t`.
func (l *L) tagOf(t check.Type) (int64, bool) {
	switch t.Kind {
	case check.Bool:
		return tagBool, true
	case check.Byte:
		return tagByte, true
	case check.Unicode:
		return tagUnicode, true
	case check.Int:
		return tagInt, true
	case check.Float:
		return tagFloat, true
	case check.Str:
		return tagStr, true
	}
	n, ok := l.tags[t.Name]
	return n, ok
}

// fieldOff looks up the byte offset of `field` in the flattened layout for `typeName`.
func (l *L) fieldOff(typeName, field string) (int64, bool) {
	for _, fi := range l.f.Fields[typeName] {
		if fi.Name == field {
			return fi.Off, true
		}
	}
	return 0, false
}

// narrow returns the explicit Load/Store byte width for narrow fields (1 for `boolean`/`byte`,
// 4 for `unicode`, 0 for full 8-byte slots).
func (l *L) narrow(t check.Type) int {
	switch l.f.Sizeof(t) {
	case 1, 4:
		return l.f.Sizeof(t)
	}
	return 0
}

// mapLit lowers a `dict` literal `{"a": 1, "b": 2}`, evaluating key-value pairs in
// source order before allocating the hash table and inserting entries via `@map_put`.
func (c *fc) mapLit(x *ast.MapLit, t check.Type) (ir.Val, check.Type, error) {
	outer, from := c.openWindow()
	type pair struct {
		k, v   ir.Val
		kt, vt check.Type
	}
	pairs := make([]pair, 0, len(x.Pairs))
	for _, p := range x.Pairs {
		k, kt, err := c.expr(p.Key)
		if err != nil {
			return nil, t, err
		}
		v, vt, err := c.expr(p.Value)
		if err != nil {
			return nil, t, err
		}
		// Copy non-fresh struct values so each container slot owns an independent block.
		v, err = c.cellValue(v, vt, p.Value)
		if err != nil {
			return nil, t, err
		}
		c.shareText(k, p.Key, kt)
		c.shareText(v, p.Value, vt)
		pairs = append(pairs, pair{k: k, v: v, kt: kt, vt: vt})
	}
	d, err := c.newMap(int64(len(pairs)), t, tagDict)
	if err != nil {
		return nil, t, err
	}
	keeps := make([]ir.Val, 0, len(pairs)*2)
	for _, p := range pairs {
		c.f.Emit(&ir.Call{Fn: "@map_put",
			Args: []ir.Val{d, c.bitsOf(p.k, p.kt), c.bitsOf(p.v, p.vt)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt}})
		keeps = append(keeps, p.k, p.v)
	}
	c.closeWindow(outer, from, keeps...)
	return d, t, nil
}

// setLit lowers a `hashset` literal `{1, 2, 3}` using the shared hash-table layout with zeroed value slots.
func (c *fc) setLit(x *ast.SetLit, t check.Type) (ir.Val, check.Type, error) {
	outer, from := c.openWindow()
	vals := make([]ir.Val, 0, len(x.Items))
	ets := make([]check.Type, 0, len(x.Items))
	for _, it := range x.Items {
		v, vt, err := c.expr(it)
		if err != nil {
			return nil, t, err
		}
		c.shareText(v, it, vt)
		vals = append(vals, v)
		ets = append(ets, vt)
	}
	d, err := c.newMap(int64(len(vals)), t, tagSet)
	if err != nil {
		return nil, t, err
	}
	for i, v := range vals {
		c.f.Emit(&ir.Call{Fn: "@map_put",
			Args: []ir.Val{d, c.bitsOf(v, ets[i]), ir.K(0)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt}})
	}
	c.closeWindow(outer, from, vals...)
	return d, t, nil
}

// newMap allocates a `dict` or `hashset` hash table pre-sized for `n` entries and
// configured with its key equality/hash mode (`cMode`).
func (c *fc) newMap(n int64, t check.Type, tag int64) (ir.Val, error) {
	mode := c.keyMode(t)
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@map_new",
		Args: []ir.Val{ir.K(n), ir.K(tag), ir.K(mode)},
		FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
	return d, nil
}

// cellOf returns the memory address of element/value slot `at` inside `base`,
// enforcing bounds checks (error 10031) and missing-key checks (error 10032).
func (c *fc) cellOf(base ir.Val, bt check.Type, at ir.Val) (ir.Val, error) {
	switch bt.Kind {
	case check.List:
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@list_at",
			Args: []ir.Val{base, at}, FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, nil
	case check.Bytes:
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@bytes_at",
			Args: []ir.Val{base, at}, FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, nil
	case check.Dict:
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@map_at",
			Args: []ir.Val{base, at}, FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, nil
	}
	return nil, fmt.Errorf("unsupported subscript on %s in backend", bt)
}

// keyMode returns 1 when hash-table keys compare by string content (`string`), or 0
// when keys compare by raw 64-bit value/identity.
func (c *fc) keyMode(bt check.Type) int64 {
	if len(bt.Args) > 0 && bt.Args[0].Kind == check.Str {
		return 1
	}
	return 0
}

// indexRead lowers subscript expression `a[i]`. Reference-typed container reads borrow
// the element without clearing the slot; struct elements copy a fresh value block.
func (c *fc) indexRead(x *ast.Index, t check.Type) (ir.Val, check.Type, error) {
	base, bt, err := c.expr(x.What)
	if err != nil {
		return nil, t, err
	}
	at, _, err := c.expr(x.At)
	if err != nil {
		return nil, t, err
	}
	c.markPos(x.Where())
	c.guardNotNull(base)
	if bt.Kind == check.Str {
		// UTF-8 strings index by code point via `@str_at`, returning a `unicode` value directly.
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@str_at",
			Args: []ir.Val{base, at}, FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	}
	if bt.Kind == check.Json {
		// JSON indexing dispatches to `nef.json.at` (string key) or `nef.json.item` (integer index),
		// returning a null handle rather than throwing when the key or index is absent.
		ensureJSON(c.l)
		fn := fnJSONAt
		if kt, ok := c.l.f.Types[x.At]; ok && kt.Kind == check.Int {
			fn = fnJSONItem
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: []ir.Val{base, at},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	}
	cell, err := c.cellOf(base, bt, at)
	if err != nil {
		return nil, t, err
	}
	return c.readCell(cell, bt, t)
}

// cellWidth returns the explicit Load/Store byte width for container elements:
// 1 byte for `bytes`, or 0 (default 8-byte slot width) for `list`, `dict`, and `hashset`.
func cellWidth(bt check.Type) int {
	if bt.Kind == check.Bytes {
		return 1
	}
	return 0
}

// readCell loads a value from container slot `cell` (shared by `a[i]`, `first`, `last`,
// `dict.get`, and `dict.take`). Struct elements are deep-copied so the container retains
// its own block; reference elements remain owned by the container unless explicitly detached.
func (c *fc) readCell(cell ir.Val, bt check.Type, t check.Type) (ir.Val, check.Type, error) {
	d := c.f.Temp()
	c.f.Emit(&ir.Load{D: d, Base: cell, Off: 0, T: c.rt(t), Size: cellWidth(bt)})
	if t.Kind == check.Struct {
		cp, err := c.copyVal(d, t)
		c.noteBorrowed(cp, t)
		return cp, t, err
	}
	return d, t, nil
}

// noteBorrowed registers an unnamed temporary heap allocation in `c.temps` while a
// temporary-lifetime window is active (`c.borrow > 0`) so the enclosing expression,
// statement, or read-only-borrow call releases it at the window boundary.
func (c *fc) noteBorrowed(v ir.Val, t check.Type) {
	if c.borrow == 0 || !reclaimable(t) {
		return
	}
	if _, isSlot := v.(ir.L); !isSlot {
		return
	}
	d, err := c.l.descOf(t)
	if err != nil {
		return
	}
	c.temps = append(c.temps, own{slot: v, desc: d, direct: t.Kind == check.Str, closer: closerOf(t)})
}

// noteFreshValue registers a freshly allocated expression result in `c.temps` when the
// innermost active window belongs to a read-only-borrow call or binary operator
// (`c.stdWin == c.borrow`), reclaiming unnamed temporaries such as `length(s.trim())`
// or `console.print(["a", "b"])` immediately after the borrow completes:
//
//   - Only calls, `new`, and container/struct literals qualify (`binary` registers `"+"` strings directly).
//   - OS/runtime handles are excluded because scope-exit handle closing is bound to lexical variables.
//   - Borrow-read calls (`first`, `last`, `dict.get`, `json.at`, `json.item`) are excluded via `c.fresh`.
//   - Derived container operations (`slice`, `to_set`, `keys`, `values`, set operations) copy
//     elements/strings independently and are safely reclaimed when unconsumed.
func (c *fc) noteFreshValue(e ast.Expr, v ir.Val, t check.Type) {
	if v == nil || c.borrow == 0 || c.stdWin != c.borrow || !reclaimable(t) || isHandle(t) {
		return
	}
	switch x := e.(type) {
	case *ast.Call:
		ref, ok := c.l.f.Calls[x]
		if !ok {
			return
		}
		switch ref.Kind {
		case check.CallStd, check.CallUser:
		default:
			return
		}
	case *ast.New, *ast.ListLit, *ast.MapLit, *ast.SetLit, *ast.StructLit:
	default:
		return
	}
	if !c.fresh(e, t) {
		return
	}
	c.noteBorrowed(v, t)
}

// freeTemps releases all temporaries recorded in `c.temps[n:]` in reverse order.
func (c *fc) freeTemps(n int) {
	for i := len(c.temps) - 1; i >= n; i-- {
		c.releaseOne(c.temps[i])
	}
	c.temps = c.temps[:n]
}

// openWindow and closeWindow bracket a temporary-lifetime scope: intermediate unnamed
// allocations produced inside the window are released in reverse order on `closeWindow`,
// except any slots explicitly listed in `keep` whose ownership transferred elsewhere.
func (c *fc) openWindow() (int, int) {
	outer, from := c.borrow, len(c.temps)
	c.borrow++
	return outer, from
}

func (c *fc) closeWindow(outer, from int, keep ...ir.Val) {
	c.borrow = outer
	for i := len(c.temps) - 1; i >= from; i-- {
		if keptSlot(c.temps[i].slot, keep) {
			continue
		}
		c.releaseOne(c.temps[i])
	}
	c.temps = c.temps[:from]
}

// keptSlot reports whether `slot` appears in `keep`. Each temporary allocates a distinct `ir.L` ID.
func keptSlot(slot ir.Val, keep []ir.Val) bool {
	for _, v := range keep {
		if v == slot {
			return true
		}
	}
	return false
}

// structLit lowers `P { x: 1, y: 2.0 }`, allocating a heap block for the struct
// and storing each field at its resolved byte offset.
func (c *fc) structLit(x *ast.StructLit, t check.Type) (ir.Val, check.Type, error) {
	defer c.noBorrow()() // Field initializers transfer into struct fields.
	tag, ok := c.l.tagOf(t)
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@alloc",
		Args: []ir.Val{ir.K(c.l.f.BlockSize(t)), ir.K(tag)},
		FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	for _, f := range x.Fields {
		v, vt, err := c.expr(f.Value)
		if err != nil {
			return nil, t, err
		}
		off, err := c.fieldOffset(t.Name, f.NameText)
		if err != nil {
			return nil, t, err
		}
		c.shareText(v, f.Value, vt)
		c.f.Emit(&ir.Store{Base: d, Off: int(off), S: v, T: c.rt(vt), Size: c.l.narrow(vt)})
	}
	return d, t, nil
}

// copyVal performs deep value copying when copying a `struct` across variables,
// arguments, returns, fields, or container slots; scalar types already reside by
// value in 64-bit slots and require no heap allocation. Nested `struct` fields are
// copied recursively, rejecting cyclic struct layouts if encountered.
func (c *fc) copyVal(v ir.Val, t check.Type) (ir.Val, error) {
	return c.copyValAt(v, t, nil)
}

func (c *fc) copyValAt(v ir.Val, t check.Type, onPath []string) (ir.Val, error) {
	if t.Kind != check.Struct {
		return v, nil
	}
	for _, seen := range onPath {
		if seen == t.Name {
			return nil, fmt.Errorf("cyclic struct fields in %s cannot be copied by value", check.BareName(t.Name))
		}
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@copy_block",
		Args: []ir.Val{v, ir.K(c.l.f.BlockSize(t))},
		FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	path := append(append([]string{}, onPath...), t.Name)
	for _, fi := range c.l.f.Fields[t.Name] {
		if fi.Typ.Kind != check.Struct {
			if fi.Typ.Kind == check.Str {
				// The byte-wise block copy duplicates the string handle. The new
				// struct owns one reference of its own, matched when nef.destroy
				// walks this block; without it the original and the copy would
				// each release the same single reference.
				s := c.f.Temp()
				c.f.Emit(&ir.Load{D: s, Base: d, Off: int(fi.Off), T: ir.TInt})
				c.f.Emit(&ir.Call{Fn: "@str_retain", Args: []ir.Val{s}, FT: []ir.T{ir.TInt}})
			}
			continue
		}
		inner := c.f.Temp()
		c.f.Emit(&ir.Load{D: inner, Base: v, Off: int(fi.Off), T: ir.TInt, Size: c.l.narrow(fi.Typ)})
		cp, err := c.copyValAt(inner, fi.Typ, path)
		if err != nil {
			return nil, err
		}
		c.f.Emit(&ir.Store{Base: d, Off: int(fi.Off), S: cp, T: ir.TInt, Size: c.l.narrow(fi.Typ)})
	}
	return d, nil
}

// cellValue prepares a value for storage in a container slot or `new` field:
// freshly constructed `struct` values move directly without redundant block copying,
// whereas named variables and class fields copy an independent `struct` block.
func (c *fc) cellValue(v ir.Val, t check.Type, src ast.Expr) (ir.Val, error) {
	if t.Kind == check.Struct && c.fresh(src, t) {
		return v, nil
	}
	return c.copyVal(v, t)
}

// placeOf evaluates the receiver of an in-place mutation (`x.f = v`), returning the
// stored `struct` block handle directly for subscript receivers (`sizes[0].h = 77`)
// rather than copying a temporary block whose mutation would be discarded.
func (c *fc) placeOf(e ast.Expr) (ir.Val, check.Type, error) {
	ix, ok := e.(*ast.Index)
	if !ok {
		return c.expr(e)
	}
	base, bt, err := c.expr(ix.What)
	if err != nil {
		return nil, bt, err
	}
	at, _, err := c.expr(ix.At)
	if err != nil {
		return nil, bt, err
	}
	c.guardNotNull(base)
	cell, err := c.cellOf(base, bt, at)
	if err != nil {
		return nil, bt, err
	}
	// Use the resolved type of `ix` (for `dict<K, V>`, `bt.Args[0]` is `K`, whereas `Types[ix]` is `V`).
	elem, ok := c.l.f.Types[ix]
	if !ok {
		if len(bt.Args) > 0 {
			elem = bt.Args[0]
		}
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Load{D: d, Base: cell, Off: 0, T: c.rt(elem)})
	if elem.Kind != check.Struct {
		if !elem.ByValue() {
			c.f.Emit(&ir.Store{Base: cell, Off: 0, S: ir.K(0), T: ir.TInt})
		}
		return d, elem, nil
	}
	return d, elem, nil
}

// listLit lowers `[a, b, c]`, evaluating all element expressions in source order
// before allocating the `list` so mid-expression throws never leak a partially built list.
func (c *fc) listLit(x *ast.ListLit, t check.Type) (ir.Val, check.Type, error) {
	outer, from := c.openWindow()
	vals := make([]ir.Val, len(x.Items))
	for i, it := range x.Items {
		v, vt, err := c.expr(it)
		if err != nil {
			return nil, t, err
		}
		v, err = c.cellValue(v, vt, it)
		if err != nil {
			return nil, t, err
		}
		c.shareText(v, it, vt)
		vals[i] = v
	}
	elem := check.Type{}
	if len(t.Args) > 0 {
		elem = t.Args[0]
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@list_new",
		Args: []ir.Val{ir.K(int64(len(vals))), ir.K(tagList)},
		FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	for i, v := range vals {
		cell, err := c.cellOf(d, t, ir.K(int64(i)))
		if err != nil {
			return nil, t, err
		}
		c.f.Emit(&ir.Store{Base: cell, Off: 0, S: v, T: c.rt(elem)})
	}
	c.closeWindow(outer, from, vals...)
	return d, t, nil
}

// containerAction reports whether `name` is a built-in container, byte-buffer, or
// handle method lowered via `stdContainer`.
func containerAction(name string) bool {
	switch name {
	case "length", "list.add", "list.remove", "list.sort", "list.sort_by", "list.index_of", "list.contains",
		"list.first", "list.last", "list.clear",
		"list.reverse", "list.add_all", "list.to_set", "list.slice", "list.insert_at", "list.remove_at",
		"dict.set", "dict.remove", "dict.contains", "dict.keys", "dict.values", "dict.get", "dict.take", "dict.clear",
		"hashset.add", "hashset.remove", "hashset.contains", "hashset.clear",
		"hashset.union", "hashset.intersect", "hashset.difference",
		"bytes.slice", "bytes.to_base64",
		"socket.send", "socket.send_all", "socket.recv_into", "socket.peer_address",
		"socket.close", "listener.accept", "listener.close",
		"process.wait", "process.close",
		"httpstream.read", "httpstream.header", "httpstream.header_all", "httpstream.close",
		"filereader.read_line", "filereader.close",
		"response.header", "response.header_all",
		"thread.wait", "thread.number":
		return true
	}
	return false
}

// stdBorrowsArgs reports whether standard-library target `name` borrows all arguments
// read-only without retaining ownership in a container slot. Container mutators/queries
// manage their own argument windows inside `stdContainer` / `mapAction`; `dict.get`
// borrows its key and releases an unused default value directly.
func stdBorrowsArgs(name string) bool {
	switch name {
	case "list.add", "list.remove", "dict.set", "dict.remove", "dict.contains", "dict.take", "dict.clear",
		"hashset.add", "hashset.remove", "hashset.contains", "hashset.clear",
		"list.sort", "list.index_of", "list.contains", "dict.keys", "dict.values",
		"list.first", "list.last", "list.clear",
		"list.reverse", "list.add_all", "list.to_set", "list.slice", "list.insert_at", "list.remove_at",
		"hashset.union", "hashset.intersect", "hashset.difference",
		"bytes.slice":
		return false
	}
	return true
}

// noBorrow temporarily suspends `c.borrow` while lowering expressions whose result
// transfers ownership into a destination slot, returning a restore closure.
func (c *fc) noBorrow() func() {
	saved := c.borrow
	c.borrow = 0
	return func() { c.borrow = saved }
}

// stdContainer lowers built-in `length(...)` and method calls on containers, `bytes`,
// and OS/runtime handles.
func (c *fc) stdContainer(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	if ref.Std == "length" {
		v, vt, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(v)
		off := runtime.CellLen
		switch vt.Kind {
		case check.List, check.Dict, check.Set:
		case check.Str:
			// `length` on `string` returns the Unicode code-point count rather than UTF-8 byte length.
			off = runtime.StrCount
		case check.Bytes:
			off = runtime.BytesLen
		case check.Json:
			ensureJSON(c.l)
			d := c.f.Temp()
			c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fnJSONCount, Args: []ir.Val{v},
				FT: []ir.T{ir.TInt}, RT: ir.TInt})
			return d, t, nil
		default:
			return nil, t, fmt.Errorf("internal compiler error: unsupported type %s for length", vt)
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Load{D: d, Base: v, Off: off, T: ir.TInt})
		return d, t, nil
	}

	m, ok := x.Callee.(*ast.Member)
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: expected member call syntax for %s", ref.Std)
	}
	recv, rt, err := c.expr(m.What)
	if err != nil {
		return nil, t, err
	}
	c.guardNotNull(recv)
	switch ref.Std {
	case "dict.set", "dict.remove", "dict.contains",
		"hashset.add", "hashset.remove", "hashset.contains":
		return c.mapAction(x, ref, t)
	}
	switch ref.Std {
	case "list.add":
		// B4: source slot is already zeroed by `*ast.Take`; guard exclusive handle in c.held
		// across @list_add so OOM releases it once, then zero guard once stored in list.
		addOuter, addFrom := c.openWindow()
		v, vt, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		v, err = c.cellValue(v, vt, x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.shareText(v, x.Args[0], vt)
		guard, guarded := c.pushTakeGuard(v, vt)
		c.closeWindow(addOuter, addFrom, v, guard)
		c.f.Emit(&ir.Call{Fn: "@list_add", Args: []ir.Val{recv, c.bitsOf(guard, vt)},
			FT: []ir.T{ir.TInt, ir.TInt}})
		if guarded {
			c.f.Emit(&ir.Mov{D: guard, S: ir.K(0), T: ir.TInt})
		}
		return nil, t, nil
	case "list.sort":
		// Sort comparison mode: 0 = signed 64-bit int, 1 = string content, 2 = float64.
		mode := int64(0)
		if len(rt.Args) > 0 {
			switch rt.Args[0].Kind {
			case check.Str:
				mode = 1
			case check.Float:
				mode = 2
			}
		}
		c.f.Emit(&ir.Call{Fn: "@list_sort", Args: []ir.Val{recv, ir.K(mode)},
			FT: []ir.T{ir.TInt, ir.TInt}})
		return nil, t, nil
	case "list.sort_by":
		// Borrow comparator function value; pass `way = 1` when elements are `float` (passed in XMM registers).
		fn, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(fn)
		way := int64(0)
		if len(rt.Args) > 0 && rt.Args[0].Kind == check.Float {
			way = 1
		}
		c.f.Emit(&ir.Call{Fn: "@list_sort_by", Args: []ir.Val{recv, fn, ir.K(way)},
			FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}})
		return nil, t, nil
	case "list.index_of", "list.contains":
		cOuter, cFrom := c.openWindow()
		v, vt, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		same := int64(0)
		if len(rt.Args) > 0 && rt.Args[0].Kind == check.Str {
			same = 1 // Compare `string` elements by content, all others by 64-bit bits.
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@list_index_of",
			Args: []ir.Val{recv, c.bitsOf(v, vt), ir.K(same)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		c.closeWindow(cOuter, cFrom)
		if ref.Std == "list.contains" {
			has := c.f.Temp()
			c.f.Emit(&ir.Cmp{Op: ">=", D: has, A: d, B: ir.K(0), T: ir.TInt})
			return has, t, nil
		}
		return d, t, nil
	case "dict.keys", "dict.values":
		which := check.Type{}
		side := int64(0)
		if ref.Std == "dict.values" {
			side = 1
			if len(rt.Args) > 1 {
				which = rt.Args[1]
			}
		} else if len(rt.Args) > 0 {
			which = rt.Args[0]
		}
		way := int64(0)
		if which.Kind == check.Str {
			way = 1 // Copy string entries so the new list owns independent string blocks.
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@dict_entries",
			Args: []ir.Val{recv, ir.K(side), ir.K(way), ir.K(tagList)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "list.first", "list.last":
		// Reuse subscript bounds checking (`last` on an empty list computes index -1 -> error 10031).
		at := c.f.Temp()
		if ref.Std == "list.first" {
			c.f.Emit(&ir.Mov{D: at, S: ir.K(0), T: ir.TInt})
		} else {
			c.f.Emit(&ir.Load{D: at, Base: recv, Off: runtime.CellLen, T: ir.TInt})
			c.f.Emit(&ir.Bin{Op: "-", D: at, A: at, B: ir.K(1), T: ir.TInt})
		}
		cell, err := c.cellOf(recv, rt, at)
		if err != nil {
			return nil, t, err
		}
		return c.readCell(cell, rt, t)
	case "list.clear":
		var elem check.Type
		if len(rt.Args) > 0 {
			elem = rt.Args[0]
		}
		if !reclaimable(elem) {
			// Scalar elements require no destruction: reset length and bump the mutation version counter.
			c.f.Emit(&ir.Store{Base: recv, Off: runtime.CellLen, S: ir.K(0), T: ir.TInt})
			ver := c.f.Temp()
			c.f.Emit(&ir.Load{D: ver, Base: recv, Off: runtime.CellVer, T: ir.TInt})
			c.f.Emit(&ir.Bin{Op: "+", D: ver, A: ver, B: ir.K(1), T: ir.TInt})
			c.f.Emit(&ir.Store{Base: recv, Off: runtime.CellVer, S: ver, T: ir.TInt})
			return nil, t, nil
		}
		loop, done := c.f.Fresh(), c.f.Fresh()
		n := c.f.Temp()
		c.f.Emit(&ir.Lbl{At: loop})
		c.f.Emit(&ir.Load{D: n, Base: recv, Off: runtime.CellLen, T: ir.TInt})
		c.f.Emit(&ir.Jz{V: n, To: done})
		v := c.f.Temp()
		c.f.Emit(&ir.Call{D: v, HasD: true, Fn: "@list_pop_last", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		if err := c.releaseVal(v, elem); err != nil {
			return nil, t, err
		}
		c.f.Emit(&ir.Jump{To: loop})
		c.f.Emit(&ir.Lbl{At: done})
		return nil, t, nil
	case "dict.clear", "hashset.clear":
		var keyT, valT check.Type
		if len(rt.Args) > 0 {
			keyT = rt.Args[0]
		}
		if ref.Std == "dict.clear" && len(rt.Args) > 1 {
			valT = rt.Args[1]
		}
		if reclaimable(keyT) || (ref.Std == "dict.clear" && reclaimable(valT)) {
			cur := c.f.Temp()
			c.f.Emit(&ir.Load{D: cur, Base: recv, Off: runtime.CellData, T: ir.TInt})
			top, done := c.f.Fresh(), c.f.Fresh()
			c.f.Emit(&ir.Lbl{At: top})
			bk := c.f.Temp()
			c.f.Emit(&ir.Call{D: bk, HasD: true, Fn: "@map_next",
				Args: []ir.Val{recv, cur}, FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
			c.f.Emit(&ir.Jz{V: bk, To: done})
			c.f.Emit(&ir.Bin{Op: "+", D: cur, A: bk, B: ir.K(runtime.BucketPad), T: ir.TInt})
			if reclaimable(keyT) {
				k := c.f.Temp()
				c.f.Emit(&ir.Load{D: k, Base: bk, Off: runtime.BucketKey, T: ir.TInt})
				if err := c.releaseIfAny(k, keyT); err != nil {
					return nil, t, err
				}
			}
			if ref.Std == "dict.clear" && reclaimable(valT) {
				v := c.f.Temp()
				c.f.Emit(&ir.Load{D: v, Base: bk, Off: runtime.BucketVal, T: ir.TInt})
				if err := c.releaseIfAny(v, valT); err != nil {
					return nil, t, err
				}
			}
			c.f.Emit(&ir.Jump{To: top})
			c.f.Emit(&ir.Lbl{At: done})
		}
		c.f.Emit(&ir.Call{Fn: "@map_clear", Args: []ir.Val{recv}, FT: []ir.T{ir.TInt}})
		return nil, t, nil
		// Read-only borrow: list.slice, bytes.slice, socket.recv_into, dict.get.
	case "dict.get":
		// Borrow `key`; if present, release the unused `default` value and return the table entry,
		// otherwise return `default`. Disable outer temporary tracking because `d` merges two slots.
		defer c.noBorrow()()
		if err := c.preEvalArgs(x, ref); err != nil {
			return nil, t, err
		}
		args := orderedExprs(x, ref)
		kv, kt, err := c.expr(args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(kv)
		key := c.bitsOf(kv, kt)
		dv, dt, err := c.expr(args[1])
		if err != nil {
			return nil, t, err
		}
		hit := c.f.Temp()
		c.f.Emit(&ir.Call{D: hit, HasD: true, Fn: "@map_contains", Args: []ir.Val{recv, key},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		absent, done := c.f.Fresh(), c.f.Fresh()
		d := c.f.Temp()
		c.f.Emit(&ir.Jz{V: hit, To: absent})
		cell, err := c.cellOf(recv, rt, key)
		if err != nil {
			return nil, t, err
		}
		got, _, err := c.readCell(cell, rt, t)
		if err != nil {
			return nil, t, err
		}
		c.f.Emit(&ir.Mov{D: d, S: got, T: c.rt(t)})
		if err := c.releaseIfAny(dv, dt); err != nil {
			return nil, t, err
		}
		c.f.Emit(&ir.Jump{To: done})
		c.f.Emit(&ir.Lbl{At: absent})
		c.f.Emit(&ir.Mov{D: d, S: dv, T: c.rt(t)})
		c.f.Emit(&ir.Lbl{At: done})
		return d, t, nil
	case "dict.take":
		// Detach the reference value for `key` and zero the bucket's value slot while leaving
		// the key entry in the dictionary (`contains` remains true and `length` is unchanged).
		kv, kt, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(kv)
		key := c.bitsOf(kv, kt)
		cell, err := c.cellOf(recv, rt, key)
		if err != nil {
			return nil, t, err
		}
		d, _, err := c.readCell(cell, rt, t)
		if err != nil {
			return nil, t, err
		}
		c.f.Emit(&ir.Store{Base: cell, Off: 0, S: ir.K(0), T: ir.TInt})
		return d, t, nil
	case "list.reverse":
		c.f.Emit(&ir.Call{Fn: "@list_reverse", Args: []ir.Val{recv}, FT: []ir.T{ir.TInt}})
		return nil, t, nil
	case "list.add_all":
		other, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(other)
		way := int64(0)
		if len(rt.Args) > 0 && rt.Args[0].Kind == check.Str {
			way = 1 // Copy string elements into independently owned allocations.
		}
		c.f.Emit(&ir.Call{Fn: "@list_add_all", Args: []ir.Val{recv, other, ir.K(way)},
			FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}})
		return nil, t, nil
	case "list.to_set":
		way, d := int64(0), c.f.Temp()
		if len(rt.Args) > 0 && rt.Args[0].Kind == check.Str {
			way = 1
		}
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@list_to_set",
			Args: []ir.Val{recv, ir.K(way), ir.K(c.keyMode(rt)), ir.K(tagSet)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "list.slice":
		if err := c.preEvalArgs(x, ref); err != nil {
			return nil, t, err
		}
		args := orderedExprs(x, ref)
		lo, _, err := c.expr(args[0])
		if err != nil {
			return nil, t, err
		}
		hi, _, err := c.expr(args[1])
		if err != nil {
			return nil, t, err
		}
		way, d := int64(0), c.f.Temp()
		if len(rt.Args) > 0 && rt.Args[0].Kind == check.Str {
			way = 1
		}
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@list_slice",
			Args: []ir.Val{recv, lo, hi, ir.K(way), ir.K(tagList)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "bytes.slice":
		if err := c.preEvalArgs(x, ref); err != nil {
			return nil, t, err
		}
		args := orderedExprs(x, ref)
		lo, _, err := c.expr(args[0])
		if err != nil {
			return nil, t, err
		}
		hi, _, err := c.expr(args[1])
		if err != nil {
			return nil, t, err
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@bytes_slice",
			Args: []ir.Val{recv, lo, hi}, FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "bytes.to_base64":
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@bytes_b64_encode", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "response.header", "response.header_all":
		// The two query members of the built-in Response read the headers list already stored
		// in field 8; no second network trip. The runtime routine scans the lines, folds ASCII
		// letter case, and allocates a fresh value (or a fresh list of values) for the caller.
		name, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(name)
		hdrs := c.f.Temp()
		c.f.Emit(&ir.Load{D: hdrs, Base: recv, Off: 8, T: ir.TInt})
		all := ir.K(0)
		if ref.Std == "response.header_all" {
			all = ir.K(1)
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@http_header_get",
			Args: []ir.Val{hdrs, name, all}, FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "httpstream.read":
		// One chunk at a time: the runtime reads at most max_bytes and returns a fresh
		// bytes block, empty when the response is finished.
		n, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@http_stream_read", Args: []ir.Val{recv, n},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "httpstream.header", "httpstream.header_all":
		// The runtime asks this stream's request for the raw header block, builds the same
		// list<string> as a completed Response, queries it with the Response helper and
		// releases both the temporary list and the temporary block before returning.
		name, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(name)
		// The scratch block is a raw 24-byte cell (tag is irrelevant: the runtime
		// frees it with @free_guarded, never through a type descriptor).
		tag := tagInt
		all := ir.K(0)
		if ref.Std == "httpstream.header_all" {
			all = ir.K(1)
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@http_stream_header",
			Args: []ir.Val{recv, name, all, ir.K(tag)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "httpstream.close":
		// The name is deliberately kept: a second close reports 10120 instead of
		// silently doing nothing. Scope teardown calls the quiet form, which treats
		// the already-closed handle as a no-op.
		c.f.Emit(&ir.Call{Fn: "@http_stream_close", Args: []ir.Val{recv}, FT: []ir.T{ir.TInt}})
		return nil, t, nil
	case "filereader.read_line":
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@file_reader_line", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "filereader.close":
		c.f.Emit(&ir.Call{Fn: "@file_reader_close", Args: []ir.Val{recv}, FT: []ir.T{ir.TInt}})
		return nil, t, nil
	case "listener.accept":
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@net_accept", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "socket.send", "socket.send_all", "socket.recv_into":
		fn := "@net_send"
		if ref.Std == "socket.send_all" {
			fn = "@net_send_all"
		} else if ref.Std == "socket.recv_into" {
			fn = "@net_recv_into"
		}
		if err := c.preEvalArgs(x, ref); err != nil {
			return nil, t, err
		}
		argsExpr := orderedExprs(x, ref)
		blk, _, err := c.expr(argsExpr[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(blk)
		args := []ir.Val{recv, blk}
		fts := []ir.T{ir.TInt, ir.TInt}
		if ref.Std == "socket.recv_into" {
			// Optional byte offset defaults to 0.
			var off ir.Val = ir.K(0)
			if len(argsExpr) > 1 && argsExpr[1] != nil {
				off, _, err = c.expr(argsExpr[1])
				if err != nil {
					return nil, t, err
				}
			}
			args = append(args, off)
			fts = append(fts, ir.TInt)
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: args, FT: fts, RT: ir.TInt})
		return d, t, nil
	case "socket.peer_address":
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@net_peer_address", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "socket.close", "listener.close", "process.close":
		// Invoke the OS handle closer and zero `recv` so scope-exit cleanup becomes a no-op.
		c.f.Emit(&ir.Call{Fn: closerOf(rt), Args: []ir.Val{recv}, FT: []ir.T{ir.TInt}})
		c.f.Emit(&ir.Mov{D: recv, S: ir.K(0), T: ir.TInt})
		return nil, t, nil
	case "thread.number":
		// The handle's low 32 bits are the table slot; the high half is the generation and
		// stays out of the documented number.
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@thread_number", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "thread.wait":
		// Join the worker thread, retrieve its return value, and zero `recv` so scope-exit
		// cleanup skips a second `@thread_join`.
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@thread_wait", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		c.f.Emit(&ir.Mov{D: recv, S: ir.K(0), T: ir.TInt})
		return d, t, nil
	case "process.wait":
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@proc_wait", Args: []ir.Val{recv},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "list.insert_at":
		insOuter, insFrom := c.openWindow()
		if err := c.preEvalArgs(x, ref); err != nil {
			return nil, t, err
		}
		args := orderedExprs(x, ref)
		at, _, err := c.expr(args[0])
		if err != nil {
			return nil, t, err
		}
		v, vt, err := c.expr(args[1])
		if err != nil {
			return nil, t, err
		}
		v, err = c.cellValue(v, vt, args[1])
		if err != nil {
			return nil, t, err
		}
		c.shareText(v, args[1], vt)
		guard, guarded := c.pushTakeGuard(v, vt)
		c.closeWindow(insOuter, insFrom, v, guard)
		c.f.Emit(&ir.Call{Fn: "@list_insert",
			Args: []ir.Val{recv, at, c.bitsOf(guard, vt)}, FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}})
		if guarded {
			c.f.Emit(&ir.Mov{D: guard, S: ir.K(0), T: ir.TInt})
		}
		return nil, t, nil
	case "list.remove_at":
		// Read out the element at `at` and shift subsequent elements left via `@list_shift_out`.
		at, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		cell, err := c.cellOf(recv, rt, at)
		if err != nil {
			return nil, t, err
		}
		got, _, err := c.readCell(cell, rt, t)
		if err != nil {
			return nil, t, err
		}
		c.f.Emit(&ir.Call{Fn: "@list_shift_out", Args: []ir.Val{recv, at},
			FT: []ir.T{ir.TInt, ir.TInt}})
		return got, t, nil
	case "hashset.union", "hashset.intersect", "hashset.difference":
		other, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(other)
		// Set operation code: 0 = union, 1 = intersect, 2 = difference; copy string keys when `way == 1`.
		way := int64(0)
		if len(rt.Args) > 0 && rt.Args[0].Kind == check.Str {
			way = 1
		}
		which := int64(0)
		switch ref.Std {
		case "hashset.intersect":
			which = 1
		case "hashset.difference":
			which = 2
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@set_op",
			Args: []ir.Val{recv, other, ir.K(which), ir.K(way), ir.K(tagSet)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "list.remove":
		v, vt, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		mode := int64(0)
		if len(rt.Args) > 0 && rt.Args[0].Kind == check.Str {
			mode = 1
		}
		elem := check.Type{}
		if len(rt.Args) > 0 {
			elem = rt.Args[0]
		}
		if !reclaimable(elem) {
			// Scalar elements may legitimately equal 0, so `@list_remove_flag` returns 1/0 directly.
			d := c.f.Temp()
			c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@list_remove_flag",
				Args: []ir.Val{recv, c.bitsOf(v, vt), ir.K(mode)},
				FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
			return d, t, nil
		}
		gone := c.f.Temp()
		c.f.Emit(&ir.Call{D: gone, HasD: true, Fn: "@list_remove",
			Args: []ir.Val{recv, c.bitsOf(v, vt), ir.K(mode)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		// Release the removed heap allocation (non-zero handle when found, 0 when absent).
		if err := c.releaseIfAny(gone, elem); err != nil {
			return nil, t, err
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Cmp{Op: "!=", D: d, A: gone, B: ir.K(0), T: ir.TInt})
		return d, t, nil
	}
	_ = rt
	return nil, t, fmt.Errorf("unsupported standard library call %s in backend", ref.Std)
}

// mapStore lowers dictionary/set insertion (`d[k] = v`, `d.set(k, v)`, `s.add(k)`):
// if `key` already exists, replaces the value (freeing both the overwritten value and any
// caller-owned duplicate key block); otherwise inserts `(key, val)` via `@map_put`.
func (c *fc) mapStore(recv, key, val ir.Val, hasVal bool, vt check.Type, keySrc ast.Expr, kt check.Type) error {
	hit := c.f.Temp()
	c.f.Emit(&ir.Call{D: hit, HasD: true, Fn: "@map_contains", Args: []ir.Val{recv, key},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	miss, done := c.f.Fresh(), c.f.Fresh()
	c.f.Emit(&ir.Jz{V: hit, To: miss})
	if hasVal {
		vp := c.f.Temp()
		c.f.Emit(&ir.Call{D: vp, HasD: true, Fn: "@map_at", Args: []ir.Val{recv, key},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		old := c.f.Temp()
		c.f.Emit(&ir.Load{D: old, Base: vp, Off: 0, T: ir.TInt})
		if err := c.releaseIfAny(old, vt); err != nil {
			return err
		}
		c.f.Emit(&ir.Store{Base: vp, Off: 0, S: val, T: c.rt(vt)})
	}
	if c.argOwnedByCaller(keySrc, kt) || (kt.Kind == check.Str && !staticText(keySrc, kt) && !isStaticIRVal(key)) {
		if err := c.releaseIfAny(key, kt); err != nil {
			return err
		}
	}
	c.f.Emit(&ir.Jump{To: done})
	c.f.Emit(&ir.Lbl{At: miss})
	v := val
	if !hasVal {
		v = ir.K(0) // Hashset buckets store 0 in the value slot.
	}
	c.f.Emit(&ir.Call{Fn: "@map_put", Args: []ir.Val{recv, key, v},
		FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}})
	c.f.Emit(&ir.Lbl{At: done})
	return nil
}

func (c *fc) mapAction(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	m := x.Callee.(*ast.Member)
	recv, _, err := c.expr(m.What)
	if err != nil {
		return nil, t, err
	}
	c.guardNotNull(recv)
	mapOuter, mapFrom := c.openWindow()
	if err := c.preEvalArgs(x, ref); err != nil {
		return nil, t, err
	}
	args := orderedExprs(x, ref)
	k, kt, err := c.expr(args[0])
	if err != nil {
		return nil, t, err
	}
	key := c.bitsOf(k, kt)
	switch ref.Std {
	case "dict.set":
		kGuard, kGuarded := c.pushTakeGuard(k, kt)
		v, vt, err := c.expr(args[1])
		if err != nil {
			return nil, t, err
		}
		v, err = c.cellValue(v, vt, args[1])
		if err != nil {
			return nil, t, err
		}
		c.shareText(k, args[0], kt)
		c.shareText(v, args[1], vt)
		vGuard, vGuarded := c.pushTakeGuard(v, vt)
		c.closeWindow(mapOuter, mapFrom, k, v, kGuard, vGuard)
		keyVal := key
		if kGuarded {
			keyVal = c.bitsOf(kGuard, kt)
		}
		if err := c.mapStore(recv, keyVal, c.bitsOf(vGuard, vt), true, vt, args[0], kt); err != nil {
			return nil, t, err
		}
		if vGuarded {
			c.f.Emit(&ir.Mov{D: vGuard, S: ir.K(0), T: ir.TInt})
		}
		if kGuarded {
			c.f.Emit(&ir.Mov{D: kGuard, S: ir.K(0), T: ir.TInt})
		}
		return nil, t, nil
	case "hashset.add":
		kGuard, kGuarded := c.pushTakeGuard(k, kt)
		c.shareText(k, args[0], kt)
		c.closeWindow(mapOuter, mapFrom, k, kGuard)
		keyVal := key
		if kGuarded {
			keyVal = c.bitsOf(kGuard, kt)
		}
		if err := c.mapStore(recv, keyVal, ir.K(0), false, check.Type{}, args[0], kt); err != nil {
			return nil, t, err
		}
		if kGuarded {
			c.f.Emit(&ir.Mov{D: kGuard, S: ir.K(0), T: ir.TInt})
		}
		return nil, t, nil
	case "dict.remove", "hashset.remove":
		val := check.Type{}
		if bt, ok := c.l.f.Types[m.What]; ok && len(bt.Args) > 1 {
			val = bt.Args[1]
		}
		if !reclaimable(val) {
			d := c.f.Temp()
			c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@map_remove_flag", Args: []ir.Val{recv, key},
				FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
			c.closeWindow(mapOuter, mapFrom)
			return d, t, nil
		}
		got := c.f.Temp()
		c.f.Emit(&ir.Call{D: got, HasD: true, Fn: "@map_remove", Args: []ir.Val{recv, key},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		c.closeWindow(mapOuter, mapFrom)
		if err := c.releaseIfAny(got, val); err != nil {
			return nil, t, err
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Cmp{Op: "!=", D: d, A: got, B: ir.K(0), T: ir.TInt})
		return d, t, nil
	case "dict.contains", "hashset.contains":
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@map_contains", Args: []ir.Val{recv, key},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		c.closeWindow(mapOuter, mapFrom)
		return d, t, nil
	}
	return nil, t, fmt.Errorf("unsupported standard library call %s in backend", ref.Std)
}

// bitsOf copies a `TFlt` slot into an integer-typed temporary slot so its 64-bit IEEE-754
// bit pattern can be passed in a general-purpose register to generic container/runtime helpers.
func (c *fc) bitsOf(v ir.Val, t check.Type) ir.Val {
	if c.rt(t) != ir.TFlt {
		return v
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Mov{D: d, S: v, T: ir.TFlt})
	return d
}

// forString lowers `for (c:unicode in s)`, advancing a byte-offset cursor through
// UTF-8 code points via `@str_dec` and `@str_adj`.
func (c *fc) forString(x *ast.For, iter ir.Val) error {
	c.open()
	blen := c.f.Temp()
	c.f.Emit(&ir.Load{D: blen, Base: iter, Off: 0, T: ir.TInt})
	off := c.f.Temp()
	c.f.Emit(&ir.Mov{D: off, S: ir.K(0), T: ir.TInt})

	top := c.f.Fresh()
	next := c.f.Fresh()
	end := c.f.Fresh()
	c.f.Emit(&ir.Lbl{At: top})
	c.f.Emit(&ir.Br{Op: ">=", A: off, B: blen, To: end, T: ir.TInt})

	cp := c.f.Temp()
	c.f.Emit(&ir.Call{D: cp, HasD: true, Fn: "@str_dec",
		Args: []ir.Val{iter, off}, FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	c.bind(x.Var.NameText, cp, dbgOf(check.Type{Kind: check.Unicode, Name: "unicode"}))

	c.brk = append(c.brk, exitSite{to: end, mark: len(c.marks) - 1})
	c.cont = append(c.cont, exitSite{to: next, mark: len(c.marks) - 1})
	hands := c.saveHands()
	for _, s := range x.Body {
		if err := c.stmt(s); err != nil {
			return err
		}
	}
	c.restoreHands(hands)
	c.brk = c.brk[:len(c.brk)-1]
	c.cont = c.cont[:len(c.cont)-1]

	// Place `next` before `c.close()` so `continue` runs per-iteration scope cleanup (`break` unwinds before jumping to `end`).
	c.f.Emit(&ir.Lbl{At: next})
	c.close()
	c.f.Emit(&ir.Call{D: off, HasD: true, Fn: "@str_adj",
		Args: []ir.Val{iter, off}, FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	c.f.Emit(&ir.Jump{To: top})
	c.f.Emit(&ir.Lbl{At: end})
	return nil
}

// forList lowers `for (v:T in list)`, borrowing each element read-only and checking
// `CellVer` on every iteration to throw error 10033 if the list was mutated mid-loop.
func (c *fc) forList(x *ast.For, iter ir.Val, it check.Type) error {
	c.open()
	n := c.f.Temp()
	c.f.Emit(&ir.Load{D: n, Base: iter, Off: runtime.CellLen, T: ir.TInt})
	ver := c.f.Temp()
	c.f.Emit(&ir.Load{D: ver, Base: iter, Off: runtime.CellVer, T: ir.TInt})
	i := c.f.Temp()
	c.f.Emit(&ir.Mov{D: i, S: ir.K(0), T: ir.TInt})

	top := c.f.Fresh()
	next := c.f.Fresh()
	end := c.f.Fresh()
	c.f.Emit(&ir.Lbl{At: top})
	cur := c.f.Temp()
	c.f.Emit(&ir.Load{D: cur, Base: iter, Off: runtime.CellVer, T: ir.TInt})
	c.throwIf("!=", cur, ver, codeMutate)
	c.f.Emit(&ir.Br{Op: ">=", A: i, B: n, To: end, T: ir.TInt})

	cell, err := c.cellOf(iter, it, i)
	if err != nil {
		return err
	}
	v := c.f.Temp()
	elem := check.Type{}
	if len(it.Args) > 0 {
		elem = it.Args[0]
	}
	c.f.Emit(&ir.Load{D: v, Base: cell, Off: 0, T: c.rt(elem)})
	c.bind(x.Var.NameText, v, dbgOf(elem))

	c.brk = append(c.brk, exitSite{to: end, mark: len(c.marks) - 1})
	c.cont = append(c.cont, exitSite{to: next, mark: len(c.marks) - 1})
	hands := c.saveHands()
	for _, s := range x.Body {
		if err := c.stmt(s); err != nil {
			return err
		}
	}
	c.restoreHands(hands)
	c.brk = c.brk[:len(c.brk)-1]
	c.cont = c.cont[:len(c.cont)-1]
	c.f.Emit(&ir.Lbl{At: next})
	c.close()

	c.f.Emit(&ir.Bin{Op: "+", D: i, A: i, B: ir.K(1), T: ir.TInt})
	c.f.Emit(&ir.Jump{To: top})
	c.f.Emit(&ir.Lbl{At: end})
	return nil
}

// forMap lowers `for (k:T in mapOrSet)`, iterating occupied buckets via `@map_next`
// and checking `CellVer` on every iteration to throw error 10033 on concurrent modification.
func (c *fc) forMap(x *ast.For, iter ir.Val, it check.Type) error {
	elem := check.Type{}
	if len(it.Args) > 0 {
		elem = it.Args[0]
	}
	c.open()
	ver := c.f.Temp()
	c.f.Emit(&ir.Load{D: ver, Base: iter, Off: runtime.CellVer, T: ir.TInt})
	cur := c.f.Temp()
	c.f.Emit(&ir.Load{D: cur, Base: iter, Off: runtime.CellData, T: ir.TInt})

	top := c.f.Fresh()
	next := c.f.Fresh()
	end := c.f.Fresh()
	c.f.Emit(&ir.Lbl{At: top})
	cVer := c.f.Temp()
	c.f.Emit(&ir.Load{D: cVer, Base: iter, Off: runtime.CellVer, T: ir.TInt})
	c.throwIf("!=", cVer, ver, codeMutate)

	bk := c.f.Temp()
	c.f.Emit(&ir.Call{D: bk, HasD: true, Fn: "@map_next",
		Args: []ir.Val{iter, cur}, FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	c.f.Emit(&ir.Jz{V: bk, To: end})
	// Advance `cur` past `bk` before lowering the loop body so `continue` resumes at the next bucket.
	c.f.Emit(&ir.Bin{Op: "+", D: cur, A: bk, B: ir.K(runtime.BucketPad), T: ir.TInt})

	v := c.f.Temp()
	c.f.Emit(&ir.Load{D: v, Base: bk, Off: runtime.BucketKey, T: c.rt(elem)})
	c.bind(x.Var.NameText, v, dbgOf(elem))

	c.brk = append(c.brk, exitSite{to: end, mark: len(c.marks) - 1})
	c.cont = append(c.cont, exitSite{to: next, mark: len(c.marks) - 1})
	hands := c.saveHands()
	for _, s := range x.Body {
		if err := c.stmt(s); err != nil {
			return err
		}
	}
	c.restoreHands(hands)
	c.brk = c.brk[:len(c.brk)-1]
	c.cont = c.cont[:len(c.cont)-1]
	c.f.Emit(&ir.Lbl{At: next})
	c.close()

	c.f.Emit(&ir.Jump{To: top})
	c.f.Emit(&ir.Lbl{At: end})
	return nil
}

func dedupe(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

// dedupeErrors removes identical `(File, Line, Col, Msg)` diagnostics that can arise
// when monomorphizing generic bodies multiple times.
func dedupeErrors(in []Error) []Error {
	seen := map[Error]bool{}
	out := make([]Error, 0, len(in))
	for _, e := range in {
		if !seen[e] {
			seen[e] = true
			out = append(out, e)
		}
	}
	return out
}

// addLowerError appends `err` to `errs`, preserving structured `Error` locations or
// wrapping unpositioned errors under `file` with `fallback` context.
func addLowerError(errs []Error, err error, file, fallback string) []Error {
	if err == nil {
		return errs
	}
	var le Error
	if asError(err, &le) {
		return append(errs, le)
	}
	return append(errs, Error{File: file, Msg: fmt.Sprintf("%s: %v", fallback, err)})
}

// execOrder returns source files in post-order DFS initialization order (dependencies
// before importers, entry file last).
func (l *L) execOrder() ([]*ast.File, error) {
	byPath := map[string]*ast.File{}
	for _, f := range l.files {
		byPath[f.Path] = f
	}
	var out []*ast.File
	state := map[string]int{} // 0 = unvisited, 1 = visiting, 2 = visited
	var walk func(path string) error
	walk = func(path string) error {
		f, ok := byPath[path]
		if !ok {
			return fmt.Errorf("internal compiler error: unknown source file %s", path)
		}
		switch state[path] {
		case 2:
			return nil
		case 1:
			return fmt.Errorf("internal compiler error: circular import involving %s", path)
		}
		state[path] = 1
		for _, imp := range f.Imports {
			if imp.Package != "" {
				// Whole-package import: visit the resolved package facade file first.
				facade, ok := l.pkgFacades[check.PkgRefKey(path, imp.Path)]
				if !ok {
					return fmt.Errorf("internal compiler error: unknown package %s", imp.Path)
				}
				if err := walk(facade); err != nil {
					return err
				}
				continue
			}
			if err := walk(check.ResolveImportPath(path, imp.Path)); err != nil {
				return err
			}
		}
		state[path] = 2
		out = append(out, f)
		return nil
	}
	if err := walk(l.entry); err != nil {
		return nil, err
	}
	return out, nil
}

// fileGlobals returns a map from top-level variable names declared in `file` to their static slots.
func (l *L) fileGlobals(file *ast.File) map[string]ir.G {
	g := map[string]ir.G{}
	for _, s := range file.Stmts {
		if d, ok := s.(*ast.Decl); ok {
			g[d.NameText] = l.glob[d]
		}
	}
	return g
}

// function lowers a user function or class method. Methods register `this` in slot 0
// (arriving in `rcx`) and qualify their IR symbol as `<owner>.<method>`.
func (l *L) function(file *ast.File, owner string, fn *ast.Func, globals map[string]ir.G) error {
	name := l.symKey(file, fn.NameText)
	if fn.IsMethod {
		name = owner + "." + fn.NameText
	}
	f := l.p.Func(name)
	l.funcFile[name] = file.Path
	l.funcGlobals[name] = globals
	c := &fc{l: l, f: f, name: name, owner: owner, glob: globals, filePath: file.Path}
	c.open()
	if fn.IsMethod {
		rv := f.Temp()
		c.bind("this", rv, dbgOf(check.Type{Kind: c.l.objKind[owner], Name: owner}))
		c.borrowIn(rv)
		f.Params++
		f.PT = append(f.PT, ir.TInt)
	}
	// Pass 1: allocate contiguous ABI parameter slots `%0..%(f.Params-1)`.
	inSlots := make([]ir.Val, len(fn.Params))
	paramTypes := make([]check.Type, len(fn.Params))
	paramRT := make([]ir.T, len(fn.Params))
	paramShapes := make([]dbgShape, len(fn.Params))
	sig, hasSig := l.f.Sigs[name]
	for i, p := range fn.Params {
		v := f.Temp()
		// Monomorphized generic functions/methods still hold type-parameter names in their AST
		// annotations, so parameter register types and debug shapes come from `Facts.Sigs[name]`.
		pt := c.rtOf(p.Typ)
		shape := dbgOfAst(p.Typ)
		if hasSig && i < len(sig.Params) {
			paramTypes[i] = sig.Params[i].Typ
		}
		if strings.Contains(name, "<") {
			if !hasSig || i >= len(sig.Params) {
				panic("internal compiler error: missing signature for instantiated method " + name)
			}
			pt = c.rt(sig.Params[i].Typ)
			shape = dbgOf(sig.Params[i].Typ)
		}
		inSlots[i] = v
		paramRT[i] = pt
		paramShapes[i] = shape
		f.Params++
		f.PT = append(f.PT, pt)
	}
	// Pass 2: bind parameters. Exclusive `take` parameters copy into frame-owned slots (B3)
	// so normal exit and exception unwind release them exactly once unless moved out.
	for i, p := range fn.Params {
		v := inSlots[i]
		if l.f.IsTakeParam(p) && isExclusiveReclaimable(paramTypes[i]) {
			ownSlot := f.Temp()
			c.f.Emit(&ir.Mov{D: ownSlot, S: v, T: paramRT[i]})
			c.bind(p.NameText, ownSlot, paramShapes[i])
			if d, err := c.l.descOf(paramTypes[i]); err == nil {
				o := own{slot: ownSlot, desc: d, name: p.NameText, closer: closerOf(paramTypes[i])}
				c.owns = append(c.owns, o)
				c.held = append(c.held, o)
			}
			continue
		}
		c.bind(p.NameText, v, paramShapes[i])
		// Register borrowed reference parameters in the runtime borrow table for the duration of the frame.
		if l.f.IsParamBorrow(p) {
			c.borrowIn(v)
		}
	}
	for _, s := range fn.Body {
		if err := c.stmt(s); err != nil {
			var le Error
			if asError(err, &le) {
				le.Msg = check.BareName(name) + ": " + le.Msg
				return le
			}
			return fmt.Errorf("%s: %w", check.BareName(name), err)
		}
	}
	c.endFrame()
	return nil
}

// ---- Expressions, statements, and scope cleanup frames ----

// borrowIn pushes `v` onto the per-thread runtime borrow stack for this call frame.
func (c *fc) borrowIn(v ir.Val) {
	c.f.Emit(&ir.Call{Fn: "@borrow_add", Args: []ir.Val{v}, FT: []ir.T{ir.TInt}})
	c.borrows++
}

// dropBorrows pops `n` entries pushed by this frame from the runtime borrow stack.
func (c *fc) dropBorrows(n int) {
	if n == 0 {
		return
	}
	c.f.Emit(&ir.Call{Fn: "@borrow_drop", Args: []ir.Val{ir.K(int64(n))}, FT: []ir.T{ir.TInt}})
}

// shareText adds one reference to a heap string via `@str_retain` when a non-fresh,
// non-static string handle is stored into an additional location. The original holder
// keeps its own reference; each holder releases exactly once through `@free_guarded`,
// and the last release returns the block. A fresh or static-literal source already
// transfers its single reference to the new location, so it needs no extra count.
func (c *fc) shareText(v ir.Val, src ast.Expr, t check.Type) {
	if v == nil || t.Kind != check.Str {
		return
	}
	switch v.(type) {
	case ir.K, ir.S:
		return // Null handle or static string pool literal.
	}
	if src != nil && (c.fresh(src, t) || staticText(src, t)) {
		return
	}
	c.f.Emit(&ir.Call{Fn: "@str_retain", Args: []ir.Val{v}, FT: []ir.T{ir.TInt}})
}

type preArg struct {
	v ir.Val
	t check.Type
}

type fc struct {
	l        *L
	f        *ir.Func
	name     string
	owner    string // Enclosing class name for methods; empty for top-level functions.
	scopes   []map[string]ir.Val
	glob     map[string]ir.G // Static slots for top-level variables declared in `filePath`.
	filePath string
	brk      []exitSite
	cont     []exitSite
	// borrows counts runtime borrow-table entries pushed in this frame's prologue.
	borrows int
	// tries records `c.marks` indices for active enclosing `try` bodies in this frame.
	tries []int
	// tryRegs tracks active `try` regions and their optional `finally` blocks for early-exit unwinding.
	tryRegs []tryRegion
	// hands tracks exception-handler chain nodes pushed in this frame and whether each has been popped.
	hands []handSite
	// owns holds active scope cleanup entries in declaration order; marks indexes each lexical scope boundary.
	owns  []own
	marks []int
	// held accumulates every owned slot ever registered in this frame so cross-frame exception
	// unwinding (`PushAbandon`) zeroes all slots at frame entry and releases any remaining live slots.
	held []own
	// borrow > 0 indicates an active temporary-lifetime window; temps records unnamed slots to release.
	borrow int
	temps  []own
	// stdWin records the `borrow` depth of the innermost read-only-borrow call or binary operator window.
	stdWin int
	// pre holds source-order pre-evaluated expressions for calls that use named arguments.
	pre map[ast.Expr]preArg
	// posSet caches the last source location emitted via `ir.SetPos` to avoid redundant updates.
	posSet ast.Pos
}

// own describes a single frame- or static-owned slot and how to release it on scope exit.
type own struct {
	slot   ir.Val
	desc   ir.D
	name   string
	direct bool   // True for `string` slots released directly via `@free_guarded` rather than `nef.destroy`.
	closer string // Runtime close routine for OS handles (`@net_close`, `@proc_close`), or empty.
}

// exitSite records the target label and scope-cleanup `marks` depth for `break` or `continue`.
type exitSite struct {
	to   ir.Label
	mark int
}

// tryRegion records an active `try` scope mark and its optional `finally` statements.
type tryRegion struct {
	stmts   []ast.Stmt
	mark    int
	finally bool
}

// handSite tracks an exception-handler chain entry installed in the current frame.
type handSite struct {
	mark   int
	region int
	popped bool
}

// pushHand emits `PushHandler` and records the handler entry in `c.hands`.
func (c *fc) pushHand(mark, region int, catch ir.Label) {
	c.f.Emit(&ir.PushHandler{Catch: catch})
	c.hands = append(c.hands, handSite{mark: mark, region: region})
}

// popHandOf emits `PopHandler` for any unpopped handler belonging to `region`.
func (c *fc) popHandOf(region int) {
	for i := range c.hands {
		if c.hands[i].region != region || c.hands[i].popped {
			continue
		}
		c.f.Emit(&ir.PopHandler{})
		c.hands[i].popped = true
	}
}

// dropHandOf marks handlers for `region` as popped without emitting `PopHandler`
// when landing at a `catch` pad (where `@throw_walk` already unlinked the handler).
func (c *fc) dropHandOf(region int) {
	for i := range c.hands {
		if c.hands[i].region == region {
			c.hands[i].popped = true
		}
	}
}

// handState snapshots `popped` flags across sibling control-flow branches so an early
// exit (`return`/`break`/`continue`) inside one branch does not suppress `PopHandler`
// emission on subsequent branches or fallthrough paths.
type handState []bool

// saveHands snapshots the current `popped` flags of `c.hands`.
func (c *fc) saveHands() handState {
	st := make(handState, len(c.hands))
	for i := range c.hands {
		st[i] = c.hands[i].popped
	}
	return st
}

// restoreHands restores `popped` flags from `st`, marking any handlers pushed inside
// the finished branch (`i >= len(st)`) as already popped.
func (c *fc) restoreHands(st handState) {
	for i := range c.hands {
		if i < len(st) {
			c.hands[i].popped = st[i]
			continue
		}
		c.hands[i].popped = true
	}
}

// runFinally lowers `stmts` inside an isolated lexical scope.
func (c *fc) runFinally(stmts []ast.Stmt) error {
	c.open()
	for _, s := range stmts {
		if err := c.stmt(s); err != nil {
			return err
		}
	}
	c.close()
	return nil
}

// runFinaleTo emits all enclosing `finally` blocks deeper than scope mark `mi` from
// innermost to outermost, popping each region's handler beforehand.
func (c *fc) runFinaleTo(mi int) error {
	for i := len(c.tryRegs) - 1; i >= 0; i-- {
		if !c.tryRegs[i].finally || c.tryRegs[i].mark <= mi {
			continue
		}
		c.popHandOf(i)
		if err := c.runFinally(c.tryRegs[i].stmts); err != nil {
			return err
		}
	}
	return nil
}

// unwind emits scope cleanup in reverse declaration order down to `c.marks[mi]`,
// leaving `c.owns` intact for subsequent sibling control-flow paths (each released slot
// is zeroed so repeated cleanup on another path is a no-op).
func (c *fc) unwind(mi int, skip map[string]bool) {
	lo := c.marks[mi]
	for i := len(c.owns) - 1; i >= lo; i-- {
		if skip[c.owns[i].name] {
			continue
		}
		c.releaseOne(c.owns[i])
	}
}

// leaveFrame unwinds all borrows and owned slots in the current frame (`return`, `exit`, or uncaught `throw`).
func (c *fc) leaveFrame(skip map[string]bool) {
	c.dropBorrows(c.borrows)
	c.unwind(0, skip)
}

// leaveToHandler unwinds up to the innermost enclosing `try` body in this frame
// (preserving outer locals visible to the `catch` block), or unwinds the entire frame
// if no `try` encloses the throw site.
func (c *fc) leaveToHandler() {
	if len(c.tries) > 0 {
		c.unwind(c.tries[len(c.tries)-1], nil)
		return
	}
	c.leaveFrame(nil)
}

// endFrame finalizes a function frame: emits fallthrough borrow/scope cleanup and `Ret`,
// and—if the frame owns any slots or borrows—wraps the body with slot zero-initialization,
// a `PushAbandon` cleanup frame record, `PopHandler` before every `Ret`, and an
// out-of-line exception-unwind landing pad (`pad`).
func (c *fc) endFrame() {
	n := c.borrows
	c.dropBorrows(n)
	c.close()
	c.f.Emit(&ir.Ret{})
	if len(c.held) == 0 && n == 0 {
		return
	}
	pad := c.f.Fresh()
	old := c.f.Body
	body := make([]ir.Inst, 0, len(old)+2*len(c.held)+5)
	for _, o := range c.held {
		body = append(body, &ir.Mov{D: o.slot, S: ir.K(0), T: ir.TInt})
	}
	// Reserve 5 contiguous frame slots (`recordSlots`); pass the highest-numbered slot
	// (lowest stack address) as the base of the 40-byte runtime handler record.
	rec := c.f.Reserve(recordSlots)
	body = append(body, &ir.PushAbandon{Pad: pad, Rec: rec + ir.L(recordSlots-1)})
	for _, in := range old {
		if _, stop := in.(*ir.Ret); stop {
			body = append(body, &ir.PopHandler{})
		}
		body = append(body, in)
	}
	c.f.Body = body
	c.f.Emit(&ir.Lbl{At: pad})
	c.dropBorrows(n)
	c.destroyAll(c.held)
	c.f.Emit(&ir.Call{Fn: "@throw_walk", FT: []ir.T{}})
}

func (c *fc) open() {
	c.scopes = append(c.scopes, map[string]ir.Val{})
	c.marks = append(c.marks, len(c.owns))
}

// bind binds `name` to `v` in the innermost lexical scope and records frame-local
// metadata in `Func.Locals` for debugger inspection.
func (c *fc) bind(name string, v ir.Val, s dbgShape) {
	c.scopes[len(c.scopes)-1][name] = v
	l, ok := v.(ir.L)
	if !ok {
		return
	}
	c.f.Locals = append(c.f.Locals, ir.Local{Slot: int(l), Name: name, Kind: s.kind, Type: s.text})
}

// dbgShape describes a local or global variable's debugger value class and display type name.
type dbgShape struct{ kind, text string }

// dbgOf maps a resolved `check.Type` to its debugger value class (`struct` is stored as a heap handle).
func dbgOf(t check.Type) dbgShape {
	switch t.Kind {
	case check.Int, check.Enum:
		return dbgShape{"int", t.String()}
	case check.Float:
		return dbgShape{"float", t.String()}
	case check.Bool:
		return dbgShape{"bool", t.String()}
	case check.Byte:
		return dbgShape{"byte", t.String()}
	case check.Unicode:
		return dbgShape{"rune", t.String()}
	}
	return dbgShape{"handle", t.String()}
}

// dbgOfAst derives a `dbgShape` from a syntactic parameter type annotation.
func dbgOfAst(ty ast.Type) dbgShape {
	nt, ok := ty.(*ast.NamedType)
	if !ok {
		return dbgShape{"handle", "?"}
	}
	switch nt.Name {
	case "int":
		return dbgShape{"int", nt.Name}
	case "float":
		return dbgShape{"float", nt.Name}
	case "boolean":
		return dbgShape{"bool", nt.Name}
	case "byte":
		return dbgShape{"byte", nt.Name}
	case "unicode":
		return dbgShape{"rune", nt.Name}
	}
	return dbgShape{"handle", dbgTypeName(ty)}
}

// dbgTypeName formats a syntactic `ast.Type` into a user-facing type string (`list<int>`, `dict<string, int>`).
func dbgTypeName(ty ast.Type) string {
	nt, ok := ty.(*ast.NamedType)
	if !ok {
		return "?"
	}
	if len(nt.Args) == 0 {
		return nt.Name
	}
	parts := make([]string, len(nt.Args))
	for i, a := range nt.Args {
		parts[i] = dbgTypeName(a)
	}
	return nt.Name + "<" + strings.Join(parts, ", ") + ">"
}

// recordGlobal appends debug metadata for a top-level static variable to `ir.Prog.Names`.
func (c *fc) recordGlobal(slot ir.G, x *ast.Decl, t check.Type) {
	k := dbgOf(t)
	c.l.p.Names = append(c.l.p.Names, ir.GlobalName{
		Slot: int(slot), Name: x.NameText, Kind: k.kind, Type: k.text,
		File: c.filePath, Line: x.Where().Line,
	})
}

func (c *fc) close() {
	c.destroyAll(c.owns[c.marks[len(c.marks)-1]:])
	c.owns = c.owns[:c.marks[len(c.marks)-1]]
	c.marks = c.marks[:len(c.marks)-1]
	c.scopes = c.scopes[:len(c.scopes)-1]
}

// isHandle reports whether `t` is an OS/runtime handle (`Socket`, `Listener`, `Process`, `Thread`).
func isHandle(t check.Type) bool {
	return check.IsSystemHandle(t.Kind)
}

// closerOf returns the direct scope-exit close routine for `Socket`, `Listener`, or `Process`
// handles (or `""` otherwise; `Thread` handles route through `nef.destroy` via `KindThread`
// so unconsumed thread return values are also released).
func closerOf(t check.Type) string {
	switch t.Kind {
	case check.Socket, check.Listener:
		return "@net_close"
	case check.Process:
		return "@proc_close"
	case check.HttpStream:
		return "@http_stream_close_quiet"
	case check.FileReader:
		return "@file_reader_close_quiet"
	}
	return ""
}

// releaseOne emits teardown for a single owned slot (`o.closer`, `@free_guarded`, or `nef.destroy`)
// and zeroes the slot afterwards so subsequent cleanup paths treat it as null.
func (c *fc) releaseOne(o own) {
	switch {
	case o.closer != "":
		c.f.Emit(&ir.Call{Fn: o.closer, Args: []ir.Val{o.slot}, FT: []ir.T{ir.TInt}})
	case o.direct:
		c.f.Emit(&ir.Call{Fn: "@free_guarded", Args: []ir.Val{o.slot}, FT: []ir.T{ir.TInt}})
	default:
		c.f.Emit(&ir.Call{Fn: destroyFn, Args: []ir.Val{o.slot, ir.D(o.desc)},
			FT: []ir.T{ir.TInt, ir.TInt}})
	}
	c.f.Emit(&ir.Mov{D: o.slot, S: ir.K(0), T: ir.TInt})
}

// destroyAll releases `list` in reverse declaration order and zeroes each slot.
func (c *fc) destroyAll(list []own) {
	for i := len(list) - 1; i >= 0; i-- {
		c.releaseOne(list[i])
	}
}

// releaseVal releases an overwritten or removed value `v` of reclaimable type `t`.
func (c *fc) releaseVal(v ir.Val, t check.Type) error {
	switch {
	case isHandle(t) && t.Kind != check.Thread:
		c.f.Emit(&ir.Call{Fn: closerOf(t), Args: []ir.Val{v}, FT: []ir.T{ir.TInt}})
		return nil
	case t.Kind == check.Str:
		c.f.Emit(&ir.Call{Fn: "@free_guarded", Args: []ir.Val{v}, FT: []ir.T{ir.TInt}})
		return nil
	}
	d, err := c.l.descOf(t)
	if err != nil {
		return err
	}
	c.f.Emit(&ir.Call{Fn: destroyFn, Args: []ir.Val{v, ir.D(d)}, FT: []ir.T{ir.TInt, ir.TInt}})
	return nil
}

// releaseIfAny releases `old` when `t` is reclaimable and `old != 0`.
func (c *fc) releaseIfAny(old ir.Val, t check.Type) error {
	if !reclaimable(t) {
		return nil
	}
	skip := c.f.Fresh()
	c.f.Emit(&ir.Jz{V: old, To: skip})
	if err := c.releaseVal(old, t); err != nil {
		return err
	}
	c.f.Emit(&ir.Lbl{At: skip})
	return nil
}

// freeFieldOld releases the previous value of an overwritten field unless the incoming
// handle `v` aliases the existing handle (`b.inner = b.inner`).
func (c *fc) freeFieldOld(base ir.Val, off int64, v ir.Val, vt check.Type) error {
	if !reclaimable(vt) {
		return nil
	}
	old := c.f.Temp()
	c.f.Emit(&ir.Load{D: old, Base: base, Off: int(off), T: ir.TInt})
	same := c.f.Fresh()
	c.f.Emit(&ir.Br{Op: "==", A: old, B: v, To: same, T: ir.TInt})
	if err := c.releaseIfAny(old, vt); err != nil {
		return err
	}
	c.f.Emit(&ir.Lbl{At: same})
	return nil
}

// freeNameOld releases the previous value of an overwritten local or top-level variable
// when `name` is registered as the owner of `slot` and `old != v` (skipping borrowed
// loop variables, `shared` globals, and self-assignments `r = r`).
func (c *fc) freeNameOld(slot ir.Val, name string, v ir.Val, vt check.Type) error {
	if !reclaimable(vt) || !c.ownsName(slot, name) {
		return nil
	}
	old := c.f.Temp()
	c.f.Emit(&ir.Mov{D: old, S: slot, T: ir.TInt})
	same := c.f.Fresh()
	c.f.Emit(&ir.Br{Op: "==", A: old, B: v, To: same, T: ir.TInt})
	if err := c.releaseIfAny(old, vt); err != nil {
		return err
	}
	c.f.Emit(&ir.Lbl{At: same})
	return nil
}

// ownsName reports whether `name` is registered as the owner of `slot` in `c.owns` or `l.topOwns`.
func (c *fc) ownsName(slot ir.Val, name string) bool {
	if name == "" {
		return false
	}
	for _, o := range c.owns {
		if o.name == name && o.slot == slot {
			return true
		}
	}
	for _, o := range c.l.topOwns {
		if o.name == name && o.slot == slot {
			return true
		}
	}
	return false
}

// isExclusiveReclaimable reports whether t is a single-owner heap reference or handle type
// whose ownership transfers zero-copy and requires single-release tracking (excludes value types
// including structs, and excludes immutable ref-counted strings).
func isExclusiveReclaimable(t check.Type) bool {
	return reclaimable(t) && !t.ByValue() && t.Kind != check.Str
}

// pushTakeGuard stores an exclusive handle transferred by a `take` expression or argument
// into a frame-managed slot registered in `c.held`. If a subsequent argument or container
// expansion throws before ownership is handed off (B2/B4), PushAbandon releases it once.
// Once handoff occurs, the caller zeroes the guard slot so the callee or container owns it.
func (c *fc) pushTakeGuard(v ir.Val, t check.Type) (ir.Val, bool) {
	if !isExclusiveReclaimable(t) {
		return v, false
	}
	d, err := c.l.descOf(t)
	if err != nil {
		return v, false
	}
	slot := c.f.Temp()
	c.f.Emit(&ir.Mov{D: slot, S: v, T: c.rt(t)})
	o := own{slot: slot, desc: d, closer: closerOf(t)}
	c.held = append(c.held, o)
	return slot, true
}

// argOwnedByCaller reports whether expression `src` produces an unaliased heap allocation
// owned by the caller (moved variables not consumed by a callee, fresh allocations, or
// container element detachments, excluding borrowed field reads).
func (c *fc) argOwnedByCaller(src ast.Expr, t check.Type) bool {
	if tk, ok := src.(*ast.Take); ok {
		src = tk.What
	}
	if !reclaimable(t) {
		return false
	}
	if n, ok := src.(*ast.Name); ok {
		b, ok := c.l.f.Binds[n]
		if !ok || b.Decl == nil {
			return false
		}
		return c.l.f.IsMoved(b.Decl) && !c.l.f.IsConsumed(b.Decl)
	}
	return c.fresh(src, t) || c.takenFromCell(src, t)
}

// takenFromCell reports whether `src` is a container subscript yielding a reclaimable value.
func (c *fc) takenFromCell(src ast.Expr, t check.Type) bool {
	return takenFromCellOf(c.l, src, t)
}

// takenFromField reports whether `src` is a class field read recorded in `Facts.Ownership.Taken`
// whose source field slot is zeroed upon ownership transfer.
func (c *fc) takenFromField(src ast.Expr) bool {
	return c.l.f.IsFieldTaken(unwrappedConvert(src))
}

func takenFromCellOf(l *L, src ast.Expr, t check.Type) bool {
	x, ok := src.(*ast.Index)
	if !ok || !reclaimable(t) {
		return false
	}
	bt, ok := l.f.Types[x.What]
	if !ok {
		return false
	}
	switch bt.Kind {
	case check.List, check.Dict, check.Set:
		return true
	}
	return false
}

// handsBackFresh proves whether every value-returning `return` in `name` yields a
// uniquely owned heap allocation (freshly constructed values, moved local/global names,
// detached container elements, or `Facts.Taken` class field transfers). Recursive call
// cycles and unprovable returns conservatively evaluate to `false`.
func (l *L) handsBackFresh(name string) bool {
	if v, ok := l.freshBack[name]; ok {
		return v
	}
	if l.checkingBack[name] {
		return false
	}
	l.checkingBack[name] = true
	l.freshBack[name] = false
	info, ok := l.f.Funcs[name]
	if ok && info != nil {
		l.freshBack[name] = returnsProvablyNew(l, info.Body)
	}
	delete(l.checkingBack, name)
	return l.freshBack[name]
}

// returnsProvablyNew checks every `return` statement inside `body` for unique ownership.
func returnsProvablyNew(l *L, body []ast.Stmt) bool {
	for _, s := range body {
		switch x := s.(type) {
		case *ast.Return:
			if x.Val == nil {
				continue
			}
			t, ok := l.f.Types[x.Val]
			if !ok || !reclaimable(t) {
				continue
			}
			if !l.handsBackOne(x.Val, t) {
				return false
			}
		case *ast.If:
			for _, b := range x.Bodies {
				if !returnsProvablyNew(l, b) {
					return false
				}
			}
			if x.HasElse && !returnsProvablyNew(l, x.Else) {
				return false
			}
		case *ast.While:
			if !returnsProvablyNew(l, x.Body) {
				return false
			}
		case *ast.For:
			if !returnsProvablyNew(l, x.Body) {
				return false
			}
		case *ast.Switch:
			for _, c := range x.Cases {
				if !returnsProvablyNew(l, c.Body) {
					return false
				}
			}
		case *ast.Try:
			if !returnsProvablyNew(l, x.Body) {
				return false
			}
			if x.HasCatch && !returnsProvablyNew(l, x.Catch) {
				return false
			}
		case *ast.Decl, *ast.Assign, *ast.ExprStmt, *ast.Incdec, *ast.Break, *ast.Continue:
			continue
		default:
			return false
		}
	}
	return true
}

// handsBackOne reports whether return expression `e` yields a uniquely owned heap allocation.
func (l *L) handsBackOne(e ast.Expr, t check.Type) bool {
	root := unwrappedConvert(e)
	if l.f.IsFieldTaken(root) {
		return true
	}
	switch x := root.(type) {
	case *ast.New, *ast.ListLit, *ast.MapLit, *ast.SetLit, *ast.StructLit:
		return true
	case *ast.Binary:
		return x.Op == "+" && t.Kind == check.Str
	case *ast.Index:
		return takenFromCellOf(l, root, t)
	case *ast.Name:
		b, ok := l.f.Binds[x]
		if !ok || b.Decl == nil {
			return false
		}
		if b.Decl != nil && b.Decl.Shared {
			return false // `export shared` globals live until process exit.
		}
		return l.f.IsMoved(b.Decl)
	case *ast.Call:
		ref, ok := l.f.Calls[x]
		if !ok {
			return false
		}
		if ref.Kind == check.CallEnumCtor {
			return true
		}
		if ref.Kind == check.CallStd {
			if l.f.BorrowRead[root] {
				return false // Borrow-read stdlib calls (`json.at`, `first`, etc.) return container-owned values.
			}
			return freshValue(root, true, t)
		}
		return ref.Kind == check.CallUser && reclaimable(t) && l.handsBackFresh(ref.Func)
	case *ast.Member:
		return t.Kind == check.TaggedEnum && l.f.Members[x].Kind == check.MemberEnumValue
	}
	return false
}

// fresh reports whether `e` produces a newly allocated heap block with no external owner
// (literals, `new`, string `"+"`, tagged enum constructors, non-borrow-read stdlib calls, or user calls proven by `handsBackFresh`).
func (c *fc) fresh(e ast.Expr, t check.Type) bool {
	if tk, ok := e.(*ast.Take); ok {
		e = tk.What
	}
	if m, ok := e.(*ast.Member); ok && t.Kind == check.TaggedEnum && c.l.f.Members[m].Kind == check.MemberEnumValue {
		return true
	}
	cal, ok := e.(*ast.Call)
	if !ok {
		return freshValue(e, false, t)
	}
	ref, ok := c.l.f.Calls[cal]
	if !ok {
		return false
	}
	if ref.Kind == check.CallEnumCtor {
		return true
	}
	if ref.Kind == check.CallStd {
		if c.l.f.BorrowRead[cal] {
			return false
		}
		return freshValue(e, true, t)
	}
	return reclaimable(t) && c.l.handsBackFresh(ref.Func)
}

// handedBack reports whether user call `e` returns an unaliased argument passed in by
// the caller (`Facts.Back`) where the argument itself is fresh, detached from a container,
// or moved from a local/top-level variable.
func (c *fc) handedBack(e ast.Expr) bool {
	cal, ok := e.(*ast.Call)
	if !ok {
		return false
	}
	ref, ok := c.l.f.Calls[cal]
	if !ok || ref.Kind != check.CallUser {
		return false
	}
	fn, ok := c.l.f.Funcs[ref.Func]
	if !ok {
		return false
	}
	for i, arg := range cal.Args {
		if i >= len(fn.Params) {
			break
		}
		if !c.l.f.IsBack(fn.Params[i]) {
			continue
		}
		at := c.l.f.Types[arg]
		if c.takenFromCell(arg, at) || c.fresh(arg, at) {
			return true
		}
		if n, ok := arg.(*ast.Name); ok {
			if b, ok := c.l.f.Binds[n]; ok && b.Decl != nil && b.Param == nil && c.l.f.IsMoved(b.Decl) {
				return true
			}
		}
	}
	return false
}

// claim determines whether variable declaration `x` owns `slot` for scope-exit teardown.
// Every non-shared exclusive local/global variable is registered so branch-local moves,
// exceptions prior to `take`, and post-move reassignments all maintain single-owner cleanup
// (taking from the variable zeroes its slot so cleanup becomes a no-op).
func (c *fc) claim(slot ir.Val, x *ast.Decl, t check.Type, copied bool) (own, bool) {
	if x.Shared || !reclaimable(t) {
		return own{}, false
	}
	if isExclusiveReclaimable(t) {
		d, err := c.l.descOf(t)
		if err != nil {
			return own{}, false
		}
		return own{slot: slot, desc: d, name: x.NameText, direct: false, closer: closerOf(t)}, true
	}
	if c.l.f.IsMoved(x) && !c.l.f.IsConsumed(x) {
		return own{}, false
	}
	if !copied && !c.fresh(x.Value, t) && !c.takenFromCell(x.Value, t) && !c.takenFromField(x.Value) &&
		!c.handedBack(x.Value) && !staticText(x.Value, t) && !c.movedFrom(x.Value) {
		return own{}, false
	}
	d, err := c.l.descOf(t)
	if err != nil {
		return own{}, false
	}
	return own{slot: slot, desc: d, name: x.NameText, direct: t.Kind == check.Str, closer: closerOf(t)}, true
}

// isStaticIRVal reports whether `v` is a compile-time constant or static string pool literal.
func isStaticIRVal(v ir.Val) bool {
	switch v.(type) {
	case ir.K, ir.S:
		return true
	}
	return false
}

// movedFrom reports whether `e` (after stripping any `as` conversions) names an owned variable
// whose ownership was statically moved out and not retained by a non-consuming callee.
func (c *fc) movedFrom(e ast.Expr) bool {
	n, ok := unwrappedConvert(e).(*ast.Name)
	if !ok {
		return false
	}
	b, ok := c.l.f.Binds[n]
	if !ok || b.Decl == nil || b.Param != nil || b.Decl.Shared {
		return false
	}
	return c.l.f.IsMoved(b.Decl) && !c.l.f.IsConsumed(b.Decl)
}

// staticText reports whether `e` is a static string literal (`let s:string = "abc"`).
// Static literals carry a zero-size header ignored by `@free_guarded`, allowing `s`
// to be registered as an owner so subsequent heap reassignments free replaced strings.
func staticText(e ast.Expr, t check.Type) bool {
	lit, ok := e.(*ast.Lit)
	return ok && lit.Kind == "string" && t.Kind == check.Str
}

// take registers `slot` for scope-exit teardown in the current function frame (`c.owns` and `c.held`).
func (c *fc) take(slot ir.Val, x *ast.Decl, t check.Type, copied bool) {
	if o, ok := c.claim(slot, x, t, copied); ok {
		c.owns = append(c.owns, o)
		c.held = append(c.held, o)
	}
}

// takeTop registers a top-level static slot in `l.topOwns` so it remains live across
// imported files and functions until `nef.release_top` runs at program termination.
func (c *fc) takeTop(slot ir.Val, x *ast.Decl, t check.Type, copied bool) {
	if o, ok := c.claim(slot, x, t, copied); ok {
		c.l.topOwns = append(c.l.topOwns, o)
	}
}

// reclaimable reports whether values of type `t` own a heap block or OS/runtime handle
// requiring scope-exit teardown (`object` boxes are excluded because boxed structs share
// their block with value-type variables).
func reclaimable(t check.Type) bool {
	switch t.Kind {
	case check.Class, check.Struct, check.TaggedEnum, check.List, check.Dict, check.Set, check.Str, check.Json, check.Bytes, check.Socket, check.Listener, check.Process, check.Thread:
		return true
	}
	return false
}

// freshValue reports whether expression `e` directly allocates a fresh heap block
// (`new`, container/struct literals, string `"+"`, or stdlib calls when `ref == true`).
func freshValue(e ast.Expr, ref bool, t check.Type) bool {
	switch x := e.(type) {
	case *ast.New, *ast.ListLit, *ast.MapLit, *ast.SetLit, *ast.StructLit:
		return true
	case *ast.Call:
		return ref
	case *ast.Binary:
		return x.Op == "+" && t.Kind == check.Str
	}
	return false
}

// resolve looks up identifier `x` across local lexical scopes, current-file top-level
// static slots, built-in `args`, and cross-file imported `const`/`shared` declarations.
func (c *fc) resolve(x *ast.Name) (ir.Val, error) {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if v, ok := c.scopes[i][x.Text]; ok {
			return v, nil
		}
	}
	if g, ok := c.glob[x.Text]; ok {
		return g, nil
	}
	if c.l.f.Binds[x].By == check.BindArgs {
		return c.l.args, nil
	}
	if imp, ok := c.l.f.Imported[check.NameKey(c.filePath, x.Text)]; ok && imp.Decl != nil {
		if g, ok := c.l.glob[imp.Decl]; ok {
			return g, nil
		}
	}
	return nil, fmt.Errorf("internal compiler error: unresolved symbol %s has no static slot", x.Text)
}

func (c *fc) find(name string) (ir.Val, bool) {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if v, ok := c.scopes[i][name]; ok {
			return v, true
		}
	}
	return nil, false
}

// rt maps a Nef type to its IR register class (`TFlt` for `float`, `TInt` for all others).
func (c *fc) rt(t check.Type) ir.T {
	if t.Kind == check.Float {
		return ir.TFlt
	}
	return ir.TInt
}

// expr lowers expression `e` and registers any newly allocated result in the active
// read-only-borrow window via `noteFreshValue`.
func (c *fc) expr(e ast.Expr) (ir.Val, check.Type, error) {
	if pv, ok := c.pre[e]; ok {
		delete(c.pre, e)
		return pv.v, pv.t, nil
	}
	v, t, err := c.exprAt(e)
	if err == nil {
		c.noteFreshValue(e, v, t)
	}
	return v, t, err
}

// preEvalArgs evaluates x.Args in strict source order and stores results in c.pre so
// subsequent parameter-ordered lookups read pre-evaluated slots without changing side-effect order.
func (c *fc) preEvalArgs(x *ast.Call, ref check.CallRef) error {
	if ref.ArgOrder == nil {
		return nil
	}
	if c.pre == nil {
		c.pre = map[ast.Expr]preArg{}
	}
	for _, a := range x.Args {
		v, t, err := c.expr(a)
		if err != nil {
			return err
		}
		c.pre[a] = preArg{v: v, t: t}
	}
	return nil
}

// orderedExprs returns x.Args mapped into formal parameter order via ref.ArgOrder (with nil
// entries for omitted defaulted parameters), or x.Args unchanged when ref.ArgOrder is nil.
func orderedExprs(x *ast.Call, ref check.CallRef) []ast.Expr {
	if ref.ArgOrder == nil {
		return x.Args
	}
	out := make([]ast.Expr, len(ref.ArgOrder))
	for j, idx := range ref.ArgOrder {
		if idx >= 0 && idx < len(x.Args) {
			out[j] = x.Args[idx]
		}
	}
	return out
}

func (c *fc) exprAt(e ast.Expr) (ir.Val, check.Type, error) {
	t, ok := c.l.f.Types[e]
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing resolved type for %s", describe(e))
	}
	switch x := e.(type) {
	case *ast.Lit:
		return c.lit(x, t)
	case *ast.Name:
		// First-class function reference: evaluate to the IR function symbol address.
		if key, ok := c.l.f.FuncRefs[x]; ok {
			return ir.Fn(key), t, nil
		}
		// Check local frame scopes (`this`, parameters, locals), then implicit `this` fields, then globals.
		if v, ok := c.find(x.Text); ok {
			return v, t, nil
		}
		if off, ok := c.isField(x.Text); ok {
			return c.selfField(x, off, t)
		}
		v, err := c.resolve(x)
		if err != nil {
			return nil, t, err
		}
		return v, t, nil
	case *ast.Binary:
		return c.binary(x, t)
	case *ast.Unary:
		return c.unary(x, t)
	case *ast.Take:
		return c.takeExpr(x, t)
	case *ast.Convert:
		return c.convert(x, t)
	case *ast.Test:
		return c.test(x, t)
	case *ast.New:
		return c.newObject(x, t)
	case *ast.Index:
		return c.indexRead(x, t)
	case *ast.StructLit:
		return c.structLit(x, t)
	case *ast.ListLit:
		return c.listLit(x, t)
	case *ast.MapLit:
		return c.mapLit(x, t)
	case *ast.SetLit:
		return c.setLit(x, t)
	case *ast.Call:
		return c.call(x, t)
	case *ast.Throw:
		c.markPos(x.Where())
		return nil, t, c.throwLike(x.Code, x.Msg, "@throw")
	case *ast.Exit:
		return nil, t, c.throwLike(x.Code, x.Msg, "@die")
	case *ast.Member:
		if d, ok := c.l.f.PkgValues[x]; ok {
			g, laid := c.l.glob[d]
			if !laid {
				return nil, t, fmt.Errorf("internal compiler error: exported package symbol %s has no static slot", x.NameText)
			}
			return g, t, nil
		}
		if c.l.f.Members[x].Kind == check.MemberEnumValue {
			b, ok := c.l.f.EnumVals[t.Name+"."+x.NameText]
			if !ok {
				return nil, t, fmt.Errorf("internal compiler error: missing value for enum member %s.%s", describe(x.What), x.NameText)
			}
			if t.Kind == check.TaggedEnum {
				return c.newTaggedEnumUnit(t, b)
			}
			return ir.K(b), t, nil
		}
		return c.fieldRead(x, t)
	}
	return nil, t, c.atError(e.Where(), "unsupported expression %s in this context", describe(e))
}

func (c *fc) lit(x *ast.Lit, t check.Type) (ir.Val, check.Type, error) {
	switch x.Kind {
	case "int":
		return ir.K(x.Value), t, nil
	case "byte":
		return ir.K(x.Value), t, nil
	case "float":
		f, err := strconv.ParseFloat(strings.ReplaceAll(x.Text, "_", ""), 64)
		if err != nil {
			return nil, t, fmt.Errorf("invalid float literal %s: %v", x.Text, err)
		}
		return ir.KF(math.Float64bits(f)), t, nil
	case "char":
		rs := []rune(x.Text)
		if len(rs) != 1 {
			return nil, t, fmt.Errorf("character literal %s is not a single code point", x.Text)
		}
		return ir.K(int64(rs[0])), t, nil
	case "true":
		return ir.K(1), t, nil
	case "false":
		return ir.K(0), t, nil
	case "null":
		return ir.K(0), t, nil
	case "string":
		return c.l.msg(x.Text), t, nil
	}
	return nil, t, fmt.Errorf("internal compiler error: unrecognized literal kind %s", x.Kind)
}

// structEq lowers structural equality (`a == b`) for `struct` values field by field,
// comparing strings by content (`@str_cmp`) and floats with IEEE-754 NaN semantics (`@f_order == 2`).
func (c *fc) structEq(a, b ir.Val, t check.Type) (ir.Val, error) {
	d := c.f.Temp()
	fail := c.f.Fresh()
	done := c.f.Fresh()
	for _, fi := range c.l.f.Fields[t.Name] {
		off := int(fi.Off)
		ft := fi.Typ
		va := c.f.Temp()
		vb := c.f.Temp()
		c.f.Emit(&ir.Load{D: va, Base: a, Off: off, T: c.rt(ft), Size: c.l.narrow(ft)})
		c.f.Emit(&ir.Load{D: vb, Base: b, Off: off, T: c.rt(ft), Size: c.l.narrow(ft)})
		switch ft.Kind {
		case check.Str:
			r := c.f.Temp()
			c.f.Emit(&ir.Call{D: r, HasD: true, Fn: "@str_cmp", Args: []ir.Val{va, vb},
				FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
			c.f.Emit(&ir.Br{Op: "!=", A: r, B: ir.K(0), To: fail, T: ir.TInt})
		case check.Float:
			r := c.f.Temp()
			c.f.Emit(&ir.Call{D: r, HasD: true, Fn: "@f_order", Args: []ir.Val{va, vb},
				FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
			c.f.Emit(&ir.Br{Op: "!=", A: r, B: ir.K(2), To: fail, T: ir.TInt})
		default:
			c.f.Emit(&ir.Br{Op: "!=", A: va, B: vb, To: fail, T: ir.TInt})
		}
	}
	c.f.Emit(&ir.Mov{D: d, S: ir.K(1), T: ir.TInt})
	c.f.Emit(&ir.Jump{To: done})
	c.f.Emit(&ir.Lbl{At: fail})
	c.f.Emit(&ir.Mov{D: d, S: ir.K(0), T: ir.TInt})
	c.f.Emit(&ir.Lbl{At: done})
	return d, nil
}

// freeTempsTo releases temporaries in `c.temps[from:through]` in reverse order while
// preserving entries appended at or after `through` (such as an outer result slot).
func (c *fc) freeTempsTo(from, through int) {
	for i := through - 1; i >= from; i-- {
		c.releaseOne(c.temps[i])
	}
	c.temps = append(c.temps[:from], c.temps[through:]...)
}

func (c *fc) binary(x *ast.Binary, t check.Type) (ir.Val, check.Type, error) {
	if x.Op == "&&" || x.Op == "||" {
		return c.logical(x, t)
	}
	// Open a read-only-borrow window for the two operands so temporary operand allocations
	// are freed once evaluated, while keeping any newly produced result registered in `outer`.
	outer, from := c.borrow, len(c.temps)
	through := from
	savedWin := c.stdWin
	c.borrow++
	c.stdWin = c.borrow
	defer func() {
		c.borrow = outer
		c.stdWin = savedWin
		c.freeTempsTo(from, through)
	}()
	a, at, err := c.expr(x.Left)
	if err != nil {
		return nil, t, err
	}
	b, bt, err := c.expr(x.Right)
	if err != nil {
		return nil, t, err
	}
	through = len(c.temps)
	c.borrow = outer
	c.stdWin = savedWin
	switch x.Op {
	case "==", "!=", "<", "<=", ">", ">=":
		if at.Kind == check.Struct || bt.Kind == check.Struct {
			if x.Op != "==" && x.Op != "!=" {
				return nil, t, fmt.Errorf("type %s supports only == and != comparisons, not ordering", at)
			}
			eq, err := c.structEq(a, b, at)
			if err != nil {
				return nil, t, err
			}
			if x.Op == "==" {
				return eq, t, nil
			}
			out := c.f.Temp()
			c.f.Emit(&ir.Cmp{Op: "==", D: out, A: eq, B: ir.K(0), T: ir.TInt})
			return out, t, nil
		}
		d := c.f.Temp()
		if at.Kind == check.Str && bt.Kind == check.Str {
			c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@str_cmp", Args: []ir.Val{a, b},
				FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
			out := c.f.Temp()
			c.f.Emit(&ir.Cmp{Op: x.Op, D: out, A: d, B: ir.K(0), T: ir.TInt})
			return out, t, nil
		}
		c.f.Emit(&ir.Cmp{Op: x.Op, D: d, A: a, B: b, T: c.rt(at)})
		return d, t, nil
	}
	if at.Kind == check.Str && x.Op == "+" {
		c.markPos(x.Where())
		c.guardNotNull(a)
		c.guardNotNull(b)
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@str_cat", Args: []ir.Val{a, b},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		c.noteBorrowed(d, t)
		return d, t, nil
	}
	// Guard dynamic shift counts against exceeding operand bit width (63 for `int`, 7 for `byte`).
	if x.Op == "<<" || x.Op == ">>" {
		if _, isLit := x.Right.(*ast.Lit); !isLit {
			limit := int64(63)
			if at.Kind == check.Byte {
				limit = 7
			}
			c.throwIf(">", b, ir.K(limit), codeOverflow)
		}
	}
	return c.arith(x.Op, a, b, t, x.Where())
}

// arith emits a binary arithmetic or bitwise IR instruction along with overflow and
// division-by-zero checks for signed 64-bit integer results.
func (c *fc) arith(op string, a, b ir.Val, t check.Type, at ast.Pos) (ir.Val, check.Type, error) {
	d := c.f.Temp()
	c.markPos(at)
	switch op {
	case "+", "-", "*":
		c.f.Emit(&ir.Bin{Op: op, D: d, A: a, B: b, T: c.rt(t)})
		if t.Kind == check.Int {
			c.throwIfOverflow(codeOverflow)
		}
		return d, t, nil
	case "/", "%":
		if t.Kind == check.Int {
			c.throwIfZero(b)
			c.throwIfMinDiv(b, a)
		}
		c.f.Emit(&ir.Bin{Op: op, D: d, A: a, B: b, T: c.rt(t)})
		return d, t, nil
	case "&", "|", "^", "<<", ">>":
		c.f.Emit(&ir.Bin{Op: op, D: d, A: a, B: b, T: ir.TInt})
		return d, t, nil
	}
	return nil, t, c.atError(at, "unsupported binary operator %q", op)
}

// takesOutPosition reports whether stdlib call `name` detaches and transfers ownership
// out of a container slot (`list.remove_at`, `dict.take`).
func takesOutPosition(name string) bool {
	return name == "list.remove_at" || name == "dict.take"
}

// returnKeep returns the set of owned frame variable names that must be skipped during
// `return` frame teardown so a returned handle or shared string slot is not destroyed
// or zeroed before reaching the caller.
func (c *fc) returnKeep(v ast.Expr, t check.Type) map[string]bool {
	if v == nil {
		return nil
	}
	// When returning a local `string` variable directly, skip zeroing/releasing its slot
	// (`shareText` already marked the block shared).
	if t.Kind == check.Str {
		if _, isName := unwrappedConvert(v).(*ast.Name); !isName {
			return nil
		}
		if root := chainRoot(v); root != "" {
			return map[string]bool{root: true}
		}
		return nil
	}
	if !flowsHandle(t) {
		return nil
	}
	// Ownership-transferring class field reads (`Facts.Ownership.Taken`) already cleared the source field.
	if e := unwrappedConvert(v); c.l.f.IsFieldTaken(e) {
		return nil
	}
	switch v.(type) {
	case *ast.Name, *ast.Member, *ast.Index, *ast.Convert:
		root := chainRoot(v)
		if root == "" {
			return nil
		}
		return map[string]bool{root: true}
	case *ast.Call:
		if ref, ok := c.l.f.Calls[v.(*ast.Call)]; ok && ref.Kind == check.CallStd && takesOutPosition(ref.Std) {
			return nil
		}
	}
	keep := map[string]bool{}
	for _, o := range c.owns {
		keep[o.name] = true
	}
	return keep
}

// unwrappedConvert strips nested `as` conversions and `take` wrappers to reach the underlying expression.
func unwrappedConvert(v ast.Expr) ast.Expr {
	out := v
	for {
		switch x := out.(type) {
		case *ast.Convert:
			out = x.What
		case *ast.Take:
			out = x.What
		default:
			return out
		}
	}
}

// takeExpr lowers `take <place>`. For an exclusive class field (`Facts.Ownership.Taken`),
// `fieldRead`/`selfField` loads the handle and immediately stores 0 back to the field slot.
// For an exclusive variable or `take` parameter, the handle is copied into a fresh temporary
// and the source slot is immediately zeroed so no double-free can occur on exception unwind.
func (c *fc) takeExpr(x *ast.Take, t check.Type) (ir.Val, check.Type, error) {
	if c.l.f.IsFieldTaken(x.What) {
		return c.expr(x.What)
	}
	if n, ok := x.What.(*ast.Name); ok && isExclusiveReclaimable(t) {
		src, vt, err := c.expr(n)
		if err != nil {
			return nil, t, err
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Mov{D: d, S: src, T: c.rt(vt)})
		// Zero the source local or global slot immediately so scope exit / PushAbandon sees null.
		switch src.(type) {
		case ir.L, ir.G:
			c.f.Emit(&ir.Mov{D: src, S: ir.K(0), T: ir.TInt})
		}
		return d, vt, nil
	}
	return c.expr(x.What)
}

// flowsHandle reports whether returning a handle of type `t` requires keeping its root
// container/object alive during frame teardown (`string` is excluded because `nef.destroy`
// never frees field strings).
func flowsHandle(t check.Type) bool {
	switch t.Kind {
	case check.Class, check.TaggedEnum, check.List, check.Dict, check.Set, check.Obj, check.Bytes, check.Json, check.Socket, check.Listener, check.Process, check.HttpStream, check.FileReader:
		return true
	}
	return false
}

// chainRoot walks nested member accesses, subscripts, conversions, and `take` back to their base identifier.
func chainRoot(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.Name:
			return x.Text
		case *ast.Take:
			e = x.What
		case *ast.Member:
			e = x.What
		case *ast.Index:
			e = x.What
		case *ast.Convert:
			e = x.What
		default:
			return ""
		}
	}
}

// popsTo emits `PopHandler` for all active exception-handler chain entries deeper than
// scope mark `mi` before an early jump (`return`, `break`, `continue`).
func (c *fc) popsTo(mi int) {
	for i := len(c.hands) - 1; i >= 0; i-- {
		if c.hands[i].popped || c.hands[i].mark <= mi {
			continue
		}
		c.f.Emit(&ir.PopHandler{})
		c.hands[i].popped = true
	}
}

// throw unwinds scopes up to the nearest enclosing handler in this frame and invokes `@throw`
// with built-in error `code` and its message.
func (c *fc) throw(code int) {
	msg, ok := builtinMsg[code]
	if !ok {
		msg = "built-in runtime error"
	}
	c.leaveToHandler()
	c.f.Emit(&ir.Call{Fn: "@throw", Args: []ir.Val{ir.K(int64(code)), c.l.msg(msg)}, FT: []ir.T{ir.TInt, ir.TInt}})
}

// markPos updates the thread-local runtime source location (`file:line:col`) for
// subsequent built-in or user throws, deduplicating consecutive identical positions.
func (c *fc) markPos(at ast.Pos) {
	if at.Line == 0 || c.filePath == "" || (at == c.posSet) {
		return
	}
	c.posSet = at
	c.f.Emit(&ir.SetPos{S: c.l.msg(positionText(c.filePath, at))})
}

// positionText formats a base filename and 1-based source coordinates as `file:line:col`.
func positionText(file string, at ast.Pos) string {
	if i := strings.LastIndexAny(file, "/\\"); i >= 0 {
		file = file[i+1:]
	}
	return file + ":" + strconv.Itoa(at.Line) + ":" + strconv.Itoa(at.Col)
}

// traceSite constructs stack-trace call-site metadata (`file:line:col`, caller, callee),
// or returns nil for synthesized calls without a valid source location.
func (c *fc) traceSite(x *ast.Call, callee string) *ir.CallSite {
	at := x.Where()
	if c.filePath == "" || at.Line == 0 {
		return nil
	}
	return &ir.CallSite{
		Pos:    c.l.msg(positionText(c.filePath, at)),
		Caller: c.l.msg(traceName(c.f.Name)),
		Callee: c.l.msg(traceName(callee)),
	}
}

// traceName converts an internal IR function key into a display name for stack traces
// (base filename for `nef.top.<path>`, or unqualified `Type.method` / `func` otherwise).
func traceName(key string) string {
	if rest, ok := strings.CutPrefix(key, "nef.top."); ok {
		if i := strings.LastIndexAny(rest, "/\\"); i >= 0 {
			return rest[i+1:]
		}
		return rest
	}
	return check.BareName(key)
}

// throwIfOverflow branches to `c.throw(code)` when the preceding integer arithmetic
// instruction set the signed overflow flag.
func (c *fc) throwIfOverflow(code int) {
	bad := c.f.Fresh()
	end := c.f.Fresh()
	c.f.Emit(&ir.IfOverflow{To: bad})
	c.f.Emit(&ir.Jump{To: end})
	c.f.Emit(&ir.Lbl{At: bad})
	c.throw(code)
	c.f.Emit(&ir.Lbl{At: end})
}

func (c *fc) throwIfZero(b ir.Val) {
	c.throwIf("==", b, ir.K(0), codeDivZero)
}

// throwIfMinDiv intercepts `MinInt64 / -1` and `MinInt64 % -1` with error 10021 before `idiv`.
func (c *fc) throwIfMinDiv(b, a ir.Val) {
	skip := c.f.Fresh()
	bad := c.f.Fresh()
	end := c.f.Fresh()
	c.f.Emit(&ir.Br{Op: "!=", A: b, B: ir.K(-1), To: skip, T: ir.TInt})
	c.f.Emit(&ir.Br{Op: "!=", A: a, B: ir.K(minInt64), To: skip, T: ir.TInt})
	c.f.Emit(&ir.Jump{To: bad})
	c.f.Emit(&ir.Lbl{At: skip})
	c.f.Emit(&ir.Jump{To: end})
	c.f.Emit(&ir.Lbl{At: bad})
	c.throw(codeOverflow)
	c.f.Emit(&ir.Lbl{At: end})
}

func (c *fc) logical(x *ast.Binary, t check.Type) (ir.Val, check.Type, error) {
	a, _, err := c.expr(x.Left)
	if err != nil {
		return nil, t, err
	}
	d := c.f.Temp()
	short := c.f.Fresh()
	done := c.f.Fresh()
	if x.Op == "&&" {
		c.f.Emit(&ir.Jz{V: a, To: short})
	} else {
		c.f.Emit(&ir.Jnz{V: a, To: short})
	}
	b, _, err := c.expr(x.Right)
	if err != nil {
		return nil, t, err
	}
	c.f.Emit(&ir.Mov{D: d, S: b, T: ir.TInt})
	c.f.Emit(&ir.Jump{To: done})
	c.f.Emit(&ir.Lbl{At: short})
	c.f.Emit(&ir.Mov{D: d, S: ir.K(boolOf(x.Op)), T: ir.TInt})
	c.f.Emit(&ir.Lbl{At: done})
	return d, t, nil
}

func boolOf(op string) int64 {
	if op == "&&" {
		return 0
	}
	return 1
}

func (c *fc) unary(x *ast.Unary, t check.Type) (ir.Val, check.Type, error) {
	v, vt, err := c.expr(x.What)
	if err != nil {
		return nil, t, err
	}
	d := c.f.Temp()
	switch x.Op {
	case "-":
		c.f.Emit(&ir.Neg{D: d, S: v, T: c.rt(vt)})
		return d, t, nil
	case "!":
		c.f.Emit(&ir.LNot{D: d, S: v})
		return d, t, nil
	case "~":
		c.f.Emit(&ir.Not{D: d, S: v})
		return d, t, nil
	}
	return nil, t, c.atError(x.Where(), "unsupported unary operator %q", x.Op)
}

// throwIf emits a dedicated inline check block that calls `c.throw(code)` when `a op b` holds.
func (c *fc) throwIf(op string, a, b ir.Val, code int) {
	bad := c.f.Fresh()
	end := c.f.Fresh()
	c.f.Emit(&ir.Br{Op: op, A: a, B: b, To: bad, T: ir.TInt})
	c.f.Emit(&ir.Jump{To: end})
	c.f.Emit(&ir.Lbl{At: bad})
	c.throw(code)
	c.f.Emit(&ir.Lbl{At: end})
}

// guardByte checks that `v` lies within `0..255`, throwing error code 10013 otherwise.
func (c *fc) guardByte(v ir.Val) {
	c.throwIf("<", v, ir.K(0), codeRange)
	c.throwIf(">", v, ir.K(255), codeRange)
}

// incdec lowers `i++` and `i--`: evaluates `x.What`, adds or subtracts 1 (with overflow
// checking on `int` and `0..255` range checking on `byte`), and stores the result back.
func (c *fc) incdec(x *ast.Incdec) error {
	v, vt, err := c.expr(x.What)
	if err != nil {
		return err
	}
	op := "+"
	if !x.Up {
		op = "-"
	}
	var one ir.Val = ir.K(1)
	if vt.Kind == check.Float {
		one = ir.KF(math.Float64bits(1))
	}
	at := vt
	if vt.Kind == check.Byte {
		at = check.Type{Kind: check.Int}
	}
	nv, _, err := c.arith(op, v, one, at, x.Where())
	if err != nil {
		return err
	}
	if vt.Kind == check.Byte {
		c.guardByte(nv)
	}
	return c.storeTo(x.What, nv, vt)
}

// guardNotNull throws error code 10092 when `v` is a null handle (`0`).
func (c *fc) guardNotNull(v ir.Val) {
	c.throwIf("==", v, ir.K(0), codeNull)
}

// fieldRead lowers `x.f`, guarding `base` against null and loading the field at its
// byte offset. When `Facts.Taken[x]` holds (ownership transfer of a mutable reference
// field out of a `class`), the source field slot is zeroed and registered in `noteBorrowed`.
func (c *fc) fieldRead(x *ast.Member, t check.Type) (ir.Val, check.Type, error) {
	base, bt, err := c.expr(x.What)
	if err != nil {
		return nil, t, err
	}
	off, err := c.fieldOffset(bt.Name, x.NameText)
	if err != nil {
		return nil, t, err
	}
	c.markPos(x.Where())
	c.guardNotNull(base)
	d := c.f.Temp()
	c.f.Emit(&ir.Load{D: d, Base: base, Off: int(off), T: c.rt(t), Size: c.l.narrow(t)})
	if c.l.f.IsFieldTaken(x) {
		c.f.Emit(&ir.Store{Base: base, Off: int(off), S: ir.K(0), T: ir.TInt})
		c.noteBorrowed(d, t)
	}
	return d, t, nil
}

// isField resolves an unqualified field name inside a `class` method body.
func (c *fc) isField(name string) (int64, bool) {
	if c.owner == "" {
		return 0, false
	}
	return c.l.fieldOff(c.owner, name)
}

// selfField lowers a field name written bare in a method body - it is this.thatField, and
// needs no second null guard: the call side already guarded it, and reaching here proves the
// handle is good.
func (c *fc) selfField(x *ast.Name, off int64, t check.Type) (ir.Val, check.Type, error) {
	recv, ok := c.find("this")
	if !ok {
		return nil, t, fmt.Errorf("%s is a field, but this method body has no this: the receiver did not land in slot 0", x.Text)
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Load{D: d, Base: recv, Off: int(off), T: c.rt(t), Size: c.l.narrow(t)})
	if c.l.f.IsFieldTaken(x) {
		c.f.Emit(&ir.Store{Base: recv, Off: int(off), S: ir.K(0), T: ir.TInt})
		c.noteBorrowed(d, t)
	}
	return d, t, nil
}

// fieldOffset looks up which byte a field is at; failing to find it means the front end and
// the backend disagree.
func (c *fc) fieldOffset(typeName, field string) (int64, error) {
	off, ok := c.l.fieldOff(typeName, field)
	if !ok {
		return 0, fmt.Errorf("%s has no field %s: the field table from the front end does not match", typeName, field)
	}
	return off, nil
}

// newObject lowers `new C()` and `new C(f: value, ...)`: allocate on the heap, place the
// given fields, and leave the rest at zero - a page @alloc returns has never been
// touched, so the zeroes come free.
func (c *fc) newObject(x *ast.New, t check.Type) (ir.Val, check.Type, error) {
	outer, from := c.openWindow() // As in listLit, remove field values that are handed over and release temporary reads immediately
	tag, ok := c.l.tagOf(t)
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@alloc",
		Args: []ir.Val{ir.K(c.l.f.ObjectSize(t.Name)), ir.K(tag)},
		FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	keeps := make([]ir.Val, 0, len(x.Fields))
	for _, f := range x.Fields {
		v, vt, err := c.expr(f.Value)
		if err != nil {
			return nil, t, err
		}
		// Field slots use the same account as container literals: a freshly built value goes straight in,
		// while a named or otherwise sourced value is copied; otherwise the object and that name would alias one block and value semantics would break
		v, err = c.cellValue(v, vt, f.Value)
		if err != nil {
			return nil, t, err
		}
		off, err := c.fieldOffset(t.Name, f.NameText)
		if err != nil {
			return nil, t, err
		}
		c.shareText(v, f.Value, vt) // The field shares one text block with its source
		c.f.Emit(&ir.Store{Base: d, Off: int(off), S: v, T: c.rt(vt), Size: c.l.narrow(vt)})
		keeps = append(keeps, v) // The field is the owner of this value
	}
	c.closeWindow(outer, from, keeps...)
	return d, t, nil
}

// test lowers `x is T`: only look, never touch. An empty box cannot answer a type,
// so it is simply "no" - reading the header at [null-8] would be reading a header that does not
// exist.
func (c *fc) test(x *ast.Test, t check.Type) (ir.Val, check.Type, error) {
	v, _, err := c.expr(x.What)
	if err != nil {
		return nil, t, err
	}
	want, ok := c.l.f.Tests[x]
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing requested type for %s; front end and back end disagree", describe(x))
	}
	tag, ok := c.l.tagOf(want)
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing runtime type tag for %s", want)
	}
	d := c.f.Temp()
	yes := c.f.Fresh()
	done := c.f.Fresh()
	c.f.Emit(&ir.Br{Op: "==", A: v, B: ir.K(0), To: done, T: ir.TInt})
	got := c.f.Temp()
	c.f.Emit(&ir.Load{D: got, Base: v, Off: -8, T: ir.TInt, Size: 4})
	c.f.Emit(&ir.Br{Op: "==", A: got, B: ir.K(tag), To: yes, T: ir.TInt})
	c.f.Emit(&ir.Mov{D: d, S: ir.K(0), T: ir.TInt})
	c.f.Emit(&ir.Jump{To: done})
	c.f.Emit(&ir.Lbl{At: yes})
	c.f.Emit(&ir.Mov{D: d, S: ir.K(1), T: ir.TInt})
	c.f.Emit(&ir.Lbl{At: done})
	return d, t, nil
}

// In convert, the boxing side takes its own path: boxing and unboxing are both handovers,
// the only difference being who gets one more block on the heap.
func (c *fc) convert(x *ast.Convert, t check.Type) (ir.Val, check.Type, error) {
	v, vt, err := c.expr(x.What)
	if err != nil {
		return nil, t, err
	}
	if t.Kind == check.Obj && vt.Kind != check.Obj {
		return c.box(v, vt)
	}
	if vt.Kind == check.Obj && t.Kind != check.Obj {
		c.markPos(x.Where()) // A failed unbox throws code 10011; record this as on the as expression
		return c.unbox(v, t)
	}
	if t.Kind == check.Obj || vt.Kind == check.Obj {
		// The boxing and unboxing branches above are exhaustive; a box-to-box case is rejected by the front end,
		// so reaching here means the front end and back end disagree
		return nil, t, fmt.Errorf("internal compiler error: conversion rejected by the front end reached the back end: %s to %s", vt, t)
	}
	d := c.f.Temp()
	switch {
	case t.Kind == check.Float:
		c.f.Emit(&ir.Cvt{D: d, S: v, To: ir.TFlt})
	case vt.Kind == check.Float:
		c.f.Emit(&ir.Cvt{D: d, S: v, To: ir.TInt})
	default:
		// int to byte and int to unicode only change the interpretation; the 64 bits in the slot stay unchanged
		c.f.Emit(&ir.Mov{D: d, S: v, T: ir.TInt})
	}
	// A conversion to byte must check the range at run time: unchanged 64 bits do not guarantee a value in 0..255.
	// A value already of byte type needs no check; invalid cases threw elsewhere.
	if t.Kind == check.Byte && vt.Kind != check.Byte {
		c.guardByte(d)
	}
	return d, t, nil
}

// box is boxing. A class's handle already points at a heap object carrying a type
// word, so handing it over directly works. Other types (value types, string) are just a number
// or an untagged handle in the slot, so they need a separate box block around them.
func (c *fc) box(v ir.Val, vt check.Type) (ir.Val, check.Type, error) {
	if vt.Kind == check.Obj {
		return nil, check.Type{}, fmt.Errorf("internal compiler error: %s is already boxed", vt)
	}
	switch vt.Kind {
	case check.List, check.Dict, check.Set:
		// Containers cannot be boxed by a front-end rule (unboxing must recover the generic level; one tag is not enough),
		// so reaching code generation means the front end and back end disagree
		return nil, check.Type{}, fmt.Errorf("internal compiler error: boxing rejected by the front end reached the back end: %s", vt)
	}
	tag, ok := c.l.tagOf(vt)
	if !ok {
		return nil, check.Type{}, fmt.Errorf("internal compiler error: missing runtime type tag for %s", vt)
	}
	obj := check.Type{Kind: check.Obj}
	if vt.Kind == check.Class {
		return v, obj, nil
	}
	if vt.Kind == check.Struct {
		// A struct block header already carries its own runtime type tag (written by @alloc at creation),
		// so boxing passes the same handle on; is and as read the tag and need no extra layer
		return v, obj, nil
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@alloc",
		Args: []ir.Val{ir.K(int64(c.l.f.Sizeof(vt))), ir.K(tag)},
		FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	c.f.Emit(&ir.Store{Base: d, Off: 0, S: v, T: c.rt(vt), Size: c.l.narrow(vt)})
	return d, obj, nil
}

// unbox is unboxing: check the tag first and throw code 10011 when it does not
// match; only after that is the position read as the target type. The box itself came from
// @alloc, and returning it to the heap waits for the freedom work to be wired up - for now it
// stays on the heap.
func (c *fc) unbox(v ir.Val, t check.Type) (ir.Val, check.Type, error) {
	tag, ok := c.l.tagOf(t)
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing runtime type tag for %s; cannot unbox", t)
	}
	c.guardNotNull(v)
	got := c.f.Temp()
	c.f.Emit(&ir.Load{D: got, Base: v, Off: -8, T: ir.TInt, Size: 4})
	c.throwIf("!=", got, ir.K(tag), codeUnbox)
	if t.Kind == check.Class || t.Kind == check.Struct {
		// The box holds that handle directly: for a class it is the object, for a struct the whole block
		return v, t, nil
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Load{D: d, Base: v, Off: 0, T: c.rt(t), Size: c.l.narrow(t)})
	return d, t, nil
}

func (c *fc) call(x *ast.Call, t check.Type) (ir.Val, check.Type, error) {
	ref, ok := c.l.f.Calls[x]
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing call destination")
	}
	// Standard-library errors raised inside a call (mutation during iteration, allocation failure, and so on) carry no position of their own.
	// They read the most recent position recorded here, so record this call site first.
	c.markPos(x.Where())
	if ref.Kind == check.CallValue {
		return c.callValue(x, ref, t)
	}
	if ref.Kind == check.CallEnumCtor {
		return c.callEnumCtor(x, ref, t)
	}
	// Read-only borrow functions in the standard library do not own their arguments, so temporary values
	// read from a container into an unnamed slot are released here.
	// Container mutators (add, remove, contains) are excluded: add leaves the value in the container with its own owner.
	if ref.Kind == check.CallStd && stdBorrowsArgs(ref.Std) {
		base := len(c.temps)
		saved := c.stdWin
		c.borrow++
		c.stdWin = c.borrow
		defer func() {
			c.borrow--
			c.stdWin = saved
			c.freeTemps(base)
		}()
	}
	if ref.Kind == check.CallStd && ref.Std == "console.print" {
		return nil, t, c.print(x.Args, false)
	}
	if ref.Kind == check.CallStd && ref.Std == "console.print_error" {
		return nil, t, c.print(x.Args, true)
	}
	if ref.Kind == check.CallStd && ref.Std == "console.read" {
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@read_line", FT: []ir.T{}, RT: ir.TInt})
		return d, t, nil
	}
	if ref.Kind == check.CallStd && ref.Std == "file.read" {
		p, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(p)
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@file_read", Args: []ir.Val{p},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	}
	if ref.Kind == check.CallStd && containerAction(ref.Std) {
		return c.stdContainer(x, ref, t)
	}
	if ref.Kind == check.CallStd && ref.Std == "text.to_int" {
		v, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(v)
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@str_to_int", Args: []ir.Val{v},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	}
	if ref.Kind == check.CallStd && ref.Std == "text.to_float" {
		// Return the 64-bit pattern, as for @f_sqrt: the slot already holds that number
		v, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(v)
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@str_to_float", Args: []ir.Val{v},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	}
	if ref.Kind == check.CallStd && ref.Std == "string.split" {
		m, ok := x.Callee.(*ast.Member)
		if !ok {
			return nil, t, fmt.Errorf("internal compiler error: text.split requires qualified call syntax; front end and back end disagree")
		}
		recv, _, err := c.expr(m.What)
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(recv)
		sep, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(sep)
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@str_split", Args: []ir.Val{recv, sep},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		return d, t, nil
	}
	if ref.Kind == check.CallStd && ref.Std == "number.to_string" {
		return c.numToString(x, t)
	}
	if ref.Kind == check.CallStd && strings.HasPrefix(ref.Std, "json.") {
		return c.jsonCall(x, ref, t)
	}
	if ref.Kind == check.CallStd {
		return c.stdAction(x, ref, t)
	}
	args, fts, err := c.recv(x, ref)
	if err != nil {
		return nil, t, err
	}
	rest, restT, err := c.argsOf(x.Args, ref.Func, ref.ArgOrder)
	if err != nil {
		return nil, t, err
	}
	args = append(args, rest...)
	fts = append(fts, restT...)
	d := c.f.Temp()
	var dv ir.Val = d
	has := t.Kind != check.NoRet
	if !has {
		dv = nil
	}
	c.f.Emit(&ir.Call{D: dv, HasD: has, Fn: ref.Func, Args: args, FT: fts, RT: c.rt(t), Site: c.traceSite(x, ref.Func)})
	if has {
		return d, t, nil
	}
	return nil, t, nil
}

// newTaggedEnumUnit allocates a tagged data enum block for a unit variant (`TaskState.Pending`)
// and initializes its 8-byte discriminant tag at byte offset 0.
func (c *fc) newTaggedEnumUnit(t check.Type, variantTag int64) (ir.Val, check.Type, error) {
	te, ok := c.l.f.TaggedEnums[t.Name]
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing tagged enum layout for %s", t)
	}
	typeTag, ok := c.l.tagOf(t)
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@alloc",
		Args: []ir.Val{ir.K(te.MaxSize), ir.K(typeTag)},
		FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	c.f.Emit(&ir.Store{Base: d, Off: 0, S: ir.K(variantTag), T: ir.TInt})
	return d, t, nil
}

// callEnumCtor lowers a tagged-enum payload constructor call such as
// `TaskState.Failed(code: 500, message: "timeout")` or `Option<Job>.Some(take j)`.
func (c *fc) callEnumCtor(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	te, ok := c.l.f.TaggedEnums[t.Name]
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing tagged enum layout for %s", t)
	}
	typeTag, ok := c.l.tagOf(t)
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
	}
	vName := check.SealedName(ref.Func)
	var variant *check.EnumVariantInfo
	for i := range te.Variants {
		if te.Variants[i].Name == vName {
			variant = &te.Variants[i]
			break
		}
	}
	if variant == nil {
		return nil, t, fmt.Errorf("internal compiler error: missing variant %s on tagged enum %s", vName, t)
	}

	// Evaluate payload arguments in strict source order and guard exclusive handles across
	// later arguments / allocation so mid-expression throws never leak.
	outer, from := c.openWindow()
	rawVals := make([]ir.Val, len(x.Args))
	rawTypes := make([]check.Type, len(x.Args))
	rawGuards := make([]ir.Val, len(x.Args))
	keep := make([]ir.Val, 0, len(x.Args)*2)
	for i, a := range x.Args {
		v, vt, err := c.expr(a)
		if err != nil {
			return nil, t, err
		}
		v, err = c.cellValue(v, vt, a)
		if err != nil {
			return nil, t, err
		}
		c.shareText(v, a, vt)
		if g, guarded := c.pushTakeGuard(v, vt); guarded {
			rawGuards[i] = g
			keep = append(keep, v, g)
			v = g
		} else {
			keep = append(keep, v)
		}
		rawVals[i] = v
		rawTypes[i] = vt
	}

	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@alloc",
		Args: []ir.Val{ir.K(te.MaxSize), ir.K(typeTag)},
		FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	c.f.Emit(&ir.Store{Base: d, Off: 0, S: ir.K(variant.Tag), T: ir.TInt})
	for j, fld := range variant.Fields {
		srcIdx := j
		if ref.ArgOrder != nil && j < len(ref.ArgOrder) {
			srcIdx = ref.ArgOrder[j]
		}
		if srcIdx < 0 || srcIdx >= len(rawVals) {
			continue
		}
		v := rawVals[srcIdx]
		vt := rawTypes[srcIdx]
		c.f.Emit(&ir.Store{Base: d, Off: int(fld.Off), S: v, T: c.rt(vt), Size: c.l.narrow(vt)})
		if g := rawGuards[srcIdx]; g != nil {
			c.f.Emit(&ir.Mov{D: g, S: ir.K(0), T: ir.TInt})
		}
	}
	c.closeWindow(outer, from, keep...)
	return d, t, nil
}

// recv is the receiver of a method call: it sits in the first argument slot and travels in
// rcx. An ordinary function returns an empty list, and the receiver position is
// recognised by the callee's slot 0.
func (c *fc) recv(x *ast.Call, ref check.CallRef) ([]ir.Val, []ir.T, error) {
	m, ok := x.Callee.(*ast.Member)
	if !ok || ref.Kind != check.CallUser {
		return nil, nil, nil
	}
	if ref.Recv.Kind == check.ErrT {
		// The name left of the dot is a package qualifier (`greet.twice(2)`), not a receiver;
		// this call is laid out like an ordinary function whose receiver is slot 0.
		return nil, nil, nil
	}
	v, _, err := c.expr(m.What)
	if err != nil {
		return nil, nil, err
	}
	c.guardNotNull(v)
	return []ir.Val{v}, []ir.T{ir.TInt}, nil
}

func (c *fc) args(list []ast.Expr) ([]ir.Val, []ir.T, error) {
	vals := make([]ir.Val, 0, len(list))
	kinds := make([]ir.T, 0, len(list))
	for _, a := range list {
		v, t, err := c.expr(a)
		if err != nil {
			return nil, nil, err
		}
		if v == nil {
			return nil, nil, fmt.Errorf("expected a value, but %s returns void", describe(a))
		}
		// For value types, passing an argument means making a copy: callee mutations never touch the caller value
		v, err = c.copyVal(v, t)
		if err != nil {
			return nil, nil, err
		}
		// Passing a text into that position shares one block: the shared mark makes neither
		// side return it. Without the mark, the caller's block can be taken back on the spot by
		// clear or by overwriting the position, while this call's callee is reading and writing
		// the very same address - measured: after xs.clear() inside drain(bag, bag[0]),
		// console.print(one) prints memory already returned.
		if t.Kind == check.Str {
			c.shareText(v, a, t)
		}
		vals = append(vals, v)
		kinds = append(kinds, c.rt(t))
	}
	return vals, kinds, nil
}

// argsOf is the argument list at a call site: arguments written at the call site stay as
// written, and the ones left out are filled from the callee's defaults. Where the filling
// happens matters: defaults are
// computed on the call side, not patched up by the callee on entry - the callee's parameter
// slots must already hold a value on entry and it cannot tell an argument from a stand-in. A
// literal default is the cheapest and safest: it reads nothing, so there is no case of "this
// expression is evaluated on the caller's side but reads the caller's variable of the same
// name". A default like `x:int = someOtherVariable` would first need a decision on "in which
// scope it is evaluated"; this version does not accept that form.
//
// callValue is the call made through a function value: it first takes the address out and
// then places the arguments according to that function type. An argument in a borrowed position
// is read once and returned in reverse order when this sentence ends; the other positions take no
// part in dismantling (those six value types have nothing to return), so the whole argument list
// is picked out of this sentence's ledger. Value types follow the standing rule in args: the
// callee gets its own copy.
func (c *fc) callValue(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	outer, from := c.openWindow()
	target, _, err := c.expr(x.Callee)
	if err != nil {
		return nil, t, err
	}
	// An uninitialized function slot is 0 (the default from `new C()`), so calling it would jump to address zero.
	c.markPos(x.Where())
	c.guardNotNull(target)
	vals := make([]ir.Val, 0, len(x.Args))
	kinds := make([]ir.T, 0, len(x.Args))
	guards := make([]ir.Val, len(x.Args))
	keep := []ir.Val{target}
	for i, a := range x.Args {
		v, at, err := c.expr(a)
		if err != nil {
			return nil, t, err
		}
		if v == nil {
			return nil, t, fmt.Errorf("expected a value, but %s returns void", describe(a))
		}
		v, err = c.copyVal(v, at)
		if err != nil {
			return nil, t, err
		}
		if at.Kind == check.Str {
			c.shareText(v, a, at)
		}
		if ref.Sig.IsParamTake(i) && isExclusiveReclaimable(at) {
			g, ok := c.pushTakeGuard(v, at)
			if ok {
				guards[i] = g
				keep = append(keep, v, g)
				v = g
			}
		}
		vals = append(vals, v)
		kinds = append(kinds, c.rt(at))
	}
	// All arguments succeeded: transfer ownership from caller guards to the callee right before the call (B2/B3).
	for i, g := range guards {
		if g == nil {
			continue
		}
		hand := c.f.Temp()
		c.f.Emit(&ir.Mov{D: hand, S: g, T: ir.TInt})
		c.f.Emit(&ir.Mov{D: g, S: ir.K(0), T: ir.TInt})
		vals[i] = hand
	}
	d := c.f.Temp()
	var dv ir.Val = d
	has := t.Kind != check.NoRet
	if !has {
		dv = nil
	}
	c.f.Emit(&ir.CallValue{D: dv, HasD: has, Target: target, Args: vals, FT: kinds, RT: c.rt(t)})
	c.closeWindow(outer, from, keep...)
	if !has {
		return nil, t, nil
	}
	return d, t, nil
}

func (c *fc) argsOf(list []ast.Expr, fnName string, argOrder []int) ([]ir.Val, []ir.T, error) {
	// Open a window and evaluate arguments in strict source order. Any exclusive argument bound
	// to a `take` parameter is placed in a caller-managed guard slot (c.held) immediately after
	// evaluation so a throw in a later argument frees it exactly once (B2). Once all arguments
	// succeed, each guard is copied into a handoff register and zeroed right before `ir.Call`
	// so ownership belongs solely to the callee frame (B3).
	outer, from := c.openWindow()
	fn, hasFn := c.l.f.Funcs[fnName]
	slotOfSrc := make([]int, len(list))
	for i := range slotOfSrc {
		slotOfSrc[i] = i
	}
	if argOrder != nil {
		for i := range slotOfSrc {
			slotOfSrc[i] = -1
		}
		for formal, srcIdx := range argOrder {
			if srcIdx >= 0 && srcIdx < len(slotOfSrc) {
				slotOfSrc[srcIdx] = formal
			}
		}
	}
	rawVals := make([]ir.Val, 0, len(list))
	rawKinds := make([]ir.T, 0, len(list))
	rawTypes := make([]check.Type, 0, len(list))
	rawGuards := make([]ir.Val, len(list))
	keep := make([]ir.Val, 0, len(list)*2)
	for i, a := range list {
		v, at, err := c.expr(a)
		if err != nil {
			return nil, nil, err
		}
		if v == nil {
			return nil, nil, fmt.Errorf("expected a value, but %s returns void", describe(a))
		}
		v, err = c.copyVal(v, at)
		if err != nil {
			return nil, nil, err
		}
		if at.Kind == check.Str {
			c.shareText(v, a, at)
		}
		formal := slotOfSrc[i]
		if hasFn && formal >= 0 && formal < len(fn.Params) && c.l.f.IsTakeParam(fn.Params[formal]) && isExclusiveReclaimable(at) {
			if g, ok := c.pushTakeGuard(v, at); ok {
				rawGuards[i] = g
				keep = append(keep, v, g)
				v = g
			}
		}
		rawVals = append(rawVals, v)
		rawKinds = append(rawKinds, c.rt(at))
		rawTypes = append(rawTypes, at)
		keep = append(keep, v)
	}
	if !hasFn {
		c.closeWindow(outer, from, keep...)
		return rawVals, rawKinds, nil
	}
	evalDefault := func(p *ast.Param) (ir.Val, ir.T, check.Type, error) {
		backScopes, backGlob, backPath := c.scopes, c.glob, c.filePath
		c.scopes = []map[string]ir.Val{{}}
		c.glob, c.filePath = c.l.funcGlobals[fnName], c.l.funcFile[fnName]
		v, vt, err := c.expr(p.Default)
		c.scopes, c.glob, c.filePath = backScopes, backGlob, backPath
		if err != nil {
			return nil, 0, vt, err
		}
		v, err = c.copyVal(v, vt)
		if err != nil {
			return nil, 0, vt, err
		}
		return v, c.rt(vt), vt, nil
	}
	var vals []ir.Val
	var kinds []ir.T
	var srcs []ast.Expr
	var argTypes []check.Type
	var formalGuards []ir.Val
	if argOrder != nil {
		vals = make([]ir.Val, len(fn.Params))
		kinds = make([]ir.T, len(fn.Params))
		srcs = make([]ast.Expr, len(fn.Params))
		argTypes = make([]check.Type, len(fn.Params))
		formalGuards = make([]ir.Val, len(fn.Params))
		for j, p := range fn.Params {
			srcIdx := -1
			if j < len(argOrder) {
				srcIdx = argOrder[j]
			}
			if srcIdx >= 0 && srcIdx < len(rawVals) {
				vals[j] = rawVals[srcIdx]
				kinds[j] = rawKinds[srcIdx]
				srcs[j] = list[srcIdx]
				argTypes[j] = rawTypes[srcIdx]
				formalGuards[j] = rawGuards[srcIdx]
				continue
			}
			if p.Default == nil {
				return nil, nil, fmt.Errorf("in call to %s: argument %d (%s) has no default value", fnName, j+1, p.NameText)
			}
			dv, dk, dt, err := evalDefault(p)
			if err != nil {
				return nil, nil, err
			}
			vals[j] = dv
			kinds[j] = dk
			srcs[j] = p.Default
			argTypes[j] = dt
			keep = append(keep, dv)
		}
	} else {
		vals = rawVals
		kinds = rawKinds
		argTypes = rawTypes
		formalGuards = append([]ir.Val(nil), rawGuards...)
		for i := len(vals); i < len(fn.Params); i++ {
			p := fn.Params[i]
			if p.Default == nil {
				return nil, nil, fmt.Errorf("in call to %s: argument %d (%s) has no default value", fnName, i+1, p.NameText)
			}
			dv, dk, dt, err := evalDefault(p)
			if err != nil {
				return nil, nil, err
			}
			vals = append(vals, dv)
			kinds = append(kinds, dk)
			argTypes = append(argTypes, dt)
			formalGuards = append(formalGuards, nil)
			keep = append(keep, dv)
		}
		srcs = make([]ast.Expr, len(vals))
		for i := range vals {
			if i < len(list) {
				srcs[i] = list[i]
			} else if i < len(fn.Params) {
				srcs[i] = fn.Params[i].Default
			}
		}
	}
	// Register unnamed borrowed temporaries for caller-frame cleanup; skip exclusive `take`
	// parameters because callee frame owns them from entry (B3).
	for i := range vals {
		if i >= len(fn.Params) {
			break
		}
		if c.l.f.IsTakeParam(fn.Params[i]) && isExclusiveReclaimable(argTypes[i]) {
			continue
		}
		if c.l.f.IsMoved(fn.Params[i]) {
			continue
		}
		c.takeArg(vals[i], srcs[i])
	}
	c.closeWindow(outer, from, keep...)
	// Handoff point (B2 -> B3): copy guarded handles out and zero caller guard slots right before `ir.Call`.
	for j, g := range formalGuards {
		if g == nil {
			continue
		}
		hand := c.f.Temp()
		c.f.Emit(&ir.Mov{D: hand, S: g, T: ir.TInt})
		c.f.Emit(&ir.Mov{D: g, S: ir.K(0), T: ir.TInt})
		vals[j] = hand
	}
	return vals, kinds, nil
}

// takeArg registers a holder for this position at a call site. The cases that cannot be
// registered are all let through (one extra block is a leak, not an error): the destination is
// not a frame slot (the value goes straight into a register), the expression is not a block
// created on the spot, or the type takes no part in destruction. A value-typed argument is the
// same reasoning in another shape: the args side copied a whole block for it (
// passing a value type means giving it a copy), and that block was made at this moment for
// this position; it looks the same whether a name is attached or not - inside `count(q)`, `q`
// still exists but `q` is not this copy. If the callee took it away, the Moved rule above
// already skipped it. The copy is dismantled only as itself: its text fields are the shared
// ones, and nef.destroy does not process text.
func (c *fc) takeArg(slot ir.Val, src ast.Expr) {
	if _, isSlot := slot.(ir.L); !isSlot || src == nil {
		return
	}
	t, ok := c.l.f.Types[src]
	if !ok || !reclaimable(t) {
		return
	}
	if !c.fresh(src, t) && !c.takenFromCell(src, t) && t.Kind != check.Struct {
		return
	}
	d, err := c.l.descOf(t)
	if err != nil {
		return
	}
	o := own{slot: slot, desc: d, direct: t.Kind == check.Str, closer: closerOf(t)}
	c.owns = append(c.owns, o)
	c.held = append(c.held, o)
}

// print expands console.print: each value picks its routine by type, values separated by
// one space, a newline at the end. toErr is the real console.print_error: it writes into the
// standard-error stream. The destination is not set once at the start but re-set
// before every piece written - if an argument contains another print, that inner call switches
// the destination to its own, and the outer sentence still has pieces left to write when it
// returns.
func (c *fc) print(list []ast.Expr, toErr bool) error {
	flag := int64(0)
	if toErr {
		flag = 1
	}
	sink := func(fn string, args []ir.Val, ft []ir.T) {
		c.f.Emit(&ir.Call{Fn: "@out_err", Args: []ir.Val{ir.K(flag)}, FT: []ir.T{ir.TInt}})
		c.f.Emit(&ir.Call{Fn: fn, Args: args, FT: ft})
	}
	for i, a := range list {
		if i > 0 {
			sink("@put_space", nil, nil)
		}
		v, t, err := c.expr(a)
		if err != nil {
			return err
		}
		if printable(t) {
			// Containers, boxes, structs, and classes go through the printer because their shape is only known at run time.
			txt, err := c.printVal(v, t)
			if err != nil {
				return err
			}
			sink("@put_str", []ir.Val{txt}, []ir.T{ir.TInt})
			// The text returned by the printer is freshly allocated: the characters are already written, so nobody else holds this block
			c.f.Emit(&ir.Call{Fn: "@free_guarded", Args: []ir.Val{txt}, FT: []ir.T{ir.TInt}})
			continue
		}
		routine, k := printRoutine(t)
		if routine == "" {
			return fmt.Errorf("internal compiler error: no print routine for %s", t)
		}
		if t.Kind == check.Str {
			// An empty text is allowed: it yields `null`, with the same shape as classes and containers (a null handle prints null).
			// @put_str reads two slots in the block, so a null handle cannot go to it directly; substitute a valid three-character form here.
			txt := c.f.Temp()
			isEmpty, done := c.f.Fresh(), c.f.Fresh()
			c.f.Emit(&ir.Jz{V: v, To: isEmpty})
			c.f.Emit(&ir.Mov{D: txt, S: v, T: ir.TInt})
			c.f.Emit(&ir.Jump{To: done})
			c.f.Emit(&ir.Lbl{At: isEmpty})
			c.f.Emit(&ir.Mov{D: txt, S: c.l.msg(pNull), T: ir.TInt})
			c.f.Emit(&ir.Lbl{At: done})
			sink("@put_str", []ir.Val{txt}, []ir.T{ir.TInt})
			continue
		}
		arg := v
		if k == "bits" {
			// Pass small numbers by bit pattern: the slot holds the 64 bits, so move them as an integer without touching xmm
			tmp := c.f.Temp()
			c.f.Emit(&ir.Mov{D: tmp, S: v, T: ir.TInt})
			arg = tmp
		}
		sink(routine, []ir.Val{arg}, []ir.T{ir.TInt})
	}
	sink("@put_nl", nil, nil)
	return nil
}

func printRoutine(t check.Type) (string, string) {
	switch t.Kind {
	case check.Int, check.Byte, check.Bool, check.Enum:
		if t.Kind == check.Bool {
			return "@put_bool", ""
		}
		return "@put_int", ""
	case check.Unicode:
		return "@put_char", ""
	case check.Str:
		return "@put_str", ""
	case check.Float:
		return "@put_float", "bits"
	}
	return "", ""
}

// numToString lowers `number.to_string(value)`: the basic types take the four
// value-to-text routines, while struct/class/container/box go to the printer (print.go). It
// uses the same algorithms as console.print (intChars, putFloat, and the same cat path), so
// "what gets printed" and "what gets converted to text" are the same characters - a float still
// takes shortest roundtrip and still always carries a decimal point, and a list or box prints
// the same shape on both sides. The float travels as its bit pattern: those 64 bits are what
// lie in the slot, moved as an integer, never touching xmm. Text does not accept it (
// passing a string in would only copy it uselessly).
func (c *fc) numToString(x *ast.Call, t check.Type) (ir.Val, check.Type, error) {
	v, vt, err := c.expr(x.Args[0])
	if err != nil {
		return nil, t, err
	}
	if printable(vt) {
		txt, err := c.printVal(v, vt)
		if err != nil {
			return nil, t, err
		}
		return txt, t, nil
	}
	fn := ""
	switch vt.Kind {
	case check.Int, check.Byte, check.Enum:
		fn = "@int_str"
	case check.Bool:
		fn = "@bool_str"
	case check.Unicode:
		fn = "@char_str"
	case check.Float:
		tmp := c.f.Temp()
		c.f.Emit(&ir.Mov{D: tmp, S: v, T: ir.TInt})
		v = tmp
		fn = "@float_str"
	default:
		// Both cases belong to the front end: text is rejected by the language rule (`number.to_string` does not take string),
		// and all remaining types are handled above; reaching here means the front end and back end disagree
		switch vt.Kind {
		case check.Str:
			return nil, t, fmt.Errorf("internal compiler error: number.to_string with a string argument was rejected by the front end but reached the back end")
		default:
			return nil, t, fmt.Errorf("internal compiler error: unhandled number.to_string argument type %s", vt)
		}
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: []ir.Val{v}, FT: []ir.T{ir.TInt}, RT: ir.TInt})
	return d, t, nil
}

// printable says this class of value goes to the printer (nef.print, written in
// intermediate code in print.go): it needs its shape at runtime - what a list holds and which
// type a box carries are both unknown at compile time. A `struct`, though entirely static
// fields, also goes to the printer, so that "printed to screen" and "converted to text", and
// the one inside a container and the one outside it, all come from one piece of code and cannot
// grow two shapes.
func printable(t check.Type) bool {
	switch t.Kind {
	case check.List, check.Dict, check.Set, check.Obj, check.Struct, check.Class, check.TaggedEnum, check.Json, check.Bytes, check.Socket, check.Listener, check.Process:
		return true
	}
	return false
}

// printVal returns the text a value prints to (a freshly made copy; the original block is
// untouched). A float's bits are taken first: those 64 bits are what lie in the slot, moved as
// an integer, and the printer's own @float_str moves them back.
func (c *fc) printVal(v ir.Val, t check.Type) (ir.Val, error) {
	d, err := c.l.descOf(t)
	if err != nil {
		return nil, err
	}
	arg := v
	if t.Kind == check.Float {
		arg = c.bitsOf(v, t)
	}
	out := c.f.Temp()
	c.f.Emit(&ir.Call{D: out, HasD: true, Fn: printFn, Args: []ir.Val{arg, ir.D(d)},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	return out, nil
}

// mathAction lowers the seven math members: absolute_value, floor, ceiling, round, minimum,
// maximum, power. The float side always takes the bit pattern before handing to the runtime
// (that movq moves like any other call) and takes a float back afterwards - the runtime
// routines never touch `ucomisd` (this machine faults it as an illegal instruction), and
// minimum/maximum ask @f_order's integer bit-pattern mask for direction. `math.random` is in
// this table too (the seed comes from the system's high-resolution counter, with no
// separate "set seed" switch; an empty range reports the numeric group's fallback code 10020);
// both parameters are integers, so it goes through call2.
func (c *fc) mathAction(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	// bits returns the 64-bit pattern of a float; back converts in the opposite direction.
	bits := func(v ir.Val) ir.Val {
		d := c.f.Temp()
		c.f.Emit(&ir.Mov{D: d, S: v, T: ir.TInt})
		return d
	}
	back := func(v ir.Val) ir.Val {
		d := c.f.Temp()
		c.f.Emit(&ir.Mov{D: d, S: v, T: ir.TFlt})
		return d
	}
	call1 := func(fn string, v ir.Val) ir.Val {
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: []ir.Val{v}, FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d
	}
	call2 := func(fn string, a, b ir.Val) ir.Val {
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: []ir.Val{a, b},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		return d
	}
	// The two zero-argument forms (pi and random float) must be answered before touching arguments: x.Args[0] has no value here.
	switch ref.Std {
	case "math.pi", "math.random_float":
		fn := "@f_pi"
		if ref.Std == "math.random_float" {
			fn = "@f_random_float"
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, RT: ir.TInt})
		return back(d), t, nil
	}
	if err := c.preEvalArgs(x, ref); err != nil {
		return nil, t, err
	}
	argsExpr := orderedExprs(x, ref)
	v0, t0, err := c.expr(argsExpr[0])
	if err != nil {
		return nil, t, err
	}
	switch ref.Std {
	case "math.absolute_value":
		if t0.Kind == check.Float {
			return back(call1("@f_abs", bits(v0))), t, nil
		}
		return call1("@i_abs", v0), t, nil
	case "math.floor":
		return call1("@math_floor", bits(v0)), t, nil
	case "math.ceiling":
		return call1("@math_ceil", bits(v0)), t, nil
	case "math.round":
		return call1("@math_round", bits(v0)), t, nil
	case "math.smaller", "math.larger":
		v1, _, err := c.expr(argsExpr[1])
		if err != nil {
			return nil, t, err
		}
		fn := "@i_min"
		if ref.Std == "math.larger" {
			fn = "@i_max"
		}
		if t0.Kind == check.Float {
			fn = "@f_min"
			if ref.Std == "math.larger" {
				fn = "@f_max"
			}
			return back(call2(fn, bits(v0), bits(v1))), t, nil
		}
		return call2(fn, v0, v1), t, nil
	case "math.power", "math.power_int":
		v1, _, err := c.expr(argsExpr[1])
		if err != nil {
			return nil, t, err
		}
		if ref.Std == "math.power" {
			return back(call2("@f_pow", bits(v0), bits(v1))), t, nil
		}
		return call2("@i_pow", v0, v1), t, nil
	case "math.square_root":
		return back(call1("@f_sqrt", bits(v0))), t, nil
	case "math.sine":
		return back(call1("@f_sine", bits(v0))), t, nil
	case "math.cosine":
		return back(call1("@f_cosine", bits(v0))), t, nil
	case "math.natural_log":
		return back(call1("@f_natural_log", bits(v0))), t, nil
	case "math.tangent":
		return back(call1("@f_tangent", bits(v0))), t, nil
	case "math.arctangent":
		return back(call1("@f_arctangent", bits(v0))), t, nil
	case "math.log_base_10":
		return back(call1("@f_log_base_10", bits(v0))), t, nil
	case "math.exponential":
		return back(call1("@f_exponential", bits(v0))), t, nil
	case "math.sign":
		// The three-way answer is integer-shaped, so the float path also returns an integer
		if t0.Kind == check.Float {
			return call1("@f_sign", bits(v0)), t, nil
		}
		return call1("@i_sign", v0), t, nil
	case "math.set_seed":
		// Only the run-time position state changes; no value is returned
		c.f.Emit(&ir.Call{Fn: "@set_seed", Args: []ir.Val{v0}, FT: []ir.T{ir.TInt}})
		return nil, t, nil
	case "math.random":
		v1, _, err := c.expr(argsExpr[1])
		if err != nil {
			return nil, t, err
		}
		return call2("@i_random", v0, v1), t, nil
	}
	return nil, t, fmt.Errorf("unsupported standard library call %s in backend", ref.Std)
}

// osAction lowers path, environment, the write-and-directory members of
// file, time.sleep and the regular_expression group. They are all NAMED-FUNCTION
// style: every parameter is in the argument list and the
// `path`/`environment`/`file`/`regular_expression` left of the dot is a group name, not a value
// (same reasoning as the math members, so they too must be recognised from the name table
// before any argument is touched). Parameters are always text and get a 10092 guard before use
// - `environment.get(null)` and `null.length()` are the same mistake and should not have to
// meet it inside a system call or the matcher. environment.set, file.write, file.append and
// file.remove return nothing, so those emit no destination slot. file.exists asks simply "is it
// there" and answers like path.exists, so it emits the same @path_exists.
func (c *fc) osAction(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	fn := map[string]string{
		"path.join":                     "@path_join",
		"path.file_name":                "@path_file_name",
		"path.extension":                "@path_extension",
		"path.exists":                   "@path_exists",
		"file.exists":                   "@path_exists",
		"environment.get":               "@env_get",
		"environment.set":               "@env_set",
		"environment.unset":             "@env_unset",
		"environment.current_directory": "@env_cwd",
		"environment.names":             "@env_names",
		"file.write":                    "@file_write",
		"file.append":                   "@file_append",
		"file.remove":                   "@file_remove",
		"file.size":                     "@file_size",
		"file.modified":                 "@file_modified",
		"file.is_readonly":              "@file_readonly",
		"file.list_names":               "@file_list",
		"file.list_names_paths":         "@file_list",
		"file.read_bytes_from":          "@file_read_from",
		"file.write_at":                 "@file_write_at",
		"file.read_bytes":               "@file_read_bytes",
		"file.write_bytes":              "@file_write_bytes",
		"file.open_lines":               "@file_open_lines",
		"file.make_directory":           "@file_mkdir",
		"file.is_directory":             "@file_is_dir",
		"file.rename":                   "@file_rename",
		"file.remove_directory":         "@file_rmdir",
		"file.copy":                     "@file_copy",
		"file.ensure_directories":       "@file_mkdirs",
		"file.list_names_tree":          "@file_walk",
		"file.remove_tree":              "@file_remove_tree",
		"path.directory_name":           "@path_dir",
		"path.is_absolute":              "@path_abs",
		"environment.change_directory":  "@env_chdir",
		"time.utc_offset":               "@tz_offset",
		"time.sleep":                    "@sleep",
		"regular_expression.matches":    "@regex_match",
		"regular_expression.find":       "@regex_find",
		"regular_expression.replace":    "@regex_replace",
		"regular_expression.split":      "@regex_split",
	}[ref.Std]
	if fn == "" {
		return nil, t, fmt.Errorf("unsupported standard library call %s in backend", ref.Std)
	}
	// The two directory calls share one routine: the trailing flag selects names versus full paths.
	// Reading bytes from an offset also uses a trailing argument: only lowering can assign the type tag for `list<byte>`;
	// with `bytes` there is a single shape, so that argument is no longer needed.
	var mark ir.Val
	switch ref.Std {
	case "file.list_names":
		mark = ir.K(0)
	case "file.list_names_paths":
		mark = ir.K(1)
	}
	if err := c.preEvalArgs(x, ref); err != nil {
		return nil, t, err
	}
	var args []ir.Val
	for _, e := range orderedExprs(x, ref) {
		v, _, err := c.expr(e)
		if err != nil {
			return nil, t, err
		}
		if v == nil {
			return nil, t, fmt.Errorf("expected a value, but %s returns void", describe(e))
		}
		// Null checks apply only to reference arguments: the 0 in `file.read_bytes_from(p, 0, 4096)` is an offset, not a null handle.
		if et, ok := c.l.f.Types[e]; ok && !et.ByValue() {
			c.guardNotNull(v)
		}
		args = append(args, v)
	}
	if mark != nil {
		args = append(args, mark)
	}
	fts := make([]ir.T, len(args))
	for i := range fts {
		fts[i] = ir.TInt
	}
	if t.Kind == check.NoRet {
		c.f.Emit(&ir.Call{Fn: fn, Args: args, FT: fts})
		return nil, t, nil
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: args, FT: fts, RT: ir.TInt})
	return d, t, nil
}

// netAction lowers the three group functions that return a handle: `net.connect(address,
// port, timeout_ms)`, `net.listen(port)` and `process.start(command line)`.
// All three return an operating-system handle rather than a heap block, so holder registration
// goes through `claim` (the closer field) and at the end of scope each emits its own teardown.
// Arguments are all read-only borrows: the address text
// and the command line are each converted to wide characters once by the runtime.
func (c *fc) netAction(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	fn := "@net_connect"
	switch ref.Std {
	case "net.listen":
		fn = "@net_listen"
	case "process.start":
		fn = "@proc_start"
	}
	if err := c.preEvalArgs(x, ref); err != nil {
		return nil, t, err
	}
	var args []ir.Val
	for _, e := range orderedExprs(x, ref) {
		if e == nil {
			args = append(args, ir.K(0))
			continue
		}
		v, vt, err := c.expr(e)
		if err != nil {
			return nil, t, err
		}
		if v == nil {
			return nil, t, fmt.Errorf("expected a value, but %s returns void", describe(e))
		}
		if !vt.ByValue() {
			c.guardNotNull(v)
		}
		args = append(args, v)
	}
	// The address argument of net.listen is optional: omitting it passes 0, which the runtime reads as 0.0.0.0.
	// This follows the same omit-passes-zero rule as httpAction; defaults are not evaluated here, only a sentinel is passed.
	if fn == "@net_listen" && len(args) == 1 {
		args = append(args, ir.K(0))
	}
	fts := make([]ir.T, len(args))
	for i := range fts {
		fts[i] = ir.TInt
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: args, FT: fts, RT: ir.TInt})
	return d, t, nil
}

// processRun lowers process.run(command_line, working_dir = "") to one call into the runtime.
// The runtime writes the exit code and the two captured byte blocks into a freshly allocated
// ProcessResult block; like httpAction, this function owns only the block and returns it to the
// caller, whose lexical scope becomes its owner.
func (c *fc) processRun(x *ast.Call, t check.Type) (ir.Val, check.Type, error) {
	ref := c.l.f.Calls[x]
	if err := c.preEvalArgs(x, ref); err != nil {
		return nil, t, err
	}
	var args []ir.Val
	for _, e := range orderedExprs(x, ref) {
		if e == nil {
			args = append(args, ir.K(0))
			continue
		}
		v, vt, err := c.expr(e)
		if err != nil {
			return nil, t, err
		}
		if v == nil {
			return nil, t, fmt.Errorf("expected a value, but %s returns void", describe(e))
		}
		// An empty working directory is allowed and is handled by the runtime; only a null
		// handle is refused here, the same as every other text position.
		if !vt.ByValue() {
			c.guardNotNull(v)
		}
		args = append(args, v)
	}
	// An omitted trailing position means "inherit the caller's current directory"; the runtime
	// reads a null pointer there instead of converting an empty text.
	if len(args) == 1 {
		args = append(args, ir.K(0))
	}
	tag, ok := c.l.tagOf(t)
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@alloc",
		Args: []ir.Val{ir.K(c.l.f.BlockSize(t)), ir.K(tag)},
		FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	c.f.Emit(&ir.Call{Fn: "@proc_run", Args: append(args, d),
		FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}})
	return d, t, nil
}

// processExec lowers process.exec(path, args = [], timeout_ms = 0) to @proc_exec.
func (c *fc) processExec(x *ast.Call, t check.Type) (ir.Val, check.Type, error) {
	ref := c.l.f.Calls[x]
	if err := c.preEvalArgs(x, ref); err != nil {
		return nil, t, err
	}
	var pathV, argsV, msV ir.Val = ir.K(0), ir.K(0), ir.K(0)
	for i, e := range orderedExprs(x, ref) {
		if e == nil {
			continue
		}
		v, vt, err := c.expr(e)
		if err != nil {
			return nil, t, err
		}
		if v == nil {
			return nil, t, fmt.Errorf("expected a value, but %s returns void", describe(e))
		}
		if !vt.ByValue() {
			c.guardNotNull(v)
		}
		switch i {
		case 0:
			pathV = v
		case 1:
			argsV = v
		case 2:
			msV = v
		}
	}
	tag, ok := c.l.tagOf(t)
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@proc_exec", Args: []ir.Val{pathV, argsV, msV, ir.K(tag)},
		FT: []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
	return d, t, nil
}

// threadAction lowers thread.start(function, argument). It differs from the three above in two
// places. The first position wants the entry address of that function: the checker records a
// written function name in FuncRefs, so c.expr yields ir.Fn(canonical name), which the emit step
// turns into one lea, while an fn name yields the address sitting in its own slot - either way a
// 64-bit number the runtime does not distinguish. The second position is given away, not borrowed
// read-only: the original name is void from that moment (the checker has booked it in Moved), so
// this stretch lifts the values produced along the way out of the "returned at the end of this
// sentence" ledger - otherwise there would be two holders, one dismantling at the sentence's end
// and another when that thread finishes. The handle itself is registered through claim, with
//
// timeFormatUtc expands a literal pattern at compile time into existing runtime calls:
// @time_parts splits the seconds into a built-in Calendar block, each token reads a field,
// @int_str plus @str_pad pads it, and the pieces are joined with @str_cat. Literal bytes are
// joined in as one text. A non-literal pattern is refused here as a backstop - the checker
// already rejects it.
func (c *fc) timeFormatUtc(x *ast.Call, t check.Type) (ir.Val, check.Type, error) {
	ref := c.l.f.Calls[x]
	if err := c.preEvalArgs(x, ref); err != nil {
		return nil, t, err
	}
	argsExpr := orderedExprs(x, ref)
	sec, _, err := c.expr(argsExpr[0])
	if err != nil {
		return nil, t, err
	}
	lit, ok := argsExpr[1].(*ast.Lit)
	if !ok || lit.Kind != "string" {
		return nil, t, fmt.Errorf("time.format_utc requires a string literal format")
	}
	pattern := lit.Text

	// Build the built-in Calendar: size and type tag come from the built-in table in c.l.f, as for time.calendar.
	calType := check.Type{Kind: check.Struct, Name: "Calendar"}
	tag, ok := c.l.tagOf(calType)
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing runtime type tag for Calendar")
	}
	block := c.f.Temp()
	c.f.Emit(&ir.Call{D: block, HasD: true, Fn: "@alloc",
		Args: []ir.Val{ir.K(c.l.f.BlockSize(calType)), ir.K(tag)},
		FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	c.f.Emit(&ir.Call{Fn: "@time_parts", Args: []ir.Val{sec, block}, FT: []ir.T{ir.TInt, ir.TInt}})

	// Start with an empty text, using a static empty string from the text pool.
	result := c.f.Temp()
	c.f.Emit(&ir.Mov{D: result, S: c.l.msg(""), T: ir.TInt})

	cat := func(piece ir.Val) {
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@str_cat", Args: []ir.Val{result, piece},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		result = d
	}

	// Token to (field offset, width): yyyy is four digits; all other fields are two.
	tokens := []struct {
		text  string
		off   int32
		width int64
	}{
		{"yyyy", 0, 4}, {"MM", 8, 2}, {"dd", 16, 2},
		{"HH", 24, 2}, {"mm", 32, 2}, {"ss", 40, 2},
	}
	concatLiteral := func(s string) {
		if s == "" {
			return
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Mov{D: d, S: c.l.msg(s), T: ir.TInt})
		cat(d)
	}
	emitField := func(off int32, width int64) {
		v := c.f.Temp()
		c.f.Emit(&ir.Load{D: v, Base: block, Off: int(off), T: ir.TInt})
		n := c.f.Temp()
		c.f.Emit(&ir.Call{D: n, HasD: true, Fn: "@int_str", Args: []ir.Val{v},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		// Negative years are printed literally: padding -1 as 00-1 would change it, and the documented behavior is literal output.
		// Both branches write into one preallocated temporary and concatenate after the branch:
		// concatenating inside a branch would leave result pointing to a temporary defined on only one path at the join.
		if off == 0 {
			neg, doneYear := c.f.Fresh(), c.f.Fresh()
			piece := c.f.Temp()
			c.f.Emit(&ir.Br{Op: "<", A: v, B: ir.K(0), To: neg, T: ir.TInt})
			paddedYear := c.f.Temp()
			c.f.Emit(&ir.Call{D: paddedYear, HasD: true, Fn: "@str_pad",
				Args: []ir.Val{n, ir.K(width), c.l.msg("0"), ir.K(0)},
				FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
			c.f.Emit(&ir.Mov{D: piece, S: paddedYear, T: ir.TInt})
			c.f.Emit(&ir.Jump{To: doneYear})
			c.f.Emit(&ir.Lbl{At: neg})
			c.f.Emit(&ir.Mov{D: piece, S: n, T: ir.TInt})
			c.f.Emit(&ir.Lbl{At: doneYear})
			cat(piece)
			return
		}
		// @str_pad(text, width, fill, mode=0 pads on the left)
		padded := c.f.Temp()
		c.f.Emit(&ir.Call{D: padded, HasD: true, Fn: "@str_pad",
			Args: []ir.Val{n, ir.K(width), c.l.msg("0"), ir.K(0)},
			FT:   []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
		cat(padded)
	}

	run := ""
	for i := 0; i < len(pattern); {
		matched := ""
		for _, tk := range tokens {
			if strings.HasPrefix(pattern[i:], tk.text) {
				matched = tk.text
				concatLiteral(run)
				run = ""
				emitField(tk.off, tk.width)
				i += len(tk.text)
				break
			}
		}
		if matched == "" {
			run += pattern[i : i+1]
			i++
		}
	}
	concatLiteral(run)
	return result, t, nil
}

// threadAction lowers `thread.start(function, argument)`: the handle is an entry in the
// thread table, and the second argument is given away rather than borrowed read-only.
func (c *fc) threadAction(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	if ref.ArgOrder != nil {
		if c.pre == nil {
			c.pre = map[ast.Expr]preArg{}
		}
		argIdx := -1
		if len(ref.ArgOrder) > 1 {
			argIdx = ref.ArgOrder[1]
		}
		for i, a := range x.Args {
			var restore func()
			if i == argIdx {
				restore = c.noBorrow()
			}
			v, vt, err := c.expr(a)
			if restore != nil {
				restore()
			}
			if err != nil {
				return nil, t, err
			}
			c.pre[a] = preArg{v: v, t: vt}
		}
	}
	argsExpr := orderedExprs(x, ref)
	target, vt, err := c.expr(argsExpr[0])
	if err != nil {
		return nil, t, err
	}
	if target == nil {
		return nil, t, fmt.Errorf("expected a value, but %s returns void", describe(argsExpr[0]))
	}
	if vt.Kind != check.FuncVal && vt.Kind != check.FuncT {
		return nil, t, fmt.Errorf("thread.start requires a function as the first argument, got %s", vt)
	}
	back := c.noBorrow()
	arg, at, err := c.expr(argsExpr[1])
	if err != nil {
		back()
		return nil, t, err
	}
	back()
	if arg == nil {
		return nil, t, fmt.Errorf("expected a value, but %s returns void", describe(argsExpr[1]))
	}
	if !at.ByValue() {
		c.guardNotNull(arg)
	}
	guard, guarded := c.pushTakeGuard(arg, at)
	d := c.f.Temp()
	c.shareText(arg, argsExpr[1], at)
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@thread_start", Args: []ir.Val{target, guard},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	if guarded {
		c.f.Emit(&ir.Mov{D: guard, S: ir.K(0), T: ir.TInt})
	}
	return d, t, nil
}

// httpAction lowers the three members: the primitive `http.request(method, url, headers,
// bytes, timeout_ms, ignore_cert_error, max_body_bytes)` and its two wrappers `http.get(url,
// timeout_ms)` and `http.post(url, bytes, timeout_ms)`. One request is laid out as a straight line by five runtime routines
// (that table is at the top of internal/runtime/http.go) and the order is deliberate:
// @http_begin goes first and asks the system all seven steps inside it - if it fails, the
// `Response` block has not been created yet, so nothing registered is in hand when the throw
// leaves. Only after success does @alloc take the block (only lowering knows its size and type
// word, the same trick as time.calendar), and the following three each write what they learned
// into their own field. The header list and the body are allocated inside those runtime
// routines and land directly in the fields, so this side has no intermediate value to register;
// at the end of the sentence the block itself is what gets dismantled, by recursion over
// the runtime type descriptor table (the headers and body two slots belong to it). The two wrappers pass 0 in the
// method, headers and two switch positions: seeing 0 for the method, the runtime picks GET or
// POST by "is there a body", and 0 for the headers adds none. Omitted trailing arguments are
// filled with 0 on this side (the checker only lets a caller omit positions that carry a default,
// see omitsOnlyDefaults in internal/check/expr.go). Arguments are all read-only borrows: the URL,
// the headers and the body are each read once by the system.
func (c *fc) httpAction(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	// Lower arguments in written order: when an expression contains a call, that order is the execution order.
	if err := c.preEvalArgs(x, ref); err != nil {
		return nil, t, err
	}
	argsExpr := orderedExprs(x, ref)
	vals := make([]ir.Val, len(argsExpr))
	kinds := make([]check.Type, len(argsExpr))
	has := make([]bool, len(argsExpr))
	for i, ax := range argsExpr {
		if ax == nil {
			continue
		}
		v, vt, err := c.expr(ax)
		if err != nil {
			return nil, t, err
		}
		vals[i], kinds[i], has[i] = v, vt, true
	}

	// Writing a tree in the body position: the whole tree renders to one text first, and that
	// text becomes a byte block. @http_begin stops using the block once it has been sent, so both
	// blocks are returned in this sentence and nobody is made their holder.
	bodySlot := -1
	switch ref.Std {
	case "http.post":
		bodySlot = 1
	case "http.request":
		bodySlot = 2
	}
	var sentBody ir.Val
	if bodySlot >= 0 && bodySlot < len(kinds) && has[bodySlot] && kinds[bodySlot].Kind == check.Json {
		ensureJSON(c.l)
		txt := c.f.Temp()
		c.f.Emit(&ir.Call{D: txt, HasD: true, Fn: fnJSONRender, Args: []ir.Val{vals[bodySlot]},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		block := c.f.Temp()
		c.f.Emit(&ir.Call{D: block, HasD: true, Fn: "@str_to_bytes", Args: []ir.Val{txt},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		c.f.Emit(&ir.Call{Fn: "@free_guarded", Args: []ir.Val{txt}, FT: []ir.T{ir.TInt}})
		vals[bodySlot] = block
		sentBody = block
		// @http_begin can throw on a bad URL, timeout, and so on; on that path this statement never reaches @free_guarded.
		// Register the block in the current frame temporary account: frame exit and exception cleanup both release it.
		// On success, free it and set the slot to null so frame cleanup sees a null handle and will not double-free.
		if d, err := c.l.descOf(check.Type{Kind: check.Bytes, Name: "bytes"}); err == nil {
			c.temps = append(c.temps, own{slot: block, desc: d})
		}
	}

	var url, send, method, headers, ignoreV, maxV ir.Val = ir.K(0), ir.K(0), ir.K(0), ir.K(0), ir.K(0), ir.K(0)
	var ms ir.Val = ir.K(30000)
	switch ref.Std {
	case "http.get": // (url, headers, timeout_ms)
		url = vals[0]
		if len(vals) > 1 && has[1] {
			headers = vals[1]
		}
		if len(vals) > 2 && has[2] {
			ms = vals[2]
		}
		if !kinds[0].ByValue() {
			c.guardNotNull(url)
		}
	case "http.post": // (url, body, headers, timeout_ms)
		url, send = vals[0], vals[1]
		if len(vals) > 2 && has[2] {
			headers = vals[2]
		}
		if len(vals) > 3 && has[3] {
			ms = vals[3]
		}
		if !kinds[0].ByValue() {
			c.guardNotNull(url)
		}
		if !kinds[1].ByValue() {
			c.guardNotNull(send)
		}
	default: // http.request: (method, url, body = null, headers = [], timeout_ms = 30000, ignore_cert, response_limit)
		method, url = vals[0], vals[1]
		if !kinds[0].ByValue() {
			c.guardNotNull(method)
		}
		if !kinds[1].ByValue() {
			c.guardNotNull(url)
		}
		if len(vals) > 2 && has[2] {
			send = vals[2]
		}
		if len(vals) > 3 && has[3] {
			headers = vals[3]
		}
		if len(vals) > 4 && has[4] {
			ms = vals[4]
		}
		if len(vals) > 5 && has[5] {
			ignoreV = vals[5]
		}
		if len(vals) > 6 && has[6] {
			maxV = vals[6]
		}
	}

	tag, ok := c.l.tagOf(t)
	if !ok {
		return nil, t, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
	}
	c.f.Emit(&ir.Call{Fn: "@http_begin", Args: []ir.Val{url, send, ms, method, headers, ignoreV, maxV},
		FT: []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt, ir.TInt, ir.TInt, ir.TInt}})
	if sentBody != nil {
		c.f.Emit(&ir.Call{Fn: "@free_guarded", Args: []ir.Val{sentBody}, FT: []ir.T{ir.TInt}})
		c.f.Emit(&ir.Mov{D: sentBody, S: ir.K(0), T: ir.TInt}) // Leave a null handle for frame cleanup
	}
	// All four positions are read once - the URL is cracked into state cells, the body goes out
	// with the send, the headers are appended line by line, the method is compared and handed to the
	// system - so a block created on the spot in one of them is returned by the read-only-borrow
	// window opened at the top of call, the same route every other standard-library group takes
	// (noteFreshValue).
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@alloc",
		Args: []ir.Val{ir.K(c.l.f.BlockSize(t)), ir.K(tag)},
		FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	for _, fn := range []string{"@http_status", "@http_headers", "@http_body"} {
		c.f.Emit(&ir.Call{Fn: fn, Args: []ir.Val{d}, FT: []ir.T{ir.TInt}})
	}
	c.f.Emit(&ir.Call{Fn: "@http_close"})
	return d, t, nil
}

// httpStreamAction lowers `http.stream(url, headers?, timeout_ms?)`. The runtime opens the
// request exactly as http.get does (including header validation and WinHTTP error mapping)
// but stops before reading the body, then transfers the three system handles into a
// generational table slot. The returned value owns that slot until close() or scope exit.
func (c *fc) httpStreamAction(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	if err := c.preEvalArgs(x, ref); err != nil {
		return nil, t, err
	}
	var url, headers ir.Val = ir.K(0), ir.K(0)
	var ms ir.Val = ir.K(30000)
	for i, ax := range orderedExprs(x, ref) {
		if ax == nil {
			continue
		}
		v, vt, err := c.expr(ax)
		if err != nil {
			return nil, t, err
		}
		switch i {
		case 0:
			url = v
			if !vt.ByValue() {
				c.guardNotNull(url)
			}
		case 1:
			headers = v
		case 2:
			ms = v
		}
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@http_stream_begin",
		Args: []ir.Val{url, headers, ms}, FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}, RT: ir.TInt})
	return d, t, nil
}

// textFunc lowers the seven conversions hanging on the group name: reading and writing with
// a radix, the byte-table pair, the base64 pair, the JSON escaping one, and the one that reads
// base64 into `bytes`. Parameters are all read-only borrows (the standard library keeps
// no value) and what comes back is freshly made - the reading members create a new object from
// the text or byte table passed in, the writing members create new text, and the handle passed
// in is not touched in any position.
func (c *fc) textFunc(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	fn := map[string]string{
		"text.to_int_in_base":      "@str_int_base",
		"number.to_string_in_base": "@num_str_base",
		"text.from_bytes":          "@bytes_str",
		"text.to_base64":           "@b64_encode",
		"text.from_base64":         "@b64_decode",
		"text.escape_json":         "@str_json_escape",
		"bytes.from_base64":        "@bytes_b64_decode",
		"bytes.deflate_compress":   "@bytes_deflate_compress",
		"bytes.deflate_decompress": "@bytes_deflate_decompress",
		"bytes.gzip_compress":      "@bytes_gzip_compress",
		"bytes.gzip_decompress":    "@bytes_gzip_decompress",
	}[ref.Std]
	if fn == "" {
		return nil, t, fmt.Errorf("unsupported standard library call %s in backend", ref.Std)
	}
	if err := c.preEvalArgs(x, ref); err != nil {
		return nil, t, err
	}
	var args []ir.Val
	for _, e := range orderedExprs(x, ref) {
		v, vt, err := c.expr(e)
		if err != nil {
			return nil, t, err
		}
		if v == nil {
			return nil, t, fmt.Errorf("expected a value, but %s returns void", describe(e))
		}
		if !vt.ByValue() {
			c.guardNotNull(v)
		}
		args = append(args, v)
	}
	fts := make([]ir.T, len(args))
	for i := range fts {
		fts[i] = ir.TInt
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: args, FT: fts, RT: ir.TInt})
	return d, t, nil
}

// stdAction lowers the actions hanging on text and list: case, trimming, searching,
// replacing, slicing by code point, splitting into a code point list, joining a list into text.
// An unrecognised group name (`math.*`, `path.*`, file's writes, `regular_expression.*`) is
// rejected by name at the entry with "this version cannot do it yet" and no half-finished
// product is emitted - the table is consulted before the arguments are touched because in
// `math.absolute_value(-7)` the left of the dot is a group name, not a value, and lowering it
// as a receiver would produce an error message with no subject. Member style (`s.trim()`)
// keeps its receiver left of the dot and out of the argument list; named style
// (`text.join(list, sep)`) keeps both in the list. Both are READ-ONLY BORROWS, so copyVal is
// not called here: what returns is a freshly made block, the original is untouched, and there
// is nothing to protect by copying first. A borrowed text may be empty, so every one of them
// gets a 10092 empty-handle guard before use; the two indices in `s.slice(1, 3)` are integers
// and outside that rule, so which positions are text is recorded in a table by position rather
// than inferred from types inside the loop.
func (c *fc) stdAction(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	switch ref.Std {
	case "math.absolute_value", "math.floor", "math.ceiling", "math.round", "math.smaller", "math.larger", "math.power", "math.power_int", "math.square_root", "math.random",
		"math.pi", "math.sine", "math.cosine", "math.natural_log", "math.random_float",
		"math.tangent", "math.arctangent", "math.log_base_10", "math.exponential", "math.sign", "math.set_seed":
		return c.mathAction(x, ref, t)
	case "text.to_int_in_base", "number.to_string_in_base", "text.from_bytes", "text.to_base64", "text.from_base64", "text.escape_json", "bytes.from_base64",
		"bytes.deflate_compress", "bytes.deflate_decompress", "bytes.gzip_compress", "bytes.gzip_decompress":
		return c.textFunc(x, ref, t)
	case "time.now", "time.elapsed":
		// These two take no arguments and return an integer and a float respectively (floats return in xmm0; the emitter recognizes RT).
		d := c.f.Temp()
		rt := ir.TInt
		fn := "@time_now"
		if ref.Std == "time.elapsed" {
			rt, fn = ir.TFlt, "@time_elapsed"
		}
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, RT: rt})
		return d, t, nil
	case "time.calendar":
		// The block is built here (size and type tag come from the built-in field table) and @time_parts writes seven integers at
		// offsets 0, 8, ... 48. The block is fresh, so a receiving name is registered as its owner;
		// an unclaimed one (`time.calendar(t);` as a statement) is destroyed at the end of the statement
		sec, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		tag, ok := c.l.tagOf(t)
		if !ok {
			return nil, t, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@alloc",
			Args: []ir.Val{ir.K(c.l.f.BlockSize(t)), ir.K(tag)},
			FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		c.f.Emit(&ir.Call{Fn: "@time_parts", Args: []ir.Val{sec, d}, FT: []ir.T{ir.TInt, ir.TInt}})
		return d, t, nil
	case "time.format_utc":
		// The format must be a literal: expand tokens into @str_cat calls at compile time and use existing routines for blocks and padding,
		// rather than writing a separate run-time formatter. Seconds are split into a built-in Calendar as in time.calendar
		// and read by field offset. A non-literal format is rejected by the checker (see check/expr.go).
		return c.timeFormatUtc(x, t)
	case "thread.start":
		// `thread.start(function, argument)`: it returns a thread handle with the same shape as the three calls above
		// (the value is an index in the run-time table), but the second argument is moved, not read-only borrowed —
		// see threadAction.
		return c.threadAction(x, ref, t)
	case "net.connect", "net.listen", "process.start":
		// The three group functions net.connect, net.listen, and process.start take integers and text and return OS-owned handles.
		// Out-of-range ports, failed name resolution, and failed process startup are reported by the runtime (10104/10103/10111);
		// the checker cannot see the values.
		return c.netAction(x, ref, t)
	case "http.get", "http.post", "http.request":
		// The three group functions: http.request and its two wrappers. One request is a straight-line runtime sequence returning the built-in Response.
		return c.httpAction(x, ref, t)
	case "http.stream":
		return c.httpStreamAction(x, ref, t)
	case "process.run":
		// The synchronous form returns a built-in struct filled by one runtime call.
		return c.processRun(x, t)
	case "process.exec":
		return c.processExec(x, t)
	case "bytes.allocate":
		// The bytes.allocate(capacity) case builds a contiguous byte block whose length is fixed after creation.
		// A negative size throws code 10030 from @bytes_new (the container default error-code check) because the value
		// usually comes from a variable or file.size and is invisible to the checker.
		n, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@bytes_new", Args: []ir.Val{n},
			FT: []ir.T{ir.TInt}, RT: ir.TInt})
		return d, t, nil
	case "path.join", "path.file_name", "path.extension", "path.exists",
		"environment.get", "environment.set", "environment.unset", "environment.current_directory", "environment.names",
		"file.write", "file.append", "file.exists", "file.remove",
		"file.size", "file.modified", "file.is_readonly", "file.list_names", "file.list_names_paths",
		"file.read_bytes_from", "file.write_at",
		"file.read_bytes", "file.write_bytes", "file.open_lines",
		"file.make_directory", "file.is_directory", "file.rename", "file.remove_directory",
		"file.copy", "file.ensure_directories",
		"file.list_names_tree", "file.remove_tree",
		"path.directory_name", "path.is_absolute",
		"environment.change_directory", "time.utc_offset",
		"time.sleep",
		"regular_expression.matches", "regular_expression.find", "regular_expression.replace", "regular_expression.split":
		return c.osAction(x, ref, t)
	}
	fn, extra := "", []ir.Val(nil)
	switch ref.Std {
	case "string.to_upper":
		fn, extra = "@str_case", []ir.Val{ir.K(0)}
	case "string.to_lower":
		fn, extra = "@str_case", []ir.Val{ir.K(1)}
	case "string.trim":
		fn = "@str_trim"
	case "string.contains":
		fn = "@str_contains"
	case "string.index_of":
		fn = "@str_index_of"
	case "string.last_index_of":
		fn = "@str_rindex"
	case "string.trim_start":
		fn = "@str_trim_head"
	case "string.trim_end":
		fn = "@str_trim_tail"
	case "string.repeat":
		fn = "@str_repeat"
	case "string.to_bytes":
		// The result is a bytes block and needs no container type tag
		fn = "@str_to_bytes"
	case "string.starts_with":
		fn, extra = "@str_edges", []ir.Val{ir.K(0)}
	case "string.ends_with":
		fn, extra = "@str_edges", []ir.Val{ir.K(1)}
	case "string.pad_start":
		fn, extra = "@str_pad", []ir.Val{ir.K(0)}
	case "string.pad_end":
		fn, extra = "@str_pad", []ir.Val{ir.K(1)}
	case "string.replace":
		fn = "@str_replace"
	case "string.slice":
		fn = "@str_slice"
	case "string.to_list":
		fn, extra = "@str_to_list", []ir.Val{ir.K(tagList)}
	case "text.join":
		fn = "@list_join"
	case "bytes.join":
		// The blocks in the list are concatenated into a new block. Only the list handle is consumed;
		// its contents are copied and not retained (as in text.join), so the list and its contents remain its own responsibility.
		fn = "@bytes_join"
	default:
		return nil, t, fmt.Errorf("unsupported standard library call %s in backend", ref.Std)
	}

	textArgs := map[string][]bool{
		"string.contains":      {true},
		"string.index_of":      {true},
		"string.last_index_of": {true},
		"string.repeat":        {false}, // The argument is a count, not text
		"string.starts_with":   {true},
		"string.ends_with":     {true},
		"string.pad_start":     {false, true}, // Width is a code-point count; only the fill is text
		"string.pad_end":       {false, true},
		"string.replace":       {true, true},
		"string.slice":         {false, false},
		"text.join":            {false, true}, // The list slot is handled separately; the separator is text
		"bytes.join":           {false},       // Only the list handle is consumed
	}[ref.Std]

	// val lowers one argument: text needs a null check, integers do not
	val := func(e ast.Expr, isText bool) (ir.Val, error) {
		v, _, err := c.expr(e)
		if err != nil {
			return nil, err
		}
		if v == nil {
			return nil, fmt.Errorf("expected a value, but %s returns void", describe(e))
		}
		if isText {
			c.guardNotNull(v)
		}
		return v, nil
	}
	var args []ir.Val
	if ref.Std == "text.join" || ref.Std == "bytes.join" {
		if err := c.preEvalArgs(x, ref); err != nil {
			return nil, t, err
		}
		argsExpr := orderedExprs(x, ref)
		lst, err := val(argsExpr[0], false)
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(lst)
		args = []ir.Val{lst}
		if ref.Std == "text.join" {
			sep, err := val(argsExpr[1], textArgs[1])
			if err != nil {
				return nil, t, err
			}
			args = append(args, sep)
		}
	} else {
		m, ok := x.Callee.(*ast.Member)
		if !ok {
			return nil, t, fmt.Errorf("internal compiler error: %s requires qualified call syntax; front end and back end disagree", ref.Std)
		}
		recv, err := val(m.What, true) // The expression left of the dot must be text
		if err != nil {
			return nil, t, err
		}
		if err := c.preEvalArgs(x, ref); err != nil {
			return nil, t, err
		}
		args = append(args, recv)
		for i, e := range orderedExprs(x, ref) {
			v, err := val(e, i < len(textArgs) && textArgs[i])
			if err != nil {
				return nil, t, err
			}
			args = append(args, v)
		}
	}
	args = append(args, extra...)
	d := c.f.Temp()
	fts := make([]ir.T, len(args))
	for i := range fts {
		fts[i] = ir.TInt
	}
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: args, FT: fts, RT: ir.TInt})
	return d, t, nil
}

// ---- Statements ----

func (c *fc) stmt(s ast.Stmt) error {
	// The overflow check is emitted first in every statement: function bodies, top level, loop bodies,
	// branches, and try bodies all enter here, so one insertion is enough. It cannot move later —
	// ir.IfOverflow asks whether the previous add/sub/imul overflowed, and an intervening instruction would break that link.
	if c.l.debug {
		at := s.Where()
		c.l.dbgID++
		c.f.Emit(&ir.Dbg{ID: c.l.dbgID, File: c.filePath, Line: at.Line, Col: at.Col})
	}
	switch x := s.(type) {
	case *ast.Decl:
		outer, from := c.openWindow()
		v, vt, err := c.expr(x.Value)
		if err != nil {
			return err
		}
		// struct is a value type: after `let q:P = p`, p is still usable, so a new block must be copied rather than aliasing the handle.
		// An initializer that is already freshly built here (a `Row { ... }` literal, a struct returned by a standard call such as
		// `time.calendar(...)`, or a value already copied out of a container) needs no second copy:
		// no one else holds it, and another copy would strand the original block on the heap (measured 24 and 64 bytes leaked per iteration).
		// The test matches the one used by claim rather than argOwnedByCaller, which treats a moved-from name as the final owner,
		// while reading a value-type name always requires a fresh copy, moved-from or not.
		copied := false
		if vt.Kind == check.Struct {
			if !c.fresh(x.Value, vt) && !c.takenFromCell(x.Value, vt) {
				v, err = c.copyVal(v, vt)
				copied = true
				if err != nil {
					return err
				}
			}
		}
		// Intermediate reads in the initializer statement are released in this pass; the outermost value (after the copy)
		// is left for the name, which becomes its new owner.
		c.closeWindow(outer, from, v)
		c.shareText(v, x.Value, vt) // The name and initializer share one text block; neither side frees it
		if g, ok := c.l.glob[x]; ok {
			c.f.Emit(&ir.Mov{D: g, S: v, T: c.rtOf(x.Typ)})
			c.takeTop(g, x, vt, copied) // The static slot is reserved for program-exit cleanup (see takeTop)
			if c.l.debug {
				c.recordGlobal(g, x, vt)
			}
			return nil
		}
		d := c.f.Temp()
		c.bind(x.NameText, d, dbgOf(vt))
		c.f.Emit(&ir.Mov{D: d, S: v, T: c.rtOf(x.Typ)})
		c.take(d, x, vt, copied)
		return nil

	case *ast.Assign:
		return c.assign(x)

	case *ast.Incdec:
		return c.incdec(x)

	case *ast.ExprStmt:
		outer, from := c.openWindow()
		v, t, err := c.expr(x.E)
		if err != nil {
			return err
		}
		// Intermediate reads in this statement have no names and are released in reverse order above.
		// If the outermost value was also read out of a slot, release it here and zero that slot
		// so the end-of-statement destructor below sees a null handle and will not free it again.
		c.closeWindow(outer, from)
		// An unclaimed value is destroyed at statement end. Only four cases reach here: a value read from a container,
		// one freshly built by a standard call, a concatenated text, and a newly allocated block; this reuses argOwnedByCaller
		// (as for dict `add` keys and `d.get` defaults). A bare name `s;` is excluded: reading a name creates no new
		// owner, because that name was registered at its declaration.
		if _, named := x.E.(*ast.Name); !named && c.argOwnedByCaller(x.E, t) {
			return c.releaseIfAny(v, t)
		}
		return nil

	case *ast.If:
		return c.ifStmt(x)

	case *ast.While:
		return c.while(x)

	case *ast.For:
		return c.forStmt(x)

	case *ast.Return:
		if x.Val == nil {
			if err := c.runFinaleTo(0); err != nil {
				return err
			}
			c.popsTo(0)
			c.leaveFrame(nil)
			c.f.Emit(&ir.Ret{})
			return nil
		}
		outer, from := c.openWindow()
		v, t, err := c.expr(x.Val)
		if err != nil {
			return err
		}
		// `return this.s` hands over the object block itself and must be copied; `return p` could pass the handle directly,
		// but distinguishing them requires tracking the name origin throughout, so always copy: extra copies are safe, omissions are not
		v, err = c.copyVal(v, t)
		if err != nil {
			return err
		}
		// In `return xs[0][0]`, `xs[0]` is an intermediate read in this frame and is released before leaving;
		// the outermost value (after the copy) is handed to the caller.
		c.closeWindow(outer, from, v)
		// Text must be marked shared before leaving the frame: the source name is also registered as an owner in this frame,
		// and the exit path below will free it while the caller holds the same block.
		c.shareText(v, x.Val, t)
		// Exit cleanup releases everything registered in this frame — except the slot that may itself be the returned value
		if err := c.runFinaleTo(0); err != nil {
			return err
		}
		c.popsTo(0)
		c.leaveFrame(c.returnKeep(x.Val, t))
		c.f.Emit(&ir.Ret{D: v, Has: true, T: c.rt(t)})
		return nil

	case *ast.Break:
		if len(c.brk) == 0 {
			return fmt.Errorf("internal compiler error: break outside a loop")
		}
		// A loop exit releases everything registered in this iteration: the `end` label lies after block destruction, so a stub is required.
		// The record itself is unchanged (the normal path close() also emits it); the two paths each release once.
		site := c.brk[len(c.brk)-1]
		if err := c.runFinaleTo(site.mark); err != nil {
			return err
		}
		c.popsTo(site.mark)
		c.unwind(site.mark, nil)
		c.f.Emit(&ir.Jump{To: site.to})
		return nil

	case *ast.Continue:
		if len(c.cont) == 0 {
			return fmt.Errorf("internal compiler error: continue outside a loop")
		}
		// continue jumps just before the iteration block tail, so that iteration destruction still runs — only try-handler records remain.
		if err := c.runFinaleTo(c.cont[len(c.cont)-1].mark); err != nil {
			return err
		}
		c.popsTo(c.cont[len(c.cont)-1].mark)
		c.f.Emit(&ir.Jump{To: c.cont[len(c.cont)-1].to})
		return nil

	case *ast.Try:
		return c.tryStmt(x)

	case *ast.Switch:
		return c.switchStmt(x)
	}
	return c.atError(s.Where(), "unsupported statement %T", s)
}

// astUsesName reports whether any unshadowed name reference inside nodes spells name.
// It guards the caught message: when the catch body keeps referring to it, the handle
// must outlive this scope's normal cleanup (a rethrow reads it after that cleanup).
func astUsesName(nodes []ast.Stmt, name string) bool {
	for _, s := range nodes {
		if stmtUsesName(s, name) {
			return true
		}
	}
	return false
}

func stmtUsesName(s ast.Stmt, name string) bool {
	if s == nil {
		return false
	}
	switch x := s.(type) {
	case *ast.Decl:
		return exprUsesName(x.Value, name)
	case *ast.Assign:
		return exprUsesName(x.Target, name) || exprUsesName(x.Value, name)
	case *ast.Incdec:
		return exprUsesName(x.What, name)
	case *ast.ExprStmt:
		return exprUsesName(x.E, name)
	case *ast.If:
		for i, cond := range x.Conds {
			if exprUsesName(cond, name) || stmtsUseNameWithShadow(x.Bodies[i], name) {
				return true
			}
		}
		return x.HasElse && stmtsUseNameWithShadow(x.Else, name)
	case *ast.While:
		return exprUsesName(x.Cond, name) || stmtsUseNameWithShadow(x.Body, name)
	case *ast.For:
		if exprUsesName(x.From, name) || exprUsesName(x.Until, name) || exprUsesName(x.Iter, name) {
			return true
		}
		if x.Var != nil && x.Var.NameText == name {
			return false
		}
		return stmtsUseNameWithShadow(x.Body, name)
	case *ast.Switch:
		if exprUsesName(x.Head, name) {
			return true
		}
		for _, cs := range x.Cases {
			for _, l := range cs.Labels {
				if exprUsesName(l, name) {
					return true
				}
			}
			shadowed := false
			if cs.Pattern != nil {
				for _, b := range cs.Pattern.Bindings {
					if b.NameText == name {
						shadowed = true
						break
					}
				}
			}
			if !shadowed && stmtsUseNameWithShadow(cs.Body, name) {
				return true
			}
		}
		return false
	case *ast.Return:
		return exprUsesName(x.Val, name)
	case *ast.Try:
		if stmtsUseNameWithShadow(x.Body, name) {
			return true
		}
		if x.HasCatch {
			shadowed := x.CodeName == name || x.MsgName == name || x.AtName == name || x.TraceName == name
			if !shadowed && stmtsUseNameWithShadow(x.Catch, name) {
				return true
			}
		}
		return x.HasFinally && stmtsUseNameWithShadow(x.Finally, name)
	case *ast.Break, *ast.Continue:
		return false
	}
	return false
}

// stmtsUseNameWithShadow stops scanning a block once a local declaration shadows name.
func stmtsUseNameWithShadow(stmts []ast.Stmt, name string) bool {
	for _, s := range stmts {
		if stmtUsesName(s, name) {
			return true
		}
		if d, ok := s.(*ast.Decl); ok && d.NameText == name {
			return false
		}
	}
	return false
}

func exprUsesName(e ast.Expr, name string) bool {
	if e == nil {
		return false
	}
	switch x := e.(type) {
	case *ast.Name:
		return x.Text == name
	case *ast.Binary:
		return exprUsesName(x.Left, name) || exprUsesName(x.Right, name)
	case *ast.Unary:
		return exprUsesName(x.What, name)
	case *ast.Take:
		return exprUsesName(x.What, name)
	case *ast.Convert:
		return exprUsesName(x.What, name)
	case *ast.Test:
		return exprUsesName(x.What, name)
	case *ast.Call:
		if exprUsesName(x.Callee, name) {
			return true
		}
		for _, a := range x.Args {
			if exprUsesName(a, name) {
				return true
			}
		}
		return false
	case *ast.Index:
		return exprUsesName(x.What, name) || exprUsesName(x.At, name)
	case *ast.Member:
		return exprUsesName(x.What, name)
	case *ast.StructLit:
		for _, f := range x.Fields {
			if exprUsesName(f.Value, name) {
				return true
			}
		}
		return false
	case *ast.New:
		for _, f := range x.Fields {
			if exprUsesName(f.Value, name) {
				return true
			}
		}
		return false
	case *ast.ListLit:
		for _, item := range x.Items {
			if exprUsesName(item, name) {
				return true
			}
		}
		return false
	case *ast.MapLit:
		for _, pair := range x.Pairs {
			if exprUsesName(pair.Key, name) || exprUsesName(pair.Value, name) {
				return true
			}
		}
		return false
	case *ast.SetLit:
		for _, item := range x.Items {
			if exprUsesName(item, name) {
				return true
			}
		}
		return false
	case *ast.Throw:
		return exprUsesName(x.Code, name) || exprUsesName(x.Msg, name)
	case *ast.Exit:
		return exprUsesName(x.Code, name) || exprUsesName(x.Msg, name)
	case *ast.Lit:
		return false
	}
	return false
}

// tryStmt lowers `try { body } catch (code, msg, at, trace) { handler }`. It first
// installs one handler layer, giving the runtime the start of the catch block as the parameter;
// when the body completes normally that layer is removed, and a throw anywhere inside - a
// hand-written throw or the built-in errors 31/32/33/92/11/21/22/91 - has the runtime rewind
// the stack to this layer and jump straight into the catch block. The code and message lie in
// rax/rdx, and the catch block's first step lands them in the two locals' slots. The fourth
// name `trace` may be left out; when it is written, the catch block starts with one call of
// @trace_text, which lays the rows captured at the throw out as one text.
func (c *fc) tryStmt(x *ast.Try) error {
	catch := c.f.Fresh()
	after := c.f.Fresh()
	rethrow := c.f.Fresh()

	// This try level is recorded in c.tryRegs: the finally body is emitted once per exit path, and the three early exits
	// use this table to find the right body.
	region := len(c.tryRegs)
	c.tryRegs = append(c.tryRegs, tryRegion{stmts: x.Finally, finally: x.HasFinally})
	defer func() { c.tryRegs = c.tryRegs[:len(c.tryRegs)-1] }()

	c.f.Emit(&ir.PushHandler{Catch: catch})
	// Everything registered in this try body is recorded from index from in c.held. When an exception unwinds
	// from a callee, nobody frees them — that path skips all exit cleanup here and jumps straight into the catch block.
	from := len(c.held)
	c.open()
	// Record this level: unwinding stops at most here — names outside the try body are still read by the catch block.
	mark := len(c.marks) - 1
	c.tries = append(c.tries, mark)
	c.tryRegs[region].mark = mark
	c.hands = append(c.hands, handSite{mark: mark, region: region})
	bodyHands := c.saveHands()
	for _, s := range x.Body {
		if err := c.stmt(s); err != nil {
			return err
		}
	}
	// The return/break/continue paths in the body each popped their own handler; those are their own exits.
	// This path is the normal body completion, where the record is still on the chain and popHandOf must be emitted.
	c.restoreHands(bodyHands)
	c.tries = c.tries[:len(c.tries)-1]
	inBody := c.held[from:]
	c.close()
	// On normal completion: pop this handler first, then run finally, so a throw from finally is not caught by this level.
	c.popHandOf(region)
	if x.HasFinally {
		if err := c.runFinally(x.Finally); err != nil {
			return err
		}
	}
	c.f.Emit(&ir.Jump{To: after})

	c.f.Emit(&ir.Lbl{At: catch})
	// On an exception reaching this level, the runtime unwind step already popped the handler; the account matches that.
	c.dropHandOf(region)
	c.open()
	code := c.f.Temp()
	msg := c.f.Temp()
	at := c.f.Temp()
	// Code, message, and position must first land in three locals: the stub below is a call and rax/rdx/r9
	// are clobbered by it.
	c.f.Emit(&ir.Catch{D: code, E: msg, A: at})
	// The caught message is handed over to this block: @throw kept it while unwinding and
	// nobody else owns it. Register it here so a dynamically assembled message is released
	// at the end of the catch. A try/finally without a catch rethrows the same handle and
	// must not register it; its @rethrow happens after the scope would have been closed.
	// If the catch body still reads the message to rethrow it, print it, or pass it on,
	// ownership must stay with the original throw: this scope's cleanup may run before the
	// new throw is observed by an outer catch.
	if x.HasCatch && !astUsesName(x.Catch, x.MsgName) {
		if d, err := c.l.descOf(check.Type{Kind: check.Str, Name: "string"}); err == nil {
			o := own{slot: msg, desc: d, direct: true}
			c.owns = append(c.owns, o)
			c.held = append(c.held, o)
		}
	}
	// The catch entry releases this frame registrations from the try body. A same-frame throw path was already released by
	// leaveToHandler, and zeroed slots make the second release a no-op, so this repetition is free and safe.
	c.destroyAll(inBody)
	// The trace text is emitted only when the fourth name is present: @trace_text copies the captured frame chain into one text.
	// Without that name, even this call is skipped, so a throw/catch loop does not allocate a block per iteration.
	// With it, the text is a fresh block, so register it: it is released at the end of this segment and on a rethrow.
	var chain ir.Val
	if x.TraceName != "" {
		tr := c.f.Temp()
		c.f.Emit(&ir.Call{D: tr, HasD: true, Fn: "@trace_text", FT: []ir.T{}})
		chain = tr
		if d, err := c.l.descOf(check.Type{Kind: check.Str, Name: "string"}); err == nil {
			o := own{slot: tr, desc: d, direct: true}
			c.owns = append(c.owns, o)
			c.held = append(c.held, o)
		}
	}
	if x.HasCatch {
		top := c.scopes[len(c.scopes)-1]
		top[x.CodeName] = code
		top[x.MsgName] = msg
		top[x.AtName] = at
		if x.TraceName != "" {
			top[x.TraceName] = chain
		}
		if x.HasFinally {
			// A rethrow from inside the catch block must still run finally: push another handler targeting the stub below that runs finally then propagates.
			c.pushHand(mark, region, rethrow)
			// The rethrow still lands on this frame record: this frame must run its finally, so it must not unwind to an outer level.
			// `finally` is written in the segment enclosing this try and can still read its names. Releasing to the outer level
			// (as before) would leave finally reading a zeroed null handle, and console.print would throw code 10092.
			// After recording in c.tries, leaveToHandler releases only to this level: try-body values (already released at catch entry)
			// and catch-block locals are handled here; outer-level values are untouched.
			c.tries = append(c.tries, mark)
		}
		catchHands := c.saveHands()
		for _, s := range x.Catch {
			if err := c.stmt(s); err != nil {
				return err
			}
		}
		// As in the body path, early exits from the catch block popped their own handlers; on normal catch completion
		// the record is still present and popHandOf must be emitted.
		c.restoreHands(catchHands)
		if x.HasFinally {
			c.tries = c.tries[:len(c.tries)-1]
			c.popHandOf(region)
		}
	}
	c.close()
	if x.HasFinally {
		if err := c.runFinally(x.Finally); err != nil {
			return err
		}
		if x.HasCatch {
			c.f.Emit(&ir.Jump{To: after})
			// A throw from inside the catch block takes over and the original throw is discarded (language rule),
			// but finally must run first — this is the landing point for the new throw.
			c.f.Emit(&ir.Lbl{At: rethrow})
			c.dropHandOf(region)
			rc := c.f.Temp()
			rm := c.f.Temp()
			ra := c.f.Temp()
			c.f.Emit(&ir.Catch{D: rc, E: rm, A: ra})
			if err := c.runFinally(x.Finally); err != nil {
				return err
			}
			c.f.Emit(&ir.Call{Fn: "@rethrow", Args: []ir.Val{rc, rm, ra}, FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}})
		} else {
			// A try/finally has no catch block: after finally runs, the original throw continues outward.
			c.f.Emit(&ir.Call{Fn: "@rethrow", Args: []ir.Val{code, msg, at}, FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}})
		}
	}
	c.f.Emit(&ir.Lbl{At: after})
	return nil
}

// switchStmt lowers `switch (value) { labels { } default { } }`. It emits
// sequential comparisons: try every branch's label, jump to the body of whichever matches, and
// with no match take default (or the tail when no default was written). The scrutinee is
// computed only once. Text compares by content, everything else by the full 64 bits.
// There is no fallthrough: every body jumps out when done - the language rule accepts that
// "adding an enum member will not remind you".
func (c *fc) switchStmt(x *ast.Switch) error {
	// The condition and labels are compared and then no longer needed; they are registered at this level and released
	// together after all branch bodies are emitted and the exit label is reached — releasing earlier would free a value mid-comparison.
	swOuter, swFrom := c.openWindow()
	head, ht, err := c.expr(x.Head)
	if err != nil {
		return err
	}
	if ht.Kind == check.TaggedEnum {
		return c.switchTaggedEnumStmt(x, head, swOuter, swFrom)
	}
	isStr := ht.Kind == check.Str
	end := c.f.Fresh()
	def := c.f.Fresh()
	// The first pass emits only comparisons and records each branch target; the second pass reuses those labels,
	// because asking for new ones would leave the jumps pointing at dead labels.
	bodies := make([]ir.Label, len(x.Cases))
	for i, cs := range x.Cases {
		if len(cs.Labels) == 0 {
			continue // The default body is emitted below; there is no label to test here
		}
		body := c.f.Fresh()
		bodies[i] = body
		for _, lab := range cs.Labels {
			lv, lt, err := c.expr(lab)
			if err != nil {
				return err
			}
			if isStr {
				hit := c.f.Temp()
				c.f.Emit(&ir.Call{D: hit, HasD: true, Fn: "@str_eq",
					Args: []ir.Val{head, lv}, FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
				c.f.Emit(&ir.Jnz{V: hit, To: body})
				continue
			}
			c.f.Emit(&ir.Br{Op: "==", A: head, B: lv, To: body, T: c.rt(lt)})
		}
	}
	// A switch without default (allowed when the enum cases are exhaustive) still needs a destination: straight to exit.
	// This cannot be omitted, or the jump would target an unbound label and the assembler would report a label with no landing point.
	swPending := len(c.temps)
	c.borrow = swOuter // Each statement in a branch body opens its own window; this level no longer owns them
	if !x.HasDefault {
		def = end
	}
	c.f.Emit(&ir.Jump{To: def})
	for i, cs := range x.Cases {
		// The default target must be placed before its own body; after it would mean skipping the body straight to exit
		body := def
		if len(cs.Labels) > 0 {
			body = bodies[i]
		}
		c.f.Emit(&ir.Lbl{At: body})
		c.open()
		// No brk is pushed here: break belongs to loops by the same language rule as the checker, so inside a switch
		// it exits the enclosing loop, not the switch.
		hands := c.saveHands()
		for _, s := range cs.Body {
			if err := c.stmt(s); err != nil {
				return err
			}
		}
		c.restoreHands(hands)
		c.close()
		c.f.Emit(&ir.Jump{To: end})
	}
	c.f.Emit(&ir.Lbl{At: end})
	// At this point the condition and labels have all been compared: release them in reverse comparison order
	c.freeTempsTo(swFrom, swPending)
	return nil
}

// switchTaggedEnumStmt lowers `switch` over a tagged data enum by loading the 8-byte
// discriminant tag at `[head + 0]`, dispatching to the matching variant arm, binding
// destructured payload fields, and zeroing source payload slots for `take` bindings.
func (c *fc) switchTaggedEnumStmt(x *ast.Switch, head ir.Val, swOuter, swFrom int) error {
	c.markPos(x.Head.Where())
	c.guardNotNull(head)
	tagVal := c.f.Temp()
	c.f.Emit(&ir.Load{D: tagVal, Base: head, Off: 0, T: ir.TInt})

	end := c.f.Fresh()
	def := c.f.Fresh()
	bodies := make([]ir.Label, len(x.Cases))
	for i, cs := range x.Cases {
		if cs.Pattern == nil && len(cs.Labels) == 0 {
			continue
		}
		body := c.f.Fresh()
		bodies[i] = body
		if cs.Pattern != nil {
			pf, ok := c.l.f.CasePatterns[cs]
			if !ok {
				return fmt.Errorf("internal compiler error: missing resolved CasePatternFact in switch")
			}
			c.f.Emit(&ir.Br{Op: "==", A: tagVal, B: ir.K(pf.VariantTag), To: body, T: ir.TInt})
			continue
		}
		for _, lab := range cs.Labels {
			vTag, ok := c.l.f.LabelTags[lab]
			if !ok {
				return fmt.Errorf("internal compiler error: missing variant tag for switch label")
			}
			c.f.Emit(&ir.Br{Op: "==", A: tagVal, B: ir.K(vTag), To: body, T: ir.TInt})
		}
	}
	swPending := len(c.temps)
	c.borrow = swOuter
	if !x.HasDefault {
		def = end
	}
	c.f.Emit(&ir.Jump{To: def})

	for i, cs := range x.Cases {
		body := def
		if cs.Pattern != nil || len(cs.Labels) > 0 {
			body = bodies[i]
		}
		c.f.Emit(&ir.Lbl{At: body})
		c.open()
		if cs.Pattern != nil {
			pf := c.l.f.CasePatterns[cs]
			for _, bf := range pf.Bindings {
				var slot ir.Val = c.f.Temp()
				c.f.Emit(&ir.Load{D: slot, Base: head, Off: int(bf.FieldOff), T: c.rt(bf.Typ), Size: c.l.narrow(bf.Typ)})
				if bf.Take {
					switch {
					case isExclusiveReclaimable(bf.Typ):
						// Zero the payload field slot inside the enum block so enum teardown does not double-free it.
						c.f.Emit(&ir.Store{Base: head, Off: int(bf.FieldOff), S: ir.K(0), T: ir.TInt})
						if d, err := c.l.descOf(bf.Typ); err == nil {
							o := own{slot: slot, desc: d, name: bf.Decl.NameText, closer: closerOf(bf.Typ)}
							c.owns = append(c.owns, o)
							c.held = append(c.held, o)
						}
					case bf.Typ.Kind == check.Struct:
						cp, err := c.copyVal(slot, bf.Typ)
						if err != nil {
							return err
						}
						slot = cp
						if d, err := c.l.descOf(bf.Typ); err == nil {
							o := own{slot: slot, desc: d, name: bf.Decl.NameText}
							c.owns = append(c.owns, o)
							c.held = append(c.held, o)
						}
					case bf.Typ.Kind == check.Str:
						c.shareText(slot, nil, bf.Typ)
						if d, err := c.l.descOf(bf.Typ); err == nil {
							o := own{slot: slot, desc: d, name: bf.Decl.NameText, direct: true}
							c.owns = append(c.owns, o)
							c.held = append(c.held, o)
						}
					}
				}
				c.bind(bf.Decl.NameText, slot, dbgOf(bf.Typ))
			}
		}
		hands := c.saveHands()
		for _, s := range cs.Body {
			if err := c.stmt(s); err != nil {
				return err
			}
		}
		c.restoreHands(hands)
		c.close()
		c.f.Emit(&ir.Jump{To: end})
	}
	c.f.Emit(&ir.Lbl{At: end})
	c.freeTempsTo(swFrom, swPending)
	return nil
}

func (c *fc) rtOf(ty ast.Type) ir.T {
	nt, ok := ty.(*ast.NamedType)
	if ok && nt.Name == "float" {
		return ir.TFlt
	}
	return ir.TInt
}

func (c *fc) assign(x *ast.Assign) error {
	// Writing into a Json slot: the right-hand value does not move into the slot; it is a read-once source —
	// each cell becomes a node and only the new node enters the tree. This statement opens its own read-only window,
	// registers the freshly built right-hand block, and releases everything except that node at exit.
	if ix, ok := x.Target.(*ast.Index); ok {
		if bt, has := c.l.f.Types[ix.What]; has && bt.Kind == check.Json {
			outer, from := c.openWindow()
			saved := c.stdWin
			c.stdWin = c.borrow
			node, err := c.jsonValueOf(x.Value)
			c.stdWin = saved
			c.closeWindow(outer, from, node)
			if err != nil {
				return err
			}
			return c.storeTo(x.Target, node, check.Type{Kind: check.Json, Name: "Json"})
		}
	}
	outer, from := c.openWindow()
	v, vt, err := c.expr(x.Value)
	if err != nil {
		return err
	}
	// Whole-value assignment works the same way: the left name must remain usable afterwards, so the value handed over must be fresh.
	// If the right side is already built at this moment (`r = Row { ... }`, `xs = [1, 2]`), there is no second copy —
	// the copy would belong to the name and the original would never be destroyed. The test is the same as for declarations.
	if vt.Kind == check.Struct {
		if !c.fresh(x.Value, vt) && !c.takenFromCell(x.Value, vt) {
			v, err = c.copyVal(v, vt)
			if err != nil {
				return err
			}
		}
	} else {
		v, err = c.copyVal(v, vt)
		if err != nil {
			return err
		}
	}
	// Intermediate reads in the right-hand statement are released here; the outermost value goes to the left slot.
	c.closeWindow(outer, from, v)
	c.shareText(v, x.Value, vt) // The left slot and right side share one text block; neither side frees it
	return c.storeTo(x.Target, v, vt)
}

// storeTo writes a computed value back somewhere: a local slot, a field name written bare
// in a method body, a name at this file's top level, an object field, a container position.
// `i++` comes through here too - it is read, add one, write back - and the two paths share one
// destination shape so that neither forgets the range check or the narrow-field handling. The
// read-outs along the left-hand path are intermediate steps of this same sentence: once the
// write-back is done nobody holds them and they are returned in reverse order. Since that
// language rule was settled only two kinds remain reachable - a VALUE-TYPED position (the
// `cs[0]` in `cs[0].n = 1`) and a field (the `b.kids` in `b.kids[0] = 7`), whose reads give an address
// and a handle and never allocate. What genuinely allocates on that path is the KEY in
// `d[key] = value`: it moves into a bucket position whose holder is that position, so it is
// picked out of this ledger.
func (c *fc) storeTo(target ast.Expr, v ir.Val, vt check.Type) error {
	defer c.noBorrow()() // On assignment, the name or slot becomes the new owner; this side must not free it now
	outer, from := c.openWindow()
	keep, err := c.storeToPath(target, v, vt)
	c.closeWindow(outer, from, keep...)
	return err
}

func (c *fc) storeToPath(target ast.Expr, v ir.Val, vt check.Type) ([]ir.Val, error) {
	switch t := target.(type) {
	case *ast.Name:
		if slot, ok := c.find(t.Text); ok {
			if err := c.freeNameOld(slot, t.Text, v, vt); err != nil {
				return nil, err
			}
			c.f.Emit(&ir.Mov{D: slot, S: v, T: c.rt(vt)})
			return nil, nil
		}
		if off, ok := c.isField(t.Text); ok {
			recv, ok := c.find("this")
			if !ok {
				return nil, fmt.Errorf("internal compiler error: %s is a field, but this method body has no this: the receiver did not land in slot 0", t.Text)
			}
			if err := c.freeFieldOld(recv, off, v, vt); err != nil {
				return nil, err
			}
			c.f.Emit(&ir.Store{Base: recv, Off: int(off), S: v, T: c.rt(vt), Size: c.l.narrow(vt)})
			return nil, nil
		}
		d, err := c.resolve(t)
		if err != nil {
			return nil, err
		}
		// A top-level name uses the same account as names in this file scope: destroy only registered ones (see freeNameOld)
		if err := c.freeNameOld(d, t.Text, v, vt); err != nil {
			return nil, err
		}
		c.f.Emit(&ir.Mov{D: d, S: v, T: c.rt(vt)})
		return nil, nil
	case *ast.Member:
		base, bt, err := c.placeOf(t.What)
		if err != nil {
			return nil, err
		}
		off, err := c.fieldOffset(bt.Name, t.NameText)
		if err != nil {
			return nil, err
		}
		c.guardNotNull(base)
		if err := c.freeFieldOld(base, off, v, vt); err != nil {
			return nil, err
		}
		c.f.Emit(&ir.Store{Base: base, Off: int(off), S: v, T: c.rt(vt), Size: c.l.narrow(vt)})
		return nil, nil
	case *ast.Index:
		// Writing into a container slot: list bounds are checked by @list_at with code 10031, the same check used for reads
		base, bt, err := c.expr(t.What)
		if err != nil {
			return nil, err
		}
		at, _, err := c.expr(t.At)
		if err != nil {
			return nil, err
		}
		c.markPos(t.Where()) // Writes to a slot report bounds, missing keys, and mutation during iteration from here
		c.guardNotNull(base)
		if bt.Kind == check.Json {
			// Writing into a Json slot: a text index uses set and an integer index uses replace_at;
			// both destroy the replaced subtree before insertion. The node belongs to the slot in the tree,
			// so remove it from this statement temporary account (same as removing a dict key).
			node, err := c.jsonNodeOf(v, vt)
			if err != nil {
				return nil, err
			}
			fn := fnJSONReplaceAt
			if kt, has := c.l.f.Types[t.At]; has && kt.Kind == check.Str {
				fn = fnJSONSet
			}
			c.f.Emit(&ir.Call{Fn: fn, Args: []ir.Val{base, at, node},
				FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}})
			return []ir.Val{node}, nil
		}
		if bt.Kind == check.Dict {
			// `d[k] = v` and `d.set(k, v)` follow one language rule: a missing key adds an entry,
			// so this cannot use @map_at, which throws code 10032 for a missing key.
			// Dictionary keys cannot be floats, so no bit-pattern conversion is needed.
			c.shareText(at, t.At, bt.Args[0]) // The key in the bucket shares one text block with its source
			if err := c.mapStore(base, at, c.bitsOf(v, vt), true, vt, t.At, bt.Args[0]); err != nil {
				return nil, err
			}
			return []ir.Val{at}, nil
		}
		cell, err := c.cellOf(base, bt, at)
		if err != nil {
			return nil, err
		}
		if reclaimable(vt) {
			// Overwriting replaces the owner: the displaced block is destroyed immediately. A list slot read returns
			// a taken value (the slot then holds null), so nobody else can hold the block and destroying it is safe.
			// Also bump the slot modification count: an active iteration over this list holds the old block.
			old := c.f.Temp()
			c.f.Emit(&ir.Load{D: old, Base: cell, Off: 0, T: ir.TInt})
			if err := c.releaseIfAny(old, vt); err != nil {
				return nil, err
			}
			c.f.Emit(&ir.Call{Fn: "@list_touch", Args: []ir.Val{base}, FT: []ir.T{ir.TInt}})
		}
		c.f.Emit(&ir.Store{Base: cell, Off: 0, S: v, T: c.rt(vt), Size: cellWidth(bt)})
		return nil, nil
	}
	return nil, c.atError(target.Where(), "cannot assign to %s", describe(target))
}

// ownerType is the type of the class a method belongs to; an ordinary function has an empty
// name here, so looking up a field table naturally finds nothing.
func (c *fc) ownerType() check.Type {
	return check.Type{Kind: check.Class, Name: c.owner}
}

func (c *fc) ifStmt(x *ast.If) error {
	ends := make([]ir.Label, len(x.Conds))
	for i, cond := range x.Conds {
		// The condition boolean has no owner; intermediate reads are also released after evaluation
		ifOuter, ifFrom := c.openWindow()
		v, _, err := c.expr(cond)
		if err != nil {
			return err
		}
		c.closeWindow(ifOuter, ifFrom)
		next := c.f.Fresh()
		c.f.Emit(&ir.Jz{V: v, To: next})
		c.open()
		hands := c.saveHands()
		for _, s := range x.Bodies[i] {
			if err := c.stmt(s); err != nil {
				return err
			}
		}
		c.restoreHands(hands)
		c.close()
		end := c.f.Fresh()
		ends[i] = end
		c.f.Emit(&ir.Jump{To: end})
		c.f.Emit(&ir.Lbl{At: next})
	}
	if x.HasElse {
		c.open()
		hands := c.saveHands()
		for _, s := range x.Else {
			if err := c.stmt(s); err != nil {
				return err
			}
		}
		c.restoreHands(hands)
		c.close()
	}
	for _, e := range ends {
		c.f.Emit(&ir.Lbl{At: e})
	}
	return nil
}

func (c *fc) while(x *ast.While) error {
	top := c.f.Fresh()
	end := c.f.Fresh()
	c.f.Emit(&ir.Lbl{At: top})
	wOuter, wFrom := c.openWindow()
	v, _, err := c.expr(x.Cond)
	if err != nil {
		return err
	}
	// The condition statement has no value owner: intermediate reads are released after evaluation, and comparison sees only the outermost value
	c.closeWindow(wOuter, wFrom)
	c.f.Emit(&ir.Jz{V: v, To: end})
	c.open()
	// continue targets the iteration block tail, not the condition: run this iteration destruction first, then test the condition.
	next := c.f.Fresh()
	c.brk = append(c.brk, exitSite{to: end, mark: len(c.marks) - 1})
	c.cont = append(c.cont, exitSite{to: next, mark: len(c.marks) - 1})
	hands := c.saveHands()
	for _, s := range x.Body {
		if err := c.stmt(s); err != nil {
			return err
		}
	}
	c.restoreHands(hands)
	c.brk = c.brk[:len(c.brk)-1]
	c.cont = c.cont[:len(c.cont)-1]
	c.f.Emit(&ir.Lbl{At: next})
	c.close()
	c.f.Emit(&ir.Jump{To: top})
	c.f.Emit(&ir.Lbl{At: end})
	return nil
}

// forStmt accepts only the counting loop `for (i:int from a until b)`. Iterating a container
// waits for the container implementation, and iterating text waits for subscripting.
func (c *fc) forStmt(x *ast.For) error {
	if x.Ranged {
		// The iterator must live until the loop ends, so registration is deferred: open the window and immediately disable borrow.
		// Each statement in the loop body opens its own window; they are released together after `end` (break jumps past the same point).
		outer, from := c.openWindow()
		iter, it, err := c.expr(x.Iter)
		if err != nil {
			return err
		}
		pending := len(c.temps)
		c.borrow = outer
		c.guardNotNull(iter)
		var runErr error
		switch it.Kind {
		case check.List:
			runErr = c.forList(x, iter, it)
		case check.Dict, check.Set:
			runErr = c.forMap(x, iter, it)
		case check.Str:
			runErr = c.forString(x, iter)
		default:
			runErr = fmt.Errorf("unsupported iteration over %s in backend", it)
		}
		c.freeTempsTo(from, pending)
		return runErr
	}
	fromOuter, fromFrom := c.openWindow()
	from, _, err := c.expr(x.From)
	if err != nil {
		return err
	}
	until, _, err := c.expr(x.Until)
	if err != nil {
		return err
	}
	c.closeWindow(fromOuter, fromFrom)
	c.open()
	i := c.f.Temp()
	c.bind(x.Var.NameText, i, dbgOf(check.Type{Kind: check.Int, Name: "int"}))
	c.f.Emit(&ir.Mov{D: i, S: from, T: ir.TInt})
	top := c.f.Fresh()
	end := c.f.Fresh()
	c.f.Emit(&ir.Lbl{At: top})
	c.f.Emit(&ir.Br{Op: ">=", A: i, B: until, To: end, T: ir.TInt})
	c.brk = append(c.brk, exitSite{to: end, mark: len(c.marks) - 1})
	next := c.f.Fresh()
	c.cont = append(c.cont, exitSite{to: next, mark: len(c.marks) - 1})
	hands := c.saveHands()
	for _, s := range x.Body {
		if err := c.stmt(s); err != nil {
			return err
		}
	}
	c.restoreHands(hands)
	c.brk = c.brk[:len(c.brk)-1]
	c.cont = c.cont[:len(c.cont)-1]
	c.f.Emit(&ir.Lbl{At: next})
	c.close() // Registered locals are released each iteration: next is emitted first so continue also reaches it
	c.f.Emit(&ir.Bin{Op: "+", D: i, A: i, B: ir.K(1), T: ir.TInt})
	c.f.Emit(&ir.Jump{To: top})
	c.f.Emit(&ir.Lbl{At: end})
	return nil
}

// throwLike is the shared shape of throw and exit: one code, one message, handed to a
// routine that never returns. Whether the two can be caught only becomes distinguishable once
// handler frames exist, but the exit-code semantics differ right now, so the routines are
// separate. Exit cleanup comes in two flavours: a `throw` may be caught by a try in this frame,
// so it unwinds only to that layer; `exit` gives nobody the chance and tears down the entire
// frame, including this file's top-level layer - the language rule states that "values
// already built are released as usual".
func (c *fc) throwLike(codeExpr, msgExpr ast.Expr, routine string) error {
	outer, from := c.openWindow()
	code, _, err := c.expr(codeExpr)
	if err != nil {
		return err
	}
	msg, _, err := c.expr(msgExpr)
	if err != nil {
		return err
	}
	// Code and message go to the catch side (another frame reads them), so they are kept;
	// intermediate reads used to compute them have no other owner and are released now.
	c.closeWindow(outer, from, code, msg)
	if routine == "@die" {
		c.popsTo(0)
		c.leaveFrame(nil)
		c.f.Emit(&ir.Call{Fn: releaseTopFn, FT: []ir.T{}})
	} else {
		c.leaveToHandler()
	}
	c.f.Emit(&ir.Call{Fn: routine, Args: []ir.Val{code, msg}, FT: []ir.T{ir.TInt, ir.TInt}})
	return nil
}

// ---- Helpers ----

func (l *L) msg(s string) ir.S {
	if id, ok := l.msgID[s]; ok {
		return id
	}
	id := l.p.AddString(s)
	l.msgID[s] = id
	return id
}

// hidden claims one static pool slot for the backend's own use (the printer's two slots:
// the identity table's address and how deep it has walked). It shares the table with top-level
// `let` but no user can name it, so no program can read it.
func (l *L) hidden() ir.G {
	g := ir.G(l.gcount)
	l.gcount++
	return g
}

func describe(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Name:
		return x.Text
	case *ast.Member:
		return describe(x.What) + "." + x.NameText
	case *ast.Binary:
		return "(" + x.Op + ")"
	case *ast.Call:
		return "call"
	case *ast.Convert:
		return describe(x.What) + " as …"
	case *ast.Take:
		return "take " + describe(x.What)
	case *ast.Test:
		return describe(x.What) + " is …"
	case *ast.Index:
		return describe(x.What) + "[…]"
	case *ast.New:
		return "new " + x.Type
	case *ast.StructLit:
		return x.Type + " {…}"
	case *ast.ListLit:
		return "list literal"
	case *ast.MapLit:
		return "dict literal"
	case *ast.SetLit:
		return "hashset literal"
	}
	return fmt.Sprintf("%T", e)
}
