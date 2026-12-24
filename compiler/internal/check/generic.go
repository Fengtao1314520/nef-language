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

package check

import (
	"fmt"
	"strings"

	"neflang.org/nf/internal/ast"
)

// Monomorphization of generic types, functions, and methods.
//
// Each concrete type argument list produces a distinct canonical key (e.g. `libs/a/Box<int>`)
// with its own flattened field table, runtime type descriptor, and cloned AST method bodies,
// while user-facing formatting drops the package root (`Box<int>`). Instantiation happens
// on demand at use sites; cloned method and function bodies are queued and checked in the
// defining file's scope once statement checking finishes.

// instanceKey builds the canonical key of a generic type instantiation (`Box<int>` or `libs/a/Box<int>`).
func instanceKey(tmplName string, args []Type) string {
	var b strings.Builder
	b.WriteString(tmplName)
	b.WriteByte('<')
	for i, a := range args {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(a.Key())
	}
	b.WriteByte('>')
	return b.String()
}

// instanceDisplay formats a generic type instantiation for diagnostics and editor display,
// stripping package-root prefixes recursively.
func instanceDisplay(key string, args []Type) string {
	if len(args) == 0 {
		return bareName(key)
	}
	base := key
	if i := strings.Index(base, "<"); i >= 0 {
		base = base[:i]
	}
	var b strings.Builder
	b.WriteString(bareName(base))
	b.WriteByte('<')
	for i, a := range args {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(a.String())
	}
	b.WriteByte('>')
	return b.String()
}

// pushTypeEnv pushes a type-parameter substitution map onto the environment stack.
func (c *Checker) pushTypeEnv(env map[string]Type) {
	c.typeEnv = append(c.typeEnv, env)
}

// popTypeEnv pops and returns the top type-parameter substitution map.
func (c *Checker) popTypeEnv() map[string]Type {
	top := c.typeEnv[len(c.typeEnv)-1]
	c.typeEnv = c.typeEnv[:len(c.typeEnv)-1]
	return top
}

// lookupTypeParam resolves name against the active type-parameter substitution stack from innermost to outermost.
func (c *Checker) lookupTypeParam(name string) (Type, bool) {
	for i := len(c.typeEnv) - 1; i >= 0; i-- {
		if t, ok := c.typeEnv[i][name]; ok {
			return t, true
		}
	}
	return Type{}, false
}

// checkTypeParamBounds validates type parameter names, checks for duplicates, and verifies
// that any `:Interface` constraint resolves to an interface. Returns a placeholder environment
// mapping each bounded type parameter to its interface contract, and reports whether all type
// parameters in tps carry valid interface bounds.
func (c *Checker) checkTypeParamBounds(tps []*ast.TypeParam) (map[string]Type, bool) {
	seenParam := map[string]ast.Pos{}
	boundEnv := map[string]Type{}
	allBounded := len(tps) > 0
	for _, tp := range tps {
		c.checkName(tp.Name, tp.Where())
		if _, dup := seenParam[tp.Name]; dup {
			c.fail(tp.Where(), "'%s' is already defined", tp.Name)
			allBounded = false
			continue
		}
		seenParam[tp.Name] = tp.Where()
		if tp.Bound == nil {
			allBounded = false
			continue
		}
		bt := c.resolveType(tp.Bound, tp.Bound.Where())
		if bt.Kind == ErrT {
			allBounded = false
			continue
		}
		if bt.Kind != Iface {
			c.fail(tp.Bound.Where(), "generic constraint '%s' on type parameter '%s' must be an interface", bt, tp.Name)
			allBounded = false
			continue
		}
		c.layout(bt.Name)
		boundEnv[tp.Name] = Type{Kind: Iface, Name: bt.Name, BoundParam: tp.Name}
	}
	return boundEnv, allBounded
}

// checkConstrainedFuncBody type-checks a generic top-level function body at declaration time
// when all of its type parameters carry interface constraints.
func (c *Checker) checkConstrainedFuncBody(fi funcInfo, boundEnv map[string]Type) {
	prevTmpl := c.checkingTemplate
	c.checkingTemplate = true
	c.pushTypeEnv(boundEnv)
	bodyFi := funcInfo{
		file:   fi.file,
		fn:     fi.fn,
		ret:    c.retOf(fi.fn),
		params: c.paramsOf(fi.fn),
		key:    fi.key,
	}
	c.checkFuncBody(bodyFi)
	c.popTypeEnv()
	c.checkingTemplate = prevTmpl
}

// checkConstrainedMethodBody type-checks a generic class method (or generic method on a class)
// at declaration time when all active type parameters carry interface constraints.
func (c *Checker) checkConstrainedMethodBody(ownKey string, obj *ast.Object, m *ast.Func, boundEnv map[string]Type) {
	prevTmpl := c.checkingTemplate
	c.checkingTemplate = true
	c.pushTypeEnv(boundEnv)
	info := c.types[ownKey]
	var savedFields []field
	patchedFields := false
	if info != nil && genericTemplate(info) {
		savedFields = info.fields
		var tmplFields []field
		if base := c.baseName(info); base != "" {
			if bn, _, ok := c.typeNameFor(base, obj.Where()); ok {
				if bi := c.layout(bn); bi != nil {
					tmplFields = append(tmplFields, bi.fields...)
				}
			}
		}
		for _, f := range obj.Fields {
			tmplFields = append(tmplFields, field{Name: f.NameText, Typ: c.resolveType(f.Typ, f.Where()), Pos: f.Where()})
		}
		info.fields = tmplFields
		patchedFields = true
	}
	bodyFi := funcInfo{
		file:   c.file,
		fn:     m,
		ret:    c.retOf(m),
		params: c.paramsOf(m),
		method: true,
		owner:  ownKey,
		key:    ownKey + "." + m.NameText,
	}
	c.checkFuncBody(bodyFi)
	if patchedFields {
		info.fields = savedFields
	}
	c.popTypeEnv()
	c.checkingTemplate = prevTmpl
}

// satisfiesInterface reports whether arg implements (directly or via base interface inheritance)
// the canonical interface identified by ifaceKey.
func (c *Checker) satisfiesInterface(arg Type, ifaceKey string) bool {
	if arg.Kind == ErrT {
		return true
	}
	if arg.Kind == Iface {
		cur := arg.Name
		seen := map[string]bool{}
		for cur != "" && !seen[cur] {
			if cur == ifaceKey {
				return true
			}
			seen[cur] = true
			info, ok := c.types[cur]
			if !ok {
				break
			}
			cur = c.resolveBaseKey(info)
		}
		return false
	}
	if arg.Kind != Class && arg.Kind != Struct {
		return false
	}
	info, ok := c.types[arg.Name]
	if !ok {
		return false
	}
	cur := c.resolveBaseKey(info)
	seen := map[string]bool{}
	for cur != "" && !seen[cur] {
		if cur == ifaceKey {
			return true
		}
		seen[cur] = true
		bi, ok := c.types[cur]
		if !ok {
			break
		}
		cur = c.resolveBaseKey(bi)
	}
	return false
}

// resolveBaseKey resolves the canonical type key of info's `base` interface in info.file's scope.
func (c *Checker) resolveBaseKey(info *typeInfo) string {
	bname := c.baseName(info)
	if bname == "" {
		return ""
	}
	if info.file != nil {
		if root, ok := c.prog.packageOf(info.file.Path); ok {
			if _, exists := c.types[qualKey(root, bname)]; exists {
				return qualKey(root, bname)
			}
		}
	}
	if _, exists := c.types[bname]; exists {
		return bname
	}
	if c.facts != nil && info.file != nil {
		if imp, ok := c.facts.Imported[NameKey(info.file.Path, bname)]; ok && imp.TypeNm != "" {
			return imp.TypeNm
		}
	}
	if bn, _, ok := c.typeNameFor(bname, ast.Pos{}); ok {
		return bn
	}
	return ""
}

// checkTypeParamConstraints validates that every concrete type argument in args satisfies
// any single-interface constraint declared on the corresponding entry of tps.
func (c *Checker) checkTypeParamConstraints(tmplFile *ast.File, tps []*ast.TypeParam, args []Type, where ast.Pos) bool {
	okAll := true
	prevFile, prevImported := c.file, c.imported
	if tmplFile != nil && tmplFile != c.file {
		c.file = tmplFile
		c.imported = map[string]ImportedName{}
	}
	for i, tp := range tps {
		if tp.Bound == nil || i >= len(args) {
			continue
		}
		bt := c.resolveType(tp.Bound, tp.Bound.Where())
		if bt.Kind != Iface {
			continue
		}
		if !c.satisfiesInterface(args[i], bt.Name) {
			c.fail(where, "type %s does not implement interface '%s' required by type parameter '%s'", args[i], bareName(bt.Name), tp.Name)
			okAll = false
		}
	}
	c.file, c.imported = prevFile, prevImported
	return okAll
}

func hasBoundParamArg(args []Type) bool {
	for _, a := range args {
		if a.BoundParam != "" {
			return true
		}
	}
	return false
}

// checkTypeArguments validates type arguments supplied to a built-in container or generic type.
// System handles (`Socket`, `Listener`, `Process`, `Thread`) cannot be stored inside containers
// or generic fields because their lifecycle requires single-owner handle release.
func (c *Checker) checkTypeArguments(args []Type, containerName string, where ast.Pos) {
	for _, a := range args {
		c.checkTypeUsable(a, where)
		if IsSystemHandle(a.Kind) {
			c.fail(where, "system handle type %s cannot be stored in '%s'", a, containerName)
		}
	}
}

// instantiate resolves or creates a monomorphized instance of generic type template tmpl for nt.
// Field layout runs in tmpl.file's scope with type parameters bound, while cloned method bodies
// are queued on c.pending so they do not interfere with the active caller scope.
func (c *Checker) instantiate(tmpl *typeInfo, nt *ast.NamedType, where ast.Pos) Type {
	want := len(tmpl.typeParams)
	if c.displayPass {
		// Editor signature display pass: build a display Type without registering instances or queuing bodies.
		args := make([]Type, 0, want)
		for _, a := range nt.Args {
			args = append(args, c.resolveType(a, where))
		}
		return Type{Kind: tmpl.kind, Name: instanceKey(tmpl.name, args), Args: args}
	}
	if len(nt.Args) != want {
		c.fail(where, "'%s' expects %d type argument(s), got %d", nt.Name, want, len(nt.Args))
		return errType
	}
	args := make([]Type, 0, want)
	for _, a := range nt.Args {
		args = append(args, c.resolveType(a, where))
	}
	c.checkTypeArguments(args, bareName(tmpl.name), where)
	if !c.checkTypeParamConstraints(tmpl.file, tmpl.typeParams, args, where) {
		return errType
	}
	if hasBoundParamArg(args) {
		return Type{Kind: tmpl.kind, Name: instanceKey(tmpl.name, args), Args: args}
	}
	key := instanceKey(tmpl.name, args)
	if made, ok := c.types[key]; ok {
		return Type{Kind: made.kind, Name: made.name, Args: args}
	}
	// Clone the AST object so each monomorphized instance owns distinct AST nodes in Facts maps.
	obj := ast.CloneObject(tmpl.obj)
	obj.TypeParams = nil
	info := &typeInfo{
		file: tmpl.file,
		name: key,
		kind: tmpl.kind,
		obj:  obj,
	}
	c.types[key] = info
	env := map[string]Type{}
	for i, tp := range tmpl.typeParams {
		env[tp.Name] = args[i]
	}
	info.env = env
	// Methods declaring their own type parameters are instantiated per call site in instantiateCallable.
	var own []*ast.Func
	for _, m := range obj.Methods {
		if len(m.TypeParams) > 0 {
			continue
		}
		own = append(own, m)
	}
	if c.facts != nil {
		c.facts.Instances[key] = Instance{Kind: tmpl.kind, File: tmpl.file, Methods: own}
	}
	prevFile, prevImported := c.file, c.imported
	if tmpl.file != c.file {
		c.imported = map[string]ImportedName{}
	}
	c.file = tmpl.file
	c.pushTypeEnv(env)
	c.layout(key)
	c.popTypeEnv()
	c.file, c.imported = prevFile, prevImported
	for _, m := range own {
		c.pending = append(c.pending, pendingBody{file: tmpl.file, owner: key, fn: m, env: env, method: true})
	}
	return Type{Kind: info.kind, Name: info.name, Args: args}
}

// instantiateEnum resolves or creates a monomorphized instance of a generic tagged enum
// template (such as `Option<int>` or `Result<Job, string>`).
func (c *Checker) instantiateEnum(tmpl *typeInfo, nt *ast.NamedType, where ast.Pos) Type {
	want := len(tmpl.typeParams)
	if c.displayPass {
		args := make([]Type, 0, want)
		for _, a := range nt.Args {
			args = append(args, c.resolveType(a, where))
		}
		return Type{Kind: TaggedEnum, Name: instanceKey(tmpl.name, args), Args: args}
	}
	if len(nt.Args) != want {
		c.fail(where, "'%s' expects %d type argument(s), got %d", nt.Name, want, len(nt.Args))
		return errType
	}
	args := make([]Type, 0, want)
	for _, a := range nt.Args {
		args = append(args, c.resolveType(a, where))
	}
	c.checkTypeArguments(args, bareName(tmpl.name), where)
	if !c.checkTypeParamConstraints(tmpl.file, tmpl.typeParams, args, where) {
		return errType
	}
	if hasBoundParamArg(args) {
		return Type{Kind: TaggedEnum, Name: instanceKey(tmpl.name, args), Args: args}
	}
	key := instanceKey(tmpl.name, args)
	if made, ok := c.types[key]; ok {
		return Type{Kind: made.kind, Name: made.name, Args: args}
	}
	en := ast.CloneEnum(tmpl.enum)
	en.TypeParams = nil
	info := &typeInfo{
		file: tmpl.file,
		name: key,
		kind: TaggedEnum,
		enum: en,
	}
	env := map[string]Type{}
	for i, tp := range tmpl.typeParams {
		env[tp.Name] = args[i]
	}
	info.env = env
	c.types[key] = info
	prevFile, prevImported := c.file, c.imported
	if tmpl.file != c.file {
		c.imported = map[string]ImportedName{}
	}
	c.file = tmpl.file
	c.pushTypeEnv(env)
	c.layoutTaggedEnumDef(key, en)
	c.popTypeEnv()
	c.file, c.imported = prevFile, prevImported
	return Type{Kind: TaggedEnum, Name: key, Args: args}
}

// genericTemplate reports whether info represents an uninstantiated generic type declaration.
func genericTemplate(info *typeInfo) bool {
	return info != nil && len(info.typeParams) > 0
}

// drainPending type-checks queued generic method and function bodies until the queue settles.
// When onlyPath is non-empty, only instances defined in onlyPath are drained so unused-import
// diagnostics for that file account for imports referenced inside instantiated bodies.
func (c *Checker) drainPending(onlyPath string) {
	rounds := 0
	for len(c.pending) > 0 {
		batch := c.pending
		c.pending = nil
		groups := map[string][]pendingBody{}
		var order []string
		var rest []pendingBody
		for _, b := range batch {
			if onlyPath != "" && b.file.Path != onlyPath {
				rest = append(rest, b)
				continue
			}
			if _, ok := groups[b.file.Path]; !ok {
				order = append(order, b.file.Path)
			}
			groups[b.file.Path] = append(groups[b.file.Path], b)
		}
		for _, path := range order {
			c.checkPendingGroup(groups[path])
		}
		c.pending = append(rest, c.pending...)
		if len(order) == 0 {
			break
		}
		rounds++
		if rounds > 1000 {
			where := " (queue empty)"
			if len(c.pending) > 0 {
				b := c.pending[0]
				name := b.fn.NameText
				if len(name) > 120 {
					name = name[:120] + "..."
				}
				where = fmt.Sprintf(" (%s:%d:%d in %s)",
					b.file.Path, b.fn.Where().Line, b.fn.Where().Col, name)
			}
			panic("internal compiler error: generic instantiation queue did not converge" + where)
		}
	}
}

// checkPendingGroup checks a batch of queued generic bodies in the scope of their defining file.
func (c *Checker) checkPendingGroup(group []pendingBody) {
	f := group[0].file
	// Reuse the active top-level scope when draining bodies belonging to the file currently being checked.
	if f == c.file {
		for _, b := range group {
			c.checkOnePendingBody(b)
		}
		return
	}
	prevFile, prevImported, prevPackages := c.file, c.imported, c.packages
	prevUsedImp, prevUsedPkg, prevHoisted := c.usedImp, c.usedPkg, c.hoistedDecl
	c.file = f
	c.hoistedDecl = map[*ast.Decl]bool{}
	c.checkImports(f)
	c.bindFileTop(f)
	for _, b := range group {
		c.checkOnePendingBody(b)
	}
	c.closeScope()
	c.file, c.imported, c.packages = prevFile, prevImported, prevPackages
	c.usedImp, c.usedPkg, c.hoistedDecl = prevUsedImp, prevUsedPkg, prevHoisted
}

// checkOnePendingBody checks a single instantiated generic function or method body under its type environment.
func (c *Checker) checkOnePendingBody(b pendingBody) {
	c.pushTypeEnv(b.env)
	fi := funcInfo{
		file:   b.file,
		fn:     b.fn,
		ret:    c.retOf(b.fn),
		params: c.paramsOf(b.fn),
		method: b.method,
		owner:  b.owner,
		key:    b.owner + "." + b.fn.NameText,
	}
	if !b.method {
		fi.owner, fi.key = "", b.owner
	}
	c.checkFuncBody(fi)
	c.popTypeEnv()
}

// maxInstantiationDepth bounds how deeply type arguments may nest before the checker refuses
// to instantiate another round. It is far above anything a person writes (list<dict<string,
// list<int>>> is four levels) and far below the point where the queue would exhaust memory.
const maxInstantiationDepth = 32

// typeNestDepth counts the levels of type arguments: int is 1, list<int> is 2.
func typeNestDepth(t Type) int {
	deepest := 0
	for _, a := range t.Args {
		if n := typeNestDepth(a); n > deepest {
			deepest = n
		}
	}
	return deepest + 1
}

// instantiateCallable resolves or creates a monomorphized instance of a generic function or method,
// using explicit type arguments when written or inferring them from value argument types.
func (c *Checker) instantiateCallable(tmplFile *ast.File, baseKey string, tmplFn *ast.Func, outer map[string]Type, ownerKey string, explicit []ast.Type, argTypes []Type, where ast.Pos) (funcInfo, bool) {
	names := map[string]bool{}
	for _, tp := range tmplFn.TypeParams {
		names[tp.Name] = true
	}
	env := map[string]Type{}
	for k, v := range outer {
		env[k] = v
	}
	var args []Type
	if explicit != nil {
		if len(explicit) != len(tmplFn.TypeParams) {
			c.fail(where, "'%s' expects %d type argument(s), got %d", tmplFn.NameText, len(tmplFn.TypeParams), len(explicit))
			return funcInfo{}, false
		}
		for _, a := range explicit {
			args = append(args, c.resolveType(a, where))
		}
		for i, tp := range tmplFn.TypeParams {
			env[tp.Name] = args[i]
		}
	} else {
		for i, p := range tmplFn.Params {
			if i >= len(argTypes) {
				break
			}
			c.bindOneTypeParam(p.Typ, argTypes[i], names, env)
		}
		for _, tp := range tmplFn.TypeParams {
			t, ok := env[tp.Name]
			if !ok {
				c.fail(where, "cannot infer type parameter '%s' for '%s'", tp.Name, tmplFn.NameText)
				return funcInfo{}, false
			}
			args = append(args, t)
		}
	}
	// A generic body that passes a larger type to itself (f<T> calling f<list<T>>) creates a
	// new instance every round. Nothing about the program is invalid at any single step, so
	// the queue never empties; stop at a nesting depth instead of running out of memory.
	for _, a := range args {
		if typeNestDepth(a) > maxInstantiationDepth {
			c.fail(where, "generic instantiation nests type arguments more than %d levels deep", maxInstantiationDepth)
			return funcInfo{}, false
		}
	}
	if !c.checkTypeParamConstraints(tmplFile, tmplFn.TypeParams, args, where) {
		return funcInfo{}, false
	}
	if hasBoundParamArg(args) {
		prevFile, prevImported := c.file, c.imported
		if tmplFile != c.file {
			c.imported = map[string]ImportedName{}
		}
		c.file = tmplFile
		c.pushTypeEnv(env)
		fi := funcInfo{
			file:    tmplFile,
			fn:      tmplFn,
			ret:     c.retOf(tmplFn),
			params:  c.paramsOf(tmplFn),
			method:  ownerKey != "",
			owner:   ownerKey,
			key:     baseKey + callableSuffix(args),
			laidOut: true,
		}
		c.popTypeEnv()
		c.file, c.imported = prevFile, prevImported
		return fi, true
	}
	key := baseKey + callableSuffix(args)
	if made, ok := c.callables[key]; ok {
		return made, true
	}
	clone := ast.CloneFunc(tmplFn)
	clone.TypeParams = nil
	clone.NameText = tmplFn.NameText + callableSuffix(args)
	prevFile, prevImported := c.file, c.imported
	if tmplFile != c.file {
		c.imported = map[string]ImportedName{}
	}
	c.file = tmplFile
	c.pushTypeEnv(env)
	fi := funcInfo{
		file:    tmplFile,
		fn:      clone,
		ret:     c.retOf(clone),
		params:  c.paramsOf(clone),
		method:  ownerKey != "",
		owner:   ownerKey,
		key:     key,
		laidOut: true,
	}
	c.popTypeEnv()
	c.file, c.imported = prevFile, prevImported
	c.callables[key] = fi
	if c.facts != nil {
		c.facts.Funcs[key] = clone
		c.facts.Sigs[key] = Signature{Params: fi.params, Ret: fi.ret, Method: fi.method, Owner: ownerKey}
		c.facts.InstFuncs[key] = InstFunc{File: tmplFile, Fn: clone, Owner: ownerKey}
	}
	c.pending = append(c.pending, pendingBody{file: tmplFile, owner: key, fn: clone, env: env, method: ownerKey != ""})
	if ownerKey != "" {
		c.pending[len(c.pending)-1].owner = ownerKey
	}
	return fi, true
}

// callableSuffix formats canonical type arguments as `<T1, T2>` for symbol and IR keys.
func callableSuffix(args []Type) string {
	if len(args) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteByte('<')
	for i, a := range args {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(a.Key())
	}
	b.WriteByte('>')
	return b.String()
}

// paramPlaceholders creates display-only placeholder types preserving each type parameter's name
// for editor signature rendering in Facts.Sigs and Facts.TmplSigs.
func paramPlaceholders(tps []*ast.TypeParam) map[string]Type {
	out := map[string]Type{}
	for _, tp := range tps {
		out[tp.Name] = Type{Kind: Struct, Name: tp.Name}
	}
	return out
}

// displaySignature resolves an uninstantiated generic signature for editor display without
// emitting diagnostics or registering concrete instances.
func (c *Checker) displaySignature(fi funcInfo, tps []*ast.TypeParam) Signature {
	prevFile, prevImported := c.file, c.imported
	prevErrs, prevDisplay := len(c.errs), c.displayPass
	if fi.file != c.file {
		c.imported = map[string]ImportedName{}
	}
	c.file = fi.file
	c.displayPass = true
	c.pushTypeEnv(paramPlaceholders(tps))
	sg := Signature{Params: c.paramsOf(fi.fn), Ret: c.retOf(fi.fn), Method: fi.method, Owner: fi.owner}
	c.popTypeEnv()
	c.file, c.imported = prevFile, prevImported
	c.displayPass = prevDisplay
	c.errs = c.errs[:prevErrs]
	return sg
}

// bindOneTypeParam unifies a written parameter type syntax tree against an argument's actual
// type to infer the first binding of each callable type parameter in names.
func (c *Checker) bindOneTypeParam(written ast.Type, actual Type, names map[string]bool, env map[string]Type) {
	if actual.Kind == 0 {
		return
	}
	nt, ok := written.(*ast.NamedType)
	if !ok {
		return
	}
	if names[nt.Name] {
		if _, had := env[nt.Name]; !had {
			env[nt.Name] = actual
		}
		return
	}
	if len(nt.Args) == 0 || len(actual.Args) != len(nt.Args) {
		return
	}
	if CallableBase(actual.Name) != nt.Name {
		return
	}
	for i, a := range nt.Args {
		c.bindOneTypeParam(a, actual.Args[i], names, env)
	}
}

// CallableBase strips trailing `<...>` type arguments from a canonical type key
// (`libs/a/Box<int>` -> `libs/a/Box`).
func CallableBase(key string) string {
	if i := strings.Index(key, "<"); i >= 0 {
		return key[:i]
	}
	return key
}
