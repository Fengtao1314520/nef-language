// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// Printing for whole containers and boxes (the two exits `console.print` and `number.to_string`).
//
// Three rules: shapes follow the literal spelling; a slot hit by a cycle prints `...`;
// beyond cycles there is also a 32-level depth cap, which gives the same token.
// Every expectation comes from an actual run, so a semantic change fails here first.

// TestPrintContainers checks the shell and every slot inside for list, dict, and set.
//
// Dicts and sets hold one key each: hash-table iteration has no guaranteed order, so a table with several keys would drift here.
func TestPrintContainers(t *testing.T) {
	got, code := run(t, `
let ps:list<string> = ["甲", "乙"]
let nested:list<list<int>> = [[1, 2], [3]]
let nums:list<int> = [3, 1, 2]
let empty_list:list<int> = []
let d:dict<string, int> = {"甲": 7}
let empty_dict:dict<string, int> = {}
let s:hashset<int> = {7}
let empty_set:hashset<int> = {}
console.print(ps)
console.print(nested)
console.print(nums)
console.print(empty_list)
console.print(d)
console.print(empty_dict)
console.print(s)
console.print(empty_set)
console.print("甲", ps, "乙")
`)
	want := `["甲", "乙"]
[[1, 2], [3]]
[3, 1, 2]
[]
{"甲": 7}
{}
{7}
{}
甲 ["甲", "乙"] 乙
`
	if got != want || code != 0 {
		t.Fatalf("容器印法不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestPrintEscapesTextInsideContainers checks escaping of text in containers and fields:
// quotes and backslashes gain one backslash, newline becomes \u000a, and non-ASCII text stays as-is in quotes.
func TestPrintEscapesTextInsideContainers(t *testing.T) {
	got, code := run(t, `
let q:string = "a\"b"
let sl:string = "c\\d"
let nl:string = "e\nf"
console.print([q, sl, nl, "甲"])
`)
	want := `["a\"b", "c\\d", "e\u000af", "甲"]
`
	if got != want || code != 0 {
		t.Fatalf("文本转义印法不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestPrintShapes checks struct and class: `Name { a: 1, b: "a" }`, a type with no fields prints `E { }`,
// a null handle prints `null`, and narrow fields (boolean/byte/unicode) are read at their own width without pulling in the neighboring field's value.
func TestPrintShapes(t *testing.T) {
	got, code := run(t, `
struct Point {
    x:int
    y:int
}
struct Empty {
}
struct Narrow {
    on:boolean
    b:byte
    c:unicode
    tail:int
}
class Bag {
    name:string
    items:list<int>
}
let p:Point = Point { x: 1, y: 2 }
let e:Empty = Empty { }
let n:Narrow = Narrow { on: true, b: 200, c: '甲', tail: 7 }
let g:Bag = new Bag(name: "甲", items: [1, 2])
let none:Bag = null
console.print(p)
console.print(e)
console.print(n)
console.print(g)
console.print(none)
console.print(number.to_string(p))
`)
	want := `Point { x: 1, y: 2 }
Empty { }
Narrow { on: true, b: 200, c: 甲, tail: 7 }
Bag { name: "甲", items: [1, 2] }
null
Point { x: 1, y: 2 }
`
	if got != want || code != 0 {
		t.Fatalf("struct／class 印法不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestPrintBoxes checks boxes: unboxing and printing the value inside shows that value's own shape.
//
// Boxing a value type allocates a separate block (with the payload after the runtime type tag), while a
// paths, so each needs a case or only one path would actually run. Boxing a null handle still prints `null`.
func TestPrintBoxes(t *testing.T) {
	got, code := run(t, `
struct Point {
    x:int
    y:int
}
class Bag {
    name:string
}
let p:Point = Point { x: 1, y: 2 }
let g:Bag = new Bag(name: "甲")
let box:object = p as object
let none:Bag = null
console.print(box)
console.print((take g) as object)
console.print(7 as object)
console.print(true as object)
console.print('甲' as object)
console.print(1.5 as object)
console.print((take none) as object)
`)
	want := `Point { x: 1, y: 2 }
Bag { name: "甲" }
7
true
甲
1.5
null
`
	if got != want || code != 0 {
		t.Fatalf("盒子印法不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestPrintBoxedEnum checks a boxed `enum`: the printed result must be exactly the same as when it is not boxed.
//
// This came from a real bug: `enum` is a value type and `x as object` passed checking, but the
// runtime-type-tag → runtime type descriptor table had no row for `enum` (`fillTagTable` then recognized only `struct` and
// `class` by `objKind`), so the printer fell into the "unrecognized" branch and printed the depth-cap
// `...` while the program still exited 0. That is harder to diagnose than a crash because the screen
// a box as a dict value, plus one case through `number.to_string` (which shares the printer with `console.print`).
func TestPrintBoxedEnum(t *testing.T) {
	got, code := run(t, `
enum Color { red, green }
console.print(Color.red)
console.print(Color.red as object)
console.print([Color.red as object, Color.green as object])
let byName:dict<string, object> = {"甲": Color.green as object}
console.print(byName)
console.print(number.to_string(Color.green as object))
`)
	want := `0
0
[0, 1]
{"甲": 1}
1
`
	if got != want || code != 0 {
		t.Fatalf("盒子里的 enum 印法不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestPrintSideBySide checks that "a duplicate appearing side by side is not a cycle": the same container
// the nested-reference path, not by repeated content.
func TestPrintSideBySide(t *testing.T) {
	got, code := run(t, `
class Bag {
    name:string
    leaves:list<Leaf>
}
class Leaf {
    tag:string
}
let two:list<Bag> = [new Bag(name: "甲", leaves: []), new Bag(name: "乙", leaves: [])]
console.print(two, two)
`)
	want := "[Bag { name: \"甲\", leaves: [] }, Bag { name: \"乙\", leaves: [] }] " +
		"[Bag { name: \"甲\", leaves: [] }, Bag { name: \"乙\", leaves: [] }]\n"
	if got != want || code != 0 {
		t.Fatalf("并列印法不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestCycleNoLongerBuildable records a consequence of the ownership rule:
// cycles **can no longer be constructed** in the language. Building one would need "the same block held
// by two slots", but reading a mutable field hands over the value in that slot:
// `let r = w.keep` empties the `w.keep` slot, cutting the loop back on the spot.
// That read once became a read-only borrow, which would have let the field block and `r` each hold a
// copy, giving the printer's "print `...` on return to the same spot" rule and `nef.destroy`'s dest mark a
// language-level path to follow. After narrowing, that path is still unreachable, so both protections remain guardrails (another layer of defense).
func TestCycleNoLongerBuildable(t *testing.T) {
	const src = `class Bag {
    name:string
    leaves:list<int>
}
class Wrap {
    keep:Bag
}
let w:Wrap = new Wrap(keep: new Bag(name: "丙", leaves: []))
let r:Bag = take w.keep
r.leaves.add(1)
console.print(r.name, w.keep == null)
`
	got, code := run(t, src)
	if code != 0 {
		t.Fatalf("那一份接进名字之后打印退出码 %d（要 0）：\n%s", code, got)
	}
	if want := "丙 true\n"; got != want {
		t.Fatalf("接走那一份之后字段里那个位置该空着：\n got %q\nwant %q", got, want)
	}
	// Reading the same data several times still finds it: what is blocked is the "take it" read, not a look at it.
	got, code = run(t, `class Bag {
    name:string
    leaves:list<int>
}
class Wrap {
    keep:Bag
}
let w:Wrap = new Wrap(keep: new Bag(name: "丙", leaves: []))
w.keep.leaves.add(1)
console.print(w.keep.name, w.keep.leaves, w.keep.name)
`)
	if code != 0 || got != "丙 [1] 丙\n" {
		t.Fatalf("顺着字段读与就地改都该照常: got %q 码 %d", got, code)
	}
}

// TestPrintDepthCap checks the depth cap: beyond cycles, 32 more levels are limited so deeply nested
// but valid data cannot blow up the output.
// One level is a class plus its list, counted as two, so a chain of 41 nodes hits the cap at node 17.
// Both give the same token `...` - the reader need not distinguish a cycle from excessive depth.
func TestPrintDepthCap(t *testing.T) {
	got, code := run(t, `
class Node {
    kids:list<Node>
}
method grow(n:int):Node {
    let x:Node = new Node(kids: [])
    if (n > 0) {
        x.kids.add(grow(n - 1))
    }
    return x
}
console.print(grow(40))
console.print(grow(6))
`)
	if code != 0 {
		t.Fatalf("跑挂了：码 %d", code)
	}
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 2 {
		t.Fatalf("该两行：%q", got)
	}
	wantDeep := strings.Repeat("Node { kids: [", 16) + "..." + strings.Repeat("] }", 16)
	if lines[0] != wantDeep {
		t.Fatalf("40 层该被上限截住：\n got %q\nwant %q", lines[0], wantDeep)
	}
	wantSix := strings.Repeat("Node { kids: [", 7) + strings.Repeat("] }", 7)
	if lines[1] != wantSix {
		t.Fatalf("7 个节点没到上限，该印满：\n got %q\nwant %q", lines[1], wantSix)
	}
}

// TestToStringMatchesPrint checks that both exits use the same code: output printed to the screen and
// text conversion agree byte for byte, including nested containers and boxes inside containers.
func TestToStringMatchesPrint(t *testing.T) {
	got, code := run(t, `
struct Point {
    x:int
    y:int
}
let ps:list<string> = ["甲", "乙"]
let shapes:list<Point> = [Point { x: 1, y: 2 }]
let d:dict<string, list<int>> = {"甲": [1, 2]}
let mixed:list<object> = []
mixed.add(Point { x: 3, y: 4 } as object)
mixed.add(5 as object)
mixed.add('乙' as object)
console.print(number.to_string(ps) + "!")
console.print(shapes)
console.print(d)
console.print(mixed)
console.print(number.to_string(mixed))
console.print(number.to_string(shapes[0]))
`)
	want := `["甲", "乙"]!
[Point { x: 1, y: 2 }]
{"甲": [1, 2]}
[Point { x: 3, y: 4 }, 5, 乙]
[Point { x: 3, y: 4 }, 5, 乙]
Point { x: 1, y: 2 }
`
	if got != want || code != 0 {
		t.Fatalf("两处出口不一致：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestPrintNullInside checks the "null handle nested in a container" slot: it prints `null` without crashing.
//
// One line prints three values, one of them a null handle: `null` in that slot is clear enough, and the other two print normally.
func TestPrintNullInside(t *testing.T) {
	got, code := run(t, `
class Bag {
    name:string
}
let some:Bag = new Bag(name: "甲")
let none:Bag = null
let box:list<Bag> = [take some, take none]
console.print(box)
// A list literal counts as handing over: putting some or none into that slot hands its value over,
// so to test accessing a field on a null handle we need a separate name initialized to empty.
let other:Bag = null
console.print(other.name)
`)
	if code == 0 || !strings.Contains(got, "error (10092)") {
		t.Fatalf("空句柄点字段该报 10092 号: got %q 码 %d", got, code)
	}
	if !strings.Contains(got, `[Bag { name: "甲" }, null]`) {
		t.Fatalf("list里那个位置空句柄该印 null: got %q", got)
	}
}
