// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// Flow-sensitive type narrowing for `if (o is C)` conditions and `&&` chains.
//
// Within the positive branch of `o is C` (or the right-hand operand of `o is C && ...`),
// `o` is narrowed to `C` without requiring an explicit `as C` cast. Narrowing is keyed by
// the variable's declaration node so inner declarations do not collide, and is discarded
// on branch exit (`else` and `||` do not narrow).
package check

import (
	"neflang.org/nf/internal/ast"
)

// narrowFact records a narrowed type for a specific variable declaration node.
type narrowFact struct {
	typ  Type
	was  Type
	decl any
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

// noteNarrow extracts positive `name is ClassOrStruct` narrowings from e (descending into `&&`).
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
		c.narrow[n.Text] = narrowFact{typ: to, was: v.typ, decl: v.node}
	case *ast.Binary:
		if x.Op == "&&" {
			c.noteNarrow(x.Left)
			c.noteNarrow(x.Right)
		}
	}
}

// narrowed returns the active narrowed type for name if its declaration node and static type match.
func (c *Checker) narrowed(name string, v scopeVar) (Type, bool) {
	nf, ok := c.narrow[name]
	if !ok || v.node == nil || nf.decl != v.node || !sameType(nf.was, v.typ) {
		return Type{}, false
	}
	return nf.typ, true
}
