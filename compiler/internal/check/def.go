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

// Type-definition, function-signature, interface-conformance, and return-path checking.
package check

import (
	"neflang.org/nf/internal/ast"
)

func (c *Checker) checkDef(d ast.Def) {
	switch def := d.(type) {
	case *ast.Object:
		c.checkObject(def)
	case *ast.Interface:
		c.checkInterfaceDef(def)
	case *ast.Enum:
		c.checkEnumDef(def)
	case *ast.Func:
		if !def.IsMethod {
			k := c.key(def.NameText)
			fi := c.funcs[k]
			if len(def.TypeParams) > 0 {
				boundEnv, allBounded := c.checkTypeParamBounds(def.TypeParams)
				if allBounded {
					c.checkConstrainedFuncBody(fi, boundEnv)
				}
				return
			}
			fi.ret = c.retOf(def)
			fi.params = c.paramsOf(def)
			// Cache resolved parameter and return types in the defining file's context so
			// cross-file callers do not re-resolve them under a different scope.
			fi.laidOut = true
			c.funcs[k] = fi
			c.checkFuncBody(fi)
		}
	case *ast.Decl:
		// Top-level `let` and `const` names are registered by hoistTopDecls and evaluated in statement order.
	case *ast.TypeAlias:
		// Type aliases are resolved up front by resolveTypeAliasDefs.
	}
}

// fieldHoldsValue reports whether t is valid as a `struct` field type.
// Only scalar value types, `string` (immutable), and nested `struct`s (acyclic deep copy)
// preserve struct value semantics; mutable heap handles (`class`, `object`, containers) do not.
func fieldHoldsValue(t Type) bool {
	switch t.Kind {
	case Bool, Byte, Unicode, Int, Float, Enum, Str, Struct:
		return true
	}
	return false
}

// hoistTopDecls pre-registers all top-level `let`, `const`, and `export shared` bindings
// in f so functions can reference top-level declarations regardless of declaration order.
func (c *Checker) hoistTopDecls(f *ast.File) {
	for _, d := range f.Defs {
		dc, ok := d.(*ast.Decl)
		if !ok {
			continue
		}
		t := c.resolveType(dc.Typ, dc.Where())
		c.checkTypeUsable(t, dc.Where())
		if dc.IsConst && !t.ByValue() && t.Kind != Str {
			c.fail(dc.Where(), "'const' requires a value type or string, got %s", t)
		}
		by := BindGlobalLet
		switch {
		case dc.Shared:
			by = BindShared
		case dc.IsConst:
			by = BindGlobalConst
		}
		c.declareKind(dc.NameText, t, dc.Where(), dc, by)
		c.topVals[c.key(dc.NameText)] = TopValue{
			Typ: t, Export: dc.Export, Shared: dc.Shared, At: dc.Where(), File: c.file.Path, Decl: dc,
		}
		c.hoistedDecl[dc] = true
		c.moved[dc.NameText] = moveInfo{}
	}
}

func (c *Checker) paramsOf(m *ast.Func) []Param {
	var out []Param
	seen := map[string]bool{}
	for _, p := range m.Params {
		c.checkName(p.NameText, p.Pos)
		if seen[p.NameText] {
			c.fail(p.Pos, "duplicate parameter '%s'", p.NameText)
		}
		seen[p.NameText] = true
		t := c.resolveType(p.Typ, p.Pos)
		c.checkTypeUsable(t, p.Pos)
		if p.Default != nil {
			c.exprExpected(p.Default, t)
			c.checkDefaultShape(p.Default)
		}
		out = append(out, Param{Name: p.NameText, Typ: t, Take: p.Take, Default: p.Default, Node: p})
	}
	return out
}

// checkDefaultShape restricts parameter defaults to non-null literals, top-level `const`
// identifiers, and arithmetic expressions over those operands.
func (c *Checker) checkDefaultShape(e ast.Expr) {
	switch x := e.(type) {
	case *ast.Lit:
		if x.Kind == "null" {
			c.fail(x.Where(), "default parameter value cannot be null; expected a literal, const, or arithmetic expression")
		}
	case *ast.Name:
		if c.isConstName(x.Text) {
			return
		}
		if imp, ok := c.imported[x.Text]; ok && imp.By == BindGlobalConst {
			return
		}
		c.fail(x.Where(), "default parameter value must be a literal, const, or arithmetic expression; '%s' is not const", x.Text)
	case *ast.Unary:
		if x.Op != "-" && x.Op != "+" {
			c.fail(x.Where(), "operator '%s' is not allowed in default parameter value", x.Op)
		}
		c.checkDefaultShape(x.What)
	case *ast.Binary:
		switch x.Op {
		case "+", "-", "*", "/", "%":
		default:
			c.fail(x.Where(), "operator '%s' is not allowed in default parameter value", x.Op)
		}
		c.checkDefaultShape(x.Left)
		c.checkDefaultShape(x.Right)
	default:
		c.fail(e.Where(), "default parameter value must be a literal, const, or arithmetic expression")
	}
}

// refuseStructCycle reports indirect recursive value-type cycles across structs once per cycle,
// anchored on the closing field of the lexicographically smallest canonical struct name.
func (c *Checker) refuseStructCycle(owner, through string, at ast.Pos) {
	chain := []string{owner}
	if !c.structReaches(through, owner, &chain) {
		return
	}
	shortest := chain[0]
	for _, n := range chain {
		if n < shortest {
			shortest = n
		}
	}
	if shortest != owner {
		return
	}
	c.fail(at, "circular field dependency in struct '%s'", bareName(owner))
}

// structReaches traverses struct-typed fields from `from` to detect whether `target` is reachable.
func (c *Checker) structReaches(from, target string, chain *[]string) bool {
	if from == target {
		*chain = append(*chain, target)
		return true
	}
	for _, n := range *chain {
		if n == from {
			return false
		}
	}
	info := c.layout(from)
	if info == nil || info.kind != Struct {
		return false
	}
	*chain = append(*chain, from)
	for _, f := range info.fields {
		if f.Typ.Kind != Struct {
			continue
		}
		if c.structReaches(f.Typ.Name, target, chain) {
			return true
		}
	}
	*chain = (*chain)[:len(*chain)-1]
	return false
}

func (c *Checker) checkObject(o *ast.Object) {
	ownKey := c.key(o.NameText)
	info := c.layout(ownKey)
	if info == nil {
		return
	}
	// Fields, methods, and inherited interface fields share a single member namespace per type.
	seen := map[string]ast.Pos{}
	addName := func(name string, at ast.Pos) {
		c.checkName(name, at)
		if prev, dup := seen[name]; dup {
			c.fail(at, "duplicate member '%s' (previously declared at line %d)", name, prev.Line)
			return
		}
		seen[name] = at
	}
	for _, f := range o.Fields {
		addName(f.NameText, f.Where())
	}
	for _, m := range o.Methods {
		addName(m.NameText, m.Where())
	}
	if bn := c.baseName(info); bn != "" {
		if b := c.layout(bn); b != nil {
			for _, f := range b.fields {
				addName(f.Name, f.Pos)
			}
		}
	}
	if o.Kind == "struct" && len(o.Methods) > 0 {
		c.fail(o.Methods[0].Where(), "structs cannot declare methods")
	}
	if len(o.TypeParams) > 0 {
		// Validate annotation syntax up front on generic templates; concrete nullable/skip checks
		// run on each monomorphized instantiation in layout().
		c.validateTypeAttrs(ownKey, o.Attrs)
		for _, f := range o.Fields {
			if len(f.Attrs) > 0 {
				c.validateFieldAttrs(f.NameText, errType, false, f.Attrs)
			}
		}
		// Generic templates validate member, type-parameter names, and interface bounds up front;
		// when all type parameters carry interface bounds, non-generic methods are also checked
		// early against their interface contracts.
		boundEnv, allBounded := c.checkTypeParamBounds(o.TypeParams)
		for _, m := range o.Methods {
			if len(m.TypeParams) > 0 {
				mEnv, mBounded := c.checkTypeParamBounds(m.TypeParams)
				if allBounded && mBounded && o.Kind == "class" {
					merged := map[string]Type{}
					for k, v := range boundEnv {
						merged[k] = v
					}
					for k, v := range mEnv {
						merged[k] = v
					}
					c.checkConstrainedMethodBody(ownKey, o, m, merged)
				}
			} else if allBounded && o.Kind == "class" {
				c.checkConstrainedMethodBody(ownKey, o, m, boundEnv)
			}
		}
		return
	}
	for _, f := range o.Fields {
		t := c.resolveType(f.Typ, f.Where())
		c.checkTypeUsable(t, f.Where())
		if t.Name == ownKey {
			c.fail(f.Where(), "field cannot recursively contain its enclosing type")
		}
		if o.Kind == "struct" && t.Kind == Struct {
			c.refuseStructCycle(ownKey, t.Name, f.Where())
		}
		if o.Kind == "struct" && !fieldHoldsValue(t) {
			c.fail(f.Where(), "struct field must be a value type, string, or struct, got %s", t)
		}
	}
	if o.Base != nil {
		bn, bi, ok := c.typeNameFor(baseOf(o.Base), o.Where())
		if !ok {
			c.fail(o.Where(), "undefined base interface '%s'", bareName(bn))
		} else if bi.kind != Iface {
			c.fail(o.Where(), "base type '%s' must be an interface", bareName(bn))
		} else {
			var own []methodSig
			for _, m := range o.Methods {
				own = append(own, c.signatureOf(m))
			}
			c.checkImpl(o.NameText, own, o.Fields, o.Where(), o.Kind == "struct", bareName(bn), c.layout(bn))
		}
	}
	for _, m := range o.Methods {
		if len(m.TypeParams) > 0 {
			mEnv, mBounded := c.checkTypeParamBounds(m.TypeParams)
			if mBounded {
				c.checkConstrainedMethodBody(ownKey, o, m, mEnv)
			}
			continue
		}
		fi := funcInfo{file: c.file, fn: m, ret: c.retOf(m), params: c.paramsOf(m), method: true, owner: ownKey, key: ownKey + "." + m.NameText}
		c.checkFuncBody(fi)
	}
}

// checkImpl verifies interface method conformance (presence, parameter names and types,
// return type) and ensures structs only implement field-only interfaces.
func (c *Checker) checkImpl(name string, own []methodSig, ownFields []*ast.Field, at ast.Pos, isStruct bool, baseName string, base *typeInfo) {
	for _, want := range base.methods {
		if isStruct {
			c.fail(at, "struct '%s' cannot implement interface '%s' because structs cannot have methods", name, baseName)
			break
		}
		var got *methodSig
		for i := range own {
			if own[i].Name == want.Name {
				got = &own[i]
				break
			}
		}
		if got == nil {
			c.fail(at, "type '%s' does not implement interface '%s': missing method '%s'", name, baseName, want.Name)
			continue
		}
		if len(got.Params) != len(want.Params) {
			c.fail(got.Pos, "method '%s.%s' parameter count does not match interface '%s'", name, want.Name, baseName)
			continue
		}
		for i := range want.Params {
			if got.Params[i].Name != want.Params[i].Name {
				c.fail(got.Pos, "method '%s.%s' parameter %d must be named '%s'",
					name, want.Name, i+1, want.Params[i].Name)
			}
			if got.Params[i].Take != want.Params[i].Take {
				c.fail(got.Pos, "method '%s.%s' parameter %d 'take' modifier does not match interface '%s'",
					name, want.Name, i+1, baseName)
			}
			if !sameType(got.Params[i].Typ, want.Params[i].Typ) {
				c.fail(got.Pos, "method '%s.%s' parameter %d must have type %s",
					name, want.Name, i+1, want.Params[i].Typ)
			}
		}
		if !sameType(got.Ret, want.Ret) {
			c.fail(got.Pos, "method '%s.%s' must have return type %s", name, want.Name, want.Ret)
		}
	}
	for _, f := range base.fields {
		for _, g := range ownFields {
			if g.NameText == f.Name {
				c.fail(g.Where(), "field '%s' is already inherited from interface '%s'", g.NameText, baseName)
			}
		}
	}
}

func (c *Checker) checkInterfaceDef(i *ast.Interface) {
	ownKey := c.key(i.NameText)
	info := c.layout(ownKey)
	if info == nil {
		return
	}
	for _, f := range i.Fields {
		t := c.resolveType(f.Typ, f.Where())
		if t.Name == ownKey {
			c.fail(f.Where(), "interface field cannot reference its own interface")
		}
	}
	if i.Base != nil {
		bn, bi, ok := c.typeNameFor(baseOf(i.Base), i.Where())
		if !ok {
			c.fail(i.Where(), "undefined base interface '%s'", bareName(bn))
		} else if bi.kind != Iface {
			c.fail(i.Where(), "interface can only extend another interface, got '%s'", bareName(bn))
		}
	}
	for _, m := range i.Methods {
		if len(m.Body) > 0 {
			c.fail(m.Where(), "interface methods cannot have a body")
		}
	}
}

// enumKindOf classifies e as TaggedEnum when it declares generic type parameters or any
// payload variant, and as plain integer Enum otherwise.
func enumKindOf(e *ast.Enum) Kind {
	if len(e.TypeParams) > 0 {
		return TaggedEnum
	}
	for _, m := range e.Members {
		if len(m.Fields) > 0 {
			return TaggedEnum
		}
	}
	return Enum
}

func (c *Checker) checkEnumDef(e *ast.Enum) {
	if enumKindOf(e) == TaggedEnum {
		c.checkTaggedEnumDef(e)
		return
	}
	ownKey := c.key(e.NameText)
	c.validateEnumTypeAttrs(ownKey, e.Attrs)
	seenName := map[string]bool{}
	seenVal := map[int64]string{}
	var memberVals []int64
	next := int64(0)
	for _, m := range e.Members {
		c.checkName(m.NameText, m.Pos)
		if seenName[m.NameText] {
			c.fail(m.Pos, "duplicate enum member '%s'", m.NameText)
		}
		seenName[m.NameText] = true
		var v int64
		if m.Value == nil {
			v = next
		} else {
			lit, ok := m.Value.(*ast.Lit)
			if !ok || lit.Kind != "int" {
				c.fail(m.Pos, "enum member value must be an integer literal")
				continue
			}
			v = lit.Value
		}
		if old, dup := seenVal[v]; dup {
			c.fail(m.Pos, "enum member '%s' has the same value as '%s' (%d)", m.NameText, old, v)
		}
		seenVal[v] = m.NameText
		memberVals = append(memberVals, v)
		next = v + 1
		if c.facts != nil {
			c.facts.EnumVals[ownKey+"."+m.NameText] = v
		}
		if v > int64(1)<<62 {
			c.fail(m.Pos, "enum value out of range for int")
		}
	}
	if c.facts != nil {
		c.facts.EnumMembers[ownKey] = memberVals
	}
}

func (c *Checker) checkTaggedEnumDef(e *ast.Enum) {
	ownKey := c.key(e.NameText)
	c.validateEnumTypeAttrs(ownKey, e.Attrs)
	seenName := map[string]bool{}
	for _, m := range e.Members {
		c.checkName(m.NameText, m.Pos)
		if seenName[m.NameText] {
			c.fail(m.Pos, "duplicate enum member '%s'", m.NameText)
		}
		seenName[m.NameText] = true
		if m.Value != nil {
			c.fail(m.Pos, "tagged enum '%s' cannot mix payload variants with explicit integer values", e.NameText)
		}
		seenField := map[string]bool{}
		for _, f := range m.Fields {
			c.checkName(f.NameText, f.Pos)
			if f.NameText == "tag" {
				c.fail(f.Pos, "tagged enum variant '%s.%s' cannot declare a field named 'tag'", e.NameText, m.NameText)
			}
			if seenField[f.NameText] {
				c.fail(f.Pos, "duplicate field '%s' in variant '%s.%s'", f.NameText, e.NameText, m.NameText)
			}
			seenField[f.NameText] = true
		}
	}
	if len(e.TypeParams) > 0 {
		for _, m := range e.Members {
			for _, f := range m.Fields {
				if len(f.Attrs) > 0 {
					c.validateFieldAttrs(f.NameText, errType, false, f.Attrs)
				}
			}
		}
		c.checkTypeParamBounds(e.TypeParams)
		return
	}
	c.layoutTaggedEnumDef(ownKey, e)
}

func (c *Checker) layoutTaggedEnumDef(key string, e *ast.Enum) TaggedEnumInfo {
	if existing, ok := c.taggedEnums[key]; ok {
		return existing
	}
	// Insert a placeholder first so direct recursive value containment is caught without infinite recursion.
	c.taggedEnums[key] = TaggedEnumInfo{Name: key, MaxSize: 8}
	raw := make([]EnumVariantInfo, 0, len(e.Members))
	for i, m := range e.Members {
		fields := make([]FieldInfo, 0, len(m.Fields))
		for _, f := range m.Fields {
			ft := c.resolveType(f.Typ, f.Where())
			c.checkTypeUsable(ft, f.Where())
			if ft.Kind == TaggedEnum && ft.Name == key {
				c.fail(f.Where(), "tagged enum '%s' cannot recursively contain itself by value", bareName(key))
			}
			fields = append(fields, FieldInfo{Name: f.NameText, Typ: ft})
		}
		raw = append(raw, EnumVariantInfo{Name: m.NameText, Tag: int64(i), Fields: fields})
	}
	info := computeTaggedEnumLayout(key, raw)
	c.taggedEnums[key] = info
	if c.facts != nil {
		c.facts.TaggedEnums[key] = info
		for _, v := range info.Variants {
			c.facts.EnumVals[key+"."+v.Name] = v.Tag
		}
	}
	c.recordTaggedEnumJsonMeta(key, e, info)
	return info
}

func (c *Checker) taggedEnumInfo(key string) (TaggedEnumInfo, bool) {
	if info, ok := c.taggedEnums[key]; ok {
		return info, true
	}
	ti, ok := c.types[key]
	if !ok || ti.kind != TaggedEnum || ti.enum == nil || len(ti.typeParams) > 0 {
		return TaggedEnumInfo{}, false
	}
	prevFile, prevImported := c.file, c.imported
	if ti.file != nil && ti.file != c.file {
		c.file = ti.file
		c.imported = map[string]ImportedName{}
	}
	info := c.layoutTaggedEnumDef(key, ti.enum)
	c.file, c.imported = prevFile, prevImported
	return info, true
}

// namedType constructs a Type for a registered user-defined type name.
func (c *Checker) namedType(name string) Type {
	if info, ok := c.types[name]; ok {
		return Type{Kind: info.kind, Name: name}
	}
	return Type{Kind: Class, Name: name}
}

func (c *Checker) checkFuncBody(fi funcInfo) {
	m := fi.fn
	prevFunc, prevRet := c.curFunc, c.retType
	c.curFunc = &fi
	c.retType = fi.ret
	c.openScope()
	if fi.method {
		// Bind `this` as a read-only receiver borrow and expose instance fields in method scope.
		c.declareKind("this", c.namedType(fi.owner), m.Where(), nil, BindThis)
		c.borrowed["this"] = borrowReceiver
		for _, f := range c.layout(fi.owner).fields {
			c.declareKind(f.Name, f.Typ, f.Pos, nil, BindField)
		}
	}
	pruneBorrow := c.isStaticPureReadLeaf(fi)
	for _, p := range m.Params {
		pt := c.resolveType(p.Typ, p.Pos)
		c.declareKind(p.NameText, pt, m.Where(), p, BindParam)
		if p.Take {
			if c.facts != nil {
				c.facts.Ownership.decl(p).Take = true
			}
			continue
		}
		if isExclusiveType(pt) {
			if c.facts != nil && !pruneBorrow && !IsSystemHandle(pt.Kind) {
				c.facts.Ownership.decl(p).ParamBorrow = true
			}
			// Non-`take` exclusive reference/handle parameters are read-only borrows.
			c.borrowed[p.NameText] = borrowParam
		}
	}
	c.openScope() // Function body opens an inner scope so parameter redeclarations are rejected.
	savedNarrow := c.pushNarrow()
	for _, s := range m.Body {
		c.stmt(s)
	}
	c.popNarrow(savedNarrow)
	c.closeScope()
	if fi.ret.Kind != NoRet && !c.allPathsReturn(m.Body) {
		c.fail(endPos(m.Body, m.Where()), "missing return in '%s' (expected %s)", m.NameText, fi.ret)
	}
	c.closeScope()
	delete(c.borrowed, "this")
	for _, p := range m.Params {
		delete(c.borrowed, p.NameText)
	}
	c.curFunc, c.retType = prevFunc, prevRet
}

// allPathsReturn reports whether every execution path through body terminates via
// `return`, `throw`, or `exit`.
func (c *Checker) allPathsReturn(body []ast.Stmt) bool {
	for _, s := range body {
		switch st := s.(type) {
		case *ast.Return:
			return true
		case *ast.ExprStmt:
			switch st.E.(type) {
			case *ast.Throw, *ast.Exit:
				return true
			}
		case *ast.If:
			if c.allBranchesReturn(st) {
				return true
			}
		case *ast.Try:
			// Without `catch`, uncaught throws propagate out, leaving only the `try` body path;
			// with `catch`, both `try` and `catch` must return on all paths (`finally` runs on exit).
			if c.allPathsReturn(st.Body) && (!st.HasCatch || c.allPathsReturn(st.Catch)) {
				return true
			}
		case *ast.Switch:
			if (st.HasDefault || c.covered[st]) && c.allCasesReturn(st) {
				return true
			}
		}
	}
	return false
}

// allBranchesReturn reports whether an `if` / `else if` / `else` chain has an `else` branch
// and returns on every branch.
func (c *Checker) allBranchesReturn(st *ast.If) bool {
	if !st.HasElse {
		return false
	}
	for _, b := range st.Bodies {
		if !c.allPathsReturn(b) {
			return false
		}
	}
	return c.allPathsReturn(st.Else)
}

func (c *Checker) allCasesReturn(st *ast.Switch) bool {
	for _, cs := range st.Cases {
		if !c.allPathsReturn(cs.Body) {
			return false
		}
	}
	return true
}

func endPos(body []ast.Stmt, def ast.Pos) ast.Pos {
	if len(body) == 0 {
		return def
	}
	return body[len(body)-1].Where()
}

func sameType(a, b Type) bool {
	if a.Kind == ErrT || b.Kind == ErrT {
		return true
	}
	if a.Kind != b.Kind || a.Name != b.Name || a.BoundParam != b.BoundParam {
		return false
	}
	if len(a.Args) != len(b.Args) {
		return false
	}
	for i := range a.Args {
		if !sameType(a.Args[i], b.Args[i]) {
			return false
		}
	}
	if a.Kind == FuncVal {
		for i := 0; i < len(a.Args)-1; i++ {
			if a.paramTake(i) != b.paramTake(i) {
				return false
			}
		}
	}
	return true
}

// labelIsConstant reports whether e is a valid constant switch case label (literal, negated
// literal, `const` identifier, or enum member).
func (c *Checker) labelIsConstant(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.Lit:
		return x.Kind == "int" || x.Kind == "float" || x.Kind == "string" || x.Kind == "char" || x.Kind == "true" || x.Kind == "false"
	case *ast.Name:
		return c.consts[x.Text]
	case *ast.Unary:
		return x.Op == "-" && c.labelIsConstant(x.What)
	case *ast.Member:
		if n, ok := x.What.(*ast.Name); ok {
			if _, info, isType := c.typeNameFor(n.Text, x.Where()); isType && info.kind == Enum {
				return true
			}
		}
	}
	return false
}
