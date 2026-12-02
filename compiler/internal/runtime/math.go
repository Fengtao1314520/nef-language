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

// math.go implements the eight members of the math group: absolute_value, floor, ceiling,
// round, minimum, maximum, power, random. The integer members use general-purpose registers;
// the float branch speaks entirely in BIT PATTERNS - the emitter hands a float to the runtime
// by moving those 64 bits as an integer (the movq between xmm and a general register) and the
// runtime moves it back. Comparisons never use `ucomisd`: this machine faults it as an illegal
// instruction, so minimum/maximum use @f_order's integer bit-pattern direction mask.
// floor/ceiling/round share one body, differing only in the boolean outside it: cvttsd2si
// truncates toward zero first, then one unit is added or not by sign - a negative rounding
// down needs it (-3.7 truncates to -3 and must still go lower), a positive rounding up needs
// it, and the other side was already right. Whether the value was already an integer is
// decided without any float comparison: convert the truncated integer back to a float and
// compare the BIT PATTERNS - |t| strictly below |x| means a fractional part was cut. That
// keeps ±0.0, exact integers and the 2^63 boundary from moving one step too far.
// The range check is stricter than the CPU: when cvttsd2si cannot hold a value it returns the
// indefinite 0x8000000000000000, indistinguishable from a real -2^63. So the range is judged
// by pattern first: the negative side may equal 2^63 exactly (that is int's lower bound), the
// positive side must be strictly below, and the patterns of NaN and ±Inf both exceed the
// ceiling, so they leave and throw code 10013.
package runtime

import "neflang.org/nf/internal/x64"

// int64AsDoubleBits is the 64-bit pattern of the double 2^63, the ceiling of the range
// test.
const int64AsDoubleBits = 0x43E0000000000000

// absOf clears the sign bit of the slot [reg] and returns the pattern of its absolute value
// (rax holds the source). Shifting left one bit and back right is cheaper than AND with a
// 63-ones mask, which imm32 cannot hold.
func absOf(a *x64.Asm, reg int) {
	a.ShlImm(reg, 1)
	a.ShrImm(reg, 1)
}

// @i_abs (rcx = integer): returns rax = its absolute value. Negating the most negative
// value yields itself, and that neg sets the overflow bit - landing exactly on the "integer
// arithmetic overflowed" case, throwing 10021, the same outcome as
// `0 - (-9223372036854775808)`.
func iAbs(b *rt) {
	a := b.a
	b.prologue()
	a.Mov(x64.RAX, x64.RCX)
	a.Test(x64.RAX, x64.RAX)
	done := b.label()
	a.Jcc(x64.NS, done)
	a.Neg(x64.RAX)
	bad := b.label()
	a.Jcc(x64.O, bad)
	a.Mark(done)
	b.epilogue()
	a.Mark(bad)
	b.throwWith(codeOverflow, "sOverflow")
	b.epilogue()
}

// @f_abs (rcx = those 64 bits): returns rax = those 64 bits with the sign bit cleared.
//
// NaN also takes this path: clearing the sign bit still leaves NaN. ±0.0 both return 0.0.
func fAbs(b *rt) {
	a := b.a
	b.prologue()
	a.Mov(x64.RAX, x64.RCX)
	absOf(a, x64.RAX)
	b.epilogue()
}

// pick is the shared body of minimum/maximum: compare the flags, then take one.
func iPick(b *rt, takeFirstIf x64.Cond) {
	a := b.a
	b.prologue()
	a.Mov(x64.RAX, x64.RCX)
	a.Cmp(x64.RAX, x64.RDX)
	keep := b.label()
	a.Jcc(takeFirstIf, keep)
	a.Mov(x64.RAX, x64.RDX)
	a.Mark(keep)
	b.epilogue()
}

// @i_min (rcx = a, rdx = b) and @i_max: return rax = the smaller / the larger. When equal,
// a is taken - with two identical numbers either choice is correct.
func iMin(b *rt) { iPick(b, x64.LE) }
func iMax(b *rt) { iPick(b, x64.GE) }

// @f_min (rcx = a's 64 bits, rdx = b's 64 bits) and @f_max: return rax = the pattern of the
// one picked. Direction comes from @f_order (the integer bit-pattern scheme, mask 1 = less,
// 2 = equal, 4 = greater, 0 = unordered) and never ucomisd. With NaN involved, a is returned -
// "which is smaller" has no definition here, and taking the first is the rule this version set.
func fPick(b *rt, wantLess bool) {
	const (
		pA = 0
		pB = 1
	)
	a := b.a
	b.prologue()
	b.put(pA, x64.RCX)
	b.put(pB, x64.RDX)
	b.call("@f_order") // rcx and rdx still hold the two input arguments
	// minimum asks for "not greater", maximum for "not less": clear the corresponding bit and inspect what remains
	bit := int32(4)
	if !wantLess {
		bit = 1
	}
	a.AndImm(x64.RAX, bit)
	pick := b.label()
	a.Jcc(x64.E, pick) // that bit is 0 -> A is taken
	b.get(x64.RAX, pB)
	b.epilogue()
	a.Mark(pick)
	b.get(x64.RAX, pA)
	b.epilogue()
}

func fMin(b *rt) { fPick(b, true) }
func fMax(b *rt) { fPick(b, false) }

// @i_pow (rcx = base, rdx = exponent): returns rax = base to the exponent (integer only).
// A negative exponent throws 10012 - the "text is not a number" message behind that code does
// not fit here, so this path carries its own "the exponent may not be negative". Repeated
// squaring, with the overflow bit checked after every imul and 10021 thrown when set. The loop
// stops when one exponent remains, skipping the final squaring (otherwise power(2, 62) would
// have squared the base to 2^32 and then overflow spuriously). power(0, 0) returns 1, matching
// most languages.
func iPow(b *rt) {
	const (
		pBase = 0
		pExp  = 1
		pRes  = 2
	)
	a := b.a
	b.prologue()
	b.put(pBase, x64.RCX)
	b.put(pExp, x64.RDX)

	a.Test(x64.RDX, x64.RDX)
	negExp := b.label()
	a.Jcc(x64.S, negExp)
	a.MovImm(x64.RAX, 1)
	b.put(pRes, x64.RAX)

	top := b.label()
	mulRes := b.label()
	square := b.label()
	tail := b.label()
	done := b.label()
	boom := b.label()
	a.Jmp(top)

	// res = res * base; throw as soon as the overflow position is reached
	a.Mark(mulRes)
	b.get(x64.RAX, pRes)
	b.get(x64.RDX, pBase)
	a.Imul(x64.RAX, x64.RDX)
	a.Jcc(x64.O, boom)
	b.put(pRes, x64.RAX)

	a.Mark(square)
	b.get(x64.RAX, pBase)
	b.get(x64.RDX, pBase)
	a.Imul(x64.RAX, x64.RDX)
	a.Jcc(x64.O, boom)
	b.put(pBase, x64.RAX)
	b.get(x64.RAX, pExp)
	a.ShrImm(x64.RAX, 1) // the exponent was already checked non-negative, so a logical shift right is its half
	b.put(pExp, x64.RAX)

	// Loop: how much of the exponent remains
	a.Mark(top)
	b.get(x64.RAX, pExp)
	a.CmpImm(x64.RAX, 1)
	a.Jcc(x64.LE, tail)
	b.get(x64.RAX, pExp)
	a.AndImm(x64.RAX, 1)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, mulRes)
	a.Jmp(square)

	// Tail: the last multiply still has to run, the squaring does not. This section is copied from mulRes rather than jumping there -
	// jumping in from the loop would fall through and square once more; for power(2, 62) that squares the base to 2^64,
	// and a result that fits is thrown with code 10021 instead.
	a.Mark(tail)
	b.get(x64.RAX, pExp)
	a.CmpImm(x64.RAX, 0)
	a.Jcc(x64.E, done)
	b.get(x64.RAX, pRes)
	b.get(x64.RDX, pBase)
	a.Imul(x64.RAX, x64.RDX)
	a.Jcc(x64.O, boom)
	b.put(pRes, x64.RAX)

	a.Mark(done)
	b.get(x64.RAX, pRes)
	b.epilogue()
	a.Mark(boom)
	b.throwWith(codeOverflow, "sOverflow")
	b.epilogue()
	a.Mark(negExp)
	b.throwWith(codeNotNum, "sNegExp")
	b.epilogue()
}

// roundBody is the body shared by @f_floor, @f_ceil and @f_round. isFloor decides which
// unit to add: rounding down steps toward negative, rounding up toward positive. plusHalf is
// the round case: the language rule fixes ".5 always advances toward the positive end of the
// number line", which is equivalent to floor(x + 0.5), and SSE's round-to-nearest is
// ties-to-even (2.5 would give 2), so it cannot be used.
func roundBody(b *rt, isFloor, plusHalf bool) {
	const (
		qBits  = 0 // the incoming 64 bits
		qTrunc = 1 // the integer truncated toward zero
	)
	a := b.a
	b.prologue()
	b.put(qBits, x64.RCX)

	// Range: first compare the absolute bit pattern with 2^63
	out := b.label()
	edge := b.label()
	legal := b.label()
	b.get(x64.RAX, qBits)
	absOf(a, x64.RAX)
	a.MovImm(x64.R9, int64AsDoubleBits)
	a.Cmp(x64.RAX, x64.R9)
	a.Jcc(x64.A, out) // greater than 2^63: NaN, +/-Inf, and genuinely out-of-range numbers
	a.Jcc(x64.NE, legal)
	a.Mark(edge) // exactly 2^63: on the negative side it is the int lower bound and is accepted; on the positive side it is one unit too large
	b.get(x64.RAX, qBits)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.S, legal)
	a.Mark(out)
	b.throwWith(codeRange, "sRange")
	b.epilogue()
	a.Mark(legal)

	// load into xmm0, and round first adds 0.5
	b.get(x64.RAX, qBits)
	a.MovsdFromGPR(0, x64.RAX)
	if plusHalf {
		b.loadCell(x64.RAX, "fHalf")
		a.MovsdFromGPR(1, x64.RAX)
		a.Addsd(0, 1)
		a.MovsdToGPR(x64.RAX, 0)
		b.put(qBits, x64.RAX) // replace the original with the 64 bits after adding 0.5; all tests below use it
		a.MovsdFromGPR(0, x64.RAX)
	}
	a.CvtTSD2SI(x64.RDX, 0) // truncate toward zero
	b.put(qTrunc, x64.RDX)

	// Convert the truncated integer back to a double and compare bit patterns once more: |t| < |x| means a fractional part was cut off.
	// This must be cvtsi2sd, not movq - movq copies the 64 bits verbatim, so the integer -2
	// becomes 0xFFFFFFFFFFFFFFFE, which as a bit pattern is larger than any real number and the adjust branch would never be reached.
	a.CvtSI2SD(1, x64.RDX)
	a.MovsdToGPR(x64.RSI, 1)
	absOf(a, x64.RSI) // rsi = bit pattern of |t|
	b.get(x64.R10, qBits)
	absOf(a, x64.R10) // r10 = bit pattern of |x|
	a.Cmp(x64.RSI, x64.R10)
	done := b.label()
	a.Jcc(x64.AE, done) // no fraction cut off: the truncated value is the wanted integer
	// a fraction was cut off: on the negative side floor goes down, on the positive side ceiling goes up
	b.get(x64.RAX, qBits)
	a.Test(x64.RAX, x64.RAX)
	negative := b.label()
	a.Jcc(x64.NS, negative)
	if isFloor {
		a.AddImm(x64.RDX, -1)
	}
	a.Jmp(done)
	a.Mark(negative)
	if !isFloor {
		a.AddImm(x64.RDX, 1)
	}
	a.Mark(done)
	// The add/sub at the two slots above both land in rdx; when neither path is taken, rdx holds the truncated value itself
	a.Mov(x64.RAX, x64.RDX)
	b.epilogue()
}

// @f_floor (rcx = those 64 bits): returns rax = the integer rounded down.
func intFloor(b *rt) { roundBody(b, true, false) }

// @f_ceil (rcx = those 64 bits): returns rax = the integer rounded up.
func intCeil(b *rt) { roundBody(b, false, false) }

// @f_round (rcx = those 64 bits): returns rax = the integer rounded to nearest with .5
// advancing toward positive. It is not the same routine as @f_round in float.go, which rounds
// to p decimal digits: that one changes how many decimal places a float has, this one returns
// an integer. Both exist, each under its own registered name.
func intRound(b *rt) { roundBody(b, true, true) }

// @i_random (rcx = from, rdx = to): returns rax = an integer with from <= it < to (to is
// excluded, the same rule as `until`). The seed is taken once and kept in a static slot: on
// the first call it asks the high-resolution counter for the current tick. That counter is a
// kernel32 name @time_elapsed also uses, but NO FREQUENCY is needed here - it only has to
// differ per program start and keep moving between calls. If the tick happens to come back 0,
// an irrational constant substitutes: a xorshift state of 0 stays 0 for a hundred steps, which
// would be fake randomness that "always returns the same number". Advancing is xorshift64*:
// three shift-xor steps update the state, then multiply by a large odd number for the output -
// that generator's low bits are its worst, and the multiply spreads them. A better distribution
// can replace this step later with nothing visible outside. An empty range (from >= to,
// including from == to since to is excluded) throws code 10020 on the spot, the numeric
// group's fallback: the code table assigns 21 to overflow and 22 to division by zero, leaving
// no number for "the range is empty". The width is computed with unsigned wrap-around: as long
// as to > from, the true difference lies between 1 and 2^64-1 and the wrapped unsigned number
// IS it, so the full range `math.random(smallest int, largest int)` needs no special path. The
// modulus uses unsigned div, and `from + remainder` in two's complement lands exactly inside
// [from, to).
func iRandom(b *rt) {
	const (
		rLo   = 0 // start
		rHi   = 1 // end
		rTick = 2 // slot for the counter's return value
	)
	a := b.a
	b.prologue()
	b.put(rLo, x64.RCX)
	b.put(rHi, x64.RDX)

	empty := b.label()
	stepped := b.label()
	fresh := b.label()

	b.get(x64.RAX, rLo)
	b.get(x64.RCX, rHi)
	a.Cmp(x64.RAX, x64.RCX)
	a.Jcc(x64.GE, empty)

	b.loadCell(x64.RAX, "rndSeed")
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, stepped)
	a.LeaMem(x64.RCX, x64.RBP, int32(-8*(rTick+1)))
	b.impCall("QueryPerformanceCounter")
	b.get(x64.RAX, rTick)
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, fresh)
	a.MovImm(x64.RAX, -0x61c8864680b583ab) // 0x9E3779B97F4A7C15: the 64-bit golden ratio
	a.Mark(fresh)
	b.storeCell(x64.RAX, "rndSeed")

	a.Mark(stepped)
	b.loadCell(x64.RAX, "rndSeed")
	a.Mov(x64.RCX, x64.RAX)
	a.ShlImm(x64.RCX, 13)
	a.Xor(x64.RAX, x64.RCX)
	a.Mov(x64.RCX, x64.RAX)
	a.ShrImm(x64.RCX, 7)
	a.Xor(x64.RAX, x64.RCX)
	a.Mov(x64.RCX, x64.RAX)
	a.ShlImm(x64.RCX, 17)
	a.Xor(x64.RAX, x64.RCX)
	b.storeCell(x64.RAX, "rndSeed")
	a.MovImm(x64.RCX, 0x2545F4914F6CDD1D)
	a.Imul(x64.RAX, x64.RCX)

	b.get(x64.RCX, rHi)
	b.get(x64.RDX, rLo)
	a.Sub(x64.RCX, x64.RDX) // unsigned wraparound: when end > start this is the exact width
	a.Xor(x64.RDX, x64.RDX)
	a.Div1(x64.RCX) // rdx = remainder
	b.get(x64.RAX, rLo)
	a.Add(x64.RAX, x64.RDX)
	b.epilogue()

	a.Mark(empty)
	b.throwWith(codeEmptyRange, "sEmptyRange")
}

// @f_sqrt (rcx = those 64 bits): returns rax = its square root. A negative does not throw;
// it returns NaN - that is what IEEE specifies, and NaN is already one of this machine's three
// special values. Positive infinity returns positive infinity, and 0 and -0.0 each return
// themselves.
func fSqrt(b *rt) {
	a := b.a
	b.prologue()
	a.MovsdFromGPR(0, x64.RCX)
	a.Sqrtsd(0, 0)
	a.MovsdToGPR(x64.RAX, 0)
	b.epilogue()
}

// @f_pi(): returns rax = the 64 bits of pi. It is a zero-argument function because a
// member hanging on a group name can only be a function, the same shape as time.now() and
// environment.current_directory(); the machine's own pi is 80 bits (fldpi) and rounding it
// into a double would no longer be 3.141592653589793.
func fPi(b *rt) {
	a := b.a
	b.prologue()
	a.MovImm(x64.RAX, 0x400921FB54442D18) // 3.141592653589793
	b.epilogue()
}

// @f_sine (rcx = those 64 bits): returns rax = its sine, the argument in radians.
func fSine(b *rt) {
	a := b.a
	b.prologue()
	a.MovsdFromGPR(0, x64.RCX)
	a.MovsdStore(x64.RBP, -8, 0)
	a.FldDouble(x64.RBP, -8)
	a.Fsin()
	a.FstpDouble(x64.RBP, -8)
	a.MovsdLoad(0, x64.RBP, -8)
	a.MovsdToGPR(x64.RAX, 0)
	b.epilogue()
}

// @f_cosine (rcx = those 64 bits): returns rax = its cosine, the argument in radians.
func fCosine(b *rt) {
	a := b.a
	b.prologue()
	a.MovsdFromGPR(0, x64.RCX)
	a.MovsdStore(x64.RBP, -8, 0)
	a.FldDouble(x64.RBP, -8)
	a.Fcos()
	a.FstpDouble(x64.RBP, -8)
	a.MovsdLoad(0, x64.RBP, -8)
	a.MovsdToGPR(x64.RAX, 0)
	b.epilogue()
}

// @f_natural_log (rcx = those 64 bits): returns rax = its natural logarithm. x87 has no
// "compute ln" instruction, but fyl2x computes ST(1) x log2(ST(0)): push 1 then push x to get
// log2(x), and multiply the result by the ln(2) constant. The constant travels the already
// verified path of "movabs into a general register, then movsd into xmm" (the way @f_sqrt
// takes its argument), rather than pushing another constant onto the FPU stack - pushing it
// and dividing by it both failed to match encodings in the tests, so one fewer instruction is
// used. 0 returns negative infinity and a negative returns NaN, neither throwing - the same
// route as math.square_root's negative side.
func fNaturalLog(b *rt) {
	a := b.a
	b.prologue()
	a.MovsdFromGPR(0, x64.RCX)
	a.MovsdStore(x64.RBP, -8, 0)
	a.Fld1()
	a.FldDouble(x64.RBP, -8)
	a.Fyl2x()
	a.FstpDouble(x64.RBP, -8)
	a.MovsdLoad(0, x64.RBP, -8)
	a.MovImm(x64.RCX, 0x3FE62E42FEFA39F4) // 0.6931471805599453＝ln(2)
	a.MovsdFromGPR(1, x64.RCX)
	a.Mulsd(0, 1)
	a.MovsdToGPR(x64.RAX, 0)
	b.epilogue()
}

// @f_pow (rcx = base bits, rdx = exponent bits): returns rax = base raised to exponent.
// x87 has no single "x to the y" instruction here, so x^y = e^(y·ln x) is split into the two
// routines already present: @f_natural_log for ln x, multiply by y, then @f_exponential. A
// negative base makes ln return NaN, so the result is NaN too - the same corner as @f_natural_log
// and @f_sqrt, and nothing is thrown. Each step rounds once, so the last few ulp may differ from
// the exact value; tests compare a band rather than pinning the last digits. Both the exponent
// and ln are kept in two local slots across a call (caller-saved registers are dead afterwards).
func fPow(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RDX)          // keep the exponent across the call to @f_natural_log
	b.call("@f_natural_log")   // rcx is already the base; rax = ln(base)
	b.put(1, x64.RAX)          // keep ln across the call to @f_exponential
	b.get(x64.RCX, 0)          // bit pattern of the exponent
	a.MovsdFromGPR(0, x64.RCX) // xmm0 = exponent
	b.get(x64.RCX, 1)          // bit pattern of ln
	a.MovsdFromGPR(1, x64.RCX) // xmm1 = ln(base)
	a.Mulsd(0, 1)              // xmm0 = exponent * ln(base)
	a.MovsdToGPR(x64.RCX, 0)   // rcx = bit pattern of the product
	b.call("@f_exponential")   // rax = e^(product)
	b.epilogue()
}

// @f_random(): returns rax = the 64 bits of a float in [0,1). The state advance is
// identical to math.random (same seed, same three xorshift steps, same multiplier); only the
// ending differs: the low 53 bits of those 64 become the mantissa divided by 2^53. 53 bits is
// the most a double represents exactly, so every returned value is k/2^53, each end off by at
// most half an ulp.
func fRandomFloat(b *rt) {
	a := b.a
	b.prologue()
	// When the seed is uninitialised, obtain one from the counter first (same path as @i_random)
	b.loadCell(x64.RAX, "rndSeed")
	a.Test(x64.RAX, x64.RAX)
	stepped := b.label()
	a.Jcc(x64.NE, stepped)
	a.LeaMem(x64.RCX, x64.RBP, -24)
	b.impCall("QueryPerformanceCounter")
	b.get(x64.RAX, 2)
	fresh := b.label()
	a.Test(x64.RAX, x64.RAX)
	a.Jcc(x64.NE, fresh)
	a.MovImm(x64.RAX, -0x61c8864680b583ab) // 0x9E3779B97F4A7C15: the 64-bit golden ratio
	a.Mark(fresh)
	b.storeCell(x64.RAX, "rndSeed")

	a.Mark(stepped)
	b.loadCell(x64.RAX, "rndSeed")
	a.Mov(x64.RCX, x64.RAX)
	a.ShlImm(x64.RCX, 13)
	a.Xor(x64.RAX, x64.RCX)
	a.Mov(x64.RCX, x64.RAX)
	a.ShrImm(x64.RCX, 7)
	a.Xor(x64.RAX, x64.RCX)
	a.Mov(x64.RCX, x64.RAX)
	a.ShlImm(x64.RCX, 17)
	a.Xor(x64.RAX, x64.RCX)
	b.storeCell(x64.RCX, "rndSeed")
	a.MovImm(x64.RCX, 0x2545F4914F6CDD1D)
	a.Imul(x64.RAX, x64.RCX)

	a.ShlImm(x64.RAX, 11) // keep only the low 53 bits
	a.ShrImm(x64.RAX, 11)
	a.CvtSI2SD(0, x64.RAX)
	a.MovImm(x64.RCX, 0x4340000000000000) // 2^53
	a.MovsdFromGPR(1, x64.RCX)
	a.Divsd(0, 1)
	a.MovsdToGPR(x64.RAX, 0)
	b.epilogue()
}

// @i_sign (rcx = integer): returns rax = positive, negative or zero. Three results: above
// zero 1, below zero -1, exactly zero 0. It uses the two comparison sign bits already in use
// rather than inventing a definition of "what counts as positive".
func iSign(b *rt) {
	a := b.a
	b.prologue()
	isZero, isNeg, done := b.label(), b.label(), b.label()
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.E, isZero)
	a.Jcc(x64.S, isNeg)
	a.MovImm(x64.RAX, 1)
	a.Jmp(done)
	a.Mark(isNeg)
	a.MovImm(x64.RAX, -1)
	a.Jmp(done)
	a.Mark(isZero)
	a.Xor(x64.RAX, x64.RAX)
	a.Mark(done)
	b.epilogue()
}

// @f_sign (rcx = those 64 bits): returns rax = whether that float is positive, negative or
// zero. The comparison is on the integer pattern: removing the sign bit leaves the magnitude -
// magnitude 0 means ±0.0, and the sign bit's 1 decides direction. The comparison instruction
// (Ucomisd) is not used: this machine still faults it, as recorded in x64/asm.go. Removing
// -0.0's sign bit also leaves 0, so both zeros return 0, consistent with the rule that floats
// compare per IEEE. NaN returns 0: that is this member's fixed answer - its magnitude exceeds
// even infinity, it is neither positive nor negative, and of the three results only zero is
// left; the tests pin this rule.
func fSign(b *rt) {
	a := b.a
	b.prologue()
	b.put(0, x64.RCX)
	isZero, isNeg, done := b.label(), b.label(), b.label()
	// Magnitude: drop the sign bit (shift left one, then logical shift right one), leaving exponent and mantissa
	b.get(x64.RDX, 0)
	a.ShlImm(x64.RDX, 1)
	a.ShrImm(x64.RDX, 1)
	a.Test(x64.RDX, x64.RDX)
	a.Jcc(x64.E, isZero)
	// A magnitude greater than infinity (0x7FF0...) is NaN: use the result fixed above and go through isZero like zero
	a.MovImm(x64.RAX, 0x7FF0000000000000)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.A, isZero)
	// all that remains is the sign bit
	b.get(x64.RAX, 0)
	a.ShrImm(x64.RAX, 63)
	a.CmpImm(x64.RAX, 1)
	a.Jcc(x64.E, isNeg)
	a.MovImm(x64.RAX, 1)
	a.Jmp(done)
	a.Mark(isNeg)
	a.MovImm(x64.RAX, -1)
	a.Jmp(done)
	a.Mark(isZero)
	a.Xor(x64.RAX, x64.RAX)
	a.Mark(done)
	b.epilogue()
}

// @set_seed (rcx = that number): sets the random state and returns nothing. The number
// passed in becomes the xorshift state, and every later math.random/random_float advances from
// it, so the same program run twice returns the same sequence - which is exactly what
// reproducing an experiment or writing a test needs. 0 gets a constant substituted: a state of
// 0 stays 0 after a hundred steps, which is fake randomness that "always returns the same
// number", the same treatment as the branch where the counter returns 0 on the first call (the
// rule inside iRandom).
func setSeed(b *rt) {
	a := b.a
	b.prologue()
	a.Test(x64.RCX, x64.RCX)
	fresh := b.label()
	a.Jcc(x64.NE, fresh)
	a.MovImm(x64.RCX, -0x61c8864680b583ab) // 0x9E3779B97F4A7C15: the 64-bit golden ratio
	a.Mark(fresh)
	b.storeCell(x64.RCX, "rndSeed")
	b.epilogue()
}

// @f_tangent (rcx = those 64 bits): returns rax = the tangent, the argument in radians.
// There is no ready-made tangent instruction, but fsin and fcos each exist and dividing them
// gives it. Where the cosine is 0 (pi/2 and friends) the result is ±infinity, which is what the
// division gives under IEEE, and nothing is thrown - the same route as sqrt of a negative
// returning NaN and natural_log at 0 returning -Inf.
func fTangent(b *rt) {
	a := b.a
	b.prologue()
	a.MovsdFromGPR(0, x64.RCX)
	a.MovsdStore(x64.RBP, -8, 0) // arguments stay in the frame, read once for each pass
	a.FldDouble(x64.RBP, -8)
	a.Fsin()
	a.FstpDouble(x64.RBP, -16) // sine
	a.FldDouble(x64.RBP, -8)
	a.Fcos()
	a.FstpDouble(x64.RBP, -24) // cosine
	a.MovsdLoad(0, x64.RBP, -16)
	a.MovsdLoad(1, x64.RBP, -24)
	a.Divsd(0, 1)
	a.MovsdToGPR(x64.RAX, 0)
	b.epilogue()
}

// @f_arctangent (rcx = those 64 bits): returns rax = the arctangent, in the range -pi/2 to
// pi/2. fpatan computes the arctangent of ST(1)/ST(0) and pops, so push the argument first and
// then 1.0: the top of the stack becomes the denominator 1, the one below is x, and what comes
// out is atan(x). ±infinity returns ±pi/2, which fpatan already gives, so nothing throws.
func fArctangent(b *rt) {
	a := b.a
	b.prologue()
	a.MovsdFromGPR(0, x64.RCX)
	a.MovsdStore(x64.RBP, -8, 0)
	a.FldDouble(x64.RBP, -8)
	a.Fld1()
	a.Fpatan()
	a.FstpDouble(x64.RBP, -8)
	a.MovsdLoad(0, x64.RBP, -8)
	a.MovsdToGPR(x64.RAX, 0)
	b.epilogue()
}

// @f_log_base_10 (rcx = those 64 bits): returns rax = the base-10 logarithm. fyl2x computes
// log base 2, so multiplying the result by log10(2) converts it to base 10 - the same move as
// @f_natural_log multiplying by ln(2), one base change costing one rounding. 0 returns -Inf and
// a negative returns NaN, neither throwing (both answers were already fixed by natural log).
func fLogBase10(b *rt) {
	a := b.a
	b.prologue()
	a.MovsdFromGPR(0, x64.RCX)
	a.MovsdStore(x64.RBP, -8, 0)
	a.Fld1()
	a.FldDouble(x64.RBP, -8)
	a.Fyl2x()
	a.FstpDouble(x64.RBP, -8)
	a.MovsdLoad(0, x64.RBP, -8)
	a.MovImm(x64.RCX, 0x3FD34413509F79FF) // 0.30102999566398120＝log₁₀(2)
	a.MovsdFromGPR(1, x64.RCX)
	a.Mulsd(0, 1)
	a.MovsdToGPR(x64.RAX, 0)
	b.epilogue()
}

// @f_exponential (rcx = those 64 bits): returns rax = e raised to x. x87 only has f2xm1
// for powers of two and it is only accurate between -1 and 1, so the base is changed first:
// k = x/ln2 rounded to nearest, r = x - k*ln2 (|r| <= ln2/2, inside f2xm1's accurate range),
// e^x = 2^k * e^r with e^r = 1 + f2xm1(r*log2 e). The 2^k is supplied by fscale, whose exponent
// uses only the integer part. k and r are one rounding each, so the tail differs from the exact
// value by a few ulp - stated the same way as the natural_log entry; the tests compare against
// a band and do not pin the last two digits. Three corner cases are excluded before they reach
// that path: NaN returns NaN, x above 709.782712893384 returns +Inf, x below -745.1332191019411
// returns 0.0. The last two are exactly IEEE's results (above the largest double, below the
// smallest band) and throw nothing - the same route as text.to_float returning ±infinity past a
// double. Those three are judged on integer bit patterns, never through the comparison
// instruction (Ucomisd faults as an illegal instruction on this machine, as recorded in
// x64/asm.go): removing the sign bit leaves the magnitude, which on the positive side orders
// like the value and on the negative side needs the sign bit looked at afterwards.
func fExponential(b *rt) {
	a := b.a
	b.prologue()
	a.MovsdFromGPR(0, x64.RCX) // keep x in xmm0, later paths still need it
	isNum, notBig, notSmall := b.label(), b.label(), b.label()
	a.Mov(x64.RDX, x64.RCX)
	a.ShlImm(x64.RDX, 1)
	a.ShrImm(x64.RDX, 1)

	// NaN: magnitude greater than infinity (0x7FF0...)
	a.MovImm(x64.RAX, 0x7FF0000000000000)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.BE, isNum)
	a.MovImm(x64.RAX, 0x7FF8000000000000)
	b.epilogue()
	a.Mark(isNum)

	// Upper bound: a bit pattern whose magnitude exceeds 709.782712893384 with sign bit 0 is +Inf
	// the negative side can also exceed this magnitude, so the sign bit must be checked again
	a.MovImm(x64.RAX, 0x40862E42FEFA39EF)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.BE, notBig)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.S, notBig)
	a.MovImm(x64.RAX, 0x7FF0000000000000)
	b.epilogue()
	a.Mark(notBig)

	// Lower bound: a bit pattern whose magnitude exceeds 745.1332191019411 with sign bit 1 is 0.0
	a.MovImm(x64.RAX, 0x40874910D52D3051)
	a.Cmp(x64.RDX, x64.RAX)
	a.Jcc(x64.BE, notSmall)
	a.Test(x64.RCX, x64.RCX)
	a.Jcc(x64.NS, notSmall)
	a.Xor(x64.RAX, x64.RAX)
	b.epilogue()
	a.Mark(notSmall)

	a.MovsdStore(x64.RBP, -8, 0) // keep the original x in the frame
	// k = nearest integer to x/ln2, kept in the frame for fscale to use as the exponent
	a.MovImm(x64.RCX, 0x3FE62E42FEFA39EF) // ln(2)
	a.MovsdFromGPR(1, x64.RCX)
	a.MovsdLoad(0, x64.RBP, -8)
	a.Divsd(0, 1)
	a.Roundsd(0, 0, 0) // nearest integer (ties to even), same rule as math.round
	a.MovsdStore(x64.RBP, -16, 0)
	// r = x - k*ln2: k is still in xmm0, read x from the frame once more
	a.Mulsd(0, 1) // xmm0 = k·ln2
	a.MovsdLoad(1, x64.RBP, -8)
	a.Subsd(1, 0) // xmm1 = r，|r| ≤ ln2/2
	// e^r = 1 + f2xm1(r·log₂e)
	a.MovImm(x64.RCX, 0x3FF71547652B82FE) // log₂(e)
	a.MovsdFromGPR(0, x64.RCX)
	a.Mulsd(1, 0)
	a.MovsdStore(x64.RBP, -24, 1)
	a.FldDouble(x64.RBP, -24)
	a.F2xm1()
	a.Fld1()
	a.FAddP()
	a.FstpDouble(x64.RBP, -24) // e^r
	// multiply by 2^k: fscale wants the value on top of the stack and the exponent next
	a.FldDouble(x64.RBP, -16) // k (double precision, fscale takes its integer part)
	a.FldDouble(x64.RBP, -24) // e^r
	a.Fscale()
	a.FstpDouble(x64.RBP, -24)
	// fscale only changes the top of stack, so k remains pushed next: without popping, each call takes another slot,
	// after eight calls the stack is full and every later call computes NaN. Pop it here into an empty frame slot.
	a.FstpDouble(x64.RBP, -32)
	a.MovsdLoad(0, x64.RBP, -24)
	a.MovsdToGPR(x64.RAX, 0)
	b.epilogue()
}
