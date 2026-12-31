// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// Type checking and ownership rules for `thread.start(worker, take argument)`.
//
// `thread.start` returns `Thread<R>`, where `R` is the return type of `worker` (so `wait()`
// yields `R`). The first argument must be a non-generic top-level function or an `fn`-typed
// variable taking exactly one `take` parameter and returning a non-void value. Both the
// parameter type and the return type must be safe to transfer across threads: scalar value
// types, structs, `string`, or `class` instances. `export shared` variables and read-only
// borrows cannot be passed to another thread.

package check

import (
	"neflang.org/nf/internal/ast"
)

// crossThreadOK reports whether values of type t may be transferred across a thread boundary.
// Under single `take` ownership, uniquely owned heap types (containers, tagged enums, Json,
// Bytes, class handles) move safely across threads without shared mutable aliasing.
// Function values, boxed `object`, and OS/runtime handles remain rejected.
func crossThreadOK(t Type) bool {
	switch t.Kind {
	case Str, Class, TaggedEnum, Json, Bytes:
		return true
	case List, Set:
		return len(t.Args) == 1 && crossThreadOK(t.Args[0])
	case Dict:
		return len(t.Args) == 2 && crossThreadOK(t.Args[0]) && crossThreadOK(t.Args[1])
	case Channel:
		return len(t.Args) == 1 && crossThreadOK(t.Args[0])
	}
	return t.ByValue() && t.Kind != FuncVal
}

// threadStart type-checks `thread.start(worker, take arg)` and returns `Thread<R>`.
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
	c.checkCallTakeOverlap(call, nil)
	workerExpr := call.Args[wIdx]
	argExpr := call.Args[aIdx]
	if tk, ok := workerExpr.(*ast.Take); ok {
		c.fail(tk.Where(), "parameter does not take ownership; remove 'take'")
		workerExpr = tk.What
	}
	sig, vt, ok := c.threadTarget(workerExpr)
	if !ok {
		return errType
	}
	if len(sig.params) != 1 {
		c.fail(workerExpr.Where(), "thread entry function '%s' takes %d parameter(s); expected 1",
			c.threadTargetName(workerExpr), len(sig.params))
		return errType
	}
	if !sig.params[0].Take {
		c.fail(workerExpr.Where(), "thread entry function '%s' parameter must be declared 'take'",
			c.threadTargetName(workerExpr))
	}
	if sig.ret.Kind == NoRet {
		c.fail(workerExpr.Where(), "thread entry function '%s' must return a value",
			c.threadTargetName(workerExpr))
		return errType
	}
	if !crossThreadOK(sig.params[0].Typ) {
		c.fail(argExpr.Where(), "type %s cannot be sent across threads", sig.params[0].Typ)
	} else {
		c.checkTakeParamArg(argExpr, sig.params[0].Typ)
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
		fi = c.funcSig(fi.key, fi)
		params := make([]Type, 0, len(fi.params))
		takes := make([]bool, 0, len(fi.params))
		for _, p := range fi.params {
			params = append(params, p.Typ)
			takes = append(takes, p.Take)
		}
		return fi, funcTypeOfTake(fi.ret, params, takes), true
	}
	v, has := c.lookup(n.Text)
	if !has || v.typ.Kind != FuncVal {
		c.fail(e.Where(), "first argument to thread.start must be a top-level function or 'fn' variable")
		return funcInfo{}, errType, false
	}
	ret := v.typ.Args[0]
	params := make([]Param, 0, len(v.typ.Args)-1)
	for i, p := range v.typ.Args[1:] {
		params = append(params, Param{Typ: p, Take: v.typ.paramTake(i)})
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
