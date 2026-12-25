// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// stock_e2e_test.go covers the path from samples/stock.nf: `struct` values stored in `dict`
// positions.
//
// Previously none of the five sample programs used both of these together, so the runtime path
// "a container position holds a whole struct" had never actually been executed. Here the two tests
// each verify one thing:
//   - **reading out is a full copy**: modifying the read `struct` does not change the content in
//     the position (value type semantics);
//   - **overwriting is replacing the value**: writing the same key again does not increase the
//     entry count, the value is replaced.
package lower_test

import (
	"os"
	"testing"

	"neflang.org/nf/internal/exetest"
)

// The expected values of the three tests are all hand-written first, then verified against actual
// runs: after modifying a test, rerun it once; do not directly copy the actual value as the
// expected value.

func TestSampleStock(t *testing.T) {
	const path = "../../../samples/stock.nf"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("failed to read sample: %v", err)
	}
	r := exetest.Run(t, buildAt(t, path, string(raw)), "stock.exe")
	want := "kinds  3  total  18  largest  12\n"
	if r.Stdout != want || r.Code != 0 {
		t.Fatalf("stock.nf produced %q code %d, want %q code 0", r.Stdout, r.Code, want)
	}
}

// TestStructInDictCell: reads out a position and modifies it; the content in the position is not
// affected; writing the same key again is replacing the value, not increasing entries.
func TestStructInDictCell(t *testing.T) {
	got, code := run(t, `
struct P {
    name:string
    qty:int
}
let d:dict<string, P> = {}
let k1:string = "甲".slice(0, 1)
d.set(take k1, P{name: "甲", qty: 3})
let a:P = d["甲"]
a.qty = 9
console.print(a.qty, d["甲"].qty, length(d))
let k2:string = "甲".slice(0, 1)
d[k2] = P{name: "甲", qty: 5}
console.print(d["甲"].qty, length(d))
`)
	if got != "9 3 1\n5 1\n" || code != 0 {
		t.Fatalf("a struct placed in a position should not be the same block when read out: got %q code %d, want 9 3 1 / 5 1 code 0", got, code)
	}
}

// TestStructCellByComputedKey: the key is a computed text, the value is a whole struct:
// looking up with another text of the same content must hit the same entry (text equality compares
// content).
func TestStructCellByComputedKey(t *testing.T) {
	got, code := run(t, `
struct P {
    name:string
    qty:int
}
let d:dict<string, P> = {}
let key:string = "abc".slice(0, 3)
d.set(take key, P{name: "甲", qty: 7})
let other:string = "abc".to_upper().to_lower()
console.print(length(d), d[other].qty, d[other].name)
`)
	if got != "1 7 甲\n" || code != 0 {
		t.Fatalf("the computed key cannot look back to that position: got %q code %d, want 1 7 甲 code 0", got, code)
	}
}
