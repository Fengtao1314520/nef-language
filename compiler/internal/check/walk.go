// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// Pre-check AST call visitor used to discover thread entry functions (`thread.start(fn, arg)`)
// before checking function bodies, so the entry parameter is marked as taking ownership rather
// than treated as a read-only borrow.
package check

import "neflang.org/nf/internal/ast"

// walkFileCalls visits every call expression in a file's declarations and top-level statements.
func walkFileCalls(f *ast.File, visit func(*ast.Call)) {
	for _, d := range f.Defs {
		switch x := d.(type) {
		case *ast.Func:
			walkFuncCalls(x, visit)
		case *ast.Object:
			for _, m := range x.Methods {
				walkFuncCalls(m, visit)
			}
		}
	}
	walkStmtCalls(f.Stmts, visit)
}

// walkFuncCalls visits call expressions in parameter defaults and the function body.
func walkFuncCalls(fn *ast.Func, visit func(*ast.Call)) {
	for _, p := range fn.Params {
		walkExprCalls(p.Default, visit)
	}
	walkStmtCalls(fn.Body, visit)
}

func walkStmtCalls(ss []ast.Stmt, visit func(*ast.Call)) {
	for _, s := range ss {
		switch x := s.(type) {
		case *ast.Decl:
			walkExprCalls(x.Value, visit)
		case *ast.Assign:
			walkExprCalls(x.Target, visit)
			walkExprCalls(x.Value, visit)
		case *ast.Incdec:
			walkExprCalls(x.What, visit)
		case *ast.ExprStmt:
			walkExprCalls(x.E, visit)
		case *ast.If:
			for _, c := range x.Conds {
				walkExprCalls(c, visit)
			}
			for _, b := range x.Bodies {
				walkStmtCalls(b, visit)
			}
			walkStmtCalls(x.Else, visit)
		case *ast.While:
			walkExprCalls(x.Cond, visit)
			walkStmtCalls(x.Body, visit)
		case *ast.For:
			if x.Var != nil {
				walkExprCalls(x.Var.Value, visit)
			}
			walkExprCalls(x.From, visit)
			walkExprCalls(x.Until, visit)
			walkExprCalls(x.Iter, visit)
			walkStmtCalls(x.Body, visit)
		case *ast.Switch:
			walkExprCalls(x.Head, visit)
			for _, c := range x.Cases {
				for _, l := range c.Labels {
					walkExprCalls(l, visit)
				}
				walkStmtCalls(c.Body, visit)
			}
		case *ast.Return:
			walkExprCalls(x.Val, visit)
		case *ast.Try:
			walkStmtCalls(x.Body, visit)
			walkStmtCalls(x.Catch, visit)
			walkStmtCalls(x.Finally, visit)
		}
	}
}

func walkExprCalls(e ast.Expr, visit func(*ast.Call)) {
	if e == nil {
		return
	}
	switch x := e.(type) {
	case *ast.Binary:
		walkExprCalls(x.Left, visit)
		walkExprCalls(x.Right, visit)
	case *ast.Unary:
		walkExprCalls(x.What, visit)
	case *ast.Convert:
		walkExprCalls(x.What, visit)
	case *ast.Test:
		walkExprCalls(x.What, visit)
	case *ast.Call:
		visit(x)
		walkExprCalls(x.Callee, visit)
		for _, a := range x.Args {
			walkExprCalls(a, visit)
		}
	case *ast.Index:
		walkExprCalls(x.What, visit)
		walkExprCalls(x.At, visit)
	case *ast.Member:
		walkExprCalls(x.What, visit)
	case *ast.StructLit:
		for _, f := range x.Fields {
			walkExprCalls(f.Value, visit)
		}
	case *ast.New:
		for _, f := range x.Fields {
			walkExprCalls(f.Value, visit)
		}
	case *ast.ListLit:
		for _, it := range x.Items {
			walkExprCalls(it, visit)
		}
	case *ast.Interp:
		for _, pt := range x.Parts {
			if pt.Expr != nil {
				walkExprCalls(pt.Expr, visit)
			}
		}
	case *ast.MapLit:
		for _, p := range x.Pairs {
			walkExprCalls(p.Key, visit)
			walkExprCalls(p.Value, visit)
		}
	case *ast.SetLit:
		for _, it := range x.Items {
			walkExprCalls(it, visit)
		}
	case *ast.Throw:
		walkExprCalls(x.Code, visit)
		walkExprCalls(x.Msg, visit)
	case *ast.Exit:
		walkExprCalls(x.Code, visit)
		walkExprCalls(x.Msg, visit)
	}
}
