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

// tostring.go implements value-to-string conversion routines (`number.to_string`, etc.).
//
// @str_wrap allocates a heap string object (`[+0] byteLen | [+8] runeLen | [+16] UTF-8`)
// from an encoded byte slice. Integer, float, code-point, and boolean conversions reuse the
// same formatting helpers (`intChars`, `putFloat`, `utf8`) as console printing so formatted
// strings match printed output byte-for-byte.
package runtime

import "neflang.org/nf/internal/x64"

// @str_wrap(RCX = srcPtr, RDX = byteLen, R8 = runeCount) -> RAX = new string handle.
// Caller supplies runeCount because ASCII digits/booleans have runeCount == byteLen and single
// code points have runeCount == 1, avoiding a redundant UTF-8 scan.
func strWrap(b *rt) {
	const (
		wSrc   = 0 // source byte pointer
		wN     = 1 // byte length
		wRunes = 2 // code point count
		wNew   = 3 // allocated string handle
	)
	a := b.a
	b.prologue()
	b.put(wSrc, x64.RCX)
	b.put(wN, x64.RDX)
	b.put(wRunes, x64.R8)

	b.get(x64.RCX, wN)
	a.AddImm(x64.RCX, strHead)
	a.MovImm(x64.RDX, tagStringRC)
	b.call("@alloc")
	b.put(wNew, x64.RAX)

	b.get(x64.RDI, wNew)
	b.get(x64.RAX, wN)
	a.MovStore(x64.RDI, StrBytes, x64.RAX)
	b.get(x64.RAX, wRunes)
	a.MovStore(x64.RDI, StrCount, x64.RAX)
	a.AddImm(x64.RDI, strHead) // destination payload start
	b.get(x64.RSI, wSrc)

	// Copy short encoded payload from stack frame or static data into heap string.
	loop := b.label()
	done := b.label()
	b.get(x64.RCX, wN)
	a.Mark(loop)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, done)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.MovStore8(x64.RDI, 0, x64.RAX)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.RCX, -1)
	a.Jmp(loop)
	a.Mark(done)

	b.get(x64.RAX, wNew)
	b.epilogue()
}

// @int_str(RCX = int64) -> RAX = decimal string handle.
func intStr(b *rt) {
	a := b.a
	b.prologue()
	a.MovStore(x64.RBP, -8, x64.RCX)
	intChars(b)
	a.Mov(x64.R8, x64.RDX) // ASCII digits and '-': rune count == byte length
	b.call("@str_wrap")
	b.epilogue()
}

// @char_str(RCX = rune) -> RAX = single-code-point string handle.
func charStr(b *rt) {
	a := b.a
	b.prologue()
	a.MovStore(x64.RBP, -8, x64.RCX)
	a.MovLoad(x64.RAX, x64.RBP, -8)
	l1, l2, l3 := b.label(), b.label(), b.label()
	a.CmpImm(x64.RAX, 0x80)
	a.Jcc(x64.B, l1)
	a.CmpImm(x64.RAX, 0x800)
	a.Jcc(x64.B, l2)
	a.CmpImm(x64.RAX, 0x10000)
	a.Jcc(x64.B, l3)
	b.utf8(4)
	emit := b.label()
	a.Jmp(emit)
	a.Mark(l1)
	b.utf8(1)
	a.Jmp(emit)
	a.Mark(l2)
	b.utf8(2)
	a.Jmp(emit)
	a.Mark(l3)
	b.utf8(3)
	a.Mark(emit)
	a.MovImm(x64.R8, 1) // single code point
	b.call("@str_wrap")
	b.epilogue()
}

// @bool_str(RCX = 0|1) -> RAX = "false" or "true" string handle.
func boolStr(b *rt) {
	a := b.a
	b.prologue()
	isFalse := b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, isFalse)
	b.leaCell(x64.RCX, "sTrue")
	a.MovImm(x64.RDX, 4)
	done := b.label()
	a.Jmp(done)
	a.Mark(isFalse)
	b.leaCell(x64.RCX, "sFalse")
	a.MovImm(x64.RDX, 5)
	a.Mark(done)
	a.Mov(x64.R8, x64.RDX)
	b.call("@str_wrap")
	b.epilogue()
}

// @num_str_base(RCX = int64, RDX = radix) -> RAX = lowercase radix-formatted string handle.
// Negatives emit a leading '-' and divide the unsigned magnitude (Int64Min negates to 2^63 in uint64).
// Type checking restricts radix to 2, 8, 10, or 16; digits 10..15 map to 'a'..'f'.
// Digits are written backward into the stack buffer [RBP-0xA0, RBP-0x50) and wrapped via @str_wrap.
func numToStrBase(b *rt) {
	const (
		sVal  = 0 // remaining unsigned magnitude
		sBase = 1 // radix
		sNeg  = 2 // 1 if negative, 0 otherwise
		sEnd  = 3 // end of stack digit buffer [RBP-0x50]
		sCur  = 4 // current backward write cursor
	)
	a := b.a
	b.prologue()
	b.put(sBase, x64.RDX)
	a.Xor(x64.RDX, x64.RDX)
	b.put(sNeg, x64.RDX)
	a.Test(x64.RCX, x64.RCX)
	negWay := b.label()
	a.Jcc(x64.NS, negWay)
	a.MovImm(x64.RDX, 1)
	b.put(sNeg, x64.RDX)
	a.Neg(x64.RCX)
	a.Mark(negWay)
	b.put(sVal, x64.RCX)

	// Stack scratch buffer [RBP-0xA0, RBP-0x50), filled from high address downward.
	a.Mov(x64.RDI, x64.RBP)
	a.AddImm(x64.RDI, -0x50)
	b.put(sEnd, x64.RDI)
	b.put(sCur, x64.RDI)

	zero := b.label()
	top := b.label()
	wrap := b.label()
	a.Mark(top)
	b.get(x64.RAX, sVal)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, zero) // stop once quotient reaches 0 (input 0 handled below)
	b.get(x64.RCX, sBase)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.RCX) // RAX = quotient, RDX = remainder digit
	b.put(sVal, x64.RAX)
	a.AddImm(x64.RDX, '0')
	isDigit := b.label()
	a.CmpImm(x64.RDX, '9')
	a.Jcc(x64.BE, isDigit)
	a.AddImm(x64.RDX, 39) // map '0'+10..35 to 'a'..'z' ('a' - ('0'+10) == 39)
	a.Mark(isDigit)
	a.AddImm(x64.RDI, -1)
	a.MovStore8(x64.RDI, 0, x64.RDX)
	b.put(sCur, x64.RDI)
	a.Jmp(top)

	a.Mark(zero)
	b.get(x64.RAX, sCur)
	b.get(x64.RDX, sEnd)
	a.Cmp(x64.RAX, x64.RDX) // if no digits were written, input was 0
	signed := b.label()
	a.Jcc(x64.NE, signed)
	a.Mov(x64.RDI, x64.RAX)
	a.AddImm(x64.RDI, -1)
	a.MovImm(x64.RDX, '0')
	a.MovStore8(x64.RDI, 0, x64.RDX)
	b.put(sCur, x64.RDI)
	a.Mark(signed)
	b.get(x64.RDX, sNeg)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, wrap)
	b.get(x64.RDI, sCur)
	a.AddImm(x64.RDI, -1)
	a.MovImm(x64.RDX, '-')
	a.MovStore8(x64.RDI, 0, x64.RDX)
	b.put(sCur, x64.RDI)
	a.Mark(wrap)
	b.get(x64.RCX, sCur)
	b.get(x64.RDX, sEnd)
	a.Sub(x64.RDX, x64.RCX) // byte length
	a.Mov(x64.R8, x64.RDX)  // pure ASCII: rune count == byte length
	b.call("@str_wrap")
	b.epilogue()
}
