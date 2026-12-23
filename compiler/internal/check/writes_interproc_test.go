// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// writes_interproc_test.go pins the extended interprocedural write summary: class methods,
// interface dispatch, named imports, and package-qualified calls all feed the same
// compile-time borrow/container conflict check.

package check

import (
	"testing"

	"neflang.org/nf/internal/ast"
)

const methodItemHead = `class Item {
    tag:string
}
`

func TestWriteSummaryThroughMethodReceiver(t *testing.T) {
	// `Box.drain` clears this.xs; `outer` forwards its receiver, so `box` is mutated too.
	expectErr(t, methodItemHead+`class Box {
    xs:list<Item>
    method drain(one:Item) {
        this.xs.clear()
    }
}
method outer(b:Box, one:Item) {
    b.drain(one)
}
let box:Box = new Box(xs: [new Item(tag: "甲")])
outer(box, box.xs[0])
`, "cannot pass element borrowed from 'box' alongside 'box' to a function that mutates it")
}

func TestWriteSummaryThroughMethodArgument(t *testing.T) {
	// The method mutates its explicit parameter; the forwarding function must inherit that write.
	expectErr(t, methodItemHead+`class Box {
    method reset(xs:list<Item>) {
        xs.clear()
    }
}
method outer(b:Box, xs:list<Item>, one:Item) {
    b.reset(xs)
}
let box:Box = new Box()
let a:list<Item> = [new Item(tag: "甲")]
outer(box, a, a[0])
`, "cannot pass element borrowed from 'a' alongside 'a' to a function that mutates it")
}

func TestMethodCallReceiverBorrowConflict(t *testing.T) {
	// A direct method call also carries the receiver into the check: `box` and `box.xs[0]`
	// reach the same method frame where `this.xs.clear()` frees the borrowed element.
	expectErr(t, methodItemHead+`class Box {
    xs:list<Item>
    method drain(one:Item) {
        this.xs.clear()
    }
}
let box:Box = new Box(xs: [new Item(tag: "甲")])
box.drain(box.xs[0])
`, "cannot pass element borrowed from 'box' alongside 'box' to a function that mutates it")
}

func TestMethodWriteSummaryFalsePositiveGuard(t *testing.T) {
	// The method writes ys while the borrow comes from xs: different field paths, no rejection.
	expectOK(t, methodItemHead+`class Box {
    xs:list<Item>
    ys:list<Item>
    method drain(one:Item) {
        this.ys.clear()
    }
}
method outer(b:Box, one:Item) {
    b.drain(one)
}
let box:Box = new Box(xs: [new Item(tag: "甲")], ys: [])
outer(box, box.xs[0])
`)
}

func TestMethodWriteSummaryReadOnlyGuard(t *testing.T) {
	// A method that only reads its parameter must not add a write edge to the caller.
	expectOK(t, methodItemHead+`class Box {
    method peek(xs:list<Item>) {
        console.print(length(xs))
    }
}
method outer(b:Box, xs:list<Item>, one:Item) {
    b.peek(xs)
}
let box:Box = new Box()
let a:list<Item> = [new Item(tag: "甲")]
outer(box, a, a[0])
`)
}

func TestInterfaceImplementationMethodSummary(t *testing.T) {
	// A method declared to satisfy an interface is summarized like any other class method:
	// clearing the container parameter must be visible at the concrete call site.
	expectErr(t, `interface Sink {
    method drain(xs:list<Bytes>, one:Bytes)
}
class Real base Sink {
    method drain(xs:list<Bytes>, one:Bytes) {
        xs.clear()
    }
}
let r:Real = new Real()
let a:list<Bytes> = [bytes.allocate(0)]
r.drain(a, a[0])
`, "cannot pass element borrowed from 'a' alongside 'a' to a function that mutates it")
}

func TestNamedImportWriteSummary(t *testing.T) {
	errs := twoFiles(t, `import { trap } from "./b.nf"
let a:list<Bytes> = [bytes.allocate(0)]
trap(a, a[0])
`, `export method trap(xs:list<Bytes>, one:Bytes) {
    xs.clear()
}
`)
	expectMsg(t, errs, "cannot pass element borrowed from 'a' alongside 'a' to a function that mutates it")
}

func TestNamedImportWriteSummaryReadOnly(t *testing.T) {
	errs := twoFiles(t, `import { peek } from "./b.nf"
let a:list<Bytes> = [bytes.allocate(0)]
peek(a, a[0])
`, `export method peek(xs:list<Bytes>, one:Bytes) {
    console.print(length(xs))
}
`)
	if len(errs) > 0 {
		t.Fatalf("read-only imported callee must be accepted, actual: %v", msgs(errs))
	}
}

func TestPackageFunctionWriteSummary(t *testing.T) {
	errs := pkgRun(t, `export method sink(xs:list<Bytes>, one:Bytes) {
    xs.clear()
}
`, `import pkg from "libs/greet"
let a:list<Bytes> = [bytes.allocate(0)]
pkg.sink(a, a[0])
`)
	expectMsg(t, errs, "cannot pass element borrowed from 'a' alongside 'a' to a function that mutates it")
}

func TestPackageFunctionWriteSummaryReadOnly(t *testing.T) {
	errs := pkgRun(t, `export method show(xs:list<Bytes>, one:Bytes) {
    console.print(length(xs))
}
`, `import pkg from "libs/greet"
let a:list<Bytes> = [bytes.allocate(0)]
pkg.show(a, a[0])
`)
	if len(errs) > 0 {
		t.Fatalf("read-only package callee must be accepted, actual: %v", msgs(errs))
	}
}

// TestCanonicalWriteSummaryKeys reads the exported summary table directly to prove that
// imported functions and class methods are stored under canonical keys rather than local aliases.
func TestCanonicalWriteSummaryKeys(t *testing.T) {
	greet := mustFile(t, pkgFacade, `export method sink(xs:list<Bytes>, one:Bytes) {
    xs.clear()
}
`)
	main := mustFile(t, pkgMain, `import pkg from "libs/greet"
let a:list<Bytes> = [bytes.allocate(0)]
pkg.sink(a, a[0])
`)
	prog := &Program{
		Files:    []*ast.File{greet, main},
		Entry:    pkgMain,
		PkgRefs:  map[string]string{PkgRefKey(pkgMain, "libs/greet"): pkgRoot},
		PkgRoots: map[string]string{pkgFacade: pkgRoot},
	}
	_, facts := RunWithFacts(prog, true)
	if facts == nil {
		t.Fatal("RunWithFacts returned nil facts")
	}
	key := QualKey(pkgRoot, "sink")
	w := facts.Writes[key]
	if len(w) < 2 || !w[0] {
		t.Fatalf("canonical package key %q must carry the write flag, got %v", key, w)
	}
	local := facts.Writes["sink"]
	if len(local) > 0 && local[0] {
		t.Fatalf("write must not be recorded under the bare imported name, got %v", local)
	}
}
