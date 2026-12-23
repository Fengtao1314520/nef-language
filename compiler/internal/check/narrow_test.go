// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// narrow_test.go pins the type narrowing of `if (o is C)`: inside the branch o is seen as C;
// outside it, in the else branch and on the right of || it is not; the right half of && inherits
// what the left half established.
package check

import (
	"testing"

	"neflang.org/nf/internal/ast"
)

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

func TestIsNarrowingElseOrAndGuards(t *testing.T) {
	// Negated condition narrows in `else` and `else if`
	expectOK(t, narrowHead+`
method show(o:object, p:object) {
    if (!(o is Cat)) {
        console.print("not cat")
    } else if (!(p is Dog)) {
        console.print(o.lives)
    } else {
        console.print(o.lives, p.bones)
    }
}
`)
	// `||` propagates negated left condition to the right operand
	expectOK(t, narrowHead+`
method checkCat(o:object):boolean {
    return !(o is Cat) || o.lives > 0
}
`)
	// Guard clause `if (!(o is C)) { return }` narrows for the rest of the function
	expectOK(t, narrowHead+`
method catLives(o:object):int {
    if (!(o is Cat)) {
        return 0
    }
    return o.lives
}
`)
	// Guard clause with `||`: `if (o == null || !(o is Cat)) { return }`
	expectOK(t, narrowHead+`
method catName(o:object):string {
    if (o == null || !(o is Cat)) {
        return ""
    }
    return o.name
}
`)
	// Guard clause inside an `if` block must not leak past the enclosing block
	expectErr(t, narrowHead+`
method bad(o:object, flag:boolean):int {
    if (flag) {
        if (!(o is Cat)) {
            return 0
        }
        console.print(o.lives)
    }
    return o.lives
}
`, "object has no member lives")
	// Reassignment invalidates narrowing
	expectErr(t, narrowHead+`
method reassigned(o:object):int {
    if (!(o is Cat)) {
        return 0
    }
    o = new Dog(bones: 2) as object
    return o.lives
}
`, "object has no member lives")
}

func TestNullGuardRecordsNonNullFact(t *testing.T) {
	src := narrowHead + `
method f(x:Cat):int {
    if (x == null) {
        return 0
    }
    return x.lives
}
`
	prog := &Program{Files: []*ast.File{mustFile(t, "t.nf", src)}, Entry: "t.nf"}
	errs, facts := RunWithFacts(prog, true)
	if len(errs) > 0 {
		t.Fatalf("unexpected errors: %v", msgs(errs))
	}
	found := false
	for n, nn := range facts.NonNull {
		if n.Text == "x" && nn {
			found = true
		}
	}
	if !found {
		t.Fatal("expected Facts.NonNull to record x as non-null after `if (x == null) { return }`")
	}
}
