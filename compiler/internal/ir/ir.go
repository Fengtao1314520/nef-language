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

// Package ir defines Nef's platform-independent three-address intermediate representation.
//
// Operands are integer or floating-point constants (K, KF), frame slots (L),
// static global slots (G), pooled string literal addresses (S), function entry
// addresses (Fn), or runtime type descriptors (D). Every slot is 8 bytes wide;
// T distinguishes integer/handle operations from IEEE-754 double-precision
// floating-point operations.
//
// Indirect memory accesses go exclusively through Load and Store, whose Base
// operand holds an address to dereference (used for class fields, collection
// elements, and string bytes). Static global slots are read and written via Mov.
package ir

import (
	"fmt"
	"strconv"
	"strings"
)

// T classifies an operand's machine representation.
type T uint8

const (
	TInt T = iota // 64-bit integer family: int, byte, boolean, unicode, enum, and pointer handles
	TFlt          // 64-bit IEEE-754 double-precision float
)

func (t T) String() string {
	if t == TFlt {
		return "flt"
	}
	return "int"
}

// Val is implemented by all IR instruction operands.
type Val interface {
	val()
	String() string
}

// K is a 64-bit integer immediate constant.
type K int64

func (K) val() { return }

func (k K) String() string { return strconv.FormatInt(int64(k), 10) }

// KF is a 64-bit float immediate constant stored as its raw IEEE-754 bit pattern.
type KF uint64

func (KF) val() { return }

func (f KF) String() string { return "flt:" + strconv.FormatUint(uint64(f), 16) }

// L is frame slot N, located at [rbp - 8*(N+1)].
type L int

func (L) val() { return }

func (l L) String() string { return "%" + strconv.Itoa(int(l)) }

// G is static global slot N (top-level let/const/shared variables and `args`).
type G int

func (G) val() { return }

func (g G) String() string { return "@" + strconv.Itoa(int(g)) }

// S is string literal index N in the static string pool.
type S int

func (S) val() { return }

func (s S) String() string { return "$" + strconv.Itoa(int(s)) }

// Fn is the code entry address of a compiled function used as a first-class value.
type Fn string

func (Fn) val() { return }

func (f Fn) String() string { return "&" + string(f) }

// Label identifies a branch target within a single IR function.
type Label int

// Inst is implemented by all IR instructions.
type Inst interface {
	inst()
	String() string
}

// Mov copies S into D (`D = S`).
type Mov struct {
	D Val
	S Val
	T T
}

// Neg computes arithmetic negation (`D = -S`) for integers or floats according to T.
type Neg struct {
	D, S Val
	T    T
}

// Not computes bitwise complement (`~S`); LNot computes logical negation (`!S`).
type (
	Not struct {
		D, S Val
	}
	LNot struct {
		D, S Val
	}
)

// Bin computes `D = A Op B`, dispatching to integer or SSE2 instructions according to T.
type Bin struct {
	Op      string // + - * / % & | ^ << >> >>>
	D, A, B Val
	T       T
}

// Cmp computes `D = (A Op B)` as 0 or 1.
type Cmp struct {
	Op      string // == != < <= > >=
	D, A, B Val
	T       T
}

// Br branches to To when `A Op B` holds (or fails when Neg is true).
type Br struct {
	Op   string
	A, B Val
	To   Label
	T    T
	Neg  bool // when true, branch if the comparison does not hold
}

// Control-flow and debug checkpoint instructions.
// IfOverflow immediately follows an integer add/sub/imul and branches on signed overflow (error 10021).
type (
	Jump struct{ To Label }
	Jz   struct {
		V  Val
		To Label
	}
	Jnz struct {
		V  Val
		To Label
	}
	Lbl struct{ At Label }

	IfOverflow struct{ To Label }

	// Dbg marks a source statement boundary for debug builds (`check.Program.Debug`).
	// Code generation lowers it to an indirect call through the host debug callback slot
	// and records its code offset by ID for breakpoints and single-stepping.
	Dbg struct {
		ID        int
		File      string
		Line, Col int
	}
)

// Cvt converts between int and float (exact int-to-float or truncate-toward-zero float-to-int).
type Cvt struct {
	D, S Val
	To   T
}

// Load reads `D = *[Base + Off]`; Store writes `*[Base + Off] = S`.
type (
	Load struct {
		D    Val
		Base Val
		Off  int
		T    T
		Size int // access width in bytes (0 selects the default 8-byte width)
		Sgn  bool
	}
	Store struct {
		Base Val
		Off  int
		S    Val
		T    T
		Size int
	}
)

// Addr loads the address of static global slot G into D (`D = &G`).
type Addr struct {
	D Val
	G G
}

// Call invokes a user function or `@`-prefixed runtime routine.
// FT specifies per-argument register classes (GPR vs. XMM), and RT specifies
// whether the return value is read from RAX or XMM0.
type Call struct {
	D    Val
	HasD bool
	Fn   string
	Args []Val
	FT   []T
	RT   T
	// Site records call-trace metadata for user function calls; nil for runtime helpers.
	Site *CallSite
}

// CallSite stores string pool indices for one entry in the static call-trace table:
// formatted source position, caller name, and callee name.
type CallSite struct {
	Pos    S
	Caller S
	Callee S
}

// Ret returns from the current function; Has is false for void returns.
type Ret struct {
	D   Val
	Has bool
	T   T
}

// PushHandler pushes an exception handler frame targeting Catch.
// When Default is true, the handler is the top-level fallback installed in `nef.main`,
// and code generation also records its landing address in the runtime's defaultHandler slot.
type PushHandler struct {
	Catch   Label
	Default bool
}

// PushAbandon links a stack-allocated unwind cleanup record for the current frame.
// On an uncaught throw across this frame, the runtime transfers control to Pad,
// which releases owned frame resources before resuming stack unwinding via `@throw_walk`.
type PushAbandon struct {
	Pad Label
	// Rec is the highest-numbered (lowest-address) slot of the 5 contiguous frame slots
	// reserved for the unwind record, so offsets +0..+32 stay within those 5 slots.
	Rec L
}

// PopHandler pops the topmost exception or unwind record from the handler chain.
type PopHandler struct{}

// SetPos writes the current source location string pointer directly into the
// thread state's throw-position slot before potentially throwing operations.
type SetPos struct{ S Val }

// Catch materializes the thrown error code (RAX), message (RDX), and optional
// source location (R9) into destination slots at the entry of a catch block.
type Catch struct {
	D, E Val
	// A receives the formatted throw location string; nil in the top-level default handler.
	A Val
}

func (*Mov) inst()         {}
func (*Neg) inst()         {}
func (*Not) inst()         {}
func (*LNot) inst()        {}
func (*Bin) inst()         {}
func (*Cmp) inst()         {}
func (*Br) inst()          {}
func (*Jump) inst()        {}
func (*Jz) inst()          {}
func (*Jnz) inst()         {}
func (*Lbl) inst()         {}
func (*IfOverflow) inst()  {}
func (*Dbg) inst()         {}
func (*Cvt) inst()         {}
func (*Load) inst()        {}
func (*Store) inst()       {}
func (*Addr) inst()        {}
func (*Call) inst()        {}
func (*CallValue) inst()   {}
func (*Ret) inst()         {}
func (*PushHandler) inst() {}
func (*PushAbandon) inst() {}
func (*PopHandler) inst()  {}
func (*SetPos) inst()      {}
func (*Catch) inst()       {}

func (m *Mov) String() string  { return fmt.Sprintf("%s = %s :: %s", m.D, m.S, m.T) }
func (n *Neg) String() string  { return fmt.Sprintf("%s = -%s :: %s", n.D, n.S, n.T) }
func (n *Not) String() string  { return fmt.Sprintf("%s = ~%s", n.D, n.S) }
func (l *LNot) String() string { return fmt.Sprintf("%s = !%s", l.D, l.S) }

func (b *Bin) String() string {
	return fmt.Sprintf("%s = %s %s %s :: %s", b.D, b.A, b.Op, b.B, b.T)
}

func (c *Cmp) String() string {
	return fmt.Sprintf("%s = %s %s %s :: %s", c.D, c.A, c.Op, c.B, c.T)
}

func (b *Br) String() string {
	if b.Neg {
		return fmt.Sprintf("if %s !%s %s goto L%d", b.A, b.Op, b.B, b.To)
	}
	return fmt.Sprintf("if %s %s %s goto L%d :: %s", b.A, b.Op, b.B, b.To, b.T)
}

func (j *Jump) String() string { return fmt.Sprintf("goto L%d", j.To) }
func (j *Jz) String() string   { return fmt.Sprintf("if %s == 0 goto L%d", j.V, j.To) }
func (j *Jnz) String() string  { return fmt.Sprintf("if %s != 0 goto L%d", j.V, j.To) }
func (l *Lbl) String() string  { return fmt.Sprintf("L%d:", l.At) }

func (j *IfOverflow) String() string { return fmt.Sprintf("if overflow goto L%d", j.To) }

func (d *Dbg) String() string { return fmt.Sprintf("dbg #%d %s:%d:%d", d.ID, d.File, d.Line, d.Col) }

func (c *Cvt) String() string { return fmt.Sprintf("%s = %s as %s", c.D, c.S, c.To) }

func (l *Load) String() string {
	sz := l.Size
	if sz == 0 {
		sz = 8
	}
	return fmt.Sprintf("%s = [%s+%d] :: %s.%d", l.D, l.Base, l.Off, l.T, sz)
}

func (s *Store) String() string {
	sz := s.Size
	if sz == 0 {
		sz = 8
	}
	return fmt.Sprintf("[%s+%d] = %s :: %s.%d", s.Base, s.Off, s.S, s.T, sz)
}

func (a *Addr) String() string { return fmt.Sprintf("%s = &%s", a.D, a.G) }

func (p *PushHandler) String() string { return fmt.Sprintf("push handler → L%d", p.Catch) }
func (p *PushAbandon) String() string { return fmt.Sprintf("push abandon → L%d", p.Pad) }
func (p *PopHandler) String() string  { return "pop handler" }
func (s *SetPos) String() string      { return fmt.Sprintf("_ = set position %s", s.S) }
func (c *Catch) String() string {
	if c.A == nil {
		return fmt.Sprintf("%s, %s = catch", c.D, c.E)
	}
	return fmt.Sprintf("%s, %s, %s = catch", c.D, c.E, c.A)
}

func (c *Call) String() string {
	var ts []string
	for _, t := range c.FT {
		ts = append(ts, t.String())
	}
	dst := "_"
	if c.HasD {
		dst = c.D.String()
	}
	return fmt.Sprintf("%s = call %s(%s) :: [%s]", dst, c.Fn, join(c.Args), strings.Join(ts, ","))
}

// CallValue invokes an indirect function pointer held in Target.
type CallValue struct {
	D      Val
	HasD   bool
	Target Val
	Args   []Val
	FT     []T
	RT     T
}

func (v *CallValue) String() string {
	var ts []string
	for _, t := range v.FT {
		ts = append(ts, t.String())
	}
	dst := "_"
	if v.HasD {
		dst = v.D.String()
	}
	return fmt.Sprintf("%s = callv %s(%s) :: [%s]", dst, v.Target, join(v.Args), strings.Join(ts, ","))
}

func (r *Ret) String() string {
	if !r.Has {
		return "ret"
	}
	return fmt.Sprintf("ret %s :: %s", r.D, r.T)
}

func join(vs []Val) string {
	parts := make([]string, len(vs))
	for i, v := range vs {
		parts[i] = v.String()
	}
	return strings.Join(parts, ", ")
}

// Func represents a lowered callable function. Slots is the total frame slot
// count; Params and PT describe the incoming parameter slots and their register classes.
type Func struct {
	Name   string
	Slots  int
	Params int
	PT     []T
	Next   Label
	Body   []Inst
	// Locals records named frame slots for debugger inspection.
	Locals []Local
}

// Local maps a named variable to its frame slot and debugger value kind
// ("int", "float", "bool", "byte", "rune", or "handle").
type Local struct {
	Slot int
	Name string
	Kind string
	Type string
}

// New constructs an empty IR function with the given symbol name.
func New(name string) *Func { return &Func{Name: name} }

// Temp allocates and returns the next frame slot.
func (f *Func) Temp() L {
	l := L(f.Slots)
	f.Slots++
	return l
}

// Reserve allocates n contiguous frame slots and returns the first slot index.
func (f *Func) Reserve(n int) L {
	l := L(f.Slots)
	f.Slots += n
	return l
}

// Fresh allocates and returns a new branch label within f.
func (f *Func) Fresh() Label {
	l := f.Next
	f.Next++
	return l
}

// Emit appends an instruction to f's body.
func (f *Func) Emit(in Inst) { f.Body = append(f.Body, in) }

// Prog represents a complete lowered IR program.
type Prog struct {
	Funcs   []*Func
	Strings []string
	Descs   []Desc // runtime type descriptor table
	Globals int
	Entry   string
	// Debug enables ir.Dbg checkpoint emission and reserves the host callback slot in .data.
	Debug bool
	// Names records top-level static variables for debugger inspection.
	Names []GlobalName

	descAt map[string]D // canonical type key -> descriptor index for deduplication
}

// GlobalName describes a top-level static variable slot for debugger inspection.
type GlobalName struct {
	Slot int
	Name string
	Kind string
	Type string
	File string
	Line int
}

// Func looks up an IR function by name, creating it if absent.
func (p *Prog) Func(name string) *Func {
	for _, f := range p.Funcs {
		if f.Name == name {
			return f
		}
	}
	f := New(name)
	p.Funcs = append(p.Funcs, f)
	return f
}

// Intern deduplicates s in the string literal pool and returns its index.
func (p *Prog) Intern(s string) S {
	for i, v := range p.Strings {
		if v == s {
			return S(i)
		}
	}
	p.Strings = append(p.Strings, s)
	return S(len(p.Strings) - 1)
}

// AddString appends s to the string literal pool without deduplication and returns its index.
func (p *Prog) AddString(s string) S {
	p.Strings = append(p.Strings, s)
	return S(len(p.Strings) - 1)
}

// Dump formats p as human-readable text for unit tests and debugging.
func Dump(p *Prog) string {
	var b strings.Builder
	fmt.Fprintf(&b, "globals=%d strings=%d entry=%s\n", p.Globals, len(p.Strings), p.Entry)
	for i, s := range p.Strings {
		fmt.Fprintf(&b, "  $%d = %q\n", i, s)
	}
	for _, f := range p.Funcs {
		fmt.Fprintf(&b, "func %s (slots=%d)\n", f.Name, f.Slots)
		for _, in := range f.Body {
			fmt.Fprintf(&b, "  %s\n", in.String())
		}
	}
	return b.String()
}

// D is the index of a runtime type descriptor in Prog.Descs, passed to generic
// runtime formatting and destruction routines (such as `console.print` and `number.to_string`).
type D int

func (D) val() { return }

func (d D) String() string { return "&" + strconv.Itoa(int(d)) }

// DescKind identifies a runtime type category in the descriptor table; values
// must stay synchronized with `nef.print` and `internal/lower/desc.go`.
type DescKind int64

const (
	KindInt DescKind = iota + 1 // int, enum
	KindBool
	KindChar // unicode code point encoded as UTF-8
	KindFloat
	KindString // string handle
	KindList
	KindDict
	KindSet
	KindStruct     // inline value block with field names, offsets, and field descriptors
	KindClass      // heap object handle using the same field descriptor layout as KindStruct
	KindBox        // boxed `object` dispatched via the 8-byte header type tag
	KindNull       // nullable null value
	KindTagTable   // type-tag lookup table referenced by KindBox
	KindByte       // 1-byte unsigned integer field or value
	KindJson       // Json tree handle (printed via nef.json.render, freed via nef.json.free)
	KindBytes      // contiguous byte buffer handle
	KindHandle     // OS socket/listener handle closed via closesocket
	KindProc       // child Process handle closed via @proc_close
	KindThread     // Thread<T> handle joined and released via @thread_join at scope exit
	KindHttpStream // single-owner WinHTTP session/connection/request triple, closed via @http_stream_close
	KindFileReader // single-owner streaming line reader handle, closed via @file_reader_close_quiet
	KindTaggedEnum // heap-allocated tagged data enum with 8-byte discriminant tag at offset 0 and variant descriptors in Tags
	KindChannel    // Channel<T> handle with a generational refcounted table entry and per-channel CVs
)

// Field describes one struct or class field within a runtime type descriptor.
type Field struct {
	Name S
	Off  int64
	Type D
}

// TagRef maps an 8-byte runtime type tag to its corresponding type descriptor for boxed `object` values.
type TagRef struct {
	Tag  int64
	Desc D
}

// Desc represents one runtime type descriptor in the static data section.
// Cross-references (Name, Elem, Key, Fields, Tags) are encoded in .data as
// signed byte offsets relative to the descriptor itself, avoiding pointer relocations.
type Desc struct {
	Kind   DescKind
	Tag    int64 // runtime type tag for struct/class; 0 for other kinds
	Name   S     // type name string index for struct/class
	Elem   D     // element descriptor for list/hashset/channel, value descriptor for dict, result for KindThread, or tag table for KindBox
	Key    D     // key descriptor for dict
	Fields []Field
	Tags   []TagRef // populated only for KindTagTable
}

// NewDesc reserves or reuses a descriptor slot keyed by canonical type spelling.
// Reserving the index before populating fields allows mutually recursive class
// types to form cyclic descriptor graphs without infinite recursion.
func (p *Prog) NewDesc(key string) D {
	if n, ok := p.descAt[key]; ok {
		return n
	}
	n := D(len(p.Descs))
	p.Descs = append(p.Descs, Desc{})
	if p.descAt == nil {
		p.descAt = map[string]D{}
	}
	p.descAt[key] = n
	return n
}

// DescOf returns the existing descriptor index for key, or -1 if not yet registered.
func (p *Prog) DescOf(key string) D {
	if n, ok := p.descAt[key]; ok {
		return n
	}
	return -1
}
