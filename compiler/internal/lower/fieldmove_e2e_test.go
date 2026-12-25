// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// TestFieldReadIntoNameIsHandover pins the half of that ruling that stays: reading a `class`
// mutable reference-typed field into a name IS the handover, and the field reads back empty.
// A look-through leaves the position alone: two reads of `h.leaf.v` both get the value.
func TestFieldReadIntoNameIsHandover(t *testing.T) {
	got, code := run(t, `
class Leaf {
    v:int
}
class Hold {
    leaf:Leaf
    n:int
}
let h:Hold = new Hold(leaf: new Leaf(v: 7), n: 3)
console.print(h.leaf.v, h.leaf.v + 1, h.leaf == null, h.n)
`)
	want := "7 8 false 3\n"
	if got != want || code != 0 {
		t.Fatalf("reading the same field three times should all get it:\n got %q code %d\nwant %q", got, code, want)
	}

	// Handing into a name: that position is handed out, reads back empty, the copy in hand is the
	// only holder
	got, code = run(t, `
class Leaf {
    v:int
}
class Hold {
    leaf:Leaf
}
let h:Hold = new Hold(leaf: new Leaf(v: 7))
let b:Leaf = take h.leaf
console.print(b.v, h.leaf == null)
`)
	if want := "7 true\n"; got != want || code != 0 {
		t.Fatalf("after the field copy is handed into a name, that position should be empty:\n got %q code %d\nwant %q", got, code, want)
	}

	// A field name written directly in a method body is this.that field, same rule
	got, code = run(t, `
class Leaf {
    v:int
}
class Hold {
    leaf:Leaf

    method take_out():Leaf {
        return take leaf
    }
}
let h:Hold = new Hold(leaf: new Leaf(v: 9))
let out:Leaf = h.take_out()
console.print(out.v, h.leaf == null)
`)
	if want := "9 true\n"; got != want || code != 0 {
		t.Fatalf("returning a field out in a method body, same rule:\n got %q code %d\nwant %q", got, code, want)
	}

	// Text field: the shared block, both places still read the same block
	text, tc := run(t, `
class Note {
    name:string
}
let n:Note = new Note(name: "甲")
let a:string = n.name
console.print(a, n.name, n.name == null)
`)
	if tc != 0 || strings.TrimSpace(text) != "甲 甲 false" {
		t.Fatalf("the text field read should still keep it: got %q code %d", text, tc)
	}

	// Per-round growth: one round reads a field into a name and the name returns the block at the end of the
	// body, so nothing should remain. heapSlope sets NEF_HEAP in this test's child process; comparing other output afterwards would add a line, so it runs last.
	tmpl := `class Leaf {
    v:int
}
class Hold {
    leaf:Leaf
}
let total:int = 0
for (i:int from 0 until @N@) {
    let h:Hold = new Hold(leaf: new Leaf(v: i))
    let b:Leaf = take h.leaf
    total = total + b.v
}
console.print(total)
`
	if slope := heapSlope(t, tmpl); slope >= 8 {
		t.Errorf("每轮还留 %g 字节：字段里那一份接进名字之后没人归还", slope)
	}
}

// TestFieldReadKeepsValueTypes checks the other half of the rule: value-type fields remain ordinary copies and survive repeated reads.
// A struct field is outside this rule too - a struct is a value type, so reading its slot copies the whole value rather than handing over the slot.
func TestFieldReadKeepsValueTypes(t *testing.T) {
	got, code := run(t, `
class Counter {
    n:int
    flag:boolean
}
let c:Counter = new Counter(n: 5, flag: true)
let a:int = c.n
let b:int = c.n
console.print(a, b, c.n)

struct Tag {
    name:string
}
let t:Tag = Tag { name: "甲" }
let x:string = t.name
let y:string = t.name
console.print(x, y, t.name)
`)
	want := "5 5 5\n甲 甲 甲\n"
	if got != want || code != 0 {
		t.Fatalf("值类型字段与 struct 字段不该被读走：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// overwriting a field still destroys the value it replaces: that position is the block's only
// source - a reading is only a look, nobody carries it away - so dismantling it on the spot cannot
// touch a block somebody else holds.
// overwriting a field still destroys the value it replaces: that position is the block's only
// source - a reading is only a look, nobody carries it away - so dismantling it on the spot cannot
// touch a block somebody else holds.
func TestFieldOverwriteFreesOld(t *testing.T) {
	got, code := run(t, `
class Row {
    n:int
}
class Box {
    inner:Row
    tag:string
}
let b:Box = new Box(inner: new Row(n: 1), tag: "头一份")
for (i:int from 0 until 200) {
    b.inner = new Row(n: i)
    b.tag = "第 " + number.to_string(i)
}
console.print(b.inner.n, length(b.tag))
`)
	if got != "199 5\n" || code != 0 {
		t.Fatalf("覆盖字段之后再读不对：\n got %q 码 %d\nwant %q", got, code, "199 5\n")
	}
}

// self-assignment adds no holder. The read on the right is booked as the handover, so the
// position is written empty and what was read goes back into the same position - one holding
// through the round, one destruction at the end. This used to need a handle comparison where the
// code is emitted; before that, the position and the value read out each kept a copy.
// self-assignment adds no holder. The read on the right is booked as the handover, so the
// position is written empty and what was read goes back into the same position - one holding
// through the round, one destruction at the end. This used to need a handle comparison where the
// code is emitted; before that, the position and the value read out each kept a copy.
func TestFieldSelfAssignKeepsOneHolder(t *testing.T) {
	const pre = "class Row {\n    n:int\n}\nclass Box {\n    inner:Row\n}\nlet b:Box = new Box(inner: new Row(n: 4))\n"
	got, code := run(t, pre+"b.inner = take b.inner\nconsole.print(b.inner.n)\n")
	if got != "4\n" || code != 0 {
		t.Fatalf("自赋值之后再读不对：\n got %q 码 %d\nwant %q", got, code, "4\n")
	}
	if slope := heapSlope(t, `class Row {
    n:int
}
class Box {
    inner:Row
}
let total:int = 0
for (i:int from 0 until @N@) {
    let b:Box = new Box(inner: new Row(n: i))
    b.inner = take b.inner
    total = total + b.inner.n
}
console.print(total)
`); slope >= 8 {
		t.Errorf("每轮还留 %g 字节：自赋值那一圈多出一个持有者", slope)
	}
}
