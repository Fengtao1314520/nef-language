// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// Type checking and ownership rules for `thread.start(worker, argument)`.
//
// `thread.start` returns `Thread<R>`, where `R` is the return type of `worker` (so `wait()`
// yields `R`). The first argument must be a non-generic top-level function or an `fn`-typed
// variable taking exactly one parameter and returning a non-void value. Both the parameter
// type and the return type must be safe to transfer across threads: scalar value types,
// structs, `string`, or `class` instances. `export shared` variables and read-only borrows
// cannot be passed to another thread.

package check

import (
	"neflang.org/nf/internal/ast"
)

// noteThreadEntries scans all files before body checking to mark parameters of functions
// passed directly to `thread.start` in `threadTake`. Unlike ordinary user function parameters
// (which are read-only borrows), a thread entry parameter takes ownership of its argument
// and releases it when the worker thread finishes.
func (c *Checker) noteThreadEntries(order []*ast.File) {
	c.threadTake = map[*ast.Param]bool{}
	byPath := map[string]*ast.File{}
	for _, g := range c.prog.Files {
		byPath[g.Path] = g
	}
	for _, f := range order {
		local := map[string]*ast.Func{}
		for _, d := range f.Defs {
			if fn, ok := d.(*ast.Func); ok && !fn.IsMethod {
				local[fn.NameText] = fn
			}
		}
		fromImport := map[string]*ast.Func{}
		for _, imp := range f.Imports {
			var g *ast.File
			if imp.Package != "" {
				if path, ok := c.prog.PkgFacades[PkgRefKey(f.Path, imp.Package)]; ok {
					g = byPath[path]
				}
			} else if IsLocalImportPath(imp.Path) {
				g = byPath[ResolveImportPath(f.Path, imp.Path)]
			}
			if g == nil {
				continue
			}
			for _, in := range imp.Names {
				name := in.Name
				if in.Alias != "" {
					name = in.Alias
				}
				for _, d := range g.Defs {
					if fn, ok := d.(*ast.Func); ok && !fn.IsMethod && fn.NameText == in.Name && fn.Export {
						fromImport[name] = fn
					}
				}
			}
		}
		walkFileCalls(f, func(call *ast.Call) {
			if !isThreadStartCall(call) || len(call.Args) != 2 {
				return
			}
			workerIdx := 0
			if len(call.ArgNames) > 0 {
				for i, nm := range call.ArgNames {
					if nm == "worker" {
						workerIdx = i
						break
					}
				}
			}
			n, ok := call.Args[workerIdx].(*ast.Name)
			if !ok {
				return
			}
			fn, ok := local[n.Text]
			if !ok {
				fn, ok = fromImport[n.Text]
			}
			if !ok || len(fn.TypeParams) > 0 {
				return
			}
			for _, p := range fn.Params {
				c.threadTake[p] = true
			}
		})
	}
}

// isThreadStartCall syntactically matches `thread.start(...)` prior to full name resolution.
func isThreadStartCall(call *ast.Call) bool {
	m, ok := call.Callee.(*ast.Member)
	if !ok || m.NameText != "start" {
		return false
	}
	n, ok := m.What.(*ast.Name)
	return ok && n.Text == "thread"
}

// crossThreadOK reports whether values of type t may be transferred across a thread boundary.
func crossThreadOK(t Type) bool {
	if t.Kind == Str || t.Kind == Class {
		return true
	}
	return t.ByValue() && t.Kind != FuncVal
}

// threadStart type-checks `thread.start(worker, arg)` and returns `Thread<R>`.
func (c *Checker) threadStart(call *ast.Call) Type {
	return c.threadStartOrdered(call, nil)
}

func (c *Checker) threadStartOrdered(call *ast.Call, argForSlot []int) Type {
	wIdx, aIdx := 0, 1
	if argForSlot != nil {
		if len(argForSlot) != 2 || argForSlot[0] < 0 || argForSlot[1] < 0 {
			return errType
		}
		wIdx, aIdx = argForSlot[0], argForSlot[1]
	} else if len(call.Args) != 2 {
		c.fail(call.Where(), "'%s' expects %d argument(s), got %d", "thread.start", 2, len(call.Args))
		return errType
	}
	workerExpr := call.Args[wIdx]
	argExpr := call.Args[aIdx]
	sig, vt, ok := c.threadTarget(workerExpr)
	if !ok {
		return errType
	}
	if len(sig.params) != 1 {
		c.fail(workerExpr.Where(), "thread entry function '%s' takes %d parameter(s); expected 1",
			c.threadTargetName(workerExpr), len(sig.params))
		return errType
	}
	if sig.ret.Kind == NoRet {
		c.fail(workerExpr.Where(), "thread entry function '%s' must return a value",
			c.threadTargetName(workerExpr))
		return errType
	}
	if !crossThreadOK(sig.params[0].Typ) {
		c.fail(argExpr.Where(), "type %s cannot be sent across threads", sig.params[0].Typ)
	} else {
		c.exprExpected(argExpr, sig.params[0].Typ)
		// Mutable reference arguments transfer ownership to the spawned thread;
		// immutable strings are shared via their header flag without invalidating the source binding.
		if c.borrowRead[argExpr] && !sig.params[0].Typ.ByValue() && sig.params[0].Typ.Kind != Str {
			c.fail(argExpr.Where(), "cannot pass read-only borrow to another thread; extract ownership with remove_at, take, or take_at")
		} else if !c.markFieldTaken(argExpr, sig.params[0].Typ) {
			if n, ok := argExpr.(*ast.Name); ok && takesIntoCell(sig.params[0].Typ) &&
				sig.params[0].Typ.Kind != Str {
				c.markMoved(n)
			}
		}
	}
	if !crossThreadOK(sig.ret) {
		c.fail(workerExpr.Where(), "type %s cannot be sent across threads", sig.ret)
	}
	// Record both the expression's function-value type and its canonical symbol in Facts
	// so lowering resolves the worker's entry address uniformly.
	if n, isName := workerExpr.(*ast.Name); isName {
		if fi, has := c.funcs[c.key(n.Text)]; has && c.facts != nil {
			c.facts.FuncRefs[workerExpr] = fi.key
		}
	}
	if c.facts != nil {
		c.facts.Types[workerExpr] = vt
	}
	return Type{Kind: Thread, Name: "Thread", Args: []Type{sig.ret}}
}

// threadTarget resolves the first argument of `thread.start` as either a top-level function
// or an `fn`-typed variable, returning its signature and `FuncVal` type.
func (c *Checker) threadTarget(e ast.Expr) (funcInfo, Type, bool) {
	n, isName := e.(*ast.Name)
	if !isName {
		c.fail(e.Where(), "first argument to thread.start must be a top-level function or 'fn' variable")
		return funcInfo{}, errType, false
	}
	if fi, has := c.funcs[c.key(n.Text)]; has && fi.fn != nil {
		if len(fi.fn.TypeParams) > 0 {
			c.fail(e.Where(), "generic function '%s' requires explicit type arguments when used as a value", n.Text)
			return funcInfo{}, errType, false
		}
		params := make([]Type, 0, len(fi.params))
		for _, p := range fi.params {
			params = append(params, p.Typ)
		}
		return fi, funcTypeOf(fi.ret, params), true
	}
	v, has := c.lookup(n.Text)
	if !has || v.typ.Kind != FuncVal {
		c.fail(e.Where(), "first argument to thread.start must be a top-level function or 'fn' variable")
		return funcInfo{}, errType, false
	}
	ret := v.typ.Args[0]
	params := make([]Param, 0, len(v.typ.Args)-1)
	for _, p := range v.typ.Args[1:] {
		params = append(params, Param{Typ: p})
	}
	return funcInfo{key: n.Text, ret: ret, params: params}, v.typ, true
}

// threadTargetName returns the display name of the worker expression for diagnostics.
func (c *Checker) threadTargetName(e ast.Expr) string {
	if n, ok := e.(*ast.Name); ok {
		return n.Text
	}
	return "expression"
}

// checkThreadArg validates the type argument `T` in a `Thread<T>` type annotation.
func (c *Checker) checkThreadArg(t Type, where ast.Pos) {
	if !crossThreadOK(t) {
		c.fail(where, "type %s cannot be sent across threads", t)
	}
}
