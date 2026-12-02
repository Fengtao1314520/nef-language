// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// narrow_test.go pins the type narrowing of `if (o is C)`: inside the branch o is seen as C;
// outside it, in the else branch and on the right of || it is not; the right half of && inherits
// what the left half established.
package check

import "testing"

const narrowHead = `class Cat {
    lives:int
    name:string
}

class Dog {
    bones:int
}
`

func TestIsNarrowingInBranch(t *testing.T) {
	expectOK(t, narrowHead+`
let o:object = new Cat(lives: 9, name: "甲") as object
if (o is Cat) {
    console.print(o.lives, o.name)
}
`)
	// && chain: the right half sees what the left half established
	expectOK(t, narrowHead+`
let o:object = new Cat(lives: 9, name: "甲") as object
if (o is Cat && o.lives > 0) {
    console.print(o.name)
}
`)
	// The narrowed type can be passed to a function that expects a Cat
	expectOK(t, narrowHead+`
method pet(c:Cat):int {
    return c.lives
}
let o:object = new Cat(lives: 9, name: "甲") as object
if (o is Cat) {
    console.print(pet(o))
}
`)
}

func TestIsNarrowingDoesNotEscape(t *testing.T) {
	// Outside the branch, it is no longer seen as Cat
	expectErr(t, narrowHead+`
let o:object = new Cat(lives: 9, name: "甲") as object
if (o is Cat) {
    console.print(o.lives)
}
console.print(o.lives)
`, "object has no member lives")
	// The else branch does not inherit
	expectErr(t, narrowHead+`
let o:object = new Cat(lives: 9, name: "甲") as object
if (o is Cat) {
    console.print(o.lives)
} else {
    console.print(o.lives)
}
`, "object has no member lives")
	// The right side of || does not narrow
	expectErr(t, narrowHead+`
let o:object = new Cat(lives: 9, name: "甲") as object
if (o is Dog || o.lives > 0) {
    console.print("ok")
}
`, "object has no member lives")
}

// TestIsNarrowingStruct pins the `struct` side: when a box holds a struct value, it narrows the
// same way, and fields are readable.
func TestIsNarrowingStruct(t *testing.T) {
	expectOK(t, `struct Pair {
    left:int
    right:int
}
let o:object = Pair { left: 1, right: 2 } as object
if (o is Pair) {
    console.print(o.left + o.right)
}
`)
}
