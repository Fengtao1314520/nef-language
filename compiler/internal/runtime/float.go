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

// float.go implements @put_float: print a double as the shortest roundtripping decimal that
// always carries a decimal point. The steps follow the two value-by-value verified
// implementations in internal/rtfloat, only the fixed-width binary big integer becomes an array
// of "nine decimal digits per slot": with the value and both endpoints expanded once into
// decimal, the digit-counting loop is pure decimal work - truncate, look at the next digit,
// compare - with not one multi-word multiply. 1) Expand the value and its two endpoints into
// decimal arrays (K x 2^J: for J >= 0 multiply by 2 and record power 0; for J < 0 multiply by 5
// and record J). 2) Try p from 1 to 17: take the first p digits, round them
// nearest/ties-to-even, compare against both endpoints, and the first that lands inside the
// interval is the answer - that test IS the "typed back it is still the same number"
// requirement. 3) Place the decimal point by digit count and power and hand it to @write. Every
// number uses the same representation: a four-slot control block of [array start, slots used,
// decimal digits, power of ten of the lowest digit]. Comparing first asks which magnitude the
// leading digit occupies (digits + power); only within the same magnitude do the digits compare
// from the top, the shorter side padded with zeroes. The key endpoint case: when v is an exact
// power of two, its lower neighbour is only half an ulp away, so the lower end must be computed
// as (4m-1) x 2^(e-2). That case was found during the value-by-value comparison against the Go
// implementations, and the same branch is kept here.
package runtime

import (
	"encoding/binary"

	"neflang.org/nf/internal/x64"
)

// The big-integer shape: one slot holds nine decimal digits. The widest number is 2^-1074
// expanded into decimal (around 768 digits), and 110 slots leave it room to grow several times
// over, with headroom kept for carries.
const (
	limbBase = 1000000000
	limbN    = 110

	cPtr  = 0  // control block: start of the digit array
	cNL   = 8  // number of slots used
	cND   = 16 // total decimal digits
	cTail = 24 // power of ten of the lowest digit
	ctlSz = 32
)

// The names of this branch's buffers. They are cells of each thread's state block -
// runtime.go's stateCells lists their sizes and starts - and the static data segment holds no
// buffer of this branch any more.
const (
	bufV   = "fV"
	bufLo  = "fLo"
	bufHi  = "fHi"
	bufC   = "fC"
	bufOut = "fOut"
	ctlV   = "fCtlV"
	ctlLo  = "fCtlLo"
	ctlHi  = "fCtlHi"
	ctlC   = "fCtlC"
)

// Those names are cells of each thread's state block (stateCells gives their sizes and
// starts); the static data segment holds no buffer of this branch any more.

// @f_mul (rcx = array, rdx = slots, r8 = multiplier): multiply the whole run by a small
// integer, appending a slot at the tail when there is a carry, and return rax = the new slot
// count. The largest multiplier is 2^29 and a slot is under 10^9, so the product stays well
// below the 64-bit bound and ordinary multiplication is enough.
func fMul(b *rt) {
	a := b.a
	b.prologue()
	a.Mov(x64.RSI, x64.RCX) // cursor
	a.Mov(x64.R10, x64.RDX) // limbs remaining
	a.Mov(x64.R9, x64.RDX)  // total limbs, needed on return
	a.Mov(x64.RDI, x64.R8)  // multiplier
	a.MovImm(x64.R8, limbBase)
	a.Xor(x64.R11, x64.R11) // carry
	top := b.label()
	done := b.label()
	fin := b.label()
	a.Mark(top)
	a.Test(x64.R10, x64.R10)
	a.Jcc(x64.E, done)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	a.Imul(x64.RAX, x64.RDI)
	a.Add(x64.RAX, x64.R11)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.R8) // quotient is the new carry, remainder is this limb's value
	a.MovStore(x64.RSI, 0, x64.RDX)
	a.Mov(x64.R11, x64.RAX)
	a.AddImm(x64.RSI, 8)
	a.AddImm(x64.R10, -1)
	a.Jmp(top)
	a.Mark(done)
	a.Mov(x64.RAX, x64.R9)
	a.Test(x64.R11, x64.R11)
	a.Jcc(x64.E, fin)
	a.MovStore(x64.RSI, 0, x64.R11)
	a.AddImm(x64.RAX, 1)
	a.Mark(fin)
	b.epilogue()
}

// @f_hi (rcx = array, rdx = slots, r8 = how many digits to drop): returns rax = the number
// left after dropping, rdx = whether the dropped part held anything (1 yes, 0 all zeroes).
// Dividing by 10^m is not a real division: with m = 9*wl + wr, whole slots are discarded first
// and one slot is divided by 10^wr. Horner accumulates only the slots above wl and finally
// multiplies by 10^(9-wr) to re-attach that slot's high digits, which keeps every intermediate
// a prefix of the quotient - never larger than the quotient itself, so it fits in 18 digits.
func fHi(b *rt) {
	const (
		sPtr  = 0
		sNL   = 1
		sM    = 2
		sWL   = 3
		sWR   = 4
		sPowW = 5
		sPowL = 6
		sHi   = 7
		sLo   = 8
		sNZ   = 9
	)
	a := b.a
	b.prologue()
	b.put(sPtr, x64.RCX)
	b.put(sNL, x64.RDX)
	b.put(sM, x64.R8)
	a.MovImm(x64.R8, 9)
	b.get(x64.RAX, sM)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.R8) // quotient is the count of whole limbs, remainder is the number of digits to discard within that limb
	b.put(sWL, x64.RAX)
	b.put(sWR, x64.RDX)
	// 10^wr, and 10^(9-wr) = the upper bound of one limb divided by it
	a.MovImm(x64.RAX, 1)
	b.put(sPowW, x64.RAX)
	b.get(x64.RCX, sWR)
	a.MovImm(x64.R8, 10)
	pw := b.label()
	pwd := b.label()
	a.Mark(pw)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, pwd)
	b.get(x64.RAX, sPowW)
	a.Imul(x64.RAX, x64.R8)
	b.put(sPowW, x64.RAX)
	a.AddImm(x64.RCX, -1)
	a.Jmp(pw)
	a.Mark(pwd)
	a.MovImm(x64.RAX, limbBase)
	b.get(x64.R8, sPowW)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.R8)
	b.put(sPowL, x64.RAX)
	// split the limb where we stopped: the high part joins the quotient, the low part feeds the "any nonzero content" flag
	b.get(x64.RSI, sPtr)
	b.get(x64.RAX, sWL)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RSI, x64.RAX)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	b.get(x64.R8, sPowW)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.R8)
	b.put(sHi, x64.RAX)
	b.put(sLo, x64.RDX)
	a.Xor(x64.R11, x64.R11)
	a.Test(x64.RDX, x64.RDX)
	lo := b.label()
	a.Jcc(x64.E, lo)
	a.MovImm(x64.R11, 1)
	a.Mark(lo)
	// whether anything nonzero was discarded with the whole limbs
	b.get(x64.RSI, sPtr)
	b.get(x64.RCX, sWL)
	low := b.label()
	lowd := b.label()
	set := b.label()
	a.Mark(low)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, lowd)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, set)
	a.AddImm(x64.RSI, 8)
	a.AddImm(x64.RCX, -1)
	a.Jmp(low)
	a.Mark(set)
	a.MovImm(x64.R11, 1)
	a.Mark(lowd)
	b.put(sNZ, x64.R11)
	// Horner over limbs above wl, then multiply by 10^(9-wr) to join the high part of that limb
	b.get(x64.RSI, sPtr)
	b.get(x64.RAX, sNL)
	a.AddImm(x64.RAX, -1)
	a.Mov(x64.RCX, x64.RAX) // which limb we are at
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RSI, x64.RAX)
	b.get(x64.R10, sWL)
	a.Xor(x64.R9, x64.R9)
	hn := b.label()
	hnd := b.label()
	a.Mark(hn)
	a.Cmp(x64.RCX, x64.R10)
	a.Jcc(x64.LE, hnd)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	a.MovImm(x64.R8, limbBase)
	a.Imul(x64.R9, x64.R8)
	a.Add(x64.R9, x64.RAX)
	a.AddImm(x64.RSI, -8)
	a.AddImm(x64.RCX, -1)
	a.Jmp(hn)
	a.Mark(hnd)
	b.get(x64.R8, sPowL)
	a.Imul(x64.R9, x64.R8)
	b.get(x64.RAX, sHi)
	a.Add(x64.R9, x64.RAX)
	a.Mov(x64.RAX, x64.R9)
	b.get(x64.RDX, sNZ)
	b.epilogue()
}

// @f_expand (rcx = control block, rdx = coefficient K, r8 = power of two J, possibly
// negative): expand K x 2^J into decimal and fill slot count, digit count and power into the
// control block. Multiplication happens just over a thousand times at most, so one slot at a
// time would be too slow: with base 5 multiply by 5^9 at a time, with base 2 multiply by 2^29,
// and the remainder by the base once - both stay inside the safe range of "one slot times a
// small integer".
func fExpand(b *rt) {
	const (
		xCtl  = 0
		xK    = 1
		xJ    = 2
		xPtr  = 3
		xNL   = 4
		xN    = 5
		xNeg  = 6
		xBase = 7
		xStep = 8
		xBig  = 9
		xOut  = 10
		xIn   = 11
		xND   = 12
		xTail = 13
	)
	a := b.a
	b.prologue()
	b.put(xCtl, x64.RCX)
	b.put(xK, x64.RDX)
	b.put(xJ, x64.R8)
	b.get(x64.RAX, xCtl)
	a.MovLoad(x64.RAX, x64.RAX, cPtr)
	b.put(xPtr, x64.RAX)
	// expand K into three limbs: nine digits each, so even 2^54 fits
	b.get(x64.RSI, xPtr)
	b.get(x64.R9, xK)
	a.MovImm(x64.R8, limbBase)
	a.MovImm(x64.RCX, 3)
	sp := b.label()
	a.Mark(sp)
	a.Mov(x64.RAX, x64.R9)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.R8)
	a.MovStore(x64.RSI, 0, x64.RDX)
	a.Mov(x64.R9, x64.RAX)
	a.AddImm(x64.RSI, 8)
	a.AddImm(x64.RCX, -1)
	a.Jcc(x64.NE, sp)
	a.MovImm(x64.RAX, 3)
	b.put(xNL, x64.RAX)
	// the sign of J also decides the base, the number of multiplies, and the power
	b.get(x64.RAX, xJ)
	a.Test(x64.RAX, x64.RAX)
	neg := b.label()
	jn := b.label()
	a.Jcc(x64.S, neg)
	a.MovImm(x64.RAX, 0)
	b.put(xNeg, x64.RAX)
	b.put(xTail, x64.RAX) // the value is already an integer: no decimal point to shift
	b.get(x64.RAX, xJ)
	b.put(xN, x64.RAX)
	a.Jmp(jn)
	a.Mark(neg)
	a.MovImm(x64.RAX, 1)
	b.put(xNeg, x64.RAX)
	b.get(x64.RAX, xJ)
	a.Neg(x64.RAX)
	b.put(xN, x64.RAX)
	b.get(x64.RAX, xJ)
	b.put(xTail, x64.RAX)
	a.Mark(jn)
	b.get(x64.RAX, xNeg)
	a.Test(x64.RAX, x64.RAX)
	two := b.label()
	bd := b.label()
	a.Jcc(x64.E, two)
	a.MovImm(x64.RAX, 5)
	b.put(xBase, x64.RAX)
	a.MovImm(x64.RAX, 9)
	b.put(xStep, x64.RAX)
	a.MovImm(x64.RAX, 1953125) // 5^9
	b.put(xBig, x64.RAX)
	a.Jmp(bd)
	a.Mark(two)
	a.MovImm(x64.RAX, 2)
	b.put(xBase, x64.RAX)
	a.MovImm(x64.RAX, 29)
	b.put(xStep, x64.RAX)
	a.MovImm(x64.RAX, 536870912) // 2^29
	b.put(xBig, x64.RAX)
	a.Mark(bd)
	b.get(x64.RAX, xN)
	b.get(x64.R8, xStep)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.R8) // batches of multiplies and the leftover single steps
	b.put(xOut, x64.RAX)
	b.put(xIn, x64.RDX)
	oTop := b.label()
	oDone := b.label()
	a.Mark(oTop)
	b.get(x64.RAX, xOut)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, oDone)
	b.get(x64.RCX, xPtr)
	b.get(x64.RDX, xNL)
	b.get(x64.R8, xBig)
	b.call("@f_mul")
	b.put(xNL, x64.RAX)
	b.get(x64.RAX, xOut)
	a.AddImm(x64.RAX, -1)
	b.put(xOut, x64.RAX)
	a.Jmp(oTop)
	a.Mark(oDone)
	iTop := b.label()
	iDone := b.label()
	a.Mark(iTop)
	b.get(x64.RAX, xIn)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, iDone)
	b.get(x64.RCX, xPtr)
	b.get(x64.RDX, xNL)
	b.get(x64.R8, xBase)
	b.call("@f_mul")
	b.put(xNL, x64.RAX)
	b.get(x64.RAX, xIn)
	a.AddImm(x64.RAX, -1)
	b.put(xIn, x64.RAX)
	a.Jmp(iTop)
	a.Mark(iDone)
	// scan down from the highest limb for the first nonzero one; digit count = whole limbs * 9 + digits in that position
	b.get(x64.RSI, xPtr)
	b.get(x64.RAX, xNL)
	a.AddImm(x64.RAX, -1)
	a.ShlImm(x64.RAX, 3)
	a.Add(x64.RSI, x64.RAX)
	b.get(x64.RCX, xNL)
	ts := b.label()
	allz := b.label()
	fnd := b.label()
	fin := b.label()
	a.Mark(ts)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, allz)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, fnd)
	a.AddImm(x64.RSI, -8)
	a.AddImm(x64.RCX, -1)
	a.Jmp(ts)
	a.Mark(fnd)
	a.MovImm(x64.R9, 1) // digit count at that position
	a.MovImm(x64.R10, 10)
	a.MovImm(x64.RDI, 10)
	dg := b.label()
	dgd := b.label()
	a.Mark(dg)
	a.Cmp(x64.RAX, x64.R10)
	a.Jcc(x64.L, dgd)
	a.Imul(x64.R10, x64.RDI)
	a.AddImm(x64.R9, 1)
	a.Jmp(dg)
	a.Mark(dgd)
	a.Mov(x64.RAX, x64.RCX)
	a.AddImm(x64.RAX, -1)
	a.MovImm(x64.R8, 9)
	a.Imul(x64.RAX, x64.R8)
	a.Add(x64.RAX, x64.R9)
	b.put(xND, x64.RAX)
	b.put(xNL, x64.RCX)
	a.Jmp(fin)
	a.Mark(allz)
	a.MovImm(x64.RAX, 1)
	b.put(xND, x64.RAX)
	b.put(xNL, x64.RAX)
	a.Mark(fin)
	b.get(x64.RDI, xCtl)
	b.get(x64.RAX, xNL)
	a.MovStore(x64.RDI, cNL, x64.RAX)
	b.get(x64.RAX, xND)
	a.MovStore(x64.RDI, cND, x64.RAX)
	b.get(x64.RAX, xTail)
	a.MovStore(x64.RDI, cTail, x64.RAX)
	b.epilogue()
}

// @f_round (rcx = value's control block, rdx = candidate's control block, r8 = digits to
// keep): round the value to p significant digits, nearest with ties to even, and fill the
// candidate block. The tie is decided by whether the digit kept is odd or even, not by v's
// mantissa - when both sides sit on the midpoint, whoever is nearer the even side takes it,
// which is also how the Go reference is written, and the two must follow one rule.
func fRound(b *rt) {
	const (
		sV    = 0
		sC    = 1
		sP    = 2
		sND   = 3
		sTV   = 4
		sPtr  = 5
		sNL   = 6
		sK    = 7
		sT    = 8
		sNZ   = 9
		sQ    = 10
		sNext = 11
		sTail = 12
		sND2  = 13
	)
	a := b.a
	b.prologue()
	b.put(sV, x64.RCX)
	b.put(sC, x64.RDX)
	b.put(sP, x64.R8)
	b.get(x64.RCX, sV)
	a.MovLoad(x64.RAX, x64.RCX, cND)
	b.put(sND, x64.RAX)
	a.MovLoad(x64.RAX, x64.RCX, cTail)
	b.put(sTV, x64.RAX)
	a.MovLoad(x64.RAX, x64.RCX, cPtr)
	b.put(sPtr, x64.RAX)
	a.MovLoad(x64.RAX, x64.RCX, cNL)
	b.put(sNL, x64.RAX)
	fill := b.label()
	whole := b.label()
	b.get(x64.RAX, sND)
	b.get(x64.R8, sP)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.LE, whole)
	// k digits to discard; take the first (p+1), where the last is the "next digit", and fold the rest into the nonzero flag
	b.get(x64.RAX, sND)
	b.get(x64.R8, sP)
	a.Sub(x64.RAX, x64.R8)
	b.put(sK, x64.RAX)
	b.get(x64.RCX, sPtr)
	b.get(x64.RDX, sNL)
	b.get(x64.R8, sK)
	a.AddImm(x64.R8, -1)
	b.call("@f_hi")
	b.put(sT, x64.RAX)
	b.put(sNZ, x64.RDX)
	b.get(x64.RAX, sT)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.R8, 10)
	a.Div1(x64.R8) // quotient is the p digits kept, remainder is the next digit
	b.put(sQ, x64.RAX)
	b.put(sNext, x64.RDX)
	up := b.label()
	noUp := b.label()
	a.CmpImm(x64.RDX, 5)
	a.Jcc(x64.G, up)
	a.CmpImm(x64.RDX, 5)
	a.Jcc(x64.NE, noUp)
	b.get(x64.RAX, sNZ)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, up)
	b.get(x64.RAX, sQ)
	a.AndImm(x64.RAX, 1)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, up)
	a.Jmp(noUp)
	a.Mark(up)
	b.get(x64.RAX, sQ)
	a.AddImm(x64.RAX, 1)
	b.put(sQ, x64.RAX)
	a.Mark(noUp)
	b.get(x64.RAX, sTV)
	b.get(x64.R8, sK)
	a.Add(x64.RAX, x64.R8)
	b.put(sTail, x64.RAX)
	a.Jmp(fill)
	a.Mark(whole)
	// fewer than p digits to begin with: the whole value is it, no rounding
	b.get(x64.RCX, sPtr)
	b.get(x64.RDX, sNL)
	a.MovImm(x64.R8, 0)
	b.call("@f_hi")
	b.put(sQ, x64.RAX)
	b.get(x64.RAX, sTV)
	b.put(sTail, x64.RAX)
	a.Mark(fill)
	// how many digits in this run
	b.get(x64.R9, sQ)
	a.MovImm(x64.RAX, 1)
	a.MovImm(x64.R10, 10)
	a.MovImm(x64.RDI, 10)
	dg := b.label()
	dgd := b.label()
	a.Mark(dg)
	a.Cmp(x64.R9, x64.R10)
	a.Jcc(x64.L, dgd)
	a.Imul(x64.R10, x64.RDI)
	a.AddImm(x64.RAX, 1)
	a.Jmp(dg)
	a.Mark(dgd)
	b.put(sND2, x64.RAX)
	// strip trailing zeros and raise the power along with them - this is what makes the result shortest
	tr := b.label()
	trd := b.label()
	a.Mark(tr)
	b.get(x64.RAX, sND2)
	a.CmpImm(x64.RAX, 1)
	a.Jcc(x64.LE, trd)
	b.get(x64.RAX, sQ)
	a.Xor(x64.RDX, x64.RDX)
	a.MovImm(x64.R8, 10)
	a.Div1(x64.R8)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.NE, trd)
	b.put(sQ, x64.RAX)
	b.get(x64.RAX, sND2)
	a.AddImm(x64.RAX, -1)
	b.put(sND2, x64.RAX)
	b.get(x64.RAX, sTail)
	a.AddImm(x64.RAX, 1)
	b.put(sTail, x64.RAX)
	a.Jmp(tr)
	a.Mark(trd)
	// split back into nine-digit limbs and write into the candidate's control block
	b.get(x64.RSI, sC)
	a.MovLoad(x64.RSI, x64.RSI, cPtr)
	b.get(x64.R9, sQ)
	a.MovImm(x64.R8, limbBase)
	a.Xor(x64.R10, x64.R10)
	spl := b.label()
	spld := b.label()
	a.Mark(spl)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, spld)
	a.Mov(x64.RAX, x64.R9)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.R8)
	a.MovStore(x64.RSI, 0, x64.RDX)
	a.Mov(x64.R9, x64.RAX)
	a.AddImm(x64.RSI, 8)
	a.AddImm(x64.R10, 1)
	a.Jmp(spl)
	a.Mark(spld)
	a.Test(x64.R10, x64.R10)
	zr := b.label()
	a.Jcc(x64.NE, zr)
	a.Xor(x64.RDX, x64.RDX)
	a.MovStore(x64.RSI, 0, x64.RDX)
	a.AddImm(x64.R10, 1)
	a.Mark(zr)
	b.get(x64.RCX, sC)
	a.MovStore(x64.RCX, cNL, x64.R10)
	b.get(x64.RAX, sND2)
	a.MovStore(x64.RCX, cND, x64.RAX)
	b.get(x64.RAX, sTail)
	a.MovStore(x64.RCX, cTail, x64.RAX)
	b.epilogue()
}

// @f_digit (rcx = array, rdx = which digit counted from the low end): returns rax = that
// digit.
func fDigit(b *rt) {
	const (
		sPtr = 0
		sJ   = 1
		sWR  = 2
	)
	a := b.a
	b.prologue()
	b.put(sPtr, x64.RCX)
	b.put(sJ, x64.RDX)
	a.MovImm(x64.R8, 9)
	b.get(x64.RAX, sJ)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.R8) // quotient is the limb number, remainder is the digit within that limb
	b.put(sWR, x64.RDX)
	a.ShlImm(x64.RAX, 3)
	b.get(x64.RSI, sPtr)
	a.Add(x64.RSI, x64.RAX)
	a.MovLoad(x64.RAX, x64.RSI, 0)
	b.get(x64.RDX, sWR)
	a.MovImm(x64.R8, 1)
	a.MovImm(x64.R9, 0)
	a.MovImm(x64.RDI, 10)
	pw := b.label()
	pwd := b.label()
	a.Mark(pw)
	a.Cmp(x64.R9, x64.RDX)
	a.Jcc(x64.GE, pwd)
	a.Imul(x64.R8, x64.RDI)
	a.AddImm(x64.R9, 1)
	a.Jmp(pw)
	a.Mark(pwd)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.R8) // drop the low digits
	a.MovImm(x64.R8, 10)
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.R8) // the remainder is that digit
	a.Mov(x64.RAX, x64.RDX)
	b.epilogue()
}

// @f_cmp (rcx = a's control block, rdx = b's control block): returns rax = -1/0/1. Both
// sides are normalised decimal strings, so compare first which magnitude the leading digit
// occupies (digits + power): a higher magnitude is the larger number, and only within the same
// magnitude do the digits compare from the top with the shorter side zero-padded. "Is anything
// left after padding" is exactly @f_hi's second return value, so the low digits never need
// rescanning.
func fCmp(b *rt) {
	const (
		sA  = 0
		sB  = 1
		sI  = 2
		sDA = 3
		sDB = 4
	)
	a := b.a
	b.prologue()
	b.put(sA, x64.RCX)
	b.put(sB, x64.RDX)
	less := b.label()
	greater := b.label()
	aEnd := b.label()
	bEnd := b.label()
	eq := b.label()
	b.get(x64.RAX, sA)
	a.MovLoad(x64.R8, x64.RAX, cND)
	a.MovLoad(x64.R9, x64.RAX, cTail)
	a.Add(x64.R8, x64.R9) // magnitude of A
	b.get(x64.RAX, sB)
	a.MovLoad(x64.R10, x64.RAX, cND)
	a.MovLoad(x64.R11, x64.RAX, cTail)
	a.Add(x64.R10, x64.R11)
	a.Cmp(x64.R8, x64.R10)
	a.Jcc(x64.L, less)
	a.Jcc(x64.G, greater)
	a.MovImm(x64.RAX, 0)
	b.put(sI, x64.RAX)
	top := b.label()
	a.Mark(top)
	b.get(x64.RAX, sI)
	b.get(x64.RSI, sA)
	a.MovLoad(x64.R8, x64.RSI, cND)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.GE, aEnd)
	b.get(x64.RAX, sI)
	b.get(x64.RSI, sB)
	a.MovLoad(x64.R9, x64.RSI, cND)
	a.Cmp(x64.RAX, x64.R9)
	a.Jcc(x64.GE, bEnd)
	// both sides still have digits: take the i-th digit from the top of each
	b.get(x64.RSI, sA)
	a.MovLoad(x64.RCX, x64.RSI, cPtr)
	a.MovLoad(x64.RDX, x64.RSI, cND)
	b.get(x64.RAX, sI)
	a.Sub(x64.RDX, x64.RAX)
	a.AddImm(x64.RDX, -1)
	b.call("@f_digit")
	b.put(sDA, x64.RAX)
	b.get(x64.RSI, sB)
	a.MovLoad(x64.RCX, x64.RSI, cPtr)
	a.MovLoad(x64.RDX, x64.RSI, cND)
	b.get(x64.RAX, sI)
	a.Sub(x64.RDX, x64.RAX)
	a.AddImm(x64.RDX, -1)
	b.call("@f_digit")
	b.put(sDB, x64.RAX)
	b.get(x64.RAX, sDA)
	b.get(x64.RDX, sDB)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.L, less)
	a.Jcc(x64.G, greater)
	b.get(x64.RAX, sI)
	a.AddImm(x64.RAX, 1)
	b.put(sI, x64.RAX)
	a.Jmp(top)
	a.Mark(aEnd)
	// A ran out first: if B's remainder has any nonzero content, B is larger
	b.get(x64.RAX, sI)
	b.get(x64.RSI, sB)
	a.MovLoad(x64.R8, x64.RSI, cND)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.GE, eq)
	a.MovLoad(x64.RCX, x64.RSI, cPtr)
	a.MovLoad(x64.RDX, x64.RSI, cNL)
	b.get(x64.R8, sI)
	a.MovLoad(x64.R9, x64.RSI, cND)
	a.Sub(x64.R9, x64.R8)
	a.Mov(x64.R8, x64.R9)
	b.call("@f_hi")
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, eq)
	a.Jmp(less)
	a.Mark(bEnd)
	// B ran out first: if A's remainder has any nonzero content, A is larger
	a.MovLoad(x64.R8, x64.RSI, cND)
	b.get(x64.RAX, sI)
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.GE, eq)
	b.get(x64.RSI, sA)
	a.MovLoad(x64.RCX, x64.RSI, cPtr)
	a.MovLoad(x64.RDX, x64.RSI, cNL)
	b.get(x64.R8, sI)
	a.MovLoad(x64.R9, x64.RSI, cND)
	a.Sub(x64.R9, x64.R8)
	a.Mov(x64.R8, x64.R9)
	b.call("@f_hi")
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, eq)
	a.Jmp(greater)
	a.Mark(eq)
	a.MovImm(x64.RAX, 0)
	b.epilogue()
	a.Mark(less)
	a.MovImm(x64.RAX, -1)
	b.epilogue()
	a.Mark(greater)
	a.MovImm(x64.RAX, 1)
	b.epilogue()
}

// @f_layout (rcx = candidate's control block, rdx = whether a sign is needed): returns rax
// = byte count, with the bytes placed in bufOut. The power says where the LAST digit sits, so
// "digits before the point" = digit count + power. Three arrangements: everything after the
// point (leading zeroes), the point inside the string, or zeroes appended and a ".0" - the
// output uses no exponent notation and always carries a decimal point.
func fLayout(b *rt) {
	const (
		sC    = 0
		sPtr  = 1
		sND   = 2
		sTail = 3
		sHead = 4
		sI    = 5
		sJ    = 6
		sEnd  = 7
		sZ    = 8
		sD    = 9
		sOut  = 10
	)
	a := b.a
	b.prologue()
	b.put(sC, x64.RCX)
	b.put(sZ, x64.RDX) // park the sign in sZ for a moment, fetched again immediately below
	b.leaCell(x64.RAX, bufOut)
	b.put(sOut, x64.RAX)
	a.MovImm(x64.RAX, 0)
	b.put(sI, x64.RAX)
	b.get(x64.RAX, sC)
	a.MovLoad(x64.R8, x64.RAX, cPtr)
	b.put(sPtr, x64.R8)
	a.MovLoad(x64.R8, x64.RAX, cND)
	b.put(sND, x64.R8)
	a.MovLoad(x64.R9, x64.RAX, cTail)
	b.put(sTail, x64.R9)
	a.Add(x64.R8, x64.R9)
	b.put(sHead, x64.R8)
	// write one byte into the buffer and advance the index
	out := func(ch int64) {
		b.get(x64.RSI, sOut)
		b.get(x64.RAX, sI)
		a.Add(x64.RSI, x64.RAX)
		a.MovImm(x64.RDX, ch)
		a.MovStore8(x64.RSI, 0, x64.RDX)
		b.get(x64.RAX, sI)
		a.AddImm(x64.RAX, 1)
		b.put(sI, x64.RAX)
	}
	// sJ walks from the current position to sEnd, writing those digits out one by one
	digits := func() {
		top := b.label()
		done := b.label()
		a.Mark(top)
		b.get(x64.RAX, sJ)
		b.get(x64.RDX, sEnd)
		a.Cmp(x64.RAX, x64.RDX)
		a.Jcc(x64.GE, done)
		b.get(x64.RCX, sPtr)
		b.get(x64.RDX, sND)
		b.get(x64.RAX, sJ)
		a.Sub(x64.RDX, x64.RAX)
		a.AddImm(x64.RDX, -1)
		b.call("@f_digit")
		b.put(sD, x64.RAX)
		b.get(x64.RSI, sOut)
		b.get(x64.RAX, sI)
		a.Add(x64.RSI, x64.RAX)
		b.get(x64.RAX, sD)
		a.AddImm(x64.RAX, '0')
		a.MovStore8(x64.RSI, 0, x64.RAX)
		b.get(x64.RAX, sI)
		a.AddImm(x64.RAX, 1)
		b.put(sI, x64.RAX)
		b.get(x64.RAX, sJ)
		a.AddImm(x64.RAX, 1)
		b.put(sJ, x64.RAX)
		a.Jmp(top)
		a.Mark(done)
	}
	// append as many zeros as sZ still holds
	zeros := func() {
		top := b.label()
		done := b.label()
		a.Mark(top)
		b.get(x64.RAX, sZ)
		a.Test(x64.RAX, x64.RAX)
		a.Jcc(x64.E, done)
		b.get(x64.RSI, sOut)
		b.get(x64.RAX, sI)
		a.Add(x64.RSI, x64.RAX)
		a.MovImm(x64.RDX, '0')
		a.MovStore8(x64.RSI, 0, x64.RDX)
		b.get(x64.RAX, sI)
		a.AddImm(x64.RAX, 1)
		b.put(sI, x64.RAX)
		b.get(x64.RAX, sZ)
		a.AddImm(x64.RAX, -1)
		b.put(sZ, x64.RAX)
		a.Jmp(top)
		a.Mark(done)
	}
	from := func(v int64) {
		a.MovImm(x64.RAX, v)
		b.put(sJ, x64.RAX)
	}
	b.get(x64.RAX, sZ)
	a.Test(x64.RAX, x64.RAX)
	noSign := b.label()
	a.Jcc(x64.E, noSign)
	out('-')
	a.Mark(noSign)
	front := b.label()
	mid := b.label()
	tail := b.label()
	end := b.label()
	b.get(x64.RAX, sHead)
	a.CmpImm(x64.RAX, 1)
	a.Jcc(x64.L, front)
	b.get(x64.RAX, sHead)
	b.get(x64.RDX, sND)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.L, mid)
	a.Mark(tail)
	from(0)
	b.get(x64.RAX, sND)
	b.put(sEnd, x64.RAX)
	digits()
	b.get(x64.RAX, sHead)
	b.get(x64.RDX, sND)
	a.Sub(x64.RAX, x64.RDX)
	b.put(sZ, x64.RAX)
	zeros()
	out('.')
	out('0')
	a.Jmp(end)
	a.Mark(front)
	out('0')
	out('.')
	b.get(x64.RAX, sHead)
	a.Neg(x64.RAX)
	b.put(sZ, x64.RAX)
	zeros()
	from(0)
	b.get(x64.RAX, sND)
	b.put(sEnd, x64.RAX)
	digits()
	a.Jmp(end)
	a.Mark(mid)
	from(0)
	b.get(x64.RAX, sHead)
	b.put(sEnd, x64.RAX)
	digits()
	out('.')
	b.get(x64.RAX, sHead)
	b.put(sJ, x64.RAX)
	b.get(x64.RAX, sND)
	b.put(sEnd, x64.RAX)
	digits()
	a.Mark(end)
	b.get(x64.RAX, sI)
	b.epilogue()
}

// @fmod (rcx = dividend's 64 bits, rdx = divisor's 64 bits): returns rax = the remainder's
// 64 bits, sign following the dividend. The most direct x - trunc(x/y)*y cannot be used: once
// the quotient exceeds 2^53, trunc(x/y)*y itself does not fit in a double and the remainder
// drifts entirely (818245.655 % 166.97 comes out as the divisor). This follows C's fmod by
// doubling the divisor up to just under the dividend, then halving back and subtracting - each
// step keeps "remainder < 2 x current step", so when the remainder is at least that step the
// two numbers differ by less than a factor of two and the subtraction is exact (Sterbenz).
// No rounding happens anywhere. Positive doubles ordered as unsigned bit patterns match their
// numeric order, so comparisons never have to touch the fraction; a divisor of 0 or +/-Inf and
// a dividend of NaN or +/-Inf are picked out by pattern first, returning NaN or the dividend
// itself, without throwing.
func fMod(b *rt) {
	const (
		sAx  = 0 // bit pattern of |dividend|
		sAy  = 1 // bit pattern of |divisor|
		sD   = 2 // current level: 2^k * |divisor|
		sR   = 3 // remainder, always positive
		sCnt = 4 // levels left to fold back
	)
	const (
		absMask = int64(0x7fffffffffffffff)
		infMask = int64(0x7ff0000000000000)
		nanBits = int64(0x7ff8000000000000)
		two     = int64(0x4000000000000000) // 2.0: for doubling
		half    = int64(0x3fe0000000000000) // 0.5: for folding back
	)
	a := b.a
	b.prologue()
	toNaN := b.label()
	backToX := b.label()
	up := b.label()
	arm := b.label()
	down := b.label()
	skip := b.label()
	signed := b.label()
	paste := b.label()

	a.MovImm(x64.R10, absMask)
	a.Mov(x64.RAX, x64.RCX)
	a.And(x64.RAX, x64.R10)
	b.put(sAx, x64.RAX)
	a.Mov(x64.R11, x64.RDX)
	a.And(x64.R11, x64.R10)
	b.put(sAy, x64.R11)

	// first pick out the cases that need no level-by-level work, all by bit pattern
	a.MovImm(x64.R10, infMask)
	a.Cmp(x64.RAX, x64.R10)
	a.Jcc(x64.AE, toNaN) // dividend is NaN or +/-Inf
	a.Cmp(x64.R11, x64.R10)
	a.Jcc(x64.A, toNaN)   // divisor is NaN
	a.Jcc(x64.E, backToX) // divisor is +/-Inf: not even one level can be subtracted
	a.Test(x64.R11, x64.R11)
	a.Jcc(x64.E, toNaN) // divisor is 0: IEEE says NaN, no throw
	a.Cmp(x64.RAX, x64.R11)
	a.Jcc(x64.B, backToX) // |dividend| is smaller than the divisor, including +/-0

	b.get(x64.RAX, sAx)
	b.put(sR, x64.RAX)
	b.get(x64.RAX, sAy)
	b.put(sD, x64.RAX)
	a.MovImm(x64.RAX, 0)
	b.put(sCnt, x64.RAX)

	// doubling: keep doubling while the doubled value still does not exceed the dividend
	a.Mark(up)
	b.get(x64.RAX, sD)
	a.MovsdFromGPR(0, x64.RAX)
	a.MovImm(x64.R11, two) // reload the constants every round: no xmm value is trusted across a call
	a.MovsdFromGPR(1, x64.R11)
	a.Mulsd(0, 1)
	a.MovsdToGPR(x64.RAX, 0)
	b.get(x64.RDX, sAx)
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.A, arm)
	b.put(sD, x64.RAX)
	b.get(x64.R10, sCnt)
	a.AddImm(x64.R10, 1)
	b.put(sCnt, x64.R10)
	a.Jmp(up)

	// level count = number of doublings + 1 (the |divisor| level itself must also be subtracted once)
	a.Mark(arm)
	b.get(x64.R10, sCnt)
	a.AddImm(x64.R10, 1)
	b.put(sCnt, x64.R10)

	// fold back: subtract this level if it fits, then halve; whether subtracted or not, keep "remainder < 2*current level"
	a.Mark(down)
	b.get(x64.RAX, sR)
	b.get(x64.RDX, sD)
	// both sides positive and finite; for positive doubles the unsigned bit-pattern comparison is the numeric comparison, no need to touch the fraction
	a.Cmp(x64.RAX, x64.RDX)
	a.Jcc(x64.B, skip)
	a.MovsdFromGPR(0, x64.RAX)
	a.MovsdFromGPR(1, x64.RDX)
	a.Subsd(0, 1)
	a.MovsdToGPR(x64.RAX, 0)
	b.put(sR, x64.RAX)
	a.Mark(skip)
	b.get(x64.R10, sCnt)
	a.AddImm(x64.R10, -1)
	b.put(sCnt, x64.R10)
	a.Jcc(x64.E, signed)
	b.get(x64.RAX, sD)
	a.MovsdFromGPR(0, x64.RAX)
	a.MovImm(x64.R11, half)
	a.MovsdFromGPR(1, x64.R11)
	a.Mulsd(0, 1)
	a.MovsdToGPR(x64.RAX, 0)
	b.put(sD, x64.RAX)
	a.Jmp(down)

	a.Mark(signed)
	b.get(x64.RAX, sR)
	a.Jmp(paste)

	a.Mark(backToX)
	b.get(x64.RAX, sAx)

	// RAX is positive at this point; attach the sign from the dividend side (the remainder's sign follows the dividend)
	a.Mark(paste)
	a.Mov(x64.RDX, x64.RCX)
	a.MovImm(x64.R10, -absMask-1)
	a.And(x64.RDX, x64.R10)
	a.Or(x64.RAX, x64.RDX)
	b.epilogue()

	a.Mark(toNaN)
	a.MovImm(x64.RAX, nanBits)
	b.epilogue()
}

// @f_order (rcx = a's 64 bits, rdx = b's 64 bits): returns rax = the comparison bitmask: 1
// = a less, 2 = equal, 4 = a greater, 0 = unordered (one side is NaN). Only integer
// instructions are used, because this machine treats ucomisd as an illegal instruction as soon
// as it executes (two operand encodings were tried by the compiler with no luck, so it is
// simply not depended on), and the float comparison semantics come out complete from bit
// patterns: exponent and mantissa are both non-negative integers, a positive compares
// numerically as unsigned, a negative reverses, and the two patterns of +/-0 differ only in the
// sign bit and must be compared equal explicitly. A bitmask rather than -1/0/1 is returned so
// the emitter produces a condition with one test: "<" tests 1, "==" tests 2, ">=" tests 2|4,
// and the unordered case fails all bits naturally - NaN compares false against everything.
func fOrder(b *rt) {
	const (
		lBit = 1
		eBit = 2
		gBit = 4
	)
	const (
		absBits  = int64(0x7fffffffffffffff)
		infBits  = int64(0x7ff0000000000000)
		mantBits = int64(0x000fffffffffffff)
	)
	a := b.a
	b.prologue()
	unord := b.label()
	eq := b.label()
	notZero := b.label()
	same := b.label()
	magLt := b.label()
	setL := b.label()
	setG := b.label()
	ret := b.label()

	a.MovImm(x64.R10, absBits)
	a.Mov(x64.R8, x64.RCX)
	a.And(x64.R8, x64.R10) // bit pattern of |A|
	a.Mov(x64.R9, x64.RDX)
	a.And(x64.R9, x64.R10) // bit pattern of |B|

	// exponent saturated and mantissa nonzero = NaN; NaN on either side is unordered
	a.MovImm(x64.R10, infBits)
	a.MovImm(x64.R11, mantBits)
	a.Cmp(x64.R8, x64.R10)
	skipA := b.label()
	a.Jcc(x64.B, skipA)
	a.Mov(x64.RAX, x64.R8)
	a.And(x64.RAX, x64.R11)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, unord)
	a.Mark(skipA)
	a.Cmp(x64.R9, x64.R10)
	skipB := b.label()
	a.Jcc(x64.B, skipB)
	a.Mov(x64.RAX, x64.R9)
	a.And(x64.RAX, x64.R11)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, unord)
	a.Mark(skipB)

	// +/-0 differ only in the sign bit, handle as equal first
	a.Test(x64.R8, x64.R8)
	a.Jcc(x64.NE, notZero)
	a.Test(x64.R9, x64.R9)
	a.Jcc(x64.E, eq)
	a.Mark(notZero)

	// sign bits: A's in rax, B's in r10
	a.Mov(x64.RAX, x64.RCX)
	a.ShrImm(x64.RAX, 63)
	a.Mov(x64.R10, x64.RDX)
	a.ShrImm(x64.R10, 63)
	a.Cmp(x64.RAX, x64.R10)
	a.Jcc(x64.E, same)
	// different signs: the negative side is smaller (by this point neither can be zero)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, setL)
	a.Jmp(setG)

	// same sign: compare magnitudes; reverse the direction when both are negative
	a.Mark(same)
	a.Cmp(x64.R8, x64.R9)
	a.Jcc(x64.B, magLt)
	a.Jcc(x64.E, eq)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, setL)
	a.Jmp(setG)
	a.Mark(magLt)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, setG)
	a.Jmp(setL)

	a.Mark(setL)
	a.MovImm(x64.RAX, lBit)
	a.Jmp(ret)
	a.Mark(eq)
	a.MovImm(x64.RAX, eBit)
	a.Jmp(ret)
	a.Mark(setG)
	a.MovImm(x64.RAX, gBit)
	a.Jmp(ret)
	a.Mark(unord)
	a.MovImm(x64.RAX, 0)
	a.Mark(ret)
	b.epilogue()
}

// leBytes packs a few bytes little-endian into one 64-bit immediate and writes it to the
// head of the output buffer in one store.
func leBytes(s string) int64 {
	var buf [8]byte
	copy(buf[:], s)
	return int64(binary.LittleEndian.Uint64(buf[:]))
}

// fixedOut is the special-value shortcuts: the string goes straight into the output buffer
// and its length is written into the instruction. The asString branch does not write to stdout
// but wraps the few characters into a text object left in rax.
func fixedOut(b *rt, s string, asString bool) {
	b.a.MovImm(x64.RAX, leBytes(s))
	b.storeCell(x64.RAX, bufOut)
	b.leaCell(x64.RCX, bufOut)
	b.a.MovImm(x64.RDX, int64(len(s)))
	if asString {
		b.a.Mov(x64.R8, x64.RDX) // the strings NaN/Inf/0.0 are all ASCII
		b.call("@str_wrap")
		return
	}
	b.call("@write")
}

// putFloat turns a double into the shortest roundtripping decimal that always carries a
// point. asString decides where it ends: false is @put_float writing to stdout, true is
// @float_str wrapping bufOut's characters into a returned text object. The arithmetic half is
// shared, so what prints and what converts to text are guaranteed the same spelling - the
// "typed back it is the same number" requirement is enforced once, here. The value is expanded
// as m x 2^e and the interval's ends are the midpoints to the left and right neighbours. The
// endpoint ownership goes to even: with an odd mantissa both ends belong to the neighbours,
// with an even one both belong to v. Even the largest double has an upper end - above it is
// +Inf and the rounding boundary is exactly v + half an ulp, which is (2m+1) x 2^(e-1), so no
// separate branch is needed.
func putFloat(b *rt, asString bool) {
	const (
		sBits = 0
		sExp  = 1
		sMant = 2
		sSign = 3
		sM    = 4
		sE    = 5
		sOdd  = 6
		sLoK  = 7
		sLoJ  = 8
		sHiK  = 9
		sHiJ  = 10
		sP    = 11
	)
	a := b.a
	b.prologue()
	b.put(sBits, x64.RCX)
	setCtl := func(ctl, buf string) {
		b.leaCell(x64.RAX, ctl)
		b.leaCell(x64.RDX, buf)
		a.MovStore(x64.RAX, cPtr, x64.RDX)
	}
	setCtl(ctlV, bufV)
	setCtl(ctlLo, bufLo)
	setCtl(ctlHi, bufHi)
	setCtl(ctlC, bufC)
	epi := b.label()
	b.get(x64.RAX, sBits)
	a.MovImm(x64.RCX, 63)
	a.Shr(x64.RAX)
	b.put(sSign, x64.RAX)
	b.get(x64.RAX, sBits)
	a.MovImm(x64.RCX, 52)
	a.Shr(x64.RAX)
	a.AndImm(x64.RAX, 0x7FF)
	b.put(sExp, x64.RAX)
	b.get(x64.RAX, sBits)
	a.MovImm(x64.R8, int64(uint64(1)<<52-1))
	a.And(x64.RAX, x64.R8)
	b.put(sMant, x64.RAX)
	// Special values: not a number, infinity and zero, each a fixed string
	norm := b.label()
	isNaN := b.label()
	isInf := b.label()
	posInf := b.label()
	b.get(x64.RAX, sExp)
	a.CmpImm(x64.RAX, 0x7FF)
	a.Jcc(x64.NE, norm)
	b.get(x64.RAX, sMant)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, isNaN)
	a.Jmp(isInf)
	a.Mark(isNaN)
	fixedOut(b, "NaN", asString)
	a.Jmp(epi)
	a.Mark(isInf)
	b.get(x64.RAX, sSign)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, posInf)
	fixedOut(b, "-Inf", asString)
	a.Jmp(epi)
	a.Mark(posInf)
	fixedOut(b, "Inf", asString)
	a.Jmp(epi)
	a.Mark(norm)
	zero := b.label()
	isZero := b.label()
	b.get(x64.RAX, sExp)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, zero)
	b.get(x64.RAX, sMant)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, zero)
	a.Jmp(isZero)
	a.Mark(zero)
	// normal numbers restore the implicit leading bit; subnormals lack it and use a fixed exponent of -1074
	sub := b.label()
	md := b.label()
	b.get(x64.RAX, sExp)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.E, sub)
	b.get(x64.RAX, sMant)
	a.MovImm(x64.R8, int64(uint64(1)<<52))
	a.Or(x64.RAX, x64.R8)
	b.put(sM, x64.RAX)
	b.get(x64.RAX, sExp)
	a.AddImm(x64.RAX, -1075)
	b.put(sE, x64.RAX)
	a.Jmp(md)
	a.Mark(sub)
	b.get(x64.RAX, sMant)
	b.put(sM, x64.RAX)
	a.MovImm(x64.RAX, -1074)
	b.put(sE, x64.RAX)
	a.Mark(md)
	b.get(x64.RAX, sM)
	a.AndImm(x64.RAX, 1)
	b.put(sOdd, x64.RAX)
	// two endpoints: the midpoints of v and each neighbour, written as "coefficient times a power of two"
	b.get(x64.RAX, sM)
	a.MovImm(x64.R8, 2)
	a.Imul(x64.RAX, x64.R8)
	a.AddImm(x64.RAX, -1)
	b.put(sLoK, x64.RAX)
	b.get(x64.RAX, sE)
	a.AddImm(x64.RAX, -1)
	b.put(sLoJ, x64.RAX)
	// exactly a power of two: the lower neighbour is only half an ulp away; the smallest normal is excluded (below it is subnormal)
	loDone := b.label()
	b.get(x64.RAX, sM)
	a.MovImm(x64.R8, int64(uint64(1)<<52))
	a.Cmp(x64.RAX, x64.R8)
	a.Jcc(x64.NE, loDone)
	b.get(x64.RAX, sE)
	a.CmpImm(x64.RAX, -1074)
	a.Jcc(x64.LE, loDone)
	b.get(x64.RAX, sM)
	a.MovImm(x64.R8, 4)
	a.Imul(x64.RAX, x64.R8)
	a.AddImm(x64.RAX, -1)
	b.put(sLoK, x64.RAX)
	b.get(x64.RAX, sE)
	a.AddImm(x64.RAX, -2)
	b.put(sLoJ, x64.RAX)
	a.Mark(loDone)
	b.get(x64.RAX, sM)
	a.MovImm(x64.R8, 2)
	a.Imul(x64.RAX, x64.R8)
	a.AddImm(x64.RAX, 1)
	b.put(sHiK, x64.RAX)
	b.get(x64.RAX, sE)
	a.AddImm(x64.RAX, -1)
	b.put(sHiJ, x64.RAX)
	b.leaCell(x64.RCX, ctlV)
	b.get(x64.RDX, sM)
	b.get(x64.R8, sE)
	b.call("@f_expand")
	b.leaCell(x64.RCX, ctlLo)
	b.get(x64.RDX, sLoK)
	b.get(x64.R8, sLoJ)
	b.call("@f_expand")
	b.leaCell(x64.RCX, ctlHi)
	b.get(x64.RDX, sHiK)
	b.get(x64.R8, sHiJ)
	b.call("@f_expand")
	a.MovImm(x64.RAX, 1)
	b.put(sP, x64.RAX)
	// try digits one by one upward: the first that reads back to the same number is the answer
	pTop := b.label()
	found := b.label()
	nextP := b.label()
	pDone := b.label()
	upOK := b.label()
	a.Jmp(pTop)
	// zero has no interval to fit, and the shortest form has a single spelling
	a.Mark(isZero)
	b.get(x64.RAX, sSign)
	a.Test(x64.RAX, x64.RAX)
	posZero := b.label()
	a.Jcc(x64.E, posZero)
	fixedOut(b, "-0.0", asString)
	a.Jmp(epi)
	a.Mark(posZero)
	fixedOut(b, "0.0", asString)
	a.Jmp(epi)
	a.Mark(pTop)
	b.get(x64.RAX, sP)
	a.CmpImm(x64.RAX, 17)
	a.Jcc(x64.G, pDone)
	b.leaCell(x64.RCX, ctlV)
	b.leaCell(x64.RDX, ctlC)
	b.get(x64.R8, sP)
	b.call("@f_round")
	b.leaCell(x64.RCX, ctlC)
	b.leaCell(x64.RDX, ctlLo)
	b.call("@f_cmp")
	a.CmpImm(x64.RAX, 0)
	a.Jcc(x64.L, nextP)
	a.Jcc(x64.G, upOK)
	b.get(x64.RAX, sOdd) // exactly the lower endpoint: when the mantissa is odd this vote goes to the left neighbour
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, nextP)
	a.Mark(upOK)
	b.leaCell(x64.RCX, ctlC)
	b.leaCell(x64.RDX, ctlHi)
	b.call("@f_cmp")
	a.CmpImm(x64.RAX, 0)
	a.Jcc(x64.G, nextP)
	a.Jcc(x64.NE, found)
	b.get(x64.RAX, sOdd) // exactly the upper endpoint: same rule
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, nextP)
	a.Jmp(found)
	a.Mark(nextP)
	b.get(x64.RAX, sP)
	a.AddImm(x64.RAX, 1)
	b.put(sP, x64.RAX)
	a.Jmp(pTop)
	// 17 digits always suffice; reaching here is a safeguard for the arithmetic: hand back the last candidate unchanged
	a.Mark(pDone)
	a.Mark(found)
	b.leaCell(x64.RCX, ctlC)
	b.get(x64.RDX, sSign)
	b.call("@f_layout")
	b.leaCell(x64.RCX, bufOut)
	a.Mov(x64.RDX, x64.RAX)
	if asString {
		a.Mov(x64.R8, x64.RDX) // everything returned by @f_layout is ASCII
		b.call("@str_wrap")
	} else {
		b.call("@write")
	}
	a.Mark(epi)
	b.epilogue()
}

// @f_is_finite (rcx = float bit pattern): 1 when finite, 0 for NaN/±Inf. JSON rendering
// must not pick up @float_str's "NaN"/"Inf" literals - they are not valid JSON and would fail
// on the next parse. An exponent of all ones marks exactly those non-finite values.
func floatIsFinite(b *rt) {
	a := b.a
	b.prologue()
	a.Mov(x64.RAX, x64.RCX)
	a.ShrImm(x64.RAX, 52)
	a.AndImm(x64.RAX, 0x7FF)
	bad := b.label()
	a.CmpImm(x64.RAX, 0x7FF)
	a.Jcc(x64.E, bad)
	a.MovImm(x64.RAX, 1)
	done := b.label()
	a.Jmp(done)
	a.Mark(bad)
	a.Xor(x64.RAX, x64.RAX)
	a.Mark(done)
	b.epilogue()
}
