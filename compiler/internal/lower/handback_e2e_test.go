// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// This family of rules governs: the block returned by a user-written function or method, can the
// caller release it.
//
// The releasable condition is written in handsBackFresh in lower.go: what each return of that
// function returns is either freshly created on the spot, or voided out from its own position
// (name handed out, a container position read away, class field emptied per "reading a field
// counts as handing out").
// These five segments cover both ends of the condition: proven ones leave 0 per round, unproven
// ones are kept as-is and do not error.
// Each segment puts the actual run before measuring the heap: heapSlope sets NEF_HEAP, so
// subsequent run() output has an extra `heap …` line.

// TestReturnOfFreshValueIsFreedByCaller: the return value is a block freshly created on the
// spot: a statement nobody catches is destroyed at the end of the sentence.
// Before the fix, 20,000 rounds: returning text 640,136 bytes (32 per round), returning list
// 1,760,144 (88 per round).
func TestReturnOfFreshValueIsFreedByCaller(t *testing.T) {
	const text = `method make():string {
    return "甲" + "乙"
}
for (i:int from 0 until @N@) {
    make();
}
console.print(length(make()))
`
	const list = `method mk():list<int> {
    return [1, 2]
}
for (i:int from 0 until @N@) {
    mk();
}
console.print(length(mk()))
`
	if got, code := run(t, strings.ReplaceAll(text, "@N@", "20")); got != "2\n" || code != 0 {
		t.Fatalf("returning text kind ran broken: got %q code %d", got, code)
	}
	if got, code := run(t, strings.ReplaceAll(list, "@N@", "20")); got != "2\n" || code != 0 {
		t.Fatalf("returning list kind ran broken: got %q code %d", got, code)
	}
	if per := heapSlope(t, text); per > 2 {
		t.Fatalf("callee's freshly created text still leaves %g bytes per round", per)
	}
	if per := heapSlope(t, list); per > 2 {
		t.Fatalf("callee's freshly created list still leaves %g bytes per round", per)
	}
}

// TestReturnOfHandedOverNameIsFreedByCaller: the value returned is one that came out of a
// position being voided - a text argument (the shared block, handed straight back), a local name,
// a list cell taken away, a dict position taken away. Four origins, one segment each; the
// receiving side can read it and release it normally.
//
// A `class` field counts too, but only from that type's own method (`return this.peer`: that read
// empties the field, so the source no longer holds it). Returning `h.peer` where `h` is a borrowed
// parameter is refused by the checker, and a field has no take-out spelling; the three that do
// are the list's remove_at, the dict's take and the tree's json.take.
func TestReturnOfHandedOverNameIsFreedByCaller(t *testing.T) {
	got, code := run(t, `method fromDict(d:dict<string, list<int>>):list<int> {
    return d.take("甲")
}
method fromParam(x:string):string {
    return x
}
method fromLocal():list<int> {
    let a:list<int> = [7, 8]
    return a
}
method fromCell(xs:list<string>):string {
    return xs.remove_at(0)
}
let one:dict<string, list<int>> = {"甲": [1, 2]}
let kept:list<int> = fromDict(one)
console.print(length(kept), kept[0], length(one), one.contains("甲"))
console.print(fromParam("参"))
let second:list<int> = fromLocal()
console.print(length(second), second[1])
let box:list<string> = ["格"]
console.print(fromCell(box))
`)
	want := "2 1 1 true\n参\n2 8\n格\n"
	if got != want || code != 0 {
		t.Fatalf("四种来路交回的值读不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestReturnOfStaticLiteralIsHarmless returns text written statically into the program: the caller catches
// placeholder (size position 0 → no-op), so it cannot be destroyed and no error occurs.
func TestReturnOfStaticLiteralIsHarmless(t *testing.T) {
	const tmpl = `method keep():string {
    return "共"
}
for (i:int from 0 until @N@) {
    let s:string = keep()
    console.print(length(s))
}
`
	if got, code := run(t, strings.ReplaceAll(tmpl, "@N@", "20")); got != strings.Repeat("1\n", 20) || code != 0 {
		t.Fatalf("交回静态字面量那一种读错了：码 %d", code)
	}
	if per := heapSlope(t, tmpl); per > 2 {
		t.Fatalf("交回静态字面量那一种每圈留 %g 字节（那一格本不该有主人）", per)
	}
}

// TestStructFieldReturnStaysUnproven does not hold for a value read from a struct field: a struct is
// a value type and that read does not touch the source (reading the same field twice still finds it), so
// the text's holder remains the original block. This part checks that it was not mistakenly registered:
// twenty consecutive calls each read the same value, and the caller never destroys it early. This part still leaves 16 bytes per round - that is the copy of a value-type argument made at the call site, a separate case in the per-round growth table.
func TestStructFieldReturnStaysUnproven(t *testing.T) {
	const tmpl = `struct P {
    t:string
}
method peek(p:P):string {
    return p.t
}
let q:P = P { t: "甲" + "乙" }
for (i:int from 0 until 20) {
    console.print(length(peek(q)))
}
console.print(length(q.t))
`
	if got, code := run(t, tmpl); got != strings.Repeat("2\n", 21) || code != 0 {
		t.Fatalf("struct 字段那一种该每圈读到 2、最后那一次也读到 2：码 %d", code)
	}
}

// TestStructArgumentCopyIsFreedByCaller: the whole copy of a value-type argument made at the call site is
// registered as a caller-side holder. Two things are checked together - no extra block per round (per-round
// growth table, row 35, pins the same number) and the callee changing only its copy while the caller's `q` stays unchanged (passing a value type hands over a copy).
func TestStructArgumentCopyIsFreedByCaller(t *testing.T) {
	const tmpl = `struct P {
    n:int
}
method bump(p:P):int {
    p.n = p.n + 1
    return p.n
}
let q:P = P { n: 1 }
for (i:int from 0 until @N@) {
    console.print(bump(q), q.n)
}
`
	if got, code := run(t, strings.ReplaceAll(tmpl, "@N@", "20")); got != strings.Repeat("2 1\n", 20) || code != 0 {
		t.Fatalf("副本改了不该动原那一个：码 %d", code)
	}
	if per := heapSlope(t, tmpl); per > 2 {
		t.Fatalf("值类型实参那一块每圈还留 %g 字节", per)
	}
}

// TestRecursiveReturnStaysUnproven treats every cycle as "cannot be proved": when a function calls itself, this version does not accept that slot.
func TestRecursiveReturnStaysUnproven(t *testing.T) {
	const tmpl = `method down(n:int):list<int> {
    if (n > 0) {
        return down(n - 1)
    }
    return [1, 2, 3]
}
for (i:int from 0 until @N@) {
    console.print(length(down(4)))
}
`
	if got, code := run(t, strings.ReplaceAll(tmpl, "@N@", "20")); got != strings.Repeat("3\n", 20) || code != 0 {
		t.Fatalf("递归那一种读错了：码 %d", code)
	}
	if per := heapSlope(t, tmpl); per < 28 {
		t.Fatalf("递归交回的那一种今天按证不出来处理（每圈 %g 字节）", per)
	}
}

// TestTryReturnWithLiteralCatchIsFreedByCaller: a static string literal returned from catch
// must not make handsBackFresh unprovable. Otherwise the caller adds an RC reference that its
// scope-exit teardown never releases, leaking one 64-byte block per round.
func TestTryReturnWithLiteralCatchIsFreedByCaller(t *testing.T) {
	t.Setenv("NEF_LEAK_REPORT", "1")
	out, code := run(t, `
method make_text():string {
    try {
        return "abc" + "def"
    } catch (code, msg, at) {
        return "x"
    }
}
let total:int = 0
for (i:int from 0 until 2) {
    let p:string = make_text()
    total = total + length(p)
}
console.print(total)
`)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d:\n%s", code, out)
	}
	m := parseLeakFields(t, out)
	if m["live_blocks"] != 0 || m["live_bytes"] != 0 {
		t.Fatalf("try-return left heap residue: %v", m)
	}
}
