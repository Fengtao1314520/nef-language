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

// Package rtfloat is the reference implementation of `float` printing: shortest roundtrip,
// and always with a decimal point. The rule had to be written correctly before being encoded:
// @put_float does the same thing in bare machine code, and a shortest-roundtrip mistake is
// extremely hard to see - printing one digit too few for `0.1+0.2`, or printing `3` for `3.0`,
// never fails a compile. So this side fixes the rules in Go and compares against strconv over
// a hundred thousand random doubles; the machine-code version must translate it step by step,
// and the value-by-value comparison between the two IS that translation's acceptance test.
// This version uses exact arithmetic from math/big and never takes a floating-point shortcut,
// because an approximate digit count is exactly what produces the "looks right but is not the
// same number when typed back" bug.
package rtfloat

import (
	"math"
	"math/big"
	"strconv"
	"strings"
)

// Shortest returns the decimal form of v, under three hard rules: shortest - the
// digit count is the minimum that still reads back as the same number; always with a decimal
// point - `3.0` may not print as `3`; and no hidden error - `0.1 + 0.2` prints as
// `0.30000000000000004`. Infinity and not-a-number are written `Inf` / `-Inf` / `NaN` (the sign
// is kept for Inf, dropped for NaN), the same spelling Go's `fmt` and C's `printf` use.
// The machine-code @put_float follows the same wording.
func Shortest(v float64) string {
	if math.IsNaN(v) {
		return "NaN"
	}
	if math.IsInf(v, 1) {
		return "Inf"
	}
	if math.IsInf(v, -1) {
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

	// Try from one significant digit upward: the first count that reads back as the same
	// number is the answer. 17 digits always suffice - any double is representable with 17
	// significant digits.
	for p := 1; p <= 17; p++ {
		s := RoundTo(v, p)
		if back, err := strconv.ParseFloat(s, 64); err == nil && back == v {
			return sign + withDot(s)
		}
	}
	return sign + withDot(strconv.FormatFloat(v, 'f', 16, 64))
}

// RoundTo rounds v to p significant digits toward nearest and returns a decimal string with
// no sign and no exponent. Trailing zeroes are dropped (`1.500` becomes `1.5`):
// fewer digits, same value. It is exported so the tests can try digit counts one by one -
// "could it be shorter" can only be checked that way.
func RoundTo(v float64, p int) string {
	r := new(big.Rat).SetFloat64(v) // the exact value of v: a double is rational, so nothing is lost here
	e := decExp(r)                  // the first significant digit sits in the 10^e decade
	digits, e := roundDigits(r, e, p)

	// Where the decimal point goes: the integer part occupies e+1 digits.
	switch head := e + 1; {
	case head >= len(digits):
		return digits + strings.Repeat("0", head-len(digits))
	case head <= 0:
		return "0." + strings.Repeat("0", -head) + digits
	default:
		return digits[:head] + "." + digits[head:]
	}
}

// roundDigits returns p significant digits (or p+1 after a carry) and the position of the
// first digit.
func roundDigits(r *big.Rat, e, p int) (string, int) {
	// Multiply v by 10^(p-1-e) so the integer part is exactly p digits, then round to nearest.
	scale := new(big.Rat).Mul(r, pow10(p-1-e))
	num, den := scale.Num(), scale.Denom()
	n := new(big.Int).Quo(num, den)
	rem := new(big.Int).Rem(num, den)
	// Round to nearest; on an exact tie, round toward the **even** side.
	// The tie-breaking direction is not specified by the language rules (which only fix
	// "shortest roundtrip"), so this follows the default rounding of strconv and IEEE:
	// re-copying the same digits never changes them, and no bias is introduced toward one side.
	switch twice := new(big.Int).Lsh(rem, 1).Cmp(den); {
	case twice > 0:
		n.Add(n, big.NewInt(1))
	case twice == 0 && n.Bit(0) == 1:
		n.Add(n, big.NewInt(1))
	}
	digits := n.String()
	if len(digits) > p { // 9.99 rounded to two digits is 10: one extra digit, the point shifts right
		digits = digits[:len(digits)-1]
		e++
	}
	digits = strings.TrimRight(digits, "0")
	if digits == "" {
		digits = "0"
	}
	return digits, e
}

// decExp returns the e with 10^e <= v < 10^(e+1), comparing exact integer powers the whole
// way with no approximation. Double precision spans 10^-324 to 10^308, so a bisection box of
// +/-340 is enough.
func decExp(r *big.Rat) int {
	lo, hi := -340, 340
	for lo < hi {
		mid := (lo + hi + 1) / 2
		if r.Cmp(pow10(mid)) >= 0 {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return lo
}

// pow10 returns the exact rational 10^n. n may be negative: 10^-3 is 1/1000. Doubles stay
// between 10^-340 and 10^340, so that whole band is computed once and kept: digit counting
// compares against it, and trying one digit at a time calls it hundreds of times - building a
// 340-digit integer each time would be wasteful.
func pow10(n int) *big.Rat { return powers[n+340] }

var powers = func() [681]*big.Rat {
	var out [681]*big.Rat
	for i := range out {
		n := i - 340
		a := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(abs(n))), nil)
		if n >= 0 {
			out[i] = new(big.Rat).SetInt(a)
		} else {
			out[i] = new(big.Rat).SetFrac(big.NewInt(1), a)
		}
	}
	return out
}()

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// withDot guarantees the decimal point is always present: `3` is written `3.0` and
// `1000000` is written `1000000.0` - the rule requires always having a decimal point.
func withDot(s string) string {
	if strings.Contains(s, ".") {
		return s
	}
	return s + ".0"
}
