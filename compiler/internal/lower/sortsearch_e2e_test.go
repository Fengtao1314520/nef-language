// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"fmt"
	"strings"
	"testing"
)

// sortsearch_e2e_test.go covers sorting and searching related members:
// list.sort, list.index_of, string.index_of, string.starts_with, string.ends_with, dict.keys and
// dict.values, plus math.square_root. The scope (which types can be sorted, what keys and values
// return) is verified by internal/check's member_range_test.go; this file only checks actual run
// results.

// TestListSortByKind: one pass for each of the five comparable types, plus a list of 20 elements
// in reverse order: merge sort runs multiple rounds, ending only when the width exceeds n; reverse
// input is the most costly for it.
func TestListSortByKind(t *testing.T) {
	got, code := run(t, `
let xs:list<int> = [5, 3, 9, 1, 7]
xs.sort()
console.print(xs)
let ws:list<string> = ["梨", "苹果", "桃", "苹果"]
ws.sort()
console.print(ws)
let fl:list<float> = [2.5, -1.25, 0.5, 2.5]
fl.sort()
console.print(fl)
let bs:list<byte> = [200 as byte, 3 as byte, 100 as byte]
bs.sort()
console.print(bs)
let us:list<unicode> = "丙甲乙".to_list()
us.sort()
console.print(us)
let many:list<int> = []
for (i:int from 0 until 20) {
    many.add(19 - i)
}
many.sort()
let back:list<int> = []
for (i:int from 0 until 20) {
    let v:int = i
    back.add(take v)
}
back.sort()
console.print(many[0], many[19], back[0], back[19])
let one:list<int> = [7]
one.sort()
console.print(one, length(one))
let none:list<int> = []
none.sort()
console.print(none)
`)
	// Text is sorted by UTF-8 bytes: one character starts with E8, larger than others starting with E6
	// A1 or E6 A8; the code-point column agrees: 0x4E19 < 0x4E59 < 0x7532.
	want := "[1, 3, 5, 7, 9]\n" +
		"[\"桃\", \"梨\", \"苹果\", \"苹果\"]\n" +
		"[-1.25, 0.5, 2.5, 2.5]\n" +
		"[3, 100, 200]\n" +
		"[丙, 乙, 甲]\n" +
		"0 19 0 19\n" +
		"[7] 1\n" +
		"[]\n"
	if got != want || code != 0 {
		t.Fatalf("the five sorts are wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestListSortNonDecreasing: after sorting, each position is not greater than the one after it;
// this is the core invariant of sorting.
// The input contains "duplicate values and negative numbers"; both easily trigger merge boundary
// errors.
func TestListSortNonDecreasing(t *testing.T) {
	got, code := run(t, `
let xs:list<int> = [3, -1, 3, 0, -7, 12, -1, 0]
xs.sort()
let bad:int = 0
for (i:int from 1 until length(xs)) {
    if (xs[i] < xs[i - 1]) {
        bad = bad + 1
    }
}
console.print(bad, length(xs))
`)
	if got != "0 8\n" || code != 0 {
		t.Fatalf("排完还有逆序: got %q 码 %d", got, code)
	}
}

// TestListSortBumpsVersion: sorting is an in-place change, and a loop walking the container raises 10033 on its next round.
func TestListSortBumpsVersion(t *testing.T) {
	got, code := run(t, `
let xs:list<int> = [3, 1, 2]
for (v:int in xs) {
    xs.sort()
    console.print(v)
}
console.print("跑完了")
`)
	if code != 1 || !strings.Contains(got, "10033") || strings.Contains(got, "跑完了") {
		t.Fatalf("遍历途中排序该撞 10033 号：%q 码 %d", got, code)
	}
}

// TestIndexRuns checks searching: integers compare as 64 bits and text by content (same rule as remove), and a miss returns -1 in both cases.
func TestIndexRuns(t *testing.T) {
	got, code := run(t, `
let xs:list<int> = [4, 8, 15, 16, 23, 42]
console.print(xs.index_of(16), xs.index_of(99))
let ws:list<string> = ["甲", "乙", "丙"]
console.print(ws.index_of("丙"), ws.index_of("丁"))
let s:string = "第一段/第二段"
console.print(s.index_of("/"), s.index_of("没有"), s.index_of(""))
console.print(s.index_of("第二"), s.index_of("段"))
`)
	// Counts are code points, not bytes: the second segment starts at the fourth code point; the first match for "segment" is at position two.
	want := "3 -1\n2 -1\n3 -1 0\n4 2\n"
	if got != want || code != 0 {
		t.Fatalf("找位置不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestStringEdges checks prefix and suffix tests: a match is true, a mismatch false, and empty text matches at both ends.
func TestStringEdges(t *testing.T) {
	got, code := run(t, `
let s:string = "第一段/第二段"
console.print(s.starts_with("第一"), s.starts_with("第二段"), s.starts_with("第一第一段"))
console.print(s.ends_with("段"), s.ends_with("二段"), s.ends_with("第一"))
console.print(s.starts_with(""), s.ends_with(""))
let e:string = ""
console.print(e.starts_with(""), e.ends_with("甲"), e.starts_with("甲"))
console.print(s.starts_with(s), s.ends_with(s))
`)
	want := "true false false\ntrue true false\ntrue true\ntrue false false\ntrue true\n"
	if got != want || code != 0 {
		t.Fatalf("两头判断不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestDictKeysAndValues checks that keys and values each return a list. Order is not guaranteed, so both are sorted before comparison;
// keys returns copies, so sorting it does not affect the dict.
func TestDictKeysAndValues(t *testing.T) {
	got, code := run(t, `
let d:dict<string, int> = {"b": 2, "a": 1, "c": 3}
let ks:list<string> = d.keys()
let vs:list<int> = d.values()
ks.sort()
vs.sort()
console.print(ks, vs)
console.print(length(d), d["a"], d["c"])
let back:list<int> = []
for (k:string in d.keys()) {
    back.add(d[k])
}
back.sort()
console.print(back)
let e:dict<int, string> = {7: "甲", 8: "乙"}
let ek:list<int> = e.keys()
let ev:list<string> = e.values()
ek.sort()
ev.sort()
console.print(ek, ev)
let empty:dict<string, int> = {}
console.print(length(empty.keys()), length(empty.values()))
`)
	// For values: one starts with E4 and another with E7, so byte order puts the E4 value first.
	want := "[\"a\", \"b\", \"c\"] [1, 2, 3]\n" +
		"3 1 3\n" +
		"[1, 2, 3]\n" +
		"[7, 8] [\"乙\", \"甲\"]\n" +
		"0 0\n"
	if got != want || code != 0 {
		t.Fatalf("键与值不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestListIndexOnMovedSlot checks that after a slot is taken out, the old value can no longer be found in this list (it returns -1),
// while later elements shift up. Reading a slot does not take the value, so this only applies together with `remove_at`.
func TestListIndexOnMovedSlot(t *testing.T) {
	got, code := run(t, `
let ws:list<string> = ["甲", "乙", "丙"]
let first:string = ws.remove_at(0)
console.print(ws.index_of("甲"), ws.index_of("乙"), first, length(ws))
`)
	want := "-1 0 甲 2\n"
	if got != want || code != 0 {
		t.Fatalf("读走一格之后找不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestMathSquareRoot checks square root: positive values follow IEEE, zero stays zero, and a negative value returns NaN (no raise).
func TestMathSquareRoot(t *testing.T) {
	got, code := run(t, `
console.print(math.square_root(9.0), math.square_root(2.0))
console.print(math.square_root(0.0), math.square_root(0.0 - 1.0))
console.print(math.square_root(math.square_root(16.0)))
let side:float = math.square_root(25.0)
console.print(side, math.square_root(side * side))
`)
	want := "3.0 1.4142135623730951\n0.0 NaN\n2.0\n5.0 5.0\n"
	if got != want || code != 0 {
		t.Fatalf("开方不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestKeysValuesOfBigDict checks that forty keys necessarily trigger a rehash and move; taking keys again afterwards
// exposes cursor bugs here. Keys are sorted by UTF-8 bytes, so the first is "key0" and the last is "key9".
func TestKeysValuesOfBigDict(t *testing.T) {
	var src strings.Builder
	src.WriteString("let d:dict<string, int> = {}\n")
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&src, "d.set(\"键%d\", %d)\n", i, i)
	}
	src.WriteString(`
let ks:list<string> = d.keys()
let vs:list<int> = d.values()
ks.sort()
vs.sort()
let sum:int = 0
for (v:int in vs) {
    sum = sum + v
}
console.print(length(ks), length(vs), sum)
console.print(ks[0], ks[39])
`)
	got, code := run(t, src.String())
	want := "40 40 780\n键0 键9\n" // 0+1+…+39 = 780
	if got != want || code != 0 {
		t.Fatalf("四十个键的dict不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}
