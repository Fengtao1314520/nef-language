// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"math"
	"math/rand"
	"strconv"
	"strings"
	"testing"

	"neflang.org/nf/internal/rtfloat"
)

// TestPrintFloatMatchesReference: compares the machine code implementation with Go's reference
// implementation value by value, character by character: the printed string must be exactly the
// same. When the "copying back gives the same number" rule is violated, no compile error is
// reported, only silently one digit more or less, so this test covers subnormals, integer powers
// of 2, and upper/lower endpoints.
func TestPrintFloatMatchesReference(t *testing.T) {
	var one, zero, v01, v02 = 1.0, 0.0, 0.1, 0.2
	vals := []float64{
		0, math.Copysign(0, -1), one, -one, 0.5, -0.5, 3, 100, 1e6,
		v01, v02, 0.3, v01 + v02, one / 3, 3.141592653589793, 2.718281828459045,
		123456789.123456789, 1e22, 1e23, 9007199254740992.0, 9007199254740994.0,
		math.MaxFloat64, math.SmallestNonzeroFloat64, math.MaxFloat64 / 2, math.Sqrt(2),
		one / zero, -one / zero, zero / zero,
	}
	// Every integer power of 2, plus one ulp above and below: the half-ulp branch and tie-to-even
	// are both hidden here
	for _, e := range []int{-1074, -1073, -1023, -1022, -1021, -1000, -750, -500, -324,
		-309, -308, -200, -100, -53, -52, -27, -4, -1, 0, 1, 2, 3, 21, 22, 23, 60,
		100, 500, 971, 1022, 1023} {
		v := math.Ldexp(1, e)
		vals = append(vals, v, math.Nextafter(v, math.Inf(1)), math.Nextafter(v, math.Inf(-1)))
	}
	// Add a batch of random values: shortest representation is most likely to err in the "just
	// enough digits" corner, which regular values cannot cover
	rnd := rand.New(rand.NewSource(20260930))
	for i := 0; i < 400; i++ {
		v := math.Float64frombits(rnd.Uint64())
		if math.IsNaN(v) {
			continue
		}
		vals = append(vals, v)
	}

	var src, want strings.Builder
	texts := make([]string, len(vals))
	for i, v := range vals {
		texts[i] = literal(v)
		src.WriteString("console.print(" + texts[i] + ")\n")
		want.WriteString(rtfloat.Shortest(v) + "\n")
	}
	got, code := run(t, src.String())
	if code != 0 {
		t.Fatalf("退出码 %d，要 0", code)
	}
	gots := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	wants := strings.Split(strings.TrimSuffix(want.String(), "\n"), "\n")
	if len(gots) != len(wants) {
		t.Fatalf("印了 %d 行，要 %d 行：\n%s", len(gots), len(wants), got)
	}
	bad := 0
	for i, g := range gots {
		if g != wants[i] {
			bad++
			if bad <= 12 {
				t.Errorf("%s (%v): machine code gives %q, reference gives %q",
					texts[i], vals[i], trim(g), trim(wants[i]))
			}
		}
	}
	if bad > 0 {
		t.Fatalf("%d/%d values do not match", bad, len(gots))
	}
}

// TestFloatCompareMatchesIEEE: verifies float comparison rules: all six comparisons follow IEEE,
// NaN in magnitude comparisons is always false, NaN != anything is true, -0.0 == 0.0.
// Origin of this test: once ucomisd encoding was wrong, only printing worked, all comparisons
// became illegal instructions, and no test caught it at the time, so here all six operators × a
// batch of corner values are laid out.
func TestFloatCompareMatchesIEEE(t *testing.T) {
	inf, negInf, nan := math.Inf(1), math.Inf(-1), math.NaN()
	vals := []float64{0, math.Copysign(0, -1), 1, -1, 0.5, -0.5, 2, -2, inf, negInf, nan}
	ops := []string{"<", "<=", ">", ">=", "==", "!="}

	var src strings.Builder
	var want []string
	for _, x := range vals {
		for _, y := range vals {
			for _, op := range ops {
				a, b := literal(x), literal(y)
				src.WriteString("console.print(" + a + " " + op + " " + b + ")\n")
				want = append(want, ieee(x, y, op))
			}
		}
	}
	got, code := run(t, src.String())
	if code != 0 {
		t.Fatalf("退出码 %d，要 0", code)
	}
	gots := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(gots) != len(want) {
		t.Fatalf("印了 %d 行，要 %d 行", len(gots), len(want))
	}
	bad := 0
	for i, g := range gots {
		if g != want[i] {
			bad++
			if bad <= 12 {
				t.Errorf("%s（第 %d 行）：机器码给 %q，IEEE 给 %q", opAt(ops, i), i+1, g, want[i])
			}
		}
	}
	if bad > 0 {
		t.Fatalf("%d／%d 个比较对不上 IEEE", bad, len(gots))
	}
}

// ieee is the Go-side reference: float64 comparison follows IEEE, including NaN behavior.
func ieee(x, y float64, op string) string {
	var r bool
	switch op {
	case "<":
		r = x < y
	case "<=":
		r = x <= y
	case ">":
		r = x > y
	case ">=":
		r = x >= y
	case "==":
		r = x == y
	case "!=":
		r = x != y
	}
	return strconv.FormatBool(r)
}

// opAt locates the operator by line number on failure: six operators rotate, and the line number modulo six maps back to the operator.
func opAt(ops []string, i int) string { return ops[i%len(ops)] }

// literal writes a double as a Nef-recognized literal: only "digit.digit" form, no exponent form.
// Infinity and NaN have no literal form and are built by division - the language rule is that this division does not raise and follows IEEE semantics.
func literal(v float64) string {
	switch {
	case math.IsNaN(v):
		return "0.0 / 0.0"
	case math.IsInf(v, 1):
		return "1.0 / 0.0"
	case math.IsInf(v, -1):
		return "-1.0 / 0.0"
	}
	s := strconv.FormatFloat(v, 'f', -1, 64)
	if !strings.Contains(s, ".") {
		return s + ".0"
	}
	if strings.HasSuffix(s, ".") {
		return s + "0"
	}
	return s
}

// trim shows only a few leading and trailing digits on failure: subnormal strings have over three hundred zeros, and printing them all hides the real difference.
func trim(s string) string {
	if len(s) <= 40 {
		return s
	}
	return s[:20] + "…" + s[len(s)-19:]
}

// TestFloatModulo checks the `%` rule for fractions: fmod semantics, sign of the dividend, and a zero divisor of 0.0 yields NaN rather than a raise.
// Go's math.Mod is fmod and serves as the reference, with four sign corners plus random values.
//
// Pairs with a huge quotient are included on purpose: the backend used to subtract per exponent band
// instead of x - trunc(x/y)*y, and forms like 1e300 %% 7.0 must still match fmod exactly.
func TestFloatModulo(t *testing.T) {
	pairs := [][2]float64{
		{7.5, 2.0}, {-7.5, 2.0}, {7.5, -2.0}, {-7.5, -2.0},
		{5.0, 2.5}, {1.0, 3.0}, {2.0, 2.0}, {0.0, 3.0},
		{7.5, 0.0}, {-7.5, 0.0}, {0.0, 0.0},
		{math.Inf(1), 2.0}, {0.1, 0.3}, {1023.75, 3.0}, {-8.5, 4.0},
		{1e300, 7.0}, {math.MaxFloat64, 1e-300}, {-1e-300, 3.0},
		{math.Copysign(0, -1), 2.0}, {2.0, math.Inf(1)},
	}
	rnd := rand.New(rand.NewSource(20260930))
	for i := 0; i < 60; i++ {
		a := (float64(rnd.Int63n(1<<30)) / 1024.0) * float64(rnd.Intn(2)*2-1)
		b := float64(rnd.Int63n(1<<20)) / 4096.0
		if b == 0 {
			continue
		}
		pairs = append(pairs, [2]float64{a, b})
	}

	var src, want strings.Builder
	for _, p := range pairs {
		src.WriteString("console.print((" + literal(p[0]) + ") % (" + literal(p[1]) + "))\n")
		want.WriteString(rtfloat.Shortest(math.Mod(p[0], p[1])) + "\n")
	}
	got, code := run(t, src.String())
	if code != 0 {
		t.Fatalf("退出码 %d，要 0", code)
	}
	gots := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	wants := strings.Split(strings.TrimSuffix(want.String(), "\n"), "\n")
	if len(gots) != len(wants) {
		t.Fatalf("印了 %d 行，要 %d 行：\n%s", len(gots), len(wants), got)
	}
	for i, g := range gots {
		if g != wants[i] {
			t.Errorf("第 %d 对 %v %% %v：机器码给 %q，Go 的 fmod 给 %q",
				i+1, pairs[i][0], pairs[i][1], trim(g), trim(wants[i]))
		}
	}
}
