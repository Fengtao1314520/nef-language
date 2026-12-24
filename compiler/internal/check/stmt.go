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

// Statement, control-flow, exception-handling, and ownership-transfer checking.
package check

import (
	"strings"

	"neflang.org/nf/internal/ast"
)

func (c *Checker) stmt(s ast.Stmt) {
	switch st := s.(type) {
	case *ast.Decl:
		c.declStmt(st)
	case *ast.Assign:
		c.assignStmt(st)
	case *ast.Incdec:
		c.incdecStmt(st)
	case *ast.ExprStmt:
		c.expr(st.E)
	case *ast.If:
		enter := c.snapshotMoved()
		out := c.snapshotMoved()
		baseNarrow := c.pushNarrow()
		for i, cond := range st.Conds {
			// Evaluate each branch from the pre-if move state so moves in an earlier arm
			// do not affect subsequent `else if` / `else` arms.
			c.moved = c.snapshotOf(enter)
			c.exprExpected(cond, typeBool)
			armNarrow := c.pushNarrow()
			c.noteNarrow(cond)
			c.runBranch(enter, st.Bodies[i], out)
			c.popNarrow(armNarrow)
			c.noteNarrowFalse(cond)
		}
		if st.HasElse {
			c.moved = c.snapshotOf(enter)
			c.runBranch(enter, st.Else, out)
		}
		c.popNarrow(baseNarrow)
		c.moved = out
		c.applyIfExitNarrow(st)
	case *ast.While:
		c.clearAssignedNarrow(st.Body)
		c.exprExpected(st.Cond, typeBool)
		saved := c.pushNarrow()
		c.noteNarrow(st.Cond)
		c.loopDepth++
		enter := c.snapshotMoved()
		out := c.snapshotMoved()
		c.runBranch(enter, st.Body, out)
		if movedExpanded(enter, out) {
			c.moved = c.snapshotOf(out)
			c.exprExpected(st.Cond, typeBool)
			c.runBranch(out, st.Body, out)
		}
		c.moved = out
		c.loopDepth--
		c.popNarrow(saved)
		c.clearAssignedNarrow(st.Body)
	case *ast.For:
		c.forStmt(st)
	case *ast.Switch:
		c.switchStmt(st)
	case *ast.Break:
		if c.finallyDepth > 0 {
			c.fail(st.Where(), "cannot use 'break' inside 'finally'")
		}
		if c.loopDepth == 0 {
			c.fail(st.Where(), "'break' is only allowed inside a loop")
		}
	case *ast.Continue:
		if c.finallyDepth > 0 {
			c.fail(st.Where(), "cannot use 'continue' inside 'finally'")
		}
		if c.loopDepth == 0 {
			c.fail(st.Where(), "'continue' is only allowed inside a loop")
		}
	case *ast.Return:
		if c.finallyDepth > 0 {
			c.fail(st.Where(), "cannot use 'return' inside 'finally'")
		}
		c.returnStmt(st)
	case *ast.Try:
		enter := c.snapshotMoved()
		out := c.snapshotMoved()
		c.runBranch(enter, st.Body, out)
		if st.HasCatch {
			c.openScope()
			c.declare(st.CodeName, typeInt, st.Where())
			c.declare(st.MsgName, typeStr, st.Where())
			c.declare(st.AtName, typeStr, st.Where())
			if st.TraceName != "" {
				c.declare(st.TraceName, typeStr, st.Where())
			}
			c.runBranch(out, st.Catch, out)
			c.closeScope()
		}
		// `finally` runs in an independent scope (catch bindings are out of scope) and
		// cannot override active control-flow exits via return, break, or continue.
		// Any variable moved in `try` or `catch` may already be invalid when `finally` runs.
		if st.HasFinally {
			c.finallyDepth++
			c.runBranch(out, st.Finally, out)
			c.finallyDepth--
		}
		c.moved = out
	default:
		c.fail(st.Where(), "unrecognized statement")
	}
}

func (c *Checker) block(body []ast.Stmt) {
	c.openScope()
	for _, s := range body {
		c.stmt(s)
	}
	c.closeScope()
}

// branch checks a statement block starting from the current move state and merges any
// newly moved variables into the outer move state on exit.
func (c *Checker) branch(body []ast.Stmt) {
	enter := c.snapshotMoved()
	out := c.snapshotMoved()
	c.runBranch(enter, body, out)
	c.moved = out
}

func (c *Checker) runBranch(enter map[string]moveInfo, body []ast.Stmt, out map[string]moveInfo) {
	c.moved = c.snapshotOf(enter)
	savedNarrow := c.pushNarrow()
	c.openScope()
	for _, s := range body {
		c.stmt(s)
	}
	c.closeScope()
	c.popNarrow(savedNarrow)
	for k, v := range c.moved {
		if !v.moved || enter[k].moved {
			continue
		}
		// Newly moved in this arm. Every arm hands its own origin to `out`, so a name moved
		// in two arms reports both handover points instead of only the last one seen.
		merged := out[k]
		merged.moved = true
		for _, r := range v.origins {
			merged.addOrigin(r)
		}
		out[k] = merged
	}
}

// cloneMove copies the ledger entry so one arm appending an origin cannot write into a
// snapshot another arm still reads.
func cloneMove(v moveInfo) moveInfo {
	v.origins = append([]RelatedInfo(nil), v.origins...)
	return v
}

func (c *Checker) snapshotOf(src map[string]moveInfo) map[string]moveInfo {
	out := map[string]moveInfo{}
	for k, v := range src {
		out[k] = cloneMove(v)
	}
	return out
}

func (c *Checker) snapshotMoved() map[string]moveInfo {
	return c.snapshotOf(c.moved)
}

// movedExpanded reports whether any variable became moved in after that was not moved in before.
func movedExpanded(before, after map[string]moveInfo) bool {
	for k, v := range after {
		if v.moved && !before[k].moved {
			return true
		}
	}
	return false
}

// mergeMoved folds variables newly moved inside a branch into before.
func (c *Checker) mergeMoved(before map[string]moveInfo) {
	for k, v := range c.moved {
		if !v.moved || before[k].moved {
			continue
		}
		merged := before[k]
		merged.moved = true
		for _, r := range v.origins {
			merged.addOrigin(r)
		}
		before[k] = merged
	}
	c.moved = before
}

func (c *Checker) loopBody(body []ast.Stmt) {
	c.loopDepth++
	c.branch(body)
	c.loopDepth--
}

func (c *Checker) declStmt(d *ast.Decl) {
	c.checkName(d.NameText, d.Where())
	t := c.resolveType(d.Typ, d.Where())
	c.checkTypeUsable(t, d.Where())
	if d.IsConst && !t.ByValue() && t.Kind != Str {
		c.fail(d.Where(), "'const' requires a value type or string, got %s", t)
	}
	if d.Value != nil {
		c.checkValueTransfer(d.Value, t, false)
	}
	if d.IsConst {
		c.consts[d.NameText] = true
	}
	if c.hoistedDecl[d] {
		// Top-level declarations are already registered by hoistTopDecls; mark initialized here.
		c.liveTop[d] = true
		c.moved[d.NameText] = moveInfo{}
		return
	}
	c.declareNode(d.NameText, t, d.Where(), d)
	c.moved[d.NameText] = moveInfo{}
}

func (c *Checker) assignStmt(a *ast.Assign) {
	if c.refuseMidTake(a.Target, a.Where()) {
		return
	}
	switch target := a.Target.(type) {
	case *ast.Index:
		base := c.expr(target.What)
		switch base.Kind {
		case Str:
			c.fail(a.Where(), "cannot assign to index of immutable string")
		case List:
			c.exprExpected(target.At, typeInt)
			c.checkValueTransfer(a.Value, base.Args[0], false)
		case Bytes:
			c.exprExpected(target.At, typeInt)
			c.exprExpected(a.Value, typeByte)
		case Dict:
			c.exprExpected(target.At, base.Args[0])
			c.checkValueTransfer(a.Value, base.Args[1], false)
		case Json:
			at := c.expr(target.At)
			if at.Kind != ErrT && at.Kind != Str && at.Kind != Int {
				c.fail(target.At.Where(), "Json index must be string (object key) or int (array index)")
			}
			c.jsonArg(a.Value)
		default:
			c.fail(a.Where(), "type %s does not support index assignment", base)
		}
		return
	case *ast.Member:
		m, ok := c.memberOf(target)
		if !ok {
			return
		}
		if m.kind == memberField {
			c.checkValueTransfer(a.Value, m.typ, false)
			return
		}
		if subj, isPkgConst := c.pkgConstRead(target); isPkgConst {
			c.fail(a.Where(), "cannot assign to const '%s'", subj)
			return
		}
		c.fail(a.Where(), "cannot assign to method '%s'", target.NameText)
		return
	case *ast.Name:
		v, depth, ok := c.lookupAt(target.Text)
		if !ok {
			c.fail(target.Where(), "undefined identifier '%s'", target.Text)
			return
		}
		if v.typ.Kind == FuncT {
			c.fail(target.Where(), "cannot assign to function '%s'", target.Text)
			return
		}
		if c.isConstName(target.Text) {
			c.fail(target.Where(), "cannot assign to const '%s'", target.Text)
			return
		}
		if c.facts != nil {
			// Record write-site bindings in Facts.Binds so editor find-references includes assignments.
			decl, _ := v.node.(*ast.Decl)
			param, _ := v.node.(*ast.Param)
			c.facts.Binds[target] = Bind{By: v.by, Global: depth == 0, Decl: decl, Param: param, Typ: v.typ, At: v.pos}
		}
		c.checkValueTransfer(a.Value, v.typ, false)
		wasMoved := c.moved[target.Text].moved
		c.moved[target.Text] = moveInfo{}
		if c.facts != nil && wasMoved && v.node != nil {
			c.facts.Ownership.recordEvent(v.node, OwnershipEvent{
				Kind:   "reassigned",
				File:   c.file.Path,
				Line:   target.Where().Line,
				Col:    target.Where().Col,
				Reason: "'" + target.Text + "' reassigned a fresh value; ownership restored and name usable again",
			})
		}
		delete(c.narrow, target.Text)
		return
	}
	c.fail(a.Where(), "invalid assignment target; expected identifier, field, or index expression")
}

// refuseMidTake rejects nested mutations through an intermediate container index that yields
// a read-only reference borrow (e.g. `xs[0][0] = 7`, `a[0].v = 7`, `xs[0][0]++`).
// Value-typed container elements (`xs[0].n = 3` on `list<Rec>`) and field-rooted paths
// (`b.kids[0] = 7`) remain valid.
func (c *Checker) refuseMidTake(target ast.Expr, at ast.Pos) bool {
	var node ast.Expr
	switch t := target.(type) {
	case *ast.Index:
		node = t.What
	case *ast.Member:
		node = t.What
	default:
		return false
	}
	for {
		switch n := node.(type) {
		case *ast.Index:
			base := c.exprTypeOf(n.What)
			if base.Kind == List || base.Kind == Dict || base.Kind == Set {
				elem := base.Args[len(base.Args)-1]
				if !elem.ByValue() && elem.Kind != Str && elem.Kind != ErrT {
					c.fail(at, "cannot mutate nested reference through borrowed container element; extract it first")
					return true
				}
			}
			node = n.What
		case *ast.Member:
			node = n.What
		default:
			return false
		}
	}
}

// transferOut tracks ownership transfer when writing into an indexed container slot.
// Value types are copied, strings share immutable storage, and mutable reference types
// transfer ownership into the container (dict keys also pass through putInCell).
func (c *Checker) transferOut(base Type, idx *ast.Index, val ast.Expr) {
	if base.Kind == Dict {
		c.putInCell(idx.At, base.Args[0])
	}
	elem := base.Args[len(base.Args)-1]
	if elem.ByValue() || elem.Kind == Str {
		return
	}
	if c.borrowRead[val] {
		c.fail(val.Where(), "cannot store read-only borrow into container; extract ownership with remove_at, take, or take_at")
		return
	}
	if c.markFieldTaken(val, elem) {
		return
	}
	if n, ok := val.(*ast.Name); ok {
		c.markMoved(n)
	}
}

func (c *Checker) incdecStmt(s *ast.Incdec) {
	if c.refuseMidTake(s.What, s.Where()) {
		return
	}
	t := c.expr(s.What)
	switch t.Kind {
	case Int, Float, Byte:
	default:
		c.fail(s.Where(), "increment/decrement requires int, float, or byte, got %s", t)
	}
	if n, ok := s.What.(*ast.Name); ok {
		if c.isConstName(n.Text) {
			c.fail(s.Where(), "cannot increment or decrement const '%s'", n.Text)
		}
	}
	if subj, isPkgConst := c.pkgConstRead(s.What); isPkgConst {
		c.fail(s.Where(), "cannot increment or decrement const '%s'", subj)
	}
}

func (c *Checker) forStmt(f *ast.For) {
	c.openScope()
	var elem Type
	if f.Ranged {
		elem = c.iterElem(f.Iter)
	} else {
		c.exprExpected(f.From, typeInt)
		c.exprExpected(f.Until, typeInt)
		elem = typeInt
	}
	want := c.resolveType(f.Var.Typ, f.Var.Where())
	if !sameType(want, elem) {
		w, g := typeMismatchNames(want, elem)
		c.fail(f.Var.Where(), "expected %s, got %s; types do not convert automatically", w, g)
	}
	c.checkTypeUsable(elem, f.Var.Where())
	c.declareNode(f.Var.NameText, elem, f.Var.Where(), f.Var)
	if borrow(elem) {
		c.borrowed[f.Var.NameText] = borrowLoop
	}
	c.loopDepth++
	c.clearAssignedNarrow(f.Body)
	savedNarrow := c.pushNarrow()
	enter := c.snapshotMoved()
	out := c.snapshotMoved()
	// Check the loop body twice when any outer variable becomes moved inside the loop.
	c.runBranch(enter, f.Body, out)
	if movedExpanded(enter, out) {
		c.moved = out
		c.runBranch(out, f.Body, out)
	}
	c.moved = out
	c.popNarrow(savedNarrow)
	c.clearAssignedNarrow(f.Body)
	c.loopDepth--
	delete(c.borrowed, f.Var.NameText)
	c.closeScope()
}

// iterElem returns the element type yielded by `for (v in iter)`.
func (c *Checker) iterElem(iter ast.Expr) Type {
	t := c.exprTypeOf(iter)
	switch t.Kind {
	case List, Set:
		return t.Args[0]
	case Dict:
		return t.Args[0] // Iterating a dict yields its keys.
	case Str:
		return typeUnicode
	case ErrT:
		return errType
	}
	c.fail(iter.Where(), "cannot iterate over type %s", t)
	return errType
}

// borrow reports whether a range-loop variable of type t is a read-only borrow.
func borrow(t Type) bool { return !t.ByValue() && t.Kind != ErrT }

func (c *Checker) switchStmt(s *ast.Switch) {
	head := c.exprTypeOf(s.Head)
	if msg := switchable(head); msg != "" {
		c.fail(s.Where(), "%s", msg)
	}
	// Reject duplicate `default` and any case branch written after `default`.
	seenDefault := false
	for _, cs := range s.Cases {
		isDef := cs.Labels == nil && cs.Pattern == nil
		if isDef {
			if seenDefault {
				c.fail(cs.Pos, "duplicate 'default' branch in switch")
			}
			seenDefault = true
			continue
		}
		if seenDefault {
			c.fail(cs.Pos, "unreachable branch after 'default' in switch")
		}
	}
	if head.Kind == TaggedEnum {
		c.switchTaggedEnum(s, head)
		return
	}
	seen := map[string]bool{}
	enter := c.snapshotMoved()
	out := c.snapshotMoved()
	for _, cs := range s.Cases {
		if cs.Pattern != nil {
			c.fail(cs.Pattern.Pos, "variant destructuring pattern requires a tagged enum switch expression, got %s", head)
			c.runBranch(enter, cs.Body, out)
			continue
		}
		for _, l := range cs.Labels {
			if !c.labelIsConstant(l) {
				c.fail(l.Where(), "switch case label must be a literal, const, or enum member")
			}
			lt := c.exprExpected(l, head)
			_ = lt
			key := labelKey(l)
			if seen[key] {
				c.fail(l.Where(), "duplicate switch case label")
			}
			seen[key] = true
		}
		c.runBranch(enter, cs.Body, out)
	}
	c.moved = out
	if head.Kind == Enum {
		want := len(c.types[head.Name].enum.Members)
		if len(seen) < want && !s.HasDefault {
			c.fail(s.Where(), "non-exhaustive switch on enum '%s'; add missing cases or 'default'", bareName(head.Name))
		}
		if len(seen) >= want {
			c.covered[s] = true
			if s.HasDefault {
				for _, cs := range s.Cases {
					if cs.Labels == nil && cs.Pattern == nil {
						c.fail(cs.Pos, "unreachable 'default' branch in exhaustive switch on enum '%s'", bareName(head.Name))
					}
				}
			}
		}
	}
	if head.Kind == Bool && allBoolLabels(s.Cases) {
		c.covered[s] = true
	}
	if head.Kind == Bool && s.HasDefault {
		for _, cs := range s.Cases {
			if cs.Labels == nil {
				continue
			}
			if allBoolLabels(s.Cases) {
				c.fail(cs.Pos, "unreachable 'default' branch in exhaustive boolean switch")
			}
		}
	}
}

func (c *Checker) switchTaggedEnum(s *ast.Switch, head Type) {
	te, ok := c.taggedEnumInfo(head.Name)
	if !ok {
		return
	}
	byName := map[string]*EnumVariantInfo{}
	for i := range te.Variants {
		byName[te.Variants[i].Name] = &te.Variants[i]
	}
	seen := map[string]bool{}
	enter := c.snapshotMoved()
	out := c.snapshotMoved()

	for _, cs := range s.Cases {
		if cs.Labels == nil && cs.Pattern == nil {
			// `default` branch
			if len(seen) >= len(te.Variants) {
				c.fail(cs.Pos, "unreachable 'default' branch in exhaustive switch on enum '%s'", bareName(head.Name))
			}
			c.runBranch(enter, cs.Body, out)
			continue
		}
		if cs.Pattern != nil {
			pat := cs.Pattern
			if pat.EnumName != "" {
				dn, _, found := c.typeNameFor(pat.EnumName, pat.Pos)
				baseHead := head.Name
				if idx := strings.IndexByte(baseHead, '<'); idx >= 0 {
					baseHead = baseHead[:idx]
				}
				if !found || (dn != head.Name && dn != baseHead) {
					c.fail(pat.Pos, "pattern qualifier '%s' does not match switch enum '%s'", pat.EnumName, head)
				}
			}
			v, exists := byName[pat.Variant]
			if !exists {
				c.fail(pat.Pos, "enum '%s' has no variant '%s'", head, pat.Variant)
				c.runBranch(enter, cs.Body, out)
				continue
			}
			if len(v.Fields) == 0 {
				c.fail(pat.Pos, "unit variant '%s.%s' has no payload fields to destructure", bareName(head.Name), v.Name)
				c.runBranch(enter, cs.Body, out)
				continue
			}
			if seen[v.Name] {
				c.fail(pat.Pos, "duplicate switch case for variant '%s'", v.Name)
			}
			seen[v.Name] = true
			if len(pat.Bindings) != len(v.Fields) {
				c.fail(pat.Pos, "variant '%s.%s' has %d payload field(s), got %d binding(s)",
					bareName(head.Name), v.Name, len(v.Fields), len(pat.Bindings))
				c.runBranch(enter, cs.Body, out)
				continue
			}
			hasTake := false
			for _, b := range pat.Bindings {
				if b.Take {
					hasTake = true
					break
				}
			}
			if hasTake && c.isReadBorrow(s.Head) {
				c.fail(pat.Pos, "cannot 'take' payload from a read-only borrow in switch")
			}
			c.runTaggedPatternBranch(enter, s.Head, head, cs, v, hasTake, out)
			continue
		}
		// Unit variant label(s)
		for _, l := range cs.Labels {
			vName := ""
			switch x := l.(type) {
			case *ast.Name:
				vName = x.Text
			case *ast.Member:
				if n, ok := x.What.(*ast.Name); ok {
					dn, _, found := c.typeNameFor(n.Text, x.Where())
					baseHead := head.Name
					if idx := strings.IndexByte(baseHead, '<'); idx >= 0 {
						baseHead = baseHead[:idx]
					}
					if !found || (dn != head.Name && dn != baseHead) {
						c.fail(x.Where(), "case label qualifier '%s' does not match switch enum '%s'", n.Text, head)
					}
				}
				vName = x.NameText
			default:
				c.fail(l.Where(), "switch case label on tagged enum '%s' must be a variant name", head)
				continue
			}
			v, exists := byName[vName]
			if !exists {
				c.fail(l.Where(), "enum '%s' has no variant '%s'", head, vName)
				continue
			}
			if len(v.Fields) > 0 {
				c.fail(l.Where(), "payload variant '%s.%s' must bind its %d field(s) in switch",
					bareName(head.Name), v.Name, len(v.Fields))
				continue
			}
			if seen[v.Name] {
				c.fail(l.Where(), "duplicate switch case for variant '%s'", v.Name)
			}
			seen[v.Name] = true
			if c.facts != nil {
				c.facts.Types[l] = head
				c.facts.LabelTags[l] = v.Tag
			}
		}
		c.runBranch(enter, cs.Body, out)
	}
	c.moved = out

	if len(seen) < len(te.Variants) && !s.HasDefault {
		var missing []string
		for _, v := range te.Variants {
			if !seen[v.Name] {
				missing = append(missing, v.Name)
			}
		}
		c.fail(s.Where(), "non-exhaustive switch on enum '%s'; missing variant(s): %s",
			head, strings.Join(missing, ", "))
	}
	if len(seen) >= len(te.Variants) {
		c.covered[s] = true
	}
}

func (c *Checker) runTaggedPatternBranch(enter map[string]moveInfo, headExpr ast.Expr, head Type, cs *ast.Case, v *EnumVariantInfo, hasTake bool, out map[string]moveInfo) {
	c.moved = c.snapshotOf(enter)
	savedNarrow := c.pushNarrow()
	c.openScope()

	// If any binding uses `take` on a named scrutinee variable, mark the scrutinee moved
	// on this arm so it cannot be read in a partially moved state inside or after the switch.
	if hasTake {
		if n, ok := headExpr.(*ast.Name); ok && !c.isReadBorrow(headExpr) {
			c.markMovedTyped(n, head)
		}
	}

	fact := CasePatternFact{
		EnumName:    head.Name,
		VariantName: v.Name,
		VariantTag:  v.Tag,
		Bindings:    make([]CaseBindingFact, 0, len(cs.Pattern.Bindings)),
	}
	borrowedNames := make([]string, 0, len(cs.Pattern.Bindings))
	seenBind := map[string]bool{}
	for i, b := range cs.Pattern.Bindings {
		c.checkName(b.NameText, b.Pos)
		if seenBind[b.NameText] {
			c.fail(b.Pos, "duplicate pattern binding '%s'", b.NameText)
		}
		seenBind[b.NameText] = true
		ft := v.Fields[i].Typ
		decl := &ast.Decl{Pos: b.Pos, NameText: b.NameText}
		c.declareNode(b.NameText, ft, b.Pos, decl)
		c.moved[b.NameText] = moveInfo{}
		if !b.Take && isExclusiveType(ft) {
			c.borrowed[b.NameText] = borrowLoop
			borrowedNames = append(borrowedNames, b.NameText)
		}
		fact.Bindings = append(fact.Bindings, CaseBindingFact{
			Decl:     decl,
			FieldOff: v.Fields[i].Off,
			Typ:      ft,
			Take:     b.Take,
		})
	}
	if c.facts != nil {
		c.facts.CasePatterns[cs] = fact
	}

	for _, st := range cs.Body {
		c.stmt(st)
	}
	for _, nm := range borrowedNames {
		delete(c.borrowed, nm)
	}
	c.closeScope()
	c.popNarrow(savedNarrow)
	for k, mv := range c.moved {
		if !mv.moved || enter[k].moved {
			continue
		}
		merged := out[k]
		merged.moved = true
		for _, r := range mv.origins {
			merged.addOrigin(r)
		}
		out[k] = merged
	}
}

func allBoolLabels(cases []*ast.Case) bool {
	have := map[string]bool{}
	for _, cs := range cases {
		for _, l := range cs.Labels {
			if lit, ok := l.(*ast.Lit); ok {
				have[lit.Kind] = true
			}
		}
	}
	return have["true"] && have["false"]
}

func labelKey(e ast.Expr) string {
	if lit, ok := e.(*ast.Lit); ok {
		return lit.Kind + ":" + lit.Text
	}
	if m, ok := e.(*ast.Member); ok {
		return m.NameText
	}
	if n, ok := e.(*ast.Name); ok {
		return "name:" + n.Text
	}
	return "?"
}

func (c *Checker) returnStmt(r *ast.Return) {
	if c.curFunc == nil {
		c.fail(r.Where(), "'return' is only allowed inside a function or method")
		return
	}
	want := c.curFunc.ret
	if want.Kind == NoRet {
		if r.Val != nil {
			c.fail(r.Where(), "void function '%s' cannot return a value", c.curFunc.fn.NameText)
		}
		return
	}
	if r.Val == nil {
		c.fail(r.Where(), "function '%s' must return a value of type %s", c.curFunc.fn.NameText, want)
		return
	}
	c.checkValueTransfer(r.Val, want, true)
	if c.facts == nil {
		return
	}
	for _, p := range c.curFunc.fn.Params {
		c.facts.Ownership.decl(p).ValueReturns++
	}
	retExpr := r.Val
	if tk, ok := retExpr.(*ast.Take); ok {
		retExpr = tk.What
	}
	if n, ok := retExpr.(*ast.Name); ok {
		if b, ok := c.facts.Binds[n]; ok && b.Param != nil {
			c.facts.Ownership.decl(b.Param).HandBack++
		}
	}
}

func switchable(t Type) string {
	switch t.Kind {
	case Enum, TaggedEnum, Int, Byte, Unicode, Bool, Str:
		return ""
	case ErrT:
		return ""
	}
	return "switch expression must have type enum, int, byte, unicode, boolean, or string"
}

// takeFrom records ownership transfer when binding, assigning to a field, or returning a value.
// Value types are copied and strings share immutable storage; mutable reference types transfer
// ownership (invalidating a local variable or zeroing a mutable class field) and reject borrows.
func (c *Checker) takeFrom(v ast.Expr, t Type) {
	if t.ByValue() || t.Kind == ErrT || t.Kind == Null {
		return
	}
	if t.Kind == Str {
		return
	}
	if c.borrowRead[v] {
		c.fail(v.Where(), "cannot transfer ownership of read-only borrow; extract it with remove_at, take, or take_at")
		return
	}
	if n, ok := v.(*ast.Name); ok {
		if c.markFieldTaken(n, t) {
			return
		}
		c.markMoved(n)
		return
	}
	c.markFieldTaken(v, t)
}
