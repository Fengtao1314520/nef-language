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

// Built-in runtime error codes (>= 10000; 0..9999 are reserved for user error codes).
const (
	codeUnbox    = 10011 // Type mismatch on `as` unbox
	codeRange    = 10013 // Value out of range for `byte` (`as byte`, `byte` `++`/`--`)
	codeOverflow = 10021 // Signed 64-bit integer overflow or invalid shift count
	codeDivZero  = 10022 // Integer division or remainder by zero
	codeIndex    = 10031 // Subscript or slice index out of bounds
	codeKey      = 10032 // Missing dictionary key
	codeMutate   = 10033 // Collection modified during `for ... in` iteration
	codeNull     = 10092 // Null reference dereference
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
		objKind: map[string]check.Kind{}, tagTab: -1,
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
	// Synthesize `nef.print`, `nef.destroy`, and `nef.json.*` upfront so all IR symbols
	// and static helper slots are registered before lowering user code.
	buildPrint(l)
	buildDestroy(l)
	ensureJSON(l)
	// Pre-declare `nef.release_top` so `exit` statements lowered inside functions can call it
	// before all top-level file bodies have finished populating `l.topOwns`.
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
				n = l.symKey(file, x.NameText)
				l.objKind[n] = check.Enum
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
	// Register built-in struct types (`Calendar`, `Response`) for boxing, printing, and destruction.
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
	case "length", "list.add", "list.remove", "list.sort", "list.sort_by", "list.index_of",
		"list.first", "list.last", "list.clear",
		"list.reverse", "list.add_all", "list.to_set", "list.slice", "list.insert_at", "list.remove_at",
		"dict.set", "dict.remove", "dict.contains", "dict.keys", "dict.values", "dict.get", "dict.take",
		"hashset.add", "hashset.remove", "hashset.contains",
		"hashset.union", "hashset.intersect", "hashset.difference",
		"bytes.slice", "bytes.to_base64",
		"socket.send", "socket.send_all", "socket.recv_into", "socket.peer_address",
		"socket.close", "listener.accept", "listener.close",
		"process.wait", "process.close",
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
	case "list.add", "list.remove", "dict.set", "dict.remove", "dict.contains", "dict.take",
		"hashset.add", "hashset.remove", "hashset.contains",
		"list.sort", "list.index_of", "dict.keys", "dict.values",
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
		// Keep `v` (transferred into the list slot) while releasing intermediate temporaries.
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
		c.closeWindow(addOuter, addFrom, v)
		c.f.Emit(&ir.Call{Fn: "@list_add", Args: []ir.Val{recv, c.bitsOf(v, vt)},
			FT: []ir.T{ir.TInt, ir.TInt}})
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
	case "list.index_of":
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
	case "dict.get":
		// Borrow `key`; if present, release the unused `default` value and return the table entry,
		// otherwise return `default`. Disable outer temporary tracking because `d` merges two slots.
		defer c.noBorrow()()
		kv, kt, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(kv)
		key := c.bitsOf(kv, kt)
		dv, dt, err := c.expr(x.Args[1])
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
		lo, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		hi, _, err := c.expr(x.Args[1])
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
		lo, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		hi, _, err := c.expr(x.Args[1])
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
		blk, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(blk)
		args := []ir.Val{recv, blk}
		fts := []ir.T{ir.TInt, ir.TInt}
		if ref.Std == "socket.recv_into" {
			// Optional byte offset defaults to 0.
			var off ir.Val = ir.K(0)
			if len(x.Args) > 1 {
				off, _, err = c.expr(x.Args[1])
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
		// The thread handle slot already stores the thread-table index.
		return recv, t, nil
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
		at, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		insOuter, insFrom := c.openWindow()
		v, vt, err := c.expr(x.Args[1])
		if err != nil {
			return nil, t, err
		}
		v, err = c.cellValue(v, vt, x.Args[1])
		if err != nil {
			return nil, t, err
		}
		c.shareText(v, x.Args[1], vt)
		c.closeWindow(insOuter, insFrom, v)
		c.f.Emit(&ir.Call{Fn: "@list_insert",
			Args: []ir.Val{recv, at, c.bitsOf(v, vt)}, FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}})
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
	if c.argOwnedByCaller(keySrc, kt) {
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
	k, kt, err := c.expr(x.Args[0])
	if err != nil {
		return nil, t, err
	}
	key := c.bitsOf(k, kt)
	switch ref.Std {
	case "dict.set":
		v, vt, err := c.expr(x.Args[1])
		if err != nil {
			return nil, t, err
		}
		v, err = c.cellValue(v, vt, x.Args[1])
		if err != nil {
			return nil, t, err
		}
		c.shareText(k, x.Args[0], kt)
		c.shareText(v, x.Args[1], vt)
		c.closeWindow(mapOuter, mapFrom, k, v)
		if err := c.mapStore(recv, key, c.bitsOf(v, vt), true, vt, x.Args[0], kt); err != nil {
			return nil, t, err
		}
		return nil, t, nil
	case "hashset.add":
		c.shareText(k, x.Args[0], kt)
		c.closeWindow(mapOuter, mapFrom, k)
		if err := c.mapStore(recv, key, ir.K(0), false, check.Type{}, x.Args[0], kt); err != nil {
			return nil, t, err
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
	for i, p := range fn.Params {
		v := f.Temp()
		// Monomorphized generic functions/methods still hold type-parameter names in their AST
		// annotations, so parameter register types and debug shapes come from `Facts.Sigs[name]`.
		pt := c.rtOf(p.Typ)
		shape := dbgOfAst(p.Typ)
		if strings.Contains(name, "<") {
			sig, ok := l.f.Sigs[name]
			if !ok || i >= len(sig.Params) {
				panic("internal compiler error: missing signature for instantiated method " + name)
			}
			pt = c.rt(sig.Params[i].Typ)
			shape = dbgOf(sig.Params[i].Typ)
		}
		c.bind(p.NameText, v, shape)
		// Register borrowed reference parameters in the runtime borrow table for the duration of the frame.
		if l.f.ParamBorrow[p] {
			c.borrowIn(v)
		}
		f.Params++
		f.PT = append(f.PT, pt)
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

// shareText marks a heap string block as shared via `@str_share` when a non-fresh,
// non-static string handle is stored into an additional location so `@free_guarded`
// leaves shared immutable strings intact across scopes.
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
	c.f.Emit(&ir.Call{Fn: "@str_share", Args: []ir.Val{v}, FT: []ir.T{ir.TInt}})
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

// argOwnedByCaller reports whether expression `src` produces an unaliased heap allocation
// owned by the caller (moved variables not consumed by a callee, fresh allocations, or
// container element detachments, excluding borrowed field reads).
func (c *fc) argOwnedByCaller(src ast.Expr, t check.Type) bool {
	if !reclaimable(t) {
		return false
	}
	if n, ok := src.(*ast.Name); ok {
		b, ok := c.l.f.Binds[n]
		if !ok || b.Decl == nil {
			return false
		}
		return c.l.f.Moved[b.Decl] && !c.l.f.Consumed[b.Decl]
	}
	return c.fresh(src, t) || c.takenFromCell(src, t)
}

// takenFromCell reports whether `src` is a container subscript yielding a reclaimable value.
func (c *fc) takenFromCell(src ast.Expr, t check.Type) bool {
	return takenFromCellOf(c.l, src, t)
}

// takenFromField reports whether `src` is a class field read recorded in `Facts.Taken`
// whose source field slot is zeroed upon ownership transfer.
func (c *fc) takenFromField(src ast.Expr) bool {
	return c.l.f.Taken[unwrappedConvert(src)]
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
	if l.f.Taken[root] {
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
		return l.f.Moved[b.Decl]
	case *ast.Call:
		ref, ok := l.f.Calls[x]
		if !ok {
			return false
		}
		if ref.Kind == check.CallStd {
			if l.f.BorrowRead[root] {
				return false // Borrow-read stdlib calls (`json.at`, `first`, etc.) return container-owned values.
			}
			return freshValue(root, true, t)
		}
		return ref.Kind == check.CallUser && reclaimable(t) && l.handsBackFresh(ref.Func)
	}
	return false
}

// fresh reports whether `e` produces a newly allocated heap block with no external owner
// (literals, `new`, string `"+"`, non-borrow-read stdlib calls, or user calls proven by `handsBackFresh`).
func (c *fc) fresh(e ast.Expr, t check.Type) bool {
	cal, ok := e.(*ast.Call)
	if !ok {
		return freshValue(e, false, t)
	}
	ref, ok := c.l.f.Calls[cal]
	if !ok {
		return false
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
		if !c.l.f.Back[fn.Params[i]] {
			continue
		}
		at := c.l.f.Types[arg]
		if c.takenFromCell(arg, at) || c.fresh(arg, at) {
			return true
		}
		if n, ok := arg.(*ast.Name); ok {
			if b, ok := c.l.f.Binds[n]; ok && b.Decl != nil && b.Param == nil && c.l.f.Moved[b.Decl] {
				return true
			}
		}
	}
	return false
}

// claim determines whether variable declaration `x` owns `slot` for scope-exit teardown.
// `export shared` variables, non-reclaimable types, variables whose ownership transferred
// permanently (`Moved && !Consumed`), and aliased initializers are excluded so no heap
// block can be freed by two owners.
func (c *fc) claim(slot ir.Val, x *ast.Decl, t check.Type, copied bool) (own, bool) {
	if x.Shared || !reclaimable(t) || (c.l.f.Moved[x] && !c.l.f.Consumed[x]) {
		return own{}, false
	}
	if !copied && !c.fresh(x.Value, t) && !c.takenFromCell(x.Value, t) && !c.takenFromField(x.Value) &&
		!c.handedBack(x.Value) && !staticText(x.Value, t) {
		return own{}, false
	}
	d, err := c.l.descOf(t)
	if err != nil {
		return own{}, false
	}
	return own{slot: slot, desc: d, name: x.NameText, direct: t.Kind == check.Str, closer: closerOf(t)}, true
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
	case check.Class, check.Struct, check.List, check.Dict, check.Set, check.Str, check.Json, check.Bytes, check.Socket, check.Listener, check.Process, check.Thread:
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
	v, t, err := c.exprAt(e)
	if err == nil {
		c.noteFreshValue(e, v, t)
	}
	return v, t, err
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
	// Ownership-transferring class field reads (`Facts.Taken`) already cleared the source field.
	if e := unwrappedConvert(v); c.l.f.Taken[e] {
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

// unwrappedConvert strips nested `as` conversions to reach the underlying source expression.
func unwrappedConvert(v ast.Expr) ast.Expr {
	out := v
	for {
		cv, ok := out.(*ast.Convert)
		if !ok {
			return out
		}
		out = cv.What
	}
}

// flowsHandle reports whether returning a handle of type `t` requires keeping its root
// container/object alive during frame teardown (`string` is excluded because `nef.destroy`
// never frees field strings).
func flowsHandle(t check.Type) bool {
	switch t.Kind {
	case check.Class, check.List, check.Dict, check.Set, check.Obj, check.Bytes, check.Socket, check.Listener, check.Process:
		return true
	}
	return false
}

// chainRoot walks nested member accesses, subscripts, and conversions back to their base identifier.
func chainRoot(e ast.Expr) string {
	for {
		switch x := e.(type) {
		case *ast.Name:
			return x.Text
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
	if c.l.f.Taken[x] {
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
	if c.l.f.Taken[x] {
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
	outer, from := c.openWindow() // 同 listLit：进字段的那几份挑出去，中间读走的当场归还
	tag, ok := c.l.tagOf(t)
	if !ok {
		return nil, t, fmt.Errorf("%s 的类型字没排上", t)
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
		// 字段那个位置与容器字面量同一本账：来路是当场造好的那一块就直接住进去，
		// 是名字或别的类型的一个位置就另起一份——不然对象与手里那个名字指着同一块，值类型就不是值类型了
		v, err = c.cellValue(v, vt, f.Value)
		if err != nil {
			return nil, t, err
		}
		off, err := c.fieldOffset(t.Name, f.NameText)
		if err != nil {
			return nil, t, err
		}
		c.shareText(v, f.Value, vt) // 那一个字段位置与来路那一边共用一块
		c.f.Emit(&ir.Store{Base: d, Off: int(off), S: v, T: c.rt(vt), Size: c.l.narrow(vt)})
		keeps = append(keeps, v) // 那个字段是这一份的持有者
	}
	c.closeWindow(outer, from, keeps...)
	return d, t, nil
}

// test 落 `x is T`：只看不动手。空盒子问不出类型，答"不是"就完事，
// 不去读 [null-8] 那块不存在的头。
//
// en: test lowers `x is T`: only look, never touch. An empty box cannot answer a type,
// so it is simply "no" - reading the header at [null-8] would be reading a header that does not
// exist.
func (c *fc) test(x *ast.Test, t check.Type) (ir.Val, check.Type, error) {
	v, _, err := c.expr(x.What)
	if err != nil {
		return nil, t, err
	}
	want, ok := c.l.f.Tests[x]
	if !ok {
		return nil, t, fmt.Errorf("%s 问的是哪个类型没记上，前端与后端对不上号", describe(x))
	}
	tag, ok := c.l.tagOf(want)
	if !ok {
		return nil, t, fmt.Errorf("%s 的类型字没排上", want)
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

// convert 里盒子那一侧单独走：装箱与拆箱都是交出，只是谁在堆上多一块的区别。
//
// en: In convert, the boxing side takes its own path: boxing and unboxing are both handovers,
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
		c.markPos(x.Where()) // 拆箱拆不开就是 10011 号，位置记在这一个 as 上
		return c.unbox(v, t)
	}
	if t.Kind == check.Obj || vt.Kind == check.Obj {
		// 装箱与拆箱上面两支已经走完，两头都是盒子那一例前端就拦了（不必再装箱），
		// 走到这里就是前端与后端对不上号。
		return nil, t, fmt.Errorf("%s 转 %s：前端拦下的写法走到了后端", vt, t)
	}
	d := c.f.Temp()
	switch {
	case t.Kind == check.Float:
		c.f.Emit(&ir.Cvt{D: d, S: v, To: ir.TFlt})
	case vt.Kind == check.Float:
		c.f.Emit(&ir.Cvt{D: d, S: v, To: ir.TInt})
	default:
		// int↔byte、int↔unicode 这些只是换个看法，槽里那 64 位不用动
		c.f.Emit(&ir.Mov{D: d, S: v, T: ir.TInt})
	}
	// 落到 byte 的这一侧要当场验范围：槽里那 64 位不动，不等于它还在 0～255 里。
	// 本来就是 byte 的不必再问（byte 位置里的值一向过得去，过不了的那几处已经抛在别处）。
	if t.Kind == check.Byte && vt.Kind != check.Byte {
		c.guardByte(d)
	}
	return d, t, nil
}

// box 装箱。class 的句柄本身就指向一块带类型字的堆对象，直接交出去就成；
// 别的类型（值类型、string）在槽里只是一个数或一个不带标记的句柄，得另起一块盒子装进去。
//
// en: box is boxing. A class's handle already points at a heap object carrying a type
// word, so handing it over directly works. Other types (value types, string) are just a number
// or an untagged handle in the slot, so they need a separate box block around them.
func (c *fc) box(v ir.Val, vt check.Type) (ir.Val, check.Type, error) {
	if vt.Kind == check.Obj {
		return nil, check.Type{}, fmt.Errorf("%s 已经是盒子，不必再装", vt)
	}
	switch vt.Kind {
	case check.List, check.Dict, check.Set:
		// 整只容器不进盒子是前端那条规矩（拆回来要认出尖括号里那一层，一个号不够），
		// 发码这一步走到这里就是前端与后端对不上号。
		return nil, check.Type{}, fmt.Errorf("把 %s 装进盒子：前端拦下的写法走到了后端", vt)
	}
	tag, ok := c.l.tagOf(vt)
	if !ok {
		return nil, check.Type{}, fmt.Errorf("%s 的类型字没排上", vt)
	}
	obj := check.Type{Kind: check.Obj}
	if vt.Kind == check.Class {
		return v, obj, nil
	}
	if vt.Kind == check.Struct {
		// struct 那一块的头里已经写着它自己的类型字（造它的时候写的 @alloc），
		// 装进盒子就是把同一份句柄交出去，`is`／`as` 照标记认，不必另造一层
		return v, obj, nil
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@alloc",
		Args: []ir.Val{ir.K(int64(c.l.f.Sizeof(vt))), ir.K(tag)},
		FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	c.f.Emit(&ir.Store{Base: d, Off: 0, S: v, T: c.rt(vt), Size: c.l.narrow(vt)})
	return d, obj, nil
}

// unbox 拆箱：先认标记，对不上就抛 10011 号；认过了才按目标类型取那个位置。
// 盒子本身是 @alloc 出来的，用完还回堆里要等"还自由"接上，眼下先让它留在堆上。
//
// en: unbox is unboxing: check the tag first and throw code 10011 when it does not
// match; only after that is the position read as the target type. The box itself came from
// @alloc, and returning it to the heap waits for the freedom work to be wired up - for now it
// stays on the heap.
func (c *fc) unbox(v ir.Val, t check.Type) (ir.Val, check.Type, error) {
	tag, ok := c.l.tagOf(t)
	if !ok {
		return nil, t, fmt.Errorf("%s 的类型字没排上，拆不开这个盒", t)
	}
	c.guardNotNull(v)
	got := c.f.Temp()
	c.f.Emit(&ir.Load{D: got, Base: v, Off: -8, T: ir.TInt, Size: 4})
	c.throwIf("!=", got, ir.K(tag), codeUnbox)
	if t.Kind == check.Class || t.Kind == check.Struct {
		// 盒子里装的就是这个句柄：class 是对象自己，struct 是那一整块
		return v, t, nil
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Load{D: d, Base: v, Off: 0, T: c.rt(t), Size: c.l.narrow(t)})
	return d, t, nil
}

func (c *fc) call(x *ast.Call, t check.Type) (ir.Val, check.Type, error) {
	ref, ok := c.l.f.Calls[x]
	if !ok {
		return nil, t, fmt.Errorf("这次调用的落点没记上")
	}
	// 标准库那几条自己抛出来的错（遍历途中改了容器、向系统要不到东西这一类）说不出自己在哪，
	// 读的就是这个位置里最近摆进来的一次——先把这一个调用点摆上。
	c.markPos(x.Where())
	if ref.Kind == check.CallValue {
		return c.callValue(x, ref, t)
	}
	// 只读借用那一族（标准库组函数）：参数交完就不归它们管了，所以这一段里
	// "从容器位置读走、落在没名字临时槽上"的那一块由这一侧当场还。
	// 容器那几条（add／remove／contains）不在内：add 会把值留在位置里，另有持有者。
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
		// 返回的是那 64 位的位型，跟 @f_sqrt 一样的走法：槽里存的就是这个数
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
			return nil, t, fmt.Errorf("text.split 该写成点名式，前端与后端对不上号")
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
	rest, restT, err := c.argsOf(x.Args, ref.Func)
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

// recv 是方法调用的那一份接收者：排在第一个参数位上，走 rcx。
// 普通函数返回空表，接收者那个位置由被调方的第 0 槽认。
//
// en: recv is the receiver of a method call: it sits in the first argument slot and travels in
// rcx. An ordinary function returns an empty list, and the receiver position is
// recognised by the callee's slot 0.
func (c *fc) recv(x *ast.Call, ref check.CallRef) ([]ir.Val, []ir.T, error) {
	m, ok := x.Callee.(*ast.Member)
	if !ok || ref.Kind != check.CallUser {
		return nil, nil, nil
	}
	if ref.Recv.Kind == check.ErrT {
		// 点号左边是包的挂名（`greet.twice(2)`）：那不是接收者，
		// 这一号调用与被调方第 0 槽认普通函数参数的写法一样。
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
			return nil, nil, fmt.Errorf("这里需要一个值，但 %s 不返回任何东西", describe(a))
		}
		// 传参对值类型就是"给它一份副本"：被调方怎么改都不碰调用方这一个
		v, err = c.copyVal(v, t)
		if err != nil {
			return nil, nil, err
		}
		// 文本交进那一个位置是共用同一块：标上共享的记号，两边到尽头都不归还。
		// 不标的话，调用方手里那一块可以被 `clear`、覆盖位置那一族当场收回，
		// 而这一句调用的被调方正拿着同一个地址读写（实测：`drain(bag, bag[0])` 里
		// `xs.clear()` 之后 `console.print(one)` 打出已经归还的内存）。
		//
		// en: Passing a text into that position shares one block: the shared mark makes neither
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

// argsOf 是调用点那一份实参表：写出来的照旧，**没写出来的从被调方的默认值补上**。
//
// 补在哪儿很重要：默认值是在调用这一侧算的，不是被调方进门时按默认处理——被调方一进门
// 参数槽就得有值，而它不知道来的是实参还是替身。字面量当默认值最省事也最安全：
// 它不读任何东西，因而不存在"这句在调用方这边算，读到的却是调用方的同名变量"那种事。
// 想要 `x:int = 别的变量` 这种默认值，要先定下"在哪个作用域里算"，这一版不接受这种写法。
//
// en: argsOf is the argument list at a call site: what was written stays as written, and WHAT
// WAS NOT IS FILLED FROM THE CALLEE'S DEFAULTS. Where the filling happens matters: defaults are
// computed on the call side, not patched up by the callee on entry - the callee's parameter
// slots must already hold a value on entry and it cannot tell an argument from a stand-in. A
// literal default is the cheapest and safest: it reads nothing, so there is no case of "this
// expression is evaluated on the caller's side but reads the caller's variable of the same
// name". A default like `x:int = someOtherVariable` would first need a decision on "in which
// scope it is evaluated"; this version does not accept that form.
// callValue 是按一个函数值调用那一句：先把地址取出来，实参按那一份函数类型摆。
// 借用位上的实参只读一次，出了这一句就按反序归还；其余那几位不参与归还
// （那六种值类型没有要还的东西），所以整份实参表都挑出这一句的账。
// 值类型那一侧照 `args` 的老规矩整份拷一份给被调方。
//
// en: callValue is the call made through a function value: it first takes the address out and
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
	// 那一个位置没填过函数时是 0（`new C()` 给出的默认值），照着它调用就是跳进空地址。
	// 这一道检查把它挡在 10092 号上，与"对着空句柄调用方法"是同一条。
	c.markPos(x.Where())
	c.guardNotNull(target)
	vals, kinds, err := c.args(x.Args)
	if err != nil {
		return nil, t, err
	}
	// 按值调用走的每一个位置都是只读借用（函数值指向的只能是自己写的那一类函数，
	// 而那一种函数的参数一律是借用）：所以这几个值都留在这一句的账里，
	// 当场造出来的那几块到句尽头归还，被调方那一个位置只是借看一眼。
	keep := []ir.Val{target}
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

func (c *fc) argsOf(list []ast.Expr, fnName string) ([]ir.Val, []ir.T, error) {
	// 开一层窗口，最后把交出去的每一个槽挑出去（那一块的归属由 `takeArg` 与交出那本账
	// 判，被调方带走了的话这里当场还就是拆仍在活动的持有者手里的），剩下没挑出去的——`wear(src[0])` 里
	// 那个 `src[0]` 读走的一个位置——在这一段走完按反序还。先前整段关在这本账外面，那一块没人登记。
	outer, from := c.openWindow()
	vals, kinds, err := c.args(list)
	if err != nil {
		return nil, nil, err
	}
	fn, ok := c.l.f.Funcs[fnName]
	if !ok {
		c.closeWindow(outer, from, vals...)
		return vals, kinds, nil
	}
	for i := len(vals); i < len(fn.Params); i++ {
		p := fn.Params[i]
		if p.Default == nil {
			return nil, nil, fmt.Errorf("%s 的第 %d 个参数 %s 没有默认值，调用时得给", fnName, i+1, p.NameText)
		}
		// 默认值能写成什么由检查器在声明那一处固定：字面量、const 名字与这两样的算术。
		// 少给的那几个参数都在被调方一进门就有值，所以这里就地降那一段——算术里不含函数调用，不会重走一遍调用图。
		//
		// 那一段是在**被调方那份文件里**写的，所以降它时要临时换成那一侧的作用域：本文件的顶层表
		// 与那份文件的路径（引进来的 const 按（文件, 名字）记，路径错了就找不到那个位置），
		// 同时把调用方这一侧的局部量挡在门外——不然调用方一个叫 `STEP` 的局部量会顶掉被调方那个 `const STEP`。
		backScopes, backGlob, backPath := c.scopes, c.glob, c.filePath
		c.scopes = []map[string]ir.Val{{}}
		c.glob, c.filePath = c.l.funcGlobals[fnName], c.l.funcFile[fnName]
		v, vt, err := c.expr(p.Default)
		c.scopes, c.glob, c.filePath = backScopes, backGlob, backPath
		if err != nil {
			return nil, nil, err
		}
		v, err = c.copyVal(v, vt)
		if err != nil {
			return nil, nil, err
		}
		vals = append(vals, v)
		kinds = append(kinds, c.rt(vt))
	}
	// 交出去的每一个槽，被调方不带走的话就归这一层还。有名字的那一类在声明
	// 那一侧已经登记过了（`claim` 看 Facts.Consumed），这一趟管的是**没名字**的：
	// `use([1, 2])`、`use("甲,乙".split(","))`、`keep(box, new Bag(n: 1))`——式子当场新造的一块，
	// 除了这个位置没有第二个地方拿着它，出了被调方就再没人认得。
	for i := range vals {
		if i >= len(fn.Params) {
			break
		}
		src := fn.Params[i].Default
		if i < len(list) {
			src = list[i]
		}
		if c.l.f.Moved[fn.Params[i]] {
			continue // 带走：那一块被 return／写进字段／装进容器／又交出去了，另有出处
		}
		c.takeArg(vals[i], src)
	}
	c.closeWindow(outer, from, vals...) // 交出去的那些槽归上面那本账，中间读走的这几步到这里还完
	return vals, kinds, nil
}

// takeArg 给调用点上这个位置登记一笔持有者。登记不上的几种一律放过（多留一块是漏，不是错）：
// 落点不是帧槽（值直接进寄存器那种）、式子不是当场新造的一块、类型本来不参与析构。
//
// 值类型实参是同一条道理的另一副样子：`args` 那一侧为它整份拷了一块（传参对值类型就是"给它一份副本"），
// 那一块是这一刻为这一个位置造的——写得多有名字都一样，
// `count(q)` 里 `q` 还在，可 `q` 不是这一份。被调方带走了的话上面那条 `Moved` 已经跳过。
// 拷出来的这一块只拆它自己：里面的文本字段是共用那一份，`nef.destroy` 走到文本就不做处理。
//
// en: takeArg registers a holder for this position at a call site. The cases that cannot be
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

// print 把 console.print 摊开：每个值按类型挑例程，值之间一个空格，末尾一个换行。
//
// toErr 是真的那一条 `console.print_error`：它印进标准错误那一个流。
// 去向不是一次性摆在开头，而是每写一段之前都摆一次——实参里再套一个打印，
// 里面那一句会把方向改成自己的，回来时外面这一句还剩几段没写。
//
// en: print expands console.print: each value picks its routine by type, values separated by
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
			// 容器、盒子、struct、class 走打印机：它们要看的形状在运行期才说得清。
			txt, err := c.printVal(v, t)
			if err != nil {
				return err
			}
			sink("@put_str", []ir.Val{txt}, []ir.T{ir.TInt})
			// 打印机返回的那一整段是这一步现造的：字已经写完在屏幕上，这一块没别人拿着
			c.f.Emit(&ir.Call{Fn: "@free_guarded", Args: []ir.Val{txt}, FT: []ir.T{ir.TInt}})
			continue
		}
		routine, k := printRoutine(t)
		if routine == "" {
			return fmt.Errorf("无法打印 %s：运行期还没有对应的例程", t)
		}
		if t.Kind == check.Str {
			// 打印一个空文本不拒绝：那个位置给 `null`，与 class、容器同一种形状（空句柄印 null 的既定答复）。
			// @put_str 读的是块里那两个槽，所以空句柄不能直接交给它——在这儿换成像样的三个字。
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
			// 小数量按位型交给例程：槽里躺的就是那 64 位，按整数搬过去，不碰 xmm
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

// numToString 落 `number.to_string(value)`：基础类型走那四条把值变成文本的例程，
// `struct`／`class`／容器／盒子交给打印机（print.go）。
//
// 与 console.print 用的是同一批算法（intChars、putFloat，以及同一条 cat 的路），
// 所以"印出来的"与"转成文本的"是同一串字——小数照样最短往返、照样必带小数点，
// list与盒子两边印的形状也一模一样。
//
// 小数量按位型交出去：槽里存的就是那 64 位，按整数搬过去，不碰 xmm。
// 文本自己不接（接进来只会白拷一份）。
//
// en: numToString lowers `number.to_string(value)`: the basic types take the four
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
		// 两种话都归前端管：文本进不来是语言规则（`number.to_string` 不接 string，检查就报），
		// 剩下的种类上面几支已经收全——走到这里就是前端与后端对不上号
		switch vt.Kind {
		case check.Str:
			return nil, t, fmt.Errorf("number.to_string 接文本：前端拦下的写法走到了后端")
		default:
			return nil, t, fmt.Errorf("number.to_string 接 %s：前端没拦的写法走到了后端", vt)
		}
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: []ir.Val{v}, FT: []ir.T{ir.TInt}, RT: ir.TInt})
	return d, t, nil
}

// printable 说这一类值要交给打印机（print.go 那个用中间码写的 nef.print）：
// 它们得在运行期看形状——list里有什么、盒子里装的是哪个类型，编译期都不知道。
// `struct` 虽然全是静态字段，也一并走打印机：这样"印到屏幕上的"与"转成文本的"、
// 容器里的与外面套着的，全都出自同一支代码，不会两处各长一个样。
//
// en: printable says this class of value goes to the printer (nef.print, written in
// intermediate code in print.go): it needs its shape at runtime - what a list holds and which
// type a box carries are both unknown at compile time. A `struct`, though entirely static
// fields, also goes to the printer, so that "printed to screen" and "converted to text", and
// the one inside a container and the one outside it, all come from one piece of code and cannot
// grow two shapes.
func printable(t check.Type) bool {
	switch t.Kind {
	case check.List, check.Dict, check.Set, check.Obj, check.Struct, check.Class, check.Json, check.Bytes, check.Socket, check.Listener, check.Process:
		return true
	}
	return false
}

// printVal 返回那一个值打印成的一段文本（新造的一份，动不了原来那块）。
//
// 小数量先取位型：槽里躺的就是那 64 位，按整数搬过去，打印机里那一支 @float_str 自己搬回去。
//
// en: printVal returns the text a value prints to (a freshly made copy; the original block is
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

// mathAction 落数学组那七条：absolute_value、floor、ceiling、round、minimum、maximum、power。
//
// 小数这一支一律先取位型再交给运行期（那条 movq 与别的调用同一搬法），要拿回一个小数量
// 再搬回去——运行期那几条不碰 `ucomisd`（这台机器一执行就当非法指令），minimum／maximum 的
// 方向问的是 @f_order 那个整数位型掩码。
//
// `math.random` 也在这一张表里（种子取系统里的高精度计数器，不另开"设种子"那个开关；
// 空范围报数值组的默认错误码 10020 号），两个入参都是整数，所以走 call2 这一步。
//
// en: mathAction lowers the seven math members: absolute_value, floor, ceiling, round, minimum,
// maximum, power. The float side always takes the bit pattern before handing to the runtime
// (that movq moves like any other call) and takes a float back afterwards - the runtime
// routines never touch `ucomisd` (this machine faults it as an illegal instruction), and
// minimum/maximum ask @f_order's integer bit-pattern mask for direction. `math.random` is in
// this table too (the seed comes from the system's high-resolution counter, with no
// separate "set seed" switch; an empty range reports the numeric group's fallback code 10020);
// both parameters are integers, so it goes through call2.
func (c *fc) mathAction(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	// bits 把一个小数量返回它的 64 位；back 是反方向。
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
	// 那两条不收参数的（π 与小数随机）要在动实参之前答：x.Args[0] 在这种落点上没有东西。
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
	v0, t0, err := c.expr(x.Args[0])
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
		v1, _, err := c.expr(x.Args[1])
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
		v1, _, err := c.expr(x.Args[1])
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
		// 三档答复只有整数那一个形状，所以小数这一侧返回的也是整数
		if t0.Kind == check.Float {
			return call1("@f_sign", bits(v0)), t, nil
		}
		return call1("@i_sign", v0), t, nil
	case "math.set_seed":
		// 只改运行期那个位置状态，不返回东西
		c.f.Emit(&ir.Call{Fn: "@set_seed", Args: []ir.Val{v0}, FT: []ir.T{ir.TInt}})
		return nil, t, nil
	case "math.random":
		v1, _, err := c.expr(x.Args[1])
		if err != nil {
			return nil, t, err
		}
		return call2("@i_random", v0, v1), t, nil
	}
	return nil, t, fmt.Errorf("标准库的 %s 还没接到后端", ref.Std)
}

// osAction 落 path 组、environment 组、file 组往外写与目录那几条、time.sleep 与 regular_expression 那一组。
//
// 它们全是**点名式**：参数都在实参表里，点号左边的 `path`／`environment`／`file`／`regular_expression` 是组名不是值
// （与 math 那几条同一个道理，所以也必须在动实参之前先从名字表里认出来）。
// 入参一律是文本，取用之前先查一次 10092 号——`environment.get(null)` 与 `null.length()`
// 是同一种错，不该到系统调用或匹配机里头去撞。
// `environment.set`／`file.write`／`file.append`／`file.remove` 没有返回值，那几条不发目的格。
// `file.exists` 问的就是"在不在"，与 `path.exists` 同一个答复，所以发的是同一条 @path_exists。
//
// en: osAction lowers path, environment, the write-and-directory members of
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
		return nil, t, fmt.Errorf("标准库的 %s 还没接到后端", ref.Std)
	}
	// 目录那两条是同一条例程的两个答复：要名字还是要全路径，靠尾巴上那一个标志格分。
	// 从前字节读那一条也靠尾巴上一个位置——造 `list<byte>` 要的类型字只有降级这一侧排得出号；
	// 换成 `bytes` 之后形状只有一种，那个位置不必再递。
	var mark ir.Val
	switch ref.Std {
	case "file.list_names":
		mark = ir.K(0)
	case "file.list_names_paths":
		mark = ir.K(1)
	}
	var args []ir.Val
	for _, e := range x.Args {
		v, _, err := c.expr(e)
		if err != nil {
			return nil, t, err
		}
		if v == nil {
			return nil, t, fmt.Errorf("这里需要一个值，但 %s 不返回任何东西", describe(e))
		}
		// 挡空只挡引用位置上的值：`file.read_bytes_from(p, 0, 4096)` 里那个 0 是位置不是空句柄。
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

// netAction 落挂在组名上的那三条返回句柄的：`net.connect(地址, 端口, 超时毫秒)`、
// `net.listen(端口)` 与 `process.start(那一串命令行)`。
// 三条返回的都是操作系统给的那一类句柄，不是堆上的一块，所以登记持有者那一步走的是
// `claim`（`closer` 那个位置），到作用域尽头发的是它自己那一条收尾。
//
// 实参一律按只读借用算：地址那一段文本与那一串命令行都由运行期翻成宽字符读一次。
//
// en: netAction lowers the three group functions that return a handle: `net.connect(address,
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
	var args []ir.Val
	for _, e := range x.Args {
		v, vt, err := c.expr(e)
		if err != nil {
			return nil, t, err
		}
		if v == nil {
			return nil, t, fmt.Errorf("这里需要一个值，但 %s 不返回任何东西", describe(e))
		}
		if !vt.ByValue() {
			c.guardNotNull(v)
		}
		args = append(args, v)
	}
	// net.listen 的地址可省：省掉时补一个 0，运行期把它读成 0.0.0.0。
	// 与 httpAction 的“省掉交 0”同一做法——默认值不在这里求，调用点只给个哨兵。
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

// threadAction 落 `thread.start(被起的函数, 那一个实参)`。
//
// 与 netAction 那三条的分别是两处：
//
//	第一个位置要的是那一个函数的入口地址。写出来的函数名由检查那一侧记进 FuncRefs，
//	`c.expr` 因此给出的是 `ir.Fn(规范名)`，发码时是一条 `lea`；`fn` 名字给出的就是它自己那一个
//	位置里存的地址。两种都是 64 位的一个数，运行期不区分。
//	第二个位置是**交出去**的，不是只读借用：交进去之后原来那个名字当场作废（检查那一侧
//	已经把这一笔记进 Moved），所以这一段要把中间那几步产生的值从"这一句尽头归还"那本账里
//	挑出去——不挑出去就有两个持有者：这一句的清理代码拆一次，那条线程结束时又拆一次。
//
// 句柄本身按 `claim` 登记，收尾例程是 `@thread_join`（见 closerOf）：名字走到作用域尽头时
// 自动等一次，并归还那条线程的运行期状态块。
//
// en: threadAction lowers thread.start(function, argument). It differs from the three above in two
// places. The first position wants the entry address of that function: the checker records a
// written function name in FuncRefs, so c.expr yields ir.Fn(canonical name), which the emit step
// turns into one lea, while an fn name yields the address sitting in its own slot - either way a
// 64-bit number the runtime does not distinguish. The second position is given away, not borrowed
// read-only: the original name is void from that moment (the checker has booked it in Moved), so
// this stretch lifts the values produced along the way out of the "returned at the end of this
// sentence" ledger - otherwise there would be two holders, one dismantling at the sentence's end
// and another when that thread finishes. The handle itself is registered through claim, with
// timeFormatUtc 把字面量模式串在编译期展开成一串现成的运行期调用：先用 @time_parts
// 把秒数拆进一块内建 Calendar，再按记号读字段、@int_str 成文本、@str_pad 补前导 0，
// 逐段 @str_cat 接起来。普通字节按原文合成一段文本接进去。模式串不是字面量时报错——
// 检查阶段已经拦住，这里是后端这一侧的默认处理。
//
// en: timeFormatUtc expands a literal pattern at compile time into existing runtime calls:
// @time_parts splits the seconds into a built-in Calendar block, each token reads a field,
// @int_str plus @str_pad pads it, and the pieces are joined with @str_cat. Literal bytes are
// joined in as one text. A non-literal pattern is refused here as a backstop - the checker
// already rejects it.
func (c *fc) timeFormatUtc(x *ast.Call, t check.Type) (ir.Val, check.Type, error) {
	sec, _, err := c.expr(x.Args[0])
	if err != nil {
		return nil, t, err
	}
	lit, ok := x.Args[1].(*ast.Lit)
	if !ok || lit.Kind != "string" {
		return nil, t, fmt.Errorf("time.format_utc 的模式串要写死的一段文本")
	}
	pattern := lit.Text

	// 造一块内建 Calendar：尺寸与类型字从 c.l.f 里那张内建表来，与 time.calendar 同路。
	calType := check.Type{Kind: check.Struct, Name: "Calendar"}
	tag, ok := c.l.tagOf(calType)
	if !ok {
		return nil, t, fmt.Errorf("Calendar 的类型字没排上")
	}
	block := c.f.Temp()
	c.f.Emit(&ir.Call{D: block, HasD: true, Fn: "@alloc",
		Args: []ir.Val{ir.K(c.l.f.BlockSize(calType)), ir.K(tag)},
		FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	c.f.Emit(&ir.Call{Fn: "@time_parts", Args: []ir.Val{sec, block}, FT: []ir.T{ir.TInt, ir.TInt}})

	// 结果从空文本起头。静态空串用文本池里的一段。
	result := c.f.Temp()
	c.f.Emit(&ir.Mov{D: result, S: c.l.msg(""), T: ir.TInt})

	cat := func(piece ir.Val) {
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@str_cat", Args: []ir.Val{result, piece},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		result = d
	}

	// 记号 → (字段偏移, 宽度)。yyyy 四位年，其余两位。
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
		// 负数年份照实写：-1 补成 00-1 就不是 -1 了，文档承诺的是照实写。
		// 两支都往同一个预先占好的位置里写结果，出了分支再拼一次：
		// 不能在分支里各拼一次，那会让汇合处的 result 指向只在其中一支定义过的临时号。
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
		// @str_pad(文本, 宽度, 填充, 模式=0 补在头)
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

// threadAction 落 `thread.start(被起的函数, 那一个实参)`：句柄是那张线程表的表项，
// 第二个入参是交出去的（不是只读借用），见上文与 thread's runtime state block 那段说明。
//
// en: threadAction lowers `thread.start(function, argument)`: the handle is an entry in the
// thread table, and the second argument is given away rather than borrowed read-only.
func (c *fc) threadAction(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	target, vt, err := c.expr(x.Args[0])
	if err != nil {
		return nil, t, err
	}
	if target == nil {
		return nil, t, fmt.Errorf("这里需要一个值，但 %s 不返回任何东西", describe(x.Args[0]))
	}
	if vt.Kind != check.FuncVal && vt.Kind != check.FuncT {
		return nil, t, fmt.Errorf("thread.start 的第一个位置要的是函数，给的是 %s", vt)
	}
	back := c.noBorrow()
	arg, at, err := c.expr(x.Args[1])
	if err != nil {
		back()
		return nil, t, err
	}
	back()
	if arg == nil {
		return nil, t, fmt.Errorf("这里需要一个值，但 %s 不返回任何东西", describe(x.Args[1]))
	}
	if !at.ByValue() {
		c.guardNotNull(arg)
	}
	d := c.f.Temp()
	c.shareText(arg, x.Args[1], at) // 那一条线程拿的是调用方手里同一块：标成共用，两边都不归还
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@thread_start", Args: []ir.Val{target, arg},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	return d, t, nil
}

// httpAction 落那三条：底层 `http.request(方法, 网址, 头, 字节块, 超时毫秒, 忽略证书错误, 应答上限)`
// 与它的两个封装 `http.get(网址, 超时毫秒)`、`http.post(网址, 字节块, 超时毫秒)`。
//
// 一次请求由运行期那五条排成一条直路（那张表写在 `internal/runtime/http.go` 头上）。顺序是有
// 讲究的：`@http_begin` 排第一，问系统那七步全在这一条里——它不成的话那块 `Response` 还没造，
// 抛出去时手上没有登记着的块。成了才 `@alloc` 那一块（尺寸与类型字只降级这头知道，同
// `time.calendar` 那一手），后面三条各自把问到的那个位置写进它：列表与字节块都在运行期那一条里
// 另起一块、直接落进字段，这一侧因此没有中间值要登记，到句尽头该拆的是那一块，按
// 形状表递归（`headers` 与 `body` 两格归它）。
//
// 封装那两条把方法、头与两个开关四格都交 0：运行期见到方法那个位置是 0，就按"有没有正文"
// 选 GET 或 POST，头那个位置是 0 就不追加任何头。末两个位置省掉时这一侧补 0（检查器只许省
// 带默认值的那几个，见 `internal/check/expr.go` 的 `omitsOnlyDefaults`）。
// 实参一律按只读借用算：网址、头与正文系统都只读一次。
//
// en: httpAction lowers the three members: the primitive `http.request(method, url, headers,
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
// the shape table (the headers and body two slots belong to it). The two wrappers pass 0 in the
// method, headers and two switch positions: seeing 0 for the method, the runtime picks GET or
// POST by "is there a body", and 0 for the headers adds none. Omitted trailing arguments are
// filled with 0 on this side (the checker only lets a caller omit positions that carry a default,
// see omitsOnlyDefaults in internal/check/expr.go). Arguments are all read-only borrows: the URL,
// the headers and the body are each read once by the system.
func (c *fc) httpAction(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	// 实参按写出来的先后逐个降：式子里带调用时，先后就是执行的先后。
	vals := make([]ir.Val, len(x.Args))
	kinds := make([]check.Type, len(x.Args))
	for i, ax := range x.Args {
		v, vt, err := c.expr(ax)
		if err != nil {
			return nil, t, err
		}
		vals[i], kinds[i] = v, vt
	}

	// 正文那一个位置写的是一棵树：先把整棵树渲染成一段文本，再把那一段编成字节块。
	// `@http_begin` 发完就不再拿那一块，所以两块都在这一句里还掉，不交给谁持有。
	//
	// en: Writing a tree in the body position: the whole tree renders to one text first, and that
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
	if bodySlot >= 0 && kinds[bodySlot].Kind == check.Json {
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
		// @http_begin 会在坏网址、超时等路上抛出；抛出时这一句到不了下面那一条 @free_guarded。
		// 把这一块登记进当前帧的临时账：帧尾与抛出的清理都会归还它。成功路径归还后把这个
		// 位置抹成 0，帧清理再来一次看到空句柄就是空操作，不会双重释放。
		if d, err := c.l.descOf(check.Type{Kind: check.Bytes, Name: "bytes"}); err == nil {
			c.temps = append(c.temps, own{slot: block, desc: d})
		}
	}

	// 三个成员落到同一段码。封装那两条把方法与两个开关都交 0：运行期见到方法那个位置是 0
	// 就按"有没有正文"选 GET 或 POST，与加这一条之前走的是同一条路。头那一个位置默认也是 0
	// （"不追加任何头"），写了第三个（get）或第四个（post）实参才把用户那一条 `list<string>` 交下去。
	//
	// en: All three members land in the same stretch of code. The two wrappers pass 0 for the
	// method and both switches: seeing 0 in the method position, the runtime picks GET or POST by
	// whether there is a body - the same route as before this member was added. The header slot
	// also defaults to 0 ("append no headers"); only when the third (get) or fourth (post)
	// argument is given is the caller's `list<string>` handed down.
	var url, send, ms, method, headers, ignoreV, maxV ir.Val = ir.K(0), ir.K(0), ir.K(0), ir.K(0), ir.K(0), ir.K(0), ir.K(0)
	switch ref.Std {
	case "http.get": // (网址, 头, 超时毫秒)
		url = vals[0]
		if len(vals) > 1 {
			headers = vals[1]
		}
		if len(vals) > 2 {
			ms = vals[2]
		}
		if !kinds[0].ByValue() {
			c.guardNotNull(url)
		}
	case "http.post": // (网址, 正文, 头, 超时毫秒)
		url, send = vals[0], vals[1]
		if len(vals) > 2 {
			headers = vals[2]
		}
		if len(vals) > 3 {
			ms = vals[3]
		}
		if !kinds[0].ByValue() {
			c.guardNotNull(url)
		}
		if !kinds[1].ByValue() {
			c.guardNotNull(send)
		}
	default: // http.request：(方法, 网址, 正文, 头, 超时毫秒, 忽略证书错误, 应答上限)
		method, url, send, headers, ms = vals[0], vals[1], vals[2], vals[3], vals[4]
		if !kinds[0].ByValue() {
			c.guardNotNull(method)
		}
		if !kinds[1].ByValue() {
			c.guardNotNull(url)
		}
		if len(vals) > 5 {
			ignoreV = vals[5]
		}
		if len(vals) > 6 {
			maxV = vals[6]
		}
	}

	tag, ok := c.l.tagOf(t)
	if !ok {
		return nil, t, fmt.Errorf("%s 的类型字没排上", t)
	}
	c.f.Emit(&ir.Call{Fn: "@http_begin", Args: []ir.Val{url, send, ms, method, headers, ignoreV, maxV},
		FT: []ir.T{ir.TInt, ir.TInt, ir.TInt, ir.TInt, ir.TInt, ir.TInt, ir.TInt}})
	if sentBody != nil {
		c.f.Emit(&ir.Call{Fn: "@free_guarded", Args: []ir.Val{sentBody}, FT: []ir.T{ir.TInt}})
		c.f.Emit(&ir.Mov{D: sentBody, S: ir.K(0), T: ir.TInt}) // 帧清理那一次看到空句柄
	}
	// 四个位置都只被读一次（网址拆完就写进状态格、正文发出去就没人再拿、头逐条追加完、
	// 方法比完就交给系统），所以当场造出来的那几块由 `call` 开头那一层只读借用的窗口归还，
	// 与其他每一组标准库动作同一条路（`noteFreshValue`）。
	//
	// en: All four positions are read once - the URL is cracked into state cells, the body goes out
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

// textFunc 落挂在组名上的那七条转换：带进制的读与写、字节表那一双、base64 那一双、
// JSON 转义那一条，与把 base64 读成 `bytes` 的那一条。
//
// 参数一律按只读借用算（标准库不收留值），返回来的那一份是新造的——
// 读的那几条从传进去的文本或字节表里各造一个新对象，写的那几条造一段新文本，
// 传进来的那一个句柄一个位置都不动。
//
// en: textFunc lowers the seven conversions hanging on the group name: reading and writing with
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
	}[ref.Std]
	if fn == "" {
		return nil, t, fmt.Errorf("标准库的 %s 还没接到后端", ref.Std)
	}
	var args []ir.Val
	for _, e := range x.Args {
		v, vt, err := c.expr(e)
		if err != nil {
			return nil, t, err
		}
		if v == nil {
			return nil, t, fmt.Errorf("这里需要一个值，但 %s 不返回任何东西", describe(e))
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

// stdAction 降挂在文本与list上的那批动作：大小写、去两头、找、换掉、按码点切一段、
// 拆成码点list、把list跨成串。无法识别的组名（`math.*`、`path.*`、`file` 的写、`regular_expression.*`）
// 在入口处按名拒绝并报"这一版还没做到它"，不发半截产物——先看表再动实参，是因为
// `math.absolute_value(-7)` 那一种点号左边是组名不是值，拿它当接收者降一次，报错就缺了主语。
//
// 成员式（`s.trim()`）的接收者在点号左边，实参表里不含它；点名式（`text.join(list, 分隔)`）
// 两个都在实参表里。两边都是**只读借用**，所以这里不 copyVal：返回的是新造的一块，
// 原来那一块动不了，也不需要为了"怕被改"而先拷一份。
// 借来的文本可能是空的，取用之前一律先做一次 10092 号空句柄检查；`s.slice(1, 3)` 那两个下标是整数，
// 不在这条规则内，所以哪些位置是文本按位置记一张表，而不是在循环里推测类型。
//
// en: stdAction lowers the actions hanging on text and list: case, trimming, searching,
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
	case "text.to_int_in_base", "number.to_string_in_base", "text.from_bytes", "text.to_base64", "text.from_base64", "text.escape_json", "bytes.from_base64":
		return c.textFunc(x, ref, t)
	case "time.now", "time.elapsed":
		// 这两条不收参数，返回的一个位置整数、一个位置小数（小数量返回 xmm0，发射器按 RT 识别）
		d := c.f.Temp()
		rt := ir.TInt
		fn := "@time_now"
		if ref.Std == "time.elapsed" {
			rt, fn = ir.TFlt, "@time_elapsed"
		}
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, RT: rt})
		return d, t, nil
	case "time.calendar":
		// 块在这儿造（尺寸与类型字都从内建那张字段表来），七个整数由 @time_parts 按
		// 0、8、…、48 写进去。返回的是新造的一块，所以接住它的名字登记成持有者，
		// 没人接的（`time.calendar(t);` 单独一句）到句尽头拆掉
		sec, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		tag, ok := c.l.tagOf(t)
		if !ok {
			return nil, t, fmt.Errorf("%s 的类型字没排上", t)
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@alloc",
			Args: []ir.Val{ir.K(c.l.f.BlockSize(t)), ir.K(tag)},
			FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
		c.f.Emit(&ir.Call{Fn: "@time_parts", Args: []ir.Val{sec, d}, FT: []ir.T{ir.TInt, ir.TInt}})
		return d, t, nil
	case "time.format_utc":
		// 模式串必须是字面量：在编译期把记号展开成一串 @str_cat，块与补位都用现成的例程，
		// 不另写一套运行期排版。秒数照 time.calendar 那条路拆进一块内建 Calendar，
		// 再按字段偏移读出来。非字面量的模式串在检查阶段就被拒（见 check/expr.go）。
		return c.timeFormatUtc(x, t)
	case "thread.start":
		// `thread.start(被起的函数, 那一个实参)`：返回的是线程句柄，形状与上面那三条同档
		//（手上那一个数是运行期那张表的表项），但第二个入参是**交出去**的，不是只读借用——
		// 见 threadAction。
		return c.threadAction(x, ref, t)
	case "net.connect", "net.listen", "process.start":
		// 三条组函数 `net.connect`、`net.listen` 与 `process.start`：入参都是整数与文本，返回的都是操作系统给的那一类句柄。
		// 端口越界与解析不到都由运行期报（10104／10103），起不成那个程序也是（10111），
		// 检查这一侧看不到值。
		return c.netAction(x, ref, t)
	case "http.get", "http.post", "http.request":
		// 三条组函数：底层 `http.request` 与它的两个封装。一次请求由运行期那五步排成一条直路，返回的是内建那只 `Response`。
		return c.httpAction(x, ref, t)
	case "bytes.allocate":
		// `bytes.allocate(容量)` 那一档：造一块连着摆的字节，长度定下之后不再增减。
		// 负的字节数由 @bytes_new 当场抛 10030 号（容器那一段的默认错误码检查）——那一个数
		// 常来自变量与 `file.size`，检查这一侧看不到，无法在编译期拒绝。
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
		"file.read_bytes", "file.write_bytes",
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
		// 返回的是 `bytes` 那一块，不再需要一个容器的类型字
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
		// 清单里那几块连着摆成一块新的。收下的只有清单那一个句柄，
		// 块里的内容一律抄走不留（与 `text.join` 同一套处理），所以清单与它的内容照旧归清单自己。
		fn = "@bytes_join"
	default:
		return nil, t, fmt.Errorf("标准库的 %s 还没接到后端", ref.Std)
	}

	textArgs := map[string][]bool{
		"string.contains":      {true},
		"string.index_of":      {true},
		"string.last_index_of": {true},
		"string.repeat":        {false}, // 那个位置是次数，不是文本
		"string.starts_with":   {true},
		"string.ends_with":     {true},
		"string.pad_start":     {false, true}, // 宽度是码点数，填充才是文本
		"string.pad_end":       {false, true},
		"string.replace":       {true, true},
		"string.slice":         {false, false},
		"text.join":            {false, true}, // list那个位置另做判断，分隔是文本
		"bytes.join":           {false},       // 只有清单那一个句柄
	}[ref.Std]

	// val 降一个实参：文本要先挡空句柄，整数不挡
	val := func(e ast.Expr, isText bool) (ir.Val, error) {
		v, _, err := c.expr(e)
		if err != nil {
			return nil, err
		}
		if v == nil {
			return nil, fmt.Errorf("这里需要一个值，但 %s 不返回任何东西", describe(e))
		}
		if isText {
			c.guardNotNull(v)
		}
		return v, nil
	}
	var args []ir.Val
	if ref.Std == "text.join" || ref.Std == "bytes.join" {
		lst, err := val(x.Args[0], false)
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(lst)
		args = []ir.Val{lst}
		if ref.Std == "text.join" {
			sep, err := val(x.Args[1], textArgs[1])
			if err != nil {
				return nil, t, err
			}
			args = append(args, sep)
		}
	} else {
		m, ok := x.Callee.(*ast.Member)
		if !ok {
			return nil, t, fmt.Errorf("标准库的 %s 该写成点名式，前端与后端对不上号", ref.Std)
		}
		recv, err := val(m.What, true) // 点号左边那一截一定是文本
		if err != nil {
			return nil, t, err
		}
		args = append(args, recv)
		for i, e := range x.Args {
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

// ---- 语句 ----

func (c *fc) stmt(s ast.Stmt) error {
	// 检查点排在每一条语句的最前面：这一处是全部语句唯一的入口（函数体、顶层、循环体、
	// 分支、try 的体都从这儿走），所以只这一处插就够了。它不能往后挪一步——
	// ir.IfOverflow 说的是"上一条 add／sub／imul 翻掉了没有"，中间插一条东西就接错地方。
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
		// struct 是值类型：`let q:P = p` 之后 p 还能用，所以必须另起一块，不能照抄句柄。
		// 初值本来就是"这一句才造出来的那一块"（`Row { ... }` 字面量、`time.calendar(...)`
		// 这类标准库返回的 struct、从容器位置读走时已经拷过一份的那一块）就不用再拷：
		// 除了这个名字没别人拿着，多拷一份反而把原来那一块丢在堆上（实测每轮留 24 与 64 字节）。
		// 判据与 claim 那一条同一个，不用 `argOwnedByCaller`——它把"交出去过的名字"也算成最后一份，
		// 而值类型的名字不管交出过没交出过，读了都还得拷一份。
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
		// 初值那一句里中间读走的几步在这一趟还掉；最外面那一个（拷过之后的那一个）
		// 留给这个名字，它是新的持有者。
		c.closeWindow(outer, from, v)
		c.shareText(v, x.Value, vt) // 这个名字与初值那一边共用一块：标上共享，两边都不归还
		if g, ok := c.l.glob[x]; ok {
			c.f.Emit(&ir.Mov{D: g, S: v, T: c.rtOf(x.Typ)})
			c.takeTop(g, x, vt, copied) // 静态槽那个位置留给程序尽头归还（原因见 takeTop 的说明）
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
		// 这一句里中间那几步读走的，落点都没有名字，上面那一趟按读走的反序还掉。
		// 最外面那一个值要是也从那个位置里读走的，这一趟就顺手把它还了，并且把那个槽抹成 0
		// ——所以下面那句尽头析构走到时看见的是空句柄，不会拆第二遍。
		c.closeWindow(outer, from)
		// 这一句没人接住那个值，到了句尽头就析构。走得到的只有四种——从容器位置读走的那一份、
		// 标准库现造的那一份、拼出来的一串、当场新造的一块；判断复用 `argOwnedByCaller`（与容器
		// `add` 的键、`d.get` 的默认值同一套处理）。光写一个名字的 `s;` 不在内：读名字没有新造出
		// 持有者，那一个名字的主人早在声明那一处登记过了。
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
		// `return this.s` 交出去的是对象自己那一块，必须拷；`return p` 那一种其实可以直接交出，
		// 但区分两种情况要全程追踪这个名字的来源，所以先一律拷：多拷不会错，省下来才是要小心出错的地方
		v, err = c.copyVal(v, t)
		if err != nil {
			return err
		}
		// `return xs[0][0]` 的那个 `xs[0]` 是本帧中间读走的一步，出这一帧之前还掉；
		// 返回的那一个位置（拷过之后的那一个）留给调用方。
		c.closeWindow(outer, from, v)
		// 文本要在出这一帧之前标上共享：源那一个名字也是本帧登记的持有者，
		// 下面那一条出帧的路会把它归还掉，而调用方手里就是同一块。
		c.shareText(v, x.Val, t)
		// 退出清理代码：这一帧到此为止，登记过的都还掉——**除了那一个可能正是交出去的值自己的位置**
		if err := c.runFinaleTo(0); err != nil {
			return err
		}
		c.popsTo(0)
		c.leaveFrame(c.returnKeep(x.Val, t))
		c.f.Emit(&ir.Ret{D: v, Has: true, T: c.rt(t)})
		return nil

	case *ast.Break:
		if len(c.brk) == 0 {
			return fmt.Errorf("break 不在循环里，检查器本该拦住")
		}
		// 跳出循环要把这一圈块里登记过的还掉：`end` 标签在块尾析构之外，不垫就等于每轮漏一块。
		// 记录本身不动（正常走完那一路的 close() 还要自己发一遍），两条路各走一次不会重还。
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
			return fmt.Errorf("continue 不在循环里，检查器本该拦住")
		}
		// continue 的落点就在本圈圈尾之前，那一圈的析构照样走完——只欠 try 体那几颗处理器记录。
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
	return c.atError(s.Where(), "还不支持这条语句 %T", s)
}

// tryStmt 降 `try { 体 } catch (code, msg, at, trace) { 接住块 }`。
//
// 进来先挂一层处理器，接住块的开头当参数交给运行期；体正常走完就把这一层摘掉，
// 中间任何一处抛（手写的 throw，或 31／32／33／92／11／21／22／91 那些内建错）
// 都由运行期把栈摆回这一层的样子，直接跳进接住块。
// 码与话躺在 rax／rdx 里，接住块开头那一步把它们落进两个局部量的槽。
// 第四个名字 `trace` 可以省；写了才在接住块开头叫一次 @trace_text，
// 把抛出那一刻捕获下来的那一串项排成一份文本。
//
// en: tryStmt lowers `try { body } catch (code, msg, at, trace) { handler }`. It first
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

	// 这一层 try 记在 c.tryRegs 上：`finally` 那一段要等四条出口各自发一遍，早退那三条路
	// 靠这张表找到该发的那一段。
	region := len(c.tryRegs)
	c.tryRegs = append(c.tryRegs, tryRegion{stmts: x.Finally, finally: x.HasFinally})
	defer func() { c.tryRegs = c.tryRegs[:len(c.tryRegs)-1] }()

	c.f.Emit(&ir.PushHandler{Catch: catch})
	// 本帧在这层 try 体里登记的每一笔都从下标 from 起记在 c.held 上。抛出从被叫的那一帧里
	// 走出来时没人释放它们——那一趟不经过本帧的任何退出清理代码，接住块直接就开始跑了。
	from := len(c.held)
	c.open()
	// 记下这一层：抛出去最多还到这里为止——try 体外面的那些名字，接住块接着还要读。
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
	// 体里那几处 `return`／`break`／`continue` 各摘过一次，那是它们各自那条路的事；
	// 走到这儿的是"体正常走完"这一条路，这一层记录还在链上，下面 popHandOf 要照发。
	c.restoreHands(bodyHands)
	c.tries = c.tries[:len(c.tries)-1]
	inBody := c.held[from:]
	c.close()
	// 走完这一条：先把这一层的处理器摘掉，再跑收尾——收尾里再抛出去的那一条不该由本层接住。
	c.popHandOf(region)
	if x.HasFinally {
		if err := c.runFinally(x.Finally); err != nil {
			return err
		}
	}
	c.f.Emit(&ir.Jump{To: after})

	c.f.Emit(&ir.Lbl{At: catch})
	// 抛出走到这一层时，运行期走路那一步已经把处理器摘了，账跟着对上。
	c.dropHandOf(region)
	c.open()
	code := c.f.Temp()
	msg := c.f.Temp()
	at := c.f.Temp()
	// 码、话与位置要先落进三个局部量：下面那段垫子还是要 call 出去的，rax／rdx／r9 里那三个
	// 一过 call 就没了。
	c.f.Emit(&ir.Catch{D: code, E: msg, A: at})
	// 接住块开头补还本帧这一层 try 体里登记的那些。同一帧抛出去那一路已经由
	// leaveToHandler 还过，抹了零的位置第二次走到就是空操作，所以这一段重复不花钱也不出错。
	c.destroyAll(inBody)
	// 第四个名字写了才排那一份文本：@trace_text 把抛出那一刻捕获下来的那一串项抄成一份文本。
	// 没写就连这一次 call 都不发——一条反复抛出又接住的循环不写那一个名字就不会一圈要一块。
	// 写了的那一份是新要到的一块，所以跟着登记一笔：这一段走到尽头、以及从这里再抛出去都还掉。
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
			// 接住块里再抛出也要先跑收尾：再挂一层处理器，落点是下面那一段"跑完收尾接着往外传"。
			c.pushHand(mark, region, rethrow)
			// 抛出去落到的仍是本帧这一条：这一帧还要接着跑收尾，所以**不许**释放到外层那一层去。
			// `finally` 是写在包住这层 try 的那一段里的，那一段里的名字它照样看得见——按外层那一层
			// 释放的话（原先如此），收尾读到的会是一个被抹成空句柄的位置，`console.print` 当场抛 10092。
			// 记进 c.tries 之后，leaveToHandler 只还到本层这个位置：try 体里那些（接住块入口已经
			// 归还过）与接住块自己的局部量，外层的一概不动。
			c.tries = append(c.tries, mark)
		}
		catchHands := c.saveHands()
		for _, s := range x.Catch {
			if err := c.stmt(s); err != nil {
				return err
			}
		}
		// 同体那一段：接住块里的早退路摘的是它们自己那条路，接住块正常走完这一条路上
		// 这一层记录还在，下面 popHandOf 要照发。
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
			// 接住块里又抛出一条：这一条接管，原来那一条丢掉（第二段裁定），
			// 但收尾要先跑完——落在这里的就是那一条新的抛出。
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
			// `try / finally` 没有接住块：收尾跑完，原来那一条接着往外走。
			c.f.Emit(&ir.Call{Fn: "@rethrow", Args: []ir.Val{code, msg, at}, FT: []ir.T{ir.TInt, ir.TInt, ir.TInt}})
		}
	}
	c.f.Emit(&ir.Lbl{At: after})
	return nil
}

// switchStmt 降 `switch (判定) { 标签 { } default { } }`。
//
// 发成一条一条的顺序比较：先把所有分支的标签试一遍，谁匹配就跳去谁的体，
// 一个都没匹配上就走 default（没写 default 就走尾巴）。判定值只算一次。
//
// 文本判定按内容比，别的都比那 64 位。贯穿没有：每个体走完直接跳出，
// 语言规则在"改了枚举没人提醒"与"提醒"之间选了前者。
//
// en: switchStmt lowers `switch (value) { labels { } default { } }`. It emits
// sequential comparisons: try every branch's label, jump to the body of whichever matches, and
// with no match take default (or the tail when no default was written). The scrutinee is
// computed only once. Text compares by content, everything else by the full 64 bits.
// There is no fallthrough: every body jumps out when done - the language rule accepts that
// "adding an enum member will not remind you".
func (c *fc) switchStmt(x *ast.Switch) error {
	// 判定与各个标签都是"比完就没人要"的那几块，登记在这一层；等所有分支的体都发完、
	// 走到收尾那个位置之后一起还——比之前就还会把正在比的这一块拆掉。
	swOuter, swFrom := c.openWindow()
	head, ht, err := c.expr(x.Head)
	if err != nil {
		return err
	}
	isStr := ht.Kind == check.Str
	end := c.f.Fresh()
	def := c.f.Fresh()
	// 第一遍只发比较：每个分支的落点标号先记下来，第二发体时要拿同一批标号，
	// 现要会要出新的号，跳过来的那些就成了死号。
	bodies := make([]ir.Label, len(x.Cases))
	for i, cs := range x.Cases {
		if len(cs.Labels) == 0 {
			continue // default 的体排在下面，这里没有标签要试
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
	// 没写 default 的 switch（枚举列全了就不必写）也要有个去处：直接收尾。
	// 这一步不能省，否则那条 jmp 指向一个没人落过的标号，装配当场就报"标号没有落点"。
	swPending := len(c.temps)
	c.borrow = swOuter // 分支的体里各句各开各的窗口，不再挂在这一层
	if !x.HasDefault {
		def = end
	}
	c.f.Emit(&ir.Jump{To: def})
	for i, cs := range x.Cases {
		// default 的落点必须摆在它自己那段体*之前*：摆到后面去就成了"跳过体直接收尾"
		body := def
		if len(cs.Labels) > 0 {
			body = bodies[i]
		}
		c.f.Emit(&ir.Lbl{At: body})
		c.open()
		// 这里不压 brk：break 只属于循环（与检查器同一条语言规则），写在 switch 里
		// 也是跳出外面那圈，不是跳出 switch。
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
	// 走到这里判定与标签那些块都比完了：按比的反序还掉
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
	// 往一棵 Json 的一个位置里写：右边那一个值不住进那一个位置，它是"读一次就丢"的来源——
	// 逐格变成节点之后进树的是那一个新节点。所以这一句自己开一层只读借用的窗口，
	// 把右边现造的那一块登记上，收尾除了那个节点以外一律归还。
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
	// 整份赋值同理：左边那一个名字赋完之后右边还得能用，所以给过去的必须是一块新的。
	// 右边本来就是这一刻才造出来的那一块（`r = Row { ... }`、`xs = [1, 2]`）就不要再拷一次——
	// 拷出来的归这个名字，原来那一块从此没人析构。判据与声明那一侧完全相同。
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
	// 等号右边那一句里中间读走的几步在这一趟还掉，最外面那一个交给左边那个位置。
	c.closeWindow(outer, from, v)
	c.shareText(v, x.Value, vt) // 左边那一个位置与右边那一边共用一块：标上共享，两边都不归还
	return c.storeTo(x.Target, v, vt)
}

// storeTo 把算好的一个值写回某处：局部槽、方法体里直接写的字段名、本文件顶层的名字、
// 对象的一个字段、容器的一个位置。`i++` 那一条也走这里——它就是读出来、加一、写回去，
// 两条路共用同一套目标形状，免得其中一条漏了越界或窄字段的处理。
//
// 左边那一条路径上读走的那几步也是这一句的中间步骤：写回走完就没人拿着，按反序还掉。
// 这条语言规则定下之后，走得到的只剩两类——值类型那个位置（`cs[0].n = 1` 的那个 `cs[0]`）与字段
// （`b.kids[0] = 7` 的那个 `b.kids`），它们读出来是地址与句柄，本来就不另起一块。
// 路径里真会多出一块的是 `d[键] = 值` 的那一把键：它住进桶里那个位置，持有者是那个位置，从这本账里挑出去。
//
// en: storeTo writes a computed value back somewhere: a local slot, a field name written bare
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
	defer c.noBorrow()() // 赋值：名字与位置接过去就是新的持有者，这一头不许当场还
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
				return nil, fmt.Errorf("%s 是字段，可这个方法体里没有 this：接收者没落到第 0 槽", t.Text)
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
		// 顶层那一个名字与本文件那一层作用域里的名字同一本账：登记在册才拆（freeNameOld 那里说的是什么情形）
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
		// 往容器的一个位置里写：list 的越界由 @list_at 当场抛（10031 号），与读用的是同一条检查
		base, bt, err := c.expr(t.What)
		if err != nil {
			return nil, err
		}
		at, _, err := c.expr(t.At)
		if err != nil {
			return nil, err
		}
		c.markPos(t.Where()) // 往一个位置里写：越界、没有这个键、遍历途中改了容器都从这一处报
		c.guardNotNull(base)
		if bt.Kind == check.Json {
			// 树上写一个位置：方括号里是文本走 `set`，是整数走 `replace_at`，
			// 两条都在放进去之前把换下来的那棵子树拆掉。那一个节点归树上的位置持有，
			// 所以从这一句的中转账里挑出去（与字典那一条把键挑出去同一件事）。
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
			// `d[k] = v` 与 `d.set(k, v)` 是同一条语言规则：没有这个键就是添一条，
			// 所以这里不能走 @map_at——那一条找不到键要抛 10032 号。
			// 键的类型不含小数，所以它不必先转位型。
			c.shareText(at, t.At, bt.Args[0]) // 桶里那一个键的位置与来路那一边共用一块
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
			// 覆盖就是换持有者：被换下来的那一块当场析构掉。list的位置读出来是
			// **读走**（那个位置之后返回空句柄），所以除了这个位置没人拿着它，拆它安全。
			// 顺带给这个位置记一次"改过次数"：正在遍历这条list的那一圈借的就是旧的那一块。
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
	return nil, c.atError(target.Where(), "还不支持往 %s 上赋值", describe(target))
}

// ownerType 是方法所属那个类的类型；普通函数上是空名字，查字段表自然查不到东西。
//
// en: ownerType is the type of the class a method belongs to; an ordinary function has an empty
// name here, so looking up a field table naturally finds nothing.
func (c *fc) ownerType() check.Type {
	return check.Type{Kind: check.Class, Name: c.owner}
}

func (c *fc) ifStmt(x *ast.If) error {
	ends := make([]ir.Label, len(x.Conds))
	for i, cond := range x.Conds {
		// 条件那一个布尔值没人接住，中间读走的那几步也算完就当还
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
	// 条件这一句没有接住值的人：中间读走的那几步算完就当还，比较本身只看得见最外面那一个
	c.closeWindow(wOuter, wFrom)
	c.f.Emit(&ir.Jz{V: v, To: end})
	c.open()
	// continue 跳的不是条件那一侧，而是本圈的块尾：先走完这一圈登记的析构，再回到条件。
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

// forStmt 只接计数循环：`for (i:int from a until b)`。
// 遍历容器要等容器实现，文本遍历要等下标实现。
//
// en: forStmt accepts only the counting loop `for (i:int from a until b)`. Iterating a container
// waits for the container implementation, and iterating text waits for subscripting.
func (c *fc) forStmt(x *ast.For) error {
	if x.Ranged {
		// 遍历的那一条要活到循环走完，所以这一段登记先压着：窗口一开就关掉 `borrow`，
		// 循环体里每一句各开各的窗口，走到 `end` 之后（break 也落在同一个位置后面）再一起还。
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
			runErr = fmt.Errorf("遍历 %s 还没接进后端", it)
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
	c.close() // 圈里登记的局部量每轮还一次：`next` 先发，continue 跳过来也走得到
	c.f.Emit(&ir.Bin{Op: "+", D: i, A: i, B: ir.K(1), T: ir.TInt})
	c.f.Emit(&ir.Jump{To: top})
	c.f.Emit(&ir.Lbl{At: end})
	return nil
}

// throwLike 是 throw 与 exit 共同的形状：一个码、一句话，交给一个不返回的例程。
// 两者能不能被接住要等处理器帧链才分得开，但退出码的语义现在就不同，所以例程分开。
//
// 退出清理代码分两种：`throw` 有可能被本帧的某一个 try 接住，只还到那一层；`exit` 不给任何人接的机会，
// 整帧都释放掉，所以连本文件顶层那一层也要释放——语言规则规定"已经建好的值照常释放"。
//
// en: throwLike is the shared shape of throw and exit: one code, one message, handed to a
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
	// 码与话这两样要交给接住的那一侧（另一个帧里还要读），所以留下；
	// 把它们算出来途中读走的那几步没有别人拿，现在就还。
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

// ---- 小工具 ----

func (l *L) msg(s string) ir.S {
	if id, ok := l.msgID[s]; ok {
		return id
	}
	id := l.p.AddString(s)
	l.msgID[s] = id
	return id
}

// hidden 在静态池里占一个位置给后端自己用（打印机那两个槽：身份表的地址、走到第几层）。
// 与顶层 `let` 同一张表，但用户拿不到名字，也就不会被谁的程序读到。
//
// en: hidden claims one static pool slot for the backend's own use (the printer's two slots:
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
		return "调用"
	case *ast.Convert:
		return describe(x.What) + " as …"
	case *ast.Test:
		return describe(x.What) + " is …"
	case *ast.Index:
		return describe(x.What) + "[…]"
	case *ast.New:
		return "new " + x.Type
	case *ast.StructLit:
		return x.Type + " {…}"
	case *ast.ListLit:
		return "list 字面量"
	case *ast.MapLit:
		return "dict 字面量"
	case *ast.SetLit:
		return "hashset 字面量"
	}
	return fmt.Sprintf("%T", e)
}
