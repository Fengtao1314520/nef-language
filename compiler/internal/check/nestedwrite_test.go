// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

// When the path of a write or self-increment needs to go one level deeper in the middle, it is
// rejected at the checker stage (judged as unsupported).
//
// Rejection happens when the middle step reads a container position and that position holds a
// reference type: `xs[0][0] = 7`, `xs[0][0]++`, `a[0].v = 7` (`a:list<Row>`, `Row` is a `class`).
// That copy is a read-only borrow; the container position is still the owner, and writing on it
// changes a value that does not belong to this name; to change the inner level, do it in three
// steps: take it out, change it, write it back to the container.
// When the element is a value type, it is not in this rule: `xs[0].n = 3`, `d["甲"].n = 4`, and a
// single field read `b.kids[0] = 7` can all be written.
func TestNestedWritePathRefused(t *testing.T) {
	const want = "the middle position is read but not taken, so its next level cannot be changed: to change it, first take it out of the container"
	for _, src := range []string{
		`let xs:list<list<int>> = [[1, 2]]
xs[0][0] = 7`,
		`let xs:list<list<int>> = [[1, 2]]
xs[0][0]++`,
		`let xs:list<list<int>> = [[1, 2]]
xs[0][0]--`,
		`let g:list<list<list<int>>> = [[[1]]]
g[0][0][0] = 7`,
		`let m:dict<string, dict<string, int>> = {"甲": {"乙": 1}}
m["甲"]["乙"] = 2`,
		`class Row {
    v:int
}
let a:list<Row> = [new Row(v: 1)]
a[0].v = 7`,
		`class Row {
    v:int
}
let a:list<Row> = [new Row(v: 1)]
a[0].v++`,
		`class Row {
    v:int
    kids:list<int>
}
let a:list<Row> = [new Row(v: 1, kids: [9])]
a[0].kids[0] = 7`,
	} {
		expectErr(t, src, want)
	}
	for _, src := range []string{
		`let xs:list<list<int>> = [[1, 2]]
let row:list<int> = xs.remove_at(0)
row[0] = 7
console.print(row[0])`,
		`let xs:list<int> = [1, 2]
xs[0] = 7
xs[0]++`,
		`struct Rec {
    n:int
}
let xs:list<Rec> = [Rec { n: 1 }]
xs[0].n = 3`,
		`struct Rec {
    n:int
}
let d:dict<string, Rec> = {"甲": Rec { n: 1 }}
d["甲"].n = 4`,
		// The middle step is a field read-away: the handle points to the object itself, so it can
		// be written, not in this rule
		`class Row {
    kids:list<int>
}
let b:Row = new Row(kids: [9])
b.kids[0] = 7`,
	} {
		expectOK(t, src)
	}
}
