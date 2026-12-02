// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

// Covers two scope questions: what the six new list actions can hold, and how the radix pair's
// radix is written.
// Both are whole-sentence comparisons (`expectErr` checks `Error.Msg` equality); changing one
// character fails.

func TestListMoreRefuseHandleElements(t *testing.T) {
	unfit := "cannot produce an owned copy of C: handing over a C would create two owners; only value types and text can be copied"
	for _, src := range []string{
		"class C { i: int }\nlet a:list<C> = []\nlet b:list<C> = []\na.add_all(b)\n",
		"class C { i: int }\nlet a:list<C> = []\nconsole.print(a.to_set())\n",
		"class C { i: int }\nlet a:list<C> = []\nconsole.print(a.slice(0, 1))\n",
	} {
		expectErr(t, src, unfit)
	}
	// Value types and text work; insert and remove do not go through this rule (they are not in
	// the "hand over a copy" family)
	expectOK(t, `
let a:list<string> = ["甲"]
let b:list<string> = ["乙"]
a.add_all(b)
a.insert_at(0, "丙")
console.print(length(a), a.remove_at(0), length(a.to_set()), length(a.slice(1, 2)))
a.reverse()
console.print(a)
let ns:list<int> = [3, 1]
ns.add_all([2])
console.print(ns, length(ns.to_set()))
`)
}

func TestRadixLiteralOnly(t *testing.T) {
	expectErr(t, `
let r:int = 16
console.print(text.to_int_in_base("ff", r))`,
		"text.to_int_in_base radix must be written as a number literal, not a computed expression")
	expectErr(t, `console.print(number.to_string_in_base(255, 12))`,
		"number.to_string_in_base radix must be 2, 8, 10, or 16, got 12")
	expectErr(t, `console.print(text.to_int_in_base("ff", 10 + 6))`,
		"text.to_int_in_base radix must be written as a number literal, not a computed expression")
	expectOK(t, `
console.print(text.to_int_in_base("ff", 16), text.to_int_in_base("1010", 2), text.to_int_in_base("777", 8), text.to_int_in_base("42", 10))
console.print(number.to_string_in_base(255, 16), number.to_string_in_base(10, 8), number.to_string_in_base(0, 2))
`)
}
