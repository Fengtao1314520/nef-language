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

//
// The Nef Output Exception (see the LICENSE-EXCEPTION file at the repository
// root) applies to this file: code you write and the binaries you compile with
// it are not subject to the Apache License, and you have no obligation to
// open-source them.

// text.go holds the runtime routines on text: take a slice, split on a separator into
// a list, read text as a number. A text object follows the memory layout: the slot at offset 0
// after the handle is the byte count, offset 8 is the code point count, offset 16 is the
// atomic reference count (heap strings only; static literals keep the slot at zero and are
// recognised by their zero-size allocation header), and only then come the UTF-8 bytes.
// Cutting and splitting work on bytes, and code points are counted once before
// handing the result back - one rule decides them: anything that is not a continuation byte
// (`(b & 0xC0) != 0x80`) starts a code point.
package runtime

import "neflang.org/nf/internal/x64"

// The built-in error codes involving text and text's runtime type tag (the numbering rule
// exists in one place, on the lowering side). Codes are always 10000 and up; 0-9999 are left
// for the program.
const (
	codeNotNum  = 10012
	codeRange   = CodeRange
	codeNullRef = CodeNullRef
	tagString   = 6
	// tagStringRC is the tag passed to @alloc by real string producers. It is distinct
	// from tagString because tagString doubles as the "compare by text content" mode
	// of a list whose object header is allocated with that same tag (see @list_new);
	// @alloc turns only tagStringRC blocks into RefTag/Counted strings.
	tagStringRC = 0x73747263
	// TagStringRC is the lowering side's name for the same tag.
	TagStringRC = tagStringRC
	// strHead is the fixed prefix of a string object: byte count 8, code-point count 8,
	// and the 64-bit atomic reference count used by @str_retain/@free (offset 16).
	// The UTF-8 payload starts at this offset; a heap string must allocate at least
	// strHead bytes of data area so the RC slot is writable.
	strHead = 24
	rcOff   = 16 // handle-relative offset of the atomic reference count
	// StrHead is exported so the lowering/codegen sides can lay out string objects
	// (notably the JSON text body and the static literal headers) with the same prefix.
	StrHead  = strHead
	leadMask = 0xC0
	contByte = 0x80
)

// @str_cmp (rcx = text a, rdx = text b): returns rax = -1/0/1, compared byte by byte.
// UTF-8's byte order is code point order, so no decoding is needed before comparing - one of
// the advantages of choosing UTF-8. When the lengths differ and the shorter is a prefix of the
// longer, the shorter is smaller. Comparing a null handle for order dereferences it and
// takes code 10092 on the spot; comparing a null handle for equality is a different path,
// handled by lowering comparing handles directly, which never reaches here.
func strCmp(b *rt) {
	const (
		xLA = 0
		xLB = 1
		xN  = 2
	)
	a := b.a
	b.prologue()
	less := b.label()
	greater := b.label()
	die92 := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, die92)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, die92)
	a.MovLoad(x64.R9, x64.RCX, 0)
	a.MovLoad(x64.R8, x64.RDX, 0)
	a.Mov(x64.R10, x64.R9)
	a.Cmp(x64.R10, x64.R8)
	byLen := b.label()
	a.Jcc(x64.B, byLen)
	a.Mov(x64.R10, x64.R8)
	a.Mark(byLen)
	tail := b.label()
	a.Mov(x64.RAX, x64.R9)
	b.put(xLA, x64.RAX)
	a.Mov(x64.RAX, x64.R8)
	b.put(xLB, x64.RAX)
	a.Mov(x64.RAX, x64.R10)
	b.put(xN, x64.RAX)

	a.LeaMem(x64.RSI, x64.RCX, strHead)
	a.LeaMem(x64.RDI, x64.RDX, strHead)
	top := b.label()
	a.Mark(top)
	b.get(x64.RAX, xN)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, tail)
	a.MovZX8(x64.R10, x64.RSI, 0)
	a.MovZX8(x64.R11, x64.RDI, 0)
	a.Cmp(x64.R10, x64.R11)
	a.Jcc(x64.B, less)
	a.Jcc(x64.A, greater)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.RAX, -1)
	b.put(xN, x64.RAX)
	a.Jmp(top)

	// All comparisons are the same length: shorter sorts smaller, and equality only for equal length
	a.Mark(tail)
	b.get(x64.RAX, xLA)
	b.get(x64.RDX, xLB)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.B, less)
	a.Jcc(x64.A, greater)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()
	a.Mark(less)
	a.MovImm(x64.RAX, -1)
	b.epilogue()
	a.Mark(greater)
	a.MovImm(x64.RAX, 1)
	b.epilogue()
	a.Mark(die92)
	b.throwWith(codeNullRef, "sNullRef")
}

// @str_sub (rcx = text object, rdx = start byte, r8 = byte count): returns rax = a new text
// object. Range checking is not done here: the two callers (`s.slice` and `s.split`) compute
// their bounds themselves, and checking again would state the same thing twice.
func strSub(b *rt) {
	const (
		xSrc = 0
		xOff = 1
		xLen = 2
		xNew = 3
	)
	a := b.a
	b.prologue()
	b.put(xSrc, x64.RCX)
	b.put(xOff, x64.RDX)
	b.put(xLen, x64.R8)

	// new object = 16-byte header + the fetched bytes, tagged as text in the header
	b.get(x64.RCX, xLen)
	a.AddImm(x64.RCX, strHead)
	a.MovImm(x64.RDX, tagStringRC)
	b.call("@alloc")
	b.put(xNew, x64.RAX)

	b.get(x64.RDI, xNew)
	b.get(x64.RAX, xLen)
	a.MovStore(x64.RDI, 0, x64.RAX)

	// code-point count: scan the run and count bytes that are not continuation bytes
	b.get(x64.RSI, xSrc)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RAX, xOff)
	a.Add(x64.RSI, x64.RAX)
	b.get(x64.R11, xLen)
	a.MovImm(x64.R8, leadMask)
	a.MovImm(x64.R9, contByte)
	a.Xor(x64.R10, x64.R10)
	a.Xor(x64.RAX, x64.RAX)
	cnt := b.label()
	skip := b.label()
	cdone := b.label()
	a.Mark(cnt)
	a.Test(x64.R11, x64.R11)
	a.Jcc(x64.E, cdone)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.And(x64.RAX, x64.R8)
	a.Cmp(x64.RAX, x64.R9)
	a.Jcc(x64.E, skip)
	a.AddImm(x64.R10, 1)
	a.Mark(skip)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.R11, -1)
	a.Jmp(cnt)
	a.Mark(cdone)
	b.get(x64.RDI, xNew)
	a.MovStore(x64.RDI, 8, x64.R10)

	// Copy the whole run: eight bytes at a time, then byte by byte for the tail under eight
	b.get(x64.RSI, xSrc)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RAX, xOff)
	a.Add(x64.RSI, x64.RAX)
	b.get(x64.RDI, xNew)
	a.AddImm(x64.RDI, strHead)
	b.get(x64.RCX, xLen)
	a.Mov(x64.RAX, x64.RCX)
	a.ShrImm(x64.RAX, 3) // number of complete 8-byte chunks
	a.Mov(x64.R9, x64.RCX)
	a.AndImm(x64.R9, 7) // bytes left in the tail
	w8 := b.label()
	w8d := b.label()
	a.Mark(w8)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, w8d)
	a.MovLoad(x64.R11, x64.RSI, 0)
	a.MovStore(x64.RDI, 0, x64.R11)
	a.AddImm(x64.RSI, 8)
	a.AddImm(x64.RDI, 8)
	a.AddImm(x64.RAX, -1)
	a.Jmp(w8)
	a.Mark(w8d)
	t1 := b.label()
	t1d := b.label()
	a.Mark(t1)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, t1d)
	a.MovZX8(x64.R11, x64.RSI, 0)
	a.MovStore8(x64.RDI, 0, x64.R11)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.R9, -1)
	a.Jmp(t1)
	a.Mark(t1d)

	b.get(x64.RAX, xNew)
	b.epilogue()
}

// @str_split (rcx = text object, rdx = separator object): returns rax = a list<string>
// handle. The language defines only "cut on the separator"; the two boundary rules below are
// filled in by the runtime: an empty separator splits by code point, one element each, and
// a text containing no separator returns one element unchanged. The slots on both sides of a
// separator stay empty: `a,b,` splits into "a", "b", "" - the trailing empty text is kept.
func strSplit(b *rt) {
	const (
		xSrc  = 0
		xSep  = 1
		xN    = 2
		xM    = 3
		xOut  = 4
		xI    = 5
		xFrom = 6
	)
	a := b.a
	b.prologue()
	final := b.label()
	b.put(xSrc, x64.RCX)
	b.put(xSep, x64.RDX)
	a.MovLoad(x64.RAX, x64.RCX, 0)
	b.put(xN, x64.RAX)
	a.MovLoad(x64.RAX, x64.RDX, 0)
	b.put(xM, x64.RAX)

	a.MovImm(x64.RCX, 0)
	a.MovImm(x64.RDX, tagString) // a text list: tagString also selects content comparison for its elements
	b.call("@list_new")
	b.put(xOut, x64.RAX)
	a.MovImm(x64.RAX, 0)
	b.put(xI, x64.RAX)
	b.put(xFrom, x64.RAX)

	// empty separator takes the code-point path
	b.get(x64.RAX, xM)
	a.Test(x64.RAX, x64.RAX)
	bySep := b.label()
	a.Jcc(x64.NE, bySep)

	rTop := b.label()
	rStep := b.label()
	a.Mark(rTop)
	b.get(x64.RAX, xI)
	b.get(x64.RDX, xN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, final)
	// at the start of a new code point, after at least one position has been crossed, close out the previous position
	b.get(x64.RSI, xSrc)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, xI)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.MovImm(x64.R8, leadMask)
	a.And(x64.RAX, x64.R8)
	a.MovImm(x64.R9, contByte)
	a.Cmp(x64.RAX, x64.R9)
	a.Jcc(x64.E, rStep)
	b.get(x64.RAX, xI)
	b.get(x64.RDX, xFrom)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.E, rStep)
	b.get(x64.RCX, xSrc)
	b.get(x64.RDX, xFrom)
	b.get(x64.R8, xI)
	a.Sub(x64.R8, x64.RDX) // length of this position
	b.call("@str_sub")
	b.get(x64.RCX, xOut)
	a.Mov(x64.RDX, x64.RAX)
	b.call("@list_add")
	b.get(x64.RAX, xI)
	b.put(xFrom, x64.RAX)
	a.Mark(rStep)
	b.get(x64.RAX, xI)
	a.AddImm(x64.RAX, 1)
	b.put(xI, x64.RAX)
	a.Jmp(rTop)

	// Split by separator: i advances, and each match yields one position
	a.Mark(bySep)
	mTop := b.label()
	mEdge := b.label()
	mMiss := b.label()
	mSame := b.label()
	cmp := b.label()
	a.Mark(mTop)
	// remaining length shorter than one separator: no further match is possible
	b.get(x64.RAX, xI)
	b.get(x64.RDX, xN)
	a.Sub(x64.RDX, x64.RAX)
	b.get(x64.R8, xM)
	a.Cmp(x64.RDX, x64.R8)
	a.Jcc(x64.B, mEdge)
	b.get(x64.RSI, xSrc)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RAX, xI)
	a.Add(x64.RSI, x64.RAX)
	b.get(x64.RDI, xSep)
	a.AddImm(x64.RDI, strHead)
	b.get(x64.R9, xM)
	a.Mark(cmp)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, mSame)
	a.MovZX8(x64.R10, x64.RSI, 0)
	a.MovZX8(x64.R11, x64.RDI, 0)
	a.Cmp(x64.R10, x64.R11)
	a.Jcc(x64.NE, mMiss)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.R9, -1)
	a.Jmp(cmp)
	a.Mark(mSame)
	b.get(x64.RCX, xSrc)
	b.get(x64.RDX, xFrom)
	b.get(x64.R8, xI)
	a.Sub(x64.R8, x64.RDX)
	b.call("@str_sub")
	b.get(x64.RCX, xOut)
	a.Mov(x64.RDX, x64.RAX)
	b.call("@list_add")
	b.get(x64.RAX, xI)
	b.get(x64.R8, xM)
	a.Add(x64.RAX, x64.R8)
	b.put(xI, x64.RAX)
	b.put(xFrom, x64.RAX)
	a.Jmp(mTop)
	a.Mark(mMiss)
	b.get(x64.RAX, xI)
	a.AddImm(x64.RAX, 1)
	b.put(xI, x64.RAX)
	a.Jmp(mTop)
	a.Mark(mEdge)

	// Tail: append the last segment (possibly empty)
	a.Mark(final)
	b.get(x64.RCX, xSrc)
	b.get(x64.RDX, xFrom)
	b.get(x64.R8, xN)
	a.Sub(x64.R8, x64.RDX)
	b.call("@str_sub")
	b.get(x64.RCX, xOut)
	a.Mov(x64.RDX, x64.RAX)
	b.call("@list_add")
	b.get(x64.RAX, xOut)
	b.epilogue()
}

// @str_to_int (rcx = text object): returns rax = the number. Only an optional sign followed
// by a run of decimal digits is accepted; any other form is code 10012. Leading and trailing
// whitespace is not stripped automatically (call `s.trim()` first if whitespace must go).
// Past the range of `int` is code 10013. The ceiling splits by sign: up to 2^63-1 positive,
// up to 2^63 negative, so the most negative value is legal. The comparison against the
// quotient happens before the multiply, so a wrapped-around comparison never counts.
func strToInt(b *rt) {
	const (
		xLen  = 0
		xBase = 1
		xI    = 2
		xNeg  = 3
		xAcc  = 4
		xAny  = 5
	)
	a := b.a
	b.prologue()
	top := b.label()
	done := b.label()
	over := b.label()
	bad := b.label()
	sign := b.label()
	kept := b.label()
	havelim := b.label()
	a.MovLoad(x64.RAX, x64.RCX, 0)
	b.put(xLen, x64.RAX)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, bad) // empty text cannot be converted to a number
	a.AddImm(x64.RCX, strHead)
	b.put(xBase, x64.RCX)
	a.MovImm(x64.RAX, 0)
	b.put(xI, x64.RAX)
	b.put(xNeg, x64.RAX)
	b.put(xAcc, x64.RAX)
	b.put(xAny, x64.RAX)

	// optional sign
	b.get(x64.RSI, xBase)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, '-')
	notNeg := b.label()
	a.Jcc(x64.NE, notNeg)
	a.MovImm(x64.RAX, 1)
	b.put(xNeg, x64.RAX)
	b.get(x64.RAX, xI)
	a.AddImm(x64.RAX, 1)
	b.put(xI, x64.RAX)
	a.Jmp(sign)
	a.Mark(notNeg)
	a.CmpImm(x64.RAX, '+')
	a.Jcc(x64.NE, sign)
	b.get(x64.RAX, xI)
	a.AddImm(x64.RAX, 1)
	b.put(xI, x64.RAX)
	a.Mark(sign)

	a.Mark(top)
	b.get(x64.RAX, xI)
	b.get(x64.RDX, xLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)
	b.get(x64.RSI, xBase)
	b.get(x64.RDX, xI)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.AddImm(x64.RAX, -'0')
	a.CmpImm(x64.RAX, 9)
	a.Jcc(x64.A, bad) // unsigned compare: any character outside 0-9 falls beyond the upper bound
	// compare with one tenth of the bound before multiplying; comparing after the multiply is too late, the wrapped value gives no clue
	b.get(x64.R11, xAcc)
	a.MovImm(x64.R8, int64(922337203685477580))
	a.Cmp(x64.R11, x64.R8)
	a.Jcc(x64.A, over)
	a.MovImm(x64.R9, 10)
	a.Imul(x64.R11, x64.R9)
	a.Add(x64.R11, x64.RAX) // RAX holds this digit
	// when the accumulator is exactly one tenth of the bound, the last digit also depends on the sign: 7 for plus, 8 for minus
	b.get(x64.RCX, xAcc)
	a.Cmp(x64.RCX, x64.R8)
	a.Jcc(x64.NE, kept)
	b.get(x64.RDX, xNeg)
	a.Test(x64.RDX, x64.RDX)
	a.MovImm(x64.RDX, 7)
	a.Jcc(x64.E, havelim)
	a.MovImm(x64.RDX, 8)
	a.Mark(havelim)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.A, over)
	a.Mark(kept)
	b.put(xAcc, x64.R11)
	a.MovImm(x64.RAX, 1)
	b.put(xAny, x64.RAX)
	b.get(x64.RAX, xI)
	a.AddImm(x64.RAX, 1)
	b.put(xI, x64.RAX)
	a.Jmp(top)

	a.Mark(done)
	b.get(x64.RAX, xAny)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, bad) // empty text, or only a sign
	b.get(x64.RAX, xAcc)
	b.get(x64.RDX, xNeg)
	a.Test(x64.RDX, x64.RDX)
	negate := b.label()
	a.Jcc(x64.E, negate)
	a.Neg(x64.RAX)
	a.Mark(negate)
	b.epilogue()
	a.Mark(over)
	b.throwWith(codeRange, "sRange")
	a.Mark(bad)
	b.throwWith(codeNotNum, "sNotNum")
}

// @str_int_base (rcx = text, rdx = radix): returns rax = the 64 bits of that integer.
// The accepted form is text.to_int's with a radix added: an optional + or
// -, then digits legal in that radix, with no whitespace, no 0x prefix and no decimal point.
// Beyond 0-9, a-z and A-Z count as 10-35, and a digit is legal only if its value is below the
// radix (the radix itself was already limited to 2, 8, 10 or 16 at check time, so it is not
// re-validated here). An unrecognised form is the 10012 message and anything past the range
// of int is 10013, the same two as text.to_int. Accumulation is unsigned: the ceiling is
// (2^64-1)/base, compared once before multiplying and again after the multiply-add for
// wrap-around; once the sign is read, the signed side is compared too (a negative may reach
// 2^63, which is exactly int's minimum).
func strToIntBase(b *rt) {
	const (
		zLen  = 0
		zBase = 1
		zI    = 2
		zNeg  = 3
		zAcc  = 4
		zAny  = 5
		zSrc  = 6 // address of the first digit
		zLim  = 7 // (2^64-1)/base
		zProd = 8 // value multiplied so far, not yet including this digit
	)
	a := b.a
	b.prologue()
	b.put(zBase, x64.RDX)
	b.put(zSrc, x64.RCX)
	top := b.label()
	done := b.label()
	over := b.label()
	bad := b.label()
	minusWay := b.label()

	a.MovLoad(x64.RAX, x64.RCX, 0)
	b.put(zLen, x64.RAX)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, bad) // empty text cannot be converted to a number
	a.AddImm(x64.RCX, strHead)
	b.put(zSrc, x64.RCX)

	// Compute the bound once: (2^64-1)/base, rcx is the divisor and rdx starts at 0
	a.MovImm(x64.RAX, -1)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.RCX, zBase)
	a.Div1(x64.RCX)
	b.put(zLim, x64.RAX)

	a.Xor(x64.RAX, x64.RAX)
	b.put(zI, x64.RAX)
	b.put(zNeg, x64.RAX)
	b.put(zAcc, x64.RAX)
	b.put(zAny, x64.RAX)

	// optional sign, same as text.to_int
	b.get(x64.RSI, zSrc)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, '-')
	notNeg := b.label()
	a.Jcc(x64.NE, notNeg)
	a.MovImm(x64.RAX, 1)
	b.put(zNeg, x64.RAX)
	b.get(x64.RAX, zI)
	a.AddImm(x64.RAX, 1)
	b.put(zI, x64.RAX)
	a.Jmp(top)
	a.Mark(notNeg)
	a.CmpImm(x64.RAX, '+')
	a.Jcc(x64.NE, top)
	b.get(x64.RAX, zI)
	a.AddImm(x64.RAX, 1)
	b.put(zI, x64.RAX)

	a.Mark(top)
	b.get(x64.RAX, zI)
	b.get(x64.RDX, zLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)
	b.get(x64.RSI, zSrc)
	b.get(x64.RDX, zI)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.R9, x64.RSI, 0) // this character
	// Convert to a digit: '0'-'9' minus '0'; outside those ten treat as a letter, subtract 'a' and add 10; not a letter is an error
	a.Mov(x64.RAX, x64.R9)
	a.AddImm(x64.RAX, -'0')
	a.CmpImm(x64.RAX, 9)
	notDigit, haveValue := b.label(), b.label()
	a.Jcc(x64.A, notDigit) // unsigned compare: any character outside 0-9 falls beyond the upper bound
	a.Jmp(haveValue)
	a.Mark(notDigit)
	a.Mov(x64.RAX, x64.R9)
	a.OrImm(x64.RAX, 0x20)
	a.AddImm(x64.RAX, -'a')
	a.CmpImm(x64.RAX, 25)
	a.Jcc(x64.A, bad)
	a.AddImm(x64.RAX, 10)
	a.Mark(haveValue)
	b.get(x64.RDX, zBase)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, bad) // this digit is not less than the radix: the whole string is invalid from here
	// compare with the bound before multiplying, check for wraparound after multiply-add
	b.get(x64.R11, zAcc)
	b.get(x64.RCX, zLim)
	a.Cmp(x64.R11, x64.RCX)
	a.Jcc(x64.A, over)
	b.get(x64.RCX, zBase)
	a.Imul(x64.R11, x64.RCX)
	b.put(zProd, x64.R11) // set the multiplied value aside first: one comparison is needed after the add, where wraparound shows up as a decrease
	a.Add(x64.R11, x64.RAX)
	b.get(x64.RCX, zProd)
	a.Cmp(x64.R11, x64.RCX)
	a.Jcc(x64.B, over) // the sum got smaller: unsigned wraparound
	b.put(zAcc, x64.R11)
	a.MovImm(x64.RAX, 1)
	b.put(zAny, x64.RAX)
	b.get(x64.RAX, zI)
	a.AddImm(x64.RAX, 1)
	b.put(zI, x64.RAX)
	a.Jmp(top)

	a.Mark(done)
	b.get(x64.RAX, zAny)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, bad) // empty text, or only a sign
	b.get(x64.RAX, zAcc)
	b.get(x64.RDX, zNeg)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.NE, minusWay)
	// on the positive side the bound is 2^63-1
	a.MovImm(x64.RDX, int64(9223372036854775807))
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.A, over)
	b.epilogue()
	a.Mark(minusWay)
	// on the negative side it goes up to 2^63, whose negation is the smallest int
	a.MovImm(x64.RDX, int64(-9223372036854775807-1))
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.A, over)
	a.Neg(x64.RAX)
	b.epilogue()

	a.Mark(over)
	b.throwWith(codeRange, "sRange")
	a.Mark(bad)
	b.throwWith(codeNotNum, "sNotNum")
}

// @str_to_float (rcx = text object): returns rax = the 64-bit pattern of that float.
// Accepted form: optional sign, a run of decimal digits, at most one decimal
// point, and an optional trailing e/E with a signed exponent. Any other form is code 10012, as
// in `text.to_int`, and whitespace is not skipped (call `s.trim()` first). Significant digits
// are taken to 17 at most: a double cannot hold more, so the later digits do not participate;
// on the integer
// side each dropped digit adds one to the exponent so the magnitude does not drift, and on the
// fraction side the dropped digits were never reachable. Larger than a double returns
// +/-infinity, smaller than the least normal band returns 0, matching IEEE, and nothing throws.
// Powers of ten are computed by exponentiation by squaring: k multiplications become log(k),
// one rounding per multiply; digit-by-digit multiply would accumulate hundreds of ulp on a
// number like `1e300`, and this version does not do that.
func strToFloat(b *rt) {
	const (
		fLen   = 0  // byte count of the text
		fBase  = 1  // address of the first byte
		fI     = 2  // which byte is being examined
		fNeg   = 3  // sign of the whole number
		fSig   = 4  // number of significant digits taken so far
		fScale = 5  // power of ten to apply (may be positive or negative)
		fDot   = 6  // the decimal point has been crossed
		fExpV  = 7  // value accumulated from the exponent part
		fExpN  = 8  // sign of the exponent
		fExpS  = 9  // whether the exponent part saw any digit
		fDir   = 10 // magnitude direction: 0 multiply, non-zero divide
		fAny   = 11 // whether any digit appeared (none at all is code 10012)
	)
	a := b.a
	b.prologue()
	bad := b.label()
	mant := b.label()
	mantStep := b.label()
	dotWay := b.label()
	expTop := b.label()
	expSign := b.label()
	expLoop := b.label()
	expDone := b.label()
	keepWay := b.label()
	fracWay := b.label()
	tail := b.label()
	finish := b.label()
	minusWay := b.label()
	absWay := b.label()
	powLoop := b.label()
	powBit := b.label()
	powDone := b.label()
	mulWay := b.label()
	negWay := b.label()
	out := b.label()

	a.MovLoad(x64.RAX, x64.RCX, StrBytes)
	b.put(fLen, x64.RAX)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, bad) // empty text cannot be converted to a number
	a.AddImm(x64.RCX, strHead)
	b.put(fBase, x64.RCX)
	clear := func(n int) {
		a.Xor(x64.RAX, x64.RAX)
		b.put(n, x64.RAX)
	}
	clear(fI)
	clear(fNeg)
	clear(fSig)
	clear(fScale)
	clear(fDot)
	clear(fExpV)
	clear(fExpN)
	clear(fExpS)
	clear(fDir)
	clear(fAny)

	a.Xorpd(0, 0) // accumulated significand starts at 0.0
	a.MovImm(x64.RCX, 0x4024000000000000)
	a.MovsdFromGPR(2, x64.RCX) // 10.0, used for every per-digit multiply and add

	// optional sign
	b.get(x64.RSI, fBase)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	notNeg := b.label()
	a.CmpImm(x64.RAX, '-')
	a.Jcc(x64.NE, notNeg)
	a.MovImm(x64.RAX, 1)
	b.put(fNeg, x64.RAX)
	b.get(x64.RAX, fI)
	a.AddImm(x64.RAX, 1)
	b.put(fI, x64.RAX)
	a.Jmp(mant)
	a.Mark(notNeg)
	a.CmpImm(x64.RAX, '+')
	a.Jcc(x64.NE, mant)
	b.get(x64.RAX, fI)
	a.AddImm(x64.RAX, 1)
	b.put(fI, x64.RAX)

	// Mantissa part: digits, at most one decimal point; switch to the exponent part at e/E
	a.Mark(mant)
	b.get(x64.RAX, fI)
	b.get(x64.RDX, fLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, tail)
	b.get(x64.RSI, fBase)
	b.get(x64.RDX, fI)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, '.')
	a.Jcc(x64.E, dotWay)
	a.CmpImm(x64.RAX, 'e')
	a.Jcc(x64.E, expTop)
	a.CmpImm(x64.RAX, 'E')
	a.Jcc(x64.E, expTop)
	a.AddImm(x64.RAX, -'0') // from this position RAX holds this digit's value
	a.CmpImm(x64.RAX, 9)
	a.Jcc(x64.A, bad) // unsigned compare: any character outside 0-9 falls beyond the upper bound
	// the first 17 significant digits enter the accumulator, later ones are dropped - each integer digit dropped must be added back to the magnitude.
	// leading zeros do not count as significant, otherwise "0.000000000000000000001" would hit the limit before reaching the first 1.
	b.get(x64.RCX, fSig)
	a.CmpImm(x64.RCX, 17)
	a.Jcc(x64.B, keepWay)
	b.get(x64.RAX, fDot)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, mantStep) // digits dropped in the fraction do not affect the magnitude
	b.get(x64.RAX, fScale)
	a.AddImm(x64.RAX, 1)
	b.put(fScale, x64.RAX)
	a.Jmp(mantStep)
	a.Mark(keepWay)
	a.MovImm(x64.R8, 1)
	b.put(fAny, x64.R8)
	a.Mulsd(0, 2)
	a.CvtSI2SD(1, x64.RAX)
	a.Addsd(0, 1)
	// leading zeros take no significant slot: before any significant digit is seen, a 0 only shifts the post-decimal magnitude one place
	countSig := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.NE, countSig)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, fracWay)
	a.Mark(countSig)
	a.AddImm(x64.RCX, 1)
	b.put(fSig, x64.RCX)
	a.Mark(fracWay)
	b.get(x64.RAX, fDot)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, mantStep)
	b.get(x64.RAX, fScale)
	a.AddImm(x64.RAX, -1)
	b.put(fScale, x64.RAX)
	a.Jmp(mantStep)

	// decimal point: at most one
	a.Mark(dotWay)
	b.get(x64.RAX, fDot)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, bad)
	a.MovImm(x64.RAX, 1)
	b.put(fDot, x64.RAX)
	a.Mark(mantStep)
	b.get(x64.RAX, fI)
	a.AddImm(x64.RAX, 1)
	b.put(fI, x64.RAX)
	a.Jmp(mant)

	// Exponent part: at least one digit must follow e/E
	a.Mark(expTop)
	b.get(x64.RAX, fI)
	a.AddImm(x64.RAX, 1)
	b.put(fI, x64.RAX)
	a.Mark(expSign)
	b.get(x64.RAX, fI)
	b.get(x64.RDX, fLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, expLoop)
	b.get(x64.RSI, fBase)
	b.get(x64.RDX, fI)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.CmpImm(x64.RAX, '-')
	notExpNeg := b.label()
	a.Jcc(x64.NE, notExpNeg)
	a.MovImm(x64.RAX, 1)
	b.put(fExpN, x64.RAX)
	b.get(x64.RAX, fI)
	a.AddImm(x64.RAX, 1)
	b.put(fI, x64.RAX)
	a.Jmp(expLoop)
	a.Mark(notExpNeg)
	a.CmpImm(x64.RAX, '+')
	a.Jcc(x64.NE, expLoop)
	b.get(x64.RAX, fI)
	a.AddImm(x64.RAX, 1)
	b.put(fI, x64.RAX)

	a.Mark(expLoop)
	b.get(x64.RAX, fI)
	b.get(x64.RDX, fLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, expDone)
	b.get(x64.RSI, fBase)
	b.get(x64.RDX, fI)
	a.Add(x64.RSI, x64.RDX)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.AddImm(x64.RAX, -'0')
	a.CmpImm(x64.RAX, 9)
	a.Jcc(x64.A, bad)
	b.get(x64.RDX, fI)
	a.AddImm(x64.RDX, 1)
	b.put(fI, x64.RDX)
	a.MovImm(x64.RDX, 1)
	b.put(fExpS, x64.RDX)
	b.get(x64.RDX, fExpV)
	a.CmpImm(x64.RDX, 100000)
	a.Jcc(x64.AE, expLoop) // already beyond double range here; further accumulation is pointless, only record that a digit was seen
	a.MovImm(x64.R8, 10)
	a.Imul(x64.RDX, x64.R8)
	a.Add(x64.RDX, x64.RAX)
	b.put(fExpV, x64.RDX)
	a.Jmp(expLoop)

	a.Mark(expDone)
	b.get(x64.RAX, fExpS)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, bad) // spellings like 1e: no digit at all in the exponent part
	a.Jmp(tail)

	// both parts read, the cursor must land exactly at the end of the string
	a.Mark(tail)
	b.get(x64.RAX, fAny)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, bad) // no digits at all (empty text, sign only, decimal point only)
	b.get(x64.RAX, fI)
	b.get(x64.RDX, fLen)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.NE, bad)

	a.Mark(finish)
	// combine the negative power from the decimal point with the exponent part to get the power of ten
	b.get(x64.RAX, fScale)
	b.get(x64.RCX, fExpV)
	b.get(x64.RDX, fExpN)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.NE, minusWay)
	a.Add(x64.RAX, x64.RCX)
	b.put(fScale, x64.RAX)
	a.Jmp(absWay)
	a.Mark(minusWay)
	a.Sub(x64.RAX, x64.RCX)
	b.put(fScale, x64.RAX)

	// take the absolute value and record at the same time whether to multiply or divide
	a.Mark(absWay)
	a.Mov(x64.RDX, x64.RAX)
	a.SarImm(x64.RDX, 63)
	b.put(fDir, x64.RDX)
	a.Xor(x64.RAX, x64.RDX)
	a.Sub(x64.RAX, x64.RDX)
	a.Mov(x64.RDX, x64.RAX)

	a.MovImm(x64.RAX, 0x3FF0000000000000)
	a.MovsdFromGPR(2, x64.RAX) // accumulated power starts at 1.0
	a.MovImm(x64.RCX, 0x4024000000000000)
	a.MovsdFromGPR(1, x64.RCX) // each squaring is of 10.0

	a.Mark(powLoop)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, powDone)
	a.Mov(x64.RAX, x64.RDX)
	a.AndImm(x64.RAX, 1)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, powBit)
	a.Mulsd(2, 1)
	a.Mark(powBit)
	a.Mulsd(1, 1)
	a.ShrImm(x64.RDX, 1)
	a.Jmp(powLoop)

	a.Mark(powDone)
	b.get(x64.RAX, fDir)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, mulWay)
	a.Divsd(0, 2)
	a.Jmp(negWay)
	a.Mark(mulWay)
	a.Mulsd(0, 2)

	a.Mark(negWay)
	b.get(x64.RAX, fNeg)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, out)
	a.MovImm(x64.RCX, bits(0x8000000000000000))
	a.MovsdFromGPR(1, x64.RCX)
	a.Xorpd(0, 1)

	a.Mark(out)
	a.MovsdToGPR(x64.RAX, 0)
	b.epilogue()
	a.Mark(bad)
	b.throwWith(codeNotNum, "sNotNum")
}

// decodeRune decodes one code point starting at [RAX]: the code point goes to RSI and its
// byte width to RDI. Only the lead byte's high bits decide the length (`0xxxxxxx`=1,
// `110xxxxx`=2, `1110xxxx`=3, `11110xxx`=4), and the low 6 bits of the following bytes are
// appended. UTF-8 validity is not rechecked here: any text reaching this step was either a
// literal (legal when built), a block validated by @file_read, or a piece cut by @str_split
// (every cut lands on a code point boundary). It uses only caller-saved registers and calls
// nothing, so routines using it need not park values in slots first.
func decodeRune(b *rt) {
	a := b.a
	one := b.label()
	two := b.label()
	three := b.label()
	done := b.label()

	a.MovZX8(x64.R8, x64.RAX, 0)
	a.MovImm(x64.RDI, 1)
	a.CmpImm(x64.R8, 0x80)
	a.Jcc(x64.B, one)
	a.CmpImm(x64.R8, 0xE0)
	a.Jcc(x64.B, two)
	a.CmpImm(x64.R8, 0xF0)
	a.Jcc(x64.B, three)

	a.MovImm(x64.R9, 0x07)
	a.And(x64.R8, x64.R9)
	a.Mov(x64.RSI, x64.R8)
	a.ShlImm(x64.RSI, 18)
	a.MovZX8(x64.R8, x64.RAX, 1)
	a.MovImm(x64.R9, 0x3F)
	a.And(x64.R8, x64.R9)
	a.ShlImm(x64.R8, 12)
	a.Or(x64.RSI, x64.R8)
	a.MovZX8(x64.R8, x64.RAX, 2)
	a.And(x64.R8, x64.R9)
	a.ShlImm(x64.R8, 6)
	a.Or(x64.RSI, x64.R8)
	a.MovZX8(x64.R8, x64.RAX, 3)
	a.And(x64.R8, x64.R9)
	a.Or(x64.RSI, x64.R8)
	a.MovImm(x64.RDI, 4)
	a.Jmp(done)

	a.Mark(three)
	a.MovImm(x64.R9, 0x0F)
	a.And(x64.R8, x64.R9)
	a.Mov(x64.RSI, x64.R8)
	a.ShlImm(x64.RSI, 12)
	a.MovZX8(x64.R8, x64.RAX, 1)
	a.MovImm(x64.R9, 0x3F)
	a.And(x64.R8, x64.R9)
	a.ShlImm(x64.R8, 6)
	a.Or(x64.RSI, x64.R8)
	a.MovZX8(x64.R8, x64.RAX, 2)
	a.And(x64.R8, x64.R9)
	a.Or(x64.RSI, x64.R8)
	a.MovImm(x64.RDI, 3)
	a.Jmp(done)

	a.Mark(two)
	a.MovImm(x64.R9, 0x1F)
	a.And(x64.R8, x64.R9)
	a.Mov(x64.RSI, x64.R8)
	a.ShlImm(x64.RSI, 6)
	a.MovZX8(x64.R8, x64.RAX, 1)
	a.MovImm(x64.R9, 0x3F)
	a.And(x64.R8, x64.R9)
	a.Or(x64.RSI, x64.R8)
	a.MovImm(x64.RDI, 2)
	a.Jmp(done)

	a.Mark(one)
	a.Mov(x64.RSI, x64.R8)
	a.Mark(done)
}

// @str_at (rcx = text, rdx = which code point): returns rax = that code point. Text is
// stored as UTF-8 and the i-th code point has no ready address, so it can only be found by
// skipping i code points from byte 0 - an O(index) operation. Out of range (negatives included)
// throws code 10031 on the spot.
func strAt(b *rt) {
	const (
		xStr = 0
		xIdx = 1
	)
	a := b.a
	b.prologue()
	b.put(xStr, x64.RCX)
	b.put(xIdx, x64.RDX)

	bad := b.label()
	walk := b.label()
	b.get(x64.RAX, xIdx)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, bad)
	b.get(x64.RDI, xStr)
	a.MovLoad(x64.R8, x64.RDI, 8) // code-point count
	b.get(x64.RAX, xIdx)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.AE, bad)

	a.Mark(walk)
	b.get(x64.RAX, xStr)
	a.AddImm(x64.RAX, strHead)
	b.get(x64.R11, xIdx)
	skip := b.label()
	step := b.label()
	a.Mark(skip)
	a.Test(x64.R11, x64.R11)
	a.Jcc(x64.E, step)
	decodeRune(b)
	a.Add(x64.RAX, x64.RDI)
	a.AddImm(x64.R11, -1)
	a.Jmp(skip)

	a.Mark(step)
	decodeRune(b)
	a.Mov(x64.RAX, x64.RSI)
	b.epilogue()

	a.Mark(bad)
	b.throwWith(codeIndex, "sIndex")
	b.epilogue()
}

// @str_dec (rcx = text, rdx = byte offset): returns rax = the code point at that offset.
// Iteration goes through this routine: the cursor is already a byte offset, so there is no need
// to skip from the start every time.
func strDec(b *rt) {
	a := b.a
	b.prologue()
	a.Mov(x64.RAX, x64.RCX)
	a.AddImm(x64.RAX, strHead)
	a.Add(x64.RAX, x64.RDX)
	decodeRune(b)
	a.Mov(x64.RAX, x64.RSI)
	b.epilogue()
}

// @str_adj (rcx = text, rdx = current byte offset): returns rax = the byte offset of the
// next position. This and @str_dec are two instructions rather than one call returning a pair
// because an intermediate-code call returns a single value; both only read the lead byte, so
// splitting them adds no runtime cost.
func strAdj(b *rt) {
	a := b.a
	b.prologue()
	a.Mov(x64.R10, x64.RDX) // save the incoming offset
	a.Mov(x64.RAX, x64.RCX)
	a.AddImm(x64.RAX, strHead)
	a.Add(x64.RAX, x64.RDX)
	decodeRune(b)
	a.Mov(x64.RAX, x64.R10)
	a.Add(x64.RAX, x64.RDI)
	b.epilogue()
}
