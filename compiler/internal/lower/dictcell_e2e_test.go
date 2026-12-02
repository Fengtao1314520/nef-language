// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// Forms like `d["key"].n = 4` previously could not reach runtime: `placeOf` took the first type
// inside the container's angle brackets as "the type stored in the slot", which for a dict is the
// key type. Reading back the key type, lowering went to its field table looking for `n`, and
// reported "string has no field n: the field table given by the frontend does not match" - the
// frontend's field table was not wrong, the backend read the slot's type wrong.
// The same write on a list has always worked (`xs[0].n = 4`), because the type inside a list's
// angle brackets is the element type.

func TestDictCellFieldWrite(t *testing.T) {
	got, code := run(t, `struct Rec {
    n:int
}
let d:dict<string, Rec> = {"甲": Rec { n: 1 }}
d["甲"].n = 4
console.print(d["甲"].n)
`)
	if want := "4\n"; got != want || code != 0 {
		t.Fatalf("dotting a field and assigning in a dict cell:\n got %q code %d\nwant %q", got, code, want)
	}
	// Compared with the name-into-container rule: that position receives a copy, writing it does
	// not affect the name's copy
	got, code = run(t, `struct Rec {
    n:int
}
let one:Rec = Rec { n: 1 }
let d:dict<string, Rec> = {"甲": one}
d["甲"].n = 5
console.print(one.n, d["甲"].n)
`)
	if want := "1 5\n"; got != want || code != 0 {
		t.Fatalf("dict cell and source are independent:\n got %q code %d\nwant %q", got, code, want)
	}
	// Floats and text can also be written correctly in the same position: key is text, value is
	// a number
	got, code = run(t, `let d:dict<string, int> = {"甲": 1}
d["甲"] = 7
console.print(d["甲"])
`)
	if want := "7\n"; got != want || code != 0 {
		t.Fatalf("`d[key] = value` must still work:\n got %q code %d\nwant %q", got, code, want)
	}
	// Writing the same position once per round, no memory leak
	const prog = `struct Rec {
    n:int
}
let d:dict<string, Rec> = {"甲": Rec { n: 1 }}
let total:int = 0
for (i:int from 0 until @N@) {
    d["甲"].n = i
    total = total + d["甲"].n
}
console.print(total)
`
	if _, code := run(t, strings.ReplaceAll(prog, "@N@", "8")); code != 0 {
		t.Fatalf("writing that cell round by round in a loop ran broken (code %d)", code)
	}
	if per := heapSlope(t, prog); per > 2 {
		t.Fatalf("writing the dict cell round by round leaves %g bytes per round", per)
	}
}
