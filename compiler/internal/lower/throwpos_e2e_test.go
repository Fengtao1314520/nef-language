// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// throwpos_e2e_test.go covers the source position a throw carries: the catch block's third
// name reads exactly this text, and a throw nobody catches prints "(at file line:column)" after
// the "error (code): message" line. Three things are pinned: the position names the throwing step rather
// than the handler; the places the language raises and a hand-written throw share one format; and
// the program still runs on after a catch. The stack-exhausted line (10093) carries no position
// and is pinned under cmd/nf, as is the cross-file case, which needs real files and a real
// package.
// throwpos_e2e_test.go covers the source position a throw carries: the catch block's third
// name reads exactly this text, and a throw nobody catches prints "(at file line:column)" after
// the "error (code): message" line. Three things are pinned: the position names the throwing step rather
// than the handler; the places the language raises and a hand-written throw share one format; and
// the program still runs on after a catch. The stack-exhausted line (10093) carries no position
// and is pinned under cmd/nf, as is the cross-file case, which needs real files and a real
// package.
package lower_test

import (
	"strings"
	"testing"
)

// TestCaughtPositionNamesTheThrowingStep throws on line three and catches on lines five and six;
// the catch block must see the position of the throwing step on line three.
func TestCaughtPositionNamesTheThrowingStep(t *testing.T) {
	got, code := run(t, `
let d:dict<string, int> = {"甲": 1}
try {
    console.print(d["乙"])
} catch (code, msg, at) {
    console.print(code, msg, at)
}
console.print("接住了还往下走")
`)
	want := "10032 key not found t.nf:4:20\n接住了还往下走\n"
	if got != want || code != 0 {
		t.Fatalf("接住块读到的位置不对: got %q 码 %d，要 %q", got, code, want)
	}
}

// TestHandWrittenThrowPosition uses the same format for a hand-written throw as for the six places
// where the language raises: the third catch name is a position, and an uncaught message ends with "(at ...)".
func TestHandWrittenThrowPosition(t *testing.T) {
	got, code := run(t, `
method deep():int {
    throw (231, "自己抛的")
}

try {
    console.print(deep())
} catch (code, msg, at) {
    console.print(code, msg, at)
}
`)
	want := "231 自己抛的 t.nf:3:5\n"
	if got != want || code != 0 {
		t.Fatalf("手写抛出的位置不对: got %q 码 %d，要 %q", got, code, want)
	}

	uncaught, code := run(t, `
let xs:list<int> = [1]
console.print(length(xs))
xs[9] = 2
`)
	if code != 1 || !strings.HasSuffix(uncaught, "error (10031): index out of bounds (at t.nf:4:3)\n") {
		t.Fatalf("没人接住那一句末尾没带上位置：%q 码 %d", uncaught, code)
	}
}

// TestPositionTravelsAcrossFiles is pinned under `cmd/nf` with real files and a real package, so the position must point into the package file.
