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

// fixed.go is the version of Shortest that can be written out in machine code: no math/big,
// only a fixed-length array of 32-bit limbs and four operations (multiply by a power of ten,
// shift, compare, divide by a power of ten). It is the drawing for @put_float: the machine-code
// version follows these steps one by one, and the two sides are accepted by the same
// value-by-value comparison test. A shortest-roundtrip bug never fails the compile,
// so Go resolves the open questions first (is the fixed width enough, how does a tie round,
// does a boundary count) and only translation is left for machine code. Nothing is
// approximated: every comparison is an exact integer comparison, with no assumption that
// floating point is good enough.
package rtfloat

import (
	"math"
	"strconv"
	"strings"
)

// limbs is the width of the fixed-size big integer. The widest case is 2^-1074 spread out
// in decimal (751 significant digits, about 2494 bits), plus the 2^1080*5^1080 both sides are
// multiplied by during comparison (about 3570 bits), so 130 32-bit limbs (4160 bits) leave room
// at both ends.
const limbs = 130

type bn struct{ a [limbs]uint32 }

func (z *bn) setU64(v uint64) {
	for i := range z.a {
		z.a[i] = 0
	}
	z.a[0] = uint32(v)
	z.a[1] = uint32(v >> 32)
}

func (z *bn) mulSmall(k uint32) {
	var carry uint64
	for i := range z.a {
		p := uint64(z.a[i])*uint64(k) + carry
		z.a[i] = uint32(p)
		carry = p >> 32
	}
	if carry != 0 {
		panic("fixed-size big integer overflow: limbs is too small")
	}
}

func (z *bn) shlBits(n uint) {
	if n == 0 {
		return
	}
	w := int(n / 32)
	b := n % 32
	for i := limbs - 1; i >= 0; i-- {
		var v uint64
		if i >= w {
			v = uint64(z.a[i-w]) << b
			if b > 0 && i > w {
				v |= uint64(z.a[i-w-1]) >> (32 - b)
			}
		}
		z.a[i] = uint32(v)
	}
}

// divSmall divides z by k, returns the remainder and leaves the quotient in z. Taking
// decimal digits one at a time is dividing by 10 repeatedly.
func (z *bn) divSmall(k uint32) uint32 {
	var rem uint64
	for i := limbs - 1; i >= 0; i-- {
		cur := rem<<32 | uint64(z.a[i])
		z.a[i] = uint32(cur / uint64(k))
		rem = cur % uint64(k)
	}
	return uint32(rem)
}

func (z *bn) cmp(y *bn) int {
	for i := limbs - 1; i >= 0; i-- {
		if z.a[i] != y.a[i] {
			if z.a[i] > y.a[i] {
				return 1
			}
			return -1
		}
	}
	return 0
}

func (z *bn) bits() uint {
	for i := limbs - 1; ; i-- {
		if z.a[i] != 0 {
			return uint(i)*32 + uint(32-bitsLeadingZero32(z.a[i]))
		}
		if i == 0 {
			return 0
		}
	}
}

func bitsLeadingZero32(v uint32) int {
	n := 0
	for v&0x80000000 == 0 && v != 0 {
		v <<= 1
		n++
	}
	if v == 0 {
		return 32
	}
	return n
}

// mulPow multiplies z by 2^p and then by 5^q: this is how two sides get pulled onto a
// common denominator.
func (z *bn) mulPow(p, q uint) {
	z.shlBits(p)
	for i := uint(0); i < q; i++ {
		z.mulSmall(5)
	}
}

// ShortestFixed returns the same string as Shortest, only it stays on fixed-size big
// integers the whole way. The two implementations are compared value by value in the tests, so
// this one can serve as the blueprint for machine code.
func ShortestFixed(v float64) string {
	switch {
	case math.IsNaN(v):
		return "NaN"
	case math.IsInf(v, 1):
		return "Inf"
	case math.IsInf(v, -1):
		return "-Inf"
	}
	sign := ""
	if math.Signbit(v) {
		sign = "-"
		v = -v
	}
	if v == 0 {
		return sign + "0.0"
	}

	m, e := decompose(v) // v = m * 2^e, m is an integer

	// The exact decimal digit string, by two routes: when e >= 0 the value is already an
	// integer, so shift left and the decimal point does not move; when e < 0, 2^e = 5^|e| /
	// 10^|e|, so multiply by 5 and push the point |e| places to the left. The multiply-by-five
	// step cannot be shared: doing it for e > 0 too inflates the width to something like 10^1665.
	var z bn
	z.setU64(m)
	scale := 0
	if e >= 0 {
		z.shlBits(uint(e))
	} else {
		for i := 0; i < -e; i++ {
			z.mulSmall(5)
		}
		scale = e
	}
	digits := decimalDigits(&z) // most significant digit first
	e10 := len(digits) - 1 + scale

	// Interval endpoints: c inside (lo, hi) always rounds to v; exactly on an endpoint,
	// round-half-to-even decides the assignment.
	//
	// lo has two cases: when v is an exact power of two (mantissa exactly 2^52), its
	// **lower neighbor** is only half a ulp away - the previous decade has one more mantissa
	// bit and one less exponent, so the gap below is 2^(e-1) and the midpoint is v - 2^(e-2).
	// The smallest normal (2^-1022) is excluded: its lower neighbor is subnormal with the
	// same gap as usual. hi needs no split: the upper neighbor is always 2^e, except the
	// largest double which has no upper neighbor.
	loK, loJ := uint64(2*m-1), e-1
	if m == 1<<52 && e > -1074 {
		loK, loJ = 4*m-1, e-2
	}
	hiK, hiJ := uint64(2*m+1), e-1

	for p := 1; p <= 17; p++ {
		d, s, grew := roundSignificant(digits, p, e10)
		if d == "" {
			continue
		}
		_ = grew
		switch {
		case tiesAway(d, s, u2{loK, loJ}, u2{hiK, hiJ}, e, m):
			continue // exactly on the midpoint, and round-half-to-even assigns it to the neighbor
		case inside(d, s, u2{loK, loJ}, u2{hiK, hiJ}, e):
			return sign + layout(d, s)
		}
	}
	// 17 digits always suffice; reaching here is a safety net for the arithmetic: return the
	// full string (at most 17 digits) as-is.
	tail := digits
	if len(tail) > 17 {
		tail = tail[:17]
	}
	return sign + layout(string(trimZeros(tail)), e10-len(tail)+1)
}

// decompose splits v into m * 2^e, where m is an integer of at most 53 bits (including the
// implicit one).
func decompose(v float64) (uint64, int) {
	bits := math.Float64bits(v)
	exp := int((bits >> 52) & 0x7FF)
	mant := bits & ((uint64(1) << 52) - 1)
	if exp == 0 { // subnormal: no implicit bit, exponent fixed at -1074
		return mant, -1074
	}
	return mant | (uint64(1) << 52), exp - 1075
}

// roundSignificant takes p significant digits off digits, rounding to nearest with ties to
// even. It returns the rounded digit string (trailing zeroes removed), the power of ten that
// string should be multiplied by, and whether a carry pushed it one digit wider.
func roundSignificant(digits []byte, p, e10 int) (string, int, bool) {
	head := p
	grew := false
	if len(digits) <= p {
		head = len(digits) // fewer digits than p: the whole string is the result, no need to look further
	}
	q := make([]byte, head)
	copy(q, digits[:head])
	if head == p && len(digits) > p {
		next := digits[p]
		sticky := anyNonZero(digits[p+1:])
		// Round up if past the midpoint; on an exact tie, round up only if the last kept digit is odd (ties to even)
		if next > '5' || (next == '5' && (sticky || isOdd(q))) {
			grew = carryUp(q)
		}
	}
	trimmed := trimZeros(q)
	// The most significant digit of the string sits in the 10^(e10+grew) decade, so the trailing power adjusts accordingly
	s := e10 + boolToInt(grew) - (len(q) - 1)
	s += len(q) - len(trimmed)
	return string(trimmed), s, grew
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// u2 is one binary endpoint: coefficient * 2^power. Each end of the interval is such a
// number, with a small coefficient that fits in uint64 (the 2m+/-1 kind); only during comparison
// does it grow into a big integer along with the common scale.
type u2 struct {
	k uint64
	j int
}

// inside decides whether d * 10^s falls into the range that rounds to v. Each side carries
// both a power of two and a power of five, so both are multiplied by 2^u*5^v to become integers
// first - no approximation at all. The lower bound counts as closed: the
// exactly-on-the-endpoint case was already screened by tiesAway, so what reaches here genuinely
// lies nearer to v.
func inside(d string, s int, lo, hi u2, e int) bool {
	var L, R bn
	u, v := commonScale(s, lo.j)
	L.setU64(parseU64(d))
	L.mulPow(scaled(s, u), scaled(s, v))
	R.setU64(lo.k)
	R.mulPow(scaled(lo.j, u), v)
	if L.cmp(&R) < 0 {
		return false
	}
	if e >= 1023 { // the largest double: no upper neighbor, so no upper bound
		return true
	}
	R.setU64(hi.k)
	R.mulPow(scaled(hi.j, u), v)
	return L.cmp(&R) <= 0
}

// tiesAway decides whether d * 10^s sits exactly on an endpoint and, under
// round-half-to-even, does not belong to v. When v's mantissa m is even, both endpoints round
// to v and it passes; when m is odd, both sides must be given to the neighbor.
func tiesAway(d string, s int, lo, hi u2, e int, m uint64) bool {
	if m%2 == 0 {
		return false
	}
	var L, R bn
	u, v := commonScale(s, lo.j)
	L.setU64(parseU64(d))
	L.mulPow(scaled(s, u), scaled(s, v))
	R.setU64(lo.k)
	R.mulPow(scaled(lo.j, u), v)
	if L.cmp(&R) == 0 {
		return true
	}
	R.setU64(hi.k)
	R.mulPow(scaled(hi.j, u), v)
	return L.cmp(&R) == 0
}

// commonScale returns u and v such that multiplying both sides by 2^u*5^v makes everything
// an integer. On the decimal side 10^s = 2^s*5^s, so a negative s needs two top-ups; the
// exponent j on the binary side is handled the same way. jmin is the lower endpoint's power of
// two, and the upper one is never smaller, so one computation covers both.
func commonScale(s, jmin int) (uint, uint) {
	u, v := uint(0), uint(0)
	if s < 0 {
		u = uint(-s)
		v = uint(-s)
	}
	if -jmin > int(u) {
		u = uint(-jmin)
	}
	return u, v
}

// scaled combines the 2^power a side already carries with the common 2^u. A negative
// exponent must be added before converting to unsigned: uint(n) would wrap into an astronomical
// number and the shift would corrupt the whole comparison - no error is raised, the printed
// value simply carries extra digits.
func scaled(n int, u uint) uint {
	m := n + int(u)
	if m < 0 {
		panic("common scale is too small: the power of two is still negative")
	}
	return uint(m)
}

func anyNonZero(d []byte) bool {
	for _, c := range d {
		if c != '0' {
			return true
		}
	}
	return false
}

func isOdd(d []byte) bool { return len(d) > 0 && (d[len(d)-1]-'0')%2 == 1 }

// carryUp adds one to this digit string and reports whether it grew a digit (999 -> 1000).
func carryUp(d []byte) bool {
	for i := len(d) - 1; i >= 0; i-- {
		if d[i] == '9' {
			d[i] = '0'
			continue
		}
		d[i]++
		return false
	}
	d[0] = '1' // all 9s: one extra digit, leading 1, the rest already 0
	return true
}

func trimZeros(d []byte) []byte {
	i := len(d)
	for i > 1 && d[i-1] == '0' {
		i--
	}
	return d[:i]
}

// decimalDigits returns the decimal digits of z, most significant first, by dividing by 10
// one digit at a time and collecting the remainders.
func decimalDigits(z *bn) []byte {
	var work bn
	work = *z
	var out []byte
	for work.bits() > 0 {
		r := work.divSmall(10)
		out = append(out, byte('0')+byte(r))
	}
	if len(out) == 0 {
		out = append(out, '0')
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func parseU64(d string) uint64 {
	v, err := strconv.ParseUint(d, 10, 64)
	if err != nil {
		panic("significant digit string does not parse as an integer: " + d)
	}
	return v
}

// layout arranges "the digits d * 10^s" into the shape the rules require: no exponent
// notation, and always a decimal point. s is the position of the LAST digit of the string, so
// the number of digits before the point is len(digits)+s. Three arrangements: everything lands
// after the point (leading zeroes), the point falls inside the string, or zeroes are appended
// and a ".0" is written.
func layout(d string, s int) string {
	head := len(d) + s // number of digits before the decimal point
	switch {
	case head <= 0:
		return "0." + strings.Repeat("0", -head) + d
	case head >= len(d):
		return d + strings.Repeat("0", head-len(d)) + ".0"
	default:
		return d[:head] + "." + d[head:]
	}
}
