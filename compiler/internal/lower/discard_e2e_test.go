// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// discard_e2e_test.go covers the two ownership rules for "values nobody catches":
//
//   - A value nobody catches in a statement is destroyed at the end of that statement - the one
//     read from a container position (`xs[0];`, `xs.first();`, `xs.remove_at(0);`), a concatenated
//     string (`s1 + s2;`), one freshly created by the standard library (`s.trim();`).
//   - The entry removed by `d.remove(key)`: the block in the value position must also be destroyed.
//
// Both previously left a block per round; 20,000-round measurements (`NEF_HEAP` cumulative column,
// before fix → after fix; the pre-fix numbers were produced by the same tests after reverting the
// three changes below):
//
//   - `xs[0];`, `xs.first();`, `xs.remove_at(0);` each 800,224 → 264; `d["key"];` 800,384 → 424;
//     `s1 + s2;` 800,136 → 176; `s.trim();` 640,136 → 168; `new Node(n: 1);` 320,136 → 152;
//     `[1, 2];` 3,333,008 → 224; `xs.slice(0, 1);` 4,235,280 → 344; `d.values();` 3,514,584 → 536.
//     Changing the same statement to catch with a name (`let one:string = xs[0];`) is 264 both
//     before and after the fix - this rule only handles the ones nobody catches.
//   - The entry removed by `d.remove(key)`: value is text 800,384 → 424, value is list 1,760,408 →
//     472.
//     `s.remove(that item)` goes through the same runtime routine; the set's value position has
//     always been 0, 424 both before and after the fix.

package lower_test

import "testing"

func TestDiscardedValueFreedAtStatementEnd(t *testing.T) {
	cases := []struct{ name, src string }{
		{"index read not caught", `
for (i:int from 0 until 20000) {
    let xs:list<string> = ["甲乙" + "丙丁", "尾"]
    xs[0];
}
`},
		{"dict index read not caught", `
for (i:int from 0 until 20000) {
    let d:dict<string, string> = {}
    d.set("键", "甲乙" + "丙丁")
    d["键"];
}
`},
		{"first read not caught", `
for (i:int from 0 until 20000) {
    let xs:list<string> = ["甲乙" + "丙丁", "尾"]
    xs.first();
}
`},
		{"remove_at removed not caught", `
for (i:int from 0 until 20000) {
    let xs:list<string> = ["甲乙" + "丙丁", "尾"]
    xs.remove_at(0);
}
`},
		{"concatenated string not caught", `
for (i:int from 0 until 20000) {
    "甲乙" + "丙丁";
}
`},
		{"standard library created string not caught", `
for (i:int from 0 until 20000) {
    let s:string = "  甲乙  "
    s.trim();
}
`},
		{"new created block not caught", `
class Node {
    n:int
}
for (i:int from 0 until 20000) {
    new Node(n: 1);
}
`},
		{"list literal not caught", `
for (i:int from 0 until 20000) {
    [1, 2];
}
`},
		{"slice taken not caught", `
for (i:int from 0 until 20000) {
    let xs:list<string> = ["甲", "乙"]
    xs.slice(0, 1);
}
`},
		{"all values taken not caught", `
for (i:int from 0 until 20000) {
    let d:dict<string, string> = {"甲": "乙" + "丙"}
    d.values();
}
`},
	}
	for _, one := range cases {
		if used := heapAt(t, one.src); used > 4000 {
			t.Errorf("%s：两万圈峰值 %d 字节，那一份大概还没人拆", one.name, used)
		}
	}
}

// TestDiscardLeavesLiveHoldersAlone checks the opposite direction: only values nobody catches are destroyed.
// A name holding a value, a field read that stays with its holder, and the read-only borrow of
// print that has already been released must each not be destroyed again at end of statement.
func TestDiscardLeavesLiveHoldersAlone(t *testing.T) {
	got, code := run(t, `
class Box {
    v:string
}
let b:Box = new Box(v: "内" + "容")
b.v;
console.print(b.v, b)

let xs:list<string> = ["甲", "乙"]
console.print(xs[0])
console.print(xs)

struct Row {
    a:string
}
let rs:list<Row> = [Row { a: "甲" + "乙" }]
rs[0];
console.print(rs)
let head:Row = rs.first()
console.print(head)
`)
	want := `内容 Box { v: "内容" }
甲
["甲", "乙"]
[Row { a: "甲乙" }]
Row { a: "甲乙" }
`
	if got != want || code != 0 {
		t.Fatalf("有人接住的那几处不该被这一句尽头的拆碰掉：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestDictRemoveFreesTheValue checks destruction of the value position when `d.remove(key)` removes
// an entry. `hashset.remove` uses the same runtime routine; its value position stays 0, so nothing needs destroying.
func TestDictRemoveFreesTheValue(t *testing.T) {
	got, code := run(t, `
let xs:list<string> = ["甲", "乙", "丙"]
xs[0];
console.print(length(xs), xs)
xs.remove_at(0);
console.print(length(xs), xs)

let d:dict<string, string> = {}
d.set("一", "甲" + "乙")
d.set("二", "丙" + "丁")
d.remove("一")
console.print(length(d), d)
d.remove("没有")
console.print(length(d), d)

let dn:dict<string, int> = {}
dn.set("k", 1)
dn.remove("k")
dn.remove("k")
console.print(dn)

let s:hashset<string> = {}
s.add("甲" + "乙")
s.remove("甲乙")
s.remove("甲乙")
console.print(length(s), s)
`)
	want := `3 ["甲", "乙", "丙"]
2 ["乙", "丙"]
1 {"二": "丙丁"}
1 {"二": "丙丁"}
{}
0 {}
`
	if got != want || code != 0 {
		t.Fatalf("读出来没人接住与删成那一条之后的样子不对：\n got %q 码 %d\nwant %q", got, code, want)
	}

	// heapAt sets NEF_HEAP in this test child process; comparing other output afterwards would add an extra line, so this check runs last.
	for _, one := range []struct{ name, elem, val string }{
		{"值是文本", "string", `"甲乙" + "丙丁"`},
		{"值是list", "list<int>", "[1, 2, 3]"},
	} {
		if used := heapAt(t, `
for (i:int from 0 until 20000) {
    let d:dict<string, `+one.elem+`> = {}
    d.set("键", `+one.val+`)
    d.remove("键")
}
`); used > 4000 {
			t.Errorf("%s：两万圈删了又造，峰值 %d 字节，被删那一条的值大概还没人拆", one.name, used)
		}
	}
}
