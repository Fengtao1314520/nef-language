// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

// Three spellings that were previously only reported by the backend are now rejected at the
// checker stage.
//
// The common flaw is the same thing: the checker lets it through, and `nf build` or direct run
// reports "the backend has not implemented these yet: …", which amounts to describing a language
// rule as a missing backend piece. "A non-returning action placed where a value is expected" was
// already fixed in this direction; these three are the remaining ones in the same direction.

// TestLengthRefusesOtherTypes `length` counts the length of three container kinds, text, and byte
// blocks; other types do not have a "how long" thing. Previously all four passed the checker and
// only reported "length cannot take int" at code generation.
func TestLengthRefusesOtherTypes(t *testing.T) {
	for _, one := range []struct{ src, want string }{
		{`console.print(length(5))`, "length cannot count int: only list, dict, hashset, string, and bytes have a length"},
		{`console.print(length(true))`, "length cannot count boolean: only list, dict, hashset, string, and bytes have a length"},
		{`console.print(length(1.5))`, "length cannot count float: only list, dict, hashset, string, and bytes have a length"},
		{`console.print(length('甲'))`, "length cannot count unicode: only list, dict, hashset, string, and bytes have a length"},
		{`class Bag {
    v:int
}
let b:Bag = new Bag(v: 1)
console.print(length(b))`, "length cannot count Bag: only list, dict, hashset, string, and bytes have a length"},
	} {
		expectErr(t, one.src, one.want)
	}
	for _, src := range []string{
		`console.print(length("甲乙"), length([1, 2]), length({"甲": 1}), length({1}))`,
		`console.print(length(args))`,
	} {
		expectOK(t, src)
	}
}

// TestNullCannotBeBoxed the box only holds `class`, `struct`, and value types.
// `null as object` previously passed the checker and only reported "null's type tag was not
// arranged" at code generation.
// Placing null in the object position in a declaration is a different matter - that is a nullable
// reference type, still legal.
func TestNullCannotBeBoxed(t *testing.T) {
	expectErr(t, `console.print(null as object)`, "null cannot be boxed: boxing stores a value, and a null handle has none")
	expectErr(t, `let p:object = null as object
console.print(p)`, "null cannot be boxed: boxing stores a value, and a null handle has none")
	expectOK(t, `let p:object = null
console.print(p)`)
}

// TestStructFieldCycleRefused struct is a value type: A's field is B, B's field loops back to A,
// and that block can never finish holding itself. Direct self-reference is handled by "a field
// cannot point back to its own type"; two or more looping out previously had no checker coverage -
// it passed the checker until the backend reported "fields form a cycle, this version does not
// emit this kind of code" when a full copy was needed.
func TestStructFieldCycleRefused(t *testing.T) {
	expectErr(t, `struct A {
    b:B
}
struct B {
    a:A
}
console.print(1)`, "circular field dependency in struct 'A'")
	// Three looping around also counts; one cycle is reported once, on the shortest-named one in
	// the cycle closing its field
	expectErr(t, `struct P {
    q:Q
}
struct Q {
    r:R
}
struct R {
    p:P
}
console.print(1)`, "circular field dependency in struct 'P'")
	// A field written on an alias: the cycle must be recognized by the name resolved all the way
	// down
	expectErr(t, `struct S1 {
    m:Mid
}
struct S2 {
    s:S1
}
type Mid = S2
console.print(1)`, "circular field dependency in struct 'S1'")
	for _, src := range []string{
		// Value types nested layer by layer without looping back still compile
		`struct Inner {
    n:int
}
struct Outer {
    i:Inner
    s:string
}
console.print(1)`,
		// The class side is not bound by this rule: fields hold handles, so two classes pointing at each other can still be constructed.
		`class A9 {
    b:B9
}
class B9 {
    a:A9
}
console.print(1)`,
	} {
		expectOK(t, src)
	}
	// A struct field holding a class is already rejected by another rule; this test confirms the message is not the cycle one.
	expectErr(t, `class Leaf {
    v:int
}
struct Boxed {
    l:Leaf
}
console.print(1)`, "struct field must be a value type, string, or struct, got Leaf")
}
