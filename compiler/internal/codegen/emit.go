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

package codegen

import (
	"fmt"
	"strings"

	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/runtime"
	"neflang.org/nf/internal/x64"
)

// The emitter: intermediate code to x86-64, following the calling convention.
// A narrow model that deliberately does no register allocation: every value lives in a frame
// slot and moves into rax/rcx for arithmetic; the first four arguments go in rcx, rdx, r8, r9
// (floats in xmm0-3), the fifth and beyond in the outgoing-argument area of the frame. rax is
// the scratch register for moving arguments; it is not an argument register, so placing
// arguments in order cannot overwrite each other.

// The argument registers, in the order fixed by the calling convention.
var intArgs = []int{x64.RCX, x64.RDX, x64.R8, x64.R9}

// signBitMask is the bit a float negation flips: the sign bit of an IEEE double. Written as
// -1<<63 rather than 1<<63, because the latter overflows when stored as an int64 constant.
var signBitMask int64 = -1 << 63

// reachableIRFuncs returns the subset of p.Funcs reachable from p.Entry through direct calls
// and first-class ir.Fn value references, preserving original emission order.
func reachableIRFuncs(p *ir.Prog) []*ir.Func {
	if p.Entry == "" {
		return p.Funcs
	}
	byName := make(map[string]*ir.Func, len(p.Funcs))
	for _, f := range p.Funcs {
		byName[f.Name] = f
	}
	if _, ok := byName[p.Entry]; !ok {
		return p.Funcs
	}
	kept := map[string]bool{p.Entry: true}
	queue := []string{p.Entry}
	visit := func(v ir.Val) {
		if fn, ok := v.(ir.Fn); ok {
			name := string(fn)
			if _, exists := byName[name]; exists && !kept[name] {
				kept[name] = true
				queue = append(queue, name)
			}
		}
	}
	for len(queue) > 0 {
		cur := byName[queue[0]]
		queue = queue[1:]
		for _, in := range cur.Body {
			switch x := in.(type) {
			case *ir.Call:
				if _, exists := byName[x.Fn]; exists && !kept[x.Fn] {
					kept[x.Fn] = true
					queue = append(queue, x.Fn)
				}
				for _, a := range x.Args {
					visit(a)
				}
			case *ir.CallValue:
				visit(x.Target)
				for _, a := range x.Args {
					visit(a)
				}
			case *ir.Mov:
				visit(x.S)
			case *ir.Store:
				visit(x.Base)
				visit(x.S)
			case *ir.Load:
				visit(x.Base)
			case *ir.Ret:
				if x.Has {
					visit(x.D)
				}
			case *ir.Bin:
				visit(x.A)
				visit(x.B)
			case *ir.Cmp:
				visit(x.A)
				visit(x.B)
			case *ir.Br:
				visit(x.A)
				visit(x.B)
			case *ir.Jz:
				visit(x.V)
			case *ir.Jnz:
				visit(x.V)
			case *ir.Neg:
				visit(x.S)
			case *ir.Not:
				visit(x.S)
			case *ir.LNot:
				visit(x.S)
			case *ir.Cvt:
				visit(x.S)
			case *ir.SetPos:
				visit(x.S)
			}
		}
	}
	out := make([]*ir.Func, 0, len(kept))
	for _, f := range p.Funcs {
		if kept[f.Name] {
			out = append(out, f)
		}
	}
	return out
}

// Emit turns the whole program into machine code and returns the entry point's offset
// inside the code section.
func Emit(p *ir.Prog, l *Linker, d *DataLayout) (int, error) {
	ir.Optimize(p)
	funcs := reachableIRFuncs(p)
	e := &em{l: l, a: l.Asm(), d: d, fn: map[string]x64.Label{}, lab: map[key]x64.Label{}}
	// User code starts at offset 0; the anchor label marks the first byte so that call-trace
	// return addresses are computed relative to this origin.
	e.anchor = l.Label()
	l.Asm().Mark(e.anchor)
	// The runtime blob follows user code (assemble uses this position as base), so codeEnd
	// marks the first byte after user code: the throw walk uses it to tell which frame layer
	// is still inside user code.
	e.codeEnd = l.Label()
	// Detect whether this program starts any thread: only then is the @thread_begin entry
	// address copied into the runtime slot at start-up. A program without threads produces
	// byte-identical output and avoids three instructions for an unused address.
	for _, f := range funcs {
		for _, in := range f.Body {
			if c, ok := in.(*ir.Call); ok && c.Fn == "@thread_start" {
				e.usesThread = true
			}
		}
	}
	for _, f := range funcs {
		if strings.HasPrefix(f.Name, "@") {
			return 0, fmt.Errorf("function name %q starts with @, which is reserved for runtime routines", f.Name)
		}
		e.fn[f.Name] = l.Label()
	}
	for i, f := range funcs {
		if err := e.function(f, int32(i), f.Name == p.Entry); err != nil {
			return 0, fmt.Errorf("%s：%w", f.Name, err)
		}
	}
	// User code ends here; the runtime blob is appended after this point (assemble uses it as base).
	l.Asm().Mark(e.codeEnd)
	entry, ok := e.fn[p.Entry]
	if !ok {
		return 0, fmt.Errorf("entry point %q not found", p.Entry)
	}
	off, ok := e.a.OffsetOf(entry)
	if !ok {
		return 0, fmt.Errorf("entry point has no assigned offset")
	}
	return off, nil
}

// key is a label inside one function: ir numbers labels per function, so the same number
// appears in different functions and the key has to carry the function number too.
type key struct {
	fn  int32
	lab ir.Label
}

type em struct {
	l     *Linker
	a     *x64.Asm
	d     *DataLayout
	fn    map[string]x64.Label
	lab   map[key]x64.Label
	cur   int32
	slots int // frame slot count for the current function; used to place 5th and later arguments
	// maxOut is the largest number of arguments beyond the fourth in any call in this function;
	// the frame bottom reserves slots for it so outgoing arguments do not overwrite local slots.
	maxOut int
	// anchor marks the first byte of user code: call-trace return addresses are offsets from
	// here; start-up writes its absolute address into the runtime `codeBase` slot, and the
	// throw subtracts it from a stack return address before looking up the table.
	anchor x64.Label
	// codeEnd marks the first byte after user code: the runtime blob starts here, and the throw
	// walk uses it to determine whether a return address is inside user code (written only in
	// debug builds).
	codeEnd x64.Label
	// trace is the number of call-trace entries filled so far, in the same order as BuildData.
	trace int
	// usesThread is true when the program contains a @thread_start call; only then is the
	// thread entry address copied into the runtime slot at start-up (see threadInit).
	usesThread bool
}

// traceInit fills three slots at start-up: the address of the first byte of user code, where
// the call-trace table sits, and how many rows it has. Once per program - no function grows an
// extra instruction at its top, because the table lives in the data section and is looked up when
// something throws. With an empty table (a program without a single call of a user function)
// nothing is written, the runtime reads zeros and prints no chain.
func (e *em) traceInit() {
	if e.d.TraceN == 0 {
		return
	}
	e.a.LeaLabel(x64.RAX, e.anchor)
	e.l.StoreRtData("codeBase", x64.RAX)
	e.l.LeaGlobal(x64.RAX, e.d.TraceBase)
	e.l.StoreRtData("traceBase", x64.RAX)
	e.a.MovImm(x64.RCX, int64(e.d.TraceN))
	e.l.StoreRtData("traceCount", x64.RCX)
}

// dbgInit places two more positions at start-up, and only when the build carries debug
// information: the first byte after user code (the throw walks the frame chain outward and uses
// it to tell which layer is still user code), and the address of the host-callback slot. That
// slot lives in the user's half of the data section and the host only knows that one, while the
// runtime cannot reach an offset across the other half - so start-up copies its address over, and
// the callback itself still gets written into that slot. A build without debug information writes
// neither: the throw reads zero and skips the whole stretch.
func (e *em) dbgInit() {
	if e.d.DbgHost < 0 {
		return
	}
	e.a.LeaLabel(x64.RAX, e.codeEnd)
	e.l.StoreRtData("codeEnd", x64.RAX)
	e.l.LeaData(x64.RAX, e.d.DbgHost)
	e.l.StoreRtData("dbgHost", x64.RAX)
}

// threadInit places one more position at start-up, and only when this program really starts
// a thread: where the first code a new thread runs (@thread_begin) begins in the code section.
// The emit step writes it rather than the runtime working it out: only after assembly does anyone
// know where each routine landed, and CreateThread wants a runtime address - which is exactly
// what is already resolved here. The default handler's landing does the same thing (see the
// PushHandler case above). A program that never starts a thread writes not one byte: that cell
// reads zero, and only @thread_start reads it, which only a program that starts threads reaches.
func (e *em) threadInit() {
	if !e.usesThread {
		return
	}
	e.a.LeaLabel(x64.RAX, e.l.RtLabel("@thread_begin"))
	e.l.StoreRtData("threadEntry", x64.RAX)
}

// maxOutOf scans the function body and returns the largest number of arguments beyond the
// fourth in any single call.
func maxOutOf(f *ir.Func) int {
	m := 0
	for _, in := range f.Body {
		switch c := in.(type) {
		case *ir.Call:
			if n := len(c.Args) - 4; n > m {
				m = n
			}
		case *ir.CallValue:
			if n := len(c.Args) - 4; n > m {
				m = n
			}
		}
	}
	return m
}

func (e *em) function(f *ir.Func, id int32, entry bool) error {
	e.a.Mark(e.fn[f.Name])
	e.cur = id
	e.slots = f.Slots
	e.maxOut = maxOutOf(f)
	if entry {
		e.l.EntryStart(f.Slots, e.maxOut)
		e.traceInit()
		e.dbgInit()
		e.threadInit()
	} else {
		Prologue(e.a, f.Slots, e.maxOut)
	}
	e.l.StackGuard()
	// Arguments are still in rcx/rdx/r8/r9 and xmm0-3; move them into this frame's slots first.
	// Static slots and literal addresses cannot be callee parameter destinations, so only frame slots are written here.
	for i := 0; i < f.Params; i++ {
		if i < 4 {
			if i < len(f.PT) && f.PT[i] == ir.TFlt {
				e.a.MovsdStore(x64.RBP, slotOff(i), i)
				continue
			}
			e.a.MovStore(x64.RBP, slotOff(i), intArgs[i])
			continue
		}
		e.a.MovLoad(x64.RAX, x64.RBP, inArgOff(i+1))
		e.a.MovStore(x64.RBP, slotOff(i), x64.RAX)
	}
	for _, in := range f.Body {
		if err := e.inst(f, in); err != nil {
			return err
		}
	}
	// Falling off the end of the body without a ret is safe: a zero value is returned and the
	// epilogue releases this frame's values as usual.
	Epilogue(e.a, f.Slots, e.maxOut)
	e.a.Ret()
	return nil
}

// label returns - creating one if needed - the x64 label corresponding to a given ir label
// inside a function.
func (e *em) label(f *ir.Func, l ir.Label) x64.Label {
	k := key{e.cur, l}
	if got, ok := e.lab[k]; ok {
		return got
	}
	got := e.l.Label()
	e.lab[k] = got
	return got
}

func (e *em) inst(f *ir.Func, in ir.Inst) error {
	switch x := in.(type) {
	case *ir.Lbl:
		e.a.Mark(e.label(f, x.At))

	case *ir.Dbg:
		// One checkpoint is four instructions: the ID and this frame's RBP are passed to the host,
		// then a call through the address in the data section. At a statement boundary no live
		// values remain in registers (temporaries always land in slots), so the host may clobber
		// rax/rcx/rdx and xmm freely; the 32-byte shadow space is already reserved in the frame
		// (see shadowBytes in frame.go).
		e.l.noteSite(Site{ID: x.ID, Func: f.Name, Offset: e.a.PC(), File: x.File, Line: x.Line, Col: x.Col})
		e.a.MovImm(x64.RCX, int64(x.ID))
		e.a.Mov(x64.RDX, x64.RBP)
		e.l.LoadGlobal(x64.RAX, e.d.DbgHost)
		e.a.CallReg(x64.RAX)

	case *ir.IfOverflow:
		// Immediately follows add/sub/imul: if OF is set, jump to throw error 10021.
		e.a.Jcc(x64.O, e.label(f, x.To))

	case *ir.Jump:
		e.a.Jmp(e.label(f, x.To))

	case *ir.Jz:
		if err := e.into(x64.RAX, x.V); err != nil {
			return err
		}
		e.a.Test(x64.RAX, x64.RAX)
		e.a.Jcc(x64.E, e.label(f, x.To))

	case *ir.Jnz:
		if err := e.into(x64.RAX, x.V); err != nil {
			return err
		}
		e.a.Test(x64.RAX, x64.RAX)
		e.a.Jcc(x64.NE, e.label(f, x.To))

	case *ir.Mov:
		return e.mov(x.D, x.S, x.T)

	case *ir.Neg:
		if x.T == ir.TFlt {
			// Negation is a sign-bit flip: one xor with the sign-bit mask saves a float subtraction.
			if err := e.intoX(0, x.S); err != nil {
				return err
			}
			e.a.MovImm(x64.RAX, signBitMask)
			e.a.MovsdFromGPR(1, x64.RAX)
			e.a.Xorpd(0, 1)
			return e.storeX(x.D, 0)
		}
		if err := e.into(x64.RAX, x.S); err != nil {
			return err
		}
		e.a.Neg(x64.RAX)
		return e.store(x.D, x64.RAX)

	case *ir.Not:
		if err := e.into(x64.RAX, x.S); err != nil {
			return err
		}
		e.a.Not(x64.RAX)
		return e.store(x.D, x64.RAX)

	case *ir.LNot:
		if err := e.into(x64.RAX, x.S); err != nil {
			return err
		}
		e.a.Test(x64.RAX, x64.RAX)
		return e.setFlag(x.D, x64.E)

	case *ir.Bin:
		return e.bin(x)

	case *ir.Cmp:
		return e.cmp(x)

	case *ir.Br:
		return e.br(f, x)

	case *ir.Cvt:
		return e.cvt(x)

	case *ir.Load:
		return e.load(x)

	case *ir.Store:
		return e.store_(x)

	case *ir.Addr:
		e.l.LeaGlobal(x64.RAX, e.d.Global[x.G])
		return e.store(x.D, x64.RAX)

	case *ir.Call:
		return e.call(x)

	case *ir.CallValue:
		return e.callValue(x)

	case *ir.PushHandler:
		e.a.LeaLabel(x64.RCX, e.label(f, x.Catch))
		if x.Default {
			// The default handler's landing address is also copied to the runtime: the throw step
			// asks "is anyone catching?" and must exclude it. The value in rcx is untouched; the
			// call below still passes it as the @push_handler argument. The slot lives in each
			// thread's state block (two threads have two different default landings), so StoreState is used.
			e.l.StoreState(x64.RCX, runtime.StateAt("defaultHandler"))
		}
		e.a.Call(e.l.RtLabel("@push_handler"))

	case *ir.PushAbandon:
		// The unwind record lives in this frame: rdx points to the first of the five contiguous
		// slots, rcx to the frame's cleanup record start. The pad and catch labels are local to
		// this function; the runtime only knows their addresses.
		e.a.LeaMem(x64.RDX, x64.RBP, slotOff(int(x.Rec)))
		e.a.LeaLabel(x64.RCX, e.label(f, x.Pad))
		e.a.Call(e.l.RtLabel("@push_abandon"))

	case *ir.PopHandler:
		e.a.Call(e.l.RtLabel("@pop_handler"))

	case *ir.SetPos:
		// Setting the position is two steps: load the position text address into rcx, then write
		// it directly into the runtime's static slot. Previously this was a @set_pos call that ran
		// every loop iteration, doubling the cost of index access and function call benchmarks.
		if err := e.into(x64.RCX, x.S); err != nil {
			return err
		}
		e.l.StoreState(x64.RCX, runtime.StThrowAt)

	case *ir.Catch:
		// @throw leaves the code in rax, the message in rdx, and the position in r9;
		// store them into the catch block's local variables.
		if err := e.store2(x.D, x64.RAX, x.E, x64.RDX); err != nil {
			return err
		}
		if x.A == nil {
			return nil
		}
		return e.store(x.A, x64.R9)

	case *ir.Ret:
		if x.Has {
			if x.T == ir.TFlt {
				if err := e.intoX(0, x.D); err != nil {
					return err
				}
			} else if err := e.into(x64.RAX, x.D); err != nil {
				return err
			}
		}
		Epilogue(e.a, f.Slots, e.maxOut)
		e.a.Ret()

	default:
		return fmt.Errorf("emitter does not recognize IR instruction %T", in)
	}
	return nil
}

func (e *em) mov(d, s ir.Val, t ir.T) error {
	if t == ir.TFlt {
		if err := e.intoX(0, s); err != nil {
			return err
		}
		return e.storeX(d, 0)
	}
	// Writing a 32-bit-fitting constant into a frame slot: one `mov qword [rbp-8k], imm` suffices,
	// no need to move through rax first (the zeroing paths use this most: once at frame start,
	// once after a value is released).
	if slot, ok := d.(ir.L); ok {
		if v, ok := s.(ir.K); ok && v >= -0x80000000 && v <= 0x7fffffff {
			e.a.MovImmMem(x64.RBP, slotOff(int(slot)), int32(v))
			return nil
		}
	}
	if err := e.into(x64.RAX, s); err != nil {
		return err
	}
	return e.store(d, x64.RAX)
}

func (e *em) bin(x *ir.Bin) error {
	if x.T == ir.TFlt {
		if err := e.intoX(0, x.A); err != nil {
			return err
		}
		if err := e.intoX(1, x.B); err != nil {
			return err
		}
		switch x.Op {
		case "+":
			e.a.Addsd(0, 1)
		case "-":
			e.a.Subsd(0, 1)
		case "*":
			e.a.Mulsd(0, 1)
		case "/":
			e.a.Divsd(0, 1)
		case "%":
			e.a.MovsdToGPR(x64.RCX, 0)
			e.a.MovsdToGPR(x64.RDX, 1)
			e.a.Call(e.l.RtLabel("@fmod"))
			e.a.MovsdFromGPR(0, x64.RAX)
		default:
			return fmt.Errorf("float does not support operator %s", x.Op)
		}
		return e.storeX(x.D, 0)
	}
	if err := e.into(x64.RAX, x.A); err != nil {
		return err
	}
	if err := e.into(x64.RCX, x.B); err != nil {
		return err
	}
	dst := x64.RAX
	switch x.Op {
	case "+":
		e.a.Add(x64.RAX, x64.RCX)
	case "-":
		e.a.Sub(x64.RAX, x64.RCX)
	case "*":
		e.a.Imul(x64.RAX, x64.RCX)
	case "/":
		e.a.Cqo()
		e.a.Idiv(x64.RCX)
	case "%":
		e.a.Cqo()
		e.a.Idiv(x64.RCX)
		dst = x64.RDX
	case "&":
		e.a.And(x64.RAX, x64.RCX)
	case "|":
		e.a.Or(x64.RAX, x64.RCX)
	case "^":
		e.a.Xor(x64.RAX, x64.RCX)
	case "<<":
		e.a.Shl(x64.RAX)
	case ">>":
		e.a.Sar(x64.RAX)
	case ">>>":
		e.a.Shr(x64.RAX)
	default:
		return fmt.Errorf("emitter does not recognize integer operator %q", x.Op)
	}
	return e.store(x.D, dst)
}

// condFor turns a comparison operator into an x64 condition code (signed).
func condFor(op string) (x64.Cond, error) {
	switch op {
	case "==":
		return x64.E, nil
	case "!=":
		return x64.NE, nil
	case "<":
		return x64.L, nil
	case "<=":
		return x64.LE, nil
	case ">":
		return x64.G, nil
	case ">=":
		return x64.GE, nil
	}
	return 0, fmt.Errorf("unrecognized comparison operator %q", op)
}

func (e *em) cmp(x *ir.Cmp) error {
	if x.T == ir.TFlt {
		c, err := e.floatFlags(x.A, x.B, x.Op)
		if err != nil {
			return err
		}
		return e.store(x.D, c)
	}
	if err := e.into(x64.RAX, x.A); err != nil {
		return err
	}
	if err := e.into(x64.RCX, x.B); err != nil {
		return err
	}
	c, err := condFor(x.Op)
	if err != nil {
		return err
	}
	e.a.Cmp(x64.RAX, x64.RCX)
	return e.setFlag(x.D, c)
}

// floatFlags computes a float comparison with IEEE double semantics, leaving the
// result (0 or 1) in rdx. ucomisd is not used: on this machine that instruction raises an
// illegal-instruction fault as soon as it executes (see the note on x64.Ucomisd). The
// comparison is delegated to @f_order, which returns a bitmask by bit pattern - 1 = less, 2 =
// equal, 4 = greater, 0 = unordered - so all six comparisons become "test a few bits, non-zero
// means true": a < b tests 1; a > b tests 4; a <= b tests 1|2; a >= b tests 2|4; a == b tests
// 2; a != b tests 2 and negates. The unordered case has bitmask 0, so every test fails, which
// is exactly the required "any ordering comparison involving NaN is false", while != takes
// the negating route so NaN != anything stays true.
func (e *em) floatFlags(a, b ir.Val, op string) (int, error) {
	if err := e.intoX(0, a); err != nil {
		return 0, err
	}
	if err := e.intoX(1, b); err != nil {
		return 0, err
	}
	e.a.MovsdToGPR(x64.RCX, 0)
	e.a.MovsdToGPR(x64.RDX, 1)
	e.a.Call(e.l.RtLabel("@f_order"))
	mask := int64(0)
	switch op {
	case "<":
		mask = 1
	case "<=":
		mask = 1 | 2
	case ">":
		mask = 4
	case ">=":
		mask = 2 | 4
	case "==":
		mask = 2
	case "!=":
		mask = 2
	}
	e.a.MovImm(x64.R10, mask)
	e.a.Test(x64.RAX, x64.R10)
	c := x64.NE
	if op == "!=" {
		c = x64.E
	}
	e.flagByte(x64.RDX, c)
	return x64.RDX, nil
}

func (e *em) br(f *ir.Func, x *ir.Br) error {
	c, err := condFor(x.Op)
	if err != nil {
		return err
	}
	if x.T == ir.TFlt {
		if _, err := e.floatFlags(x.A, x.B, x.Op); err != nil {
			return err
		}
		e.a.Test(x64.RDX, x64.RDX)
		c = x64.NE
	} else {
		if err := e.into(x64.RAX, x.A); err != nil {
			return err
		}
		if err := e.into(x64.RCX, x.B); err != nil {
			return err
		}
		e.a.Cmp(x64.RAX, x64.RCX)
	}
	if x.Neg {
		c = c.Inverse()
	}
	e.a.Jcc(c, e.label(f, x.To))
	return nil
}

// setFlag turns "is this flag set" into a clean 0/1 in d. The only correct way is setcc
// followed by movzx to clear the upper bits: xor-zeroing the register first and then setcc is
// wrong, because that xor wipes the very flags setcc is about to read, and every comparison
// result goes wrong.
func (e *em) setFlag(d ir.Val, c x64.Cond) error {
	e.a.Setcc(c, x64.RDX)
	e.a.MovZX8Reg(x64.RDX)
	return e.store(d, x64.RDX)
}

// flagByte is the register version of setFlag: the result stays in reg so it can be ANDed
// or ORed with others afterwards.
func (e *em) flagByte(reg int, c x64.Cond) {
	e.a.Setcc(c, reg)
	e.a.MovZX8Reg(reg)
}

func (e *em) cvt(x *ir.Cvt) error {
	switch {
	case x.To == ir.TFlt:
		// Clear xmm0 first: clearing rax would wipe the integer just loaded, making the conversion always yield 0.0
		e.a.Xorpd(0, 0)
		if err := e.into(x64.RAX, x.S); err != nil {
			return err
		}
		e.a.CvtSI2SD(0, x64.RAX)
		return e.storeX(x.D, 0)
	default:
		if err := e.intoX(0, x.S); err != nil {
			return err
		}
		e.a.CvtTSD2SI(x64.RAX, 0) // truncate toward zero
		return e.store(x.D, x64.RAX)
	}
}

func (e *em) load(x *ir.Load) error {
	if err := e.into(x64.RCX, x.Base); err != nil {
		return err
	}
	sz := x.Size
	if sz == 0 {
		sz = 8
	}
	switch sz {
	case 1:
		e.a.MovZX8(x64.RAX, x64.RCX, int32(x.Off))
	case 4:
		e.a.MovZX32(x64.RAX, x64.RCX, int32(x.Off))
	default:
		if x.T == ir.TFlt {
			e.a.MovsdLoad(0, x64.RCX, int32(x.Off))
			return e.storeX(x.D, 0)
		}
		e.a.MovLoad(x64.RAX, x64.RCX, int32(x.Off))
	}
	return e.store(x.D, x64.RAX)
}

func (e *em) store_(x *ir.Store) error {
	if err := e.into(x64.RCX, x.Base); err != nil {
		return err
	}
	if x.T == ir.TFlt && x.Size == 0 {
		if err := e.intoX(0, x.S); err != nil {
			return err
		}
		e.a.MovsdStore(x64.RCX, int32(x.Off), 0)
		return nil
	}
	if err := e.into(x64.RAX, x.S); err != nil {
		return err
	}
	switch x.Size {
	case 1:
		e.a.MovStore8(x64.RCX, int32(x.Off), x64.RAX)
	case 4:
		e.a.MovStore32(x64.RCX, int32(x.Off), x64.RAX)
	default:
		e.a.MovStore(x64.RCX, int32(x.Off), x64.RAX)
	}
	return nil
}

func (e *em) call(x *ir.Call) error {
	target, err := e.callee(x.Fn)
	if err != nil {
		return err
	}
	for i, a := range x.Args {
		t := ir.TInt
		if i < len(x.FT) {
			t = x.FT[i]
		}
		if i < 4 {
			if t == ir.TFlt {
				if err := e.intoX(i, a); err != nil {
					return err
				}
				continue
			}
			if err := e.into(intArgs[i], a); err != nil {
				return err
			}
			continue
		}
		if err := e.into(x64.RAX, a); err != nil {
			return err
		}
		e.a.MovStore(x64.RBP, outArgOff(e.slots, e.maxOut, i+1), x64.RAX)
	}
	e.a.Call(target)
	if x.Site != nil {
		// The 0th cell of this trace row holds the first byte after the call instruction - the
		// return address the callee will land on. `e.trace` follows the same order as countTrace
		// in BuildData (function order in Prog.Funcs, instruction order within a function), so
		// the Nth call counted here is the Nth row in the table.
		e.d.pokeTraceCode(e.trace, int64(e.a.PC()))
		e.trace++
	}
	if !x.HasD {
		return nil
	}
	if x.D == nil {
		return nil
	}
	if x.RT == ir.TFlt {
		return e.storeX(x.D, 0)
	}
	return e.store(x.D, x64.RAX)
}

// callValue is a call through a function value: the address goes into r11 first, the
// arguments follow the same placement call uses, and the last word is call r11. The address is
// taken first because a fifth and later argument travels through rax, while r11 is a scratch
// register the caller owns under this machine's calling convention.
func (e *em) callValue(x *ir.CallValue) error {
	if err := e.into(x64.R11, x.Target); err != nil {
		return err
	}
	for i, a := range x.Args {
		t := ir.TInt
		if i < len(x.FT) {
			t = x.FT[i]
		}
		if i < 4 {
			if t == ir.TFlt {
				if err := e.intoX(i, a); err != nil {
					return err
				}
				continue
			}
			if err := e.into(intArgs[i], a); err != nil {
				return err
			}
			continue
		}
		if err := e.into(x64.RAX, a); err != nil {
			return err
		}
		e.a.MovStore(x64.RBP, outArgOff(e.slots, e.maxOut, i+1), x64.RAX)
	}
	e.a.CallReg(x64.R11)
	if !x.HasD || x.D == nil {
		return nil
	}
	if x.RT == ir.TFlt {
		return e.storeX(x.D, 0)
	}
	return e.store(x.D, x64.RAX)
}

// callee resolves a function name to its x64 label: @-prefixed names are runtime routines,
// everything else is a user function.
func (e *em) callee(name string) (x64.Label, error) {
	if strings.HasPrefix(name, "@") {
		return e.l.RtLabel(name), nil
	}
	if l, ok := e.fn[name]; ok {
		return l, nil
	}
	return 0, fmt.Errorf("function %s not found", name)
}

// into moves a value into the general-purpose register reg.
func (e *em) into(reg int, v ir.Val) error {
	switch x := v.(type) {
	case ir.K:
		e.a.MovImm(reg, int64(x))
	case ir.L:
		e.a.MovLoad(reg, x64.RBP, slotOff(int(x)))
	case ir.G:
		e.l.LoadGlobal(reg, e.d.Global[x])
	case ir.S:
		e.l.LeaData(reg, e.d.String[x])
	case ir.Fn: // a function name read as a value: the destination receives its own entry address
		l, err := e.callee(string(x))
		if err != nil {
			return err
		}
		e.a.LeaLabel(reg, l)
	case ir.D: // a type descriptor: the runtime receives the descriptor's own address
		e.l.LeaData(reg, e.d.Desc[x])
	case ir.KF:
		e.a.MovImm(reg, int64(x))
	default:
		return fmt.Errorf("unrecognized operand type %T", v)
	}
	return nil
}

// intoX moves a float into an xmm register.
func (e *em) intoX(reg int, v ir.Val) error {
	switch x := v.(type) {
	case ir.KF:
		e.a.MovImm(x64.RAX, int64(x))
		e.a.MovsdFromGPR(reg, x64.RAX)
	case ir.L:
		e.a.MovsdLoad(reg, x64.RBP, slotOff(int(x)))
	case ir.G:
		e.l.LoadGlobal(x64.RAX, e.d.Global[x])
		e.a.MovsdFromGPR(reg, x64.RAX)
	default:
		return fmt.Errorf("float source must be a constant, frame slot, or static slot, got %T", v)
	}
	return nil
}

func (e *em) store(d ir.Val, reg int) error {
	switch x := d.(type) {
	case ir.L:
		e.a.MovStore(x64.RBP, slotOff(int(x)), reg)
	case ir.G:
		e.l.StoreGlobal(e.d.Global[x], reg)
	default:
		return fmt.Errorf("store destination must be a frame slot or static slot, got %T", d)
	}
	return nil
}

// store2 writes two registers into two frame slots at once - only the first step of a
// catch block needs that.
func (e *em) store2(d ir.Val, reg int, e2 ir.Val, reg2 int) error {
	if err := e.store(d, reg); err != nil {
		return err
	}
	return e.store(e2, reg2)
}

func (e *em) storeX(d ir.Val, reg int) error {
	switch x := d.(type) {
	case ir.L:
		e.a.MovsdStore(x64.RBP, slotOff(int(x)), reg)
	case ir.G:
		e.a.MovsdToGPR(x64.RAX, reg)
		e.l.StoreGlobal(e.d.Global[x], x64.RAX)
	default:
		return fmt.Errorf("float store destination must be a frame slot or static slot, got %T", d)
	}
	return nil
}
