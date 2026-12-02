// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// A take-out spelling for a dict's value position.
//
// Reading a position hands back a read-only borrow, so `let one:C = d["key"]` cannot keep that
// value; a list has `remove_at(position)`, a tree has `json.take`, but a dict's position could
// only be read, not kept.
// `d.take(key)` fills that gap: with the key present, the value goes to the name that receives
// it, the bucket position reads back as `null`, and the entry itself stays in the container; a
// missing key throws the existing 10032, which happens before anything is cleared, so nothing is
// half taken.

// TestDictTakeHandsTheValueOver: the taken-out value belongs to the name that receives it, and
// the bucket position reads back null.
func TestDictTakeHandsTheValueOver(t *testing.T) {
	got, code := run(t, `class Note {
    body:string
}

let d:dict<string, Note> = {}
d.set("甲", new Note(body: "第一段"))
d.set("乙", new Note(body: "第二段"))
let one:Note = d.take("甲")
console.print(one.body, d.contains("甲"), length(d), d.get("甲", new Note(body: "补")), d["乙"].body)
`)
	if code != 0 {
		t.Fatalf("the take-out step:\n got %q code %d\nwant exit code 0\n", got, code)
	}
	want := "第一段 true 2 null 第二段\n"
	if got != want {
		t.Fatalf("the take-out step:\n got %q\nwant %q\n", got, want)
	}
}

// TestDictTakeMissingKeyThrows: missing key throws 10032, the container is not touched at all.
func TestDictTakeMissingKeyThrows(t *testing.T) {
	got, code := run(t, `class Note {
    body:string
}

let d:dict<string, Note> = {}
d.set("甲", new Note(body: "第一段"))
try {
    let one:Note = d.take("丙")
    console.print("走不到这一句", one.body)
} catch (c, m, at) {
    console.print(c, m, length(d))
}
`)
	if code != 0 || !strings.Contains(got, "10032") || !strings.Contains(got, " 1") {
		t.Fatalf("missing key case:\n got %q code %d\nwant the message has 10032, container still has one entry\n", got, code)
	}
}

// TestDictTakeEndsNoDoubleRelease: after taking out, the container ends on its own, that position
// is already empty, and it must not be dismantled a second time.
//
// This pins the clearing step: when the bucket position still holds the pre-take handle, the
// container's destruction and the name's frame-tail return would dismantle the same block twice.
// Each round creates a Note, takes it out, and the name returns at the round's end; net growth
// should be zero.
func TestDictTakeEndsNoDoubleRelease(t *testing.T) {
	const tmpl = `class Note {
    body:string
}

let d:dict<string, Note> = {}
for (i:int from 0 until @N@) {
    d.set("甲", new Note(body: "第一段"))
    let one:Note = d.take("甲")
    if (one.body == null) {
        console.print("接不住")
    }
}
`
	if grew := heapSlope(t, tmpl); grew != 0 {
		t.Fatalf("摘出来那一步每圈遗留 %.1f 字节（要 0：那一份由名字的圈尾归还，桶里那一个位置已经空着）\n", grew)
	}
}

// TestDictTakeOnValueTypeIsRefused: a value-type slot has no held block to take, so checking refuses it.
//
// `d["key"]` read once is already in your hands (it is a copy); to take the record out instead,
// write `remove`. This lands at check time, so this case only compiles and does not run.
func TestDictTakeOnValueTypeIsRefused(t *testing.T) {
	src := "let d:dict<string, int> = {\"甲\": 1}\nlet n:int = d.take(\"甲\")\n"
	if err := compileErr(src); err == nil {
		t.Fatalf("值类型那一个位置不该有摘出来的写法：\n %s 编译通过了\n", src)
	}
}
