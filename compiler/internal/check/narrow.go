// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// Flow-sensitive type and nullness narrowing for `is`, `== null`, `!= null`, `&&`, `||`,
// `else`, and early-exit guard clauses (`if (!(o is C)) { return }`, `if (x == null) { return }`).
//
// Narrowing is keyed by the variable's declaration node so inner declarations do not collide,
// invalidated on reassignment, and scoped to the block or conditional branch where it holds.
package check

import (
	"neflang.org/nf/internal/ast"
)

// narrowFact records a narrowed type and/or non-nullness for a specific variable declaration node.
type narrowFact struct {
	typ     Type
	was     Type
	decl    any
	nonNull bool
}

// pushNarrow clones and returns the active narrowing map before entering a conditional branch.
func (c *Checker) pushNarrow() map[string]narrowFact {
	saved := make(map[string]narrowFact, len(c.narrow))
	for k, v := range c.narrow {
		saved[k] = v
	}
	return saved
}

// popNarrow restores the narrowing map saved by pushNarrow.
func (c *Checker) popNarrow(saved map[string]narrowFact) {
	c.narrow = saved
}

// noteNarrow extracts facts that hold when e evaluates to true (`o is C`, `x != null`, `!sub`, `a && b`).
func (c *Checker) noteNarrow(e ast.Expr) {
	switch x := e.(type) {
	case *ast.Test:
		n, ok := x.What.(*ast.Name)
		if !ok {
			return
		}
		var to Type
		have := false
		if c.facts != nil {
			to, have = c.facts.Tests[x]
		}
		if !have {
			// When checking without Facts (e.g. `nf check`), resolve the target type on demand.
			to = c.resolveType(x.Typ, x.Where())
		}
		if to.Kind != Class && to.Kind != Struct {
			return
		}
		v, ok := c.lookup(n.Text)
		if !ok || v.node == nil {
			return
		}
		c.narrow[n.Text] = narrowFact{typ: to, was: v.typ, decl: v.node, nonNull: true}
	case *ast.Unary:
		if x.Op == "!" {
			c.noteNarrowFalse(x.What)
		}
	case *ast.Binary:
		switch x.Op {
		case "&&":
			c.noteNarrow(x.Left)
			c.noteNarrow(x.Right)
		case "!=":
			if name, ok := nullComparedName(x); ok {
				c.markNonNull(name)
			}
		}
	}
}

// noteNarrowFalse extracts facts that hold when e evaluates to false (`!(o is C)`, `x == null`, `a || b`).
func (c *Checker) noteNarrowFalse(e ast.Expr) {
	switch x := e.(type) {
	case *ast.Unary:
		if x.Op == "!" {
			c.noteNarrow(x.What)
		}
	case *ast.Binary:
		switch x.Op {
		case "||":
			c.noteNarrowFalse(x.Left)
			c.noteNarrowFalse(x.Right)
		case "==":
			if name, ok := nullComparedName(x); ok {
				c.markNonNull(name)
			}
		}
	}
}

// nullComparedName extracts the variable name from `name == null` / `null == name` (or `!=`).
func nullComparedName(b *ast.Binary) (string, bool) {
	if lit, ok := b.Right.(*ast.Lit); ok && lit.Kind == "null" {
		if n, ok := b.Left.(*ast.Name); ok {
			return n.Text, true
		}
	}
	if lit, ok := b.Left.(*ast.Lit); ok && lit.Kind == "null" {
		if n, ok := b.Right.(*ast.Name); ok {
			return n.Text, true
		}
	}
	return "", false
}

// markNonNull records that name is known to be non-null while preserving any existing type narrowing.
func (c *Checker) markNonNull(name string) {
	v, ok := c.lookup(name)
	if !ok || v.node == nil || !v.typ.Nullable() {
		return
	}
	if nf, had := c.narrow[name]; had && nf.decl == v.node && sameType(nf.was, v.typ) {
		nf.nonNull = true
		c.narrow[name] = nf
		return
	}
	c.narrow[name] = narrowFact{was: v.typ, decl: v.node, nonNull: true}
}

// narrowed returns the active narrowed type for name if its declaration node and static type match.
func (c *Checker) narrowed(name string, v scopeVar) (Type, bool) {
	nf, ok := c.narrow[name]
	if !ok || nf.typ.Kind == 0 || v.node == nil || nf.decl != v.node || !sameType(nf.was, v.typ) {
		return Type{}, false
	}
	return nf.typ, true
}

// isNarrowNonNull reports whether name is currently narrowed to non-null for v's declaration.
func (c *Checker) isNarrowNonNull(name string, v scopeVar) bool {
	nf, ok := c.narrow[name]
	return ok && nf.nonNull && v.node != nil && nf.decl == v.node && sameType(nf.was, v.typ)
}

// applyIfExitNarrow applies surviving guard-clause narrowings after an `if` statement and clears
// any narrowed variables reassigned in non-exiting arms.
func (c *Checker) applyIfExitNarrow(st *ast.If) {
	allArmsExit := true
	for _, body := range st.Bodies {
		if !c.alwaysExits(body) {
			allArmsExit = false
			break
		}
	}
	if !st.HasElse {
		if allArmsExit {
			for _, cond := range st.Conds {
				c.noteNarrowFalse(cond)
			}
			return
		}
		for _, body := range st.Bodies {
			if !c.alwaysExits(body) {
				c.clearAssignedNarrow(body)
			}
		}
		return
	}
	elseExits := c.alwaysExits(st.Else)
	if allArmsExit && !elseExits {
		for _, cond := range st.Conds {
			c.noteNarrowFalse(cond)
		}
		c.clearAssignedNarrow(st.Else)
		return
	}
	if len(st.Conds) == 1 && !c.alwaysExits(st.Bodies[0]) && elseExits {
		c.noteNarrow(st.Conds[0])
		c.clearAssignedNarrow(st.Bodies[0])
		return
	}
	for _, body := range st.Bodies {
		if !c.alwaysExits(body) {
			c.clearAssignedNarrow(body)
		}
	}
	if !elseExits {
		c.clearAssignedNarrow(st.Else)
	}
}

// alwaysExits reports whether every execution path through body exits via return, throw, exit,
// break, or continue so control cannot fall through to statements after the block.
func (c *Checker) alwaysExits(body []ast.Stmt) bool {
	for _, s := range body {
		switch st := s.(type) {
		case *ast.Return, *ast.Break, *ast.Continue:
			return true
		case *ast.ExprStmt:
			switch st.E.(type) {
			case *ast.Throw, *ast.Exit:
				return true
			}
		case *ast.If:
			if st.HasElse && c.alwaysExits(st.Else) {
				all := true
				for _, b := range st.Bodies {
					if !c.alwaysExits(b) {
						all = false
						break
					}
				}
				if all {
					return true
				}
			}
		case *ast.Try:
			if c.alwaysExits(st.Body) && (!st.HasCatch || c.alwaysExits(st.Catch)) {
				return true
			}
		case *ast.Switch:
			if st.HasDefault || c.covered[st] {
				all := true
				for _, cs := range st.Cases {
					if !c.alwaysExits(cs.Body) {
						all = false
						break
					}
				}
				if all {
					return true
				}
			}
		}
	}
	return false
}

// clearAssignedNarrow discards narrowing for any identifier reassigned inside stmts.
func (c *Checker) clearAssignedNarrow(stmts []ast.Stmt) {
	for _, s := range stmts {
		switch st := s.(type) {
		case *ast.Assign:
			if n, ok := st.Target.(*ast.Name); ok {
				delete(c.narrow, n.Text)
			}
		case *ast.Incdec:
			if n, ok := st.What.(*ast.Name); ok {
				delete(c.narrow, n.Text)
			}
		case *ast.If:
			for _, b := range st.Bodies {
				c.clearAssignedNarrow(b)
			}
			c.clearAssignedNarrow(st.Else)
		case *ast.While:
			c.clearAssignedNarrow(st.Body)
		case *ast.For:
			c.clearAssignedNarrow(st.Body)
		case *ast.Switch:
			for _, cs := range st.Cases {
				c.clearAssignedNarrow(cs.Body)
			}
		case *ast.Try:
			c.clearAssignedNarrow(st.Body)
			c.clearAssignedNarrow(st.Catch)
			c.clearAssignedNarrow(st.Finally)
		}
	}
}
