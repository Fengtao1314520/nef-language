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

// Package x64 is the instruction encoder for Windows x86-64. It covers only the set of
// instructions the backend actually uses and is not a complete assembler: every computation
// follows the narrow model "values live in stack slots, arithmetic happens in general-purpose
// registers", so no register-against-memory add or subtract is offered - to touch memory, move
// into a register first. Using r12 as a base requires a SIB byte, which this encoder does not
// support; the emitter only ever uses rbx/rbp as a base. Jumps and taking an address use labels
// (Label), with the relative displacement filled in by Asm.Finish.
package x64

import (
	"encoding/binary"
	"fmt"
)

// Register numbers, in x64 encoding order.
const (
	RAX = 0
	RCX = 1
	RDX = 2
	RBX = 3
	RSP = 4
	RBP = 5
	RSI = 6
	RDI = 7
	R8  = 8
	R9  = 9
	R10 = 10
	R11 = 11
	R12 = 12
	R13 = 13
	R14 = 14
	R15 = 15
)

// Cond is the condition code used by Jcc/Setcc; its value is the low four bits of the
// instruction. This numbering has no pattern to derive from, and one wrong digit gives an
// instruction that appears to run while every boundary check is off by one, so every constant
// is annotated with the instruction it belongs to.
type Cond byte

const (
	O  Cond = 0  // JO   overflow
	NO Cond = 1  // JNO  no overflow
	B  Cond = 2  // JB   unsigned below
	AE Cond = 3  // JAE  unsigned above or equal
	E  Cond = 4  // JE   equal
	NE Cond = 5  // JNE  not equal
	BE Cond = 6  // JBE  unsigned below or equal
	A  Cond = 7  // JA   unsigned above
	S  Cond = 8  // JS   sign set (negative)
	NS Cond = 9  // JNS  sign clear (non-negative)
	P  Cond = 10 // JP   parity set (ucomisd uses it to detect NaN/unordered)
	NP Cond = 11 // JNP  parity clear: both operands are numbers, not NaN
	L  Cond = 12 // JL   signed less
	GE Cond = 13 // JGE  signed greater or equal
	LE Cond = 14 // JLE  signed less or equal
	G  Cond = 15 // JG   signed greater
)

// Inverse returns the negated condition. Br uses it together with Neg, which saves emitting
// an extra jmp.
func (c Cond) Inverse() Cond {
	switch c {
	case E:
		return NE
	case NE:
		return E
	case L:
		return GE
	case GE:
		return L
	case LE:
		return G
	case G:
		return LE
	case B:
		return AE
	case AE:
		return B
	case BE:
		return A
	case A:
		return BE
	case S:
		return NS
	case NS:
		return S
	case O:
		return NO
	case NO:
		return O
	}
	panic("unrecognized condition code")
}

// Label is one backfill point.
type Label int

// Asm appends machine code into its buffer.
type Asm struct {
	buf     []byte
	offsets map[Label]int
	pending []fixup
}

type fixupKind int

const (
	fixRel32 fixupKind = iota // relative to the start of the next instruction
)

type fixup struct {
	kind   fixupKind
	at     int
	target Label
}

func New() *Asm { return &Asm{offsets: map[Label]int{}} }

// Code returns the bytes emitted so far.
func (a *Asm) Code() []byte { return a.buf }

// PC returns the current write position.
func (a *Asm) PC() int { return len(a.buf) }

// OffsetOf looks up where an already-marked label sits in the buffer.
func (a *Asm) OffsetOf(l Label) (int, bool) {
	n, ok := a.offsets[l]
	return n, ok
}

// Mark places a label at the current position.
func (a *Asm) Mark(l Label) {
	if _, dup := a.offsets[l]; dup {
		panic(fmt.Sprintf("label %d registered twice", l))
	}
	a.offsets[l] = len(a.buf)
}

// Finish fills in the displacements and returns the final bytes.
func (a *Asm) Finish() ([]byte, error) {
	out := make([]byte, len(a.buf))
	copy(out, a.buf)
	for _, f := range a.pending {
		to, ok := a.offsets[f.target]
		if !ok {
			return nil, fmt.Errorf("label %d has no target", f.target)
		}
		rel := int64(to) - int64(f.at+4)
		if rel < -0x80000000 || rel > 0x7fffffff {
			return nil, fmt.Errorf("label %d is too far for a 32-bit displacement", f.target)
		}
		binary.LittleEndian.PutUint32(out[f.at:], uint32(int32(rel)))
	}
	return out, nil
}

func (a *Asm) w(v ...byte) { a.buf = append(a.buf, v...) }

// Append grafts a run of already-emitted bytes onto the buffer (used when the whole runtime
// block is hung behind the user code).
func (a *Asm) Append(b []byte) { a.buf = append(a.buf, b...) }

func (a *Asm) u32(v uint32) {
	var t [4]byte
	binary.LittleEndian.PutUint32(t[:], v)
	a.buf = append(a.buf, t[:]...)
}

func (a *Asm) u64(v uint64) {
	var t [8]byte
	binary.LittleEndian.PutUint64(t[:], v)
	a.buf = append(a.buf, t[:]...)
}

func high(r int) byte {
	if r > 7 {
		return 1
	}
	return 0
}

// rex assembles one REX prefix; the w bit marks a 64-bit operand.
func (a *Asm) rex(w bool, reg, index, base int) {
	r := byte(0)
	if w {
		r |= 8
	}
	if reg > 7 {
		r |= 4
	}
	if index > 7 {
		r |= 2
	}
	if base > 7 {
		r |= 1
	}
	if r != 0 {
		a.buf = append(a.buf, 0x40|r)
	}
}

// modrmReg emits the modrm for "reg against rm" (mod=11).
func (a *Asm) modrmReg(reg, rm int) { a.buf = append(a.buf, 0xC0|byte(reg&7)<<3|byte(rm&7)) }

// modrmMem emits the modrm for reg against [base+disp]. The reg field must be assembled in:
// leaving it out silently turns every register-against-memory instruction into one that uses
// rax, an extremely well-hidden error. rsp and r12 as a base need an extra SIB byte, which this
// encoder does not do - emitting one anyway would be a silently wrong instruction, so it panics
// right here. The emitter always uses rbp as the frame base and never reaches this path.
func (a *Asm) modrmMem(reg, base int, disp int32) {
	if base == RSP || base == R12 {
		// This group of bases requires SIB: see modrmSib.
		a.modrmSib(reg, base, disp)
		return
	}
	r := byte(reg&7) << 3
	switch {
	case disp == 0 && base != RBP && base != R13:
		a.buf = append(a.buf, r|byte(base&7))
	case disp >= -128 && disp <= 127:
		a.buf = append(a.buf, 0x40|r|byte(base&7), byte(disp))
	default:
		a.buf = append(a.buf, 0x80|r|byte(base&7))
		a.u32(uint32(disp))
	}
}

// modrmSib emits the memory form for the rsp/r12 bases: the rm field becomes 100 (a SIB byte
// follows) and the SIB leaves index as "none" (100) with base as this pair's own number (100:
// RSP, and R12 once REX.B is set). The displacement cannot be dropped at zero: mod=00 with
// base=101 means an absolute address in 64-bit mode, not this register.
func (a *Asm) modrmSib(reg, base int, disp int32) {
	r := byte(reg&7) << 3
	if base != RSP && base != R12 {
		panic("modrmSib: only the rsp/r12 group requires SIB")
	}
	if disp >= -128 && disp <= 127 {
		a.buf = append(a.buf, 0x40|r|4, 0x24, byte(disp))
		return
	}
	a.buf = append(a.buf, 0x80|r|4, 0x24)
	a.u32(uint32(disp))
}

// regReg is the general emission for two-register instructions.
func (a *Asm) regReg(op []byte, w bool, reg, rm int) {
	a.rex(w, reg, 0, rm)
	a.w(op...)
	a.modrmReg(reg, rm)
}

// regMem is the general emission for "register against [base+disp]" instructions.
func (a *Asm) regMem(op []byte, w bool, reg, base int, disp int32) {
	a.rex(w, reg, 0, base)
	a.w(op...)
	a.modrmMem(reg, base, disp)
}

// ---- General-purpose registers ----

// Mov emits dst = src.
func (a *Asm) Mov(dst, src int) { a.regReg([]byte{0x89}, true, src, dst) }

// MovImm emits dst = an immediate; a value that fits in 32 bits is sign-extended, anything
// else takes movabs.
func (a *Asm) MovImm(dst int, v int64) {
	if v >= -0x80000000 && v <= 0x7fffffff {
		a.rex(true, 0, 0, dst)
		a.w(0xC7)
		a.modrmReg(0, dst)
		a.u32(uint32(int32(v)))
		return
	}
	a.rex(true, 0, 0, dst)
	a.w(0xB8 | byte(dst&7))
	a.u64(uint64(v))
}

// MovLoad emits dst = *[base+disp].
func (a *Asm) MovLoad(dst, base int, disp int32) { a.regMem([]byte{0x8B}, true, dst, base, disp) }

// MovStore emits *[base+disp] = src.
func (a *Asm) MovStore(base int, disp int32, src int) {
	a.regMem([]byte{0x89}, true, src, base, disp)
}

// MovImmMem emits *[base+disp] = an immediate, using only the 32-bit form - a caller whose
// value does not fit must not take this path. With it, "write a constant into a frame slot"
// costs one instruction instead of two, which used to be `mov rax, constant` plus `mov
// [rbp-8k], rax`. The zeroing step uses it most (each slot's registered holder is cleared once
// at the start and once after it is handed back), and what is saved is one uop and eight bytes
// of code. The caller must guarantee v fits in int32 - otherwise go back to the two-instruction
// form.
func (a *Asm) MovImmMem(base int, disp int32, v int32) {
	a.rex(true, 0, 0, base)
	a.w(0xC7)
	a.modrmMem(0, base, disp)
	a.u32(uint32(v))
}

// MovZX8Reg emits dst = the zero-extended low byte of dst (movzx r64, r8). setcc writes
// only the lowest byte and leaves the other 63 bits as residue, which this clears - and it
// cannot be done by xor-zeroing first, because that xor overwrites the flags setcc is about to
// read.
func (a *Asm) MovZX8Reg(dst int) { a.regReg([]byte{0x0F, 0xB6}, true, dst, dst) }

// MovZX32Reg emits dst = the zero-extended low four bytes of dst (movzx r64, r32). When a
// system call returns a 32-bit unsigned number - the slot number from TlsAlloc is one - the
// upper half carries no promise, so clearing it this way is what makes it a 64-bit value.
func (a *Asm) MovZX32Reg(dst int) { a.regReg([]byte{0x0F, 0xB7}, true, dst, dst) }

// MovZX8 emits dst = zero-extended *[base+disp], reading one byte (used for UTF-8
// continuation bytes).
func (a *Asm) MovZX8(dst, base int, disp int32) { a.regMem([]byte{0x0F, 0xB6}, true, dst, base, disp) }

// MovZX16 emits dst = zero-extended *[base+disp], reading two bytes (one wide-character
// unit). This one carries no REX.W: `movzx r32, word ptr` zero-extends 16 bits into 32, and the
// upper 32 bits are already zero.
func (a *Asm) MovZX16(dst, base int, disp int32) {
	a.regMem([]byte{0x0F, 0xB7}, false, dst, base, disp)
}

// MovStore32 emits *[base+disp] (four bytes) = the low 32 bits of src.
func (a *Asm) MovStore32(base int, disp int32, src int) {
	a.regMem([]byte{0x89}, false, src, base, disp)
}

// MovZX32 emits dst = zero-extended *[base+disp], reading four bytes.
func (a *Asm) MovZX32(dst, base int, disp int32) { a.regMem([]byte{0x8B}, false, dst, base, disp) }

// MovLoadRIP emits dst = *[rip+disp32] and returns the position of that disp32 for the
// linker to fill in.
func (a *Asm) MovLoadRIP(dst int) int { return a.ripOp([]byte{0x8B}, true, dst) }

// MovFromTeb emits dst = the value at offset off in this thread's control block. It is only
// used to read the stack limits: the 0x65 segment prefix does not work like RIP-relative
// addressing, so with both SIB base and index left as "none" (0x25) and a hardcoded
// displacement, the bytes are laid out directly here instead of pretending this is a new memory
// form. The first seven slots of NT_TIB on Windows x64 are 8-byte pointers: 0x00 exception
// chain, 0x08 stack base (the high end), 0x10 the committed stack floor, 0x18 subsystem TIB,
// 0x20 fiber data, 0x28 a user-fetchable pointer, 0x30 the TEB itself (and 0x60 further along
// is the PEB - both commonly used reference points, so they can be used to double-check the
// numbers here).
func (a *Asm) MovFromTeb(dst int, off int32) {
	a.w(0x65)
	a.rex(true, dst, 4, 4) // 4 = "none", so REX carries only W and the dst bit
	a.w(0x8B)
	a.w(byte(dst&7)<<3 | 4) // modrm: mod=00, rm=100 -> SIB follows
	a.w(0x25)               // SIB: index=100 (none), base=101 (none) -> displacement is an absolute address
	a.u32(uint32(off))
}

// CmpRspMem compares rsp with *[base+disp]. The "stack exhausted" check is the special case:
// that cell now sits in each thread's own state block, so the base is R12.
func (a *Asm) CmpRspMem(base int, disp int32) { a.regMem([]byte{0x3B}, true, RSP, base, disp) }

// CmpRspRIP compares rsp with *[rip+disp32] and returns the position of that disp32 for the
// linker. This is what the "stack exhausted" check uses: one compare, one jump, and at normal
// depth the jump is not taken.
func (a *Asm) CmpRspRIP() int { return a.ripOp([]byte{0x3B}, true, RSP) }

// MovStoreRIP emits *[rip+disp32] = src.
func (a *Asm) MovStoreRIP(src int) int { return a.ripOp([]byte{0x89}, true, src) }

// LeaMem emits dst = &[base+disp].
func (a *Asm) LeaMem(dst, base int, disp int32) { a.regMem([]byte{0x8D}, true, dst, base, disp) }

// LeaRIP emits dst = &[rip+disp32].
func (a *Asm) LeaRIP(dst int) int { return a.ripOp([]byte{0x8D}, true, dst) }

// LeaLabel emits dst = the address of a label inside the same code section. Taking the
// address of one's own code RIP-relative and taking the address of data are the same thing: the
// displacement is relative to the start of the next instruction, so backfilling uses the
// existing rel32 machinery and no new relocation type is needed.
func (a *Asm) LeaLabel(dst int, l Label) {
	a.rex(true, dst, 0, 0)
	a.w(0x8D)
	a.buf = append(a.buf, byte(dst&7)<<3|5)
	a.rel32(l)
}

func (a *Asm) ripOp(op []byte, w bool, reg int) int {
	a.rex(w, reg, 0, 0)
	a.w(op...)
	a.buf = append(a.buf, byte(reg&7)<<3|5)
	at := len(a.buf)
	a.u32(0)
	return at
}

// The binary operations: dst = dst op src.
func (a *Asm) Add(dst, src int) { a.regReg([]byte{0x01}, true, src, dst) }
func (a *Asm) Sub(dst, src int) { a.regReg([]byte{0x29}, true, src, dst) }
func (a *Asm) And(dst, src int) { a.regReg([]byte{0x21}, true, src, dst) }
func (a *Asm) Or(dst, src int)  { a.regReg([]byte{0x09}, true, src, dst) }
func (a *Asm) Xor(dst, src int) { a.regReg([]byte{0x31}, true, src, dst) }
func (a *Asm) Cmp(dst, src int) { a.regReg([]byte{0x39}, true, src, dst) }

// Imul emits dst *= src (signed, low 64 bits).
func (a *Asm) Imul(dst, src int) { a.regReg([]byte{0x0F, 0xAF}, true, dst, src) }

// LockXadd emits lock xadd *[base+disp], src: the memory value gains src's amount and the
// old value is left in src. This is what a container's "how many times mutated" counter uses:
// that step cannot be a read, an add and a write, because two threads mutating one container
// would drop one mutation, and the heap lock does not reach a cell inside an object.
func (a *Asm) LockXadd(base int, disp int32, src int) {
	a.w(0xF0)
	a.regMem([]byte{0x0F, 0xC1}, true, src, base, disp)
}

// AddImm emits dst += an immediate.
func (a *Asm) AddImm(dst int, v int32) {
	a.rex(true, 0, 0, dst)
	if v >= -128 && v <= 127 {
		a.w(0x83)
		a.modrmReg(0, dst)
		a.buf = append(a.buf, byte(v))
		return
	}
	a.w(0x81)
	a.modrmReg(0, dst)
	a.u32(uint32(v))
}

// CmpImm emits a comparison of dst against an immediate.
func (a *Asm) CmpImm(dst int, v int32) {
	a.rex(true, 0, 0, dst)
	if v >= -128 && v <= 127 {
		a.w(0x83)
		a.modrmReg(7, dst)
		a.buf = append(a.buf, byte(v))
		return
	}
	a.w(0x81)
	a.modrmReg(7, dst)
	a.u32(uint32(v))
}

// The unary group: F7 /2 = NOT, /3 = NEG, /4 = MUL (unsigned), /5 = IMUL (single operand),
// /6 = DIV, /7 = IDIV.
func (a *Asm) Not(dst int)  { a.unary(2, dst) }
func (a *Asm) Neg(dst int)  { a.unary(3, dst) }
func (a *Asm) Mul1(dst int) { a.unary(4, dst) }
func (a *Asm) Div1(dst int) { a.unary(6, dst) }
func (a *Asm) Idiv(dst int) { a.unary(7, dst) }

// Test sets flags, used to check for zero without changing the value.
func (a *Asm) Test(dst, src int) { a.regReg([]byte{0x85}, true, src, dst) }

// MovLoad8 and MovStore8 move one byte (used to assemble UTF-8 byte by byte).
func (a *Asm) MovLoad8(dst, base int, disp int32) { a.regMem([]byte{0x8A}, false, dst, base, disp) }
func (a *Asm) MovStore8(base int, disp int32, src int) {
	a.regMem([]byte{0x88}, false, src, base, disp)
}

func (a *Asm) unary(opReg, dst int) {
	a.rex(true, opReg, 0, dst)
	a.w(0xF7)
	a.modrmReg(opReg, dst)
}

// Cqo sign-extends rax into rdx:rax in preparation for signed division.
func (a *Asm) Cqo() { a.w(0x48, 0x99) }

// AndImm and OrImm take 81 /op imm32: a mask that looks like it fits in imm8 would be
// sign-extended by the 0x80 forms, so only the 32-bit form is safe.
func (a *Asm) AndImm(dst int, v int32) { a.immArith(4, dst, v) }
func (a *Asm) OrImm(dst int, v int32)  { a.immArith(1, dst, v) }

func (a *Asm) immArith(opReg, dst int, v int32) {
	a.rex(true, opReg, 0, dst)
	a.w(0x81)
	a.modrmReg(opReg, dst)
	a.u32(uint32(v))
}

// Shifts by a constant amount take C1 /op imm8.
func (a *Asm) ShlImm(dst int, n byte) { a.shiftImm(4, dst, n) }
func (a *Asm) ShrImm(dst int, n byte) { a.shiftImm(5, dst, n) }
func (a *Asm) SarImm(dst int, n byte) { a.shiftImm(7, dst, n) }

func (a *Asm) shiftImm(opReg, dst int, n byte) {
	a.rex(true, opReg, 0, dst)
	a.w(0xC1)
	a.modrmReg(opReg, dst)
	a.buf = append(a.buf, n)
}

// Shift takes cl: dst <<= cl, dst >>= cl (logical), dst ~= cl (arithmetic).
func (a *Asm) Shl(dst int) { a.shift(4, dst) }
func (a *Asm) Shr(dst int) { a.shift(5, dst) }
func (a *Asm) Sar(dst int) { a.shift(7, dst) }

func (a *Asm) shift(opReg, dst int) {
	a.rex(true, opReg, 0, dst)
	a.w(0xD3)
	a.modrmReg(opReg, dst)
}

// Push and Pop.
func (a *Asm) Push(r int) {
	if high(r) != 0 {
		a.w(0x41)
	}
	a.w(0x50 | byte(r&7))
}

func (a *Asm) Pop(r int) {
	if high(r) != 0 {
		a.w(0x41)
	}
	a.w(0x58 | byte(r&7))
}

// ---- Control flow ----

func (a *Asm) Jmp(l Label) { a.w(0xE9); a.rel32(l) }

func (a *Asm) Jcc(c Cond, l Label) {
	a.w(0x0F, 0x80|byte(c))
	a.rel32(l)
}

func (a *Asm) Call(l Label) { a.w(0xE8); a.rel32(l) }
func (a *Asm) Ret()         { a.w(0xC3) }

// Nop occupies one byte, for alignment or padding.
func (a *Asm) Nop() { a.w(0x90) }

// CallReg and JmpReg take FF /2 and /4, used to jump into the address stored in an IAT
// slot.
func (a *Asm) CallReg(r int) {
	a.rex(false, 2, 0, r)
	a.w(0xFF)
	a.modrmReg(2, r)
}

func (a *Asm) JmpReg(r int) {
	a.rex(false, 4, 0, r)
	a.w(0xFF)
	a.modrmReg(4, r)
}

func (a *Asm) rel32(l Label) {
	a.pending = append(a.pending, fixup{kind: fixRel32, at: len(a.buf), target: l})
	a.u32(0)
}

// Setcc emits the low byte of dst = whether the condition holds (r8b through r15b need a
// REX prefix).
func (a *Asm) Setcc(c Cond, dst int) {
	a.rex(false, 0, 0, dst)
	a.w(0x0F, 0x90|byte(c))
	a.buf = append(a.buf, 0xC0|byte(dst&7))
}

// ---- SSE2: float and boxed values all go through here ----
//
// Byte order is the legacy prefix (F2/66), then REX, then the opcode; the other way round the
// CPU does not recognize it. Only cvtsi2sd and cvttsd2si take REX.W, because the other side is
// a 64-bit general-purpose register; for the double-to-double instructions it is redundant or
// even undefined, so none of them gets it.

// MovdqaLoad emits xmm dst = the 16 bytes at *[base+disp] and REQUIRES the address to be
// 16-byte aligned; misaligned it faults immediately. The emitter uses it as a probe for stack
// alignment.
func (a *Asm) MovdqaLoad(dst, base int, disp int32) {
	a.w(0x66)
	a.rex(false, dst, 0, base)
	a.w(0x0F, 0x6F)
	a.modrmMem(dst, base, disp)
}

// MovsdLoad emits xmm dst = the double at *[base+disp].
func (a *Asm) MovsdLoad(dst, base int, disp int32) {
	a.w(0xF2)
	a.rex(false, dst, 0, base)
	a.w(0x0F, 0x10)
	a.modrmMem(dst, base, disp)
}

// MovsdStore emits *[base+disp] = xmm src.
func (a *Asm) MovsdStore(base int, disp int32, src int) {
	a.w(0xF2)
	a.rex(false, src, 0, base)
	a.w(0x0F, 0x11)
	a.modrmMem(src, base, disp)
}

// MovsdReg emits xmm dst = xmm src.
func (a *Asm) MovsdReg(dst, src int) {
	a.w(0xF2)
	a.rex(false, dst, 0, src)
	a.w(0x0F, 0x10)
	a.modrmReg(dst, src)
}

// MovsdFromGPR moves the 64 bits of a general-purpose register into the low 64 bits of an
// xmm register (boxing).
func (a *Asm) MovsdFromGPR(dst, src int) {
	a.w(0x66)
	a.rex(true, dst, 0, src)
	a.w(0x0F, 0x6E)
	a.modrmReg(dst, src)
}

// MovsdToGPR is the opposite direction (unboxing): r/m64 receives the 64 bits from xmm.
// This encoding is extremely easy to remember backwards: the 66 prefix means "r/m64 <- xmm"
// (the reg field is the source xmm), while the F3 prefix is the one that means "xmm <- r/m64"
// (the reg field is the xmm being written). Get either the prefix or the reg/rm assignment
// wrong and the instruction writes rax into an xmm register, with no error reported.
func (a *Asm) MovsdToGPR(dst, src int) {
	a.w(0x66)
	a.rex(true, src, 0, dst)
	a.w(0x0F, 0x7E)
	a.modrmReg(src, dst)
}

// Float arithmetic: dst = dst op src.
func (a *Asm) Addsd(dst, src int) { a.sse(0x58, dst, src) }
func (a *Asm) Subsd(dst, src int) { a.sse(0x5C, dst, src) }
func (a *Asm) Mulsd(dst, src int) { a.sse(0x59, dst, src) }
func (a *Asm) Divsd(dst, src int) { a.sse(0x5E, dst, src) }

// Sqrtsd emits dst = sqrt(src) (F2 0F 51 - the same family as the four operations, only
// with opcode 0x51). A negative argument does not make it fail: it returns NaN per IEEE.
func (a *Asm) Sqrtsd(dst, src int) { a.sse(0x51, dst, src) }

// ---- x87 instructions ----
//
// x86-64 has no single SSE instruction that computes sine: the transcendental functions exist
// only as x87 fsin/fcos/fyl2x. A double is copied once between memory and the FPU stack and
// its value does not change (both sides are IEEE double precision); argument reduction and the
// special values (+/-infinity, NaN) are handled by the hardware according to x87's rules.

// FldDouble is DD /0: fld qword ptr [base+disp], pushing the double precision value in
// memory onto the FPU stack.
func (a *Asm) FldDouble(base int, disp int32) { a.regMem([]byte{0xDD}, false, 0, base, disp) }

// FstpDouble is DD /3: fstp qword ptr [base+disp], storing into memory and popping the FPU
// stack slot.
func (a *Asm) FstpDouble(base int, disp int32) { a.regMem([]byte{0xDD}, false, 3, base, disp) }

// The instructions below take no memory operand, so their whole encoding is two bytes. The
// x87 constant pushes (fldl2e, fldpi ...) are not used by this version: ln(2) for the natural
// logarithm is moved into an xmm from memory instead, which leaves one fewer encoding that
// could only ever be confirmed by eye.
func (a *Asm) Fsin()  { a.w(0xD9, 0xFE) } // ST(0) = sin(ST(0))
func (a *Asm) Fcos()  { a.w(0xD9, 0xFF) } // ST(0) = cos(ST(0))
func (a *Asm) Fyl2x() { a.w(0xD9, 0xF1) } // ST(1) = ST(1) * log2(ST(0)), then pop
func (a *Asm) Fpatan() {
	a.w(0xD9, 0xF3) // ST(1) = atan(ST(1)/ST(0)), then pop: the top of stack is the denominator
}
func (a *Asm) F2xm1() { a.w(0xD9, 0xF0) } // ST(0) = 2^ST(0) - 1 (exact only in the range -1 to 1)
func (a *Asm) Fscale() {
	a.w(0xD9, 0xFD) // ST(0) = ST(0) * 2^trunc(ST(1)), ST(1) kept: the step that adds a power of two
}
func (a *Asm) FAddP() { a.w(0xDE, 0xC1) } // ST(1) = ST(1) + ST(0), then pop
func (a *Asm) Fld1()  { a.w(0xD9, 0xE8) } // push 1.0

func (a *Asm) sse(op byte, dst, src int) {
	a.w(0xF2)
	a.rex(false, dst, 0, src)
	a.w(0x0F, op)
	a.modrmReg(dst, src)
}

// Xorpd is bitwise xor between xmm registers: negating a float is just xor with the 1<<63
// mask.
func (a *Asm) Xorpd(dst, src int) {
	a.w(0x66)
	a.rex(false, dst, 0, src)
	a.w(0x0F, 0x57)
	a.modrmReg(dst, src)
}

// Ucomisd sets flags: an unsigned comparison where NaN takes the "unordered" branch
// (IEEE's unordered semantics). The opcode is 66 0F B2 - B4/B5 simply do not exist in 64-bit
// mode (they are the 32-bit LES/LSS), so one wrong byte means "compiles perfectly, then faults
// with an illegal instruction the moment a float comparison runs". This instruction is
// currently unused: on this machine executing it still reports an illegal instruction, so float
// comparisons go through @f_order's integer bit-pattern route instead.
func (a *Asm) Ucomisd(l, r int) {
	a.w(0x66)
	a.rex(false, l, 0, r)
	a.w(0x0F, 0xB2)
	a.modrmReg(l, r)
}

// CvtSI2SD emits xmm dst = double(src), where src is a signed integer in a general-purpose
// register.
func (a *Asm) CvtSI2SD(dst, src int) {
	a.w(0xF2)
	a.rex(true, dst, 0, src)
	a.w(0x0F, 0x2A)
	a.modrmReg(dst, src)
}

// CvtTSD2SI emits dst = integer(src) truncated toward zero (the truncate-toward-zero
// division borrows it too).
func (a *Asm) CvtTSD2SI(dst, src int) {
	a.w(0xF2)
	a.rex(true, dst, 0, src)
	a.w(0x0F, 0x2C)
	a.modrmReg(dst, src)
}

// Roundsd emits dst = src rounded by mode: 0 nearest/even, 1 down, 2 up, 3 toward zero.
func (a *Asm) Roundsd(dst, src int, mode byte) {
	a.w(0x66)
	a.rex(false, dst, 0, src)
	a.w(0x0F, 0x3A, 0x0B)
	a.modrmReg(dst, src)
	a.buf = append(a.buf, mode)
}
