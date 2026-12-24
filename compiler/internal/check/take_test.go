// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import (
	"testing"

	"neflang.org/nf/internal/ast"
)

func TestTakeContextualKeyword(t *testing.T) {
	expectOK(t, `
let take:int = 1
take = take + 1
console.print(take)
`)
}

func TestTake1AAllTypesInvalidated(t *testing.T) {
	// Rule 1A: named variable passed to a `take` parameter must write `take x` and becomes invalid afterwards,
	// regardless of whether the type is int, string, struct, class, container, Bytes, or handle.
	expectErr(t, `
class Job { n:int }
method consume(take j:Job) { console.print(j.n) }
let x:Job = new Job(n: 1)
consume(take x)
console.print(x.n)
`, "x has already been handed out, this name cannot be written again")

	// Missing `take` at call site.
	expectErr(t, `
class Job { n:int }
method consume(take j:Job) { console.print(j.n) }
let x:Job = new Job(n: 1)
consume(x)
`, "argument 'x' is passed to a 'take' parameter; write 'take x' to transfer ownership")

	// Extra `take` on borrowed parameter.
	expectErr(t, `
class Job { n:int }
method peek(j:Job) { console.print(j.n) }
let x:Job = new Job(n: 1)
peek(take x)
`, "parameter does not take ownership; remove 'take'")

	// 1A on int via list.add.
	expectErr(t, `
let nums:list<int> = []
let n:int = 10
nums.add(take n)
console.print(n)
`, "n has already been handed out, this name cannot be written again")

	// Missing `take` for named int passed to list.add.
	expectErr(t, `
let nums:list<int> = []
let n:int = 10
nums.add(n)
`, "argument 'n' is passed to a 'take' parameter; write 'take n' to transfer ownership")

	// 1A on string via list.add.
	expectErr(t, `
let names:list<string> = []
let s:string = "hi"
names.add(take s)
console.print(s)
`, "s has already been handed out, this name cannot be written again")

	// 1A on struct via user `take` parameter.
	expectErr(t, `
struct Pt { x:int }
method eat(take p:Pt) { console.print(p.x) }
let a:Pt = Pt { x: 1 }
eat(take a)
console.print(a.x)
`, "a has already been handed out, this name cannot be written again")

	// Literals and temporaries do not require `take`.
	expectOK(t, `
class Job { n:int }
let nums:list<int> = []
let names:list<string> = []
let jobs:list<Job> = []
nums.add(10)
names.add("hi")
jobs.add(new Job(n: 1))
`)
}

func TestTake2AAnd3A(t *testing.T) {
	// 2A: constructor field save requires `take` for exclusive values.
	expectOK(t, `
class Job { n:int }
class Holder {
    job:Job
    count:int
}
let j:Job = new Job(n: 1)
let h:Holder = new Holder(job: take j, count: 3)
console.print(h.count)
`)
	expectErr(t, `
class Job { n:int }
class Holder { job:Job }
let j:Job = new Job(n: 1)
let h:Holder = new Holder(job: j)
`, "variable 'j' holds an exclusive value; write 'take j' to transfer ownership")

	// 3A: exclusive let binding and field extraction require `take`.
	expectOK(t, `
class Job { n:int }
class Holder {
    child:Job
    count:int
}
let a:Job = new Job(n: 1)
let b:Job = take a
let o:Holder = new Holder(child: take b, count: 5)
let n:int = o.count
o.count = n + 1
let c:Job = take o.child
console.print(c.n, o.count)
`)
	expectErr(t, `
class Job { n:int }
let a:Job = new Job(n: 1)
let b:Job = a
console.print(b.n)
`, "variable 'a' holds an exclusive value; write 'take a' to transfer ownership")

	expectErr(t, `
class Job { n:int }
class Holder { child:Job }
let o:Holder = new Holder(child: new Job(n: 1))
let y:Job = o.child
console.print(y.n)
`, "field 'o.child' holds an exclusive value; write 'take o.child' to transfer ownership")

	// Multi-level field path `take o.a.b`.
	expectOK(t, `
class Leaf { v:int }
class Mid { b:Leaf }
class Root { a:Mid }
let o:Root = new Root(a: new Mid(b: new Leaf(v: 9)))
let x:Leaf = take o.a.b
console.print(x.v)
`)

	// Local variable `return x` exempt from `take`, while field return requires `take o.child`.
	expectOK(t, `
class Job { n:int }
class Holder { child:Job }
method make():Job {
    let x:Job = new Job(n: 1)
    return x
}
method pull(take o:Holder):Job {
    return take o.child
}
`)
	expectErr(t, `
class Job { n:int }
class Holder { child:Job }
method pull(take o:Holder):Job {
    return o.child
}
`, "field 'o.child' holds an exclusive value; write 'take o.child' to transfer ownership")

	// Named argument combined with `take`: `f(job: take j)`.
	expectOK(t, `
class Job { n:int }
method enqueue(take job:Job) { console.print(job.n) }
let j:Job = new Job(n: 2)
enqueue(job: take j)
`)
}

func TestTakeB1Overlap(t *testing.T) {
	// f(x, take x)
	expectErr(t, `
class Job { n:int }
method f(a:Job, take b:Job) { console.print(a.n, b.n) }
let x:Job = new Job(n: 1)
f(x, take x)
`, "cannot borrow and 'take' overlapping paths on 'x' in the same call")

	// f(x.a, take x)
	expectErr(t, `
class Leaf { v:int }
class Node { a:Leaf }
method f(l:Leaf, take n:Node) { console.print(l.v) }
let x:Node = new Node(a: new Leaf(v: 1))
f(x.a, take x)
`, "cannot borrow and 'take' overlapping paths on 'x' in the same call")

	// f(take x, x.a)
	expectErr(t, `
class Leaf { v:int }
class Node { a:Leaf }
method f(take n:Node, l:Leaf) { console.print(l.v) }
let x:Node = new Node(a: new Leaf(v: 1))
f(take x, x.a)
`, "cannot borrow and 'take' overlapping paths on 'x' in the same call")

	// q.push(take q)
	expectErr(t, `
class Queue {
    n:int
    method push(take other:Queue) { console.print(this.n, other.n) }
}
let q:Queue = new Queue(n: 1)
q.push(take q)
`, "cannot borrow and 'take' overlapping paths on 'q' in the same call")

	// Disjoint sibling fields o.a and take o.b are allowed.
	expectOK(t, `
class Leaf { v:int }
class PairNode { a:Leaf; b:Leaf }
method f(x:Leaf, take y:Leaf) { console.print(x.v, y.v) }
let o:PairNode = new PairNode(a: new Leaf(v: 1), b: new Leaf(v: 2))
f(o.a, take o.b)
`)
}

func TestTakeB5SignaturesAndGenerics(t *testing.T) {
	// Interface method `take` mismatch rejected.
	expectErr(t, `
class Job { n:int }
interface Sink {
    method put(take x:Job)
}
class BadSink base Sink {
    method put(x:Job) { console.print(x.n) }
}
`, "method 'BadSink.put' parameter 1 'take' modifier does not match interface 'Sink'")

	// Matching interface method accepted.
	expectOK(t, `
class Job { n:int }
interface Sink {
    method put(take x:Job)
}
class GoodSink base Sink {
    method put(take x:Job) { console.print(x.n) }
}
let s:GoodSink = new GoodSink()
let j:Job = new Job(n: 1)
s.put(take j)
`)

	// Function value `take` mismatch rejected.
	expectErr(t, `
class Job { n:int }
method borrowFn(x:Job):int { return x.n }
let cb:fn(take Job):int = borrowFn
`, "expected fn(take Job):int, got fn(Job):int; signatures and parameter passing must match")

	expectErr(t, `
class Job { n:int }
method takeFn(take x:Job):int { return x.n }
let cb:fn(Job):int = takeFn
`, "expected fn(Job):int, got fn(take Job):int; signatures and parameter passing must match")

	// Matching `fn(take Job):int` accepted and enforces `take` at call site.
	expectOK(t, `
class Job { n:int }
method takeFn(take x:Job):int { return x.n }
let cb:fn(take Job):int = takeFn
let j:Job = new Job(n: 4)
console.print(cb(take j))
`)
	expectErr(t, `
class Job { n:int }
method takeFn(take x:Job):int { return x.n }
let cb:fn(take Job):int = takeFn
let j:Job = new Job(n: 4)
console.print(cb(j))
`, "argument 'j' is passed to a 'take' parameter; write 'take j' to transfer ownership")

	// Generic parameter `take item:T` works for both exclusive and value types.
	expectOK(t, `
class Job { n:int }
class Box<T> {
    item:T
    method put(take v:T) {
        this.item = take v
    }
}
let bj:Box<Job> = new Box<Job>()
let j:Job = new Job(n: 7)
bj.put(take j)
let bi:Box<int> = new Box<int>()
let n:int = 5
bi.put(take n)
`)
}

func TestTakeControlFlowAndRecovery(t *testing.T) {
	// Moved in `if` branch -> invalid after `if`.
	expectErr(t, `
class Job { n:int }
method consume(take j:Job) { console.print(j.n) }
let x:Job = new Job(n: 1)
let cond:boolean = true
if (cond) {
    consume(take x)
}
console.print(x.n)
`, "x has already been handed out, this name cannot be written again")

	// Moved in `while` loop -> invalid on next iteration.
	expectErr(t, `
class Job { n:int }
method consume(take j:Job) { console.print(j.n) }
let x:Job = new Job(n: 1)
let cond:boolean = true
while (cond) {
    consume(take x)
}
`, "x has already been handed out, this name cannot be written again")

	// Moved in `try` -> invalid in `finally`.
	expectErr(t, `
class Job { n:int }
method consume(take j:Job) { console.print(j.n) }
let x:Job = new Job(n: 1)
try {
    consume(take x)
} finally {
    console.print(x.n)
}
`, "x has already been handed out, this name cannot be written again")

	// Reassignment restores validity.
	expectOK(t, `
class Job { n:int }
method consume(take j:Job) { console.print(j.n) }
let x:Job = new Job(n: 1)
consume(take x)
x = new Job(n: 2)
console.print(x.n)
`)

	// Take back from another variable restores validity.
	expectOK(t, `
class Job { n:int }
let a:Job = new Job(n: 1)
let b:Job = take a
a = take b
console.print(a.n)
`)
}

func TestParamBorrowExcludesTakeParams(t *testing.T) {
	src := `
class Job { n:int }
method mixed(xs:list<int>, take j:Job):int {
    j.n = j.n + 1
    return length(xs) + j.n
}
let nums:list<int> = [1, 2]
let job:Job = new Job(n: 3)
console.print(mixed(nums, take job))
`
	prog := &Program{Files: []*ast.File{mustFile(t, "t.nf", src)}, Entry: "t.nf"}
	errs, facts := RunWithFacts(prog, true)
	if len(errs) > 0 {
		t.Fatalf("unexpected check errors: %v", msgs(errs))
	}
	fn := facts.Funcs["mixed"]
	if facts.IsParamBorrow(fn.Params[1]) {
		t.Fatal("take parameter must not register in ParamBorrow")
	}
	if !facts.IsTakeParam(fn.Params[1]) {
		t.Fatal("expected IsTakeParam to be true for take parameter")
	}
}
