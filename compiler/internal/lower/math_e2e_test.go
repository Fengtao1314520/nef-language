// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// TestMathGroupRun: covers the group absolute_value/floor/ceiling/round/minimum/maximum/power.
// Expected strings come from actual runs; the rounding lines focus on verifying two corners
// established by the language:
// `.5` always rounds toward the positive direction on the number line (round(-2.5) is -2 not -3),
// and on the negative side floor and truncation toward zero are separated.
func TestMathGroupRun(t *testing.T) {
	got, code := run(t, `console.print(math.absolute_value(-7), math.absolute_value(-7.5), math.absolute_value(7))
let x:float = math.absolute_value(-3.25)
console.print(x)
console.print(math.floor(2.9), math.ceiling(2.1), math.round(2.5))
console.print(math.floor(-2.1), math.ceiling(-2.9), math.round(-2.5), math.round(-2.6))
console.print(math.floor(-3.0), math.ceiling(-3.0), math.round(-0.5), math.round(0.4))
console.print(math.floor(-0.0), math.ceiling(-0.0), math.floor(0.0))
console.print(math.smaller(3, 7), math.larger(3.5, 1.25), math.smaller(-1, -5), math.larger(0, 0))
console.print(math.power_int(2, 10), math.power_int(0, 0), math.power_int(-2, 3), math.power_int(5, 1))
console.print(math.power_int(2, 62), math.power_int(3, 20), math.power_int(10, 18), math.power_int(1, 1000))
let b:byte = 200
console.print(math.absolute_value(b))
let f:float = 2.0
console.print(math.smaller(f, 5.0), math.larger(f, 5.0))
`)
	want := "7 7.5 7\n3.25\n2 3 3\n-3 -2 -2 -3\n-3 -3 0 0\n0 0 0\n" +
		"3 3.5 -5 0\n1024 1 -8 5\n4611686018427387904 3486784401 1000000000000000000 1\n200\n2.0 5.0\n"
	if got != want || code != 0 {
		t.Fatalf("those seven math members are wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestFloatPower: pins math.power: two floats computing a power, using e^(y*ln x) in two steps,
// the last few digits differ by a few ulps, so verify by interval, do not assert the last two
// digits. Negative base returns NaN (same tier as natural_log, square_root).
// Integer powers are still handled by power_int; negative exponents and overflow both throw those
// two messages.
func TestFloatPower(t *testing.T) {
	got, code := run(t, `
console.print(math.power(2.0, 10.0) > 1023.9999, math.power(2.0, 10.0) < 1024.0001)
console.print(math.power(2.0, 0.5) > 1.41421355, math.power(2.0, 0.5) < 1.41421357)
console.print(math.power(4.0, 0.5) > 1.9999999, math.power(4.0, 0.5) < 2.0000001)
console.print(math.power(9.0, 0.5) > 2.9999999, math.power(9.0, 0.5) < 3.0000001)
console.print(math.power(5.0, 0.0), math.power(1.0, 1000.0))
console.print(math.power(0.0 - 2.0, 3.0) != math.power(0.0 - 2.0, 3.0))
console.print(math.power_int(2, 10), math.power_int(-2, 3))
`)
	want := "true true\ntrue true\ntrue true\ntrue true\n1.0 1.0\ntrue\n1024 -8\n"
	if got != want || code != 0 {
		t.Fatalf("decimal power is wrong:\n got %q code %d\nwant %q", got, code, want)
	}
	// The decimal path does not even accept integer float literals: giving 2 instead of 2.0 is
	// refused on the spot.
	if err := compileErr("console.print(math.power(2, 3.0))\n"); err == nil ||
		!strings.Contains(err.Error(), "expected float, got int") {
		t.Fatalf("power accepting an integer base should be caught: err=%v", err)
	}
}

// TestMathGroupThrows: pins several overflow and value-domain rules: error codes are the same set
// as other built-in checks.
func TestMathGroupThrows(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		// absolute_value: negating the smallest negative number is still itself
		{"absolute_value lower bound", "let low:int = 0 - 9223372036854775807 - 1\nconsole.print(math.absolute_value(low))\n", "error (10021)"},
		// power: both base and exponent are positive, the result does not fit in an int
		{"power_int out of range", "console.print(math.power_int(2, 63))\n", "error (10021)"},
		// power_int: negative exponent throws 10012
		{"power_int negative exponent", "console.print(math.power_int(2, 0 - 3))\n", "error (10012): the exponent cannot be negative"},
		// rounding: a decimal that does not fit in an int, including NaN and ±Inf (bit patterns all
		// exceed the 2^63 upper limit)
		{"floor out of range", "console.print(math.floor(10000000000000000000000.0))\n", "error (10013)"},
		{"floor is NaN", "console.print(math.floor(0.0 / 0.0))\n", "error (10013)"},
		{"ceiling is Inf", "console.print(math.ceiling(1.0 / 0.0))\n", "error (10013)"},
	}
	for _, one := range cases {
		got, c := run(t, one.src)
		if c != 1 || !strings.Contains(got, one.want) {
			t.Fatalf("%s: got %q code %d, want to contain %q code 1", one.name, got, c, one.want)
		}
	}
	// -2^63 is exactly the lower bound of int; floor returns it unchanged and stays in range
	got, c := run(t, "console.print(math.floor(-9223372036854775808.0))\n")
	if c != 0 || got != "-9223372036854775808\n" {
		t.Fatalf("floor 到 int 的下界不该抛: got %q 码 %d", got, c)
	}
}

// TestMathGroupRefuses pins three check-time refusals: mismatched types, non-numeric argument kinds, and one previously unimplemented case.
func TestMathGroupRefuses(t *testing.T) {
	// minimum/maximum require the same type on both sides: mixed types are not converted automatically
	if err := compileErr("console.print(math.smaller(3, 3.5))\n"); err == nil ||
		!strings.Contains(err.Error(), "math.smaller requires two values of the same type: got int and float") {
		t.Fatalf("minimum 两边不同型该拦: err=%v", err)
	}
	// Taking the absolute value of a boolean, code point, or enum member has no meaning
	if err := compileErr("console.print(math.absolute_value(true))\n"); err == nil ||
		!strings.Contains(err.Error(), "math.absolute_value accepts int, float, or byte, got boolean") {
		t.Fatalf("absolute_value 收布尔该拦: err=%v", err)
	}
	// floor/ceiling/round take fractions only: passing an integer does not add a decimal point
	if err := compileErr("console.print(math.floor(3))\n"); err == nil ||
		!strings.Contains(err.Error(), "expected float, got int; types do not convert automatically") {
		t.Fatalf("floor 收整数该拦: err=%v", err)
	}
	// random is implemented (its seed and empty-range rules are settled): integers pass the check at both ends, and text is still refused
	if err := compileErr("console.print(math.random(1, 10))\n"); err != nil {
		t.Fatalf("random 现在该过检查: err=%v", err)
	}
	if err := compileErr("console.print(math.random(\"1\", 10))\n"); err == nil ||
		!strings.Contains(err.Error(), "expected int, got string; types do not convert automatically") {
		t.Fatalf("random 收文本该拦: err=%v", err)
	}
}

// TestRandomRun checks the range rule of `math.random(low, high)`: the lower bound is included, the upper bound is not.
//
// Only a range with a single possible value can have a fixed expectation (`random(7, 8)` can only be 7), so those go on the first line;
// other assertions can only check "inside the range" and "two results differ" - the seed comes from a high-resolution system counter,
// so each run differs and fixing any middle value would make the test environment-dependent (`time.now()` is handled the same way).
func TestRandomRun(t *testing.T) {
	got, code := run(t, `console.print(math.random(7, 8), math.random(-3, -2), math.random(0, 1))
let ok:boolean = true
let spread:boolean = false
let seen:int = math.random(0, 1000000)
for (i:int from 0 until 200) {
    let v:int = math.random(0, 1000000)
    if (v < 0 || v >= 1000000) {
        ok = false
    }
    if (v != seen) {
        spread = true
    }
}
let around:boolean = true
for (i:int from 0 until 60) {
    let w:int = math.random(-5, 5)
    if (w < -5 || w >= 5) {
        around = false
    }
}
console.print(ok, spread, around)
`)
	want := "7 -3 0\ntrue true true\n"
	if got != want || code != 0 {
		t.Fatalf("math.random 不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestRandomEmptyRangeThrows checks the empty-range rule: the upper bound is excluded, so `low == high` is also empty;
// a reversed range and one written backwards across zero all report 10020, the default numeric-group error code.
func TestRandomEmptyRangeThrows(t *testing.T) {
	for _, src := range []string{
		"console.print(math.random(5, 5))\n",
		"console.print(math.random(6, 5))\n",
		"console.print(math.random(0, -1))\n",
	} {
		got, code := run(t, src)
		if code != 1 || !strings.Contains(got, "error (10020)") || !strings.Contains(got, "the random range is empty") {
			t.Fatalf("%s should report code 10020: got %q 码 %d", src, got, code)
		}
	}
}

// TestRandomCatchSees20 is the other side of the same rule: the failure when random has no result is a catchable exception.
func TestRandomCatchSees20(t *testing.T) {
	got, code := run(t, `let lo:int = 3
try {
    console.print(math.random(lo, lo))
} catch (c, msg, at) {
    console.print(c, length(msg) > 0)
}
`)
	want := "10020 true\n"
	if got != want || code != 0 {
		t.Fatalf("接住的该是 10020 号：\n got %q 码 %d\nwant %q", got, code, want)
	}
}
