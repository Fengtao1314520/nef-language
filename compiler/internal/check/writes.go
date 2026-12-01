// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// Interprocedural parameter-mutation summary and aliasing check at call sites.
//
// For example:
//
//	method sink(xs: list<Item>, one: Item) { xs.clear() }
//	sink(a, a[0]) // rejected: `a[0]` borrows an element while `xs.clear()` frees it
//
// Each function is summarized by which parameters (and field paths) it mutates directly
// via assignment, increment/decrement, or container `clear`/`remove`/`set`, propagated
// to a fixed point across same-file top-level calls. Method and cross-package calls remain
// protected at runtime by `@free_guarded` (error 10097).
package check

import (
	"strings"

	"neflang.org/nf/internal/ast"
)

// writeScan collects direct parameter writes and forwarding call edges within one function body.
type writeScan struct {
	params  map[string]int
	written []bool
	fields  []map[string]bool // Mutated field paths per parameter (e.g. "xs", "xs.y"); empty means whole-parameter mutation.
	calls   []writeForward
	root    string // Enclosing package root used to qualify same-package callees.
}

// writeForward records parameter names passed directly at each argument slot of a call to key.
type writeForward struct {
	key  string
	args []string
}

// summarizeWrites computes the fixed-point parameter-mutation summary after collecting all
// declarations and before checking function bodies.
func (c *Checker) summarizeWrites() {
	c.writes = map[string][]bool{}
	c.writeFields = map[string][]map[string]bool{}
	type rec struct {
		key  string
		scan *writeScan
	}
	var recs []*rec
	for key, fi := range c.funcs {
		if fi.fn == nil || len(fi.fn.Body) == 0 {
			continue
		}
		sc := &writeScan{params: map[string]int{}, written: make([]bool, len(fi.fn.Params)), fields: make([]map[string]bool, len(fi.fn.Params))}
		for i, p := range fi.fn.Params {
			sc.params[p.NameText] = i
		}
		if root, ok := c.prog.packageOf(fi.file.Path); ok {
			sc.root = root
		}
		scanStmts(fi.fn.Body, sc)
		recs = append(recs, &rec{key: key, scan: sc})
	}

	// Seed direct writes before running fixed-point propagation over call edges.
	for _, r := range recs {
		c.writes[r.key] = r.scan.written
		c.writeFields[r.key] = r.scan.fields
	}
	for changed := true; changed; {
		changed = false
		for _, r := range recs {
			for _, fw := range r.scan.calls {
				callee, ok := c.writes[fw.key]
				if !ok {
					continue
				}
				for i, name := range fw.args {
					if name == "" || i >= len(callee) || !callee[i] {
						continue
					}
					j := r.scan.params[name]
					if j >= len(r.scan.fields) {
						continue
					}
					if r.scan.fields[j] == nil {
						r.scan.fields[j] = map[string]bool{}
					}
					for f := range calleeFields(c, fw.key, i) {
						if !r.scan.fields[j][f] {
							r.scan.fields[j][f] = true
							changed = true
						}
					}
					if !r.scan.written[j] {
						r.scan.written[j] = true
						changed = true
					}
				}
			}
		}
	}
	for _, r := range recs {
		c.writes[r.key] = r.scan.written
		c.writeFields[r.key] = r.scan.fields
		if c.facts != nil {
			c.facts.Writes[r.key] = r.scan.written
		}
	}
}

// scanStmts records direct parameter mutations and call forwards across a statement list.
func scanStmts(list []ast.Stmt, sc *writeScan) {
	for _, s := range list {
		switch x := s.(type) {
		case *ast.Assign:
			// `p = v`, `p[i] = v`, and `p.f = v` all count: indexed and field writes release the previous element.
			if n, ok := rootName(x.Target); ok {
				_, path := fieldPath(x.Target)
				sc.markField(n, path)
			}
			scanExpr(x.Target, sc)
			scanExpr(x.Value, sc)
		case *ast.Incdec:
			if n, ok := rootName(x.What); ok {
				_, path := fieldPath(x.What)
				sc.markField(n, path)
			}
			scanExpr(x.What, sc)
		case *ast.Decl:
			scanExpr(x.Value, sc)
		case *ast.ExprStmt:
			scanExpr(x.E, sc)
		case *ast.Return:
			scanExpr(x.Val, sc)
		case *ast.If:
			for _, cond := range x.Conds {
				scanExpr(cond, sc)
			}
			for _, body := range x.Bodies {
				scanStmts(body, sc)
			}
			scanStmts(x.Else, sc)
		case *ast.While:
			scanExpr(x.Cond, sc)
			scanStmts(x.Body, sc)
		case *ast.For:
			scanExpr(x.From, sc)
			scanExpr(x.Until, sc)
			scanExpr(x.Iter, sc)
			scanStmts(x.Body, sc)
		case *ast.Switch:
			scanExpr(x.Head, sc)
			for _, cs := range x.Cases {
				for _, l := range cs.Labels {
					scanExpr(l, sc)
				}
				scanStmts(cs.Body, sc)
			}
		case *ast.Try:
			scanStmts(x.Body, sc)
			scanStmts(x.Catch, sc)
			scanStmts(x.Finally, sc)
		}
	}
}

// scanExpr visits expressions to detect mutating container method calls and bare-name call forwards.
func scanExpr(e ast.Expr, sc *writeScan) {
	switch x := e.(type) {
	case nil:
		return
	case *ast.Name, *ast.Lit:
		return
	case *ast.Call:
		if m, ok := x.Callee.(*ast.Member); ok {
			switch m.NameText {
			case "clear", "remove", "set":
				if n, ok := rootName(m.What); ok {
					_, path := fieldPath(m.What)
					sc.markField(n, path)
				}
			}
		}
		if n, ok := x.Callee.(*ast.Name); ok {
			fw := writeForward{key: qualKey(sc.root, n.Text), args: make([]string, len(x.Args))}
			for i, a := range x.Args {
				if an, ok := a.(*ast.Name); ok {
					if _, is := sc.params[an.Text]; is {
						fw.args[i] = an.Text
					}
				}
			}
			sc.calls = append(sc.calls, fw)
		}
		scanExpr(x.Callee, sc)
		for _, a := range x.Args {
			scanExpr(a, sc)
		}
	case *ast.Member:
		scanExpr(x.What, sc)
	case *ast.Index:
		scanExpr(x.What, sc)
		scanExpr(x.At, sc)
	case *ast.Binary:
		scanExpr(x.Left, sc)
		scanExpr(x.Right, sc)
	case *ast.Unary:
		scanExpr(x.What, sc)
	case *ast.Convert:
		scanExpr(x.What, sc)
	case *ast.Test:
		scanExpr(x.What, sc)
	case *ast.New:
		for _, f := range x.Fields {
			scanExpr(f.Value, sc)
		}
	case *ast.StructLit:
		for _, f := range x.Fields {
			scanExpr(f.Value, sc)
		}
	case *ast.ListLit:
		for _, it := range x.Items {
			scanExpr(it, sc)
		}
	case *ast.SetLit:
		for _, it := range x.Items {
			scanExpr(it, sc)
		}
	case *ast.MapLit:
		for _, p := range x.Pairs {
			scanExpr(p.Key, sc)
			scanExpr(p.Value, sc)
		}
	case *ast.Throw:
		scanExpr(x.Code, sc)
		scanExpr(x.Msg, sc)
	case *ast.Exit:
		scanExpr(x.Code, sc)
		scanExpr(x.Msg, sc)
	}
}

// mark records a whole-parameter mutation if name refers to a parameter.
func (sc *writeScan) mark(name string) {
	if j, ok := sc.params[name]; ok {
		sc.written[j] = true
	}
}

// markField records a mutation on field path of parameter name (or the whole parameter if path == "").
func (sc *writeScan) markField(name, path string) {
	if path == "" {
		sc.mark(name)
		return
	}
	if j, ok := sc.params[name]; ok {
		sc.written[j] = true
		if sc.fields[j] == nil {
			sc.fields[j] = map[string]bool{}
		}
		sc.fields[j][path] = true
	}
}

// rootName extracts the base identifier of an lvalue expression (`p`, `p[0]`, `p.f`, `p[0].f` -> `p`).
func rootName(e ast.Expr) (string, bool) {
	for {
		switch x := e.(type) {
		case *ast.Name:
			return x.Text, true
		case *ast.Index:
			e = x.What
		case *ast.Member:
			e = x.What
		case *ast.Convert:
			e = x.What
		default:
			return "", false
		}
	}
}

// fieldPath decomposes an expression into its root identifier and dotted field path
// (`p.xs[0]` -> ("p", "xs"), `p.xs.y[0]` -> ("p", "xs.y"), `a[0]` -> ("a", "")).
func fieldPath(e ast.Expr) (string, string) {
	var fields []string
	for {
		switch x := e.(type) {
		case *ast.Index:
			e = x.What
		case *ast.Convert:
			e = x.What
		case *ast.Member:
			fields = append(fields, x.NameText)
			e = x.What
		case *ast.Name:
			for i, j := 0, len(fields)-1; i < j; i, j = i+1, j-1 {
				fields[i], fields[j] = fields[j], fields[i]
			}
			return x.Text, strings.Join(fields, ".")
		default:
			return "", ""
		}
	}
}

// calleeFields returns the set of mutated field paths for the i-th parameter of callee key.
func calleeFields(c *Checker, key string, i int) map[string]bool {
	all := c.writeFields[key]
	if i >= len(all) || all[i] == nil {
		return nil
	}
	return all[i]
}

// checkBorrowedArgWrite rejects calls where an indexed borrow `a[...]` is passed alongside `a`
// (or an enclosing object) to a callee that mutates the underlying container.
func (c *Checker) checkBorrowedArgWrite(call *ast.Call, callee string) {
	writes := c.writes[callee]
	if len(writes) == 0 {
		return
	}
	for i, a := range call.Args {
		if _, ok := a.(*ast.Index); !ok {
			continue
		}
		// Strings use shared immutable storage and are not freed by container clear/overwrite.
		if c.exprTypeOf(a).Kind == Str {
			continue
		}
		borrowRoot, borrowFields := fieldPath(a)
		if borrowRoot == "" {
			continue
		}
		for j, b := range call.Args {
			if j == i || j >= len(writes) || !writes[j] {
				continue
			}
			contRoot, contFields := fieldPath(b)
			if contRoot != borrowRoot {
				continue
			}
			fs := calleeFields(c, callee, j)
			if len(fs) == 0 {
				if !pathPrefix(joinField(contFields, ""), borrowFields) {
					continue
				}
			} else {
				hit := false
				for f := range fs {
					if pathPrefix(joinField(contFields, f), borrowFields) {
						hit = true
						break
					}
				}
				if !hit {
					continue
				}
			}
			c.fail(call.Args[i].Where(), "cannot pass element borrowed from '%s' alongside '%s' to a function that mutates it", borrowRoot, borrowRoot)
			return
		}
	}
}

// joinField concatenates two dotted field paths, ignoring empty segments.
func joinField(a, b string) string {
	if a == "" {
		return b
	}
	if b == "" {
		return a
	}
	return a + "." + b
}

// pathPrefix reports whether p is a segment-wise prefix of f ("xs" prefixes "xs" and "xs.y", not "xsy").
func pathPrefix(p, f string) bool {
	if p == "" {
		return true
	}
	return f == p || strings.HasPrefix(f, p+".")
}

// borrowedFrom extracts the outermost container identifier of an index expression (`a[i][j]` -> `a`).
func borrowedFrom(e ast.Expr) (string, bool) {
	idx, ok := e.(*ast.Index)
	if !ok {
		return "", false
	}
	for {
		switch x := idx.What.(type) {
		case *ast.Name:
			return x.Text, true
		case *ast.Index:
			idx = x
		case *ast.Convert:
			if inner, ok := x.What.(*ast.Index); ok {
				idx = inner
				continue
			}
			return "", false
		default:
			return "", false
		}
	}
}
