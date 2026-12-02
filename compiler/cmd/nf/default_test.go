// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// default_test.go pins which file's scope a parameter default is evaluated in (defaults may
// only use literals, top-level `const` names, and arithmetic on those two).
//
// This test covers a case the implementation once missed: previously this only worked within the
// same file - a library author passing `ms:int = expect_ms` (a `const` in this file) to a call
// from another file passed checking but failed at lowering with "expect_ms is an args name or a
// name not yet assigned a static slot". That was an implementation gap, not a disallowed style.
package main

import (
	"path/filepath"
	"testing"
)

func TestDefaultUsesCalleeFileConst(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "big.nf", `export const BIG:int = 40`)
	write(t, root, "kit.nf", `import { BIG } from "./big.nf"

const STEP:int = 2

export method page(n:int = 10, wide:int = STEP * 4):int {
    return n + wide
}

export method half(x:int = BIG):int {
    return x / 2
}

export class Wheel {
    rim:int

    method turn(by:int = STEP):int {
        rim = rim + by
        return rim
    }
}

export method new_wheel():Wheel {
    return new Wheel(rim: 0)
}
`)
	write(t, root, "main.nf", `import { page, half, new_wheel } from "./kit.nf"

// This side has a top-level let and const with the same names: neither may shadow the STEP/BIG
// in the callee's file
const STEP:int = 1000
let wide:int = 7

console.print(page())
console.print(page(1))
console.print(half())
let w:Wheel = new_wheel()
console.print(w.turn(), w.turn())

// The same batch of calls again, this time from inside a hand-written function. The case missed
// on 2026-10-22 was exactly this: the top-level section is lowered last, by which time the
// callee's file top-level table is already registered, so the top-level call passes; a call in a
// function body is lowered before the callee registers, and reports "STEP is an args name or a
// name not yet assigned a static slot".
method inside() {
    console.print(page(2))
    console.print(half())
    let second:Wheel = new_wheel()
    console.print(second.turn())
}

inside()
`)
	got := runEntry(t, exe, filepath.Join(root, "main.nf"))
	// 18 = 10 + 2*4; 9 = 1 + 2*4; 20 = 40/2; turn twice, each adding STEP(=2) -> 2 4
	// The three lines in the function body: 10 = 2 + 2*4; 20 = 40/2; 2 = 0 + STEP
	if got != "18\n9\n20\n2 4\n10\n20\n2\n" {
		t.Fatalf("defaults should read the const in the callee's file; got %q, want seven lines \"18 9 20 2 4 10 20 2\"", got)
	}
}
