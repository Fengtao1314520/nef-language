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

// The expression layer of checking: type inference, handover and borrowing, and
// standard-library signatures.
package check

import (
	"fmt"
	"strings"

	"neflang.org/nf/internal/ast"
)

var (
	typeBool    = Type{Kind: Bool, Name: "boolean"}
	typeInt     = Type{Kind: Int, Name: "int"}
	typeFloat   = Type{Kind: Float, Name: "float"}
	typeByte    = Type{Kind: Byte, Name: "byte"}
	typeUnicode = Type{Kind: Unicode, Name: "unicode"}
	typeStr     = Type{Kind: Str, Name: "string"}
	typeObj     = Type{Kind: Obj, Name: "object"}
	typeNull    = Type{Kind: Null, Name: "null"}
	typeAuto    = Type{Kind: ErrT, Name: "any"}
	// typeBytes is the built-in reference type `bytes`. No parameter is needed in the angle
	// brackets: it always holds bytes, and the capacity is fixed at the `bytes.allocate(cap)`
	// step.
	typeBytes = Type{Kind: Bytes, Name: "Bytes"}
	// typeSocket and typeListener are the two kinds of handles the operating system gives.
	// They have no member table to look up: the hand holds only a handle, and the shape is on
	// the system side.
	typeSocket   = Type{Kind: Socket, Name: "Socket"}
	typeListener = Type{Kind: Listener, Name: "Listener"}
	// typeProcess is the kind of thing the operating system gives: the number in hand is an
	// entry in the runtime table (a child process has two handles, and one name cannot hold
	// two).
	typeProcess = Type{Kind: Process, Name: "Process"}
	// typeThread is only for listing names in the stdFuncs table: the real return type follows
	// the function of the first argument, computed on the spot by threadStart (the one with
	// angle-bracket parameters), and this entry carries no Args.
	typeThread = Type{Kind: Thread, Name: "Thread"}
	// typeHttpStream is the single-owner handle returned by http.stream: its runtime
	// value is a generational index into a table of WinHTTP session/connection/request triples.
	typeHttpStream = Type{Kind: HttpStream, Name: "HttpStream"}
	// typeFileReader is the single-owner handle returned by file.open_lines.
	typeFileReader = Type{Kind: FileReader, Name: "FileReader"}
)

func (c *Checker) expr(e ast.Expr) Type { return c.infer(e, typeAuto) }

// litInWant is the byte rule for literals: a literal in a position that wants byte is read
// as a byte directly, and only a value outside 0-255 is an error. The whole-expression layer
// (exprExpected) and every item inside a container literal share this one check, so `let b:byte
// = 5` and `let xs:list<byte> = [5]` cannot reach different conclusions.
func (c *Checker) litInWant(e ast.Expr, want, got Type) Type {
	lit, ok := e.(*ast.Lit)
	if !ok || want.Kind != Byte || got.Kind != Int {
		return got
	}
	if lit.Value < 0 || lit.Value > 255 {
		c.fail(e.Where(), "byte can only hold 0-255, got %d", lit.Value)
	}
	return want
}

// exprExpected checks an expression's type against the expected one and returns its actual
// type.
func (c *Checker) exprExpected(e ast.Expr, want Type) Type {
	// An empty container literal carries no element type of its own; the type annotation on the
	// left determines it
	if want.Kind != ErrT && emptyContainer(e) {
		if c.facts != nil {
			// This path bypasses infer, so the backend gets no conclusion; the type of an empty
			// literal is the annotation
			c.facts.Types[e] = want
		}
		return want
	}
	got := c.infer(e, want)
	if want.Kind == ErrT || got.Kind == ErrT {
		return got
	}
	if want.Nullable() && got.Kind == Null {
		return got
	}
	if !sameType(got, want) {
		// A literal in a position that wants byte is read as a byte directly; only a value
		// outside 0-255 is an error
		if t := c.litInWant(e, want, got); t.Kind == Byte {
			return t
		}
		w, g := typeMismatchNames(want, got)
		c.fail(e.Where(), "expected %s, got %s; types do not convert automatically", w, g)
	}
	if want.Kind == Byte && got.Kind == Int {
		return want
	}
	return got
}

// typeMismatchNames orders the two type names inside the "annotation does not match the
// value" sentence: when the printed names are identical and indistinguishable, that is two
// same-named types from different packages, so this is where each one's package gets attached.
// Assignment, argument, subscript and the `for` loop variable all say this one sentence, so the
// wording lives in exactly one place.
func typeMismatchNames(want, got Type) (string, string) {
	w, g := want.String(), got.String()
	if w == g {
		w, g = want.Key(), got.Key()
	}
	return w, g
}

// infer gives the type of an expression. want is the type expected from above, and typeAuto
// ("anything") means this inference has no expected type. The conclusion is recorded in facts,
// so the backend does not infer again when building intermediate code.
func (c *Checker) infer(e ast.Expr, want Type) Type {
	t := c.inferRaw(e, want)
	if c.facts != nil && t.Kind != ErrT {
		c.facts.Types[e] = t
	}
	return t
}

// recordCall notes where this call finally lands, so the backend can emit the CALL straight
// from it.
func (c *Checker) recordCall(call *ast.Call, ref CallRef) {
	if c.facts != nil {
		c.facts.Calls[call] = ref
	}
	if ref.Kind == CallUser {
		// a borrowed element handed in together with the whole container while the callee
		// rewrites it: refused during checking. This does not depend on Facts - the nf check pass
		// has to stop it too.
		c.checkBorrowedArgWrite(call, ref)
	}
}

func (c *Checker) inferRaw(e ast.Expr, want Type) Type {
	switch x := e.(type) {
	case *ast.Lit:
		return c.lit(x)
	case *ast.Interp:
		for _, pt := range x.Parts {
			if pt.Expr == nil {
				continue
			}
			et := c.expr(pt.Expr)
			if et.Kind == ErrT {
				continue
			}
			switch et.Kind {
			case Str, Int, Float, Bool, Byte, Unicode, Enum:
			default:
				c.fail(pt.Expr.Where(), "cannot interpolate value of type %s; only string, basic types, and plain enum are supported", et)
			}
		}
		return typeStr
	case *ast.Name:
		return c.nameExpr(x, want)
	case *ast.Binary:
		return c.binary(x)
	case *ast.Unary:
		return c.unary(x)
	case *ast.Take:
		c.fail(x.Where(), "'take' is only allowed when transferring ownership")
		return c.infer(x.What, want)
	case *ast.Call:
		return c.call(x)
	case *ast.Member:
		return c.memberExpr(x, false)
	case *ast.Index:
		return c.indexExpr(x)
	case *ast.Convert:
		return c.convert(x)
	case *ast.Test:
		return c.testExpr(x)
	case *ast.StructLit:
		return c.structLit(x)
	case *ast.New:
		return c.newExpr(x)
	case *ast.ListLit:
		return c.listLit(x, want)
	case *ast.MapLit:
		return c.mapLit(x, want)
	case *ast.SetLit:
		return c.setLit(x, want)
	case *ast.Throw:
		c.throwLike(x.Pos, x.Code, x.Msg, "throw")
		return typeNull
	case *ast.Exit:
		c.throwLike(x.Pos, x.Code, x.Msg, "exit")
		return typeNull
	}
	c.fail(e.Where(), "unrecognized expression")
	return errType
}

// exprTypeOf asks only for the type, with no downward check against an expected type; it is
// used to identify a container first.
func (c *Checker) exprTypeOf(e ast.Expr) Type { return c.infer(e, typeAuto) }

func (c *Checker) lit(l *ast.Lit) Type {
	switch l.Kind {
	case "int":
		return typeInt
	case "float":
		return typeFloat
	case "string":
		return typeStr
	case "char":
		return typeUnicode
	case "true", "false":
		return typeBool
	case "null":
		return typeNull
	}
	return errType
}

func (c *Checker) nameExpr(n *ast.Name, want Type) Type {
	if n.Text == "args" {
		if c.file.Path != c.prog.Entry || c.curFunc != nil {
			c.fail(n.Where(), "'args' is only allowed at the top level of the entry file")
		}
		t := Type{Kind: List, Name: "list", Args: []Type{typeStr}}
		if _, ok := c.lookup("args"); !ok {
			c.declareKind("args", t, n.Where(), nil, BindArgs)
		}
		if !c.usable(n, t) {
			return errType
		}
		if c.facts != nil {
			// `args` has no declaration node of its own; the backend can only find that static slot through this marker.
			c.facts.Binds[n] = Bind{By: BindArgs, Global: true, Typ: t}
		}
		return t
	}
	if c.refuseForwardLet(n) {
		return errType
	}

	v, depth, ok := c.lookupAt(n.Text)
	if !ok {
		if fi, has := c.funcs[c.key(n.Text)]; has && fi.fn != nil && !fi.method {
			// A user-written top-level function can be handed over by value: that position receives the address of its entry point.
			// It must be a `fn` type with a matching signature; a mismatch is a type error, just as in any other assignment.
			if want.Kind == FuncVal {
				if len(fi.fn.TypeParams) > 0 {
					// Handing over a generic declaration by value also requires a fully instantiated instance, but a `fn` type cannot say which
					// instance: type arguments are inferred from actual arguments only, and there is no argument here. Reject with the existing diagnostic;
					// do not fall through to checking the uninstantiated signature - its return type is still a type parameter, so the resulting
					// message would contain compiler-internal words such as "error".
					c.fail(n.Where(), "%s is generic; provide its type arguments before using it as a value", n.Text)
					return errType
				}
				ft := c.funcValueType(fi)
				if sameType(want, ft) {
					if c.facts != nil {
						c.facts.FuncRefs[n] = fi.key
					}
					c.markUsed(n.Text)
					return want
				}
				c.fail(n.Where(), "expected %s, got %s; signatures and parameter passing must match", want, ft)
				return errType
			}
			c.fail(n.Where(), "%s is a function name and cannot be used as a value", n.Text)
			return errType
		}
		if c.funcs[c.key(n.Text)].fn != nil || c.isKnownFunc(n.Text) {
			c.fail(n.Where(), "%s is a function name and cannot be used as a value", n.Text)
			return errType
		}
		// A type name is not a value. Aliases count as type names: after `type Pair = Point`, writing Pair means writing Point.
		if t, isAlias := c.typeAliasTarget(n.Text, n.Where()); isAlias {
			if t.Kind != ErrT { // a parse failure was already reported at the definition, so do not repeat it here
				c.fail(n.Where(), "%s is a type name, not a value (%s)", n.Text, t.Kind)
			}
			return errType
		}
		if info, isType := c.types[c.key(n.Text)]; isType {
			c.fail(n.Where(), "%s is a type name, not a value (%s)", n.Text, info.kind)
			return errType
		}
		if _, isEnum := c.enumMember(n.Text); isEnum {
			c.fail(n.Where(), "enum members must be qualified by their type name: %s", n.Text)
			return errType
		}
		if _, imp := c.imported[n.Text]; imp {
			c.markUsed(n.Text)
			return Type{Kind: FuncT, Name: n.Text}
		}
		c.fail(n.Where(), "undefined name '%s'", n.Text)
		return errType
	}
	if !c.usable(n, v.typ) {
		return errType
	}
	c.markUsed(n.Text)
	// inside an `if (o is C)` branch this name is seen as C; the narrowing is keyed by the
	// declaration node and gone once the branch ends.
	seen := v.typ
	if t, ok := c.narrowed(n.Text, v); ok {
		seen = t
		if c.facts != nil {
			c.facts.Narrow[n] = t
		}
	}
	if c.isNarrowNonNull(n.Text, v) && c.facts != nil {
		c.facts.NonNull[n] = true
	}
	if c.facts != nil {
		decl, _ := v.node.(*ast.Decl)
		param, _ := v.node.(*ast.Param)
		c.facts.Binds[n] = Bind{By: v.by, Global: depth == 0, Decl: decl, Param: param, Typ: seen, At: v.pos}
	}
	return seen
}

func (c *Checker) isKnownFunc(name string) bool {
	_, ok := c.funcs[c.key(name)]
	return ok
}

func (c *Checker) enumMember(name string) (string, bool) {
	for tn, ti := range c.types {
		if keyOwner(tn) != c.owner() {
			continue // enums from other packages are irrelevant here
		}
		if ti.kind != Enum || ti.enum == nil {
			continue
		}
		for _, m := range ti.enum.Members {
			if m.NameText == name {
				return tn, true
			}
		}
	}
	return "", false
}

// refuseForwardLet catches a top-level statement in the entry file reading a top-level let
// that is initialised further down. The name is already registered by hoistTopDecls, so the read
// type-checks and allocates - but the static slot holds no computed value yet: a reference type
// reads as a null handle and a value type as zero, with nothing on screen. Inside a function body
// this is not checked: a function runs after the top level, so reading a later declaration there
// is normal.
func (c *Checker) refuseForwardLet(n *ast.Name) bool {
	if !c.topFlow || c.curFunc != nil || c.liveTop == nil {
		return false
	}
	v, layer, ok := c.lookupAt(n.Text)
	if !ok || layer != 0 || v.by != BindGlobalLet {
		return false
	}
	dc, isDecl := v.node.(*ast.Decl)
	if !isDecl || c.liveTop[dc] {
		return false
	}
	c.fail(n.Where(), "%s is initialized on line %d of this file, but this statement reads it first: move this statement after that one", n.Text, dc.Where().Line)
	return true
}

// usable checks the handover analysis: using a name after it was handed over is an error.
// Text never reaches this: it is immutable, so letting a new position hold that handle shares the
// block rather than hands over the name, and the name is never marked as given away (see the text
// branches in takeFrom and arg).
func (c *Checker) usable(n *ast.Name, typ Type) bool {
	if info := c.moved[n.Text]; info.moved {
		c.failRelated(n.Where(), info.origins, "%s has already been handed out, this name cannot be written again", n.Text)
		if c.facts != nil {
			if sv, ok := c.lookup(n.Text); ok && sv.node != nil {
				reason := fmt.Sprintf("use of moved value '%s'", n.Text)
				if len(info.origins) > 0 {
					o := info.origins[0]
					reason = fmt.Sprintf("use of moved value '%s' (previously handed out at %s:%d:%d)", n.Text, o.File, o.Line, o.Col)
				}
				c.facts.Ownership.recordEvent(sv.node, OwnershipEvent{
					Kind:   "invalidated",
					File:   c.file.Path,
					Line:   n.Where().Line,
					Col:    n.Where().Col,
					Reason: reason,
				})
			}
		}
		return false
	}
	return true
}

func (c *Checker) markMoved(n *ast.Name) {
	if c.isShared(n.Text) {
		c.fail(n.Where(), "%s is an 'export shared' name and can only be used in place, not handed out", n.Text)
		return
	}
	if kind := c.borrowed[n.Text]; kind != "" {
		// Each of the three borrow kinds keeps its own complete diagnostic text (the error list compares whole sentences; do not concatenate).
		switch kind {
		case borrowReceiver:
			c.fail(n.Where(), "'this' is a read-only borrow of the method receiver and cannot be handed out")
		case borrowParam:
			c.fail(n.Where(), "parameter %s is a read-only borrow and cannot be handed out", n.Text)
		default:
			c.fail(n.Where(), "%s handed out by iteration is a read-only borrow and cannot be handed out", n.Text)
		}
		return
	}
	if c.isConstName(n.Text) {
		c.fail(n.Where(), "%s is a const and cannot be handed out", n.Text)
		return
	}
	info := c.moved[n.Text]
	info.moved = true
	info.addOrigin(handoverAt(c.file.Path, n.Where(), n.Text))
	c.moved[n.Text] = info
	c.noteMoved(n)
	if c.facts != nil {
		if sv, ok := c.lookup(n.Text); ok && sv.node != nil {
			c.facts.Ownership.recordEvent(sv.node, OwnershipEvent{
				Kind:   "handoff",
				File:   c.file.Path,
				Line:   n.Where().Line,
				Col:    n.Where().Col,
				Reason: fmt.Sprintf("ownership of '%s' transferred out; name is invalidated until reassigned", n.Text),
			})
		}
	}
}

// noteMoved records "this slot handed its value over" in the notes given to the backend
// (Facts.Moved and Outs). Outs counts how many times it was handed over: the Consumed rule
// requires EVERY one of them to go to a place that does not take it away.
func (c *Checker) noteMoved(n *ast.Name) {
	if c.facts == nil {
		return
	}
	sv, ok := c.lookup(n.Text)
	if !ok || sv.node == nil {
		return
	}
	d := c.facts.Ownership.decl(sv.node)
	d.Moved = true
	d.Outs++
}

func (c *Checker) isConstName(name string) bool {
	for _, d := range c.file.Defs {
		if dc, ok := d.(*ast.Decl); ok && dc.NameText == name && dc.IsConst {
			return true
		}
	}
	for tn := range c.consts {
		if tn == name && c.consts[name] {
			return true
		}
	}
	return false
}

// isExclusiveType reports whether t is a single-owner reference or handle type whose
// ownership moves on transfer (as opposed to copied value types and shared strings).
func isExclusiveType(t Type) bool {
	return !t.ByValue() && t.Kind != Str && t.Kind != ErrT && t.Kind != Null && t.Kind != NoRet && t.Kind != FuncT
}

func (c *Checker) isConstBinding(name string) bool {
	if c.isConstName(name) {
		return true
	}
	if sv, ok := c.lookup(name); ok && sv.by == BindGlobalConst {
		return true
	}
	return false
}

// markMovedTyped invalidates variable n at compile time (for all types per 1A) and,
// for exclusive types, records the runtime ownership transfer in Facts.Ownership.
func (c *Checker) markMovedTyped(n *ast.Name, t Type) {
	if c.isShared(n.Text) {
		c.fail(n.Where(), "%s is an 'export shared' name and can only be used in place, not handed out", n.Text)
		return
	}
	if kind := c.borrowed[n.Text]; kind != "" {
		switch kind {
		case borrowReceiver:
			c.fail(n.Where(), "'this' is a read-only borrow of the method receiver and cannot be handed out")
		case borrowParam:
			c.fail(n.Where(), "parameter %s is a read-only borrow and cannot be handed out", n.Text)
		default:
			c.fail(n.Where(), "%s handed out by iteration is a read-only borrow and cannot be handed out", n.Text)
		}
		return
	}
	if c.isConstBinding(n.Text) {
		c.fail(n.Where(), "%s is a const and cannot be handed out", n.Text)
		return
	}
	info := c.moved[n.Text]
	info.moved = true
	info.addOrigin(handoverAt(c.file.Path, n.Where(), n.Text))
	c.moved[n.Text] = info
	if isExclusiveType(t) {
		c.noteMoved(n)
	}
	if c.facts != nil {
		if sv, ok := c.lookup(n.Text); ok && sv.node != nil {
			reason := fmt.Sprintf("ownership of '%s' transferred via take; name is invalidated until reassigned", n.Text)
			if !isExclusiveType(t) {
				reason = fmt.Sprintf("'%s' passed to take parameter (copied/shared at runtime; name invalidated at compile time per uniform take rule)", n.Text)
			}
			c.facts.Ownership.recordEvent(sv.node, OwnershipEvent{
				Kind:   "handoff",
				File:   c.file.Path,
				Line:   n.Where().Line,
				Col:    n.Where().Col,
				Reason: reason,
			})
		}
	}
}

// fieldPath formats a dotted field access path (such as `o.a.b` or bare `child`) for diagnostics.
func (c *Checker) fieldPath(v ast.Expr) string {
	if tk, ok := v.(*ast.Take); ok {
		v = tk.What
	}
	if cv, ok := v.(*ast.Convert); ok {
		v = cv.What
	}
	switch x := v.(type) {
	case *ast.Member:
		base := c.fieldPath(x.What)
		if base != "" && base != "this position" {
			return base + "." + x.NameText
		}
		return x.NameText
	case *ast.Name:
		return x.Text
	}
	return "this position"
}

// takeField validates an explicit `take` applied to a field access (`o.child`, `o.a.b`,
// or bare `BindField` inside a method). Returns true when target resolved to a field.
func (c *Checker) takeField(target ast.Expr, t Type, at ast.Pos) bool {
	switch x := target.(type) {
	case *ast.Member:
		ownerKind := c.fieldOf[x].Kind
		if ownerKind != Class && ownerKind != Struct {
			return false
		}
		if !isExclusiveType(t) {
			// Inside a generic instantiation `T` may become a value type or string; allow
			// `take this.item` without nulling so generic bodies work uniformly across types.
			if len(c.typeEnv) > 0 {
				return true
			}
			c.fail(at, "cannot apply 'take' to value-type or string field '%s'", c.fieldPath(x))
			return true
		}
		if ownerKind != Class {
			return true
		}
		if c.borrowRead[x.What] {
			c.fail(at, "cannot apply 'take' to a read-only borrow; extract ownership with remove_at, d.take, or j.take")
			return true
		}
		if root, ok := rootName(x.What); ok {
			switch c.borrowed[root] {
			case borrowLoop:
				c.fail(x.Where(), "%s handed out by iteration is a read-only borrow; its contents cannot be handed out", root)
				return true
			case borrowParam:
				c.fail(x.Where(), "parameter %s is a read-only borrow; its contents cannot be handed out", root)
				return true
			}
		}
		if c.facts != nil {
			c.facts.Ownership.Taken[x] = true
			c.facts.Ownership.recordFieldTake(OwnershipEvent{
				Kind:   "field_take",
				File:   c.file.Path,
				Line:   x.Where().Line,
				Col:    x.Where().Col,
				Target: c.fieldPath(x),
				Reason: fmt.Sprintf("field '%s' ownership extracted via take; source field set to null", c.fieldPath(x)),
			})
		}
		return true
	case *ast.Name:
		sv, ok := c.lookup(x.Text)
		if !ok || sv.by != BindField {
			return false
		}
		if !isExclusiveType(t) {
			if len(c.typeEnv) > 0 {
				return true
			}
			c.fail(at, "cannot apply 'take' to value-type or string field '%s'", x.Text)
			return true
		}
		if c.facts != nil {
			c.facts.Ownership.Taken[x] = true
			c.facts.Ownership.recordFieldTake(OwnershipEvent{
				Kind:   "field_take",
				File:   c.file.Path,
				Line:   x.Where().Line,
				Col:    x.Where().Col,
				Target: x.Text,
				Reason: fmt.Sprintf("field '%s' ownership extracted via take; source field set to null", x.Text),
			})
		}
		return true
	}
	return false
}

// checkTakeExpr validates an explicit `take <place>` in a legal ownership-transfer position.
func (c *Checker) checkTakeExpr(tk *ast.Take, want Type) Type {
	got := c.exprExpected(tk.What, want)
	if c.facts != nil && got.Kind != ErrT {
		c.facts.Types[tk] = got
	}
	if got.Kind == ErrT {
		return errType
	}
	if c.borrowRead[tk.What] {
		c.fail(tk.Where(), "cannot apply 'take' to a read-only borrow; extract ownership with remove_at, d.take, or j.take")
		return got
	}
	if c.takeField(tk.What, got, tk.Where()) {
		return got
	}
	if n, ok := tk.What.(*ast.Name); ok {
		c.markMovedTyped(n, got)
		return got
	}
	c.fail(tk.Where(), "'take' requires a mutable variable or exclusive class field")
	return got
}

// checkTakeParamArg validates argument a passed to a `take` parameter (rule 1A).
func (c *Checker) checkTakeParamArg(a ast.Expr, want Type) Type {
	if tk, ok := a.(*ast.Take); ok {
		return c.checkTakeExpr(tk, want)
	}
	got := c.exprExpected(a, want)
	if got.Kind == ErrT {
		return errType
	}
	if c.borrowRead[a] && isExclusiveType(got) {
		c.fail(a.Where(), "cannot pass a read-only borrow to a parameter that takes ownership; extract it with remove_at, d.take, or j.take")
		return got
	}
	if n, ok := a.(*ast.Name); ok {
		if sv, exists := c.lookup(n.Text); exists {
			if sv.by == BindField {
				if isExclusiveType(got) {
					c.fail(a.Where(), "field '%s' holds an exclusive value; write 'take %s' to transfer ownership", n.Text, n.Text)
				}
				return got
			}
			if !c.isConstBinding(n.Text) && sv.typ.Kind != FuncT {
				c.fail(a.Where(), "argument '%s' is passed to a 'take' parameter; write 'take %s' to transfer ownership", n.Text, n.Text)
				return got
			}
		}
		return got
	}
	if m, ok := a.(*ast.Member); ok && c.fieldOf[m].Kind == Class && isExclusiveType(got) {
		fp := c.fieldPath(m)
		c.fail(a.Where(), "field '%s' holds an exclusive value; write 'take %s' to transfer ownership", fp, fp)
		return got
	}
	return got
}

// checkBorrowParamArg validates argument a passed to a non-`take` (borrowed) parameter.
func (c *Checker) checkBorrowParamArg(a ast.Expr, want Type) Type {
	if tk, ok := a.(*ast.Take); ok {
		c.fail(tk.Where(), "parameter does not take ownership; remove 'take'")
		return c.exprExpected(tk.What, want)
	}
	got := c.exprExpected(a, want)
	if n, ok := a.(*ast.Name); ok && c.isShared(n.Text) && !want.ByValue() && want.Kind != ErrT {
		c.fail(a.Where(), "%s is an 'export shared' name and can only be used in place, not passed as an argument", n.Text)
	}
	return got
}

// checkValueTransfer checks a value-transfer position (`let`, assignment, `new` field,
// container element, or `return`). Exclusive named variables and class fields require explicit
// `take` (unless allowBareLocal is true for a local variable in `return x`).
func (c *Checker) checkValueTransfer(v ast.Expr, want Type, allowBareLocal bool) Type {
	if tk, ok := v.(*ast.Take); ok {
		return c.checkTakeExpr(tk, want)
	}
	got := c.exprExpected(v, want)
	c.checkNonTakeExclusive(v, got, allowBareLocal)
	return got
}

// checkNonTakeExclusive rejects unannotated exclusive-value moves from variables, fields, or
// borrows after v has already been type-checked to got.
func (c *Checker) checkNonTakeExclusive(v ast.Expr, got Type, allowBareLocal bool) {
	if got.Kind == ErrT || !isExclusiveType(got) {
		return
	}
	if c.borrowRead[v] {
		c.fail(v.Where(), "cannot transfer ownership of read-only borrow; extract it with remove_at, take, or take_at")
		return
	}
	if n, ok := v.(*ast.Name); ok {
		if sv, exists := c.lookup(n.Text); exists && sv.by == BindField {
			c.fail(v.Where(), "field '%s' holds an exclusive value; write 'take %s' to transfer ownership", n.Text, n.Text)
			return
		}
		if allowBareLocal {
			c.markMovedTyped(n, got)
			return
		}
		c.fail(v.Where(), "variable '%s' holds an exclusive value; write 'take %s' to transfer ownership", n.Text, n.Text)
		return
	}
	if m, ok := v.(*ast.Member); ok && c.fieldOf[m].Kind == Class {
		fp := c.fieldPath(m)
		c.fail(v.Where(), "field '%s' holds an exclusive value; write 'take %s' to transfer ownership", fp, fp)
		return
	}
}

type callParticipant struct {
	pos    ast.Pos
	root   string
	path   string
	isTake bool
}

// exprAccessPath extracts (root, dottedFieldPath) from a place or borrow expression.
// Bare instance fields inside a method normalize to root "this".
func (c *Checker) exprAccessPath(e ast.Expr) (string, string, bool) {
	var fields []string
	cur := e
	for {
		switch x := cur.(type) {
		case *ast.Take:
			cur = x.What
		case *ast.Convert:
			cur = x.What
		case *ast.Index:
			// Indexing borrows from the container path; discard sub-field suffixes after `[...]`.
			fields = nil
			cur = x.What
		case *ast.Member:
			fields = append(fields, x.NameText)
			cur = x.What
		case *ast.Name:
			if isStdGroup(x.Text) {
				return "", "", false
			}
			if _, isPkg := c.packages[x.Text]; isPkg {
				return "", "", false
			}
			sv, ok := c.lookup(x.Text)
			if !ok || sv.typ.Kind == FuncT {
				return "", "", false
			}
			for i, j := 0, len(fields)-1; i < j; i, j = i+1, j-1 {
				fields[i], fields[j] = fields[j], fields[i]
			}
			if sv.by == BindField {
				fields = append([]string{x.Text}, fields...)
				return "this", strings.Join(fields, "."), true
			}
			return x.Text, strings.Join(fields, "."), true
		default:
			return "", "", false
		}
	}
}

// checkTakeOverlap enforces B1: no call or constructor may borrow and `take` (or `take` twice)
// overlapping ancestor/descendant object paths in the same expression.
func (c *Checker) checkTakeOverlap(parts []callParticipant) {
	for i := 0; i < len(parts); i++ {
		for j := i + 1; j < len(parts); j++ {
			a, b := parts[i], parts[j]
			if !a.isTake && !b.isTake {
				continue
			}
			if a.root == "" || a.root != b.root {
				continue
			}
			if pathPrefix(a.path, b.path) || pathPrefix(b.path, a.path) {
				if a.isTake && b.isTake {
					c.fail(b.pos, "cannot 'take' overlapping paths on '%s' more than once in the same call", a.root)
				} else {
					c.fail(b.pos, "cannot borrow and 'take' overlapping paths on '%s' in the same call", a.root)
				}
				return
			}
		}
	}
}

// checkCallTakeOverlap collects receiver and argument paths in source order and enforces B1.
func (c *Checker) checkCallTakeOverlap(call *ast.Call, recv ast.Expr) {
	var parts []callParticipant
	if recv != nil {
		if root, fp, ok := c.exprAccessPath(recv); ok {
			parts = append(parts, callParticipant{pos: recv.Where(), root: root, path: fp, isTake: false})
		}
	}
	for _, a := range call.Args {
		if tk, isTake := a.(*ast.Take); isTake {
			if root, fp, ok := c.exprAccessPath(tk.What); ok {
				parts = append(parts, callParticipant{pos: tk.Where(), root: root, path: fp, isTake: true})
			}
		} else if root, fp, ok := c.exprAccessPath(a); ok {
			parts = append(parts, callParticipant{pos: a.Where(), root: root, path: fp, isTake: false})
		}
	}
	c.checkTakeOverlap(parts)
}

// markFieldTaken pins one rule: when a `class` reference-typed field is read out and handed to
// a new holder, that read IS the handover and the backend writes the field's position empty
// afterwards - the same ledger as a container position. The narrowed rule rewrites exactly two things
// here: text is shared, so a read leaves the position intact, and mutable data still follows the
// position. Cancelling this rule whole would create a field you can read but nobody can carry
// away: after `let buf:Bytes = link.pending` the field still holds that value and two owners each
// destroy once. Called only at the five handover sites (into a name, as an argument, through
// `return`, into a container position, into a box). Reading through does not count:
// `console.print(o.i.n)`, `length(o.name)` and `o.list.add(x)` create no new holder, and emptying
// that position would just lose the value. The `as` side is stripped first: in
// `let x:object = o.f as object` what is handed over is `o.f`. A bare field name in a method body
// (`return leaf`) is the same thing, bound to BindField. Value-typed fields and struct fields do
// not take this path: those two travel as copies, so no slot ownership is at stake.
func (c *Checker) markFieldTaken(v ast.Expr, t Type) bool {
	if !takesIntoCell(t) || t.Kind == Str {
		return false
	}
	if c.inTypeTest {
		// The half asked by `(that as object) is Type` leaves that position alone: boxing a
		// class hands back the very same handle (the Class branch of lower.box), so asking once
		// adds no holder.
		return false
	}
	for {
		if cv, ok := v.(*ast.Convert); ok {
			v = cv.What
			continue
		}
		break
	}
	switch x := v.(type) {
	case *ast.Member:
		if c.fieldOf[x].Kind != Class {
			return false // struct fields are copied as a whole; there is no slot ownership issue
		}
		// The fields of a borrowed object (one a walk hands over, or a read-only borrow
		// parameter) are not its to dispose of - refused the same way as on the container side. The
		// receiver `this` is the exception: it may hand over what its own fields hold.
		if n, ok := x.What.(*ast.Name); ok {
			switch c.borrowed[n.Text] {
			case borrowLoop:
				c.fail(x.Where(), "%s handed out by iteration is a read-only borrow; its contents cannot be handed out", n.Text)
				return false
			case borrowParam:
				c.fail(x.Where(), "parameter %s is a read-only borrow; its contents cannot be handed out", n.Text)
				return false
			}
		}
		if c.facts != nil {
			c.facts.Ownership.Taken[x] = true
		}
		return true
	case *ast.Name:
		sv, ok := c.lookup(x.Text)
		if !ok || sv.by != BindField {
			return false
		}
		if c.facts != nil {
			c.facts.Ownership.Taken[x] = true
		}
		return true
	}
	return false
}

// ordered is the five types with a defined before-and-after. Comparing reference types
// below that would only compare handle addresses, an order that depends on the allocation
// sequence and flips for the same pair of values written differently; enum members only define
// equality - to sort by value write `D.x as int` first; boolean has no defined order.
func ordered(t Type) bool {
	switch t.Kind {
	case Int, Float, Byte, Unicode, Str:
		return true
	}
	return false
}

// refuseOrder is the shared answer of the ordering-comparison family: apart from equality,
// only those five types above can be compared.
func (c *Checker) refuseOrder(b *ast.Binary, l Type) {
	if b.Op == "==" || b.Op == "!=" || ordered(l) {
		return
	}
	c.fail(b.Where(), "operator %s cannot be applied to %s; ordering is only defined for int, float, byte, unicode and string", b.Op, l)
}

func (c *Checker) binary(b *ast.Binary) Type {
	if b.Op == "&&" {
		// the right side is only reached when the left holds, so a narrowing the left half
		// established is in force there.
		c.exprExpected(b.Left, typeBool)
		saved := c.pushNarrow()
		c.noteNarrow(b.Left)
		c.exprExpected(b.Right, typeBool)
		c.popNarrow(saved)
		return typeBool
	}
	if b.Op == "||" {
		// The right side is only reached when the left side is false, so negated facts from
		// the left half (e.g. `!(o is Cat) || o.lives > 0` or `x == null || ...`) apply there.
		c.exprExpected(b.Left, typeBool)
		saved := c.pushNarrow()
		c.noteNarrowFalse(b.Left)
		c.exprExpected(b.Right, typeBool)
		c.popNarrow(saved)
		return typeBool
	}
	switch b.Op {
	case "==", "!=", "<", "<=", ">", ">=":
		l := c.expr(b.Left)
		r := c.expr(b.Right)
		if l.Kind == Null || r.Kind == Null {
			other := l
			if l.Kind == Null {
				other = r
			}
			if b.Op != "==" && b.Op != "!=" {
				c.fail(b.Where(), "null can only be compared with == or !=, not ordered")
			} else if other.ByValue() {
				c.fail(b.Where(), "null can only be compared with a reference type, got %s", other)
			}
			break
		}
		if l.Kind == ErrT || r.Kind == ErrT {
			break
		}
		if !l.ByValue() && !r.ByValue() && l.Kind != Obj && r.Kind != Obj {
			if !sameType(l, r) && b.Op == "==" || b.Op == "!=" {
				if !sameType(l, r) && !(assignable(l, r) || assignable(r, l)) {
					c.fail(b.Where(), "mismatched types in == comparison: %s and %s", l, r)
				}
			}
			c.refuseOrder(b, l)
			break
		}
		if !sameType(l, r) {
			c.fail(b.Where(), "comparison operands must have the same type: %s and %s", l, r)
		}
		if l.Kind == Struct && b.Op != "==" && b.Op != "!=" {
			// `struct` supports equality only: its fields are flattened into one contiguous memory block, so "less than" is undefined,
			// and the language does not prescribe which field is compared first; equality is checked field by field.
			c.fail(b.Where(), "only == and != are defined for %s; ordering is not supported", l)
		} else if sameType(l, r) {
			c.refuseOrder(b, l)
		}
	case "+", "-", "*", "/", "%":
		l := c.expr(b.Left)
		r := c.expr(b.Right)
		if b.Op == "+" && l.Kind == Str && r.Kind == Str {
			return typeStr
		}
		if l.Kind == ErrT || r.Kind == ErrT {
			return errType
		}
		if !sameType(l, r) {
			c.fail(b.Where(), "operands of %s must have the same type: %s and %s", b.Op, l, r)
			return errType
		}
		switch l.Kind {
		case Int, Float, Byte:
		default:
			// What is left here is text used with `-`, `*`, `/` or `%` (`+` for text concatenation already returned above):
			// passing it on would make the backend do arithmetic on the text handle; in practice this has crashed nf.exe itself.
			c.fail(b.Where(), "operator %s cannot be applied to %s", b.Op, l)
		}
		if l.Kind == Byte {
			return typeInt
		}
		return l
	case "&", "|", "^", "<<", ">>":
		l := c.expr(b.Left)
		r := c.expr(b.Right)
		if b.Op == "<<" || b.Op == ">>" {
			// The shift amount accepts only byte. int can hold enormous values, which are meaningless for shifting,
			// and hardware silently masks off the high bits: `1 << 70` returns 64, looking as if it worked.
			// Literals are accepted under the rule "a literal in a byte position is treated as byte", so `1 << 4` still passes.
			lit, isLit := b.Right.(*ast.Lit)
			constLit := isLit && lit.Kind == "int"
			if r.Kind != Byte && r.Kind != ErrT && !constLit {
				c.fail(b.Where(), "shift count must be a byte or an integer from 0 to 255, got %s", r)
			}
			limit := int64(63)
			if l.Kind == Byte {
				limit = 7
			}
			if constLit && l.Kind != ErrT && (lit.Value < 0 || lit.Value > limit) {
				c.fail(b.Where(), "shift count must be between 0 and %d, got %d", limit, lit.Value)
			}
			if l.Kind == ErrT {
				return errType
			}
			if l.Kind != Int && l.Kind != Byte && l.Kind != ErrT {
				c.fail(b.Where(), "bitwise operations are only supported for int and byte")
			}
			if l.Kind == Byte {
				return typeInt
			}
			return l
		}
		if !sameType(l, r) {
			c.fail(b.Where(), "operands of %s must have the same type: %s and %s", b.Op, l, r)
			return errType
		}
		if l.Kind != Int && l.Kind != Byte && l.Kind != ErrT {
			c.fail(b.Where(), "bitwise operations are only supported for int and byte")
		}
		if l.Kind == Byte {
			return typeInt
		}
		return l
	default:
		c.fail(b.Where(), "unrecognized operator %s", b.Op)
	}
	return typeBool
}

func assignable(from, to Type) bool {
	if to.Kind == Obj {
		return true
	}
	if from.Kind == Class && to.Kind == Obj {
		return true
	}
	return false
}

func (c *Checker) unary(u *ast.Unary) Type {
	t := c.expr(u.What)
	switch u.Op {
	case "!":
		c.exprExpected(u.What, typeBool)
		return typeBool
	case "-":
		if t.Kind != Int && t.Kind != Float && t.Kind != Byte && t.Kind != ErrT {
			c.fail(u.Where(), "unary minus is only supported for int and float, got %s", t)
		}
		if t.Kind == Byte {
			c.fail(u.Where(), "byte is an unsigned 0-255 value; convert to int before negating")
		}
		return t
	case "~":
		if t.Kind != Int && t.Kind != Byte && t.Kind != ErrT {
			c.fail(u.Where(), "~ is only supported for int and byte")
		}
		if t.Kind == Byte {
			return typeInt
		}
		return t
	}
	return errType
}

func (c *Checker) memberExpr(m *ast.Member, callPos bool) Type {
	t, ok := c.memberOf(m)
	if !ok {
		return errType
	}
	if t.kind == memberEnumCtor && !callPos {
		c.fail(m.Where(), "variant '%s.%s' requires %d payload argument(s)", bareName(t.owner), t.variant.Name, len(t.variant.Fields))
		return errType
	}
	if t.kind == memberField && c.borrowRead[m.What] {
		if ft := c.fieldOf[m]; !ft.ByValue() && ft.Kind != Str {
			c.borrowRead[m] = true
		}
	}
	return t.typ
}

type memberKind int

const (
	memberField memberKind = iota
	memberMethod
	memberEnumValue
	memberEnumCtor
	memberStd
	memberPkgFunc
	memberPkgConst
)

type member struct {
	takes    bool
	takesVal bool
	kind     memberKind
	typ      Type
	sig      methodSig
	fi       *funcInfo
	owner    string
	variant  *EnumVariantInfo // Set when kind == memberEnumCtor.
}

// memberOf resolves one `.name` and records the kind and owner in Facts.Members. That table is
// what the editor classifies the name after a dot from - a field is a field, a method is a method -
// instead of guessing from whether a bracket follows, which reads a parenthesised field as a method.
func (c *Checker) memberOf(m *ast.Member) (member, bool) {
	mm, ok := c.resolveMember(m)
	if ok && c.facts != nil {
		c.facts.Members[m] = MemberNote{Kind: noteKind(mm.kind), OwnerName: noteOwner(mm)}
	}
	return mm, ok
}

// noteKind turns the checker's internal kind into the one handed to the editor.
func noteKind(k memberKind) MemberKind {
	switch k {
	case memberField:
		return MemberField
	case memberMethod:
		return MemberMethod
	case memberEnumValue, memberEnumCtor:
		return MemberEnumValue
	case memberStd:
		return MemberStd
	case memberPkgFunc:
		return MemberPkgFunc
	case memberPkgConst:
		return MemberPkgConst
	}
	return MemberField
}

// noteOwner names the type, group or package a member belongs to. Class and struct members
// carry it already; the rest read it out of the dotted name - the group of `console.print` is
// console, an enum member of `Color` belongs to Color.
func noteOwner(mm member) string {
	if mm.owner != "" {
		return mm.owner
	}
	switch mm.kind {
	case memberStd:
		if dot := strings.IndexByte(mm.typ.Name, '.'); dot > 0 {
			return mm.typ.Name[:dot]
		}
		return ""
	case memberEnumValue:
		return mm.typ.Name
	}
	return ""
}

func (c *Checker) resolveMember(m *ast.Member) (member, bool) {
	// A package qualifier takes this side: `a.make(...)`. A qualifier is neither a value nor a type name.
	if n, ok := m.What.(*ast.Name); ok {
		if b, isPkg := c.packages[n.Text]; isPkg {
			return c.pkgMember(m, n.Text, b.root)
		}
	}
	// Enum member (plain integer enum or tagged data enum, including generic `Option<int>.Some`).
	if n, ok := m.What.(*ast.Name); ok {
		if len(n.TypeArgs) > 0 {
			et := c.resolveType(&ast.NamedType{Pos: n.Pos, Name: n.Text, Args: n.TypeArgs}, m.Where())
			if et.Kind == ErrT {
				return member{}, false
			}
			if et.Kind == TaggedEnum {
				return c.resolveTaggedEnumVariant(et, m)
			}
			c.fail(m.Where(), "type %s has no member %s", et, m.NameText)
			return member{}, false
		}
		dn, info, isType := c.typeNameFor(n.Text, m.Where())
		if isType && info.kind == Enum {
			for _, mem := range info.enum.Members {
				if mem.NameText == m.NameText {
					return member{kind: memberEnumValue, typ: Type{Kind: Enum, Name: dn}}, true
				}
			}
			c.fail(m.Where(), "type %s has no member %s", bareName(dn), m.NameText)
			return member{}, false
		}
		if isType && info.kind == TaggedEnum {
			if len(info.typeParams) > 0 {
				c.fail(m.Where(), "'%s' expects %d type argument(s), got 0", n.Text, len(info.typeParams))
				return member{}, false
			}
			return c.resolveTaggedEnumVariant(Type{Kind: TaggedEnum, Name: dn}, m)
		}
	}
	// Standard-library group names: console.print(...), text.to_int(s), math.absolute_value(n), ...
	if n, ok := m.What.(*ast.Name); ok && isStdGroup(n.Text) {
		c.usedGroup[n.Text] = true
		if sig, ok := stdFunc(n.Text + "." + m.NameText); ok {
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: n.Text + "." + m.NameText},
				sig: methodSig{Name: m.NameText, Params: sig.params, Ret: sig.ret, VarArg: sig.vararg, Poly: sig.poly}}, true
		}
		c.fail(m.Where(), "module %s has no member %s", n.Text, m.NameText)
		return member{}, false
	}
	base := c.exprTypeOf(m.What)
	switch base.Kind {
	case Enum:
		info := c.types[base.Name]
		for _, mem := range info.enum.Members {
			if mem.NameText == m.NameText {
				return member{kind: memberEnumValue, typ: base}, true
			}
		}
		c.fail(m.Where(), "type %s has no member %s", bareName(base.Name), m.NameText)
		return member{}, false
	case ErrT:
		return member{}, false
	}
	if base.Kind == Class || base.Kind == Struct {
		// The built-in Response struct carries two compiler-defined query members in addition
		// to its three fields. They live on the stdMember table like container members so
		// completion, hover and lowering all see the same signature.
		if base.Kind == Struct && base.Name == "Response" {
			if std := stdMember(base, m.NameText); std.typ.Kind == FuncT {
				return std, true
			}
		}
		info := c.layout(base.Name)
		for _, f := range info.fields {
			if f.Name == m.NameText {
				c.fieldOf[m] = base
				return member{kind: memberField, typ: f.Typ, owner: bareName(base.Name)}, true
			}
		}
		for _, mm := range info.methods {
			if mm.Name == m.NameText {
				return member{kind: memberMethod, typ: Type{Kind: FuncT, Name: mm.Name}, sig: mm, owner: bareName(base.Name)}, true
			}
		}
		c.fail(m.Where(), "type %s has no field or method %s", base.Name, m.NameText)
		return member{}, false
	}
	if base.Kind == Iface {
		if base.BoundParam != "" {
			info := c.layout(base.Name)
			if info != nil {
				for _, f := range info.fields {
					if f.Name == m.NameText {
						c.fieldOf[m] = base
						return member{kind: memberField, typ: f.Typ, owner: bareName(base.Name)}, true
					}
				}
				for _, mm := range info.methods {
					if mm.Name == m.NameText {
						return member{kind: memberMethod, typ: Type{Kind: FuncT, Name: mm.Name}, sig: mm, owner: bareName(base.Name)}, true
					}
				}
			}
			c.fail(m.Where(), "type parameter %s (constrained by %s) has no field or method %s", base.BoundParam, bareName(base.Name), m.NameText)
			return member{}, false
		}
		c.fail(m.Where(), "interface %s cannot be used as a concrete value or variable type", bareName(base.Name))
		return member{}, false
	}
	if std := stdMember(base, m.NameText); std.typ.Kind != 0 || std.typ.Kind == ErrT {
		if std.typ.Kind != 0 {
			return std, true
		}
	}
	c.fail(m.Where(), "%s has no member %s", base, m.NameText)
	return member{}, false
}

// resolveTaggedEnumVariant resolves `Enum.Variant` or `Option<T>.Variant` to either a
// unit variant value (`memberEnumValue`) or a payload variant constructor (`memberEnumCtor`).
func (c *Checker) resolveTaggedEnumVariant(et Type, m *ast.Member) (member, bool) {
	te, ok := c.taggedEnumInfo(et.Name)
	if !ok {
		c.fail(m.Where(), "type %s has no member %s", et, m.NameText)
		return member{}, false
	}
	for i := range te.Variants {
		v := &te.Variants[i]
		if v.Name != m.NameText {
			continue
		}
		if len(v.Fields) == 0 {
			return member{kind: memberEnumValue, typ: et, owner: et.Name}, true
		}
		return member{kind: memberEnumCtor, typ: et, owner: et.Name, variant: v}, true
	}
	c.fail(m.Where(), "type %s has no member %s", et, m.NameText)
	return member{}, false
}

// containerGroup gives the Kind of a container or a piece of text the group name that fits
// into a dotted name. bytes joins on the same side: its `slice` is spelled the same way as the
// three containers'. Json joins there too: its read-outs hang on the type as members, so the
// destination is still spelled `json.kind`.
func containerGroup(k Kind) string {
	switch k {
	case List:
		return "list"
	case Dict:
		return "dict"
	case Set:
		return "hashset"
	case Str:
		return "string"
	case Bytes:
		return "bytes"
	case Json:
		return "json"
	case Socket:
		return "socket"
	case Listener:
		return "listener"
	case Process:
		return "process"
	case Thread:
		return "thread"
	case HttpStream:
		return "httpstream"
	case FileReader:
		return "filereader"
	case Channel:
		return "channel"
	}
	return ""
}

// stdMember gives the members of the containers and of strings. It takes "which shape +
// which name", and a zero member means "this type has no such name" - recognition is decided
// entirely here, so the completion path (complete.go), which asks exactly this question, can
// never give a different answer.
func stdMember(base Type, name string) member {
	elem := Type{Kind: ErrT}
	if len(base.Args) > 0 {
		elem = base.Args[0]
	}
	key := elem
	val := elem
	if base.Kind == Dict && len(base.Args) > 1 {
		key, val = base.Args[0], base.Args[1]
	}
	// A member call also needs a resolvable destination name; otherwise the Std recorded in Facts is empty and the backend does not know which call to emit.
	group := containerGroup(base.Kind) + "." + name
	if base.Kind == Struct && base.Name == "Response" {
		group = "response." + name
		switch name {
		case "header":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeStr}}, Ret: typeStr}}
		case "header_all":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeStr}}, Ret: typeStrList}}
		}
	}
	switch base.Kind {
	case List, Set, Dict:
		switch name {
		// Key-value containers write `set`, sequences and sets write `add`: one action should not have two names across types,
		// and `add` takes one value on `list` but two on `dict`, so the same name with different shapes is easier to misread.
		case "add", "set":
			if base.Kind == Dict {
				if name == "add" {
					return member{}
				}
				return member{takes: true, kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: key, Take: true}, {Typ: val, Take: true}}}}
			}
			if name == "set" {
				return member{}
			}
			return member{takes: true, kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: elem, Take: true}}}}
		case "remove":
			// Whether it was removed has to be answerable: remove on all three containers
			// returns that boolean. The removed element is still dismantled on the spot; the
			// returned bit only says whether it was there before.
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: key}}, Ret: typeBool}}
		case "take":
			// A "take out" spelling for the value position of a dict. The list has `remove_at(position)`,
			// the tree has `json.take`; the dict position used to be read-only and could not be kept. `hashset` has no value to hand over,
			// so that element kind still has no such member; the `list` counterpart is `remove_at`.
			// For the value kind the call is rejected at the copy step (see memberStd): that position does not owe anybody a value.
			if base.Kind != Dict {
				return member{}
			}
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: key}}, Ret: val}}
		case "contains":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: key}}, Ret: typeBool}}
		case "sort", "sort_by", "index_of":
			if base.Kind != List {
				return member{} // Only list can be sorted and has indexed positions
			}
			switch name {
			case "sort":
				return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}}
			case "sort_by":
				// The comparator says how to order: fn(T,T):int, negative first, positive
				// later, zero leaves the pair alone. Any element type is allowed - the
				// comparator receives the element itself and decides what compares.
				return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group},
					sig: methodSig{Params: []Param{{Typ: funcTypeOf(typeInt, []Type{elem, elem})}}}}
			}
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: elem}}, Ret: typeInt}}
		case "keys", "values":
			if base.Kind != Dict {
				return member{}
			}
			which := key
			if name == "values" {
				which = val
			}
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: Type{Kind: List, Name: "list", Args: []Type{which}}}}
		case "get":
			if base.Kind != Dict {
				return member{}
			}
			// The key and the default are only read once: what is read follows the same ledger as a container subscript,
			// if the key exists it is the value inside the container, otherwise it is the one the caller brought in; neither is a fresh copy.
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group},
				sig: methodSig{Params: []Param{{Typ: key}, {Typ: val}}, Ret: val}}
		case "clear":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}}
		case "first", "last":
			if base.Kind != List {
				return member{} // Only list has first and last members
			}
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: elem}}
		case "reverse", "add_all", "to_set", "slice", "insert_at", "remove_at":
			// The six `list` members: only `list` has an order, so "which position" and reversing the whole thing make sense.
			if base.Kind != List {
				return member{}
			}
			switch name {
			case "reverse":
				return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}}
			case "add_all":
				return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group},
					sig: methodSig{Params: []Param{{Typ: base}}}}
			case "to_set":
				return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group},
					sig: methodSig{Ret: Type{Kind: Set, Name: "hashset", Args: []Type{elem}}}}
			case "slice":
				return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group},
					sig: methodSig{Params: []Param{{Typ: typeInt}, {Typ: typeInt}}, Ret: base}}
			case "insert_at":
				// The position is only read and the inserted value transfers ownership (`take`).
				return member{takesVal: true, kind: memberStd, typ: Type{Kind: FuncT, Name: group},
					sig: methodSig{Params: []Param{{Typ: typeInt}, {Typ: elem, Take: true}}}}
			default: // remove_at
				return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group},
					sig: methodSig{Params: []Param{{Typ: typeInt}}, Ret: elem}}
			}
		case "union", "intersect", "difference":
			if base.Kind != Set {
				return member{}
			}
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: base}}, Ret: base}}
		}
	case Str:
		switch name {
		case "to_upper", "to_lower", "trim":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: typeStr}}
		case "split":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeStr}},
				Ret: Type{Kind: List, Name: "list", Args: []Type{typeStr}}}}
		case "contains", "starts_with", "ends_with":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeStr}}, Ret: typeBool}}
		case "index_of":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeStr}}, Ret: typeInt}}
		case "last_index_of":
			// Search backwards from the end (used to cut out the part before a file name or extension).
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeStr}}, Ret: typeInt}}
		case "trim_start", "trim_end":
			// Only one side is trimmed: `trim` removes both, and there is no other spelling when trailing indentation must be preserved.
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: typeStr}}
		case "repeat":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeInt}}, Ret: typeStr}}
		case "to_bytes":
			// What comes back is not `list<byte>` but the contiguous memory block of `bytes`.
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group},
				sig: methodSig{Ret: typeBytes}}
		case "pad_start", "pad_end":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeInt}, {Typ: typeStr}}, Ret: typeStr}}
		case "replace":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeStr}, {Typ: typeStr}}, Ret: typeStr}}
		case "slice":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeInt}, {Typ: typeInt}}, Ret: typeStr}}
		case "to_list":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: Type{Kind: List, Name: "list", Args: []Type{typeUnicode}}}}
		}
	case Bytes:
		// The `bytes` category: it has only `slice` and `to_base64`; length goes through the `length(b)` function
		// (same spelling as the three containers), while getting and putting use brackets.
		// The second position is the **end**, not a length - same bounds as `list.slice` and `string.slice` (start inclusive, end exclusive);
		// making two slices in one language follow different rules costs more than writing `end = start + length` explicitly.
		switch name {
		case "slice":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeInt}, {Typ: typeInt}}, Ret: typeBytes}}
		case "to_base64":
			// Same as `text.to_base64`, except that the source is a byte block. The result is always text: base64 produces
			// a string of characters meant to be read (or embedded in JSON), not another byte block.
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: typeStr}}
		}
	case Json:
		// Ruling 128 hangs the Json read-outs on the type, sharing container names; taking one
		// out by position is `take_at`, the same suffix as `remove_at`. Reading a position is
		// spelled `tree[key]` and `tree[index]`, the same path as `d[key]` and `xs[i]`.
		switch name {
		case "kind", "to_text", "to_json":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: typeStr}}
		case "keys":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: typeStrList}}
		case "contains":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeStr}}, Ret: typeBool}}
		case "take":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeStr}}, Ret: typeJson}}
		case "take_at":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeInt}}, Ret: typeJson}}
		case "to_int":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeInt}}, Ret: typeInt}}
		case "to_float":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeFloat}}, Ret: typeFloat}}
		case "to_boolean":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeBool}}, Ret: typeBool}}
		// The write family shares the containers' names (add, insert_at, remove, remove_at,
		// clear); the object side spells storing a pair `set`, because add takes one value on an
		// array and two spellings of add with different arities on one type are not this
		// language. The value position carries no annotation: whatever can be written as JSON
		// counts, and a Json among them goes in as a handover (see jsonArg).
		case "set":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeStr}, {Typ: typeJson, Take: true}}}}
		case "add":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeJson, Take: true}}}}
		case "insert_at":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeInt}, {Typ: typeJson, Take: true}}}}
		case "remove":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeStr}}, Ret: typeBool}}
		case "remove_at":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeInt}}, Ret: typeJson}}
		case "clear":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}}
		}
	case Socket:
		// Network members: `accept` exists only on a listening handle; the rest exist only on sockets.
		// What is passed in and received is a `bytes` block: how many bytes arrive at once is unpredictable, so filling in place is the affordable path.
		switch name {
		case "send", "send_all":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeBytes}}, Ret: typeInt}}
		case "recv_into":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{
				{Typ: typeBytes}, {Typ: typeInt, Default: &ast.Lit{Kind: "int", Text: "0"}},
			}, Ret: typeInt}}
		case "peer_address":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: typeStr}}
		case "close":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}}
		}
	case Listener:
		switch name {
		case "accept":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: typeSocket}}
		case "close":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}}
		}
	case Process:
		// The two subprocess members: `wait()` blocks until the program finishes and returns its exit code,
		// `close()` reclaims without waiting. If a name goes out of scope with nobody waiting, the language waits once too (same rule as sockets).
		switch name {
		case "wait":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: typeInt}}
		case "close":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}}
		}
	case HttpStream:
		// A streaming handle owns one open WinHTTP request. `read` takes the largest number of
		// bytes to return in this round (an empty block means the response is over), `header`
		// and `header_all` query the response headers, and `close` releases all three handles.
		switch name {
		case "read":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeInt}}, Ret: typeBytes}}
		case "header":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeStr}}, Ret: typeStr}}
		case "header_all":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeStr}}, Ret: typeStrList}}
		case "close":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}}
		}
	case FileReader:
		switch name {
		case "read_line":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: typeStr}}
		case "close":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}}
		}
	case Thread:
		// A thread handle has only two members: `wait()` waits for completion and returns whatever the function returned (its type follows
		// the angle-bracket argument on the handle), and `id()` hands over the table entry. There is no `close()`: when the name reaches the end of its scope
		// the language waits automatically, with no way to say "do not wait".
		switch name {
		case "wait":
			ret := typeInt
			if len(base.Args) > 0 {
				ret = base.Args[0]
			}
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: ret}}
		case "number":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: typeInt}}
		case "wait_timeout":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Params: []Param{{Typ: typeInt}}, Ret: typeBool}}
		}
	case Channel:
		// A bounded channel is a shared mailbox moved across threads by clone().
		// send takes ownership of its element; recv hands the next element over.
		ch := Type{Kind: Channel, Name: "Channel", Args: base.Args}
		switch name {
		case "clone":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: ch}}
		case "send":
			return member{takes: true, kind: memberStd, typ: Type{Kind: FuncT, Name: group},
				sig: methodSig{Params: []Param{{Typ: elem, Take: true}}}}
		case "recv":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}, sig: methodSig{Ret: elem}}
		case "close":
			return member{kind: memberStd, typ: Type{Kind: FuncT, Name: group}}
		}
	}
	return member{}
}

// JsonValueArg names, for the three write members, which incoming position becomes one
// position on the tree. That position takes no annotation - it follows the shape of the argument
// (jsonArg says which shapes count as writable as JSON), and a Json among them is handed over.
// The lowering reads the same table: that position's value becomes a node first.
var JsonValueArg = map[string]int{
	"json.set":       1,
	"json.add":       0,
	"json.insert_at": 1,
}

// jsonArg checks the value position of the three write members: everything writable as JSON
// is accepted, and a Json value transfers ownership via `take`.
func (c *Checker) jsonArg(a ast.Expr) {
	if tk, ok := a.(*ast.Take); ok {
		t := c.infer(tk.What, typeAuto)
		if t.Kind == ErrT {
			return
		}
		if why, ok := c.canBeJson(t, nil, true); !ok {
			c.fail(a.Where(), "cannot convert %s to JSON: %s", t, why)
			return
		}
		if c.facts != nil {
			c.facts.Types[tk] = t
		}
		if c.borrowRead[tk.What] {
			c.fail(tk.Where(), "cannot apply 'take' to a read-only borrow; extract ownership with remove_at, d.take, or j.take")
			return
		}
		if c.takeField(tk.What, t, tk.Where()) {
			return
		}
		if n, ok := tk.What.(*ast.Name); ok {
			c.markMovedTyped(n, t)
			return
		}
		c.fail(tk.Where(), "'take' requires a mutable variable or exclusive class field")
		return
	}
	t := c.infer(a, typeAuto)
	if t.Kind == ErrT {
		return
	}
	if why, ok := c.canBeJson(t, nil, true); !ok {
		c.fail(a.Where(), "cannot convert %s to JSON: %s", t, why)
		return
	}
	if t.Kind == Json {
		c.checkNonTakeExclusive(a, typeJson, false)
		return
	}
	c.refuseNoValue(a, t)
}

// canFromJson validates the explicit target of `json.to_value<T>` and returns the second half
// of the diagnostic for shapes that cannot be read back. It mirrors canBeJson but is stricter
// about dictionary keys: a JSON object key is text, so only string keys have an unambiguous
// reverse mapping. Named references are remembered so a self-referential class does not recurse
// forever during checking.
func (c *Checker) canFromJson(t Type, seen map[string]bool) (string, bool) {
	switch t.Kind {
	case Int, Byte, Float, Bool, Str, Enum:
		return "", true
	case List:
		if len(t.Args) == 0 {
			return "the element type is not known", false
		}
		return c.canFromJson(t.Args[0], seen)
	case Dict:
		if len(t.Args) < 2 {
			return "the key and value types are not known", false
		}
		if t.Args[0].Kind != Str {
			return "a JSON object key is text, so the dict key type must be string", false
		}
		return c.canFromJson(t.Args[1], seen)
	case Struct, Class:
		if seen == nil {
			seen = map[string]bool{}
		}
		if seen[t.Name] {
			return "", true
		}
		seen[t.Name] = true
		lay := c.layout(t.Name)
		if lay == nil {
			return "no field table is available", false
		}
		for _, f := range lay.fields {
			if c.facts != nil && c.facts.IsFieldSkipped(t.Name, f.Name) {
				continue
			}
			if why, ok := c.canFromJson(f.Typ, seen); !ok {
				return fmt.Sprintf("%s field %s cannot be read back: %s", bareName(t.Name), f.Name, why), false
			}
		}
		return "", true
	case TaggedEnum:
		if seen == nil {
			seen = map[string]bool{}
		}
		if seen[t.Name] {
			return "", true
		}
		seen[t.Name] = true
		te, ok := c.taggedEnumInfo(t.Name)
		if !ok {
			return "no variant table is available", false
		}
		for _, v := range te.Variants {
			for _, f := range v.Fields {
				if c.facts != nil && c.facts.IsVariantFieldSkipped(t.Name, v.Name, f.Name) {
					continue
				}
				if why, ok := c.canFromJson(f.Typ, seen); !ok {
					return fmt.Sprintf("%s.%s field %s cannot be read back: %s", bareName(t.Name), v.Name, f.Name, why), false
				}
			}
		}
		return "", true
	case Json:
		return "a Json value is already a tree; use json.parse instead", false
	case Set:
		return "a JSON array cannot be read back into a hashset: hashsets have no defined order", false
	case Bytes:
		return "bytes has no JSON form; decode a base64 string first", false
	case Unicode:
		return "a JSON string can hold more than one code point; read it as string first", false
	case Obj:
		return "object has no declared shape", false
	case Socket, Listener, Process, Thread, HttpStream, FileReader, Channel:
		return "that is an operating-system handle, not a JSON value", false
	case FuncVal:
		return "it is a code entry point, not a JSON value", false
	}
	return "this type has no JSON form", false
}

// canBeJson says whether values of this type go into a Json tree and returns the second half
// of the sentence for the types that do not. Containers are asked one layer in (so
// list<hashset<int>> says where the problem sits); class and struct ask their field tables,
// remembering the names already visited so two classes pointing back at each other cannot loop
// back into themselves. Json is accepted only on the three write members (allowJson);
// json.from_value refuses it - that one is already a tree.
func (c *Checker) canBeJson(t Type, seen map[string]bool, allowJson bool) (string, bool) {
	switch t.Kind {
	case Int, Byte, Float, Bool, Str, Unicode, Enum, Obj:
		return "", true
	case Json:
		if allowJson {
			return "", true
		}
		return "a Json value is already a tree; use j.to_json() to render it as text", false
	case List:
		if len(t.Args) == 0 {
			return "the element type is not known", false
		}
		return c.canBeJson(t.Args[0], seen, false)
	case Set:
		return "type has no defined order; JSON arrays require an ordered element type", false
	case Dict:
		if len(t.Args) < 2 {
			return "the key and value types are not known", false
		}
		if why, ok := c.canBeJson(t.Args[0], seen, false); !ok {
			return "the dict key type cannot be used as a key; " + why, false
		}
		return c.canBeJson(t.Args[1], seen, false)
	case Struct, Class:
		if seen == nil {
			seen = map[string]bool{}
		}
		if seen[t.Name] {
			return "", true
		}
		seen[t.Name] = true
		lay := c.layout(t.Name)
		if lay == nil {
			return "no field table is available", false
		}
		for _, f := range lay.fields {
			if c.facts != nil && c.facts.IsFieldSkipped(t.Name, f.Name) {
				continue
			}
			if why, ok := c.canBeJson(f.Typ, seen, false); !ok {
				return fmt.Sprintf("%s field %s cannot be written: %s", bareName(t.Name), f.Name, why), false
			}
		}
		return "", true
	case TaggedEnum:
		if seen == nil {
			seen = map[string]bool{}
		}
		if seen[t.Name] {
			return "", true
		}
		seen[t.Name] = true
		te, ok := c.taggedEnumInfo(t.Name)
		if !ok {
			return "no variant table is available", false
		}
		for _, v := range te.Variants {
			for _, f := range v.Fields {
				if c.facts != nil && c.facts.IsVariantFieldSkipped(t.Name, v.Name, f.Name) {
					continue
				}
				if why, ok := c.canBeJson(f.Typ, seen, false); !ok {
					return fmt.Sprintf("%s.%s field %s cannot be written: %s", bareName(t.Name), v.Name, f.Name, why), false
				}
			}
		}
		return "", true
	case Bytes:
		return "bytes is contiguous memory and has no JSON representation; encode it with b.to_base64() before serializing", false
	case Socket, Listener, Process, Thread, HttpStream, FileReader, Channel:
		return "that is an operating-system handle, not a value that can be written into the body", false
	case FuncVal:
		return "it is a code entry point, not a displayable value", false
	}
	return "this type has no JSON form", false
}

// JSONBodySlot says this position of this destination is "the body to send": besides a bytes
// block it also takes a Json, and what goes out is the rendered text while the tree keeps every
// position as it was. Only those two http members have a body; http.get has none.
func JSONBodySlot(name string, i int) bool {
	return (name == "http.post" && i == 1) || (name == "http.request" && i == 2)
}

// memberRange pins these three member ranges in the checking phase: who may be sorted, and
// what keys and values hand back. Those are language rules and must not be deferred to the emit
// step, where they would silently be half-done.
func (c *Checker) memberRange(call *ast.Call, m *ast.Member, mm member) {
	// Only the two forms whose left side of the dot is a value: in `console.print` the left side is a group name,
	// and asking exprTypeOf about it would report "there is no name console".
	switch mm.typ.Name {
	case "list.sort":
		recv := c.exprTypeOf(m.What)
		var elem Type
		if len(recv.Args) > 0 {
			elem = recv.Args[0]
		}
		if !sortable(elem) {
			c.fail(call.Where(), "type %s cannot be ordered; ordering is only defined for int, float, byte, unicode and string", elem)
		}
	case "dict.keys", "dict.values":
		recv := c.exprTypeOf(m.What)
		var which Type
		if len(recv.Args) > 0 {
			which = recv.Args[0]
		}
		if mm.typ.Name == "dict.values" && len(recv.Args) > 1 {
			which = recv.Args[1]
		}
		if !entryCopyable(which) {
			c.fail(call.Where(), "cannot produce an owned copy of %s: handing over a %s would create two owners; only value types and text can be copied", which, which)
		}
	case "hashset.union", "hashset.intersect", "hashset.difference",
		"list.slice", "list.to_set", "list.add_all":
		// These six all need a fresh slot in the returned instance, so they share one range: only value types and text can be handed back
		recv := c.exprTypeOf(m.What)
		var elem Type
		if len(recv.Args) > 0 {
			elem = recv.Args[0]
		}
		if !entryCopyable(elem) {
			c.fail(call.Where(), "cannot produce an owned copy of %s: handing over a %s would create two owners; only value types and text can be copied", elem, elem)
		}
	}
}

// sortable looks only at the five types defined for "who may be compared": sorting does not
// invent a second ordering.
func sortable(t Type) bool {
	switch t.Kind {
	case Int, Float, Byte, Unicode, Str:
		return true
	}
	return false
}

// entryCopyable is the two kinds dict.keys and dict.values may hand back: value types and
// text. A struct does not count: copying it whole would also duplicate the handles inside its
// fields, and then two holders would each dismantle the same block.
func entryCopyable(t Type) bool {
	if t.Kind == Str {
		return true
	}
	switch t.Kind {
	case Bool, Int, Float, Byte, Unicode, Enum:
		return true
	}
	return false
}

func (c *Checker) callExprPos(call *ast.Call) ast.Pos { return call.Where() }

// funcValueType computes the type a function has when handed over as a value: the return
// type first, then the parameters in order. A parameter with a default counts in full - a
// function type cannot say "this one may be omitted", so a call through a value must supply it
// too; what defaults save is the direct call's side of the ledger.
// Parameters are unrestricted: an argument is always a read-only borrow, and which function
// ends up receiving it does not change who keeps a copy, so borrowing needs no place in a
// function type. Only the return is checked - text, a container, a handle or a `struct` leaves
// the receiving side unable to work out whether the block was built on the spot, so that is
// refused where the function is defined.
func (c *Checker) funcValueType(fi funcInfo) Type {
	params := make([]Type, 0, len(fi.params))
	takes := make([]bool, 0, len(fi.params))
	for _, p := range fi.params {
		params = append(params, p.Typ)
		takes = append(takes, p.Take)
	}
	if fi.ret.Kind != NoRet && !callPlainValue(fi.ret) {
		c.fail(fi.fn.Where(), "cannot pass %s as a value: it returns %s, and only return types that do not require cleanup are supported",
			fi.fn.NameText, fi.ret)
	}
	return funcTypeOfTake(fi.ret, params, takes)
}

// callPlainValue asks whether passing this type through one call raises any question of
// dismantling it - the six value types that take no part in destruction do not.
func callPlainValue(t Type) bool {
	switch t.Kind {
	case Bool, Int, Float, Byte, Unicode, Enum:
		return true
	}
	return false
}

func (c *Checker) call(call *ast.Call) Type {
	// Member-style call: x.f(...)
	if m, ok := call.Callee.(*ast.Member); ok {
		return c.memberCall(call, m)
	}
	// Group-function style: text.to_int(s), console.print(...), length(a), math.absolute_value(n), throw/exit in statements
	name := ""
	if n, ok := call.Callee.(*ast.Name); ok {
		name = n.Text
	}
	if name == "" {
		c.fail(call.Where(), "callee must be a name or a member access")
		return errType
	}
	// The name holds a function value: this call goes through the address in the value, and arguments and result follow that function type.
	if v, has := c.lookup(name); has && v.typ.Kind == FuncVal {
		c.recordCall(call, CallRef{Kind: CallValue, Func: name, Sig: v.typ})
		return c.valueCall(call, name, v.typ)
	}
	if fi, ok := c.funcs[c.key(name)]; ok && fi.fn != nil {
		c.markUsed(name)
		if len(fi.fn.TypeParams) > 0 {
			var argTypes []Type
			if call.TypeArgs == nil {
				argTypes = c.inferOrderedArgTypes(call, fi.fn.Params)
			}
			inst, ok := c.instantiateCallable(fi.file, fi.key, fi.fn, nil, "", call.TypeArgs, argTypes, call.Where())
			if !ok {
				return errType
			}
			return c.finishUserCall(call, CallRef{Kind: CallUser, Func: inst.key}, inst, name)
		}
		// Record the canonical name at the definition site: `import { f as g }` and package-internal names must not give one function body two IR names.
		return c.finishUserCall(call, CallRef{Kind: CallUser, Func: fi.key}, c.funcSig(c.key(name), fi), name)
	}
	if t, ok := stdFunc(name); ok {
		c.recordCall(call, CallRef{Kind: CallStd, Std: name})
		return c.stdCall(call, name, t)
	}
	if _, _, isType := c.typeNameFor(name, call.Where()); isType {
		c.fail(call.Where(), "%s is a type name; use new to construct a value", name)
		return errType
	}
	c.fail(call.Where(), "undefined function '%s'", name)
	return errType
}

// pkgMember recognises the dot in `a.make` and `a.Pair`: the left side is a package alias
// bound in this file, the right side must be something that package exported. A function returns
// memberPkgFunc and an exported const returns memberPkgConst; a type is not usable on this side
// (a position that wants a type takes the two-name branch in resolveType).
func (c *Checker) pkgMember(m *ast.Member, pkgName, root string) (member, bool) {
	fi, ti, found, exported := c.pkgExported(root, m.NameText)
	if !found {
		// If it is neither a function nor a type, check whether it is a number exported by that package.
		if tv, isVal := c.topVals[qualKey(root, m.NameText)]; isVal {
			return c.pkgValue(m, pkgName, tv)
		}
	}
	if !c.pkgSay(m.Where(), pkgName, m.NameText, found, exported) {
		return member{}, false
	}
	c.usedPkg[pkgName] = true
	if ti != nil {
		// Same rule as writing a type name directly: constructing a value needs `new`; only a type position counts as a type.
		c.fail(m.Where(), "%s is a type name; use new to construct a value", m.NameText)
		return member{}, false
	}
	return member{kind: memberPkgFunc, typ: Type{Kind: FuncT, Name: m.NameText}, fi: fi, owner: pkgName}, true
}

// pkgValue handles the `greet.LIMIT` read: only an exported const may be read. An `export
// shared` name is never handed outside the package: it is shared only among the files of its own
// package, and reading it would add a second holder while writing it would need an answer to
// "who owns the value written in from outside" - neither exists, so a package that wants to
// expose that state returns it through a function. A name without export gets the same sentence
// functions and types get. The declaration node is recorded because static slots are laid out
// per node, and that node is the only handle the backend has on the slot.
func (c *Checker) pkgValue(m *ast.Member, pkgName string, tv TopValue) (member, bool) {
	if !tv.Export {
		c.fail(m.Where(), "%s member %s is not exported; packages only expose exported members", pkgName, m.NameText)
		return member{}, false
	}
	if tv.Shared {
		c.fail(m.Where(), "%s member %s is 'export shared': it is shared only inside the package and cannot be read outside", pkgName, m.NameText)
		return member{}, false
	}
	c.usedPkg[pkgName] = true
	if c.facts != nil {
		c.facts.PkgValues[m] = tv.Decl
	}
	return member{kind: memberPkgConst, typ: tv.Typ, owner: pkgName}, true
}

// pkgConstRead recognises that a `.name` reads a const some package exported, and returns
// the text as written (`greet.LIMIT`). The increment check refuses the spelling itself, and
// facts is nil on the `nf check` path, so this asks the name tables again instead of reading
// the PkgValues record.
func (c *Checker) pkgConstRead(e ast.Expr) (string, bool) {
	m, ok := e.(*ast.Member)
	if !ok {
		return "", false
	}
	n, ok := m.What.(*ast.Name)
	if !ok {
		return "", false
	}
	b, isPkg := c.packages[n.Text]
	if !isPkg {
		return "", false
	}
	tv, isVal := c.topVals[qualKey(b.root, m.NameText)]
	if !isVal || !tv.Export || tv.Shared {
		return "", false
	}
	return n.Text + "." + m.NameText, true
}

func (c *Checker) memberCall(call *ast.Call, m *ast.Member) Type {
	mm, ok := c.memberOf(m)
	if !ok {
		return errType
	}
	switch mm.kind {
	case memberPkgFunc:
		// A function from another package follows the same ledger as one called by name: arguments, handover, and whether the callee carries anything away.
		// The signature is computed on demand: checking walks files in load order, the entry file runs first, and the package file's funcInfo has not been computed yet.
		// The call records the canonical name at the definition site (including the package root); the IR name emitted by the backend is the same.
		if mm.fi.fn != nil && len(mm.fi.fn.TypeParams) > 0 {
			var argTypes []Type
			if call.TypeArgs == nil {
				argTypes = c.inferOrderedArgTypes(call, mm.fi.fn.Params)
			}
			inst, ok := c.instantiateCallable(mm.fi.file, mm.fi.key, mm.fi.fn, nil, "", call.TypeArgs, argTypes, call.Where())
			if !ok {
				return errType
			}
			return c.finishUserCall(call, CallRef{Kind: CallUser, Func: inst.key}, inst, m.NameText)
		}
		return c.finishUserCall(call, CallRef{Kind: CallUser, Func: mm.fi.key}, c.funcSig(mm.fi.key, *mm.fi), m.NameText)
	case memberMethod:
		recv := c.exprTypeOf(m.What)
		if len(mm.sig.TypeParams) > 0 {
			var outer map[string]Type
			file := c.file
			if ti, ok := c.types[recv.Name]; ok {
				outer = ti.env
				file = ti.file
			}
			var argTypes []Type
			if call.TypeArgs == nil {
				argTypes = c.inferOrderedArgTypes(call, mm.sig.Tmpl.Params)
			}
			inst, ok := c.instantiateCallable(file, recv.Name+"."+m.NameText, mm.sig.Tmpl, outer, recv.Name,
				call.TypeArgs, argTypes, call.Where())
			if !ok {
				return errType
			}
			return c.finishUserCall(call, CallRef{Kind: CallUser, Func: inst.key, Recv: recv}, inst, m.NameText)
		}
		slotForArg, argForSlot, _ := c.resolveCallArgs(call, mm.sig.Name, mm.sig.Params, "", false)
		var argOrder []int
		if len(call.ArgNames) > 0 {
			argOrder = argForSlot
		}
		c.checkCallTakeOverlap(call, m.What)
		c.recordCall(call, CallRef{Kind: CallUser, Func: recv.Name + "." + m.NameText, Recv: recv, ArgOrder: argOrder})
		for i, a := range call.Args {
			j := slotForArg[i]
			if j >= 0 && j < len(mm.sig.Params) {
				c.arg(a, mm.sig.Params[j].Typ, mm.sig.Params[j])
			}
		}
		return mm.sig.Ret
	case memberStd:
		if mm.typ.Name == "json.to_value" {
			if len(call.TypeArgs) != 1 {
				c.fail(call.Where(), "json.to_value requires exactly one explicit type argument, got %d", len(call.TypeArgs))
				return errType
			}
			target := c.resolveType(call.TypeArgs[0], call.Where())
			if why, ok := c.canFromJson(target, nil); !ok {
				c.fail(call.Where(), "cannot read %s from JSON: %s", target, why)
				return errType
			}
			slotForArg, argForSlot, _ := c.resolveCallArgs(call, mm.typ.Name, []Param{{Typ: typeJson}}, mm.typ.Name, false)
			var argOrder []int
			if len(call.ArgNames) > 0 {
				argOrder = argForSlot
			}
			if len(call.Args) > 0 && slotForArg[0] == 0 {
				c.argBorrow(call.Args[0], typeJson)
			}
			c.recordCall(call, CallRef{Kind: CallStd, Std: mm.typ.Name, Type: target, ArgOrder: argOrder})
			return target
		}
		if mm.typ.Name == "json.schema" {
			if len(call.TypeArgs) != 1 {
				c.fail(call.Where(), "json.schema requires exactly one explicit type argument, got %d", len(call.TypeArgs))
				return errType
			}
			if len(call.Args) != 0 {
				c.fail(call.Where(), "json.schema takes no arguments, got %d", len(call.Args))
				return errType
			}
			target := c.resolveType(call.TypeArgs[0], call.Where())
			if why, ok := c.canFromJson(target, nil); !ok {
				c.fail(call.Where(), "cannot generate JSON schema for %s: %s", target, why)
				return errType
			}
			c.recordCall(call, CallRef{Kind: CallStd, Std: mm.typ.Name, Type: target})
			return typeStr
		}
		if mm.typ.Name == "channel.new" {
			if len(call.TypeArgs) != 1 {
				c.fail(call.Where(), "channel.new requires exactly one explicit type argument, got %d", len(call.TypeArgs))
				return errType
			}
			target := c.resolveType(call.TypeArgs[0], call.Where())
			c.checkThreadArg(target, call.Where())
			slotForArg, argForSlot, _ := c.resolveCallArgs(call, mm.typ.Name, []Param{{Typ: typeInt}}, mm.typ.Name, false)
			var argOrder []int
			if len(call.ArgNames) > 0 {
				argOrder = argForSlot
			}
			if len(call.Args) > 0 && slotForArg[0] == 0 {
				c.argBorrow(call.Args[0], typeInt)
			}
			c.recordCall(call, CallRef{Kind: CallStd, Std: mm.typ.Name, Type: target, ArgOrder: argOrder})
			return Type{Kind: Channel, Name: "Channel", Args: []Type{target}}
		}
		if mm.typ.Name == "dict.take" && mm.sig.Ret.ByValue() {
			// What is handed over here is the holding at that position. The copying form does not ask: a read puts it straight into your own hands,
			// and what is in the bucket already belongs to the container. If that record is absent, write `remove`.
			c.fail(call.Where(), "%s is copied on read and needs no extraction; use remove to delete the entry", mm.sig.Ret)
			return errType
		}
		if mm.typ.Name == "thread.start" {
			// The return type of this member follows the return type of the first argument's function; the generic path cannot work it out
			// (threadStart in thread.go checks both positions itself).
			if len(call.ArgNames) == 0 {
				c.recordCall(call, CallRef{Kind: CallStd, Std: mm.typ.Name})
				return c.threadStart(call)
			}
			_, argForSlot, ok := c.resolveCallArgs(call, mm.typ.Name, []Param{{Typ: Type{Kind: ErrT}}, {Typ: Type{Kind: ErrT}}}, mm.typ.Name, false)
			c.recordCall(call, CallRef{Kind: CallStd, Std: mm.typ.Name, ArgOrder: argForSlot})
			if !ok {
				return errType
			}
			return c.threadStartOrdered(call, argForSlot)
		}
		var slotForArg, argForSlot []int
		if mm.sig.VarArg {
			if len(call.ArgNames) > 0 {
				for i, nm := range call.ArgNames {
					if nm != "" {
						pos := call.Args[i].Where()
						if i < len(call.ArgNamePos) && call.ArgNamePos[i].Line > 0 {
							pos = call.ArgNamePos[i]
						}
						c.fail(pos, "variadic function '%s' does not support named arguments", mm.typ.Name)
					}
				}
			}
		} else {
			slotForArg, argForSlot, _ = c.resolveCallArgs(call, m.NameText, mm.sig.Params, mm.typ.Name, false)
		}
		var argOrder []int
		if len(call.ArgNames) > 0 {
			argOrder = argForSlot
		}
		c.checkCallTakeOverlap(call, m.What)
		c.recordCall(call, CallRef{Kind: CallStd, Std: mm.typ.Name, ArgOrder: argOrder})
		var got []Type
		if !mm.sig.VarArg {
			got = make([]Type, len(mm.sig.Params))
		}
		for i, a := range call.Args {
			if mm.sig.VarArg {
				if tk, ok := a.(*ast.Take); ok {
					c.fail(tk.Where(), "parameter does not take ownership; remove 'take'")
					a = tk.What
				}
				t := c.expr(a)
				if t.Kind == Null {
					c.fail(a.Where(), bareNullMsg)
				}
				if t.Kind == FuncVal {
					c.fail(a.Where(), "function values cannot be printed: they are code entry points, not displayable values")
				}
				if t.Kind != FuncVal && t.HasFuncInside() {
					c.fail(a.Where(), "cannot print %s containing a function value: function values are entry addresses, not displayable values", t)
				}
				c.refuseNoValue(a, t)
				continue
			}
			j := slotForArg[i]
			if j >= 0 && j < len(mm.sig.Params) {
				if slot, ok := JsonValueArg[mm.typ.Name]; ok && j == slot {
					c.jsonArg(a)
					got[j] = typeJson
					continue
				}
				if mm.takes || (mm.takesVal && j == len(mm.sig.Params)-1) {
					tp := mm.sig.Params[j]
					tp.Take = true
					c.arg(a, tp.Typ, tp)
					got[j] = tp.Typ
				} else {
					p := mm.sig.Params[j].Typ
					if JSONBodySlot(mm.typ.Name, j) {
						if tk, ok := a.(*ast.Take); ok {
							c.fail(tk.Where(), "parameter does not take ownership; remove 'take'")
							a = tk.What
						}
						if c.exprTypeOf(a).Kind == Json {
							got[j] = c.exprExpected(a, typeJson)
							continue
						}
					}
					t := c.argBorrow(a, p)
					if p.Kind == ErrT && t.Kind == Null {
						c.fail(a.Where(), bareNullMsg)
					}
					if p.Kind == ErrT {
						c.refuseNoValue(a, t)
					}
					if p.Kind == ErrT && t.Kind == Str && mm.typ.Name == "number.to_string" {
						c.fail(a.Where(), "number.to_string does not accept string: text is already text and would only be copied")
					}
					if mm.typ.Name == "json.from_value" && t.Kind != ErrT {
						if t.Kind == Json {
							c.fail(a.Where(), "a Json value is already a tree; use j.to_json() to render it as text")
						} else if why, ok := c.canBeJson(t, nil, false); !ok {
							c.fail(a.Where(), "cannot convert %s to JSON: %s", t, why)
						}
					}
					got[j] = t
				}
			}
		}
		if !mm.sig.VarArg {
			// Trim trailing omitted optional entries from got so polyReturn checks match supplied count.
			nGot := 0
			for j := range got {
				if j < len(argForSlot) && argForSlot[j] >= 0 {
					nGot = j + 1
				}
			}
			got = got[:nGot]
		}
		c.checkRadixOrdered(call, mm.typ.Name, argForSlot)
		c.memberRange(call, m, mm)
		if mm.sig.Poly != 0 {
			return c.polyReturn(call, mm.typ.Name, mm.sig.Poly, got)
		}
		if !mm.sig.Ret.ByValue() && readsPosition(mm.typ.Name) {
			c.borrowRead[call] = true
		}
		if mm.sig.Ret.Kind != 0 {
			return mm.sig.Ret
		}
		return Type{Kind: NoRet}
	case memberField:
		// The field holds a function value: the call goes through that address, exactly as for a name.
		if ft := c.exprTypeOf(m); ft.Kind == FuncVal {
			c.recordCall(call, CallRef{Kind: CallValue, Func: m.NameText, Sig: ft})
			return c.valueCall(call, m.NameText, ft)
		}
		c.fail(call.Where(), "%s is a field and cannot be called", m.NameText)
	case memberEnumCtor:
		params := make([]Param, 0, len(mm.variant.Fields))
		for _, f := range mm.variant.Fields {
			params = append(params, Param{Name: f.Name, Typ: f.Typ})
		}
		slotForArg, argForSlot, _ := c.resolveCallArgs(call, bareName(mm.owner)+"."+mm.variant.Name, params, "", false)
		var argOrder []int
		if len(call.ArgNames) > 0 {
			argOrder = argForSlot
		}
		c.checkCallTakeOverlap(call, nil)
		c.recordCall(call, CallRef{Kind: CallEnumCtor, Func: mm.owner + "." + mm.variant.Name, Type: mm.typ, ArgOrder: argOrder})
		for i, a := range call.Args {
			j := slotForArg[i]
			if j >= 0 && j < len(params) {
				c.checkValueTransfer(a, params[j].Typ, false)
			}
		}
		return mm.typ
	case memberEnumValue:
		if mm.typ.Kind == TaggedEnum {
			c.fail(call.Where(), "unit variant '%s.%s' takes no arguments and cannot be called", bareName(mm.typ.Name), m.NameText)
			return errType
		}
		c.fail(call.Where(), "%s is an enum member and cannot be called", m.NameText)
	case memberPkgConst:
		c.fail(call.Where(), "%s is a package-exported number and cannot be called", m.NameText)
	}
	return errType
}

// arg checks one argument according to whether parameter p is declared `take` or borrowed.
func (c *Checker) arg(a ast.Expr, want Type, p Param) {
	if p.Take {
		c.checkTakeParamArg(a, want)
		return
	}
	c.checkBorrowParamArg(a, want)
}

// argBorrow checks a read-only borrow parameter and rejects stray `take`.
func (c *Checker) argBorrow(a ast.Expr, want Type) Type {
	if tk, ok := a.(*ast.Take); ok {
		c.fail(tk.Where(), "parameter does not take ownership; remove 'take'")
		return c.exprExpected(tk.What, want)
	}
	return c.exprExpected(a, want)
}

// omitsOnlyDefaults says whether every parameter this call left out carries a default.
// Omitting arguments is legal only when all the omitted ones have defaults; supplying extra is
// never allowed (each site's "takes exactly N arguments" rule handles that).
func omitsOnlyDefaults(args []ast.Expr, params []Param) bool {
	if len(args) > len(params) {
		return false
	}
	for i := len(args); i < len(params); i++ {
		if params[i].Default == nil {
			return false
		}
	}
	return true
}

// resolveCallArgs maps source-order call arguments (positional and optional trailing named
// arguments) to formal parameter indices while preserving exact error messages for
// positional-only calls.
func (c *Checker) resolveCallArgs(call *ast.Call, calleeName string, params []Param, stdKey string, isFunc bool) (slotForArg []int, argForSlot []int, ok bool) {
	slotForArg = make([]int, len(call.Args))
	for i := range slotForArg {
		slotForArg[i] = -1
	}
	argForSlot = make([]int, len(params))
	for j := range argForSlot {
		argForSlot[j] = -1
	}
	ok = true
	if len(call.ArgNames) == 0 {
		for i := range call.Args {
			if i < len(params) {
				slotForArg[i] = i
				argForSlot[i] = i
			}
		}
		if !omitsOnlyDefaults(call.Args, params) {
			if isFunc {
				if len(call.Args) < len(params) {
					c.fail(call.Where(), "%s requires %d argument(s), got %d", calleeName, len(params), len(call.Args))
				} else {
					c.fail(call.Where(), "%s accepts %d argument(s), got %d", calleeName, len(params), len(call.Args))
				}
			} else {
				c.fail(call.Where(), "%s takes %d argument(s), got %d", calleeName, len(params), len(call.Args))
			}
			ok = false
		}
		return slotForArg, argForSlot, ok
	}

	seenNamed := false
	for i, a := range call.Args {
		name := ""
		if i < len(call.ArgNames) {
			name = call.ArgNames[i]
		}
		if name == "" {
			if seenNamed {
				c.fail(a.Where(), "positional argument cannot follow a named argument")
				ok = false
				continue
			}
			if i >= len(params) {
				if isFunc {
					c.fail(call.Where(), "%s accepts %d argument(s), got %d", calleeName, len(params), len(call.Args))
				} else {
					c.fail(call.Where(), "%s takes %d argument(s), got %d", calleeName, len(params), len(call.Args))
				}
				ok = false
				continue
			}
			slotForArg[i] = i
			argForSlot[i] = i
			continue
		}
		seenNamed = true
		pos := a.Where()
		if i < len(call.ArgNamePos) && call.ArgNamePos[i].Line > 0 {
			pos = call.ArgNamePos[i]
		}
		matched := -1
		for j, p := range params {
			pName := p.Name
			if pName == "" && stdKey != "" {
				pName = stdParamName(stdKey, j)
			}
			if pName == name {
				matched = j
				break
			}
		}
		if matched < 0 {
			c.fail(pos, "unknown parameter '%s' in call to '%s'", name, calleeName)
			ok = false
			continue
		}
		if argForSlot[matched] != -1 {
			c.fail(pos, "duplicate argument for parameter '%s'", name)
			ok = false
			continue
		}
		slotForArg[i] = matched
		argForSlot[matched] = i
	}
	for j, p := range params {
		if argForSlot[j] == -1 && p.Default == nil {
			pName := p.Name
			if pName == "" && stdKey != "" {
				pName = stdParamName(stdKey, j)
			}
			c.fail(call.Where(), "missing required argument '%s' in call to '%s'", pName, calleeName)
			ok = false
		}
	}
	return slotForArg, argForSlot, ok
}

// inferOrderedArgTypes evaluates call.Args in strict source order and maps their inferred
// types into formal parameter slots for generic type inference.
func (c *Checker) inferOrderedArgTypes(call *ast.Call, tmplParams []*ast.Param) []Type {
	inferArg := func(a ast.Expr) Type {
		if tk, ok := a.(*ast.Take); ok {
			return c.expr(tk.What)
		}
		return c.expr(a)
	}
	if len(call.ArgNames) == 0 {
		out := make([]Type, len(call.Args))
		for i, a := range call.Args {
			out[i] = inferArg(a)
		}
		return out
	}
	raw := make([]Type, len(call.Args))
	for i, a := range call.Args {
		raw[i] = inferArg(a)
	}
	out := make([]Type, len(tmplParams))
	seenNamed := false
	for i := range call.Args {
		name := ""
		if i < len(call.ArgNames) {
			name = call.ArgNames[i]
		}
		if name == "" {
			if !seenNamed && i < len(tmplParams) {
				out[i] = raw[i]
			}
			continue
		}
		seenNamed = true
		for j, p := range tmplParams {
			if p.NameText == name {
				out[j] = raw[i]
				break
			}
		}
	}
	return out
}

func (c *Checker) finishUserCall(call *ast.Call, ref CallRef, fi funcInfo, name string) Type {
	slotForArg, argForSlot, _ := c.resolveCallArgs(call, name, fi.params, "", true)
	if len(call.ArgNames) > 0 {
		ref.ArgOrder = argForSlot
	}
	var recv ast.Expr
	if ref.Recv.Name != "" {
		if m, ok := call.Callee.(*ast.Member); ok {
			recv = m.What
		}
	}
	c.checkCallTakeOverlap(call, recv)
	c.recordCall(call, ref)
	for i, a := range call.Args {
		j := slotForArg[i]
		if j >= 0 && j < len(fi.params) {
			c.arg(a, fi.params[j].Typ, fi.params[j])
		}
	}
	return fi.ret
}

func (c *Checker) userCall(call *ast.Call, fi funcInfo, name string) Type {
	return c.finishUserCall(call, CallRef{Kind: CallUser, Func: fi.key}, fi, name)
}

// valueCall checks one call made through a function value: the number of arguments, their
// types and the borrow layer all follow the function type held by the name. An argument in a
// borrowed position is read once and its name stays usable; every other position is the same
// rule as calling that function by name - hand it over and the name is void.
func (c *Checker) valueCall(call *ast.Call, name string, fv Type) Type {
	if len(call.ArgNames) > 0 {
		for i, nm := range call.ArgNames {
			if nm != "" {
				pos := call.Args[i].Where()
				if i < len(call.ArgNamePos) && call.ArgNamePos[i].Line > 0 {
					pos = call.ArgNamePos[i]
				}
				c.fail(pos, "function values do not support named arguments")
			}
		}
	}
	n := len(fv.Args) - 1
	if len(call.Args) < n {
		c.fail(call.Where(), "%s requires %d argument(s), got %d", name, n, len(call.Args))
		return funcRetOf(fv)
	}
	if len(call.Args) > n {
		c.fail(call.Where(), "%s accepts %d argument(s), got %d", name, n, len(call.Args))
		return funcRetOf(fv)
	}
	c.checkCallTakeOverlap(call, nil)
	c.expr(call.Callee)
	for i, a := range call.Args {
		if fv.paramTake(i) {
			c.checkTakeParamArg(a, fv.Args[i+1])
		} else {
			c.checkBorrowParamArg(a, fv.Args[i+1])
		}
	}
	return funcRetOf(fv)
}

func (c *Checker) memberOfCallArg(a ast.Expr) bool {
	_, ok := a.(*ast.Member)
	return ok
}

// throwLike checks `throw (code, message)` and `exit (code, message)`. Code ranges: 0-9999
// belong to the program, 10000 and up belong to the language. The two-band split is what makes
// `exit (0, "...")` - leaving a sentence and exiting normally - possible; 0 is not in the
// language's band. Only literals are judged: the checker cannot see a variable's value, so this
// check skips variables.
func (c *Checker) throwLike(at ast.Pos, code, msg ast.Expr, what string) {
	c.exprExpected(code, typeInt)
	c.exprExpected(msg, typeStr)
	if lit, ok := code.(*ast.Lit); ok && lit.Kind == "int" {
		if lit.Value < 0 || lit.Value > 9999 {
			if what == "throw" {
				c.fail(at, "throw codes must be between 0 and 9999, %d is in the language-reserved range (10000 and above)", lit.Value)
			} else {
				c.fail(at, "exit codes must be between 0 and 9999, %d is in the language-reserved range (10000 and above)", lit.Value)
			}
		}
	}
}

func (c *Checker) indexExpr(ix *ast.Index) Type {
	base := c.exprTypeOf(ix.What)
	switch base.Kind {
	case List:
		c.exprExpected(ix.At, typeInt)
		return c.takeOut(base, ix)
	case Dict:
		c.exprExpected(ix.At, base.Args[0])
		return c.takeOut(base, ix)
	case Set:
		c.fail(ix.Where(), "hashset cannot be indexed; use s.contains(v) to test membership")
		return errType
	case Str:
		c.exprExpected(ix.At, typeInt)
		return typeUnicode
	case Bytes:
		// Byte slot i of `bytes` is the byte itself; out-of-bounds handling follows the container rule (error 10031).
		// This category has only read and write, no "read away" ledger - what the slot holds is a value type.
		c.exprExpected(ix.At, typeInt)
		return typeByte
	case Json:
		// Reading one position of a tree yields a read-only borrow, the same ledger as a
		// container position; keeping it goes through `take` and `take_at`. A text key reads an
		// object and an integer reads an array; which one is decided by the key's own type.
		switch c.exprTypeOf(ix.At).Kind {
		case Int:
			c.exprExpected(ix.At, typeInt)
		case Str:
			c.exprExpected(ix.At, typeStr)
		default:
			c.exprExpected(ix.At, typeInt)
		}
		c.borrowRead[ix] = true
		return typeJson
	case ErrT:
		return errType
	}
	c.fail(ix.Where(), "%s cannot be indexed", base)
	return errType
}

// takeOut reads one position of a container. When the position holds a reference type the
// read does NOT take it away: the position keeps its value, and what the read yields is
// registered as a read-only borrow, which the four places that would take it over (into a name,
// into a container position, into a parameter that keeps it, into a box) refuse. A value type is
// an ordinary copy and is not registered. Reading through a name that already handed itself over
// is still refused: that container no longer belongs to this name.
func (c *Checker) takeOut(base Type, ix *ast.Index) Type {
	elem := base.Args[len(base.Args)-1]
	if !elem.ByValue() {
		c.borrowRead[ix] = true
	}
	if m, ok := ix.What.(*ast.Member); ok {
		if b, ok := c.lookupOf(m); ok && c.moved[b].moved {
			return errType
		}
	}
	return elem
}

func (c *Checker) lookupOf(m *ast.Member) (string, bool) {
	if n, ok := m.What.(*ast.Name); ok {
		info := c.moved[n.Text]
		return n.Text, info.moved
	}
	return "", false
}

func (c *Checker) convert(cv *ast.Convert) Type {
	tk, hasTake := cv.What.(*ast.Take)
	inner := cv.What
	if hasTake {
		inner = tk.What
	}
	from := c.expr(inner)
	if hasTake && c.facts != nil && from.Kind != ErrT {
		c.facts.Types[tk] = from
	}
	to := c.resolveType(cv.Typ, cv.Where())
	if to.Kind == Iface {
		c.fail(cv.Where(), "interface %s cannot be used as a concrete value or variable type", bareName(to.Name))
		return errType
	}
	if to.Kind == Str && from.Kind != Str {
		c.fail(cv.Where(), "as cannot convert between text and non-text; use number.to_string to produce text and text.to_int to parse a number")
		return errType
	}
	if from.Kind == Str && to.Kind != Str {
		c.fail(cv.Where(), "as cannot convert between text and non-text; use number.to_string to produce text and text.to_int to parse a number")
		return errType
	}
	if to.Kind == Obj {
		if from.Kind == Null {
			c.fail(cv.Where(), "null cannot be boxed: boxing stores a value, and a null handle has none")
			return errType
		}
		if from.Kind == FuncVal {
			c.fail(cv.Where(), "cannot box %s: boxed values need a runtime type tag, which function values do not have", from)
			return errType
		}
		if from.Kind == List || from.Kind == Dict || from.Kind == Set || from.Kind == Json || from.Kind == Bytes || from.Kind == TaggedEnum || IsSystemHandle(from.Kind) {
			c.fail(cv.Where(), "cannot box %s: a box holds class, struct, or value types; store each value separately", from)
			return errType
		}
		if from.Kind == Obj {
			c.fail(cv.Where(), "%s is already boxed and does not need boxing again", from)
			return errType
		}
		if c.inTypeTest {
			if hasTake {
				c.fail(tk.Where(), "'take' is only allowed when transferring ownership")
			}
			return to
		}
		if hasTake {
			if c.borrowRead[inner] {
				c.fail(tk.Where(), "cannot apply 'take' to a read-only borrow; extract ownership with remove_at, d.take, or j.take")
				return to
			}
			if !c.takeField(inner, from, tk.Where()) {
				if n, ok := inner.(*ast.Name); ok {
					c.markMovedTyped(n, from)
				} else {
					c.fail(tk.Where(), "'take' requires a mutable variable or exclusive class field")
				}
			}
			return to
		}
		if c.isReadBorrow(inner) && !from.ByValue() {
			c.borrowRead[cv] = true
			return to
		}
		if isExclusiveType(from) {
			c.checkNonTakeExclusive(inner, from, false)
		}
		return to
	}
	if from.Kind == Obj {
		if to.Kind == List || to.Kind == Dict || to.Kind == Set || to.Kind == Json || to.Kind == Bytes || to.Kind == TaggedEnum || IsSystemHandle(to.Kind) || to.Kind == FuncVal {
			c.fail(cv.Where(), "a box cannot contain %s: it cannot be boxed or unboxed", to)
			return errType
		}
		if hasTake {
			if c.borrowRead[inner] {
				c.fail(tk.Where(), "cannot apply 'take' to a read-only borrow; extract ownership with remove_at, d.take, or j.take")
				return to
			}
			if !c.takeField(inner, from, tk.Where()) {
				if n, ok := inner.(*ast.Name); ok {
					c.markMovedTyped(n, from)
				} else {
					c.fail(tk.Where(), "'take' requires a mutable variable or exclusive class field")
				}
			}
			return to
		}
		if c.isReadBorrow(inner) {
			c.borrowRead[cv] = true
			return to
		}
		if to.Kind == Class || to.Kind == Struct {
			c.checkNonTakeExclusive(inner, from, false)
		}
		return to
	}
	if hasTake {
		c.fail(tk.Where(), "'take' is only allowed when transferring ownership")
	}
	if enumConvert(from, to) {
		return to
	}
	if !sameType(from, to) && !numericConvert(from, to) && !unicodeConvert(from, to) {
		c.fail(cv.Where(), "cannot convert %s to %s with as", from, to)
		return errType
	}
	// `as byte` on a literal is rejected at compile time: that number is already fixed, so there is no need to defer it to runtime.
	// A computed value takes the other path - the backend checks the range at that point and throws on overflow (same diagnostic as the byte literal rule).
	if to.Kind == Byte {
		if lit, ok := cv.What.(*ast.Lit); ok && lit.Kind == "int" && (lit.Value < 0 || lit.Value > 255) {
			c.fail(cv.Where(), "byte can only hold 0-255, got %d", lit.Value)
			return errType
		}
	}
	return to
}

// enumConvert is the one-way conversion: an enum may `as int` to get its number, never the
// reverse. It exists only to name error codes; enums still take part in no arithmetic.
func enumConvert(from, to Type) bool {
	return from.Kind == Enum && to.Kind == Int
}

func numericConvert(from, to Type) bool {
	num := func(k Kind) bool { return k == Int || k == Float || k == Byte }
	return num(from.Kind) && num(to.Kind)
}

func unicodeConvert(from, to Type) bool {
	return (from.Kind == Unicode && to.Kind == Int) || (from.Kind == Int && to.Kind == Unicode)
}

func (c *Checker) testExpr(t *ast.Test) Type {
	// Asking a type question leaves positions alone - the half being asked takes no entry in
	// the handover ledger (the reason is at the top of markFieldTaken).
	was := c.inTypeTest
	c.inTypeTest = true
	from := c.expr(t.What)
	c.inTypeTest = was
	to := c.resolveType(t.Typ, t.Where())
	if c.facts != nil {
		// The result type is always boolean; what the backend needs is "which type was asked about", so it is recorded separately.
		c.facts.Tests[t] = to
	}
	if to.Kind == Iface {
		c.fail(t.Where(), "interface %s cannot be used as a concrete value", bareName(to.Name))
	}
	// `is` asks "which instance is the value in the box". Containers, Json and bytes cannot be boxed,
	// so there is nothing to answer - previously `j is Json` passed checking and failed in the backend with "type tag not laid out".
	if to.Kind == List || to.Kind == Dict || to.Kind == Set || to.Kind == Json || to.Kind == Bytes || IsSystemHandle(to.Kind) {
		c.fail(t.Where(), "the right operand of is must be a type that can be stored in a box")
		return typeBool
	}
	if to.Kind == ErrT || from.Kind == ErrT {
		return typeBool
	}
	if from.ByValue() || from.Kind == Str {
		c.fail(t.Where(), "is only tests values in reference storage; %s does not need this test", from)
	} else if from.Kind != Obj && !sameType(from, to) && (to.Kind != Class && to.Kind != Struct) {
		c.fail(t.Where(), "the right operand of is must be a type that can be stored in a box")
	} else if from.Kind != Obj && to.Kind != Obj && !sameType(from, to) {
		c.fail(t.Where(), "impossible type check: %s cannot be %s", from, to)
	}
	if to.Kind == Iface {
		return typeBool
	}
	return typeBool
}

func (c *Checker) structLit(sl *ast.StructLit) Type {
	if len(sl.TypeArgs) > 0 {
		// `Pnt<int>{x: 1}`: the name and the types inside the angle brackets go to resolveType together,
		// which decides whether an instance is needed, checks the count, and validates the supplied types.
		// `Pnt<int>{x: 1}` sends the name and its bracketed types to resolveType together:
		// whether an instance must be created, whether the count matches and whether a filled-in
		// type may be used are all answered there.
		t := c.resolveType(&ast.NamedType{Pos: sl.Pos, Name: sl.Type, Args: sl.TypeArgs}, sl.Where())
		if t.Kind == ErrT {
			return errType
		}
		if t.Kind != Struct {
			c.fail(sl.Where(), "%s is a class; construct it with new %s{...}", t, t)
			return errType
		}
		return c.structFields(sl, t.Name, t)
	}
	name, info, ok := c.typeNameFor(sl.Type, sl.Where())
	if !ok {
		c.fail(sl.Where(), "undefined type '%s'", sl.Type)
		return errType
	}
	if info.kind == Class {
		c.fail(sl.Where(), "%s is a class; construct it with new %s{...}", bareName(name), bareName(name))
		return errType
	}
	if info.kind == Iface {
		c.fail(sl.Where(), "%s is an interface and cannot be instantiated", bareName(name))
		return errType
	}
	if info.kind == Enum {
		c.fail(sl.Where(), "%s is an enum; access members as %s.member", bareName(name), bareName(name))
		return errType
	}
	if len(info.typeParams) > 0 {
		// A generic template is not a type and cannot construct a value: this writes `Pnt{...}` and is missing the angle brackets.
		// A template is not a type and builds no value: this sentence writes `Pnt{...}` and is
		// missing exactly the pair of angle brackets.
		c.fail(sl.Where(), "%s requires %d type argument(s), got %d", sl.Type, len(info.typeParams), 0)
		return errType
	}
	t := Type{Kind: Struct, Name: name}
	return c.structFields(sl, name, t)
}

// structFields checks the fields a struct literal lists: whether the names exist, whether
// the values match, and whether every field was given. Ordinary types and generic instances
// share this stretch; the only difference is that name is the instance's canonical name
// (`Pnt<int>`).
func (c *Checker) structFields(sl *ast.StructLit, name string, t Type) Type {
	lay := c.layout(name)
	if lay == nil {
		c.fail(sl.Where(), "undefined type '%s'", name)
		return errType
	}
	seen := map[string]bool{}
	for _, f := range sl.Fields {
		if seen[f.NameText] {
			c.fail(f.Pos, "duplicate field '%s'", f.NameText)
		}
		seen[f.NameText] = true
		var want *field
		for i := range lay.fields {
			if lay.fields[i].Name == f.NameText {
				want = &lay.fields[i]
			}
		}
		if want == nil {
			c.fail(f.Pos, "type %s has no field %s", name, f.NameText)
			continue
		}
		c.exprExpected(f.Value, want.Typ)
	}
	for _, want := range lay.fields {
		if !seen[want.Name] {
			c.fail(sl.Where(), "%s's field %s was not given a value: a literal must list all fields", bareName(name), want.Name)
		}
	}
	return t
}

func (c *Checker) newExpr(n *ast.New) Type {
	name, ret, ok := c.newTarget(n)
	if !ok {
		return errType
	}
	lay := c.layout(name)
	if lay == nil {
		c.fail(n.Where(), "undefined type '%s'", name)
		return errType
	}
	var parts []callParticipant
	for _, f := range n.Fields {
		if tk, isTake := f.Value.(*ast.Take); isTake {
			if root, fp, ok := c.exprAccessPath(tk.What); ok {
				parts = append(parts, callParticipant{pos: tk.Where(), root: root, path: fp, isTake: true})
			}
		} else if root, fp, ok := c.exprAccessPath(f.Value); ok {
			parts = append(parts, callParticipant{pos: f.Value.Where(), root: root, path: fp, isTake: false})
		}
	}
	c.checkTakeOverlap(parts)
	seen := map[string]bool{}
	for _, f := range n.Fields {
		if seen[f.NameText] {
			c.fail(f.Pos, "duplicate field '%s'", f.NameText)
		}
		seen[f.NameText] = true
		var want *field
		for i := range lay.fields {
			if lay.fields[i].Name == f.NameText {
				want = &lay.fields[i]
			}
		}
		if want == nil {
			c.fail(f.Pos, "type %s has no field %s", name, f.NameText)
			continue
		}
		c.checkValueTransfer(f.Value, want.Typ, false)
	}
	return ret
}

// newTarget returns the type this `new` builds: the name whose fields get flattened and the
// type handed to the backend. Without angle brackets it is the old path - the written name is
// looked up in this file's table, so `import { Pair as P }` still means the same type. With them
// the sentence builds an instance of some generic class, so the name and its arguments go to
// resolveType together: whether an instance must be created, whether the argument count matches
// and whether a filled-in type may be used are all answered there (instantiate in generic.go).
func (c *Checker) newTarget(n *ast.New) (string, Type, bool) {
	if len(n.TypeArgs) > 0 {
		t := c.resolveType(&ast.NamedType{Pos: n.Pos, Name: n.Type, Args: n.TypeArgs}, n.Where())
		if t.Kind == ErrT {
			return "", t, false
		}
		if t.Kind != Class {
			kind := "struct"
			if t.Kind == Iface {
				kind = "interface"
			} else if t.Kind == Enum {
				kind = "enum"
			}
			c.fail(n.Where(), "new is only for classes, got %s of kind %s", t, kind)
			return "", errType, false
		}
		return t.Name, t, true
	}
	name, info, ok := c.typeNameFor(n.Type, n.Where())
	if !ok {
		c.fail(n.Where(), "undefined type '%s'", n.Type)
		return "", errType, false
	}
	if info.kind != Class {
		kind := "struct"
		if info.obj != nil {
			kind = info.obj.Kind
		}
		c.fail(n.Where(), "new is only for classes, got %s of kind %s", name, kind)
		return "", errType, false
	}
	if len(info.typeParams) > 0 {
		// A template cannot construct an object: `new Box(v: 3)` is missing the angle brackets that say which instance.
		// A template builds nothing: in `new Box(v: 3)` the missing brackets are the ones that
		// would say which instance is wanted.
		c.fail(n.Where(), "%s requires %d type argument(s), got %d", n.Type, len(info.typeParams), 0)
		return "", errType, false
	}
	return name, Type{Kind: Class, Name: name}, true
}

// takesIntoCell decides whether this position in a container literal should record a
// handover: putting a reference type in changes holders - references are handed over both going
// in and coming out, and a literal and `add` share one record. A value type is copied whole
// anyway and the name stays the holder, so only a note saying "it was handed over" is kept for
// the backend to fall back on when destructing.
func takesIntoCell(t Type) bool {
	return !t.ByValue() && t.Kind != ErrT && t.Kind != Null
}

// putInCell is the ledger of "place a value into a position", shared by container literals
// and the field initialisers of `new`: a reference type counts as handed over - the original
// name is voided on the spot, which is why `[a, a]` is an error and why `b` may not be written
// again after `new C(f: b)`. A value type is not a handover: the position receives a copy
// (listLit, mapLit, setLit and newObject all go through cellValue in lower.go), and the name on
// the other side is still the holder of its own block. This file used to record a "handed over"
// note for value types too, which made the backend's claim skip registering that name, leaving
// nobody to dismantle the block (measured: `[one]` and `new Holder(p: one)` each leaked 16
// bytes per iteration).
func (c *Checker) putInCell(v ast.Expr, t Type) {
	if t.Kind == Str {
		// Putting text into a position shares the block: the original name stays valid, and text read from elsewhere can be put in too.
		// From this statement on that block header carries a shared marker, and neither side is reclaimed at scope end (see shareText in lowering).
		return
	}
	if c.borrowRead[v] && takesIntoCell(t) {
		// A container position needs its own copy; what is read still belongs to the original container, tree or field.
		c.fail(v.Where(), "cannot store a read-only borrow in a container element; extract it with remove_at, d.take, or j.take")
		return
	}
	if c.markFieldTaken(v, t) {
		return // The stored value came from a `class` field; clear the slot after reading
	}
	if n, ok := v.(*ast.Name); ok && takesIntoCell(t) {
		c.markMoved(n)
	}
}

// elemWants takes from the expected type above what the element (or key, or value) position
// should be. With no expected type it returns typeAuto ("anything") and the usual bottom-up
// inference continues.
func elemWants(want Type, kind Kind, at int) Type {
	if want.Kind != kind || len(want.Args) <= at {
		return typeAuto
	}
	return want.Args[at]
}

func (c *Checker) listLit(l *ast.ListLit, want Type) Type {
	elemWant := elemWants(want, List, 0)
	var elem Type
	for _, it := range l.Items {
		var t Type
		if tk, ok := it.(*ast.Take); ok {
			t = c.checkTakeExpr(tk, elemWant)
		} else {
			t = c.infer(it, elemWant)
			t = c.acceptElem(it, elemWant, t)
			c.checkNonTakeExclusive(it, t, false)
		}
		if elem.Kind == 0 || elem.Kind == ErrT {
			elem = t
			continue
		}
		if t.Kind != ErrT && !sameType(t, elem) {
			c.fail(it.Where(), "a list can only hold one element type: mixed %s and %s", elem, t)
		}
	}
	if elem.Kind == 0 {
		elem = typeInt
	}
	return Type{Kind: List, Name: "list", Args: []Type{elem}}
}

// acceptElem is the byte rule one level down, for elements and keys/values: a literal
// landing in a position that wants byte is read as a byte, out of range is reported on the
// spot, and the conclusion the backend reads is rewritten to the type actually accepted.
func (c *Checker) acceptElem(e ast.Expr, want, got Type) Type {
	t := c.litInWant(e, want, got)
	if t.Kind == Byte && got.Kind == Int && c.facts != nil {
		c.facts.Types[e] = t
	}
	return t
}

func (c *Checker) mapLit(m *ast.MapLit, want Type) Type {
	keyWant := elemWants(want, Dict, 0)
	valWant := elemWants(want, Dict, 1)
	var k, v Type
	for _, p := range m.Pairs {
		var kt, vt Type
		if tk, ok := p.Key.(*ast.Take); ok {
			kt = c.checkTakeExpr(tk, keyWant)
		} else {
			kt = c.acceptElem(p.Key, keyWant, c.infer(p.Key, keyWant))
			c.checkNonTakeExclusive(p.Key, kt, false)
		}
		if tk, ok := p.Value.(*ast.Take); ok {
			vt = c.checkTakeExpr(tk, valWant)
		} else {
			vt = c.acceptElem(p.Value, valWant, c.infer(p.Value, valWant))
			c.checkNonTakeExclusive(p.Value, vt, false)
		}
		if k.Kind == 0 || k.Kind == ErrT {
			k, v = kt, vt
		} else if !sameType(kt, k) || !sameType(vt, v) {
			c.fail(p.Pos, "a dict requires one key type and one value type")
		}
	}
	if k.Kind == 0 {
		k, v = typeStr, typeInt
	}
	if msg := keyReason(k); msg != "" && k.Kind != ErrT {
		c.fail(m.Where(), "type %s cannot be used as dict key: %s", k, msg)
	}
	return Type{Kind: Dict, Name: "dict", Args: []Type{k, v}}
}

func (c *Checker) setLit(s *ast.SetLit, want Type) Type {
	elemWant := elemWants(want, Set, 0)
	var e Type
	for _, it := range s.Items {
		var t Type
		if tk, ok := it.(*ast.Take); ok {
			t = c.checkTakeExpr(tk, elemWant)
		} else {
			t = c.acceptElem(it, elemWant, c.infer(it, elemWant))
			c.checkNonTakeExclusive(it, t, false)
		}
		if e.Kind == 0 || e.Kind == ErrT {
			e = t
		} else if !sameType(t, e) {
			c.fail(it.Where(), "a hashset can only hold one element type")
		}
	}
	if e.Kind == 0 {
		e = typeInt
	}
	if msg := keyReason(e); msg != "" && e.Kind != ErrT {
		c.fail(s.Where(), "type %s cannot be used as a hashset element: %s", e, msg)
	}
	return Type{Kind: Set, Name: "hashset", Args: []Type{e}}
}

// ---- Standard library signatures ----

type stdSig struct {
	params []Param
	ret    Type
	vararg bool
	// typeArg marks a standard function whose call must spell one explicit type argument,
	// for example `json.to_value<Point>(tree)`. Its result type follows that argument rather
	// than the fixed `ret` slot; the checker stores it on CallRef.Type for the backend.
	typeArg bool
	// Non-zero `poly` means "the return type follows the first argument": `math.absolute_value` and `math.smaller` are like this.
	// These used to have ret set to ErrT, and ErrT is 0, so stdCall's "use ret only when ret.Kind != 0"
	// turned straight into "no return value" - `let x:float = math.absolute_value(-7.5)` reported "got no return value".
	// 1 = look only at the first argument; 2 = both arguments must have the same type, and the result takes that type.
	poly int
}

// stdFuncs are the functions hanging on standard-library group names, keyed as
// "group.function". The table lives at package level rather than inside a function because the
// editor side must be able to enumerate a group's names (completion in complete.go), and the
// lookup goes through the same stdFunc.
var stdFuncs = map[string]stdSig{
	"length":      {params: []Param{{Typ: Type{Kind: ErrT}}}, ret: typeInt},
	"text.to_int": {params: []Param{{Typ: typeStr}}, ret: typeInt},
	// A number with a decimal point in text needs a way in as well. Exponent form is recognised (`1.5e3`);
	// anything unrecognisable gets error 10012, same as to_int.
	"text.to_float":    {params: []Param{{Typ: typeStr}}, ret: typeFloat},
	"text.join":        {params: []Param{{Typ: Type{Kind: List, Name: "list", Args: []Type{typeStr}}}, {Typ: typeStr}}, ret: typeStr},
	"number.to_string": {params: []Param{{Typ: Type{Kind: ErrT}}}, ret: typeStr},
	"console.print":    {vararg: true},
	// The same printing routine writes to standard error, so redirecting standard output will not pull the hint into the file.
	"console.print_error": {vararg: true},
	"console.read":        {ret: typeStr},
	"file.read":           {params: []Param{{Typ: typeStr}}, ret: typeStr},
	// The seven file members: three properties, two directory, two chunk. Positions are always int -
	// positions count bytes, and byte counts have no upper-bound marker, so int is used.
	"file.size":             {params: []Param{{Typ: typeStr}}, ret: typeInt},
	"file.modified":         {params: []Param{{Typ: typeStr}}, ret: typeInt},
	"file.is_readonly":      {params: []Param{{Typ: typeStr}}, ret: typeBool},
	"file.list_names":       {params: []Param{{Typ: typeStr}}, ret: Type{Kind: List, Name: "list", Args: []Type{typeStr}}},
	"file.list_names_paths": {params: []Param{{Typ: typeStr}}, ret: Type{Kind: List, Name: "list", Args: []Type{typeStr}}},
	"file.read_bytes_from":  {params: []Param{{Typ: typeStr}, {Typ: typeInt}, {Typ: typeInt}}, ret: typeStr},
	"file.write_at":         {params: []Param{{Typ: typeStr}, {Typ: typeInt}, {Typ: typeStr}}},
	// The byte pair: the whole file goes in and out as bytes, without passing through UTF-8.
	// That `list<byte>` is replaced by `bytes`: with 8 bytes per container slot, reading a 5.6 MB file takes 98,205,840 bytes,
	// while a contiguous memory block uses one byte per byte. The write member accepts the same category.
	"file.read_bytes":               {params: []Param{{Typ: typeStr}}, ret: typeBytes},
	"file.write_bytes":              {params: []Param{{Typ: typeStr}, {Typ: typeBytes}}},
	"file.open_lines":               {params: []Param{{Typ: typeStr}}, ret: typeFileReader},
	"file.write":                    {params: []Param{{Typ: typeStr}, {Typ: typeStr}}},
	"file.append":                   {params: []Param{{Typ: typeStr}, {Typ: typeStr}}},
	"file.exists":                   {params: []Param{{Typ: typeStr}}, ret: typeBool},
	"file.remove":                   {params: []Param{{Typ: typeStr}}},
	"path.join":                     {params: []Param{{Typ: typeStr}, {Typ: typeStr}}, ret: typeStr},
	"path.file_name":                {params: []Param{{Typ: typeStr}}, ret: typeStr},
	"path.extension":                {params: []Param{{Typ: typeStr}}, ret: typeStr},
	"path.exists":                   {params: []Param{{Typ: typeStr}}, ret: typeBool},
	"environment.get":               {params: []Param{{Typ: typeStr}}, ret: typeStr},
	"environment.set":               {params: []Param{{Typ: typeStr}, {Typ: typeStr}}},
	"environment.unset":             {params: []Param{{Typ: typeStr}}},
	"environment.current_directory": {ret: typeStr},
	"environment.names":             {ret: Type{Kind: List, Name: "list", Args: []Type{typeStr}}},
	"time.now":                      {ret: typeInt},
	"time.elapsed":                  {ret: typeFloat},
	// Split the seconds into the built-in `Calendar` (seven ints, computed in UTC).
	"time.calendar":       {params: []Param{{Typ: typeInt}}, ret: typeCalendar},
	"time.format_utc":     {params: []Param{{Typ: typeInt}, {Typ: typeStr}}, ret: typeStr},
	"math.absolute_value": {params: []Param{{Typ: Type{Kind: ErrT}}}, poly: 1},
	"math.floor":          {params: []Param{{Typ: typeFloat}}, ret: typeInt},
	"math.ceiling":        {params: []Param{{Typ: typeFloat}}, ret: typeInt},
	"math.round":          {params: []Param{{Typ: typeFloat}}, ret: typeInt},
	"math.smaller":        {params: []Param{{Typ: Type{Kind: ErrT}}, {Typ: Type{Kind: ErrT}}}, poly: 2},
	"math.larger":         {params: []Param{{Typ: Type{Kind: ErrT}}, {Typ: Type{Kind: ErrT}}}, poly: 2},
	"math.power":          {params: []Param{{Typ: typeFloat}, {Typ: typeFloat}}, ret: typeFloat},
	"math.power_int":      {params: []Param{{Typ: typeInt}, {Typ: typeInt}}, ret: typeInt},
	"math.random":         {params: []Param{{Typ: typeInt}, {Typ: typeInt}}, ret: typeInt},
	// Four named functions: square root, sleep, and three of the four directory members (is_directory is in this group too).
	"math.square_root": {params: []Param{{Typ: typeFloat}}, ret: typeFloat},
	// These complete the math group: one constant, two trigonometric functions, a natural logarithm and a fractional random.
	// π is a zero-argument function because group members in this table can only be functions (`time.now()` has the same shape).
	"math.pi":               {ret: typeFloat},
	"math.sine":             {params: []Param{{Typ: typeFloat}}, ret: typeFloat},
	"math.cosine":           {params: []Param{{Typ: typeFloat}}, ret: typeFloat},
	"math.natural_log":      {params: []Param{{Typ: typeFloat}}, ret: typeFloat},
	"math.random_float":     {ret: typeFloat},
	"time.sleep":            {params: []Param{{Typ: typeInt}}},
	"file.make_directory":   {params: []Param{{Typ: typeStr}}, ret: typeBool},
	"file.is_directory":     {params: []Param{{Typ: typeStr}}, ret: typeBool},
	"file.rename":           {params: []Param{{Typ: typeStr}, {Typ: typeStr}}},
	"file.remove_directory": {params: []Param{{Typ: typeStr}}},
	// Two members: copy one path (overwrite if the target exists, same handling as `file.write`),
	// and create all missing levels at once (the single-level member only handles the last level).
	"file.copy":                  {params: []Param{{Typ: typeStr}, {Typ: typeStr}}},
	"file.ensure_directories":    {params: []Param{{Typ: typeStr}}, ret: typeBool},
	"regular_expression.matches": {params: []Param{{Typ: typeStr}, {Typ: typeStr}}, ret: typeBool},
	"regular_expression.find":    {params: []Param{{Typ: typeStr}, {Typ: typeStr}}, ret: Type{Kind: List, Name: "list", Args: []Type{typeStr}}},
	"regular_expression.replace": {params: []Param{{Typ: typeStr}, {Typ: typeStr}, {Typ: typeStr}}, ret: typeStr},
	"regular_expression.split":   {params: []Param{{Typ: typeStr}, {Typ: typeStr}}, ret: Type{Kind: List, Name: "list", Args: []Type{typeStr}}},
	// Four more on the math side: tangent, arctangent, log base 10 and e to the x;
	// plus two: the sign answer and the switch that pins random numbers down.
	"math.tangent":     {params: []Param{{Typ: typeFloat}}, ret: typeFloat},
	"math.arctangent":  {params: []Param{{Typ: typeFloat}}, ret: typeFloat},
	"math.log_base_10": {params: []Param{{Typ: typeFloat}}, ret: typeFloat},
	"math.exponential": {params: []Param{{Typ: typeFloat}}, ret: typeFloat},
	"math.sign":        {params: []Param{{Typ: Type{Kind: ErrT}}}, poly: 3},
	"math.set_seed":    {params: []Param{{Typ: typeInt}}},
	// The base pair: `0x` literals were recognised long ago, but a string read from a file or keyboard still needs a way in.
	"text.to_int_in_base":      {params: []Param{{Typ: typeStr}, {Typ: typeInt}}, ret: typeInt},
	"number.to_string_in_base": {params: []Param{{Typ: typeInt}, {Typ: typeInt}}, ret: typeStr},
	// Converting between text and byte blocks, and base64 strings. The whole slice accepted by from_bytes is `bytes`.
	"text.from_bytes":  {params: []Param{{Typ: typeBytes}}, ret: typeStr},
	"text.to_base64":   {params: []Param{{Typ: typeStr}}, ret: typeStr},
	"text.escape_json": {params: []Param{{Typ: typeStr}}, ret: typeStr},
	"text.from_base64": {params: []Param{{Typ: typeStr}}, ret: typeStr},
	// The two path members: go up one segment, and test whether the path starts at the root.
	"path.directory_name": {params: []Param{{Typ: typeStr}}, ret: typeStr},
	"path.is_absolute":    {params: []Param{{Typ: typeStr}}, ret: typeBool},
	// Two more on the directory side: descend level by level, and remove a directory together with its contents.
	"file.list_names_tree": {params: []Param{{Typ: typeStr}}, ret: Type{Kind: List, Name: "list", Args: []Type{typeStr}}},
	"file.remove_tree":     {params: []Param{{Typ: typeStr}}},
	// Change the current directory (returns true/false, same answer style as `file.ensure_directories`) and how many minutes local time is ahead of UTC.
	"environment.change_directory": {params: []Param{{Typ: typeStr}}, ret: typeBool},
	"time.utc_offset":              {ret: typeInt},
	// The json group: only the two members without a receiver stay on the group name: parse text into a tree and explain why parsing failed.
	// Reads, writes and rendering on the tree all hang off the `Json` type (see the Json part of stdMember and
	// the members section of `internal/check/params.go`); taking a position is written `tree[key]` or `tree[index]`,
	// and counting elements is `length(tree)`. Anything that cannot be taken returns null, with no new error code - so `tree[key]`,
	// like `to_text`, has a nullable reference type; the three that return values (`to_int`, `to_float`,
	// `to_boolean`) take an extra default argument, same shape as `dict.get(key, default)` (value types cannot be null).
	"json.parse":   {params: []Param{{Typ: typeStr}}, ret: typeJson},
	"json.explain": {params: []Param{{Typ: typeStr}}, ret: typeStr},
	// The two that start an empty tree and the one that turns a program value into a tree have no receiver, so they hang off the group name
	// (same category as `bytes.allocate` and `net.connect`). Turning a value into a tree relies on the runtime type descriptor table: that position takes no annotation,
	// it follows the argument, and only types writable as JSON count (see canBeJson).
	"json.empty_object": {ret: typeJson},
	"json.empty_array":  {ret: typeJson},
	"json.from_value":   {params: []Param{{Typ: errType}}, ret: typeJson},
	// The reverse direction: exactly one explicit type argument names the result shape.
	// The target is validated by canFromJson and carried to the backend on CallRef.Type.
	"json.to_value": {params: []Param{{Typ: typeJson}}, typeArg: true},
	// Compile-time JSON Schema (Draft 2020-12) export folded to a constant string.
	"json.schema": {ret: typeStr, typeArg: true},
	// The bytes group. Creating it, reading back base64, and joining blocks hang off the group name,
	// while getting, putting, `length`, `slice` and `to_base64` hang off the value.
	"bytes.allocate":    {params: []Param{{Typ: typeInt}}, ret: typeBytes},
	"bytes.from_base64": {params: []Param{{Typ: typeStr}}, ret: typeBytes},
	"bytes.join": {params: []Param{{Typ: Type{Kind: List, Name: "list",
		Args: []Type{typeBytes}}}}, ret: typeBytes},
	// The compression group: all four take one byte block and return one.
	// The deflate pair speaks RFC 1951 (the decoder also accepts a zlib
	// wrapper); the gzip pair adds and checks the RFC 1952 container.
	"bytes.deflate_compress":   {params: []Param{{Typ: typeBytes}}, ret: typeBytes},
	"bytes.deflate_decompress": {params: []Param{{Typ: typeBytes}}, ret: typeBytes},
	"bytes.gzip_compress":      {params: []Param{{Typ: typeBytes}}, ret: typeBytes},
	"bytes.gzip_decompress":    {params: []Param{{Typ: typeBytes}}, ret: typeBytes},
	// The net group. The timeout in milliseconds covers connecting and sending/receiving, but not name resolution:
	// `getaddrinfo` has only four arguments and accepts no timeout (Microsoft's `ws2tcpip.h`),
	// so how long resolution blocks is up to the system resolver - this needs to be synced into the language spec and the group's site page.
	"net.connect": {params: []Param{{Typ: typeStr}, {Typ: typeInt}, {Typ: typeInt}}, ret: typeSocket},
	"net.listen": {params: []Param{
		{Typ: typeInt},
		{Typ: typeStr, Default: &ast.Lit{Kind: "string", Text: "0.0.0.0"}},
	}, ret: typeListener},
	// The http group. All three return the built-in `Response`: status code, headers and body in one go,
	// while TLS, redirects and certificates are handled by the system winhttp, not by the language.
	// The timeout in milliseconds now covers four phases (resolution, connect, send, receive), and winhttp's `WinHttpSetTimeouts`
	// accepts all four - unlike `net.connect`, which covers connect and transfer but not resolution; the distinction goes on the group page.
	// `request` is the low-level member: `get` and `post` are wrappers that lower to the same code.
	// The last two positions have defaults; omitting them means "validate certificates, no response size limit".
	// The wrappers also flatten `headers` into a trailing optional position (empty table by default): the old two/three-argument forms still work,
	// and extra headers go at the end; the expanded code is byte-for-byte identical to writing `http.request`.
	// Argument order puts the most-often-changed ones first: after the URL, body, then headers, then timeout and the two switches,
	// so the three wrappers and the low-level member line up. Omitting `body` means `null` (no body),
	// omitting timeout means 30000 ms, omitting headers means an empty table. Omitted positions must be a trailing run (`omitsOnlyDefaults`).
	"http.get": {params: []Param{
		{Typ: typeStr},
		{Typ: Type{Kind: List, Name: "list", Args: []Type{typeStr}}, Default: &ast.ListLit{}},
		{Typ: typeInt, Default: &ast.Lit{Kind: "int", Text: "30000"}},
	}, ret: typeResponse},
	"http.post": {params: []Param{
		{Typ: typeStr}, {Typ: typeBytes},
		{Typ: Type{Kind: List, Name: "list", Args: []Type{typeStr}}, Default: &ast.ListLit{}},
		{Typ: typeInt, Default: &ast.Lit{Kind: "int", Text: "30000"}},
	}, ret: typeResponse},
	"http.request": {params: []Param{
		{Typ: typeStr}, {Typ: typeStr},
		{Typ: typeBytes, Default: &ast.Lit{Kind: "null"}},
		{Typ: Type{Kind: List, Name: "list", Args: []Type{typeStr}}, Default: &ast.ListLit{}},
		{Typ: typeInt, Default: &ast.Lit{Kind: "int", Text: "30000"}},
		{Typ: typeBool, Default: &ast.Lit{Kind: "false"}},
		{Typ: typeInt, Default: &ast.Lit{Kind: "int", Text: "0"}},
	}, ret: typeResponse},
	// The streaming form opens the request and stops at the response headers: the body is
	// left on the wire for successive read(max_bytes) calls. It is a single-owner handle,
	// auto-closed at the end of its scope unless the program called close() first.
	"http.stream": {params: []Param{
		{Typ: typeStr},
		{Typ: Type{Kind: List, Name: "list", Args: []Type{typeStr}}, Default: &ast.ListLit{}},
		{Typ: typeInt, Default: &ast.Lit{Kind: "int", Text: "30000"}},
	}, ret: typeHttpStream},
	// The process group. Only one member hangs off the group name: the command line is passed unchanged to
	// the system's `CreateProcessW`; the language neither splits arguments nor adds quotes (paths with spaces must be written `\"…\"` yourself).
	// All failure reasons (file missing, not an executable, access denied) share one error number, with the system code carried in the message.
	"process.start": {params: []Param{{Typ: typeStr}}, ret: typeProcess},
	// `run` is the synchronous form: it starts the child, drains both output pipes on helper
	// threads, waits for the exit code, and returns the three answers in one built-in struct.
	// The empty default working directory means "inherit the caller's current directory".
	"process.run": {params: []Param{
		{Typ: typeStr},
		{Typ: typeStr, Default: &ast.Lit{Kind: "string", Text: ""}},
	}, ret: typeProcessResult},
	"process.exec": {params: []Param{
		{Typ: typeStr},
		{Typ: Type{Kind: List, Name: "list", Args: []Type{typeStr}}, Default: &ast.ListLit{}},
		{Typ: typeInt, Default: &ast.Lit{Kind: "int", Text: "0"}},
	}, ret: typeProcessResult},
	// The thread group has only this member on the group name. Its result type follows the first argument, so it does not go through all of
	// stdCall (it branches off at the top of stdCall; see threadStart in thread.go):
	// the table entry exists only so completion and documentation can list the name; both parameter positions are marked "follow the argument".
	"thread.start": {params: []Param{{Typ: Type{Kind: ErrT}}, {Typ: Type{Kind: ErrT}, Take: true}}, ret: typeThread},
	"channel.new":  {params: []Param{{Typ: typeInt}}, typeArg: true},
}

// stdFunc looks up a function on a group name; a false second result means "no such
// function".
func stdFunc(name string) (stdSig, bool) {
	sig, ok := stdFuncs[name]
	return sig, ok
}

// bareNullMsg is the error text for the rule "a bare null may not be an argument". The
// printer recognises arguments through the runtime runtime type descriptor table, and null is not a type - there
// is no shape for that position, so guessing between an empty handle, empty text and an empty
// container is ambiguity. A typed null handle still prints as `null` (`let none:Bag = null`).
const bareNullMsg = "a bare null cannot be passed as an argument: null has no type and the parameter has no declared type. " +
	"test for null with x == null; to print a null handle, give it a type first (let none: Bag = null)"

// callText says who this expression calls, in one phrase: `l.sort()` is sort, `show()` is
// show. Spellings with no name to read (a subscript, a parenthesised call) return "this
// expression".
func callText(e ast.Expr) string {
	cal, ok := e.(*ast.Call)
	if !ok {
		return "this expression"
	}
	switch fn := cal.Callee.(type) {
	case *ast.Name:
		return fn.Text
	case *ast.Member:
		return fn.NameText
	}
	return "this expression"
}

// refuseNoValue stops "an action that returns nothing, written where a value is required"
// (no return type written means it returns nothing). The typed-parameter side is handled by
// exprExpected (reporting "this wants int, got no-return-value"); this covers destinations with
// no written type - the variadic slot, and the slots that follow the argument such as `length`
// and `number.to_string`. Previously only a bare null was refused there, so
// `console.print(l.sort())` passed checking and only failed at emit with "the backend cannot do
// this yet: no-return-value cannot be printed".
func (c *Checker) refuseNoValue(a ast.Expr, t Type) {
	if t.Kind == NoRet {
		c.fail(a.Where(), "%s does not return a value, so there is no value at that position", callText(a))
	}
}

// hasLength is the kinds `length` accepts: the three containers plus text. Text counts code
// points, containers count the elements inside, and no other type has a length.
func hasLength(t Type) bool {
	switch t.Kind {
	case List, Dict, Set, Str, Bytes, Json:
		return true
	}
	return false
}

func (c *Checker) stdCall(call *ast.Call, name string, sig stdSig) Type {
	if sig.vararg {
		if len(call.ArgNames) > 0 {
			for i, nm := range call.ArgNames {
				if nm != "" {
					pos := call.Args[i].Where()
					if i < len(call.ArgNamePos) && call.ArgNamePos[i].Line > 0 {
						pos = call.ArgNamePos[i]
					}
					c.fail(pos, "variadic function '%s' does not support named arguments", name)
				}
			}
		}
		var got []Type
		for _, a := range call.Args {
			if tk, ok := a.(*ast.Take); ok {
				c.fail(tk.Where(), "parameter does not take ownership; remove 'take'")
				a = tk.What
			}
			t := c.expr(a)
			if t.Kind == Null {
				c.fail(a.Where(), bareNullMsg)
			}
			c.refuseNoValue(a, t)
			got = append(got, t)
		}
		if sig.ret.Kind != 0 {
			return sig.ret
		}
		return Type{Kind: NoRet}
	}
	slotForArg, argForSlot, _ := c.resolveCallArgs(call, name, sig.params, name, false)
	if len(call.ArgNames) > 0 && c.facts != nil {
		ref := c.facts.Calls[call]
		ref.ArgOrder = argForSlot
		c.facts.Calls[call] = ref
	}
	// The pattern string of time.format_utc is expanded at compile time into a ready-made formatting call, so it must be hardcoded text.
	if name == "time.format_utc" && len(argForSlot) == 2 && argForSlot[1] >= 0 {
		pat := call.Args[argForSlot[1]]
		if lit, ok := pat.(*ast.Lit); !ok || lit.Kind != "string" {
			c.fail(pat.Where(), "the format string of time.format_utc must be a literal")
		}
	}
	got := make([]Type, len(sig.params))
	for i, a := range call.Args {
		j := slotForArg[i]
		if j < 0 || j >= len(sig.params) {
			continue
		}
		want := sig.params[j].Typ
		if want.Kind == ErrT {
			if tk, ok := a.(*ast.Take); ok {
				c.fail(tk.Where(), "parameter does not take ownership; remove 'take'")
				a = tk.What
			}
			t := c.expr(a)
			if t.Kind == Null {
				c.fail(a.Where(), bareNullMsg)
			}
			c.refuseNoValue(a, t)
			if name == "length" && t.Kind != ErrT && !hasLength(t) {
				c.fail(a.Where(), "length cannot count %s: only list, dict, hashset, string, and bytes have a length", t)
			}
			got[j] = t
			continue
		}
		c.argBorrow(a, want)
		got[j] = want
	}
	nGot := 0
	for j := range got {
		if j < len(argForSlot) && argForSlot[j] >= 0 {
			nGot = j + 1
		}
	}
	got = got[:nGot]
	c.checkRadixOrdered(call, name, argForSlot)
	if sig.poly == 0 && !sig.ret.ByValue() && readsPosition(name) {
		c.borrowRead[call] = true
	}
	if sig.poly != 0 {
		return c.polyReturn(call, name, sig.poly, got)
	}
	if sig.ret.Kind != 0 {
		return sig.ret
	}
	return Type{Kind: NoRet}
}

// readsPosition says the name reads one position inside a container and hands back the value
// already there, not a new one. Container indices register in takeOut; these three members
// register here - one ledger for both. The tree used to be in this family (json.at, json.item);
// it is now spelled tree[key] and tree[index], sharing the index path, so it no
// longer needs this table.
func readsPosition(name string) bool {
	switch name {
	case "list.first", "list.last", "dict.get":
		return true
	}
	return false
}

// isReadBorrow says this expression hands back a read-only borrow: either the source is a
// position read (an index or one of those five members, recorded in borrowRead), or it is a name
// that already carries a borrow (from a loop, an argument, or a receiver). Boxing or unboxing
// such a value yields the same borrow and changes nothing - not the container, not the box, not
// the field.
func (c *Checker) isReadBorrow(e ast.Expr) bool {
	if c.borrowRead[e] {
		return true
	}
	if n, ok := e.(*ast.Name); ok {
		return c.borrowed[n.Text] != ""
	}
	return false
}

// checkRadix is the compile-time check for the radix pair: that position accepts only a
// literal, and only the four numbers 2, 8, 10, 16. Same family as the rule that holds `as byte`
// to a literal: at this moment the number is already known, so there is nothing to defer to
// runtime and no answer to invent for "a computed radix".
func (c *Checker) checkRadix(call *ast.Call, name string) {
	c.checkRadixOrdered(call, name, nil)
}

func (c *Checker) checkRadixOrdered(call *ast.Call, name string, argForSlot []int) {
	if name != "text.to_int_in_base" && name != "number.to_string_in_base" {
		return
	}
	idx := 1
	if argForSlot != nil {
		if len(argForSlot) < 2 || argForSlot[1] < 0 {
			return
		}
		idx = argForSlot[1]
	} else if len(call.Args) < 2 {
		return
	}
	lit, ok := call.Args[idx].(*ast.Lit)
	if !ok || lit.Kind != "int" {
		c.fail(call.Args[idx].Where(), "%s radix must be written as a number literal, not a computed expression", name)
		return
	}
	switch lit.Value {
	case 2, 8, 10, 16:
	default:
		c.fail(call.Args[idx].Where(), "%s radix must be 2, 8, 10, or 16, got %d", name, lit.Value)
	}
}

// polyReturn implements the three group functions whose return type follows the value that
// came in: `math.absolute_value` looks only at the first argument, `math.smaller` and
// `math.larger` require both to be the same type. Only int, float and byte get this far:
// absolute value or ordering makes no sense for boolean, code point or enum, so they are
// refused at compile time rather than producing an unexpected number at runtime. absolute_value
// of a byte returns int (the language rule says so), while minimum/maximum keep the original
// type - picking one of two bytes cannot produce a wider number.
func (c *Checker) polyReturn(call *ast.Call, name string, how int, got []Type) Type {
	if len(got) == 0 {
		c.fail(call.Where(), "%s requires a value", name)
		return errType
	}
	t := got[0]
	switch t.Kind {
	case Int, Float, Byte:
	default:
		c.fail(call.Where(), "%s accepts int, float, or byte, got %s", name, t)
		return errType
	}
	if how == 2 {
		if len(got) < 2 {
			c.fail(call.Where(), "%s requires two values of the same type", name)
			return errType
		}
		if !sameType(got[1], t) {
			c.fail(call.Where(), "%s requires two values of the same type: got %s and %s", name, t, got[1])
			return errType
		}
	}
	if how == 1 && t.Kind == Byte {
		return typeInt
	}
	if how == 3 {
		// The `math.sign` kind: accepts int, float and byte, and answers only positive, negative or zero.
		return typeInt
	}
	return t
}

func (c *Checker) stdGroupName(call *ast.Call) (string, string, bool) {
	m, ok := call.Callee.(*ast.Member)
	if !ok {
		return "", "", false
	}
	n, ok := m.What.(*ast.Name)
	if !ok {
		return "", "", false
	}
	return n.Text, m.NameText, true
}

// stdGroups is the list of standard-library group names. Both the recognition side
// (isStdGroup) and the editor's completion side (GroupNames in complete.go) read this one
// table, so adding a group costs one line.
var stdGroups = []string{
	"console", "text", "number", "math", "time", "file", "path", "environment",
	"regular_expression", "json", "bytes", "net", "http", "process", "thread", "channel",
}

// isStdGroup recognises the standard-library group names.
func isStdGroup(name string) bool {
	for _, g := range stdGroups {
		if g == name {
			return true
		}
	}
	return false
}

// emptyContainer recognises `[]` and `{}`: such a literal cannot state its element type and
// must take it from the annotation on the left.
func emptyContainer(e ast.Expr) bool {
	switch x := e.(type) {
	case *ast.ListLit:
		return len(x.Items) == 0
	case *ast.MapLit:
		return len(x.Pairs) == 0
	case *ast.SetLit:
		return len(x.Items) == 0
	}
	return false
}

// funcSig expands a function's parameters and return type; a function brought in across
// files is computed here for the first time.
func (c *Checker) funcSig(name string, fi funcInfo) funcInfo {
	if fi.laidOut || fi.fn == nil {
		return fi
	}
	fi.laidOut = true
	fi.ret = c.retOf(fi.fn)
	fi.params = c.paramsOf(fi.fn)
	c.funcs[name] = fi
	return fi
}

// markUsed records that an imported name was genuinely used (an unused import is an error).
func (c *Checker) markUsed(name string) {
	if _, ok := c.imported[name]; ok {
		c.usedImp[name] = true
	}
}
