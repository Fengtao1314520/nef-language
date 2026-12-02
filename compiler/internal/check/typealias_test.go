// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import (
	"testing"

	"neflang.org/nf/internal/ast"
)

// threeFiles is the three-file version of twoFiles: a cross-file alias needs three files to test
// accurately (the entry imports the alias, the middle file defines the alias and imports a type
// from the third file, and the third file only defines that type).
func threeFiles(t *testing.T, a, b, c string) []Error {
	t.Helper()
	return Run(&Program{
		Files: []*ast.File{mustFile(t, "a.nf", a), mustFile(t, "b.nf", b), mustFile(t, "c.nf", c)},
		Entry: "a.nf",
	})
}

// TestTypeAliasInTypePositions covers the "where it can be used" half of an alias: wherever the
// alias is written, it resolves to the right-hand side; parameters, returns, fields, type
// parameters, and default values all count.
func TestTypeAliasInTypePositions(t *testing.T) {
	expectOK(t, `type Numbers = list<int>
method first(xs:Numbers):int { return xs[0] }
let a:Numbers = [3, 4]
console.print(first(a))
`)
	// An alias nested in type parameters, and an alias nesting another alias
	expectOK(t, `type K = string
type Scores = dict<K, int>
type Groups = list<Scores>
let g:Groups = [{"甲": 1}]
console.print(length(g), g[0]["甲"])
`)
	// Field types written as aliases (one each in struct and class)
	expectOK(t, `type Count = int
struct Row {
    n:Count
}
class Box {
    n:Count
}
let r:Row = Row { n: 3 }
let b:Box = new Box()
b.n = r.n
console.print(r.n, b.n)
`)
	// The parameter default value position is also checked against the same type
	expectOK(t, `type Count = int
method twice(n:Count = 2):Count { return n + n }
console.print(twice(3), twice())
`)
}

// TestTypeAliasEqualsFullName covers the "identical to writing the full name" half: building a
// value, taking an enum member, boxing and then checking back - writing an alias and writing the
// full name go through the same path.
func TestTypeAliasEqualsFullName(t *testing.T) {
	expectOK(t, `struct Row {
    x:int
}
class Box {
    n:int
}
type Row2 = Row
type Box2 = Box
let r:Row2 = Row2 { x: 1 }
let b:Box2 = new Box2()
b.n = r.x
console.print(r.x, b.n)
`)
	// Enum members taken through an alias; `switch` labels also count as fully listed
	expectOK(t, `enum D { a, b }
type Choice = D
let c:Choice = Choice.b
switch (c) {
    Choice.a { console.print("甲") }
    Choice.b { console.print("乙") }
}
`)
	// After boxing, writing the alias or the full name in `is` refers to the same type.
	expectOK(t, `struct P {
    x:int
}
type P2 = P
let box:object = P2 { x: 1 } as object
console.print(box is P2, box is P)
`)
	// The alias points at the built-in `Calendar` type.
	expectOK(t, `type Cal = Calendar
let c:Cal = time.calendar(0)
console.print(c.year)
`)
}

// TestTypeAliasRejected fixes the cases where an alias must not hold: angle brackets, cycles, duplicate names, a missing type on the right-hand side,
// pointing at an interface, and use as a value. Every message is compared as a whole sentence.
func TestTypeAliasRejected(t *testing.T) {
	expectErr(t, "type Names = list<string>\nlet ys:Names<int> = 1\n", "type alias 'Names' does not take type arguments")
	expectErr(t, "type A = A\n", "circular type alias 'A'")
	expectErr(t, "type A = B\ntype B = A\n", "circular type alias 'A'")
	expectErr(t, "struct P {\n    x:int\n}\ntype P = int\n", "'P' is already defined")
	expectErr(t, "type P = int\nstruct P {\n    x:int\n}\n", "'P' is already defined")
	expectErr(t, "type Names = list<string>\ntype Names = list<int>\n", "'Names' is already defined")
	expectErr(t, "type Q = NoSuch\n", "undefined type 'NoSuch'")
	expectErr(t, "type I = MyIface\ninterface MyIface {\n    f:int\n}\n", "interface 'MyIface' cannot be used as a concrete value or variable type")
	expectErr(t, "type let = int\n", "'let' is a keyword and cannot be used as an identifier")
	expectErr(t, "type int = string\n", "'int' is a built-in name and cannot be used as an identifier")
	expectErr(t, "type Count = int\nconsole.print(Count)\n", "Count is a type name, not a value (int)")
	expectErr(t, "struct Point {\n    x:int\n}\ntype Pair = Point\nconsole.print(Pair(1))\n", "Pair is a type name; use new to construct a value")
}

// TestTypeAliasAcrossFiles covers three cross-file aspects of aliases: `export type` can be imported; an imported name used only once on the right-hand side
// still counts as used (otherwise an extra "imported but not used" message is reported); and when the right-hand side names a wrong type,
// the message is reported in b.nf where the alias is defined, not in the a.nf that happens to use it first.
func TestTypeAliasAcrossFiles(t *testing.T) {
	errs := threeFiles(t,
		"import { Names } from \"./b.nf\"\nlet xs:Names = []\nconsole.print(length(xs))\n",
		"import { Thing } from \"./c.nf\"\nexport type Names = list<Thing>\n",
		"export struct Thing {\n    x:int\n}\n")
	if len(errs) > 0 {
		t.Fatalf("a cross-file alias should not error: %v", msgs(errs))
	}
	again := threeFiles(t,
		"import { Bad } from \"./b.nf\"\nlet x:Bad = 1\nconsole.print(x)\n",
		"export type Bad = NoSuch\n",
		"export struct Thing {\n    x:int\n}\n")
	if len(again) != 1 || again[0].File != "b.nf" || again[0].Msg != "undefined type 'NoSuch'" {
		t.Fatalf("that error should only be reported in b.nf: %v", msgs(again))
	}
}
