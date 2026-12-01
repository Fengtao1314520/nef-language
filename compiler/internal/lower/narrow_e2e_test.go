// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// narrow_e2e_test.go runs field reads inside `if (o is C)`: after narrowing, o.field lands
// directly on C's field offset with no second `as C`, and the right half of && behaves the same.

package lower_test

import "testing"

func TestIsNarrowingBranchReadsFields(t *testing.T) {
	got, code := run(t, `
class Cat {
    lives:int
    name:string
}

struct Pair {
    left:int
    right:int
}

let a:object = new Cat(lives: 9, name: "甲") as object
if (a is Cat) {
    console.print(a.lives, a.name)
}
if (a is Cat && a.lives > 5) {
    console.print("many")
} else {
    console.print("few")
}

let b:object = Pair { left: 3, right: 4 } as object
if (b is Pair) {
    console.print(b.left + b.right)
}
`)
	want := "9 甲\nmany\n7\n"
	if got != want || code != 0 {
		t.Fatalf("reading fields after narrowing is wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestIsNarrowingBranchReturns: covers a direct return in a branch: narrowing only exists in that
// branch, the return value is computed as usual.
func TestIsNarrowingBranchReturns(t *testing.T) {
	got, code := run(t, `
class Cat {
    lives:int
}

method lives_of(o:object):int {
    if (o is Cat) {
        return o.lives
    }
    return 0
}

console.print(lives_of(new Cat(lives: 7) as object))
console.print(lives_of(5 as object))
`)
	want := "7\n0\n"
	if got != want || code != 0 {
		t.Fatalf("return in a branch is wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}
