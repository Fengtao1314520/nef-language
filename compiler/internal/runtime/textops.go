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

// textops.go is the batch hanging on text and list: find, contains, upper, lower,
// trim, replace, slice by code point, split into a code point list, join a list into text.
// Three helpers are shared: @str_index (the byte offset of the first occurrence from a
// position), decodeRune (the code point at a byte offset and how many slots it takes) and
// copyRun (where a run of bytes is copied). Text is stored as UTF-8 and all of these work on
// BYTES; decodeRune is used only where "which code point number" is involved, hopping one
// position at a time - the same reason `s[i]` is O(length). Case folding and
// whitespace recognise ASCII only, and every non-ASCII byte passes through unchanged: UTF-8
// continuation bytes are all >= 0x80 and can never equal an ASCII letter's byte value,
// so a byte-wise scan cannot cut into the middle of a multi-byte character. Chinese has no
// case, so the limitation costs it nothing.
// The members that build new text (trim, replace, join) all COMPUTE THE LENGTH FIRST and then
// @alloc: a text object is one block of "byte count + code point count + the whole body",
// so the size must be known before writing.
package runtime

import "neflang.org/nf/internal/x64"

// copyRun copies n bytes from [src] into [dst], advancing three cursors. Afterwards rax and
// all three registers are dead - the encoder has no memory-to-memory instruction, so every byte
// passes through a register - so anything to keep across the call must be parked in a frame
// slot first.
func copyRun(b *rt, dst, src, n int) {
	a := b.a
	top := b.label()
	done := b.label()
	a.Mark(top)
	a.Test(n, n)
	a.Jcc(x64.E, done)
	a.MovZX8(x64.RAX, src, 0)
	a.MovStore8(dst, 0, x64.RAX)
	a.AddImm(src, 1)
	a.AddImm(dst, 1)
	a.AddImm(n, -1)
	a.Jmp(top)
	a.Mark(done)
}

// @str_index (rcx = text, rdx = the needle, r8 = from which byte): returns rax = the BYTE
// offset of the first occurrence, -1 when there is none. An empty needle matches at offset
// zero. When what remains is shorter than the needle the search stops early - it certainly
// cannot fit any further along.
func strIndex(b *rt) {
	const (
		iHay  = 0 // text
		iNeed = 1 // the segment to find
		iN    = 2 // text byte length
		iM    = 3 // segment byte length
		iTop  = 4 // furthest start position (n-m)
		iI    = 5 // current start
	)
	a := b.a
	b.prologue()
	b.put(iHay, x64.RCX)
	b.put(iNeed, x64.RDX)
	b.put(iI, x64.R8)
	none := b.label()
	b.get(x64.RAX, iHay)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(iN, x64.RAX)
	b.get(x64.RAX, iNeed)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(iM, x64.RAX)

	b.get(x64.RAX, iM)
	b.get(x64.RDX, iN)
	a.Cmp(x64.RAX, x64.RDX) // comparing m with n
	a.Jcc(x64.A, none)      // segment longer than the whole text, no need to look further

	b.get(x64.RAX, iN)
	b.get(x64.RDX, iM)
	a.Sub(x64.RAX, x64.RDX) // top = n-m
	b.put(iTop, x64.RAX)

	top := b.label()
	cmp := b.label()
	found := b.label()
	miss := b.label()
	a.Mark(top)
	b.get(x64.RAX, iI)
	b.get(x64.RDX, iTop)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.A, none) // start has passed the last position where it can fit

	b.get(x64.RSI, iHay)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, iI)
	a.Add(x64.RSI, x64.RDX)
	b.get(x64.RDI, iNeed)
	a.AddImm(x64.RDI, strHead)
	b.get(x64.R9, iM)
	a.Mark(cmp)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, found)
	a.MovZX8(x64.R10, x64.RSI, 0)
	a.MovZX8(x64.R11, x64.RDI, 0)
	a.Cmp(x64.R10, x64.R11)
	a.Jcc(x64.NE, miss)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.R9, -1)
	a.Jmp(cmp)

	a.Mark(found)
	b.get(x64.RAX, iI)
	b.epilogue()

	a.Mark(miss)
	b.get(x64.RAX, iI)
	a.AddImm(x64.RAX, 1)
	b.put(iI, x64.RAX)
	a.Jmp(top)

	a.Mark(none)
	a.MovImm(x64.RAX, -1)
	b.epilogue()
}

// @str_contains (rcx = text, rdx = the needle): returns rax = 1 present / 0 absent. An
// offset of -1 means it is not there. The upper bits may only be cleared by setcc followed by
// movzx, never by xor first - that xor would wipe the very flags setcc is about to read (the
// same trap as setFlag in the emitter).
func strContains(b *rt) {
	a := b.a
	b.prologue()
	a.Xor(x64.R8, x64.R8) // search from position 0
	b.call("@str_index")
	a.CmpImm(x64.RAX, -1)
	a.Setcc(x64.NE, x64.RAX)
	a.MovZX8Reg(x64.RAX)
	b.epilogue()
}

// @str_case (rcx = text, rdx = 0 upper / 1 lower): returns rax = new text. Only bytes
// inside the two ASCII letter ranges are changed and the rest are copied as they are. The code
// point count is copied straight over: what is rewritten is one byte for one byte, so the count
// cannot change.
func strCase(b *rt) {
	const (
		cSrc = 0
		cUp  = 1 // 0 becomes upper / anything else becomes lower
		cN   = 2
		cRun = 3
		cNew = 4
		cI   = 5
	)
	a := b.a
	b.prologue()
	b.put(cSrc, x64.RCX)
	b.put(cUp, x64.RDX)
	b.get(x64.RAX, cSrc)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(cN, x64.RAX)
	b.get(x64.RAX, cSrc)
	a.MovLoad(x64.RAX, x64.RAX, StrCount)
	b.put(cRun, x64.RAX)

	b.get(x64.RCX, cN)
	a.AddImm(x64.RCX, strHead)
	a.MovImm(x64.RDX, tagStringRC)
	b.call("@alloc")
	b.put(cNew, x64.RAX)
	b.get(x64.RDI, cNew)
	b.get(x64.RAX, cN)
	a.MovStore(x64.RDI, StrBytes, x64.RAX)
	b.get(x64.RAX, cRun)
	a.MovStore(x64.RDI, StrCount, x64.RAX)

	// Uppercasing touches a-z, lowercasing touches A-Z. Each branch writes its own loop instead of testing the direction at every slot.
	// The "[lo,hi]" test uses one unsigned comparison: subtract lo first, so anything below lo becomes a huge number and is ruled out as well.
	body := func(lo, hi byte, delta int32) {
		top := b.label()
		done := b.label()
		skip := b.label()
		a.MovImm(x64.RAX, 0)
		b.put(cI, x64.RAX)
		a.Mark(top)
		b.get(x64.RAX, cI)
		b.get(x64.RDX, cN)
		a.Cmp(x64.RAX, x64.RDX)
		a.Jcc(x64.AE, done)
		b.get(x64.RSI, cSrc)
		a.AddImm(x64.RSI, strHead)
		b.get(x64.RDX, cI)
		a.Add(x64.RSI, x64.RDX)
		b.get(x64.RDI, cNew)
		a.AddImm(x64.RDI, strHead)
		b.get(x64.RDX, cI)
		a.Add(x64.RDI, x64.RDX)
		a.MovZX8(x64.RAX, x64.RSI, 0)
		a.Mov(x64.R9, x64.RAX)
		a.AddImm(x64.R9, -int32(lo))
		a.CmpImm(x64.R9, int32(hi-lo))
		a.Jcc(x64.A, skip)
		a.AddImm(x64.RAX, delta)
		a.Mark(skip)
		a.MovStore8(x64.RDI, 0, x64.RAX)
		b.get(x64.RAX, cI)
		a.AddImm(x64.RAX, 1)
		b.put(cI, x64.RAX)
		a.Jmp(top)
		a.Mark(done)
	}
	upper := b.label()
	end := b.label()
	b.get(x64.RAX, cUp)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, upper)
	body('A', 'Z', 32) // non-zero: lowercase
	a.Jmp(end)
	a.Mark(upper)
	body('a', 'z', -32)
	a.Mark(end)
	b.get(x64.RAX, cNew)
	b.epilogue()
}

// @str_trim (rcx = text): returns rax = new text with whitespace removed from both ends.
// Whitespace means these six ASCII bytes: space, \t, \n, \v, \f, \r. The ideographic space
// (U+3000) is not among them - it is three bytes and a byte-wise scan cannot recognise it;
// that language rule is not yet settled. The head cursor pushes
// forward and the tail cursor backs off, stopping when they meet; the remaining run is handed
// whole to @str_sub, which counts the code points itself, so this is not the place to count
// again.
func strTrim(b *rt) {
	const (
		tSrc = 0
		tN   = 1
		tLo  = 2 // head cursor: first byte still kept
		tHi  = 3 // tail cursor: last byte still kept
	)
	a := b.a
	b.prologue()
	b.put(tSrc, x64.RCX)
	b.get(x64.RAX, tSrc)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(tN, x64.RAX)

	// Is the position at [rsi] whitespace? Jump to yes if so, to no otherwise. Both labels come from the caller,
	// because "yes" and "no" do opposite things in the two ends' loops.
	isSpace := func(yes, no x64.Label) {
		a.MovZX8(x64.RAX, x64.RSI, 0)
		a.CmpImm(x64.RAX, ' ')
		a.Jcc(x64.E, yes)
		a.Mov(x64.R9, x64.RAX)
		a.AddImm(x64.R9, -'\t')
		a.CmpImm(x64.R9, 4) // \t \n \v \f \r are five consecutive values
		a.Jcc(x64.BE, yes)
		a.Jmp(no)
	}

	headTop := b.label()
	headYes := b.label()
	headNo := b.label()
	headDone := b.label()
	a.MovImm(x64.RAX, 0)
	b.put(tLo, x64.RAX)
	a.Mark(headTop)
	b.get(x64.RAX, tLo)
	b.get(x64.RDX, tN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, headDone) // all whitespace: head has moved past the tail
	b.get(x64.RSI, tSrc)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, tLo)
	a.Add(x64.RSI, x64.RDX)
	isSpace(headYes, headNo)
	a.Mark(headYes) // whitespace, advance one slot
	b.get(x64.RAX, tLo)
	a.AddImm(x64.RAX, 1)
	b.put(tLo, x64.RAX)
	a.Jmp(headTop)
	a.Mark(headNo)
	a.Mark(headDone)

	tailTop := b.label()
	tailYes := b.label()
	tailNo := b.label()
	tailDone := b.label()
	b.get(x64.RAX, tN)
	a.AddImm(x64.RAX, -1)
	b.put(tHi, x64.RAX)
	a.Mark(tailTop)
	b.get(x64.RAX, tHi)
	b.get(x64.RDX, tLo)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.B, tailDone) // tail retreated past the head: nothing left between them
	b.get(x64.RSI, tSrc)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, tHi)
	a.Add(x64.RSI, x64.RDX)
	isSpace(tailYes, tailNo)
	a.Mark(tailYes) // whitespace, step back one slot
	b.get(x64.RAX, tHi)
	a.AddImm(x64.RAX, -1)
	b.put(tHi, x64.RAX)
	a.Jmp(tailTop)
	a.Mark(tailNo)
	a.Mark(tailDone)

	// The [lo, hi] slice. When everything is whitespace hi sits exactly at lo-1, so the length comes out zero and no separate branch is needed
	b.get(x64.RCX, tSrc)
	b.get(x64.RDX, tLo)
	b.get(x64.R8, tHi)
	b.get(x64.RAX, tLo)
	a.Sub(x64.R8, x64.RAX)
	a.AddImm(x64.R8, 1)
	b.call("@str_sub")
	b.epilogue()
}

// @str_rune_off (rcx = text, rdx = which code point): returns rax = the byte offset where
// that code point lies. rdx equal to the code point count is allowed and returns the total byte
// count, which is what the end bound of `s.slice(start, end)` needs. A negative or a larger
// number takes code 10031 on the spot. The one-position-at-a-time hop uses exactly the length
// decodeRune returns.
func strRuneOff(b *rt) {
	const (
		oSrc = 0
		oWan = 1 // which code point is wanted
		oRun = 2
		oI   = 3
		oOff = 4
	)
	a := b.a
	b.prologue()
	b.put(oSrc, x64.RCX)
	b.put(oWan, x64.RDX)
	bad := b.label()
	b.get(x64.RAX, oSrc)
	a.MovLoad(x64.RAX, x64.RAX, StrCount)
	b.put(oRun, x64.RAX)

	b.get(x64.RAX, oWan)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, bad)
	b.get(x64.RDX, oRun)
	a.Cmp(x64.RAX, x64.RDX) // comparing want with the code-point count
	a.Jcc(x64.A, bad)       // only positions up to "exactly the code-point count"

	a.MovImm(x64.RAX, 0)
	b.put(oI, x64.RAX)
	b.put(oOff, x64.RAX)
	top := b.label()
	done := b.label()
	a.Mark(top)
	b.get(x64.RAX, oI)
	b.get(x64.RDX, oWan)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)
	b.get(x64.RAX, oSrc)
	a.AddImm(x64.RAX, strHead)
	b.get(x64.RDX, oOff)
	a.Add(x64.RAX, x64.RDX)
	decodeRune(b) // rdi = byte length of this position, rax stays the address of that position
	b.get(x64.RAX, oOff)
	a.Add(x64.RAX, x64.RDI)
	b.put(oOff, x64.RAX)
	b.get(x64.RAX, oI)
	a.AddImm(x64.RAX, 1)
	b.put(oI, x64.RAX)
	a.Jmp(top)

	a.Mark(done)
	b.get(x64.RAX, oOff)
	b.epilogue()
	a.Mark(bad)
	b.throwWith(codeIndex, "sIndex")
	b.epilogue()
}

// @str_replace (rcx = text, rdx = old, r8 = new): returns rax = new text with the
// replacements made (s.replace). All occurrences, not only the first. An empty needle
// returns a copy unchanged - "insert something between every byte" is not defined by the
// language and no code depends on it, so not guessing is cheaper than guessing. Two passes:
// first count
// the hits and compute the result's length, then copy in one pass. The code point count is
// converted the same way: replacing one occurrence removes oldRunes and adds newRunes, and both
// counts are on hand in their own objects.
func strReplace(b *rt) {
	const (
		rSrc   = 0
		rOld   = 1
		rNew   = 2
		rN     = 3 // source bytes
		rM     = 4 // old bytes
		rR     = 5 // new bytes
		rCnt   = 6 // match count
		rI     = 7 // cursor
		rTotal = 8 // result bytes
		rRunes = 9 // result code points
		rObj   = 10
		rW     = 11 // copy destination
	)
	a := b.a
	b.prologue()
	b.put(rSrc, x64.RCX)
	b.put(rOld, x64.RDX)
	b.put(rNew, x64.R8)
	b.get(x64.RAX, rSrc)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(rN, x64.RAX)
	b.get(x64.RAX, rOld)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(rM, x64.RAX)
	b.get(x64.RAX, rNew)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(rR, x64.RAX)

	b.get(x64.RAX, rM)
	a.Test(x64.RAX, x64.RAX)
	noop := b.label()
	a.Jcc(x64.E, noop)

	// First pass counts matches; each match skips a whole old segment (so replacing "aa" in "aaa" replaces only the first one)
	a.MovImm(x64.RAX, 0)
	b.put(rCnt, x64.RAX)
	b.put(rI, x64.RAX)
	count := b.label()
	cEnd := b.label()
	a.Mark(count)
	b.get(x64.RCX, rSrc)
	b.get(x64.RDX, rOld)
	b.get(x64.R8, rI)
	b.call("@str_index")
	a.CmpImm(x64.RAX, -1)
	a.Jcc(x64.E, cEnd)
	b.get(x64.RAX, rCnt)
	a.AddImm(x64.RAX, 1)
	b.put(rCnt, x64.RAX)
	b.get(x64.RAX, rI)
	b.get(x64.RDX, rM)
	a.Add(x64.RAX, x64.RDX)
	b.put(rI, x64.RAX)
	a.Jmp(count)
	a.Mark(cEnd)

	// total bytes = source length + count * (new length - old length)
	b.get(x64.RDX, rM)
	b.get(x64.RAX, rR)
	a.Sub(x64.RDX, x64.RAX) // old - new
	a.Neg(x64.RDX)          // new - old
	b.get(x64.RAX, rCnt)
	a.Imul(x64.RAX, x64.RDX)
	b.get(x64.RDX, rN)
	a.Add(x64.RAX, x64.RDX)
	b.put(rTotal, x64.RAX)

	// same formula for code points, reading each side's code-point slot
	b.get(x64.RAX, rOld)
	a.MovLoad(x64.RAX, x64.RAX, StrCount)
	b.get(x64.RDX, rNew)
	a.MovLoad(x64.RDX, x64.RDX, StrCount)
	a.Sub(x64.RAX, x64.RDX) // old count - new count
	a.Neg(x64.RAX)
	b.get(x64.RDX, rCnt)
	a.Imul(x64.RAX, x64.RDX)
	b.get(x64.RDX, rSrc)
	a.MovLoad(x64.RDX, x64.RDX, StrCount)
	a.Add(x64.RAX, x64.RDX)
	b.put(rRunes, x64.RAX)

	b.get(x64.RCX, rTotal)
	a.AddImm(x64.RCX, strHead)
	a.MovImm(x64.RDX, tagStringRC)
	b.call("@alloc")
	b.put(rObj, x64.RAX)
	b.get(x64.RDI, rObj)
	b.get(x64.RAX, rTotal)
	a.MovStore(x64.RDI, StrBytes, x64.RAX)
	b.get(x64.RAX, rRunes)
	a.MovStore(x64.RDI, StrCount, x64.RAX)
	a.AddImm(x64.RDI, strHead)
	b.put(rW, x64.RDI)

	// Second pass copies: on an exact match copy the new segment and skip the old one, otherwise copy one byte
	a.MovImm(x64.RAX, 0)
	b.put(rI, x64.RAX)
	top := b.label()
	done := b.label()
	at := b.label()
	one := b.label()
	a.Mark(top)
	b.get(x64.RAX, rI)
	b.get(x64.RDX, rN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)
	b.get(x64.RCX, rSrc)
	b.get(x64.RDX, rOld)
	b.get(x64.R8, rI)
	b.call("@str_index")
	b.get(x64.RDX, rI)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.E, at)
	a.Jmp(one)

	a.Mark(at)
	b.get(x64.RDI, rW)
	b.get(x64.RSI, rNew)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RCX, rR)
	copyRun(b, x64.RDI, x64.RSI, x64.RCX)
	b.put(rW, x64.RDI)
	b.get(x64.RAX, rI)
	b.get(x64.RDX, rM)
	a.Add(x64.RAX, x64.RDX)
	b.put(rI, x64.RAX)
	a.Jmp(top)

	a.Mark(one)
	b.get(x64.RDI, rW)
	b.get(x64.RSI, rSrc)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, rI)
	a.Add(x64.RSI, x64.RDX)
	a.MovImm(x64.RCX, 1)
	copyRun(b, x64.RDI, x64.RSI, x64.RCX)
	b.put(rW, x64.RDI)
	b.get(x64.RAX, rI)
	a.AddImm(x64.RAX, 1)
	b.put(rI, x64.RAX)
	a.Jmp(top)

	a.Mark(done)
	b.get(x64.RAX, rObj)
	b.epilogue()

	a.Mark(noop)
	b.get(x64.RCX, rSrc)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, rN)
	b.call("@str_sub")
	b.epilogue()
}

// @str_slice (rcx = text, rdx = from code point, r8 = to code point): returns rax = the
// run, from included and to excluded. Both indices are first turned into byte offsets
// (@str_rune_off handles its own two 10031 cases, negative and past the count), then compared
// once more: an end before the start is equally out of range - the rule writes only "out of
// range is code 10031" and leaves no second rule for the reversed case, so it is treated as
// out of range here too.
func strSlice(b *rt) {
	const (
		uSrc  = 0
		uFrom = 1
		uTo   = 2
		uA    = 3 // where start lands in bytes
		uB    = 4 // where end lands in bytes
	)
	a := b.a
	b.prologue()
	b.put(uSrc, x64.RCX)
	b.put(uFrom, x64.RDX)
	b.put(uTo, x64.R8)
	reverse := b.label()

	b.get(x64.RCX, uSrc)
	b.get(x64.RDX, uFrom)
	b.call("@str_rune_off")
	b.put(uA, x64.RAX)

	b.get(x64.RCX, uSrc)
	b.get(x64.RDX, uTo)
	b.call("@str_rune_off")
	b.put(uB, x64.RAX)

	b.get(x64.RAX, uB)
	b.get(x64.RDX, uA)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.B, reverse)

	b.get(x64.RCX, uSrc)
	b.get(x64.RDX, uA)
	b.get(x64.R8, uB)
	a.Sub(x64.R8, x64.RDX)
	b.call("@str_sub")
	b.epilogue()

	a.Mark(reverse)
	b.throwWith(codeIndex, "sIndex")
	b.epilogue()
}

// @str_to_list (rcx = text, rdx = runtime type tag): returns rax = a list with one code point per
// slot. The runtime type tag comes from lowering (the numbering rule exists in one place). Each slot
// holds the code point itself, 8 bytes, moved exactly like any other list. The rule says
// that hot code reading characters at random repeatedly should convert first - after
// converting, `lst[i]` is O(1) while `s[i]` must skip from byte 0 every time.
func strToList(b *rt) {
	const (
		lSrc = 0
		lTag = 1
		lRun = 2
		lLst = 3
		lI   = 4
		lOff = 5
	)
	a := b.a
	b.prologue()
	b.put(lSrc, x64.RCX)
	b.put(lTag, x64.RDX)
	b.get(x64.RAX, lSrc)
	a.MovLoad(x64.RAX, x64.RAX, StrCount)
	b.put(lRun, x64.RAX)

	// Build the empty list by filling it one position at a time with @list_add: the "count" argument of @list_new is for literals that lay out positions directly,
	// and passing a non-zero count here would record the length first, so add would append twice (same idiom as @str_split)
	a.MovImm(x64.RCX, 0)
	b.get(x64.RDX, lTag)
	b.call("@list_new")
	b.put(lLst, x64.RAX)

	a.MovImm(x64.RAX, 0)
	b.put(lI, x64.RAX)
	b.put(lOff, x64.RAX)
	top := b.label()
	done := b.label()
	a.Mark(top)
	b.get(x64.RAX, lI)
	b.get(x64.RDX, lRun)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)
	b.get(x64.RAX, lSrc)
	a.AddImm(x64.RAX, strHead)
	b.get(x64.RDX, lOff)
	a.Add(x64.RAX, x64.RDX)
	decodeRune(b) // rsi = code point, rdi = its byte length
	// advance the cursor before calling @list_add: that call consumes rdi
	b.get(x64.RAX, lOff)
	a.Add(x64.RAX, x64.RDI)
	b.put(lOff, x64.RAX)
	b.get(x64.RCX, lLst)
	a.Mov(x64.RDX, x64.RSI)
	b.call("@list_add")
	b.get(x64.RAX, lI)
	a.AddImm(x64.RAX, 1)
	b.put(lI, x64.RAX)
	a.Jmp(top)

	a.Mark(done)
	b.get(x64.RAX, lLst)
	b.epilogue()
}

// @list_join (rcx = list<string>, rdx = separator): returns rax = the text joined out
// (text.join). The separator goes only BETWEEN elements, so none at either end. Hence
// the length count adds one separator plus the element itself for every slot, which comes out
// exactly one separator too many and is subtracted at the end. An empty handle inside the list
// takes code 10092 on the spot - join has to read its length, which is dereferencing to take a
// member or call a method.
func listJoin(b *rt) {
	const (
		jLst   = 0
		jSep   = 1
		jCnt   = 2
		jData  = 3 // data block start
		jSBC   = 4 // separator bytes
		jSRC   = 5 // separator code points
		jTotal = 6
		jRunes = 7
		jObj   = 8
		jI     = 9
		jW     = 10 // copy destination
	)
	a := b.a
	b.prologue()
	b.put(jLst, x64.RCX)
	b.put(jSep, x64.RDX)
	b.get(x64.RAX, jLst)
	a.MovLoad(x64.RAX, x64.RAX, CellLen)
	b.put(jCnt, x64.RAX)
	b.get(x64.RAX, jLst)
	a.MovLoad(x64.RAX, x64.RAX, CellData)
	b.put(jData, x64.RAX)
	b.get(x64.RAX, jSep)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(jSBC, x64.RAX)
	b.get(x64.RAX, jSep)
	a.MovLoad(x64.RAX, x64.RAX, StrCount)
	b.put(jSRC, x64.RAX)

	// Empty list: the result is empty text, not a single separator should appear
	b.get(x64.RAX, jCnt)
	a.Test(x64.RAX, x64.RAX)
	emptyList := b.label()
	nullOne := b.label()
	a.Jcc(x64.E, emptyList)

	// First pass counts length: every slot first adds one separator, then the extra one at the end is subtracted
	a.MovImm(x64.RAX, 0)
	b.put(jTotal, x64.RAX)
	b.put(jRunes, x64.RAX)

	a.MovImm(x64.RAX, 0)
	b.put(jI, x64.RAX)
	sum := b.label()
	sumEnd := b.label()
	a.Mark(sum)
	b.get(x64.RAX, jI)
	b.get(x64.RDX, jCnt)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, sumEnd)
	// handles live in positions, positions live in the data block, eight bytes per slot
	b.get(x64.RSI, jData)
	b.get(x64.RDX, jI)
	a.ShlImm(x64.RDX, 3)
	a.Add(x64.RSI, x64.RDX)
	a.MovLoad(x64.RSI, x64.RSI, 0)
	a.Test(x64.RSI, x64.RSI)
	a.Jcc(x64.E, nullOne)
	b.get(x64.RAX, jTotal)
	b.get(x64.RDX, jSBC)
	a.Add(x64.RAX, x64.RDX)
	a.MovLoad(x64.RDX, x64.RSI, StrBytes)
	a.Add(x64.RAX, x64.RDX)
	b.put(jTotal, x64.RAX)
	b.get(x64.RAX, jRunes)
	b.get(x64.RDX, jSRC)
	a.Add(x64.RAX, x64.RDX)
	a.MovLoad(x64.RDX, x64.RSI, StrCount)
	a.Add(x64.RAX, x64.RDX)
	b.put(jRunes, x64.RAX)
	b.get(x64.RAX, jI)
	a.AddImm(x64.RAX, 1)
	b.put(jI, x64.RAX)
	a.Jmp(sum)
	a.Mark(sumEnd)

	// subtract the over-counted separator
	b.get(x64.RAX, jTotal)
	b.get(x64.RDX, jSBC)
	a.Sub(x64.RAX, x64.RDX)
	b.put(jTotal, x64.RAX)
	b.get(x64.RAX, jRunes)
	b.get(x64.RDX, jSRC)
	a.Sub(x64.RAX, x64.RDX)
	b.put(jRunes, x64.RAX)

	b.get(x64.RCX, jTotal)
	a.AddImm(x64.RCX, strHead)
	a.MovImm(x64.RDX, tagStringRC)
	b.call("@alloc")
	b.put(jObj, x64.RAX)
	b.get(x64.RDI, jObj)
	b.get(x64.RAX, jTotal)
	a.MovStore(x64.RDI, StrBytes, x64.RAX)
	b.get(x64.RAX, jRunes)
	a.MovStore(x64.RDI, StrCount, x64.RAX)
	a.AddImm(x64.RDI, strHead)
	b.put(jW, x64.RDI)

	// Second pass copies: from the second slot on, add a separator first, then that slot's own text
	a.MovImm(x64.RAX, 0)
	b.put(jI, x64.RAX)
	cp := b.label()
	cpEnd := b.label()
	noSep := b.label()
	a.Mark(cp)
	b.get(x64.RAX, jI)
	b.get(x64.RDX, jCnt)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, cpEnd)
	b.get(x64.RAX, jI)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, noSep) // no separator before the first slot
	b.get(x64.RDI, jW)
	b.get(x64.RSI, jSep)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RCX, jSBC)
	copyRun(b, x64.RDI, x64.RSI, x64.RCX)
	b.put(jW, x64.RDI)
	a.Mark(noSep)
	b.get(x64.RSI, jData)
	b.get(x64.RDX, jI)
	a.ShlImm(x64.RDX, 3)
	a.Add(x64.RSI, x64.RDX)
	a.MovLoad(x64.RSI, x64.RSI, 0) // the element's own text
	b.get(x64.RDI, jW)
	a.MovLoad(x64.RCX, x64.RSI, StrBytes)
	a.AddImm(x64.RSI, strHead)
	copyRun(b, x64.RDI, x64.RSI, x64.RCX)
	b.put(jW, x64.RDI)
	b.get(x64.RAX, jI)
	a.AddImm(x64.RAX, 1)
	b.put(jI, x64.RAX)
	a.Jmp(cp)
	a.Mark(cpEnd)
	b.get(x64.RAX, jObj)
	b.epilogue()

	a.Mark(emptyList)
	a.MovImm(x64.RCX, strHead)
	a.MovImm(x64.RDX, tagStringRC)
	b.call("@alloc")
	b.put(jObj, x64.RAX)
	b.get(x64.RDI, jObj)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RDI, StrBytes, x64.RAX)
	a.MovStore(x64.RDI, StrCount, x64.RAX)
	b.get(x64.RAX, jObj)
	b.epilogue()

	a.Mark(nullOne)
	b.throwWith(codeNullRef, "sNullRef")
	b.epilogue()
}

// @list_free_strings (rcx = list<string>): returns every element (a static literal is a no-op
// through @free_guarded), then the backing data block and the list header. The compiler uses it
// for the temporary piece lists that build printed containers and JSON text in one pass; those
// pieces are either freshly allocated or static, so none is shared with another owner.
func listFreeStrings(b *rt) {
	const (
		fLst  = 0
		fN    = 1
		fData = 2
		fI    = 3
	)
	a := b.a
	b.prologue()
	b.put(fLst, x64.RCX)
	b.get(x64.RAX, fLst)
	a.MovLoad(x64.RAX, x64.RAX, CellLen)
	b.put(fN, x64.RAX)
	b.get(x64.RAX, fLst)
	a.MovLoad(x64.RAX, x64.RAX, CellData)
	b.put(fData, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(fI, x64.RAX)

	top, done := b.label(), b.label()
	a.Mark(top)
	b.get(x64.RAX, fI)
	b.get(x64.RDX, fN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)
	b.get(x64.RSI, fData)
	b.get(x64.RDX, fI)
	a.ShlImm(x64.RDX, 3)
	a.Add(x64.RSI, x64.RDX)
	a.MovLoad(x64.RCX, x64.RSI, 0)
	b.call("@free_guarded")
	b.get(x64.RAX, fI)
	a.AddImm(x64.RAX, 1)
	b.put(fI, x64.RAX)
	a.Jmp(top)

	a.Mark(done)
	b.get(x64.RCX, fData)
	b.call("@free")
	b.get(x64.RCX, fLst)
	b.call("@free")
	b.epilogue()
}

// @str_index_of (rcx = text, rdx = the needle): returns rax = the CODE POINT index of the
// first occurrence, -1 when there is none. The base is @str_index, which counts bytes; this
// index has to use the same scale as s[i] and length(s), so "how many code points are
// in the bytes before it" is counted once more (@count_runes). An empty needle matches at slot
// 0, the same sentence as @str_index.
func strIndexOf(b *rt) {
	const (
		hHay  = 0 // text
		hNeed = 1 // the segment to find
		hOff  = 2 // byte offset returned by @str_index
	)
	a := b.a
	b.prologue()
	b.put(hHay, x64.RCX)
	b.put(hNeed, x64.RDX)
	a.Xor(x64.R8, x64.R8)
	b.call("@str_index") // rcx and rdx still hold the incoming two
	minus := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, minus)
	b.put(hOff, x64.RAX)
	b.get(x64.RCX, hHay)
	a.AddImm(x64.RCX, strHead)
	b.get(x64.RDX, hOff)
	b.call("@count_runes")
	b.epilogue()

	a.Mark(minus)
	b.epilogue() // rax is already -1
}

// @str_edges (rcx = text, rdx = the run, r8 = 0 at the start / 1 at the end): returns rax =
// 1 yes / 0 no. The comparison is on bytes: text in memory IS UTF-8 and the start or
// end of a legal UTF-8 run cannot be impersonated by a continuation byte in the middle, so no
// decoding is needed. A needle longer than the whole text is simply 0; an empty needle matches
// at both ends.
func strEdges(b *rt) {
	const (
		gHay  = 0 // text
		gNeed = 1 // the segment
		gMode = 2 // 0 checks the start, 1 checks the end
		gN    = 3 // text bytes
		gM    = 4 // segment bytes
		gBase = 5 // which byte of the text to compare from
		gI    = 6 // which byte of the segment to compare to
	)
	a := b.a
	b.prologue()
	b.put(gHay, x64.RCX)
	b.put(gNeed, x64.RDX)
	b.put(gMode, x64.R8)
	b.get(x64.RAX, gHay)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(gN, x64.RAX)
	b.get(x64.RAX, gNeed)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(gM, x64.RAX)

	nope := b.label()
	ok := b.label()
	b.get(x64.RAX, gM)
	b.get(x64.RDX, gN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.A, nope) // the segment is longer, definitely not

	// Start: 0 for the front, n-m for the back
	a.Xor(x64.RAX, x64.RAX)
	b.get(x64.RCX, gMode)
	a.Test(x64.RCX, x64.RCX)
	headWay := b.label()
	a.Jcc(x64.E, headWay) // 0 means the front, RAX is already 0
	b.get(x64.RAX, gN)
	b.get(x64.RDX, gM)
	a.Sub(x64.RAX, x64.RDX)
	a.Mark(headWay)
	b.put(gBase, x64.RAX)

	a.Xor(x64.RAX, x64.RAX)
	b.put(gI, x64.RAX)
	top := b.label()
	a.Mark(top)
	b.get(x64.RAX, gI)
	b.get(x64.RDX, gM)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, ok)
	b.get(x64.RSI, gHay)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RAX, gBase)
	a.Add(x64.RSI, x64.RAX)
	b.get(x64.RAX, gI) // add the start and then stack i on
	a.Add(x64.RSI, x64.RAX)
	a.MovZX8(x64.R9, x64.RSI, 0)
	b.get(x64.RDI, gNeed)
	a.AddImm(x64.RDI, strHead)
	a.Add(x64.RDI, x64.RAX)
	a.MovZX8(x64.R10, x64.RDI, 0)
	a.Cmp(x64.R9, x64.R10)
	a.Jcc(x64.NE, nope)
	b.get(x64.RAX, gI)
	a.AddImm(x64.RAX, 1)
	b.put(gI, x64.RAX)
	a.Jmp(top)

	a.Mark(ok)
	a.MovImm(x64.RAX, 1)
	b.epilogue()
	a.Mark(nope)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()
}

// @str_pad (rcx = text, rdx = width, r8 = filler, r9 = 0 in front / 1 behind): returns rax
// = new text. The width counts code points, the same scale as `length(s)` and
// `s[i]`. Already long enough, a NEW copy is returned rather than passing the old
// handle off as new - that would let two holders dismantle one block. The filler is reused
// repeatedly and the last pass takes only as much as reaches the count, so the result has
// exactly width code points (the same rule as JavaScript's padStart). An empty filler cannot
// pad anything and also returns a fresh copy unchanged. Building the filler run uses doubling:
// one `@str_cat(cur, cur)` doubles the run per round, so a metre of padding does not re-copy
// the same bytes over and over.
func strPad(b *rt) {
	const (
		dSrc  = 0 // the original text
		dW    = 1 // width (code points)
		dPad  = 2 // the padding segment
		dMode = 3 // 0 pads at the front, 1 at the back
		dCur  = 4 // the generated padding
		dCut  = 5 // how many more code points to pad
		dOld  = 6 // the copy in hand while doubling and trimming; return a new copy and release this one
	)
	a := b.a
	b.prologue()
	b.put(dSrc, x64.RCX)
	b.put(dW, x64.RDX)
	b.put(dPad, x64.R8)
	b.put(dMode, x64.R9)

	same := b.label()
	round := b.label()
	enough := b.label()
	join := b.label()
	out := b.label()

	// code points still to pad = width - existing code points; below zero there is nothing to pad
	b.get(x64.RAX, dSrc)
	a.MovLoad(x64.RAX, x64.RAX, StrCount)
	b.get(x64.RDX, dW)
	a.Sub(x64.RDX, x64.RAX)
	a.Jcc(x64.LE, same)
	b.put(dCut, x64.RDX)
	// padding is empty text: zero code points, nothing to add
	b.get(x64.RAX, dPad)
	a.MovLoad(x64.RAX, x64.RAX, StrCount)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, same)

	// take one copy of the padding as the seed
	b.get(x64.RCX, dPad)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, dPad)
	a.MovLoad(x64.R8, x64.R8, StrBytes)
	b.call("@str_sub")
	b.put(dCur, x64.RAX)

	a.Mark(round)
	b.get(x64.RCX, dCur)
	a.MovLoad(x64.RAX, x64.RCX, StrCount)
	b.get(x64.RDX, dCut)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, enough)
	// doubling: the old copy is spent once doubled, return it now, or every round leaves one copy in flight
	b.get(x64.RAX, dCur)
	b.put(dOld, x64.RAX)
	b.get(x64.RCX, dCur)
	b.get(x64.RDX, dCur)
	b.call("@str_cat")
	b.put(dCur, x64.RAX)
	b.get(x64.RCX, dOld)
	b.call("@free")
	a.Jmp(round)

	// trim: how many bytes the first dCut code points occupy, take that slice (the long one is then spent)
	a.Mark(enough)
	b.get(x64.RCX, dCur)
	b.get(x64.RDX, dCut)
	b.call("@str_rune_off")
	b.put(dW, x64.RAX)
	b.get(x64.RAX, dCur)
	b.put(dOld, x64.RAX)
	b.get(x64.RCX, dCur)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, dW)
	b.call("@str_sub")
	b.put(dCur, x64.RAX)
	b.get(x64.RCX, dOld)
	b.call("@free")
	a.Jmp(join)

	// nothing to pad: copy the original text and return it (do not hand over the old handle); the two concat steps below are unrelated to this case
	a.Mark(same)
	b.get(x64.RCX, dSrc)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, dSrc)
	a.MovLoad(x64.R8, x64.R8, StrBytes)
	b.call("@str_sub")
	a.Jmp(out)

	a.Mark(join)
	b.get(x64.RAX, dMode)
	a.Test(x64.RAX, x64.RAX)
	head := b.label()
	a.Jcc(x64.E, head) // 0 pads at the front: padding comes first
	b.get(x64.RCX, dSrc)
	b.get(x64.RDX, dCur)
	b.call("@str_cat")
	b.put(dOld, x64.RAX)
	b.get(x64.RCX, dCur)
	b.call("@free")
	b.get(x64.RAX, dOld)
	a.Jmp(out)
	a.Mark(head)
	b.get(x64.RCX, dCur)
	b.get(x64.RDX, dSrc)
	b.call("@str_cat")
	b.put(dOld, x64.RAX)
	b.get(x64.RCX, dCur)
	b.call("@free")
	b.get(x64.RAX, dOld)
	a.Mark(out)
	b.epilogue()
}

// @str_rindex (rcx = text, rdx = the needle): returns rax = the CODE POINT index of the
// last occurrence, -1 when there is none. Comparison starts at the last position where the
// needle still fits and walks backwards, so the first hit is the answer - which means an empty
// needle matches at slot 0, the same rule as index_of. The returned index must use the same
// ruler as s[i] and length(s), so the matched byte offset is converted by counting the code
// points before it (@count_runes).
func strRIndex(b *rt) {
	const (
		rHay  = 0
		rNeed = 1
		rN    = 2 // text bytes
		rM    = 3 // segment bytes
		rI    = 4 // current start (walks from n-m down to -1)
	)
	a := b.a
	b.prologue()
	b.put(rHay, x64.RCX)
	b.put(rNeed, x64.RDX)
	b.get(x64.RAX, rHay)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(rN, x64.RAX)
	b.get(x64.RAX, rNeed)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(rM, x64.RAX)

	none := b.label()
	b.get(x64.RAX, rM)
	b.get(x64.RDX, rN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.A, none) // segment longer than the whole text

	b.get(x64.RAX, rN)
	b.get(x64.RDX, rM)
	a.Sub(x64.RAX, x64.RDX)
	b.put(rI, x64.RAX)

	top, hit, miss, found := b.label(), b.label(), b.label(), b.label()
	a.Mark(top)
	b.get(x64.RAX, rI)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, none) // signed: going below zero gives -1
	b.get(x64.RSI, rHay)
	a.AddImm(x64.RSI, strHead)
	a.Add(x64.RSI, x64.RAX)
	b.get(x64.RDI, rNeed)
	a.AddImm(x64.RDI, strHead)
	b.get(x64.R9, rM)
	a.Mark(hit)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, found)
	a.MovZX8(x64.R10, x64.RSI, 0)
	a.MovZX8(x64.R11, x64.RDI, 0)
	a.Cmp(x64.R10, x64.R11)
	a.Jcc(x64.NE, miss)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.R9, -1)
	a.Jmp(hit)

	a.Mark(found)
	b.get(x64.RCX, rHay)
	a.AddImm(x64.RCX, strHead)
	b.get(x64.RDX, rI)
	b.call("@count_runes")
	b.epilogue()

	a.Mark(miss)
	b.get(x64.RAX, rI)
	a.AddImm(x64.RAX, -1)
	b.put(rI, x64.RAX)
	a.Jmp(top)

	a.Mark(none)
	a.MovImm(x64.RAX, -1)
	b.epilogue()
}

// trimOneSide is the section shared by the two one-sided spellings: while that end is
// whitespace, push in (or back off), then hand the remaining run to @str_sub, which counts the
// code points itself. Whitespace means the same five ASCII bytes plus space as trim.
func trimOneSide(b *rt, fromHead bool) {
	const (
		tSrc = 0
		tN   = 1
		tLo  = 2 // first byte still kept
		tHi  = 3 // last byte still kept
	)
	a := b.a
	b.prologue()
	b.put(tSrc, x64.RCX)
	b.get(x64.RAX, tSrc)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(tN, x64.RAX)

	isSpace := func(yes, no x64.Label) {
		a.MovZX8(x64.RAX, x64.RSI, 0)
		a.CmpImm(x64.RAX, ' ')
		a.Jcc(x64.E, yes)
		a.Mov(x64.R9, x64.RAX)
		a.AddImm(x64.R9, -'\t')
		a.CmpImm(x64.R9, 4) // \t \n \v \f \r are five consecutive values
		a.Jcc(x64.BE, yes)
		a.Jmp(no)
	}

	if fromHead {
		a.Xor(x64.RAX, x64.RAX)
		b.put(tLo, x64.RAX)
		top, yes, no, done := b.label(), b.label(), b.label(), b.label()
		a.Mark(top)
		b.get(x64.RAX, tLo)
		b.get(x64.RDX, tN)
		a.Cmp(x64.RAX, x64.RDX)
		a.Jcc(x64.AE, done) // all whitespace: already past the tail
		b.get(x64.RSI, tSrc)
		a.AddImm(x64.RSI, strHead)
		b.get(x64.RDX, tLo)
		a.Add(x64.RSI, x64.RDX)
		isSpace(yes, no)
		a.Mark(yes)
		b.get(x64.RAX, tLo)
		a.AddImm(x64.RAX, 1)
		b.put(tLo, x64.RAX)
		a.Jmp(top)
		a.Mark(no)
		a.Mark(done)
		// the remaining slice: from lo to the end
		b.get(x64.RCX, tSrc)
		b.get(x64.RDX, tLo)
		b.get(x64.R8, tN)
		b.get(x64.RAX, tLo)
		a.Sub(x64.R8, x64.RAX)
		b.call("@str_sub")
		b.epilogue()
		return
	}

	// Only the tail side: hi starts at the last byte and steps back over whitespace
	b.get(x64.RAX, tN)
	a.AddImm(x64.RAX, -1)
	b.put(tHi, x64.RAX)
	b.put(tLo, x64.RAX) // for empty text hi is -1, lo follows at -1 too, so the length computes as zero
	top, yes, no, done := b.label(), b.label(), b.label(), b.label()
	a.Mark(top)
	b.get(x64.RAX, tHi)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, done) // signed: with all whitespace it retreats to -1
	b.get(x64.RSI, tSrc)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDX, tHi)
	a.Add(x64.RSI, x64.RDX)
	isSpace(yes, no)
	a.Mark(yes)
	b.get(x64.RAX, tHi)
	a.AddImm(x64.RAX, -1)
	b.put(tHi, x64.RAX)
	a.Jmp(top)
	a.Mark(no)
	a.Mark(done)
	b.get(x64.RCX, tSrc)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, tHi)
	a.AddImm(x64.R8, 1)
	b.call("@str_sub")
	b.epilogue()
}

// @str_trim_head (rcx = text): remove whitespace on the head side only.
func strTrimHead(b *rt) { trimOneSide(b, true) }

// @str_trim_tail (rcx = text): remove whitespace on the tail side only.
func strTrimTail(b *rt) { trimOneSide(b, false) }

// @str_repeat (rcx = text, rdx = count): returns rax = new text with that run laid out
// count times. A count that is not positive returns empty text - the same answer as
// "repeat zero times" - and throws nothing. Joining goes through @str_cat: every step is a new
// block, the previous intermediate is returned as soon as it is handed over, leaving no ledger.
// The accumulated run doubles when the remainder allows it (O(n)), otherwise one copy is added;
// a byte-count overflow before doubling throws code 10013. Code point and byte counts are both
// computed by @str_cat and not counted a second time here.
func strRepeat(b *rt) {
	const (
		pSrc = 0
		pK   = 1 // copies still to arrange
		pAcc = 2
		pNew = 3
		pN   = 4 // copies already arranged in the base
		pOld = 5 // copies in the base before doubling (the number added this round)
	)
	a := b.a
	b.prologue()
	b.put(pSrc, x64.RCX)
	b.put(pK, x64.RDX)

	empty, loop, double, single, done, tooBig := b.label(), b.label(), b.label(), b.label(), b.label(), b.label()
	b.get(x64.RAX, pK)
	a.CmpImm(x64.RAX, 1)
	a.Jcc(x64.L, empty) // zero or negative copies: return one empty copy directly
	b.get(x64.RCX, pSrc)
	a.Xor(x64.RDX, x64.RDX)
	b.get(x64.R8, pSrc)
	a.MovLoad(x64.R8, x64.R8, StrBytes)
	b.call("@str_sub") // copy one first as the base, never hand over the incoming handle
	b.put(pAcc, x64.RAX)
	a.MovImm(x64.RAX, 1)
	b.put(pN, x64.RAX)
	b.get(x64.RAX, pK)
	a.AddImm(x64.RAX, -1)
	b.put(pK, x64.RAX)
	a.Mark(loop)
	b.get(x64.RAX, pK)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, done)
	// when more remain than are already there, double the whole base: repeated appending is O(n^2), doubling is O(n).
	b.get(x64.RAX, pK)
	b.get(x64.RDX, pN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.GE, double)
	a.Jmp(single)
	a.Mark(double)
	b.get(x64.RAX, pN)
	b.put(pOld, x64.RAX) // copies before doubling: that is how many were added this round
	b.get(x64.RAX, pAcc)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	// stop byte-count wraparound before doubling: past 2^62 another multiply by two loses the requested size.
	// CmpImm takes only 32 bits, so the bound must first go into a register.
	a.MovImm(x64.RDX, 1<<62)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.GE, tooBig)
	b.get(x64.RCX, pAcc)
	b.get(x64.RDX, pAcc)
	b.call("@str_cat")
	b.put(pNew, x64.RAX)
	b.get(x64.RCX, pAcc)
	b.call("@free")
	b.get(x64.RAX, pNew)
	b.put(pAcc, x64.RAX)
	b.get(x64.RAX, pN)
	a.Add(x64.RAX, x64.RAX)
	b.put(pN, x64.RAX) // copies in the base doubled
	b.get(x64.RAX, pK)
	b.get(x64.RDX, pOld)
	a.Sub(x64.RAX, x64.RDX)
	b.put(pK, x64.RAX) // remaining copies reduced by what this round added
	a.Jmp(loop)
	a.Mark(single)
	// pK < pN: the base already holds pN copies, so its first pK copies are exactly the
	// ones still missing. Append that prefix in one allocation. Appending one copy per
	// round made a non-power-of-two count quadratic: repeat(100000) allocated gigabytes
	// and repeat(600000) ran out of memory.
	b.get(x64.R8, pK)
	b.get(x64.R9, pSrc)
	a.MovLoad(x64.R9, x64.R9, StrBytes)
	a.Imul(x64.R8, x64.R9) // bytes in the missing prefix
	b.get(x64.RCX, pAcc)
	a.Xor(x64.RDX, x64.RDX)
	b.call("@str_sub")
	b.put(pNew, x64.RAX) // the missing prefix as its own block
	b.get(x64.RCX, pAcc)
	b.get(x64.RDX, pNew)
	b.call("@str_cat")
	b.put(pOld, x64.RAX) // the enlarged base
	b.get(x64.RCX, pAcc)
	b.call("@free")
	b.get(x64.RCX, pNew)
	b.call("@free")
	b.get(x64.RAX, pOld)
	b.put(pAcc, x64.RAX)
	b.get(x64.RDX, pN)
	b.get(x64.RAX, pK)
	a.Add(x64.RDX, x64.RAX)
	b.put(pN, x64.RDX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(pK, x64.RAX) // nothing left
	a.Jmp(loop)

	a.Mark(done)
	b.get(x64.RAX, pAcc)
	b.epilogue()

	a.Mark(tooBig)
	b.get(x64.RCX, pAcc)
	b.call("@free")
	b.throwWith(codeRange, "sRange")
	b.epilogue()

	a.Mark(empty)
	b.get(x64.RCX, pSrc)
	a.Xor(x64.RDX, x64.RDX)
	a.Xor(x64.R8, x64.R8)
	b.call("@str_sub")
	b.epilogue()
}

// @str_to_bytes (rcx = text): returns rax = `bytes`, one byte per slot.
// This used to return `list<byte>`: each slot's 8 bytes holding
// the byte itself, with no re-encoding since text is already UTF-8. As `bytes` the body is
// simply that contiguous run, one byte per slot, so a 5.6 MB text goes from a 45 MB container
// to a 5.6 MB block. Empty text returns an empty block, with no new code.
func strToBytes(b *rt) {
	const (
		ySrc = 0
		yN   = 1
		yOut = 2
	)
	a := b.a
	b.prologue()
	b.put(ySrc, x64.RCX)
	b.get(x64.RAX, ySrc)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(yN, x64.RAX)

	b.get(x64.RCX, yN)
	b.call("@bytes_new")
	b.put(yOut, x64.RAX)

	// copy byte by byte: the side with empty length ends first, and that loop is shaped as "copy one, then count one"
	b.get(x64.RCX, yN)
	a.Test(x64.RCX, x64.RCX)
	done := b.label()
	a.Jcc(x64.E, done)
	b.get(x64.RSI, ySrc)
	a.AddImm(x64.RSI, strHead)
	b.get(x64.RDI, yOut)
	a.AddImm(x64.RDI, BytesBody)
	top := b.label()
	a.Mark(top)
	a.MovZX8(x64.RAX, x64.RSI, 0)
	a.MovStore8(x64.RDI, 0, x64.RAX)
	a.AddImm(x64.RSI, 1)
	a.AddImm(x64.RDI, 1)
	a.AddImm(x64.RCX, -1)
	a.Jcc(x64.NE, top)
	a.Mark(done)

	b.get(x64.RAX, yOut)
	b.epilogue()
}

// @bytes_str (rcx = bytes): returns rax = that run of bytes as text, taking code 10044 on
// the spot when it is not valid UTF-8. The earlier version collected the low eight
// bits of each 8-byte slot into a new text and validated afterwards; as `bytes` the body is
// already a contiguous run, so all three steps are ready-made: @utf8_ok validates, @count_runes
// counts, @str_wrap builds. When validation fails the block has not been created yet, so
// nothing has to be returned - previously it was "fill, then validate, then return the block
// just filled and throw".
func bytesToStr(b *rt) {
	const (
		qSrc = 0
		qN   = 1
	)
	a := b.a
	b.prologue()
	b.put(qSrc, x64.RCX)
	b.get(x64.RAX, qSrc)
	a.MovLoad(x64.RAX, x64.RAX, BytesLen)
	b.put(qN, x64.RAX)

	bad := b.label()
	b.get(x64.RCX, qSrc)
	a.AddImm(x64.RCX, BytesBody)
	b.get(x64.RDX, qN)
	b.call("@utf8_ok")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, bad)

	b.get(x64.RCX, qSrc)
	a.AddImm(x64.RCX, BytesBody)
	b.get(x64.RDX, qN)
	b.call("@count_runes") // rax = code-point count, the slot @str_wrap wants
	a.Mov(x64.R8, x64.RAX)
	b.get(x64.RCX, qSrc)
	a.AddImm(x64.RCX, BytesBody)
	b.get(x64.RDX, qN)
	b.call("@str_wrap")
	b.epilogue()

	a.Mark(bad)
	b.throwWith(codeNotUTF8, "sNotUTF8")
}

// @str_json_escape (rcx = text): returns rax = the escaped new text
// (text.escape_json). Only the ASCII band is handled: `"`, `\` and the control characters. Of
// the control characters, \b \t \n \f \r take the two-character short form and every other one
// is written `\u00XX`. All other bytes pass through: UTF-8 continuation bytes are >= 0x80 and
// cannot collide with those byte values, so a byte-wise scan cannot cut into a multi-byte
// character (the same reasoning as the note at the top of this file). Chinese is not written as
// \uXXXX: JSON allows UTF-8 directly inside a string, and converting it would only make it
// harder to read. Both passes apply the same test. The first counts only two numbers: how many
// bytes go out and how many of them are copied continuation bytes (a text object is one block
// of "byte count + code point count + the whole body", so the size must be known before writing
// - the same craft as @str_trim and @str_replace). The code point count is the difference of
// those two: every character produced by escaping is ASCII and counts as one code point, each
// copied whole byte counts as one, and only continuation bytes do not.
func strJsonEscape(b *rt) {
	const (
		jSrc  = 0 // original text
		jN    = 1 // its byte length
		jI    = 2 // which byte has been read
		jOut  = 3 // bytes emitted
		jCont = 4 // continuation bytes copied out
		jNew  = 5 // new text
		jW    = 6 // which slot is being written
	)
	a := b.a
	b.prologue()
	b.put(jSrc, x64.RCX)
	b.get(x64.RAX, jSrc)
	a.MovLoad(x64.RAX, x64.RAX, StrBytes)
	b.put(jN, x64.RAX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(jI, x64.RAX)
	b.put(jOut, x64.RAX)
	b.put(jCont, x64.RAX)

	// byteInto loads the byte at position jI into the requested register; rsi and rdx are this section's cursors.
	byteInto := func(dst int) {
		b.get(x64.RSI, jSrc)
		a.AddImm(x64.RSI, strHead)
		b.get(x64.RDX, jI)
		a.Add(x64.RSI, x64.RDX)
		a.MovZX8(dst, x64.RSI, 0)
	}
	// addN adds a number to jOut (every position escaped is one code point, no extra bookkeeping needed).
	addN := func(n int32) {
		b.get(x64.RAX, jOut)
		a.AddImm(x64.RAX, n)
		b.put(jOut, x64.RAX)
	}

	// 1) First pass: count lengths.
	top, done, ctrl, two, six, copied, adv := b.label(), b.label(), b.label(), b.label(), b.label(), b.label(), b.label()
	a.Mark(top)
	b.get(x64.RAX, jI)
	b.get(x64.RDX, jN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done)
	byteInto(x64.RAX)
	a.CmpImm(x64.RAX, 0x20)
	a.Jcc(x64.L, ctrl)
	a.CmpImm(x64.RAX, '"')
	a.Jcc(x64.E, two)
	a.CmpImm(x64.RAX, '\\')
	a.Jcc(x64.E, two)
	a.Jmp(copied)

	a.Mark(ctrl) // 0x08 0x09 0x0A 0x0C 0x0D use the short form, other control characters take six characters
	a.CmpImm(x64.RAX, '\b')
	a.Jcc(x64.E, two)
	a.CmpImm(x64.RAX, '\t')
	a.Jcc(x64.E, two)
	a.CmpImm(x64.RAX, '\n')
	a.Jcc(x64.E, two)
	a.CmpImm(x64.RAX, '\f')
	a.Jcc(x64.E, two)
	a.CmpImm(x64.RAX, '\r')
	a.Jcc(x64.E, two)
	a.Jmp(six)

	a.Mark(two)
	addN(2)
	a.Jmp(adv)
	a.Mark(six)
	addN(6)
	a.Jmp(adv)

	a.Mark(copied) // one slot copied through: one byte, which may be a code point or a continuation byte
	addN(1)
	byteInto(x64.RAX)
	b.get(x64.RDX, jCont)
	a.AndImm(x64.RAX, leadMask)
	a.CmpImm(x64.RAX, contByte)
	a.Jcc(x64.NE, adv)
	a.AddImm(x64.RDX, 1)
	b.put(jCont, x64.RDX)

	a.Mark(adv)
	b.get(x64.RAX, jI)
	a.AddImm(x64.RAX, 1)
	b.put(jI, x64.RAX)
	a.Jmp(top)
	a.Mark(done)

	// 2) Build the block: put byte count and code-point count in the first two slots, zero all cursors, then run the second pass.
	b.get(x64.RCX, jOut)
	a.AddImm(x64.RCX, strHead)
	a.MovImm(x64.RDX, tagStringRC)
	b.call("@alloc")
	b.put(jNew, x64.RAX)
	b.get(x64.RAX, jOut)
	a.Mov(x64.RDX, x64.RAX)
	b.get(x64.R8, jCont)
	a.Sub(x64.RDX, x64.R8) // code-point count = byte count - continuation byte count
	b.get(x64.RDI, jNew)
	a.MovStore(x64.RDI, StrBytes, x64.RAX)
	a.MovStore(x64.RDI, 8, x64.RDX)
	a.Xor(x64.RAX, x64.RAX)
	b.put(jI, x64.RAX)
	b.put(jW, x64.RAX)

	// putCh writes the byte in rax, advances the cursor one position; rax is dead afterwards.
	putCh := func() {
		b.get(x64.RDI, jNew)
		b.get(x64.RDX, jW)
		a.AddImm(x64.RDI, strHead)
		a.Add(x64.RDI, x64.RDX)
		a.MovStore8(x64.RDI, 0, x64.RAX)
		b.get(x64.RAX, jW)
		a.AddImm(x64.RAX, 1)
		b.put(jW, x64.RAX)
	}
	// hexCh writes the value 0-15 in rax as one hex digit.
	hexCh := func() {
		letter, past := b.label(), b.label()
		a.CmpImm(x64.RAX, 10)
		a.Jcc(x64.B, letter)
		a.AddImm(x64.RAX, 'a'-10)
		a.Jmp(past)
		a.Mark(letter)
		a.AddImm(x64.RAX, '0')
		a.Mark(past)
	}

	// 3) Second pass: write out by the same tests. The byte stays in r8 - putCh borrows rax, rdx and rdi.
	top2, done2, ctrl2, esc2, adv2 := b.label(), b.label(), b.label(), b.label(), b.label()
	letB, letT, letN, letF, letR := b.label(), b.label(), b.label(), b.label(), b.label()
	a.Mark(top2)
	b.get(x64.RAX, jI)
	b.get(x64.RDX, jN)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.AE, done2)
	byteInto(x64.R8)
	a.Mov(x64.RAX, x64.R8)
	a.CmpImm(x64.RAX, 0x20)
	a.Jcc(x64.L, ctrl2)
	a.Mov(x64.RAX, x64.R8)
	a.CmpImm(x64.RAX, '"')
	a.Jcc(x64.E, esc2)
	a.Mov(x64.RAX, x64.R8)
	a.CmpImm(x64.RAX, '\\')
	a.Jcc(x64.E, esc2)
	a.Mov(x64.RAX, x64.R8)
	putCh() // copy through
	a.Jmp(adv2)

	a.Mark(esc2) // `"` and `\`: backslash plus the character itself
	a.MovImm(x64.RAX, '\\')
	putCh()
	a.Mov(x64.RAX, x64.R8)
	putCh()
	a.Jmp(adv2)

	a.Mark(ctrl2)
	a.CmpImm(x64.R8, '\b')
	a.Jcc(x64.E, letB)
	a.CmpImm(x64.R8, '\t')
	a.Jcc(x64.E, letT)
	a.CmpImm(x64.R8, '\n')
	a.Jcc(x64.E, letN)
	a.CmpImm(x64.R8, '\f')
	a.Jcc(x64.E, letF)
	a.CmpImm(x64.R8, '\r')
	a.Jcc(x64.E, letR)
	// the six-character form: \u00XX.
	a.MovImm(x64.RAX, '\\')
	putCh()
	a.MovImm(x64.RAX, 'u')
	putCh()
	a.MovImm(x64.RAX, '0')
	putCh()
	a.MovImm(x64.RAX, '0')
	putCh()
	a.Mov(x64.RAX, x64.R8)
	a.ShrImm(x64.RAX, 4)
	a.AndImm(x64.RAX, 15)
	hexCh()
	putCh()
	a.Mov(x64.RAX, x64.R8)
	a.AndImm(x64.RAX, 15)
	hexCh()
	putCh()
	a.Jmp(adv2)

	// the five short forms: backslash plus that letter, the letter decided by the comparison result.
	a.Mark(letB)
	a.MovImm(x64.RAX, '\\')
	putCh()
	a.MovImm(x64.RAX, 'b')
	putCh()
	a.Jmp(adv2)
	a.Mark(letT)
	a.MovImm(x64.RAX, '\\')
	putCh()
	a.MovImm(x64.RAX, 't')
	putCh()
	a.Jmp(adv2)
	a.Mark(letN)
	a.MovImm(x64.RAX, '\\')
	putCh()
	a.MovImm(x64.RAX, 'n')
	putCh()
	a.Jmp(adv2)
	a.Mark(letF)
	a.MovImm(x64.RAX, '\\')
	putCh()
	a.MovImm(x64.RAX, 'f')
	putCh()
	a.Jmp(adv2)
	a.Mark(letR)
	a.MovImm(x64.RAX, '\\')
	putCh()
	a.MovImm(x64.RAX, 'r')
	putCh()

	a.Mark(adv2)
	b.get(x64.RAX, jI)
	a.AddImm(x64.RAX, 1)
	b.put(jI, x64.RAX)
	a.Jmp(top2)
	a.Mark(done2)
	b.get(x64.RAX, jNew)
	b.epilogue()
}
