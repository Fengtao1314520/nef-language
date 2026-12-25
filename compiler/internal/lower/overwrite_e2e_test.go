// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// TestOverwrittenNameFreesTheOldBlock: verifies "overwriting a name dismantles the old value it
// replaced" (the container position rule applied to the name side).
//
// What is measured is how many more bytes each additional round needs (the reason for not using
// absolute values is explained at heapSlope). All four lines should be 0; pre-fix measurements on
// the same machine: struct 48 per round, class 16, list 88 (20,000 rounds: 960,160/320,152/
// 1,760,232 respectively); the dict one was not measured separately, follows the same rule as list.
func TestOverwrittenNameFreesTheOldBlock(t *testing.T) {
	cases := []struct {
		name string
		tmpl string
	}{
		{"struct name overwritten", `struct Row {
    a:int
    b:float
}
let r:Row = Row { a: 0, b: 0.0 }
for (i:int from 0 until @N@) {
    r = Row { a: i, b: 1.5 }
}
console.print(r.a)
`},
		{"class name overwritten", `class C {
    n:int
}
let c:C = new C()
for (i:int from 0 until @N@) {
    c = new C()
}
console.print(c.n)
`},
		{"list name overwritten", `let xs:list<int> = []
for (i:int from 0 until @N@) {
    xs = [1, 2]
}
console.print(length(xs))
`},
		{"dict name overwritten", `let d:dict<string, int> = {}
for (i:int from 0 until @N@) {
    d = {"甲": i}
}
console.print(d["甲"])
`},
	}
	for _, tc := range cases {
		const few, many = 200, 5000
		a := heapAt(t, strings.ReplaceAll(tc.tmpl, "@N@", "200"))
		b := heapAt(t, strings.ReplaceAll(tc.tmpl, "@N@", "5000"))
		if slope := float64(b-a) / float64(many-few); slope >= 4 {
			t.Errorf("%s: each round still leaves %g bytes, the replaced copy was not dismantled when overwriting (20,000 rounds measured 48-88)", tc.name, slope)
		}
	}
}

// TestStaticLiteralNameIsAHolder: verifies: a name whose initial value is a text segment hardcoded
// in the program (`let s:string = "a"`) also counts as a holder. What can be dismantled is the
// replaced copy; the first replacement is exactly that literal - its placeholder header is all
// zeros, `@free` can recognize it is not on the heap, releasing it is a no-op, so registering it
// will not mistakenly dismantle memory held by others.
//
// Three segments each check one thing: the read value is still the latest copy; overwriting only
// happening in the `if` path does not error either (the compiler cannot statically determine which
// copy is in that position at this moment); assigning new text each round no longer leaves blocks
// (previously 32 per round, 20,000 rounds 640,136).
// The two heap-measuring steps are placed after the actual run: heapAt sets NEF_HEAP, subsequent
// run() output will have an extra `heap ...` line.
func TestStaticLiteralNameIsAHolder(t *testing.T) {
	const tmpl = `let s:string = "甲"
for (i:int from 0 until @N@) {
    s = "丙" + "丁"
}
console.print(length(s))
`
	got, code := run(t, strings.ReplaceAll(tmpl, "@N@", "20"))
	if got != "2\n" || code != 0 {
		t.Fatalf("length after overwriting is wrong:\n got %q code %d\nwant \"2\\n\" (length counts code points)", got, code)
	}
	// That literal cannot be dismantled, the block on the heap must be released at the end of the
	// round: both paths run over a thousand rounds each in the same code, values must be correct
	// and must not error
	kept, keptCode := run(t, `
for (i:int from 0 until 2000) {
    let s:string = "甲"
    if (i > 900) {
        s = "丙" + "丁"
    }
    console.print(length(s))
}
`)
	want := strings.Repeat("1\n", 901) + strings.Repeat("2\n", 1099)
	if kept != want || keptCode != 0 {
		t.Fatalf("条件里覆盖、圈尾再还一次，这一段跑坏了：码 %d，got 行数 %d 长度 %d，want 行数 %d 长度 %d",
			keptCode, strings.Count(kept, "\n"), len(kept), strings.Count(want, "\n"), len(want))
	}
	a := heapAt(t, strings.ReplaceAll(tmpl, "@N@", "200"))
	b := heapAt(t, strings.ReplaceAll(tmpl, "@N@", "5000"))
	if per := float64(b-a) / float64(5000-200); per > 2 {
		t.Fatalf("每圈还留 %g 字节：这个名字没登记成持有者", per)
	}
}

// TestOverwriteKeepsCopiesAndBorrows pins the boundary of "destroy only this name's own block":
// a copied-out value, a value in a container, a read-only borrow, and a shared value must not be destroyed along with it.
func TestOverwriteKeepsCopiesAndBorrows(t *testing.T) {
	got, code := run(t, `struct Inner {
    n:int
}

struct Row {
    v:Inner
    tag:int
}

class Box {
    n:int
    method get():int { return n }
}

let a:Row = Row { v: Inner { n: 1 }, tag: 2 }
let b:Row = a
a = Row { v: Inner { n: 9 }, tag: 3 }
console.print(a.v.n, a.tag, b.v.n, b.tag)

let words:list<string> = ["甲", "乙"]
for (w:string in words) {
    w = "丙"
}
console.print(words[0], words[1], length(words))

let self:Row = Row { v: Inner { n: 4 }, tag: 0 }
self = self
console.print(self.v.n)

let one:Box = new Box()
one.n = 7
let two:Box = new Box()
two.n = 8
console.print(one.get(), two.get())
one = take two
console.print(one.get())
`)
	want := "9 3 1 2\n甲 乙 2\n4\n7 8\n8\n"
	if got != want || code != 0 {
		t.Fatalf("覆盖的时候拆错了地方：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestOverwriteInMethodParameter checks overwriting a parameter name inside a method: what gets
// destroyed is the original value in this frame's slot; the caller's value is unaffected (a parameter is handed in, but the struct side hands in a copy).
func TestOverwriteInMethodParameter(t *testing.T) {
	got, code := run(t, `struct Row {
    a:int
}

method mk(n:int):Row {
    return Row { a: n }
}

method bump(r:Row):Row {
    r = mk(r.a + 1)
    return r
}

let one:Row = mk(5)
let two:Row = bump(one)
console.print(one.a, two.a)
let three:Row = bump(bump(two))
console.print(three.a)
`)
	want := "5 6\n8\n"
	if got != want || code != 0 {
		t.Fatalf("参数那一格覆盖不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestSharedOverwrite checks the `shared` side: it takes no part in destruction registration,
// so overwriting it destroys nothing and a value held in another file stays valid.
func TestSharedOverwrite(t *testing.T) {
	got, code := run(t, `export shared log:list<string> = []

method push(s:string) {
    log = [s]
}

push("甲")
push("乙")
console.print(length(log), log[0])
`)
	want := "1 乙\n"
	if got != want || code != 0 {
		t.Fatalf("shared 那一个名字的覆盖不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestDictOverwriteStringKeyNoLeak verifies that overwriting an existing dict<string, T>
// entry using a local string variable key releases the extra retained key reference.
func TestDictOverwriteStringKeyNoLeak(t *testing.T) {
	const tmpl = `let d:dict<string, int> = {}
for (i:int from 0 until @N@) {
    let raw:string = "key:val"
    let key:string = raw.slice(0, 3)
    d[key] = i
}
console.print(d["key"])
`
	const few, many = 100, 1000
	a := heapAt(t, strings.ReplaceAll(tmpl, "@N@", "100"))
	b := heapAt(t, strings.ReplaceAll(tmpl, "@N@", "1000"))
	if slope := float64(b-a) / float64(many-few); slope >= 4 {
		t.Fatalf("dict overwrite with local string key leaked %g bytes/iter", slope)
	}
}

// TestUnboxMovedObjectNoLeak verifies that unboxing a moved object handle transfers ownership
// to the destination variable so the unboxed instance is freed at scope exit.
func TestUnboxMovedObjectNoLeak(t *testing.T) {
	const tmpl = `class Box {
    v:int
}
for (i:int from 0 until @N@) {
    let xs:list<object> = [new Box(v: i) as object]
    let own:object = xs.remove_at(0)
    let back:Box = (take own) as Box
    let _:int = back.v
}
console.print("ok")
`
	const few, many = 100, 1000
	a := heapAt(t, strings.ReplaceAll(tmpl, "@N@", "100"))
	b := heapAt(t, strings.ReplaceAll(tmpl, "@N@", "1000"))
	if slope := float64(b-a) / float64(many-few); slope >= 4 {
		t.Fatalf("unboxing moved object leaked %g bytes/iter", slope)
	}
}
