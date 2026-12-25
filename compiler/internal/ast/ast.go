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

// Package ast defines the abstract syntax tree node types for Nef.
package ast

// Pos records a 1-based source line and column for diagnostics and navigation.
type Pos struct {
	Line int
	Col  int
}

// File represents a parsed .nf source file.
type File struct {
	Path    string
	Imports []*Import
	Defs    []Def  // top-level type, function, and variable declarations
	Stmts   []Stmt // top-level statements executed in source order, including top-level let/const declarations
}

// Import represents an import declaration such as `import { a, b as c } from "./x.nf"`
// or `import a from "libs/a"`.
type Import struct {
	Pos     Pos
	Names   []ImportName
	Package string // package alias for `import a from "libs/a"`; empty for named brace imports
	Path    string
	PathPos Pos
}

type ImportName struct {
	Name  string
	Alias string // empty when imported without an `as` alias
	Pos   Pos
}

// Def is implemented by all top-level declaration nodes.
type Def interface {
	defNode()
	Where() Pos
	Exported() bool
	Name() string
}

// Func represents `method Name(params):Ret { body }`, used for both top-level
// functions and class methods.
type Func struct {
	Pos        Pos
	Export     bool
	NameText   string
	NamePos    Pos          // position of the identifier token; Pos marks the `method` keyword
	TypeParams []*TypeParam // generic type parameters; nil for non-generic functions
	Params     []*Param
	Ret        Type // nil when the function has no return value
	Body       []Stmt
	IsMethod   bool // true when declared inside a class body
}

type Param struct {
	Pos      Pos
	Take     bool // true when declared with contextual `take`
	NameText string
	Typ      Type
	Default  Expr // nil when no default argument is declared
}

func (f *Func) defNode()       {}
func (f *Func) Where() Pos     { return f.Pos }
func (f *Func) Exported() bool { return f.Export }
func (f *Func) Name() string   { return f.NameText }

// TypeParam represents a type parameter in a generic declaration such as `class Box<Content>`
// or with a single-interface constraint such as `method show<T:Printable>(x:T)`.
type TypeParam struct {
	Pos   Pos
	Name  string
	Bound Type // optional single-interface constraint after `:`, or nil
}

func (t *TypeParam) Where() Pos { return t.Pos }

// Attr represents a compile-time annotation attached to a type or field declaration,
// such as `@json("user_id")` or `@json(allow_extra)`.
type Attr struct {
	Pos  Pos
	Name string
	Args []AttrArg
}

// AttrArg represents one argument inside `@name(arg1, arg2, ...)`:
// a positional string literal, a flag identifier, or `key = value`.
type AttrArg struct {
	Pos      Pos
	Key      string // non-empty for `key = value`
	Value    string
	IsString bool
}

// Object represents a `struct` or `class` declaration, distinguished by Kind.
type Object struct {
	Pos        Pos
	Attrs      []*Attr
	Kind       string // "struct" or "class"
	Export     bool
	NameText   string
	TypeParams []*TypeParam // generic type parameters; nil for non-generic types
	Base       Expr         // implemented interface after `base`, or nil
	Fields     []*Field
	Methods    []*Func // always empty for structs
}

type Field struct {
	Pos      Pos
	Attrs    []*Attr
	NameText string
	Typ      Type
}

func (o *Object) defNode()       {}
func (o *Object) Where() Pos     { return o.Pos }
func (o *Object) Exported() bool { return o.Export }
func (o *Object) Name() string   { return o.NameText }

// Interface represents `interface Name base BaseInterface { fields; method signatures }`.
type Interface struct {
	Pos      Pos
	Export   bool
	NameText string
	Base     Expr
	Fields   []*Field
	Methods  []*Func // method signatures without bodies
}

func (i *Interface) defNode()       {}
func (i *Interface) Where() Pos     { return i.Pos }
func (i *Interface) Exported() bool { return i.Export }
func (i *Interface) Name() string   { return i.NameText }

// Enum represents either a plain integer enum `enum D { a = 0, b, c }` or a
// tagged data enum `enum Option<T> { None; Some(value:T) }`.
type Enum struct {
	Pos        Pos
	Attrs      []*Attr
	Export     bool
	NameText   string
	TypeParams []*TypeParam // generic type parameters; nil for non-generic enums
	Members    []EnumMember
}

type EnumMember struct {
	Pos      Pos
	NameText string
	Value    Expr     // nil when auto-incremented or when payload Fields are declared
	Fields   []*Field // payload fields for tagged enum variants; nil for plain/unit members
}

func (e *Enum) defNode()       {}
func (e *Enum) Where() Pos     { return e.Pos }
func (e *Enum) Exported() bool { return e.Export }
func (e *Enum) Name() string   { return e.NameText }

// TypeAlias represents `type Name = ExistingType`.
//
// Type aliases are transparent: type resolution substitutes the target type
// directly without introducing a distinct nominal type.
type TypeAlias struct {
	Pos      Pos
	Export   bool
	NameText string
	Typ      Type
}

func (a *TypeAlias) defNode()       {}
func (a *TypeAlias) Where() Pos     { return a.Pos }
func (a *TypeAlias) Exported() bool { return a.Export }
func (a *TypeAlias) Name() string   { return a.NameText }

// Decl represents `let x:T = v`, `const x:T = v`, or `export shared x:T = v`.
type Decl struct {
	Pos      Pos
	Export   bool
	IsConst  bool
	Shared   bool
	NameText string
	Typ      Type
	Value    Expr
}

func (d *Decl) defNode()       {}
func (d *Decl) Where() Pos     { return d.Pos }
func (d *Decl) Exported() bool { return d.Export }
func (d *Decl) Name() string   { return d.NameText }

// Type is implemented by all syntactic type annotation nodes.
type Type interface {
	typeNode()
	Where() Pos
}

// NamedType represents a named or parameterized type annotation such as `int`, `Circle`, or `list<string>`.
type NamedType struct {
	Pos  Pos
	Name string
	Args []Type
}

func (t *NamedType) typeNode()  {}
func (t *NamedType) Where() Pos { return t.Pos }

// FuncType represents a function type annotation `fn(T1, T2):Ret`.
type FuncType struct {
	Pos    Pos
	Params []FuncParam
	Ret    Type
}

// FuncParam represents a single parameter type within a FuncType.
type FuncParam struct {
	Take bool
	Typ  Type
}

func (t *FuncType) typeNode()  {}
func (t *FuncType) Where() Pos { return t.Pos }

// Stmt is implemented by all statement AST nodes.
type Stmt interface {
	stmtNode()
	Where() Pos
}

// Assign represents an assignment statement such as `x = v`, `a[0] = v`, or `p.x = v`.
type Assign struct {
	Pos    Pos
	Target Expr
	Value  Expr
}

func (s *Assign) stmtNode()  {}
func (s *Assign) Where() Pos { return s.Pos }

// Incdec represents a standalone `x++` or `x--` statement.
type Incdec struct {
	Pos  Pos
	What Expr
	Up   bool
}

func (s *Incdec) stmtNode()  {}
func (s *Incdec) Where() Pos { return s.Pos }

// ExprStmt wraps a call, `throw`, or `exit` expression used as a statement.
type ExprStmt struct {
	Pos Pos
	E   Expr
}

func (s *ExprStmt) stmtNode()  {}
func (s *ExprStmt) Where() Pos { return s.Pos }

// If represents an `if` / `else if` / `else` chain.
type If struct {
	Pos     Pos
	Conds   []Expr
	Bodies  [][]Stmt
	Else    []Stmt
	HasElse bool
}

func (s *If) stmtNode()  {}
func (s *If) Where() Pos { return s.Pos }

type While struct {
	Pos  Pos
	Cond Expr
	Body []Stmt
}

func (s *While) stmtNode()  {}
func (s *While) Where() Pos { return s.Pos }

// For represents either a numeric range loop `for (i:int from 0 until 10)`
// or a collection/string iteration loop `for (v:T in expr)`.
type For struct {
	Pos    Pos
	Var    *Decl // loop variable declaration with explicit type and no initializer
	Ranged bool  // true for `for (v:T in expr)` collection iteration
	From   Expr  // inclusive start expression for numeric range loops
	Until  Expr  // exclusive end expression for numeric range loops
	Iter   Expr  // target collection or string for `in` loops
	Body   []Stmt
}

func (s *For) stmtNode()  {}
func (s *For) Where() Pos { return s.Pos }

// CaseBinding represents one bound variable in a tagged-enum switch case pattern,
// such as `code` (borrow) or `take d` (ownership transfer).
type CaseBinding struct {
	Pos      Pos
	Take     bool
	NameText string
}

// CasePattern represents a destructuring variant pattern in a switch statement,
// such as `Failed(code, msg)` or `TaskState.Success(take out)`.
type CasePattern struct {
	Pos      Pos
	EnumName string        // optional qualifier (e.g. "TaskState" in `TaskState.Failed(...)`)
	Variant  string        // variant name (e.g. "Failed")
	Bindings []CaseBinding // payload bindings in variant field order
}

// Case represents a single branch in a `switch` statement; multiple labels may share one body,
// or Pattern may destructure a tagged-enum variant.
type Case struct {
	Pos     Pos
	Labels  []Expr       // nil for the `default` branch or when Pattern is set
	Pattern *CasePattern // non-nil for destructuring `Variant(bindings...)` branches
	Body    []Stmt
}

type Switch struct {
	Pos        Pos
	Head       Expr
	Cases      []*Case
	HasDefault bool
}

func (s *Switch) stmtNode()  {}
func (s *Switch) Where() Pos { return s.Pos }

type Break struct{ Pos Pos }

func (s *Break) stmtNode()  {}
func (s *Break) Where() Pos { return s.Pos }

type Continue struct{ Pos Pos }

func (s *Continue) stmtNode()  {}
func (s *Continue) Where() Pos { return s.Pos }

type Return struct {
	Pos Pos
	Val Expr // nil for a bare `return`
}

func (s *Return) stmtNode()  {}
func (s *Return) Where() Pos { return s.Pos }

// Try represents `try { ... } catch (code, msg, at, trace) { ... } finally { ... }`.
// At least one of `catch` or `finally` must be present; in `catch`, the first
// three bindings are required and `trace` is optional.
type Try struct {
	Pos      Pos
	Body     []Stmt
	HasCatch bool
	CodeName string
	MsgName  string
	// AtName binds the formatted source location ("file:line:col") of the thrown error.
	AtName string
	// TraceName optionally binds the formatted call stack trace string; empty when omitted.
	TraceName string
	Catch     []Stmt
	// HasFinally and Finally hold the cleanup block executed along every exit path
	// (normal completion, return, throw, break, or continue).
	HasFinally bool
	Finally    []Stmt
}

func (s *Try) stmtNode()  {}
func (s *Try) Where() Pos { return s.Pos }

// Expr is implemented by all expression AST nodes.
type Expr interface {
	exprNode()
	Where() Pos
}

type Lit struct {
	Pos   Pos
	Kind  string // "int", "float", "string", "char", "true", "false", or "null"
	Text  string // raw numeric text (including '_' and '0x') or unescaped string/char value
	Value int64  // parsed integer value for integer literals
}

func (e *Lit) exprNode()  {}
func (e *Lit) Where() Pos { return e.Pos }

// InterpPart represents one segment of an interpolated string literal `$"..."`.
// When Expr is non-nil it is an interpolated expression `{expr}`; otherwise Text is a literal segment.
type InterpPart struct {
	Text string
	Expr Expr
}

// Interp represents an interpolated string literal `$"hello {name}"`.
type Interp struct {
	Pos   Pos
	Parts []InterpPart
}

func (e *Interp) exprNode()  {}
func (e *Interp) Where() Pos { return e.Pos }

type Name struct {
	Pos      Pos
	Text     string
	TypeArgs []Type // explicit type arguments on a qualified generic type (e.g. `Option<int>.None`)
}

func (e *Name) exprNode()  {}
func (e *Name) Where() Pos { return e.Pos }

type Binary struct {
	Pos   Pos
	Op    string
	Left  Expr
	Right Expr
}

func (e *Binary) exprNode()  {}
func (e *Binary) Where() Pos { return e.Pos }

type Unary struct {
	Pos  Pos
	Op   string // "-", "!", or "~"
	What Expr
}

func (e *Unary) exprNode()  {}
func (e *Unary) Where() Pos { return e.Pos }

// Take represents an explicit ownership-transfer expression such as `take a` or `take o.child`.
type Take struct {
	Pos  Pos
	What Expr
}

func (e *Take) exprNode()  {}
func (e *Take) Where() Pos { return e.Pos }

// Convert represents `x as T`; Test represents `x is T`.
type Convert struct {
	Pos  Pos
	What Expr
	Typ  Type
}

func (e *Convert) exprNode()  {}
func (e *Convert) Where() Pos { return e.Pos }

type Test struct {
	Pos  Pos
	What Expr
	Typ  Type
}

func (e *Test) exprNode()  {}
func (e *Test) Where() Pos { return e.Pos }

type Call struct {
	Pos    Pos
	Callee Expr // Name or Member
	Args   []Expr
	// ArgNames and ArgNamePos are parallel to Args when named arguments are used (empty string for positional args).
	ArgNames   []string
	ArgNamePos []Pos
	// TypeArgs holds explicit type arguments at a generic call site (e.g., `twice<int>(1)`).
	// When empty, type arguments are inferred from call arguments during type checking.
	TypeArgs []Type
}

func (e *Call) exprNode()  {}
func (e *Call) Where() Pos { return e.Pos }

type Index struct {
	Pos  Pos
	What Expr
	At   Expr
}

func (e *Index) exprNode()  {}
func (e *Index) Where() Pos { return e.Pos }

type Member struct {
	Pos      Pos
	What     Expr
	NameText string
}

func (e *Member) exprNode()  {}
func (e *Member) Where() Pos { return e.Pos }

// StructLit represents a struct literal such as `Point { x: 1, y: 2 }` or `Pnt<int>{ x: 1 }`.
type StructLit struct {
	Pos    Pos
	Type   string
	Fields []*StructLitField
	// TypeArgs holds explicit type arguments for generic struct literals; empty for non-generic structs.
	TypeArgs []Type
}

type StructLitField struct {
	Pos      Pos
	NameText string
	Value    Expr
}

func (e *StructLit) exprNode()  {}
func (e *StructLit) Where() Pos { return e.Pos }

// New represents heap allocation of a class instance such as `new C()`,
// `new C(r: 2.0)`, or `new Box<int>(v: 3)`.
type New struct {
	Pos  Pos
	Type string
	// TypeArgs holds explicit type arguments for generic class allocations; empty for non-generic classes.
	TypeArgs []Type
	Fields   []*StructLitField // empty when all fields use zero defaults
}

func (e *New) exprNode()  {}
func (e *New) Where() Pos { return e.Pos }

// ListLit represents `[1, 2, 3]`; MapLit represents `{"a": 1}`; SetLit represents `{1, 2}`.
type ListLit struct {
	Pos   Pos
	Items []Expr
}

func (e *ListLit) exprNode()  {}
func (e *ListLit) Where() Pos { return e.Pos }

type MapLit struct {
	Pos   Pos
	Pairs []MapPair
}

type MapPair struct {
	Pos   Pos
	Key   Expr
	Value Expr
}

func (e *MapLit) exprNode()  {}
func (e *MapLit) Where() Pos { return e.Pos }

type SetLit struct {
	Pos   Pos
	Items []Expr
}

func (e *SetLit) exprNode()  {}
func (e *SetLit) Where() Pos { return e.Pos }

// Throw represents `throw (code, msg)`; Exit represents `exit (code, msg)`.
type Throw struct {
	Pos  Pos
	Code Expr
	Msg  Expr
}

func (e *Throw) exprNode()  {}
func (e *Throw) Where() Pos { return e.Pos }

type Exit struct {
	Pos  Pos
	Code Expr
	Msg  Expr
}

func (e *Exit) exprNode()  {}
func (e *Exit) Where() Pos { return e.Pos }

// Decl implements both Def (at file scope) and Stmt (inside blocks).
func (d *Decl) stmtNode() {}

// Where returns the source position of auxiliary AST child nodes.
func (f *Field) Where() Pos          { return f.Pos }
func (p *Param) Where() Pos          { return p.Pos }
func (f *StructLitField) Where() Pos { return f.Pos }
func (m *EnumMember) Where() Pos     { return m.Pos }
func (m *MapPair) Where() Pos        { return m.Pos }
func (n *ImportName) Where() Pos     { return n.Pos }
