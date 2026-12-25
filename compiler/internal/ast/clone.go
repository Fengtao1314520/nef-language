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

package ast

import "fmt"

// Deep-copy helpers for generic AST instantiation.
//
// Because the type checker indexes inferred types and resolution metadata by
// AST node pointer, each generic instantiation (e.g., `Box<int>` vs. `Box<string>`)
// requires distinct AST nodes so per-instantiation type information remains
// isolated. Cloned nodes preserve original source positions for diagnostics
// and editor navigation.

// CloneFunc returns a deep copy of f with fresh parameter, return-type, and
// body statement nodes while preserving identifiers and source positions.
func CloneFunc(f *Func) *Func {
	if f == nil {
		return nil
	}
	out := &Func{
		Pos:        f.Pos,
		Export:     f.Export,
		NameText:   f.NameText,
		NamePos:    f.NamePos,
		TypeParams: cloneTypeParams(f.TypeParams),
		Ret:        CloneType(f.Ret),
		IsMethod:   f.IsMethod,
	}
	if f.Params != nil {
		out.Params = make([]*Param, 0, len(f.Params))
		for _, p := range f.Params {
			out.Params = append(out.Params, &Param{
				Pos:      p.Pos,
				Take:     p.Take,
				NameText: p.NameText,
				Typ:      CloneType(p.Typ),
				Default:  cloneExpr(p.Default),
			})
		}
	}
	out.Body = CloneStmts(f.Body)
	return out
}

func cloneAttrs(attrs []*Attr) []*Attr {
	if attrs == nil {
		return nil
	}
	out := make([]*Attr, len(attrs))
	for i, a := range attrs {
		cp := &Attr{Pos: a.Pos, Name: a.Name}
		if a.Args != nil {
			cp.Args = make([]AttrArg, len(a.Args))
			copy(cp.Args, a.Args)
		}
		out[i] = cp
	}
	return out
}

// CloneObject returns a deep copy of a struct or class declaration with fresh
// field and method AST nodes. The Base expression is shared because interfaces
// are non-generic.
func CloneObject(o *Object) *Object {
	if o == nil {
		return nil
	}
	out := &Object{
		Pos:        o.Pos,
		Attrs:      cloneAttrs(o.Attrs),
		Kind:       o.Kind,
		Export:     o.Export,
		NameText:   o.NameText,
		TypeParams: cloneTypeParams(o.TypeParams),
		Base:       o.Base,
	}
	if o.Fields != nil {
		out.Fields = make([]*Field, 0, len(o.Fields))
		for _, f := range o.Fields {
			out.Fields = append(out.Fields, &Field{Pos: f.Pos, Attrs: cloneAttrs(f.Attrs), NameText: f.NameText, Typ: CloneType(f.Typ)})
		}
	}
	if o.Methods != nil {
		out.Methods = make([]*Func, 0, len(o.Methods))
		for _, m := range o.Methods {
			out.Methods = append(out.Methods, CloneFunc(m))
		}
	}
	return out
}

// CloneEnum returns a deep copy of an enum declaration with fresh type-parameter,
// member-value, and variant-field AST nodes for generic enum instantiation.
func CloneEnum(e *Enum) *Enum {
	if e == nil {
		return nil
	}
	out := &Enum{
		Pos:        e.Pos,
		Attrs:      cloneAttrs(e.Attrs),
		Export:     e.Export,
		NameText:   e.NameText,
		TypeParams: cloneTypeParams(e.TypeParams),
	}
	if e.Members != nil {
		out.Members = make([]EnumMember, 0, len(e.Members))
		for _, m := range e.Members {
			cm := EnumMember{
				Pos:      m.Pos,
				NameText: m.NameText,
				Value:    cloneExpr(m.Value),
			}
			if m.Fields != nil {
				cm.Fields = make([]*Field, 0, len(m.Fields))
				for _, f := range m.Fields {
					cm.Fields = append(cm.Fields, &Field{Pos: f.Pos, Attrs: cloneAttrs(f.Attrs), NameText: f.NameText, Typ: CloneType(f.Typ)})
				}
			}
			out.Members = append(out.Members, cm)
		}
	}
	return out
}

// CloneStmts returns a deep copy of ss, preserving nil vs. empty slice distinction.
func CloneStmts(ss []Stmt) []Stmt {
	if ss == nil {
		return nil
	}
	out := make([]Stmt, 0, len(ss))
	for _, s := range ss {
		out = append(out, CloneStmt(s))
	}
	return out
}

// CloneStmt returns a deep copy of s, panicking on any unhandled statement node
// rather than aliasing the original AST node across generic instantiations.
func CloneStmt(s Stmt) Stmt {
	if s == nil {
		return nil
	}
	switch x := s.(type) {
	case *Assign:
		return &Assign{Pos: x.Pos, Target: cloneExpr(x.Target), Value: cloneExpr(x.Value)}
	case *Incdec:
		return &Incdec{Pos: x.Pos, What: cloneExpr(x.What), Up: x.Up}
	case *ExprStmt:
		return &ExprStmt{Pos: x.Pos, E: cloneExpr(x.E)}
	case *If:
		out := &If{Pos: x.Pos, HasElse: x.HasElse}
		out.Conds = cloneExprs(x.Conds)
		if x.Bodies != nil {
			out.Bodies = make([][]Stmt, 0, len(x.Bodies))
			for _, b := range x.Bodies {
				out.Bodies = append(out.Bodies, CloneStmts(b))
			}
		}
		out.Else = CloneStmts(x.Else)
		return out
	case *While:
		return &While{Pos: x.Pos, Cond: cloneExpr(x.Cond), Body: CloneStmts(x.Body)}
	case *For:
		out := &For{
			Pos:    x.Pos,
			Var:    cloneDecl(x.Var),
			Ranged: x.Ranged,
			From:   cloneExpr(x.From),
			Until:  cloneExpr(x.Until),
			Iter:   cloneExpr(x.Iter),
			Body:   CloneStmts(x.Body),
		}
		return out
	case *Switch:
		out := &Switch{Pos: x.Pos, Head: cloneExpr(x.Head), HasDefault: x.HasDefault}
		if x.Cases != nil {
			out.Cases = make([]*Case, 0, len(x.Cases))
			for _, c := range x.Cases {
				cc := &Case{Pos: c.Pos, Labels: cloneExprs(c.Labels), Body: CloneStmts(c.Body)}
				if c.Pattern != nil {
					cp := &CasePattern{Pos: c.Pattern.Pos, EnumName: c.Pattern.EnumName, Variant: c.Pattern.Variant}
					if c.Pattern.Bindings != nil {
						cp.Bindings = append([]CaseBinding(nil), c.Pattern.Bindings...)
					}
					cc.Pattern = cp
				}
				out.Cases = append(out.Cases, cc)
			}
		}
		return out
	case *Break:
		return &Break{Pos: x.Pos}
	case *Continue:
		return &Continue{Pos: x.Pos}
	case *Return:
		return &Return{Pos: x.Pos, Val: cloneExpr(x.Val)}
	case *Try:
		return &Try{
			Pos: x.Pos, Body: CloneStmts(x.Body), HasCatch: x.HasCatch,
			CodeName: x.CodeName, MsgName: x.MsgName, AtName: x.AtName, TraceName: x.TraceName,
			Catch: CloneStmts(x.Catch), HasFinally: x.HasFinally, Finally: CloneStmts(x.Finally),
		}
	case *Decl:
		return cloneDecl(x)
	}
	panic(fmt.Sprintf("internal compiler error: unhandled statement node %T in AST clone (%d:%d)", s, s.Where().Line, s.Where().Col))
}

// CloneExpr returns a deep copy of e, preserving nil.
func CloneExpr(e Expr) Expr { return cloneExpr(e) }

func cloneExpr(e Expr) Expr {
	if e == nil {
		return nil
	}
	switch x := e.(type) {
	case *Lit:
		return &Lit{Pos: x.Pos, Kind: x.Kind, Text: x.Text, Value: x.Value}
	case *Interp:
		parts := make([]InterpPart, len(x.Parts))
		for i, pt := range x.Parts {
			parts[i] = InterpPart{Text: pt.Text, Expr: cloneExpr(pt.Expr)}
		}
		return &Interp{Pos: x.Pos, Parts: parts}
	case *Name:
		return &Name{Pos: x.Pos, Text: x.Text, TypeArgs: cloneTypes(x.TypeArgs)}
	case *Binary:
		return &Binary{Pos: x.Pos, Op: x.Op, Left: cloneExpr(x.Left), Right: cloneExpr(x.Right)}
	case *Unary:
		return &Unary{Pos: x.Pos, Op: x.Op, What: cloneExpr(x.What)}
	case *Take:
		return &Take{Pos: x.Pos, What: cloneExpr(x.What)}
	case *Convert:
		return &Convert{Pos: x.Pos, What: cloneExpr(x.What), Typ: CloneType(x.Typ)}
	case *Test:
		return &Test{Pos: x.Pos, What: cloneExpr(x.What), Typ: CloneType(x.Typ)}
	case *Call:
		out := &Call{Pos: x.Pos, Callee: cloneExpr(x.Callee), Args: cloneExprs(x.Args), TypeArgs: cloneTypes(x.TypeArgs)}
		if x.ArgNames != nil {
			out.ArgNames = append([]string(nil), x.ArgNames...)
		}
		if x.ArgNamePos != nil {
			out.ArgNamePos = append([]Pos(nil), x.ArgNamePos...)
		}
		return out
	case *Index:
		return &Index{Pos: x.Pos, What: cloneExpr(x.What), At: cloneExpr(x.At)}
	case *Member:
		return &Member{Pos: x.Pos, What: cloneExpr(x.What), NameText: x.NameText}
	case *StructLit:
		return &StructLit{Pos: x.Pos, Type: x.Type, Fields: cloneStructFields(x.Fields)}
	case *New:
		return &New{Pos: x.Pos, Type: x.Type, TypeArgs: cloneTypes(x.TypeArgs),
			Fields: cloneStructFields(x.Fields)}
	case *ListLit:
		return &ListLit{Pos: x.Pos, Items: cloneExprs(x.Items)}
	case *MapLit:
		out := &MapLit{Pos: x.Pos}
		if x.Pairs != nil {
			out.Pairs = make([]MapPair, 0, len(x.Pairs))
			for _, p := range x.Pairs {
				out.Pairs = append(out.Pairs, MapPair{Pos: p.Pos, Key: cloneExpr(p.Key), Value: cloneExpr(p.Value)})
			}
		}
		return out
	case *SetLit:
		return &SetLit{Pos: x.Pos, Items: cloneExprs(x.Items)}
	case *Throw:
		return &Throw{Pos: x.Pos, Code: cloneExpr(x.Code), Msg: cloneExpr(x.Msg)}
	case *Exit:
		return &Exit{Pos: x.Pos, Code: cloneExpr(x.Code), Msg: cloneExpr(x.Msg)}
	}
	panic(fmt.Sprintf("internal compiler error: unhandled expression node %T in AST clone (%d:%d)", e, e.Where().Line, e.Where().Col))
}

// CloneType returns a deep copy of syntactic type annotation t.
func CloneType(t Type) Type {
	if t == nil {
		return nil
	}
	switch x := t.(type) {
	case *NamedType:
		return &NamedType{Pos: x.Pos, Name: x.Name, Args: cloneTypes(x.Args)}
	case *FuncType:
		out := &FuncType{Pos: x.Pos, Ret: CloneType(x.Ret)}
		if x.Params != nil {
			out.Params = make([]FuncParam, 0, len(x.Params))
			for _, p := range x.Params {
				out.Params = append(out.Params, FuncParam{Take: p.Take, Typ: CloneType(p.Typ)})
			}
		}
		return out
	}
	panic(fmt.Sprintf("internal compiler error: unhandled type node %T in AST clone (%d:%d)", t, t.Where().Line, t.Where().Col))
}

func cloneTypes(ts []Type) []Type {
	if ts == nil {
		return nil
	}
	out := make([]Type, 0, len(ts))
	for _, t := range ts {
		out = append(out, CloneType(t))
	}
	return out
}

func cloneTypeParams(ps []*TypeParam) []*TypeParam {
	if ps == nil {
		return nil
	}
	out := make([]*TypeParam, 0, len(ps))
	for _, p := range ps {
		out = append(out, &TypeParam{Pos: p.Pos, Name: p.Name, Bound: CloneType(p.Bound)})
	}
	return out
}

func cloneExprs(es []Expr) []Expr {
	if es == nil {
		return nil
	}
	out := make([]Expr, 0, len(es))
	for _, e := range es {
		out = append(out, cloneExpr(e))
	}
	return out
}

func cloneStructFields(fs []*StructLitField) []*StructLitField {
	if fs == nil {
		return nil
	}
	out := make([]*StructLitField, 0, len(fs))
	for _, f := range fs {
		out = append(out, &StructLitField{Pos: f.Pos, NameText: f.NameText, Value: cloneExpr(f.Value)})
	}
	return out
}

func cloneDecl(d *Decl) *Decl {
	if d == nil {
		return nil
	}
	return &Decl{
		Pos: d.Pos, Export: d.Export, IsConst: d.IsConst, Shared: d.Shared,
		NameText: d.NameText, Typ: CloneType(d.Typ), Value: cloneExpr(d.Value),
	}
}
