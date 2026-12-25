// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/codegen"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/lower"
	"neflang.org/nf/internal/parser"
)

// TestStructValues covers the whole struct set: creating values, reading and writing fields, full
// copies at every handover, being a class field, boxing and unboxing, and putting one in a list and reading it back.
//
// The shape is "one whole block on the heap plus a handle in hand", so the core of this test is
// **whether the copy happened**: one missing copy makes a change to one value affect the other and the output goes wrong immediately.
func TestStructValues(t *testing.T) {
	got, code := run(t, `struct Size {
    w:int
    h:int
}

method area(s:Size):int {
    return s.w * s.h
}

method twice(s:Size):Size {
    s.w = s.w * 2
    return s
}

let a:Size = Size { w: 3, h: 4 }
let b:Size = a
b.w = 10
console.print(a.w, a.h, b.w, area(a))

let big:Size = twice(a)
console.print(a.w, big.w, area(big))

class Banner {
    size:Size
    title:string
}

let bn:Banner = new Banner(size: a, title: "标题")
bn.size.h = 99
console.print(a.h, bn.size.h, length(bn.title))

let box:list<object> = []
box.add(a as object)
let one:object = box.remove_at(0)
console.print(one is Size)
let back:Size = (take one) as Size
console.print(back.w, back.h)

let sizes:list<Size> = [a, b]
sizes[0].h = 77
console.print(sizes[0].w, sizes[0].h, a.h, length(sizes))
`)
	want := "3 4 10 12\n" + // assignment is a separate copy: changing b leaves a alone
		"3 6 24\n" + // one copy for the argument and one for the return: a is still 3
		"4 99 2\n" + // a struct field: the object block and a each go their own way
		"true\n" +
		"3 4\n" +
		"3 77 4 2\n" // each list slot is its own copy; changing it leaves a alone
	if got != want || code != 0 {
		t.Fatalf("struct 的整份拷贝不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestStructNarrowPadKeepsItsBlock pins that "block size and field offsets use the same layout".
//
// The shape is `{boolean, int, boolean, string}`: the field widths sum to 18, and natural alignment
// puts them at 0, 8, 16, 24, so the block needs 32 bytes. If the block were built at 18 (@alloc rounds
// sizes up to a multiple of eight, which does not restore the missing padding), writing the last field
// at offset 24 would run eight bytes past the block end, straight into the next block's header - those
// eight bytes are a runtime type tag and data size, overwritten by two halves of a text handle. All three
// symptoms come from here: whole-value printing reads the block through the field table and finds a
// corrupted neighbor; a full copy (@copy_block uses the same number as length) misses the last field;
// json.from_value and the printer use the same field table and path.
// had all eight-byte fields, whose width sum happened to equal the layout, so the bug never showed there.
func TestStructNarrowPadKeepsItsBlock(t *testing.T) {
	got, code := run(t, `struct Beat {
    visible:boolean
    count:int
    fallback:boolean
    owner:string
}

let b:Beat = Beat { visible: true, count: 3, fallback: false, owner: "nef" }
console.print(b)

let c:Beat = b
console.print(c.visible, c.count, c.fallback, c.owner)

let xs:list<Beat> = [b]
console.print(xs[0].owner, json.from_value(xs[0]).to_json())
`)
	want := "Beat { visible: true, count: 3, fallback: false, owner: \"nef\" }\n" +
		"true 3 false nef\n" +
		"nef {\"visible\":true,\"count\":3,\"fallback\":false,\"owner\":\"nef\"}\n"
	if got != want || code != 0 {
		t.Fatalf("窄字段让出的填空没算进块里：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestStructLocalsDieAtTheClosingBrace pins the path "a value-returning method reaches its final }".
//
// This is the closest match to the reported symptom: inside a `method check(n:int):boolean`, a
// struct with a narrow field, a list, and a Json are built and then `return` runs; the process does
// not fail on the checking statements but silently disappears **as the method is about to exit**.
// The block was built too small using the sum of field widths, so writing the last field ran eight bytes
// past the block end into **the neighboring block's header** (runtime type tag and data size). Nothing
// touches that neighbor before the path finishes, so the fault only appears at `}` - exactly where
// this method's locals are dismantled and the neighbor is first returned to the free list.
// Three cleanups are pinned: a method returning boolean with a struct, list, and Json among its
// locals (normal path to `}`); a method returning early from a while loop (the early-cleanup path);
// and a method handing a struct converted to Json back as its result (one copy for the result and one for the locals).
//
// All three must run many rounds: when a broken block gets hit depends on what this round allocated,
// and a single round cannot hit it. What this pins is **the shape working end to end** (return,
// early cleanup, and handing over a tree all succeed); the deterministic check of that arithmetic is
// `TestStructNarrowPadKeepsItsBlock`, where the last field's value changes on the spot. The heap
// when that block is returned depend on what is allocated at the moment, so it appears as rare and silent.
func TestStructLocalsDieAtTheClosingBrace(t *testing.T) {
	got, code := run(t, `struct Pad {
    on:boolean
    n:int
    off:boolean
    s:string
}

method check(n:int):boolean {
    let p:Pad = Pad { on: true, n: n, off: false, s: "v" + number.to_string(n) }
    let xs:list<int> = [n, n + 1, n + 2]
    let tree:Json = json.from_value(p)
    let rendered:string = tree.to_json()
    let ok:boolean = length(rendered) > 10 && length(xs) == 3 && p.n == n && p.s == "v" + number.to_string(n)
    return ok
}

method find(target:int):int {
    let p:Pad = Pad { on: true, n: target, off: false, s: "v" }
    let xs:list<int> = [1, 2, 3]
    let tree:Json = json.from_value(p)
    let rendered:string = tree.to_json()
    let i:int = 0
    while (i < 40) {
        if (i == target) {
            return i + length(xs) + length(rendered)
        }
        i = i + 1
    }
    return -1
}

method body_of(n:int):Json {
    let p:Pad = Pad { on: true, n: n, off: false, s: "v" }
    let tree:Json = json.from_value(p)
    let box:Json = json.empty_object()
    box.set("body", take tree)
    box.set("seq", n)
    return box
}

let good:int = 0
for (i:int from 0 until 300) {
    if (check(i)) {
        good = good + 1
    }
}
console.print("checked:", good)

let scans:int = 0
for (i:int from 0 until 300) {
    scans = scans + find(i % 40)
}
console.print("scanned:", scans)

let total:int = 0
for (i:int from 0 until 300) {
    let j:Json = body_of(i)
    total = total + length(j.to_json())
}
console.print("bodies:", total > 0)
`)
	want := "checked: 300\nscanned: 17870\nbodies: true\n"
	if got != want || code != 0 {
		t.Fatalf("带返回值的方法收尾这一趟不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestStructRefusals pins the field rule: a struct with a "handle-kind" field is refused - a full
// copy copies those eight bytes, leaving two holders pointing at one object, so a value type would no longer be a value type.
// This check happens at check time in the front end; it is not an unimplemented case in this version.
func TestStructRefusals(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"field is a class", `class Note {
    body:string
}

struct Holder {
    n:Note
}

let h:Holder = Holder { n: new Note(body: "便条") }
console.print(h.n.body)
`, "struct field must be a value type, string, or struct"},
		{"field is a box", `struct Holder {
    o:object
}
`, "struct field must be a value type, string, or struct"},
		{"field is a list", `struct Bag {
    items:list<int>
}
`, "struct field must be a value type, string, or struct"},
	}
	for _, tc := range cases {
		err := compileErr(tc.src)
		if err == nil {
			t.Errorf("%s：这一条该在编译期就拦下来，结果放行了", tc.name)
			continue
		}
		if !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s：rejected, but the message is wrong：%v", tc.name, err)
		}
	}
}

// TestStructNestedCopy covers a nested struct field: copying the outer value must also create a
// only refuses a field pointing directly at itself, so the cycle must be built by this test.
func TestStructNestedCopy(t *testing.T) {
	got, code := run(t, `struct Inner {
    v:int
}

struct Outer {
    i:Inner
    tag:int
}

let a:Outer = Outer { i: Inner { v: 1 }, tag: 2 }
let b:Outer = a
b.i.v = 99
b.tag = 7
console.print(a.i.v, a.tag, b.i.v, b.tag)
`)
	want := "1 2 99 7\n"
	if got != want || code != 0 {
		t.Fatalf("嵌了一层 struct 的整份拷贝不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestStructEquality covers equality: two independently created copies with equal fields must compare equal.
// A struct is one block in memory, so comparing handles would give a plausible but wrong answer;
// NaN never equals anything.
func TestStructEquality(t *testing.T) {
	got, code := run(t, `struct Point {
    x:int
    y:int
}

struct Tag {
    name:string
    ratio:float
}

let a:Point = Point { x: 1, y: 2 }
let b:Point = a
let c:Point = Point { x: 1, y: 3 }
console.print(a == b, a == c, a != c)

let t1:Tag = Tag { name: "甲", ratio: 0.5 }
let t2:Tag = Tag { name: "甲", ratio: 0.5 }
let t3:Tag = Tag { name: "乙", ratio: 0.5 }
let n1:Tag = Tag { name: "甲", ratio: 0.0 / 0.0 }
let n2:Tag = Tag { name: "甲", ratio: 0.0 / 0.0 }
console.print(t1 == t2, t1 == t3, t1 != t3, n1 == n2)
`)
	want := "true false true\ntrue false true false\n"
	if got != want || code != 0 {
		t.Fatalf("struct 的判等不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
	if err := compileErr("struct P {\n    x:int\n}\n\nlet a:P = P { x: 1 }\nconsole.print(a < a)\n"); err == nil ||
		!strings.Contains(err.Error(), "only == and != are defined for P; ordering is not supported") {
		t.Fatalf("struct ordering should be rejected at compile time，got err=%v", err)
	}
}

// TestStructCopiesAreOwned checks ownership of the two blocks left by a struct declaration:
//
//   - `let r:Row = Row { ... }`: the initializer is already a freshly built block, so no extra copy should be made.
//   - `let q:Row = r`: this copy is necessary (r is still usable), the copy belongs to `q`, and is destroyed at end of scope.
//
// 20,000 rounds measured: the first was 480,160 bytes before the fix (one block per round), now 160;
// both together were 960,160, now 184. One older issue untouched here: overwriting a struct name
// (`r = Row { ... }`) neither destroys the replaced block nor prevents a new one, 960,160 bytes over 20,000 rounds (48 per round).
func TestStructCopiesAreOwned(t *testing.T) {
	for _, one := range []struct{ name, src string }{
		{"字面量接住", `
struct Row {
    a:int
    b:int
}
for (i:int from 0 until 20000) {
    let r:Row = Row { a: 1, b: 2 }
}
`},
		{"名字接名字", `
struct Row {
    a:int
    b:int
}
for (i:int from 0 until 20000) {
    let r:Row = Row { a: 1, b: 2 }
    let q:Row = r
}
`},
	} {
		if used := heapAt(t, one.src); used > 4000 {
			t.Errorf("%s：两万圈峰值 %d 字节，那一块大概还没人拆", one.name, used)
		}
	}
}

// compileErr runs the whole chain but returns the error instead of failing the test as build does -
// these tests need to verify exactly whether the program is refused and which message is reported.
func compileErr(src string) error {
	toks, err := lexer.Lex(src)
	if err != nil {
		return err
	}
	f, err := parser.Parse("t.nf", toks)
	if err != nil {
		return err
	}
	prog := &check.Program{Files: []*ast.File{f}, Entry: "t.nf"}
	errs, facts := check.RunWithFacts(prog, true)
	if len(errs) > 0 {
		return &errs[0]
	}
	p, err := lower.Run(prog, facts)
	if err != nil {
		return err
	}
	l := codegen.NewLinker()
	d := codegen.BuildData(p)
	entry, err := codegen.Emit(p, l, d)
	if err != nil {
		return err
	}
	_, err = l.Build(d.User, entry)
	return err
}
