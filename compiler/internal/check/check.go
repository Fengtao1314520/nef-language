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

// Package check implements semantic analysis: name resolution, type checking,
// ownership and borrow analysis, and control-flow validation.
package check

import (
	"fmt"
	"path"
	"strings"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/lexer"
)

// RelatedInfo is one secondary position attached to a diagnostic. Ownership errors use it to
// point at the place a value was first handed out while the primary position names the illegal
// reuse. File is the defining file's path, Line and Col are 1-based byte coordinates, and Msg is
// the short sentence an editor shows next to the secondary squiggle.
type RelatedInfo struct {
	File string
	Line int
	Col  int
	Msg  string
}

// Error represents a single compile-time semantic diagnostic.
type Error struct {
	File    string
	Line    int
	Col     int
	Msg     string
	Related []RelatedInfo
}

// Error keeps the primary sentence unchanged: the many callers that print or compare the
// message must not see the secondary positions. Editors read Related through the LSP bridge.
func (e *Error) Error() string {
	return fmt.Sprintf("%s:%d:%d: error: %s", e.File, e.Line, e.Col, e.Msg)
}

// Kind classifies resolved types in the type checker.
type Kind int

const (
	ErrT Kind = iota
	Bool
	Int
	Float
	Byte
	Unicode
	Str
	Obj
	Null
	Struct
	Class
	Iface
	Enum
	TaggedEnum // Tagged data enum (`enum Option<T> { None; Some(value:T) }`), heap-allocated with discriminant tag.
	List
	Dict
	Set
	NoRet
	FuncT // Sentinel for function declarations before conversion to FuncVal or call resolution.
	// Alias appears only on ImportedName to mark an imported type alias;
	// resolved Type values always carry the underlying concrete Kind.
	Alias
	// Json is the built-in opaque reference type representing a JSON value node.
	Json
	// Bytes is the built-in reference type representing a contiguous heap-allocated byte buffer.
	Bytes
	// Socket and Listener are operating-system network handles closed via `closesocket` on scope exit.
	Socket
	Listener
	// Process is a runtime process-table handle owning child process handles, closed via `@proc_close`.
	Process
	// Thread is `Thread<T>`, a runtime thread-table handle joined automatically on scope exit (`@thread_join`).
	Thread
	// HttpStream is a runtime table handle owning one WinHTTP session/connection/request
	// triple; it is closed on scope exit when the name was not explicitly closed.
	HttpStream
	// FileReader is a runtime table handle owning one streaming file line reader.
	FileReader
	// Channel is `Channel<T>`, a bounded channel handle with atomic reference counting.
	Channel
	// FuncVal is a first-class function value type `fn(T1, T2): Ret`. Args[0] holds Ret
	// (NoRet for void), followed by parameter types Args[1:].
	FuncVal
)

func (k Kind) String() string {
	switch k {
	case Bool:
		return "boolean"
	case Int:
		return "int"
	case Float:
		return "float"
	case Byte:
		return "byte"
	case Unicode:
		return "unicode"
	case Str:
		return "string"
	case Obj:
		return "object"
	case Null:
		return "null"
	case List:
		return "list"
	case Dict:
		return "dict"
	case Set:
		return "hashset"
	case Json:
		return "Json"
	case Bytes:
		return "Bytes"
	case Socket:
		return "Socket"
	case Listener:
		return "Listener"
	case Process:
		return "Process"
	case Thread:
		return "Thread"
	case HttpStream:
		return "HttpStream"
	case FileReader:
		return "FileReader"
	case Channel:
		return "Channel"
	case NoRet:
		return "void"
	case FuncVal:
		return "fn"
	case ErrT:
		return "<invalid>"
	default:
		return "reference type"
	}
}

// Type represents a resolved static type.
type Type struct {
	Kind       Kind
	Name       string
	Args       []Type
	ParamTake  []bool // For FuncVal only: parallel to Args[1:], true when parameter requires `take`.
	BoundParam string // Non-empty for a bounded generic type parameter (e.g. `T` in `<T:Printable>`) during template body checking.
}

func (t Type) String() string {
	if t.BoundParam != "" {
		return t.BoundParam
	}
	switch t.Kind {
	case List:
		return "list<" + t.Args[0].String() + ">"
	case Dict:
		return "dict<" + t.Args[0].String() + ", " + t.Args[1].String() + ">"
	case Set:
		return "hashset<" + t.Args[0].String() + ">"
	case Thread:
		if len(t.Args) == 0 {
			return "Thread"
		}
		return "Thread<" + t.Args[0].String() + ">"
	case Channel:
		if len(t.Args) == 0 {
			return "Channel"
		}
		return "Channel<" + t.Args[0].String() + ">"
	case Struct, Class, Iface, Enum, TaggedEnum:
		if len(t.Args) > 0 {
			return instanceDisplay(t.Name, t.Args)
		}
		return bareName(t.Name)
	case FuncVal:
		return t.funcText()
	default:
		if t.Name != "" {
			return bareName(t.Name)
		}
		return t.Kind.String()
	}
}

// paramTake reports whether parameter index i (0-based) of a FuncVal type is declared `take`.
func (t Type) paramTake(i int) bool {
	return i >= 0 && i < len(t.ParamTake) && t.ParamTake[i]
}

// IsParamTake reports whether parameter index i (0-based) of a FuncVal type is declared `take`.
func (t Type) IsParamTake(i int) bool { return t.paramTake(i) }

// funcText formats a function value type as `fn(int,string):int` (omitting `:Ret` when void).
func (t Type) funcText() string {
	out := "fn("
	for i, p := range t.Args[1:] {
		if i > 0 {
			out += ","
		}
		if t.paramTake(i) {
			out += "take "
		}
		out += p.String()
	}
	out += ")"
	if len(t.Args) > 0 && t.Args[0].Kind != NoRet {
		out += ":" + t.Args[0].String()
	}
	return out
}

// funcTypeOf constructs a FuncVal type with return type Args[0] followed by parameter types.
func funcTypeOf(ret Type, params []Type) Type {
	args := []Type{ret}
	return Type{Kind: FuncVal, Name: "fn", Args: append(args, params...)}
}

// funcTypeOfTake constructs a FuncVal type with per-parameter `take` modifiers.
func funcTypeOfTake(ret Type, params []Type, takes []bool) Type {
	args := []Type{ret}
	var pt []bool
	for _, tk := range takes {
		if tk {
			pt = append([]bool(nil), takes...)
			break
		}
	}
	return Type{Kind: FuncVal, Name: "fn", Args: append(args, params...), ParamTake: pt}
}

// funcRetOf extracts the return type of a FuncVal type (or NoRet if absent).
func funcRetOf(t Type) Type {
	if t.Kind != FuncVal || len(t.Args) == 0 {
		return Type{Kind: NoRet, Name: "void"}
	}
	return t.Args[0]
}

// Key returns the program-wide canonical identity of t, preserving package-root prefixes
// so same-named types from distinct packages never collide in runtime type descriptors.
func (t Type) Key() string {
	switch t.Kind {
	case List:
		return "list<" + t.Args[0].Key() + ">"
	case Dict:
		return "dict<" + t.Args[0].Key() + ", " + t.Args[1].Key() + ">"
	case Set:
		return "hashset<" + t.Args[0].Key() + ">"
	case Thread:
		if len(t.Args) == 0 {
			return "Thread"
		}
		return "Thread<" + t.Args[0].Key() + ">"
	case Channel:
		if len(t.Args) == 0 {
			return "Channel"
		}
		return "Channel<" + t.Args[0].Key() + ">"
	case FuncVal:
		out := "fn("
		for i, p := range t.Args[1:] {
			if i > 0 {
				out += ","
			}
			if t.paramTake(i) {
				out += "take "
			}
			out += p.Key()
		}
		out += ")"
		if len(t.Args) > 0 && t.Args[0].Kind != NoRet {
			out += ":" + t.Args[0].Key()
		}
		return out
	default:
		if t.Name != "" {
			return t.Name
		}
		return t.Kind.String()
	}
}

// IsSystemHandle reports whether k is an OS/runtime resource handle (`Socket`, `Listener`,
// `Process`, `Thread`, `HttpStream`, `FileReader`, `Channel`) with single-owner release
// semantics that cannot be boxed, hashed, or stored in containers.
func IsSystemHandle(k Kind) bool {
	switch k {
	case Socket, Listener, Process, Thread, HttpStream, FileReader, Channel:
		return true
	}
	return false
}

// pkgSep separates a package root from a declared symbol name in canonical keys.
// `/` cannot appear in source identifiers, preventing collisions with user-written names.
const pkgSep = "/"

// qualKey prefixes name with root when inside a package, or returns name unchanged for project files.
func qualKey(root, name string) string {
	if root == "" {
		return name
	}
	return root + pkgSep + name
}

// bareName strips any leading package-root prefix from a canonical symbol key.
func bareName(key string) string {
	if i := strings.LastIndex(key, pkgSep); i >= 0 {
		return key[i+len(pkgSep):]
	}
	return key
}

// keyOwner extracts the package root from a canonical key, or "" for project-level symbols.
func keyOwner(key string) string {
	i := strings.LastIndex(key, pkgSep)
	if i < 0 {
		return ""
	}
	return key[:i]
}

// QualKey builds the canonical symbol key shared with IR lowering.
func QualKey(root, name string) string { return qualKey(root, name) }

// BareName returns the unqualified user-facing identifier of a canonical key.
func BareName(key string) string { return bareName(key) }

// ByValue reports whether values of type t have copy semantics rather than reference semantics.
func (t Type) ByValue() bool {
	switch t.Kind {
	case Bool, Int, Float, Byte, Unicode, Struct, Enum, FuncVal:
		return true
	}
	return false
}

// HasFuncInside reports whether t is a FuncVal or recursively contains a FuncVal type argument.
func (t Type) HasFuncInside() bool {
	if t.Kind == FuncVal {
		return true
	}
	for _, a := range t.Args {
		if a.HasFuncInside() {
			return true
		}
	}
	return false
}

// Nullable reports whether t is a reference or handle type that may hold `null`.
func (t Type) Nullable() bool {
	switch t.Kind {
	case Str, Obj, Class, Iface, TaggedEnum, List, Dict, Set, Json, Bytes, Socket, Listener, Process, Thread, HttpStream, FileReader, Channel:
		return true
	}
	return false
}

var errType = Type{Kind: ErrT, Name: "<invalid>"}

// Program describes the parsed compilation unit passed into the type checker.
type Program struct {
	Files []*ast.File
	Entry string
	// PkgRefs maps `PkgRefKey(fromFile, importPath)` to the resolved package root.
	PkgRefs map[string]string
	// PkgRoots maps each file belonging to a package to its package root.
	PkgRoots map[string]string
	// Facades marks package entry files (`<pkg>.nf`) subject to foreign-type export checks.
	Facades map[string]bool
	// PkgFacades maps `PkgRefKey(fromFile, importPath)` to the loaded package entry file path.
	PkgFacades map[string]string
	// Debug instructs lowering and codegen to emit statement-level debug checkpoints (`ir.Dbg`).
	Debug bool
}

// SetPkgRef records both the package root and entry file path for a package import.
func (p *Program) SetPkgRef(fromFile, ref, root, facade string) {
	if p.PkgRefs == nil {
		p.PkgRefs = map[string]string{}
	}
	if p.PkgFacades == nil {
		p.PkgFacades = map[string]string{}
	}
	k := PkgRefKey(fromFile, ref)
	p.PkgRefs[k] = root
	p.PkgFacades[k] = facade
}

// PkgFacade returns the resolved package entry file path for a package import.
func (p *Program) PkgFacade(fromFile, ref string) (string, bool) {
	if p == nil || p.PkgFacades == nil {
		return "", false
	}
	path, ok := p.PkgFacades[PkgRefKey(fromFile, ref)]
	return path, ok
}

// PkgRefKey builds the lookup key for PkgRefs and PkgFacades using a NUL separator.
func PkgRefKey(file, ref string) string { return file + "\x00" + ref }

// packageOf returns the package root owning file, or ("", false) for project files.
func (p *Program) packageOf(file string) (string, bool) {
	if p == nil || p.PkgRoots == nil {
		return "", false
	}
	root, ok := p.PkgRoots[file]
	return root, ok
}

// Facts stores resolved semantic information consumed by IR lowering and language-server queries.
type Facts struct {
	Types    map[ast.Expr]Type
	Binds    map[*ast.Name]Bind
	Calls    map[*ast.Call]CallRef
	EnumVals map[string]int64 // Canonical "Enum.member" -> integer value.
	// EnumMembers maps canonical plain integer enum names to their ordered declared member values.
	EnumMembers map[string][]int64
	// JsonMeta holds validated compile-time `@json` metadata per canonical type name.
	JsonMeta map[string]*JsonTypeMeta
	Tests    map[*ast.Test]Type // Target type T in `x is T`.
	Funcs    map[string]*ast.Func
	// Sigs maps canonical function and method keys to their resolved signatures.
	Sigs map[string]Signature
	// TmplSigs maps generic method or generic-class method AST nodes to their uninstantiated display signatures.
	TmplSigs map[*ast.Func]Signature
	// Declared maps canonical type names (including aliases) to their declaration kind and export flag.
	Declared map[string]Declared
	Imported map[string]ImportedName // NameKey(importingFile, localName) -> imported binding.
	// Packages maps NameKey(file, alias) to the bound package root.
	Packages map[string]string
	Fields   map[string][]FieldInfo // Canonical type name -> flattened field layout.
	// TaggedEnums records variant layouts (0-based tag, aligned payload field offsets, sizes) for tagged data enums.
	TaggedEnums map[string]TaggedEnumInfo
	// CasePatterns records resolved variant tags and synthetic binding declarations for destructuring switch cases.
	CasePatterns map[*ast.Case]CasePatternFact
	// LabelTags records the 0-based variant tag for unit-variant switch labels on tagged enums.
	LabelTags map[ast.Expr]int64
	// Instances records monomorphized generic struct/class instances for lowering.
	Instances map[string]Instance
	// InstFuncs records monomorphized generic functions and methods for lowering.
	InstFuncs map[string]InstFunc
	// TopValues records top-level `const` and `export shared` declarations by canonical key.
	TopValues map[string]TopValue
	// PkgValues maps package-qualified constant read expressions (`pkg.CONST`) to their AST declaration node.
	PkgValues map[ast.Expr]*ast.Decl
	// FuncRefs maps function identifiers used as first-class values to their canonical function key.
	FuncRefs map[ast.Expr]string
	// BorrowRead marks expressions that yield a read-only borrow (container/JSON indexing and position-read methods).
	BorrowRead map[ast.Expr]bool
	// Members records resolved member classification and owner name for each `.name` AST node.
	Members map[*ast.Member]MemberNote
	// Moved marks local variable and parameter declarations (`*ast.Decl` or `*ast.Param`) whose
	// reference value was transferred out on at least one control-flow path.
	// Moved, Outs, Handoff, Consumed, HandBack, ValueReturns, Back, Taken, and ParamBorrow
	// are consolidated into Ownership below.
	// Writes summarizes per-parameter mutation flags for each function key.
	Writes map[string][]bool
	// Narrow records narrowed static types at `Name` use sites inside `if (o is C)` branches.
	Narrow map[*ast.Name]Type
	// NonNull marks `Name` use sites known to be non-null after `!= null` or `if (x == null) { return }`.
	NonNull map[*ast.Name]bool
	// Warnings holds non-blocking deprecation or hygiene diagnostics collected during checking.
	Warnings []Error
	// Ownership holds consolidated static ownership, transfer, and borrow-table plans.
	Ownership OwnershipPlan
}

// DeclOwnership consolidates compile-time ownership transfer, return-through, and
// runtime borrow-table decisions for a single variable or parameter declaration node.
type DeclOwnership struct {
	Take         bool  // True if this parameter declaration explicitly takes ownership (`take`).
	Moved        bool  // True if ownership was transferred out on at least one path.
	Outs         int   // Count of static ownership-transfer sites.
	Handoff      []any // Callee parameter nodes receiving ownership transfers from this node.
	Consumed     bool  // True if every transfer goes to a callee parameter that drops it.
	HandBack     int   // Count of return paths returning this parameter directly.
	ValueReturns int   // Total value-returning paths in the enclosing function.
	Back         bool  // True if returned unchanged on every value-returning path without escaping.
	ParamBorrow  bool  // True if this reference parameter registers in the runtime borrow table.
}

// OwnershipEvent records one compile-time ownership lifecycle event for a declaration node
// or field-extraction site, consumed by `nf explain` and editor tooling.
type OwnershipEvent struct {
	Kind   string // "handoff" | "reassigned" | "invalidated" | "field_take"
	File   string
	Line   int
	Col    int
	Target string // optional field path for field_take
	Reason string
}

// OwnershipPlan groups all per-declaration and per-expression ownership records produced by
// semantic checking for IR lowering and editor tooling.
type OwnershipPlan struct {
	Decls      map[any]*DeclOwnership
	Taken      map[ast.Expr]bool
	Events     map[any][]OwnershipEvent
	FieldTakes []OwnershipEvent
}

func (o *OwnershipPlan) decl(node any) *DeclOwnership {
	if d, ok := o.Decls[node]; ok {
		return d
	}
	d := &DeclOwnership{}
	o.Decls[node] = d
	return d
}

func (o *OwnershipPlan) recordEvent(node any, ev OwnershipEvent) {
	if node == nil {
		return
	}
	if o.Events == nil {
		o.Events = map[any][]OwnershipEvent{}
	}
	o.Events[node] = append(o.Events[node], ev)
}

func (o *OwnershipPlan) recordFieldTake(ev OwnershipEvent) {
	o.FieldTakes = append(o.FieldTakes, ev)
}

// IsMoved reports whether declaration node transferred ownership on at least one path.
func (f *Facts) IsMoved(node any) bool {
	if f == nil || node == nil {
		return false
	}
	d := f.Ownership.Decls[node]
	return d != nil && d.Moved
}

// IsConsumed reports whether every ownership transfer from node is retained only transiently by a callee.
func (f *Facts) IsConsumed(node any) bool {
	if f == nil || node == nil {
		return false
	}
	d := f.Ownership.Decls[node]
	return d != nil && d.Consumed
}

// IsBack reports whether parameter node is returned unchanged on every value-returning path.
func (f *Facts) IsBack(node any) bool {
	if f == nil || node == nil {
		return false
	}
	d := f.Ownership.Decls[node]
	return d != nil && d.Back
}

// IsFieldTaken reports whether e is a class field read whose source slot must be zeroed on transfer.
func (f *Facts) IsFieldTaken(e ast.Expr) bool {
	if f == nil || e == nil {
		return false
	}
	return f.Ownership.Taken[e]
}

// IsParamBorrow reports whether parameter p requires runtime borrow-table registration.
func (f *Facts) IsParamBorrow(p *ast.Param) bool {
	if f == nil || p == nil {
		return false
	}
	d := f.Ownership.Decls[p]
	return d != nil && d.ParamBorrow
}

// IsTakeParam reports whether parameter p is declared with `take` ownership transfer.
func (f *Facts) IsTakeParam(p *ast.Param) bool {
	if p == nil {
		return false
	}
	if p.Take {
		return true
	}
	if f == nil {
		return false
	}
	d := f.Ownership.Decls[p]
	return d != nil && d.Take
}

// ParamWriteSummary returns the names of mutated mutable-reference parameters for callable key,
// and reports whether the callable declares any mutable reference parameter at all.
func (f *Facts) ParamWriteSummary(key string) (mutated []string, hasMutableRef bool) {
	if f == nil || key == "" {
		return nil, false
	}
	sg, ok := f.Sigs[key]
	if !ok {
		return nil, false
	}
	writes := f.Writes[key]
	for i, p := range sg.Params {
		if p.Take || p.Typ.ByValue() || p.Typ.Kind == Str || IsSystemHandle(p.Typ.Kind) {
			continue
		}
		hasMutableRef = true
		if i < len(writes) && writes[i] {
			mutated = append(mutated, p.Name)
		}
	}
	return mutated, hasMutableRef
}

// MemberKind classifies what a `.name` member access resolved to.
type MemberKind uint8

const (
	MemberField     MemberKind = iota // Class or struct field.
	MemberMethod                      // Class or struct method.
	MemberEnumValue                   // Enum member.
	MemberStd                         // Standard-library module function or built-in type method.
	MemberPkgFunc                     // Exported package function.
	MemberPkgConst                    // Exported package constant.
)

// MemberNote records the resolved MemberKind and owner name of a `.name` expression for editor tooling.
type MemberNote struct {
	Kind      MemberKind
	OwnerName string
}

// BindKind classifies variable and identifier bindings for storage layout in lowering.
type BindKind uint8

const (
	BindLocal       BindKind = iota // Block-local `let`, loop variable, or `catch` binding.
	BindParam                       // Function or method parameter.
	BindThis                        // Implicit `this` receiver handle inside a method.
	BindField                       // Unqualified instance field access inside a method.
	BindGlobalLet                   // Top-level `let`.
	BindGlobalConst                 // Top-level `const`.
	BindShared                      // Top-level `export shared`.
	BindArgs                        // Top-level `args` in the entry file.
)

// Bind describes the resolved target declaration and storage class of an `*ast.Name`.
type Bind struct {
	By     BindKind
	Global bool // True for static storage (`let`/`const`/`shared` at file top level, or `args`).
	Decl   *ast.Decl
	Param  *ast.Param
	Typ    Type
	// At stores the declaration source position, enabling find-references across catch variables and cloned generic ASTs.
	At ast.Pos
}

// CallKind classifies the resolved target of a call expression.
type CallKind uint8

const (
	CallUser     CallKind = iota // User-defined function or method.
	CallStd                      // Built-in function or method.
	CallValue                    // Indirect call through a `FuncVal` variable or field.
	CallEnumCtor                 // Tagged-enum payload variant constructor (`Enum.Variant(...)`).
)

// CallRef records the resolved callee target of an `*ast.Call`.
type CallRef struct {
	Kind CallKind
	Func string // Canonical function or method key for CallUser.
	Std  string // Dotted built-in key (e.g. "console.print") for CallStd.
	Recv Type   // Receiver type for method calls.
	Sig  Type   // Function value type (`FuncVal`) for CallValue.
	// Type is the explicit target type carried by a type-parameterized standard call such as
	// `json.to_value<T>`. It is zero for every other call.
	Type Type
	// ArgOrder maps formal parameter index j -> source argument index in Call.Args
	// (-1 for omitted defaulted parameters) when named arguments are used; nil otherwise.
	ArgOrder []int
}

// Signature stores the resolved parameter list and return type of a callable for editor queries.
type Signature struct {
	Params []Param
	Ret    Type
	Method bool
	Owner  string // Canonical owner type key for methods.
}

// Declared records the declaration keyword (`class`, `struct`, `interface`, `enum`, `type`) and export status of a named type.
type Declared struct {
	Kind   string
	Export bool
}

// TopValue records metadata and the AST node for a top-level `const` or `export shared` declaration.
type TopValue struct {
	Typ    Type
	Export bool
	Shared bool
	At     ast.Pos
	File   string
	Decl   *ast.Decl
}

// Instance holds a monomorphized generic type's kind, defining file, and cloned method ASTs for lowering.
type Instance struct {
	Kind    Kind
	File    *ast.File
	Methods []*ast.Func
}

// InstFunc holds a monomorphized generic function or method's defining file, cloned AST, and owner type key.
type InstFunc struct {
	File  *ast.File
	Fn    *ast.Func
	Owner string
}

func newFacts() *Facts {
	return &Facts{
		Types:        map[ast.Expr]Type{},
		Binds:        map[*ast.Name]Bind{},
		Calls:        map[*ast.Call]CallRef{},
		EnumVals:     map[string]int64{},
		EnumMembers:  map[string][]int64{},
		JsonMeta:     map[string]*JsonTypeMeta{},
		Tests:        map[*ast.Test]Type{},
		Narrow:       map[*ast.Name]Type{},
		NonNull:      map[*ast.Name]bool{},
		Writes:       map[string][]bool{},
		Funcs:        map[string]*ast.Func{},
		Sigs:         map[string]Signature{},
		TmplSigs:     map[*ast.Func]Signature{},
		Declared:     map[string]Declared{},
		Imported:     map[string]ImportedName{},
		Packages:     map[string]string{},
		Fields:       map[string][]FieldInfo{},
		TaggedEnums:  map[string]TaggedEnumInfo{},
		CasePatterns: map[*ast.Case]CasePatternFact{},
		LabelTags:    map[ast.Expr]int64{},
		Instances:    map[string]Instance{},
		InstFuncs:    map[string]InstFunc{},
		TopValues:    map[string]TopValue{},
		PkgValues:    map[ast.Expr]*ast.Decl{},
		FuncRefs:     map[ast.Expr]string{},
		BorrowRead:   map[ast.Expr]bool{},
		Members:      map[*ast.Member]MemberNote{},
		Ownership: OwnershipPlan{
			Decls:  map[any]*DeclOwnership{},
			Taken:  map[ast.Expr]bool{},
			Events: map[any][]OwnershipEvent{},
		},
	}
}

// Run type-checks p and returns all diagnostics sorted and deduplicated.
func Run(p *Program) []Error {
	errs, _ := RunWithFacts(p, false)
	return errs
}

// RunWithFacts type-checks p and, when wantFacts is true, returns semantic Facts for lowering and LSP queries.
func RunWithFacts(p *Program, wantFacts bool) ([]Error, *Facts) {
	var facts *Facts
	if wantFacts {
		facts = newFacts()
	}
	c := &Checker{prog: p, types: map[string]*typeInfo{}, taggedEnums: map[string]TaggedEnumInfo{}, typeAlias: map[string]*typeAliasInfo{}, funcs: map[string]funcInfo{},
		vars: map[string]Type{}, moved: map[string]moveInfo{}, narrow: map[string]narrowFact{},
		writes: map[string][]bool{}, writeRecv: map[string]bool{}, writeRecvFields: map[string]map[string]bool{},
		pureReadLeaf: map[string]bool{},
		consts:       map[string]bool{}, borrowed: map[string]string{},
		borrowRead: map[ast.Expr]bool{}, shared: map[string]bool{},
		imported: map[string]ImportedName{}, usedImp: map[string]bool{}, usedGroup: map[string]bool{},
		covered: map[*ast.Switch]bool{}, fieldOf: map[ast.Expr]Type{}, facts: facts,
		callables: map[string]funcInfo{},
		topVals:   map[string]TopValue{}}
	if facts != nil {
		c.borrowRead = facts.BorrowRead
		c.topVals = facts.TopValues
	}
	c.seedBuiltins()
	// Check imported files before importers so signatures and field layouts are first expanded
	// in the defining file's package scope.
	order := checkOrder(p)
	for _, f := range order {
		c.file = f
		c.collect(f)
	}
	c.summarizeWrites()
	for _, f := range order {
		c.file = f
		c.hoistedDecl = map[*ast.Decl]bool{}
		c.liveTop = map[*ast.Decl]bool{}
		c.checkImports(f)
		c.resolveTypeAliasDefs(f)
		c.bindFileTop(f)
		for _, d := range f.Defs {
			c.checkDef(d)
		}
		// Top-level statements execute sequentially, so forward reads of uninitialized top-level `let`s are rejected here.
		c.topFlow = true
		for _, s := range f.Stmts {
			c.stmt(s)
		}
		c.topFlow = false
		c.drainPending(f.Path)
		if c.prog.Facades[f.Path] {
			c.checkFacadeLeaks(f)
		}
		c.closeScope()
		for _, nm := range c.importedList() {
			if !c.usedImp[nm.Name] {
				c.fail(nm.At, "imported '%s' is unused", nm.Name)
			}
		}
		for nm, b := range c.packages {
			if !c.usedPkg[nm] {
				c.fail(b.at, "imported package '%s' is unused", nm)
			}
		}
	}
	c.drainPending("")
	c.noteConsumed()
	// Populate editor signature and declaration tables once all definitions and generic instances are resolved.
	if c.facts != nil {
		sortErrors(c.warns)
		c.facts.Warnings = dedup(c.warns)
		for k, fi := range c.funcs {
			if fi.fn == nil {
				continue
			}
			if len(fi.fn.TypeParams) > 0 {
				c.facts.Sigs[k] = c.displaySignature(fi, fi.fn.TypeParams)
				continue
			}
			c.facts.Sigs[k] = Signature{Params: fi.params, Ret: fi.ret, Method: fi.method, Owner: fi.owner}
		}
		for k, ti := range c.types {
			// Record uninstantiated declarations in Facts.Declared; monomorphized instances
			// contribute method entries to Facts.Sigs for dot-completion only.
			if ti.env == nil {
				d := Declared{Kind: "type", Export: ti.obj != nil && ti.obj.Export}
				switch {
				case ti.obj != nil && ti.obj.Kind == "class":
					d.Kind = "class"
				case ti.obj != nil:
					d.Kind = "struct"
				case ti.iface != nil:
					d.Kind, d.Export = "interface", ti.iface.Export
				case ti.enum != nil:
					d.Kind, d.Export = "enum", ti.enum.Export
				}
				c.facts.Declared[k] = d
			}
			for _, ms := range ti.methods {
				c.facts.Sigs[k+"."+ms.Name] = Signature{Params: ms.Params, Ret: ms.Ret, Method: true, Owner: k}
			}
			if ti.env == nil {
				written := ti.objMethods()
				if ti.iface != nil {
					written = ti.iface.Methods
				}
				for _, m := range written {
					if len(m.TypeParams) == 0 && !genericTemplate(ti) {
						continue
					}
					tps := append(append([]*ast.TypeParam{}, ti.typeParams...), m.TypeParams...)
					fi := funcInfo{file: ti.file, fn: m, method: true, owner: k}
					c.facts.TmplSigs[m] = c.displaySignature(fi, tps)
				}
			}
		}
		for k, al := range c.typeAlias {
			if al.def == nil {
				continue
			}
			c.facts.Declared[k] = Declared{Kind: "type", Export: al.def.Export}
		}
	}
	sortErrors(c.errs)
	return dedup(c.errs), c.facts
}

// bindFileTop opens a file's top-level scope, registers imported bindings, and hoists
// top-level `let`/`const`/`shared` declarations.
func (c *Checker) bindFileTop(f *ast.File) {
	c.openScope()
	for _, nm := range c.importedList() {
		if c.facts != nil {
			c.facts.Imported[NameKey(c.file.Path, nm.Name)] = nm
		}
		if nm.Val.Kind != 0 {
			by := nm.By
			if by == BindGlobalLet {
				by = BindGlobalConst
			}
			c.declareKind(nm.Name, nm.Val, nm.At, nil, by)
			continue
		}
		if nm.Kind != FuncT {
			continue
		}
		c.declare(nm.Name, Type{Kind: FuncT, Name: nm.Name}, nm.At)
	}
	c.hoistTopDecls(f)
}

// noteConsumed computes Consumed and Back in Facts.Ownership after all function bodies have been checked.
func (c *Checker) noteConsumed() {
	if c.facts == nil {
		return
	}
	for _, d := range c.facts.Ownership.Decls {
		if d.Moved && len(d.Handoff) > 0 && len(d.Handoff) == d.Outs {
			drops := true
			for _, h := range d.Handoff {
				if hd := c.facts.Ownership.Decls[h]; hd != nil && hd.Moved {
					drops = false
					break
				}
			}
			if drops {
				d.Consumed = true
			}
		}
		if d.HandBack > 0 && d.ValueReturns == d.HandBack && d.Outs == d.HandBack {
			d.Back = true
		}
	}
}

type funcInfo struct {
	file    *ast.File
	fn      *ast.Func
	ret     Type
	params  []Param
	method  bool
	owner   string
	laidOut bool
	key     string // Canonical function key (preserving package root across aliased imports).
}

// Param describes a resolved function or method parameter.
type Param struct {
	Name    string
	Typ     Type
	Take    bool       // True when declared with `take` ownership transfer.
	Default ast.Expr   // Optional default value expression, or nil.
	Node    *ast.Param // Source AST parameter node for user-defined callables (nil for built-ins).
}

// isUserParam reports whether p belongs to a user-defined function or method.
func (p Param) isUserParam() bool { return p.Node != nil }

type field struct {
	Name string
	Typ  Type
	Pos  ast.Pos
}

type methodSig struct {
	VarArg     bool
	Name       string
	Params     []Param
	Ret        Type
	Pos        ast.Pos
	Poly       int // Polymorphic return mode propagated from stdFuncs.
	TypeParams []*ast.TypeParam
	Tmpl       *ast.Func
}

type typeInfo struct {
	file       *ast.File
	name       string
	kind       Kind
	obj        *ast.Object
	iface      *ast.Interface
	enum       *ast.Enum
	laidOut    bool
	fields     []field
	methods    []methodSig
	typeParams []*ast.TypeParam // Non-empty on uninstantiated generic templates only.
	env        map[string]Type  // Type-parameter substitution map on monomorphized instances.
}

// calendarFields lists the fields of the built-in `Calendar` struct in exact runtime offset order
// (`@time_parts` writes 7 ints at offsets 0..48; `weekday` uses 0 = Monday).
var calendarFields = []string{"year", "month", "day", "hour", "minute", "second", "weekday"}

var typeCalendar = Type{Kind: Struct, Name: "Calendar"}

// typeResponse represents the built-in `Response` struct (`status: int`, `headers: list<string>`, `body: Bytes`).
var typeResponse = Type{Kind: Struct, Name: "Response"}

// typeProcessResult is the built-in struct returned by `process.run`:
// the child's exit code and the two byte streams captured while it ran.
var typeProcessResult = Type{Kind: Struct, Name: "ProcessResult"}

var typeJson = Type{Kind: Json, Name: "Json"}

var typeStrList = Type{Kind: List, Name: "list", Args: []Type{typeStr}}

// seedBuiltins registers compiler-defined structs (`Calendar`, `Response` and `ProcessResult`) before collecting user types.
func (c *Checker) seedBuiltins() {
	info := &typeInfo{name: "Calendar", kind: Struct, laidOut: true}
	for _, n := range calendarFields {
		info.fields = append(info.fields, field{Name: n, Typ: typeInt})
	}
	c.types["Calendar"] = info
	if c.facts != nil {
		c.facts.recordFields("Calendar", info.fields)
	}
	resp := &typeInfo{name: "Response", kind: Struct, laidOut: true}
	resp.fields = []field{{Name: "status", Typ: typeInt}, {Name: "headers", Typ: typeStrList}, {Name: "body", Typ: typeBytes}}
	c.types["Response"] = resp
	if c.facts != nil {
		c.facts.recordFields("Response", resp.fields)
	}
	pr := &typeInfo{name: "ProcessResult", kind: Struct, laidOut: true}
	pr.fields = []field{{Name: "exit_code", Typ: typeInt}, {Name: "stdout", Typ: typeBytes}, {Name: "stderr", Typ: typeBytes}}
	c.types["ProcessResult"] = pr
	if c.facts != nil {
		c.facts.recordFields("ProcessResult", pr.fields)
	}
}

// Read-only borrow origin tags.
const (
	borrowReceiver = "receiver"
	borrowLoop     = "loop"
	borrowParam    = "param"
)

// moveInfo is the ownership ledger entry for one name. origins holds every place a branch may
// have handed the name over; a name merged from two arms carries both, so a later reuse can point
// at whichever handover is relevant instead of losing the earlier one.
type moveInfo struct {
	moved   bool
	origins []RelatedInfo
}

// handoverAt builds the secondary diagnostic for one handover site. The message keeps the name
// so an editor can tell which value was given away when several values are moved on one line.
func handoverAt(file string, at ast.Pos, name string) RelatedInfo {
	// Positional fields: the secondary sentence is shown next to a squiggle, not emitted as a
	// primary diagnostic, so it is not part of the primary error-message inventory.
	msg := fmt.Sprintf("'%s' was handed out here", name)
	return RelatedInfo{file, at.Line, at.Col, msg}
}

// addOrigin appends a handover site without duplicating one already recorded.
func (m *moveInfo) addOrigin(r RelatedInfo) {
	for _, old := range m.origins {
		if old.File == r.File && old.Line == r.Line && old.Col == r.Col && old.Msg == r.Msg {
			return
		}
	}
	m.origins = append(m.origins, r)
}

// Checker holds all mutable state for a single type-checking pass.
type Checker struct {
	prog        *Program
	file        *ast.File
	errs        []Error
	warns       []Error
	types       map[string]*typeInfo
	taggedEnums map[string]TaggedEnumInfo
	typeAlias   map[string]*typeAliasInfo
	funcs       map[string]funcInfo
	vars        map[string]Type
	moved       map[string]moveInfo
	narrow      map[string]narrowFact
	writes      map[string][]bool
	writeFields map[string][]map[string]bool
	// writeRecv and writeRecvFields summarize mutations of the implicit receiver (`this`)
	// in class methods, keyed by the same canonical method key as Writes.
	writeRecv        map[string]bool
	writeRecvFields  map[string]map[string]bool
	pureReadLeaf     map[string]bool
	consts           map[string]bool
	topVals          map[string]TopValue
	topFlow          bool
	liveTop          map[*ast.Decl]bool
	hoistedDecl      map[*ast.Decl]bool
	shared           map[string]bool
	borrowed         map[string]string
	inTypeTest       bool
	borrowRead       map[ast.Expr]bool
	scopes           []scope
	loopDepth        int
	finallyDepth     int
	curFunc          *funcInfo
	retType          Type
	imported         map[string]ImportedName
	packages         map[string]pkgBinding
	usedPkg          map[string]bool
	usedGroup        map[string]bool
	usedImp          map[string]bool
	covered          map[*ast.Switch]bool
	fieldOf          map[ast.Expr]Type
	typeEnv          []map[string]Type
	pending          []pendingBody
	callables        map[string]funcInfo
	displayPass      bool
	checkingTemplate bool
	facts            *Facts
}

// pendingBody represents a monomorphized generic function or method body queued for type checking.
type pendingBody struct {
	file   *ast.File
	owner  string
	fn     *ast.Func
	env    map[string]Type
	method bool
}

// owner returns the package root of the file currently being checked, or "" for project files.
func (c *Checker) owner() string {
	if root, ok := c.prog.packageOf(c.file.Path); ok {
		return root
	}
	return ""
}

// key returns the canonical symbol key for name within the current file's package scope.
func (c *Checker) key(name string) string { return qualKey(c.owner(), name) }

// NameKey builds the per-file lookup key for Facts.Imported and Facts.Packages.
func NameKey(file, name string) string { return file + "\x00" + name }

// ImportedName describes a symbol imported into a file via `import { ... } from "..."`.
type ImportedName struct {
	Kind   Kind // Class, Struct, Iface, Enum, Alias, or FuncT.
	TypeNm string
	FuncNm string
	From   string
	Name   string
	Val    Type // Resolved value type for imported top-level `const` / `shared` bindings.
	By     BindKind
	Decl   *ast.Decl // Target AST declaration node for static-slot resolution.
	At     ast.Pos
}

// bindOfDecl classifies a top-level declaration into its BindKind.
func bindOfDecl(d *ast.Decl) BindKind {
	switch {
	case d.Shared:
		return BindShared
	case d.IsConst:
		return BindGlobalConst
	}
	return BindGlobalLet
}

func (c *Checker) importedList() []ImportedName {
	var out []ImportedName
	for _, nm := range c.imported {
		out = append(out, nm)
	}
	return out
}

func sortErrors(es []Error) {
	for i := 1; i < len(es); i++ {
		for j := i; j > 0; j-- {
			a, b := es[j], es[j-1]
			if a.File == b.File {
				if a.Line < b.Line || (a.Line == b.Line && a.Col < b.Col) {
					es[j], es[j-1] = es[j-1], es[j]
					continue
				}
			} else if a.File < b.File {
				es[j], es[j-1] = es[j-1], es[j]
			}
			break
		}
	}
}

func (c *Checker) fail(at ast.Pos, format string, args ...any) {
	c.errs = append(c.errs, Error{File: c.file.Path, Line: at.Line, Col: at.Col, Msg: fmt.Sprintf(format, args...)})
}

func (c *Checker) warn(at ast.Pos, format string, args ...any) {
	c.warns = append(c.warns, Error{File: c.file.Path, Line: at.Line, Col: at.Col, Msg: fmt.Sprintf(format, args...)})
}

// failRelated is fail with one or more secondary positions. The related slice is copied so a
// caller reusing a branch-merged slice cannot change an already reported diagnostic.
func (c *Checker) failRelated(at ast.Pos, related []RelatedInfo, format string, args ...any) {
	c.errs = append(c.errs, Error{File: c.file.Path, Line: at.Line, Col: at.Col, Msg: fmt.Sprintf(format, args...), Related: append([]RelatedInfo(nil), related...)})
}

// ---- Identifier validation ----

func badName(name string) string {
	if lexer.Keywords[name] {
		return fmt.Sprintf("'%s' is a keyword and cannot be used as an identifier", name)
	}
	if lexer.Reserved[name] {
		return fmt.Sprintf("'%s' is a built-in name and cannot be used as an identifier", name)
	}
	if name == "" {
		return "identifier cannot be empty"
	}
	if !(name[0] == '_' || name[0] == '$' || isASCIILetter(name[0])) {
		return fmt.Sprintf("invalid identifier '%s'", name)
	}
	for i := 0; i < len(name); i++ {
		ch := name[i]
		if !(ch == '_' || ch == '$' || isASCIILetter(ch) || (ch >= '0' && ch <= '9')) {
			return fmt.Sprintf("invalid identifier '%s'", name)
		}
	}
	return ""
}

func isASCIILetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func (c *Checker) checkName(name string, at ast.Pos) {
	if msg := badName(name); msg != "" {
		c.fail(at, "%s", msg)
	}
}

// ---- Pass 1: top-level declaration collection ----

// checkOrder returns files in dependency order (imported files before importers) so signatures
// and field layouts are first expanded in their own package context.
func checkOrder(p *Program) []*ast.File {
	byPath := map[string]*ast.File{}
	for _, f := range p.Files {
		byPath[f.Path] = f
	}
	depsOf := func(f *ast.File) []*ast.File {
		var out []*ast.File
		for _, imp := range f.Imports {
			if imp.Package != "" {
				root, ok := p.PkgRefs[PkgRefKey(f.Path, imp.Path)]
				if !ok {
					continue
				}
				for _, g := range p.Files {
					if r, isPkg := p.packageOf(g.Path); isPkg && r == root {
						out = append(out, g)
					}
				}
				continue
			}
			if g := byPath[ResolveImportPath(f.Path, imp.Path)]; g != nil && g != f {
				out = append(out, g)
			}
		}
		return out
	}
	seen := map[string]bool{}
	var out []*ast.File
	var walk func(f *ast.File, onPath map[string]bool)
	walk = func(f *ast.File, onPath map[string]bool) {
		if seen[f.Path] || onPath[f.Path] {
			return
		}
		onPath[f.Path] = true
		for _, g := range depsOf(f) {
			walk(g, onPath)
		}
		delete(onPath, f.Path)
		seen[f.Path] = true
		out = append(out, f)
	}
	for _, f := range p.Files {
		walk(f, map[string]bool{})
	}
	return out
}

func (c *Checker) collect(f *ast.File) {
	for _, d := range f.Defs {
		switch def := d.(type) {
		case *ast.Object:
			c.checkName(def.NameText, def.Where())
			k := c.key(def.NameText)
			if _, dup := c.types[k]; dup || c.typeAlias[k] != nil {
				c.fail(def.Where(), "'%s' is already defined", def.NameText)
				continue
			}
			kind := Struct
			if def.Kind == "class" {
				kind = Class
			}
			c.types[k] = &typeInfo{file: f, name: k, kind: kind, obj: def, typeParams: def.TypeParams}
		case *ast.Interface:
			c.checkName(def.NameText, def.Where())
			k := c.key(def.NameText)
			if _, dup := c.types[k]; dup || c.typeAlias[k] != nil {
				c.fail(def.Where(), "'%s' is already defined", def.NameText)
				continue
			}
			c.types[k] = &typeInfo{file: f, name: k, kind: Iface, iface: def}
		case *ast.Enum:
			c.checkName(def.NameText, def.Where())
			k := c.key(def.NameText)
			if _, dup := c.types[k]; dup || c.typeAlias[k] != nil {
				c.fail(def.Where(), "'%s' is already defined", def.NameText)
				continue
			}
			c.types[k] = &typeInfo{file: f, name: k, kind: enumKindOf(def), enum: def, typeParams: def.TypeParams}
		case *ast.TypeAlias:
			c.checkName(def.NameText, def.Where())
			k := c.key(def.NameText)
			if _, dup := c.types[k]; dup || c.typeAlias[k] != nil {
				c.fail(def.Where(), "'%s' is already defined", def.NameText)
				continue
			}
			c.typeAlias[k] = &typeAliasInfo{file: f, def: def}
		case *ast.Func:
			if def.IsMethod {
				continue
			}
			c.checkName(def.NameText, def.Where())
			k := c.key(def.NameText)
			if _, dup := c.funcs[k]; dup {
				c.fail(def.Where(), "redefinition of function '%s'", def.NameText)
				continue
			}
			c.funcs[k] = funcInfo{file: f, fn: def, key: k}
			if c.facts != nil {
				c.facts.Funcs[k] = def
			}
		case *ast.Decl:
			c.checkName(def.NameText, def.Where())
			if def.IsConst {
				c.consts[def.NameText] = true
			}
			if def.Shared {
				c.markShared(def.NameText)
				c.warn(def.Where(), "'export shared' is deprecated and will be removed in a future version; use 'export const' or pass state explicitly")
			} else if def.Export && !def.IsConst {
				c.fail(def.Where(), "cannot export top-level 'let'; use 'export shared' for shared mutable state")
			}
		}
	}
}

// ---- Imports ----

func (c *Checker) checkImports(f *ast.File) {
	c.imported = map[string]ImportedName{}
	c.usedImp = map[string]bool{}
	c.packages = map[string]pkgBinding{}
	c.usedPkg = map[string]bool{}
	byPath := map[string]*ast.File{}
	for _, g := range c.prog.Files {
		byPath[g.Path] = g
	}
	for _, imp := range f.Imports {
		if imp.Package != "" {
			c.bindPackage(f, imp)
			continue
		}
		if !IsLocalImportPath(imp.Path) {
			c.fail(imp.PathPos, "named import path '%s' must start with './' or '../'; use 'import <alias> from \"...\"' to import a package", imp.Path)
			continue
		}
		target := ResolveImportPath(f.Path, imp.Path)
		g, ok := byPath[target]
		if !ok {
			c.fail(imp.PathPos, "cannot find imported file %q", imp.Path)
			continue
		}
		gRoot, gInPkg := c.prog.packageOf(g.Path)
		fRoot := c.owner()
		if gInPkg && fRoot == "" {
			c.fail(imp.PathPos, "'%s' belongs to a package; use 'import <alias> from \"...\"' instead of named imports", imp.Path)
			continue
		}
		if fRoot != "" && (!gInPkg || gRoot != fRoot) {
			c.fail(imp.PathPos, "package file cannot import '%s' from outside its own package", imp.Path)
			continue
		}
		if importsCycle(c.prog, target, f.Path, map[string]bool{}) {
			c.fail(imp.PathPos, "circular import between '%s' and '%s'", f.Path, imp.Path)
		}
		for _, nm := range imp.Names {
			local := nm.Alias
			if local == "" {
				local = nm.Name
			}
			canon := c.key(nm.Name)
			found := false
			for _, d := range g.Defs {
				if d.Name() != nm.Name || !d.Exported() {
					continue
				}
				found = true
				switch def := d.(type) {
				case *ast.Func:
					c.imported[local] = ImportedName{Kind: FuncT, FuncNm: nm.Name, From: target, Name: local, At: nm.Where()}
					// Reuse the signature already resolved in the defining file's context
					// so default parameter constants do not get re-evaluated in the importer's scope.
					k := c.key(local)
					if old, had := c.funcs[k]; had && old.fn == def && old.laidOut {
						break
					}
					if src, had := c.funcs[canon]; had && src.fn == def && src.laidOut {
						src.key = canon
						c.funcs[k] = src
						break
					}
					c.funcs[k] = funcInfo{file: g, fn: def, key: canon}
				case *ast.Object:
					kind := Struct
					if def.Kind == "class" {
						kind = Class
					}
					if _, dup := c.types[c.key(local)]; !dup {
						c.types[c.key(local)] = &typeInfo{file: g, name: canon, kind: kind, obj: def, typeParams: def.TypeParams}
					}
					c.imported[local] = ImportedName{Kind: kind, TypeNm: nm.Name, From: target, Name: local, At: nm.Where()}
				case *ast.Interface:
					if _, dup := c.types[c.key(local)]; !dup {
						c.types[c.key(local)] = &typeInfo{file: g, name: canon, kind: Iface, iface: def}
					}
					c.imported[local] = ImportedName{Kind: Iface, TypeNm: nm.Name, From: target, Name: local, At: nm.Where()}
				case *ast.Enum:
					ek := enumKindOf(def)
					if _, dup := c.types[c.key(local)]; !dup {
						c.types[c.key(local)] = &typeInfo{file: g, name: canon, kind: ek, enum: def, typeParams: def.TypeParams}
					}
					c.imported[local] = ImportedName{Kind: ek, TypeNm: nm.Name, From: target, Name: local, At: nm.Where()}
				case *ast.TypeAlias:
					if _, dup := c.types[c.key(local)]; !dup {
						if _, isAlias := c.typeAlias[c.key(local)]; !isAlias {
							c.typeAlias[c.key(local)] = &typeAliasInfo{file: g, def: def}
						}
					}
					c.imported[local] = ImportedName{Kind: Alias, TypeNm: nm.Name, From: target, Name: local, At: nm.Where()}
				case *ast.Decl:
					found = true
					if def.IsConst && !def.Shared {
						c.consts[local] = true
					}
					if def.Shared {
						c.markShared(local)
					}
					c.imported[local] = ImportedName{Kind: FuncT, Name: local, From: target, At: nm.Where(), Val: c.resolveType(def.Typ, def.Where()),
						By: bindOfDecl(def), Decl: def}
				}
			}
			if !found {
				c.fail(nm.Pos, "'%s' does not export '%s'", imp.Path, nm.Name)
			}
		}
	}
}

// pkgBinding records a bound package alias's root path and import source location.
type pkgBinding struct {
	root string
	at   ast.Pos
}

// bindPackage validates and registers a whole-package import (`import a from "libs/a"`).
func (c *Checker) bindPackage(f *ast.File, imp *ast.Import) {
	name := imp.Package
	root, ok := c.prog.PkgRefs[PkgRefKey(f.Path, imp.Path)]
	if !ok {
		c.fail(imp.PathPos, "cannot find imported package %q", imp.Path)
		return
	}
	if isStdGroup(name) {
		c.fail(imp.Pos, "package alias '%s' conflicts with standard library module name", name)
		return
	}
	if _, dup := c.packages[name]; dup {
		c.fail(imp.Pos, "package alias '%s' is already bound to a package", name)
		return
	}
	if _, dup := c.imported[name]; dup {
		c.fail(imp.Pos, "package alias '%s' conflicts with an existing declaration in this file", name)
		return
	}
	if fi, ok := c.funcs[c.key(name)]; ok && fi.file == f {
		c.fail(imp.Pos, "package alias '%s' conflicts with an existing declaration in this file", name)
		return
	}
	if ti, ok := c.types[c.key(name)]; ok && ti.file == f {
		c.fail(imp.Pos, "package alias '%s' conflicts with an existing declaration in this file", name)
		return
	}
	c.packages[name] = pkgBinding{root: root, at: imp.Pos}
	if c.facts != nil {
		c.facts.Packages[NameKey(f.Path, name)] = root
	}
}

// pkgExported looks up a function or type declared at package root and reports whether it exists and is exported.
func (c *Checker) pkgExported(root, name string) (fi *funcInfo, ti *typeInfo, found, exported bool) {
	if f, ok := c.funcs[qualKey(root, name)]; ok && f.fn != nil {
		fc := f
		return &fc, nil, true, f.fn.Exported()
	}
	if info, ok := c.types[qualKey(root, name)]; ok {
		var exp bool
		switch {
		case info.obj != nil:
			exp = info.obj.Export
		case info.iface != nil:
			exp = info.iface.Export
		case info.enum != nil:
			exp = info.enum.Export
		}
		return nil, info, true, exp
	}
	return nil, nil, false, false
}

// pkgAlias resolves an exported type alias (`export type Row = Point`) inside a package.
func (c *Checker) pkgAlias(root, name string) (Type, bool) {
	a, ok := c.typeAlias[qualKey(root, name)]
	if !ok || a.file == nil || !a.def.Export {
		return Type{}, false
	}
	return c.resolveTypeAlias(a, a.def.Where()), true
}

// pkgSay reports diagnostics for missing or unexported package members.
func (c *Checker) pkgSay(at ast.Pos, pkgName, name string, found, exported bool) bool {
	if !found {
		c.fail(at, "package '%s' does not export '%s'", pkgName, name)
		return false
	}
	if !exported {
		c.fail(at, "package '%s' member '%s' is not exported", pkgName, name)
		return false
	}
	return true
}

// pkgType resolves a package-qualified type reference (`a.Pair`) in type position.
func (c *Checker) pkgType(nt *ast.NamedType, dot int) Type {
	pkgName, typeName := nt.Name[:dot], nt.Name[dot+1:]
	if strings.Contains(typeName, ".") {
		c.fail(nt.Where(), "invalid qualified type '%s': nested member access is not allowed", nt.Name)
		return errType
	}
	b, ok := c.packages[pkgName]
	if !ok {
		c.fail(nt.Where(), "unknown package '%s'; add 'import %s from \"...\"' first", pkgName, pkgName)
		return errType
	}
	if t, isAlias := c.pkgAlias(b.root, typeName); isAlias {
		c.usedPkg[pkgName] = true
		if len(nt.Args) > 0 {
			c.fail(nt.Where(), "type alias '%s' does not take type arguments", nt.Name)
		}
		return t
	}
	_, ti, found, exported := c.pkgExported(b.root, typeName)
	if !c.pkgSay(nt.Where(), pkgName, typeName, found, exported) {
		return errType
	}
	if ti == nil {
		c.fail(nt.Where(), "package '%s' member '%s' is a function, not a type", pkgName, typeName)
		return errType
	}
	c.usedPkg[pkgName] = true
	if len(ti.typeParams) > 0 {
		return c.instantiate(ti, nt, nt.Where())
	}
	if len(nt.Args) > 0 {
		c.fail(nt.Where(), "type '%s' is not generic and does not take type arguments", nt.Name)
	}
	return Type{Kind: ti.kind, Name: ti.name}
}

// checkFacadeLeaks ensures exported declarations in a package entry file do not expose types
// defined by transitive dependencies that callers cannot name directly.
func (c *Checker) checkFacadeLeaks(f *ast.File) {
	root := c.prog.PkgRoots[f.Path]
	if root == "" {
		return
	}
	one := func(t ast.Type) {
		if t == nil {
			return
		}
		c.refuseForeign(c.resolveType(t, t.Where()), root, t.Where())
	}
	// Generic declarations inspect written type syntax rather than instantiating type parameters,
	// rejecting package-qualified foreign types (`dep.Type`) while skipping own type parameters.
	var written func(t ast.Type, params map[string]bool)
	written = func(t ast.Type, params map[string]bool) {
		if t == nil {
			return
		}
		nt, ok := t.(*ast.NamedType)
		if !ok {
			return
		}
		if params[nt.Name] {
			return
		}
		if i := strings.Index(nt.Name, "."); i >= 0 {
			c.fail(nt.Where(), "package entry file cannot export type '%s' from another package", nt.Name[i+1:])
		}
		for _, a := range nt.Args {
			written(a, params)
		}
	}
	paramSet := func(tps []*ast.TypeParam) map[string]bool {
		if len(tps) == 0 {
			return nil
		}
		out := map[string]bool{}
		for _, tp := range tps {
			out[tp.Name] = true
		}
		return out
	}
	list := func(params []*ast.Param, ret ast.Type, own map[string]bool) {
		for _, p := range params {
			if own != nil {
				written(p.Typ, own)
				continue
			}
			one(p.Typ)
		}
		if own != nil {
			written(ret, own)
			return
		}
		one(ret)
	}
	for _, d := range f.Defs {
		if !d.Exported() {
			continue
		}
		switch def := d.(type) {
		case *ast.Func:
			if def.IsMethod {
				continue
			}
			list(def.Params, def.Ret, paramSet(def.TypeParams))
		case *ast.Object:
			own := paramSet(def.TypeParams)
			for _, fl := range def.Fields {
				if own != nil {
					written(fl.Typ, own)
					continue
				}
				one(fl.Typ)
			}
			for _, m := range def.Methods {
				list(m.Params, m.Ret, mergeParamSets(own, paramSet(m.TypeParams)))
			}
		case *ast.Interface:
			for _, fl := range def.Fields {
				one(fl.Typ)
			}
			for _, m := range def.Methods {
				list(m.Params, m.Ret, nil)
			}
		case *ast.TypeAlias:
			one(def.Typ)
		case *ast.Decl:
			one(def.Typ)
		}
	}
}

// mergeParamSets merges class-level and method-level type parameter sets, returning nil when both are empty.
func mergeParamSets(a, b map[string]bool) map[string]bool {
	if a == nil && b == nil {
		return nil
	}
	out := map[string]bool{}
	for k := range a {
		out[k] = true
	}
	for k := range b {
		out[k] = true
	}
	return out
}

// refuseForeign recursively checks whether t references a type belonging to another package.
func (c *Checker) refuseForeign(t Type, root string, at ast.Pos) {
	switch t.Kind {
	case List, Dict, Set, Channel:
		for _, a := range t.Args {
			c.refuseForeign(a, root, at)
		}
	case Struct, Class, Iface, Enum:
		if o := keyOwner(t.Name); o != "" && o != root {
			c.fail(at, "package entry file cannot export type '%s' from another package", bareName(t.Name))
		}
	}
}

// ResolveImportPath normalizes a relative `./` or `../` import path relative to fromFile
// using forward slashes so the loader, checker, and lowerer share a single canonical File.Path.
func ResolveImportPath(fromFile, rel string) string {
	dir := fromFile
	if i := strings.LastIndex(fromFile, "/"); i >= 0 {
		dir = fromFile[:i+1]
	} else {
		dir = ""
	}
	if strings.HasPrefix(rel, "./") {
		return cleanImportPath(dir + strings.TrimPrefix(rel, "./"))
	}
	if strings.HasPrefix(rel, "../") {
		rest := strings.TrimPrefix(rel, "../")
		if i := strings.LastIndex(dir[:max(0, len(dir)-1)], "/"); i >= 0 {
			return cleanImportPath(dir[:i+1] + rest)
		}
		return cleanImportPath(rest)
	}
	return cleanImportPath(rel)
}

// cleanImportPath canonicalizes slash-separated paths without altering letter case.
func cleanImportPath(p string) string {
	if !strings.Contains(p, "/") {
		return p
	}
	return path.Clean(p)
}

// IsLocalImportPath reports whether rel begins with `./` or `../`.
func IsLocalImportPath(rel string) bool {
	return strings.HasPrefix(rel, "./") || strings.HasPrefix(rel, "../")
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func importsCycle(p *Program, from, target string, seen map[string]bool) bool {
	if from == target {
		return true
	}
	if seen[from] {
		return false
	}
	seen[from] = true
	for _, f := range p.Files {
		if f.Path != from {
			continue
		}
		for _, imp := range f.Imports {
			if importsCycle(p, ResolveImportPath(from, imp.Path), target, seen) {
				return true
			}
		}
	}
	return false
}

// ---- Field and method layout ----

func (c *Checker) layout(name string) *typeInfo {
	info, ok := c.types[name]
	if !ok {
		return nil
	}
	if info.laidOut {
		return info
	}
	info.laidOut = true
	if genericTemplate(info) {
		return info
	}
	var fields []field
	var methods []methodSig
	if base := c.baseName(info); base != "" {
		if b := c.layout(base); b != nil {
			fields = append(fields, b.fields...)
			methods = append(methods, b.methods...)
		}
	}
	switch {
	case info.obj != nil:
		for _, f := range info.obj.Fields {
			fields = append(fields, field{Name: f.NameText, Typ: c.resolveType(f.Typ, f.Where()), Pos: f.Where()})
		}
		for _, m := range info.obj.Methods {
			methods = append(methods, c.signatureOf(m))
		}
	case info.iface != nil:
		for _, f := range info.iface.Fields {
			fields = append(fields, field{Name: f.NameText, Typ: c.resolveType(f.Typ, f.Where()), Pos: f.Where()})
		}
		for _, m := range info.iface.Methods {
			methods = append(methods, c.signatureOf(m))
		}
	}
	info.fields, info.methods = fields, methods
	if info.obj != nil {
		prevFile := c.file
		if info.file != nil && info.file != c.file {
			c.file = info.file
		}
		c.recordObjectJsonMeta(info.name, info.obj, fields)
		c.file = prevFile
	}
	if info.env != nil && info.obj != nil {
		for i, f := range fields {
			c.checkInstanceField(info, info.obj.Kind, fields[i].Pos, f)
		}
	}
	if c.facts != nil {
		c.facts.recordFields(info.name, fields)
		for _, m := range info.objMethods() {
			if len(m.TypeParams) > 0 {
				continue
			}
			c.facts.Funcs[info.name+"."+m.NameText] = m
		}
	}
	return info
}

// checkInstanceField enforces self-reference, struct-cycle, and value-field rules on monomorphized generic instances.
func (c *Checker) checkInstanceField(info *typeInfo, kind string, at ast.Pos, f field) {
	t := f.Typ
	if t.Name == info.name {
		c.fail(at, "field cannot recursively contain its enclosing type")
		return
	}
	if kind == "struct" {
		if t.Kind == Struct {
			c.refuseStructCycle(info.name, t.Name, at)
		}
		if !fieldHoldsValue(t) {
			c.fail(at, "struct field must be a value type, string, or struct, got %s", t)
		}
		return
	}
}

// objMethods returns the methods declared directly on t (excluding inherited interface declarations).
func (t *typeInfo) objMethods() []*ast.Func {
	if t.obj != nil {
		return t.obj.Methods
	}
	return nil
}

func (c *Checker) baseName(info *typeInfo) string {
	switch {
	case info.obj != nil && info.obj.Base != nil:
		return baseOf(info.obj.Base)
	case info.iface != nil && info.iface.Base != nil:
		return baseOf(info.iface.Base)
	}
	return ""
}

func baseOf(e ast.Expr) string {
	if n, ok := e.(*ast.Name); ok {
		return n.Text
	}
	return ""
}

func (c *Checker) signatureOf(m *ast.Func) methodSig {
	if len(m.TypeParams) > 0 {
		return methodSig{Name: m.NameText, Pos: m.Where(), TypeParams: m.TypeParams, Tmpl: m}
	}
	sig := methodSig{Name: m.NameText, Ret: c.retOf(m), Pos: m.Where()}
	for _, p := range m.Params {
		sig.Params = append(sig.Params, Param{Name: p.NameText, Typ: c.resolveType(p.Typ, p.Pos),
			Take: p.Take, Default: p.Default, Node: p})
	}
	return sig
}

func (c *Checker) retOf(m *ast.Func) Type {
	if m.Ret == nil {
		return Type{Kind: NoRet, Name: "void"}
	}
	t := c.resolveType(m.Ret, m.Where())
	c.checkTypeUsable(t, m.Where())
	return t
}

// typeAliasInfo stores a `type Name = Target` declaration and its cached target Type.
type typeAliasInfo struct {
	file   *ast.File
	def    *ast.TypeAlias
	typ    Type
	active bool // True while resolving this alias to detect cyclic alias chains.
	done   bool
}

// resolveTypeAlias resolves a type alias to its underlying concrete Type, reporting cycles and
// target errors in the file that declared the alias.
func (c *Checker) resolveTypeAlias(a *typeAliasInfo, where ast.Pos) Type {
	if a.done {
		return a.typ
	}
	if a.active {
		c.fail(where, "circular type alias '%s'", a.def.NameText)
		return errType
	}
	prevFile, prevImported := c.file, c.imported
	if a.file != c.file {
		c.imported = map[string]ImportedName{}
	}
	c.file = a.file
	a.active = true
	t := c.resolveType(a.def.Typ, a.def.Where())
	a.active = false
	c.file, c.imported = prevFile, prevImported
	c.checkTypeUsable(t, a.def.Where())
	a.done, a.typ = true, t
	return t
}

// resolveTypeAliasDefs resolves every type alias declared in f so cycles, invalid targets,
// and used imports on the right-hand side are accounted for under f.
func (c *Checker) resolveTypeAliasDefs(f *ast.File) {
	for _, d := range f.Defs {
		a, ok := d.(*ast.TypeAlias)
		if !ok {
			continue
		}
		info := c.typeAlias[c.key(a.NameText)]
		if info == nil || info.def != a {
			continue
		}
		info.done = false
		c.resolveTypeAlias(info, a.Where())
	}
}

// typeAliasTarget resolves name if it refers to a type alias in the current file's scope.
func (c *Checker) typeAliasTarget(name string, where ast.Pos) (Type, bool) {
	a, ok := c.typeAlias[c.key(name)]
	if !ok {
		return Type{}, false
	}
	return c.resolveTypeAlias(a, where), true
}

// typeNameFor resolves a type or type-alias identifier to its canonical key and typeInfo.
func (c *Checker) typeNameFor(name string, where ast.Pos) (string, *typeInfo, bool) {
	if t, isAlias := c.typeAliasTarget(name, where); isAlias {
		if t.Kind == ErrT {
			return "", nil, false
		}
		info, ok := c.types[t.Name]
		return t.Name, info, ok
	}
	k := c.key(name)
	info, ok := c.types[k]
	if ok {
		return info.name, info, true
	}
	return k, nil, false
}

func (c *Checker) resolveType(t ast.Type, where ast.Pos) Type {
	if t == nil {
		return errType
	}
	if ft, ok := t.(*ast.FuncType); ok {
		ret := Type{Kind: NoRet, Name: "void"}
		if ft.Ret != nil {
			ret = c.resolveType(ft.Ret, ft.Where())
			c.checkTypeUsable(ret, ft.Where())
		}
		params := make([]Type, 0, len(ft.Params))
		takes := make([]bool, 0, len(ft.Params))
		for _, p := range ft.Params {
			params = append(params, c.resolveType(p.Typ, ft.Where()))
			takes = append(takes, p.Take)
		}
		fv := funcTypeOfTake(ret, params, takes)
		c.checkTypeUsable(fv, ft.Where())
		return fv
	}
	nt, ok := t.(*ast.NamedType)
	if !ok {
		c.fail(where, "expected a type")
		return errType
	}
	if pt, ok := c.lookupTypeParam(nt.Name); ok {
		if len(nt.Args) > 0 {
			c.fail(nt.Where(), "type '%s' is not generic and does not take type arguments", nt.Name)
		}
		return pt
	}
	if i := strings.Index(nt.Name, "."); i >= 0 {
		return c.pkgType(nt, i)
	}
	if bt, ok := baseType(nt.Name); ok {
		if len(nt.Args) > 0 {
			c.fail(nt.Where(), "type %s does not take type arguments", bt)
		}
		return bt
	}
	switch nt.Name {
	case "Thread":
		if len(nt.Args) != 1 {
			c.fail(nt.Where(), "'%s' expects %d type argument(s), got %d", nt.Name, 1, len(nt.Args))
			return errType
		}
		arg := c.resolveType(nt.Args[0], nt.Where())
		c.checkThreadArg(arg, nt.Where())
		return Type{Kind: Thread, Name: nt.Name, Args: []Type{arg}}
	case "Channel":
		if len(nt.Args) != 1 {
			c.fail(nt.Where(), "'%s' expects %d type argument(s), got %d", nt.Name, 1, len(nt.Args))
			return errType
		}
		arg := c.resolveType(nt.Args[0], nt.Where())
		c.checkThreadArg(arg, nt.Where())
		return Type{Kind: Channel, Name: nt.Name, Args: []Type{arg}}
	case "list", "dict", "hashset":
		want := 1
		kind := List
		switch nt.Name {
		case "dict":
			want, kind = 2, Dict
		case "hashset":
			kind = Set
		}
		if len(nt.Args) != want {
			c.fail(nt.Where(), "'%s' expects %d type argument(s), got %d", nt.Name, want, len(nt.Args))
			return errType
		}
		var args []Type
		for _, a := range nt.Args {
			args = append(args, c.resolveType(a, nt.Where()))
		}
		c.checkTypeArguments(args, nt.Name, nt.Where())
		if kind == Dict || kind == Set {
			for _, a := range args[:1] {
				if msg := keyReason(a); msg != "" {
					c.fail(nt.Where(), "type %s cannot be used as %s key: %s", a, nt.Name, msg)
				}
			}
		}
		return Type{Kind: kind, Name: nt.Name, Args: args}
	}
	if a, ok := c.typeAlias[c.key(nt.Name)]; ok {
		if len(nt.Args) > 0 {
			c.fail(nt.Where(), "type alias '%s' does not take type arguments", nt.Name)
		}
		c.markUsed(nt.Name)
		return c.resolveTypeAlias(a, nt.Where())
	}
	c.markUsed(nt.Name)
	info, ok := c.types[c.key(nt.Name)]
	if !ok {
		c.fail(nt.Where(), "undefined type '%s'", nt.Name)
		return errType
	}
	if len(info.typeParams) > 0 {
		if info.kind == TaggedEnum {
			return c.instantiateEnum(info, nt, nt.Where())
		}
		return c.instantiate(info, nt, nt.Where())
	}
	if len(nt.Args) > 0 {
		c.fail(nt.Where(), "type '%s' is not generic and does not take type arguments", nt.Name)
	}
	return Type{Kind: info.kind, Name: info.name}
}

func baseType(name string) (Type, bool) {
	// Accept lowercase `bytes` as an alias for `Bytes`.
	if name == "bytes" {
		name = "Bytes"
	}
	for _, t := range []Type{
		{Kind: Bool, Name: "boolean"}, {Kind: Int, Name: "int"}, {Kind: Float, Name: "float"},
		{Kind: Byte, Name: "byte"}, {Kind: Unicode, Name: "unicode"}, {Kind: Str, Name: "string"},
		{Kind: Obj, Name: "object"},
		{Kind: Json, Name: "Json"},
		{Kind: Bytes, Name: "Bytes"},
		{Kind: Socket, Name: "Socket"},
		{Kind: Listener, Name: "Listener"},
		{Kind: Process, Name: "Process"},
		{Kind: HttpStream, Name: "HttpStream"},
		{Kind: FileReader, Name: "FileReader"},
	} {
		if t.Name == name {
			return t, true
		}
	}
	return Type{}, false
}

func (c *Checker) checkTypeUsable(t Type, where ast.Pos) {
	if t.Kind == Iface && t.BoundParam == "" {
		c.fail(where, "interface '%s' cannot be used as a concrete value or variable type", bareName(t.Name))
	}
}

func keyReason(t Type) string {
	switch t.Kind {
	case Float:
		return "float keys are not allowed because NaN != NaN"
	case Struct, List, Dict, Set:
		return "composite value and container types are not hashable"
	case Bool, Int, Byte, Unicode, Str, Enum, Class, Obj:
		return ""
	case Json:
		// Json nodes compare and hash by handle identity, matching class instances.
		return ""
	}
	return "type is not hashable"
}

// ---- Lexical scopes ----

type scopeVar struct {
	typ  Type
	pos  ast.Pos
	node any // Declaring AST node (*ast.Decl or *ast.Param).
	by   BindKind
}

// scope represents one lexical block level on the scope stack.
type scope struct {
	names map[string]scopeVar
}

func (c *Checker) openScope()  { c.scopes = append(c.scopes, scope{names: map[string]scopeVar{}}) }
func (c *Checker) closeScope() { c.scopes = c.scopes[:len(c.scopes)-1] }

func (c *Checker) lookup(name string) (scopeVar, bool) {
	v, _, ok := c.lookupAt(name)
	return v, ok
}

// lookupAt resolves name from innermost to outermost scope, returning its scope depth (0 = file top level).
func (c *Checker) lookupAt(name string) (scopeVar, int, bool) {
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if v, ok := c.scopes[i].names[name]; ok {
			return v, i, true
		}
	}
	return scopeVar{}, -1, false
}

func (c *Checker) declare(name string, t Type, at ast.Pos) {
	c.declareKind(name, t, at, nil, BindLocal)
}

func (c *Checker) declareNode(name string, t Type, at ast.Pos, node any) {
	by := BindLocal
	if _, isParam := node.(*ast.Param); isParam {
		by = BindParam
	}
	c.declareKind(name, t, at, node, by)
}

// declareKind registers name in the current scope, rejecting same-scope duplicates and outer-scope shadowing.
func (c *Checker) declareKind(name string, t Type, at ast.Pos, node any, by BindKind) {
	if len(c.scopes) == 0 {
		return
	}
	top := &c.scopes[len(c.scopes)-1]
	if _, dup := top.names[name]; dup {
		c.fail(at, "'%s' is already declared in this scope", name)
		return
	}
	for i := len(c.scopes) - 1; i >= 0; i-- {
		if _, outer := c.scopes[i].names[name]; outer {
			c.fail(at, "'%s' shadows an outer declaration", name)
			return
		}
	}
	// Reset `moved[name]` on every fresh declaration since `moved` is indexed by bare name across scopes.
	top.names[name] = scopeVar{typ: t, pos: at, node: node, by: by}
	c.moved[name] = moveInfo{}
}

// dedup removes duplicate diagnostics produced when loop bodies are checked across two passes.
// Related positions are part of the key: two errors with the same primary sentence but different
// handover points are two distinct facts and dropping one would lose an origin.
func dedup(es []Error) []Error {
	seen := map[string]bool{}
	var out []Error
	for _, e := range es {
		k := e.Error()
		for _, r := range e.Related {
			k += fmt.Sprintf("\x00%s:%d:%d:%s", r.File, r.Line, r.Col, r.Msg)
		}
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, e)
	}
	return out
}

// markShared and isShared track `export shared` bindings, which cannot be moved and live for the program's lifetime.
func (c *Checker) markShared(name string)    { c.shared[name] = true }
func (c *Checker) isShared(name string) bool { return c.shared[name] }
