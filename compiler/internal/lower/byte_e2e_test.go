// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// TestByteMathIsInt pins "byte participating in arithmetic results in int".
// Before the fix, adding two bytes still had the type marked as byte, so 400 could quietly land
// in a byte position; now this computation returns int, numbers beyond 0-255 can still be
// printed, but they cannot land back in a byte position.
func TestByteMathIsInt(t *testing.T) {
	got, code := run(t, `
let a:byte = 200
let b:byte = 3
console.print(a + b, a - b, a * b, a / b, a % b)
console.print(a << 1, a >> 1, a & b, a | b, a ^ b, ~a)
let big:int = a + a
console.print(big)
`)
	want := "203 197 600 66 2\n400 100 0 203 203 -201\n400\n"
	if got != want || code != 0 {
		t.Fatalf("byte arithmetic is wrong:\n got %q code %d\nwant %q", got, code, want)
	}

	// The result cannot land back in a byte position: this must report a type error, not quietly
	// accept it
	if err := compileErr("let a:byte = 200\nlet c:byte = a + a\nconsole.print(c)\n"); err == nil ||
		!strings.Contains(err.Error(), "expected byte, got int") {
		t.Fatalf("byte arithmetic result landing directly in byte should be caught: err=%v", err)
	}

	// Overflow check follows the result type: previously dividing two bytes had no check at all,
	// and a divisor of 0 directly triggered a CPU hardware exception
	zero, zc := run(t, "let a:byte = 5\nlet b:byte = 0\nconsole.print(a / b)\n")
	if zc != 1 || !strings.Contains(zero, "error (10022): division by zero") {
		t.Fatalf("byte divided by 0 should report 10022: got %q code %d", zero, zc)
	}
}

// TestByteGuardOnWrite pins the two checks for "writing a number only known at runtime into a
// byte position": `as byte` and byte's `++`/`--`. Out of bounds throws 10013 on the spot, in
// bounds executes normally.
// Literals go through compile-time checking (300 as byte is reported at the check stage), not in
// this one.
func TestByteGuardOnWrite(t *testing.T) {
	got, code := run(t, `
let m:int = 200
let ok:byte = m as byte
console.print(ok)
let w:byte = 100
w = (w + w) as byte
console.print(w)
let h:byte = 254
h++
console.print(h)
let z:byte = 1
z--
console.print(z)
`)
	want := "200\n200\n255\n0\n"
	if got != want || code != 0 {
		t.Fatalf("numbers that should pass must not throw:\n got %q code %d\nwant %q", got, code, want)
	}

	cases := []struct {
		name string
		src  string
	}{
		{"as byte above upper bound", "let m:int = 256\nlet b:byte = m as byte\nconsole.print(b)\n"},
		{"as byte negative", "let m:int = 0 - 5\nlet b:byte = m as byte\nconsole.print(b)\n"},
		{"float conversion out of bounds", "let f:float = 300.5\nlet b:byte = f as byte\nconsole.print(b)\n"},
		{"255 plus one more", "let k:byte = 255\nk++\nconsole.print(k)\n"},
		{"0 minus one more", "let k:byte = 0\nk--\nconsole.print(k)\n"},
	}
	for _, c := range cases {
		out, oc := run(t, c.src)
		if oc != 1 || !strings.Contains(out, "error (10013): value out of range for byte") {
			t.Fatalf("%s: should throw 10013, got %q code %d", c.name, out, oc)
		}
	}

	// Catchable: the raised 10013 can be caught, and the catch block reports that code
	kept, kc := run(t, `
let m:int = 300
try {
    let b:byte = m as byte
    console.print(b)
} catch (code, msg, at) {
    console.print(code, msg)
}
`)
	if kc != 0 || strings.TrimSpace(kept) != "10013 value out of range for byte" {
		t.Fatalf("10013 号该接得住: got %q 码 %d", kept, kc)
	}
}

// TestByteLiteralStillRefused covers the check-time half: a literal's value is already known, so there is no need to wait for run-time validation.
func TestByteLiteralStillRefused(t *testing.T) {
	if err := compileErr("console.print(300 as byte)\n"); err == nil ||
		!strings.Contains(err.Error(), "byte can only hold 0-255, got 300") {
		t.Fatalf("300 as byte 该在编译期就报: err=%v", err)
	}
	got, code := run(t, "let b:byte = 200 as byte\nconsole.print(b)\n")
	if code != 0 || strings.TrimSpace(got) != "200" {
		t.Fatalf("200 as byte 该照过: got %q 码 %d", got, code)
	}
}

// TestByteFieldHoldsItsRange explains the basis of the guardByte check: "a value in a byte slot is
// always valid" - fields are stored in one byte and read with zero extension, so byte fields in structs and classes only ever hold 0 to 255.
func TestByteFieldHoldsItsRange(t *testing.T) {
	got, code := run(t, `
struct Box {
    n:byte
}
class Bin {
    n:byte
}
let b:Box = Box { n: 200 }
let c:Bin = new Bin(n: 255)
console.print(b.n, c.n, b.n + b.n)
`)
	want := "200 255 400\n"
	if got != want || code != 0 {
		t.Fatalf("byte 字段读出来不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}
