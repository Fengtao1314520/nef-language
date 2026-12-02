// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import "testing"

// TestTypeAliasRun verifies type aliases on the backend side: programs written with aliases run
// normally and produce results - runtime type tags, runtime type descriptor tables, `new`, enum members, container member
// calls, `as`/`is` all follow the resolved final name.
func TestTypeAliasRun(t *testing.T) {
	got, code := run(t, `type Row2 = Row
type Box2 = Box
type Choice = D
type Names = list<string>
type Scores = dict<string, int>
type Cal = Calendar

struct Row {
    x:int
}

class Box {
    n:int
    method get():int { return n }
}

enum D { a, b }

let r:Row2 = Row2 { x: 3 }
let b:Box2 = new Box2(n: r.x)
let d:Choice = Choice.b
let xs:Names = ["甲"]
xs.add("乙")
let m:Scores = {"甲": 1}
let c:Cal = time.calendar(951782400)
let box:object = Row2 { x: 7 } as object
console.print(r.x, b.get(), d, xs[1], m["甲"], c.year, length(xs))
console.print(box is Row2, box is Row)
`)
	want := "3 3 1 乙 1 2000 2\ntrue true\n"
	if got != want || code != 0 {
		t.Fatalf("program written with aliases went off track:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestTypeAliasHeapSameAsFullName is the empirical test that "an alias is not a new type": the
// same workload, one written with the full name, one with the alias, must have exactly the same
// total bytes cumulatively requested from the heap.
// A mismatch means the alias left a second trace on the backend - an extra block, an extra type
// word, an extra runtime type descriptor table row would all change this number.
func TestTypeAliasHeapSameAsFullName(t *testing.T) {
	full := `struct Row {
    x:int
}

method make():Row {
    let xs:list<string> = ["甲"]
    xs.add("乙")
    return Row { x: length(xs) }
}

let total:int = 0
for (i:int from 0 until 2000) {
    let r:Row = make()
    total = total + r.x
}
console.print(total)
`
	short := `type Row2 = Row
type Names = list<string>

struct Row {
    x:int
}

method make():Row2 {
    let xs:Names = ["甲"]
    xs.add("乙")
    return Row2 { x: length(xs) }
}

let total:int = 0
for (i:int from 0 until 2000) {
    let r:Row2 = make()
    total = total + r.x
}
console.print(total)
`
	wantOut, wantHeap := runHeap(t, full)
	gotOut, gotHeap := runHeap(t, short)
	if gotOut != wantOut {
		t.Fatalf("两份程序印出来的该一样：\n got %q\nwant %q", gotOut, wantOut)
	}
	if gotHeap != wantHeap {
		t.Fatalf("别名不该在堆上留痕迹：全名 %d 字节，别名 %d 字节", wantHeap, gotHeap)
	}
}
