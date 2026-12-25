// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package rtfloat_test

import (
	"fmt"
	"math"
	"testing"

	"neflang.org/nf/internal/rtfloat"
)

// The fixed-length version is the blueprint for @put_float: it must be byte-for-byte identical
// to the math/big version, and it deliberately hits the hardest places - integer powers of 2
// (the gaps to its upper and lower neighbors are not the same width), subnormals, and the one
// that is one position less in each binade. If these places are right, the machine code copied
// from them is right.

// TestFixedMatchesBigReference is the "blueprint and reference implementation match value by
// value" test.
func TestFixedMatchesBigReference(t *testing.T) {
	if testing.Short() {
		t.Skip("exhaustive fixed-point test skipped in -short mode")
	}
	bad := 0
	for _, v := range sampleValues(100000) {
		want := rtfloat.Shortest(v)
		got, err := tryFixed(v)
		if err != nil {
			t.Fatalf("%v (%x): the fixed-length version blew up: %v", v, math.Float64bits(v), err)
		}
		if got != want {
			bad++
			if bad <= 10 {
				t.Errorf("%v (%x): the fixed-length version gives %q, the reference version gives %q", v, math.Float64bits(v), got, want)
			}
		}
	}
	if bad > 0 {
		t.Fatalf("there are %d values where the fixed-length version and the reference version disagree", bad)
	}
}

// TestFixedOnEveryPowerOfTwo hits every power of 2 along with two slots above and below it:
// these positions expand to the longest in decimal, and the neighbor gaps differ from elsewhere;
// almost all the corners of the shortest round-trip are squeezed here.
func TestFixedOnEveryPowerOfTwo(t *testing.T) {
	if testing.Short() {
		t.Skip("exhaustive power-of-two test skipped in -short mode")
	}
	n := 0
	for e := -1074; e <= 1023; e++ {
		v := math.Ldexp(1, e)
		if math.IsInf(v, 0) || v == 0 {
			continue
		}
		for _, d := range []int64{-2, -1, 0, 1, 2} {
			x := math.Float64frombits(math.Float64bits(v) + uint64(d))
			if math.IsInf(x, 0) || math.IsNaN(x) {
				continue
			}
			want, got := rtfloat.Shortest(x), mustFixed(t, x)
			if got != want {
				t.Fatalf("%v (%x): the fixed-length version %q, the reference version %q", x, math.Float64bits(x), got, want)
			}
			if back := mustParse(t, got); back != x {
				t.Fatalf("%v (%x) printed as %q, copied back is %v", x, math.Float64bits(x), got, back)
			}
			n++
		}
	}
	// The one just below each binade boundary: mantissa all ones
	for e := -1070; e <= 1022; e++ {
		v := math.Nextafter(math.Ldexp(1, e), 0)
		if v == 0 || math.IsNaN(v) {
			continue
		}
		if got, want := mustFixed(t, v), rtfloat.Shortest(v); got != want {
			t.Fatalf("2^%d 减一格：定长版 %q，参考版 %q", e, got, want)
		}
	}
	if n < 10000 {
		t.Fatalf("这一轮才撞了 %d 个值，不像话", n)
	}
}

// TestFixedOnSubnormals walks the subnormal region on its own: there is no implicit leading bit
// there, and neighbor spacing differs from the normal region, making it easy to get ties-to-even wrong.
func TestFixedOnSubnormals(t *testing.T) {
	if testing.Short() {
		t.Skip("exhaustive subnormal test skipped in -short mode")
	}
	for i := uint64(1); i < 1<<12; i++ {
		v := math.Float64frombits(i)
		if got, want := mustFixed(t, v), rtfloat.Shortest(v); got != want {
			t.Fatalf("%v（%x）：定长版 %q，参考版 %q", v, i, got, want)
		}
	}
	for i := uint64(1) << 50; i < (uint64(1)<<50)+(1<<12); i++ {
		v := math.Float64frombits(i)
		if got, want := mustFixed(t, v), rtfloat.Shortest(v); got != want {
			t.Fatalf("%v（%x）：定长版 %q，参考版 %q", v, i, got, want)
		}
	}
}

// tryFixed catches the fixed-width version's panic and names the value - a width that is too
// small must be called out, otherwise the test only says "crashed" and one must guess which step overflowed.
func tryFixed(v float64) (out string, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("%v", r)
		}
	}()
	return rtfloat.ShortestFixed(v), nil
}

func mustFixed(t *testing.T, v float64) string {
	t.Helper()
	s, err := tryFixed(v)
	if err != nil {
		t.Fatalf("%v（%x）：定长版炸了：%v", v, math.Float64bits(v), err)
	}
	return s
}
