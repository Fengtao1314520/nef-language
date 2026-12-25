// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// cellfree_e2e_test.go covers several scenarios that guarantee "not destroying the wrong holder"
// after the "container position overwrite" implementation.
//
// Overwriting a container position destroys the old value that was swapped out, so three things
// must hold:
//   - reading a position does not take the value; that position still holds the original after,
//     and only overwriting it counts as "swapping out";
//   - overwriting while iterating this list hits 10033 (the borrow is the old block), and does not
//     walk a full round holding already-released memory;
//   - overwriting a class field still does not destroy - reading a field still counts as handing
//     out, and that block may be held by another holder.
package lower_test

import (
	"strings"
	"testing"
)

// TestTakeThenOverwrite: first copy out the one in that position (reading a position does not
// take it; to keep it, take a copy yourself), then overwrite it: the overwrite destroys the old
// value that was swapped out, the copy in hand is unaffected; and when the list is later torn
// down, it must not destroy a second time.
func TestTakeThenOverwrite(t *testing.T) {
	got, code := run(t, `
let xs:list<string> = ["甲", "乙"]
let a:string = xs[0] + ""
xs[0] = "丙丙".slice(0, 2)
console.print(a, xs[0], length(xs))
`)
	if got != "甲 丙丙 2\n" || code != 0 {
		t.Fatalf("overwriting a position does not touch the copy in hand: got %q code %d", got, code)
	}
}

// TestOverwriteWhileIterating: iteration hands out a read-only borrow, borrowing the old block in
// that position; overwriting it must make this round hit 10033, rather than continuing to walk
// with an already-destroyed object.
func TestOverwriteWhileIterating(t *testing.T) {
	got, code := run(t, `
let xs:list<string> = ["甲", "乙"]
for (s:string in xs) {
    xs[0] = "丙".slice(0, 1)
}
console.print("走完")
`)
	if code == 0 {
		t.Fatalf("overwriting that position while iterating the list should be caught, but it ran to completion: %q", got)
	}
	if code != 1 || got != "error (10033): collection modified during iteration (at t.nf:4:7)\n" {
		t.Fatalf("overwriting during iteration should be the 10033 message, got %q code %d", got, code)
	}
}

// TestDictValueCycleStress: mixes "add, overwrite, read, remove" in one round and runs 8000
// rounds: the numbers must be right, no crash, and nothing still alive must be destroyed
// (destroying the wrong object would make this round read 0 or throw an empty handle).
func TestDictValueCycleStress(t *testing.T) {
	got, code := run(t, `
class Row {
    n:int
    kids:list<int>
}
let d:dict<string, Row> = {}
let first:string = "头".slice(0, 1)
d.set(take first, new Row(n: 1, kids: [1, 2]))
let total:int = 0
for (i:int from 0 until 8000) {
    let k:string = "头".slice(0, 1)
    d.set(take k, new Row(n: i, kids: [i]))       // hit: the key not handed in is dismantled on the spot, and so is the old value
    total = total + d["头"].n + length(d["头"].kids)   // read the same slot twice; the second read still finds the value
    let k2:string = "头".slice(0, 1)
    d.set(take k2, new Row(n: 1, kids: [1, 2, 3]))
    total = total + length(d["头"].kids)
    let k3:string = "尾".slice(0, 1)
    d.set(take k3, new Row(n: 3, kids: []))
    d.remove("尾")
}
console.print(total, length(d), d["头"].n)
`)
	// Hand-computed numbers for this round: after the first add, that position is Row(n=i, kids
	// one position) → add i+1; the second add swaps to kids three positions → add 3. Each round
	// i+4, 8000 rounds = 8000×7999/2 + 32000 = **32,028,000**.
	// The table ends with 1 entry (one tail element is removed right after being added), and the head slot
	// is the n=1 added by k2.
	if got != "32028000 1 1\n" || code != 0 {
		t.Fatalf("mixed 8000 rounds did not run correctly: got %q code %d", got, code)
	}
}

// TestTakeIntoBorrow hands a value read out of a container to a read-only-borrow standard-library
// "two reads give the same value and the slot is not a null handle".
func TestTakeIntoBorrow(t *testing.T) {
	got, code := run(t, `
let xs:list<string> = ["甲乙丙".slice(0, 3)]
console.print(length(xs[0]), xs[0] == null)
`)
	if got != "3 false\n" || code != 0 {
		t.Fatalf("读出来交给标准库那一路不对：得到 %q 码 %d", got, code)
	}
}

// TestTakeBorrowTwice reads one slot twice: reading a slot does not take it, so the second read still finds that value.
// If the second read saw a null handle here, the borrowed value would have been destroyed as an intermediate to be released.
func TestTakeBorrowTwice(t *testing.T) {
	got, code := run(t, `
let xs:list<string> = ["甲"]
console.print(xs[0])
console.print(xs[0] == null)
let d:dict<string, int> = {"k": 1}
console.print(d["k"] + 1, d.contains("k"))
`)
	want := "甲\nfalse\n2 true\n"
	if got != want || code != 0 {
		t.Fatalf("读两遍不空：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestTakeToNameThenBorrow mixes three paths: taking a value out and handing it to a named variable
// (released by the declaring slot), reading a slot to hand to a read-only-borrow user function,
// and writing a field slot (a handover, after which the source name is invalid).
// 3,000 rounds with correct numbers and no crash show these three rule sets do not interfere.
func TestTakeToNameThenBorrow(t *testing.T) {
	got, code := run(t, `
class Node {
    n:int
}
class Hold {
    item:Node
}
method peek(nd:Node):int {
    return nd.n
}
let total:int = 0
for (i:int from 0 until 3000) {
    let ns:list<Node> = [new Node(n: i), new Node(n: i + 1)]
    let a:Node = ns.remove_at(0)
    let h:Hold = new Hold(item: take a)
    total = total + peek(ns[0]) + h.item.n
}
console.print(total)
`)
	if code != 0 {
		t.Fatalf("混合三千圈退出码 %d（要 0）：\n%s", code, got)
	}
	// Per round (i+1) + i = 2i+1; over 3,000 rounds = 2×4,498,500 + 3,000 = 9,000,000
	if got != "9000000\n" {
		t.Fatalf("混合三千圈的总数不对：得到 %q", got)
	}
}

// TestHandBackRegistersReceiver covers the release rule on the return side: the callee returns a
// value taken from a container, and outside the callee the handed-in block is held only by the
// catching slot, which registers as holder and releases it at end of body. 3,000 rounds mix two paths
// (taken-away and freshly created); an early release would read a destroyed block and the total would be wrong.
// The old "callee returns the argument unchanged" line is no longer possible: arguments are read-only
// borrows, so `return that parameter` is refused at check time; this uses a value taken from a container slot instead.
func TestHandBackRegistersReceiver(t *testing.T) {
	got, code := run(t, `
class Note {
    n:int
}
method back(cs:list<Note>):Note {
    return cs.remove_at(0)
}
method peek(cs:list<Note>):int {
    return length(cs)
}
let total:int = 0
for (i:int from 0 until 3000) {
    let cs:list<Note> = [new Note(n: i), new Note(n: 7)]
    let got:Note = back(cs)
    total = total + got.n + peek(cs)
}
console.print(total)
`)
	if code != 0 {
		t.Fatalf("转手回来三千圈退出码 %d（要 0）：\n%s", code, got)
	}
	// Per round i + 1 (one element remains in the container after taking one): 4,498,500 + 3,000
	if got != "4501500\n" {
		t.Fatalf("转手回来三千圈的总数不对：得到 %q", got)
	}
}

// TestHandBackTwoPathsNotRegistered covers the conservative side: a function has two value-returning
// returns, only one handing over a block from a container and the other creating one on the spot,
// the general rule "a returned value belongs to the caller"; releasing one extra would be a wrong destruction.
func TestHandBackTwoPathsNotRegistered(t *testing.T) {
	got, code := run(t, `
class Note {
    n:int
}
method pick(cs:list<Note>, fresh:boolean):Note {
    if (fresh) {
        return new Note(n: 7)
    }
    return cs.remove_at(0)
}
let total:int = 0
for (i:int from 0 until 300) {
    let cs:list<Note> = [new Note(n: i)]
    let got:Note = pick(cs, i == 0)
    total = total + got.n
}
console.print(total)
`)
	if code != 0 {
		t.Fatalf("两条 return 路三百圈退出码 %d（要 0）：\n%s", code, got)
	}
	// The first round takes the fresh branch and gets 7; the other 299 rounds get i
	if got != "44857\n" {
		t.Fatalf("两条 return 路的总数不对：得到 %q", got)
	}
}

// TestHandBackPremiseHeldByFrontEnd checks that the front end keeps this family's premise: arguments
// are read-only borrows, so a callee can neither `return` a parameter to its caller nor hand it into
// a container slot or a field slot - "brought back" and "another holder" cannot happen together.
func TestHandBackPremiseHeldByFrontEnd(t *testing.T) {
	if err := compileErr(`
class Note {
    n:int
}
method stash(n:Note):Note {
    return n
}
console.print(1)
`); err == nil || !strings.Contains(err.Error(), "parameter n is a read-only borrow and cannot be handed out") {
		t.Fatalf("把只读借用的参数 return 出去该被拦: err=%v", err)
	}
	if err := compileErr(`
class Note {
    n:int
}
method stash(cs:list<Note>, n:Note) {
    cs.add(take n)
}
console.print(1)
`); err == nil || !strings.Contains(err.Error(), "parameter n is a read-only borrow and cannot be passed to a parameter that takes ownership") {
		t.Fatalf("把只读借用的参数交进容器那一个位置该被拦: err=%v", err)
	}
}
