// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// writes_test.go pins the compile-time refusal of "a borrowed element handed in together with
// the whole container". It used to blow up only at runtime: rewriting the container released the
// element, the borrowed piece was taken back, and @free_guarded met the borrow table (10097). Each
// function now carries a summary of which parameters it rewrites, and a call site can refuse.
package check

import "testing"

const writesHead = `class Item {
    tag:string
}
`

func TestBorrowedElementWithContainerRefused(t *testing.T) {
	// Container first, borrowed element after
	expectErr(t, writesHead+`
method sink(xs:list<Item>, one:Item) {
    xs.clear()
}
let a:list<Item> = [new Item(tag: "甲")]
sink(a, a[0])
`, "cannot pass element borrowed from 'a' alongside 'a' to a function that mutates it")
	// Argument order reversed, and the callee's parameter order follows: still rejected
	expectErr(t, writesHead+`
method sink(one:Item, xs:list<Item>) {
    xs[0] = new Item(tag: "乙")
}
let a:list<Item> = [new Item(tag: "甲")]
sink(a[0], a)
`, "cannot pass element borrowed from 'a' alongside 'a' to a function that mutates it")
	// A dict set overwrite also releases the old value
	expectErr(t, writesHead+`
method sink(one:Item, table:dict<string, Item>) {
    table.set("k", new Item(tag: "乙"))
}
let d:dict<string, Item> = {"k": new Item(tag: "甲")}
sink(d["k"], d)
`, "cannot pass element borrowed from 'd' alongside 'd' to a function that mutates it")
}

func TestBorrowedElementWithReadOnlyCalleeAccepted(t *testing.T) {
	// Callee is read-only: handing in a borrowed element with the container is fine
	expectOK(t, writesHead+`
method show(xs:list<Item>, one:Item) {
    console.print(length(xs), one.tag)
}
let a:list<Item> = [new Item(tag: "甲")]
show(a, a[0])
`)
	// Two different containers: what is rewritten is the other one, the borrowed piece is
	// unaffected
	expectOK(t, writesHead+`
method sink(xs:list<Item>, one:Item) {
    xs.clear()
}
let a:list<Item> = [new Item(tag: "甲")]
let b:list<Item> = [new Item(tag: "乙")]
sink(b, a[0])
`)
}

// TestWriteSummarySeesForwardCalls pins the forwarding layer: `outer` does not write `xs`
// itself, but it hands `xs` to `sink` which does, so the summary counts it as a write.
func TestWriteSummarySeesForwardCalls(t *testing.T) {
	expectErr(t, writesHead+`
method sink(xs:list<Item>) {
    xs.clear()
}

method outer(xs:list<Item>, one:Item) {
    sink(xs)
}

let a:list<Item> = [new Item(tag: "甲")]
outer(a, a[0])
`, "cannot pass element borrowed from 'a' alongside 'a' to a function that mutates it")
}

// TestWriteSummaryForwardBeforeDefinition: a definition written after the call still works; summaries are computed before any function body is checked.
func TestWriteSummaryForwardBeforeDefinition(t *testing.T) {
	expectErr(t, writesHead+`
let a:list<Item> = [new Item(tag: "甲")]
sink(a, a[0])

method sink(xs:list<Item>, one:Item) {
    xs.clear()
}
`, "cannot pass element borrowed from 'a' alongside 'a' to a function that mutates it")
}

// TestBorrowedElementThroughField pins the field layer: when a container hangs off a class field,
// `box` and `box.xs[0]` are not the same name, but the callee writes exactly that field, so checking must reject it too.
// Summaries are keyed by the field path of the formal parameter: `b.xs[0] = v` and `b.xs.clear()` both record "xs".
func TestBorrowedElementThroughField(t *testing.T) {
	const head = `class Node {
    tag:string
}
class Box {
    xs:list<Node>
    ys:list<Node>
}
`
	// A position behind a field is overwritten: reject.
	expectErr(t, head+`
method probe(b:Box, n:Node) {
    b.xs[0] = new Node(tag: "乙")
}
let box:Box = new Box(xs: [new Node(tag: "甲")], ys: [])
probe(box, box.xs[0])
`, "cannot pass element borrowed from 'box' alongside 'box' to a function that mutates it")
	// clear on a field: reject.
	expectErr(t, head+`
method drain(b:Box, n:Node) {
    b.xs.clear()
}
let box:Box = new Box(xs: [new Node(tag: "甲")], ys: [])
drain(box, box.xs[0])
`, "cannot pass element borrowed from 'box' alongside 'box' to a function that mutates it")
	// The container itself is the field: `box.xs` and `box.xs[0]` are recognised too.
	expectErr(t, head+`
method sink(xs:list<Node>, n:Node) {
    xs.clear()
}
let box:Box = new Box(xs: [new Node(tag: "甲")], ys: [])
sink(box.xs, box.xs[0])
`, "cannot pass element borrowed from 'box' alongside 'box' to a function that mutates it")
	// False-positive guard: writing ys while xs is borrowed - two different fields, so it must not be rejected.
	expectOK(t, head+`
method drain(b:Box, n:Node) {
    b.ys.clear()
}
let box:Box = new Box(xs: [new Node(tag: "甲")], ys: [])
drain(box, box.xs[0])
`)
	// False-positive guard: two fields each read a value and pass it to a function that only changes the first field.
	expectOK(t, head+`
method bump(b:Box, n:Node) {
    b.xs.clear()
}
let box:Box = new Box(xs: [new Node(tag: "甲")], ys: [new Node(tag: "乙")])
bump(box, box.ys[0])
`)
}
