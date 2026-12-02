// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// TestShiftAmountCheckedAtRun pins the run-time half outside checking: a computed shift amount is only
// known when the program runs, and exceeding the left operand's width raises 10021. Before the fix there
// was no check on this path and the CPU masked the high bits of the amount, so `1 << 70` returned 64 and `1 >> (-1)` returned the minimum value - both plausible-looking results.
func TestShiftAmountCheckedAtRun(t *testing.T) {
	got, code := run(t, `
let s:byte = 3
let n:int = 1024
console.print(n << s, n >> s)
let m:byte = 63
console.print(1 << m, -16 >> m)
`)
	want := "8192 128\n-9223372036854775808 -1\n"
	if got != want || code != 0 {
		t.Fatalf("过得去的移位量跑不对：\n got %q 码 %d\nwant %q", got, code, want)
	}

	cases := []struct {
		name string
		src  string
	}{
		{"左式 int，量 64", "let s:byte = 64\nconsole.print(1 << s)\n"},
		{"左式 int，量 200", "let s:byte = 200\nconsole.print(1 >> s)\n"},
		{"左式 byte，量 8", "let b:byte = 3\nlet s:byte = 8\nconsole.print(b << s)\n"},
		{"量是算出来的", "let m:int = 40 + 30\nlet s:byte = m as byte\nconsole.print(1 << s)\n"},
	}
	for _, c := range cases {
		out, oc := run(t, c.src)
		if oc != 1 || !strings.Contains(out, "error (10021): integer overflow") {
			t.Fatalf("%s：该抛 10021 号，得到 %q 码 %d", c.name, out, oc)
		}
	}
}

// TestShiftAmountMustBeByte covers the check-time half: an `int` shift amount fails the type check, with literals excepted.
func TestShiftAmountMustBeByte(t *testing.T) {
	if err := compileErr("let s:int = 70\nconsole.print(1 << s)\n"); err == nil ||
		!strings.Contains(err.Error(), "shift count must be a byte or an integer from 0 to 255, got int") {
		t.Fatalf("an int shift count should be rejected: err=%v", err)
	}
	got, code := run(t, "let s:byte = 4\nconsole.print(1 << s, 1 << 4)\n")
	if code != 0 || strings.TrimSpace(got) != "16 16" {
		t.Fatalf("byte 的名字与字面量都该照过: got %q 码 %d", got, code)
	}
}
