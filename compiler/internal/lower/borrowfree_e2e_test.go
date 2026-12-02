// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// A block handed out as a borrow must not be released while it is borrowed. The borrow
// comes from an argument, a receiver, a loop variable, or a position read; releasing that block
// - by overwriting its container cell, clearing the container, or the like - leaves the borrower
// reading memory already returned to the heap.

// The container hangs on a class field: `box.xs` and `box.xs[0]` are not the same name, but
// the field-path summary sees that the callee rewrites that very field, so this is refused during
// checking; the runtime guard still backs up cross-package calls, methods and unseen writes.
const borrowFreeProbe = `class Node {
    tag:string
}

class Box {
    xs:list<Node>
}

method make_tag(t:string):string { return t.slice(0, 4) }

method build(t:string):Node { return new Node(tag: make_tag(t)) }

method probe(b:Box, n:Node) {
    b.xs[0] = build("BBBB")
    console.print("n.tag:", n.tag)
}

let box:Box = new Box(xs: [build("AAAA")])
probe(box, box.xs[0])
`

// TestBorrowedBlockNotReleasedRefused: a borrowed block handed in together with the whole object,
// and the callee rewrites that field: refused at the check stage, no need to wait for the runtime
// to hit the borrow table.
func TestBorrowedBlockNotReleasedRefused(t *testing.T) {
	if err := compileErr(borrowFreeProbe); err == nil ||
		!strings.Contains(err.Error(), "cannot pass element borrowed from 'box' alongside 'box' to a function that mutates it") {
		t.Fatalf("borrow+rewrite on a field should be refused at the check stage: err=%v", err)
	}
}

// TestBorrowReleasedAfterScopeEndsQuietly: a borrowed block not overwritten, returned normally
// after use, no error.
//
// This pins a false positive: when the borrow table holds handles from other frames, or what is
// taken back is not the borrowed block, a normal program must not be blocked.
func TestBorrowReleasedAfterScopeEndsQuietly(t *testing.T) {
	got, code := run(t, `class Node {
    tag:string
}

method show(n:Node):string { return n.tag }

let box:list<Node> = [new Node(tag: "甲"), new Node(tag: "乙")]
console.print(show(box[0]), show(box[1]), length(box))
`)
	if got != "甲 乙 2\n" || code != 0 {
		t.Fatalf("just reading, nobody should error:\n got %q code %d\nwant \"甲 乙 2\\n\"", got, code)
	}
}

// TestBorrowedBlockClearedRefused: the `clear` release path is also caught at the check stage:
// `b.xs.clear()` is recorded as a rewrite of field "xs", and the call site `drain(bag, bag.xs[0])`
// is refused on the spot.
// Text goes the other way: the block carries the shared mark, so clearing is a no-op -
// TestSharedTextSurvivesClear pins that half.
func TestBorrowedBlockClearedRefused(t *testing.T) {
	if err := compileErr(`class Tag {
    s:string
}

class Bag {
    xs:list<Tag>
}

method drain(b:Bag, one:Tag) {
    b.xs.clear()
    console.print(one.s)
}

let bag:Bag = new Bag(xs: [new Tag(s: "甲"), new Tag(s: "乙")])
drain(bag, bag.xs[0])
`); err == nil || !strings.Contains(err.Error(), "cannot pass element borrowed from 'bag' alongside 'bag' to a function that mutates it") {
		t.Fatalf("clear on a field should be refused at the check stage: err=%v", err)
	}
}

// TestSharedTextSurvivesClear: text passed into a callee and then cleared by the container: that
// block carries the shared mark, returning it is a no-op, and the callee's name still reads the
// original value.
func TestSharedTextSurvivesClear(t *testing.T) {
	got, code := run(t, `class BagS {
    xs:list<string>
}

method drain(b:BagS, one:string) {
    b.xs.clear()
    console.print(one)
}

let bag:BagS = new BagS(xs: ["甲" + "", "乙" + ""])
drain(bag, bag.xs[0])
`)
	if got != "甲\n" || code != 0 {
		t.Fatalf("shared text read corrupted after clear took it back:\n got %q code %d\nwant %q\n", got, code, "甲\n")
	}
}

// The same address coming from baked-in text is not a borrow. The library's real shape:
// press_key(key_name) borrows a literal in, then hands it to key_by_name(name), and that
// frame stores the same literal into a local. When the frame tail releases the local the outer
// frame's entry is still in the table, both addresses are the same literal, and the guard stops a
// release that returns nothing anyway - @free passes an address whose header size is zero.
// The same address coming from baked-in text is not a borrow. The library's real shape:
// press_key(key_name) borrows a literal in, then hands it to key_by_name(name), and that
// frame stores the same literal into a local. When the frame tail releases the local the outer
// frame's entry is still in the table, both addresses are the same literal, and the guard stops a
// release that returns nothing anyway - @free passes an address whose header size is zero.
func TestStaticLiteralBorrowIsNotGuarded(t *testing.T) {
	got, code := run(t, `method key_by_name(name:string) {
    let lowered:string = name.to_lower()
    let label:string = ""
    if (lowered == "enter") {
        label = "Enter"
    }
    console.print(label)
}

method press_key(key_name:string) {
    key_by_name(key_name)
}

press_key("Enter")
`)
	if got != "Enter\n" || code != 0 {
		t.Fatalf("字面量走了借用表这一趟：\n got %q 码 %d\nwant \"Enter\\n\"，退出码 0\n", got, code)
	}
}
