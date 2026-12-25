// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

func TestInterpStringE2E(t *testing.T) {
	got, code := run(t, `
enum Color {
    Red = 1
    Blue = 2
}
let name:string = "Nef"
let n:int = 42
let f:float = 1.5
let ok:boolean = true
let b:byte = 9 as byte
let ch:unicode = '甲'
let c:Color = Color.Blue
console.print($"name={name}, n={n}, f={f}, ok={ok}, b={b}, ch={ch}, c={c}")
console.print($"braces={{ok}}, sum={n + 8}, upper={name.to_upper()}")
console.print($"" == "")
`)
	want := "name=Nef, n=42, f=1.5, ok=true, b=9, ch=甲, c=2\n" +
		"braces={ok}, sum=50, upper=NEF\n" +
		"true\n"
	if code != 0 || got != want {
		t.Fatalf("interpolated string E2E mismatch:\n got %q code %d\nwant %q", got, code, want)
	}
}

func TestInterpStringZeroLeak(t *testing.T) {
	out, cols := runTakeWithHeap(t, `
let total:int = 0
for (i:int from 0 until 2000) {
    let s:string = $"item={i}, ok={i % 2 == 0}"
    total = total + length(s)
}
console.print(total > 0)
`)
	if strings.TrimSpace(out) != "true" {
		t.Fatalf("got %q, want true", out)
	}
	if cols[2] != 0 {
		t.Fatalf("interpolated string loop leaked heap blocks: live=%d bytes=%d (cols=%v)", cols[2], cols[3], cols)
	}
}
