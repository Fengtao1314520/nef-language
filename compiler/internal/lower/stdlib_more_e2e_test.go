// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/exetest"
)

// stdlib_more_e2e_test.go covers standard library members other than directory-related ones:
// text.to_float, text padding on both ends, dict.get, list head/tail and clear, hashset's three set
// operations, five math members, and console.print_error. Each one is an actual run: compile, start
// a subprocess, compare the printed text. The range side (which types can union, what they return)
// is verified by internal/check's member_range_test.go; this file does not cover it.

// TestStrToFloat: covers acceptable forms: both sides of the decimal point, both sides of the
// exponent, signs, leading zeros, and the kind with more than 17 significant digits.
// Large numbers print as twenty-plus digits, so those two extreme values are printed directly to
// pin them (boolean comparison results cannot indicate digit count).
func TestStrToFloat(t *testing.T) {
	got, code := run(t, `
console.print(text.to_float("1.5"), text.to_float("-0.25"), text.to_float(".5"), text.to_float("5."))
console.print(text.to_float("1.5e3"), text.to_float("-2E-1"), text.to_float("0"), text.to_float("0.1"))
console.print(text.to_float("1.5") + text.to_float("2.25"))
console.print(text.to_float("-1.5") < text.to_float("0.0"))
console.print(text.to_float("007"), text.to_float("-0"), text.to_float("0.00001234"))
console.print(text.to_float("1234567890123456789012"))
console.print(text.to_float("0.000000000000000000001"))
`)
	want := "1.5 -0.25 0.5 5.0\n" +
		"1500.0 -0.2 0.0 0.1\n" +
		"3.75\n" +
		"true\n" +
		"7.0 -0.0 0.00001234\n" +
		"1234567890123456800000.0\n" +
		"0.000000000000000000001\n"
	if got != want || code != 0 {
		t.Fatalf("decimal reading is wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestStrToFloatRefused: covers unrecognizable forms, all throw error 10012, same rule as
// text.to_int: leading/trailing whitespace, incomplete exponents like "1e", multiple decimal
// points, empty text, and sign-only are all refused.
func TestStrToFloatRefused(t *testing.T) {
	for _, s := range []string{"abc", "1e", " 1.5", "1.5 ", "1..2", "", "-", "1.5x", "1.5e"} {
		got, code := run(t, `console.print(text.to_float("`+s+`"))`)
		if code != 1 || !strings.Contains(got, "10012): text does not parse as a number") {
			t.Fatalf("%q got %q code %d, want the 10012 message", s, got, code)
		}
	}
}

// TestStringPad: covers padding on both ends: width is counted in code points (same unit as
// length); when already long enough, returns a new copy of the text as-is; when the fill is longer
// than the remaining width, only pads to the exact count; when the fill is empty text, also returns
// a new copy.
func TestStringPad(t *testing.T) {
	got, code := run(t, `
console.print("ab".pad_start(5, "-"), "|", "ab".pad_end(4, "0"), "|")
console.print("abc".pad_start(2, "x"), "|", "ab".pad_end(6, ""), "|")
console.print("ab".pad_start(4, "cd"), "|", "ab".pad_end(5, "cd"), "|")
let s:string = "甲乙".pad_end(5, "○")
console.print(s, "|", length(s))
console.print("".pad_start(3, "z"), "|")
`)
	want := "---ab | ab00 |\n" +
		"abc | ab |\n" +
		"cdab | abcdc |\n" +
		"甲乙○○○ | 5\n" +
		"zzz |\n"
	if got != want || code != 0 {
		t.Fatalf("padding on both ends is wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestStringPadKeepsHeap: verifies that the padding result is newly created on the spot (intermediate
// products of the expansion process too); 20,000 rounds without growth means everything unreferenced
// has been released.
func TestStringPadKeepsHeap(t *testing.T) {
	if used := heapAt(t, `
for (i:int from 0 until 20000) {
    let s:string = ("甲乙" + "丙丁").pad_start(40, "○")
}
`); used > 2000 {
		t.Fatalf("20,000 rounds each padding out a segment, peak %d bytes: those doubling texts probably have not been dismantled", used)
	}
}

// TestStringPadAboveTopBandThenThrow walks the doubling that builds the padding run, asks
// for a result larger than the heap's biggest band, then throws with nobody catching it. Before
// 2026-11-07 the operating system ended the process: returning a block above the biggest band
// advanced the band number past the freeHeads table, whose neighbouring static cell is the head
// of the handler chain, so the throw jumped to the rewritten head. What is wanted now is that
// one line printed and exit code 1. A width of 600000 code points is the smallest shape that
// crosses the 512 KiB band, it runs in well under a second, and it does not depend on how much
// memory the machine has. Widths above what the block header can record (over 4 GiB) are not
// here: reaching them means really putting up about 2 GiB, so that one is pinned by a single
// allocation on the internal/runtime side (TestAllocAboveHeaderSizeReportsOutOfMemory).
// TestStringPadAboveTopBandThenThrow walks the doubling that builds the padding run, asks
// for a result larger than the heap's biggest band, then throws with nobody catching it. Before
// 2026-11-07 the operating system ended the process: returning a block above the biggest band
// advanced the band number past the freeHeads table, whose neighbouring static cell is the head
// of the handler chain, so the throw jumped to the rewritten head. What is wanted now is that
// one line printed and exit code 1. A width of 600000 code points is the smallest shape that
// crosses the 512 KiB band, it runs in well under a second, and it does not depend on how much
// memory the machine has. Widths above what the block header can record (over 4 GiB) are not
// here: reaching them means really putting up about 2 GiB, so that one is pinned by a single
// allocation on the internal/runtime side (TestAllocAboveHeaderSizeReportsOutOfMemory).
func TestStringPadAboveTopBandThenThrow(t *testing.T) {
	got, code := run(t, `
let s:string = "7"
let t:string = s.pad_start(600000, "0")
console.print(length(t))
throw (7, "补位之后抛出")
`)
	if code != 1 || !strings.Contains(got, "600000\n") || !strings.Contains(got, "error (7): 补位之后抛出") {
		t.Fatalf("比最大那一档还大的补位之后抛出该正常打那一句: got %q 码 %d", got, code)
	}
}

// TestDictGet reads the same way as `d[key]` when the key exists (a read-away); when the key is absent it returns the supplied default.
// The default is handed in: on a miss it belongs to the caller, and on a hit the unused default is destroyed on the spot.
func TestDictGet(t *testing.T) {
	got, code := run(t, `
let d:dict<string, int> = {}
d.set("甲", 7)
console.print(d.get("甲", -1))
console.print(d.get("乙", -1), length(d))
let w:dict<string, string> = {}
w.set("语言", "Nef")
console.print(w.get("语言", "没有"))
console.print(length(w))
`)
	want := "7\n" +
		"-1 1\n" +
		"Nef\n" +
		"1\n"
	if got != want || code != 0 {
		t.Fatalf("dict.get 不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestDictGetWithListValue confirms the same rule for container values: a hit reads back the value in the
// table and a miss reads back the default; both are borrowed for a look, leaving the dict and default unchanged.
func TestDictGetWithListValue(t *testing.T) {
	got, code := run(t, `
let d:dict<string, list<int>> = {}
d.set("有", [1, 2])
console.print(length(d.get("有", [7, 8, 9])), d.get("有", [7, 8, 9])[0])
console.print(d.contains("有"))
console.print(length(d.get("无", [4])), d.get("无", [4])[0])
`)
	want := "2 1\ntrue\n1 4\n"
	if got != want || code != 0 {
		t.Fatalf("dict.get 取值那一头不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
	// A list is a 40-byte container object plus a 40-byte data block; leaking the uncaught default each round grows the peak by 1.6 MB.
	// The measurement is of peak usage: blocks can be reused after destruction, so this checks that the peak does not rise.
	if used := heapAt(t, `
let d:dict<string, list<int>> = {}
d.set("有", [1, 2])
for (i:int from 0 until 20000) {
    d.get("有", [3, 4, 5]);
}
`); used > 2000 {
		t.Fatalf("两万圈每次撞着，峰值 %d 字节：那份没人接的默认值大概没拆", used)
	}
}

// TestListFirstLastClear covers first/last and clear. first/last on an empty container goes through the index bounds check (10031).
func TestListFirstLastClear(t *testing.T) {
	got, code := run(t, `
let xs:list<int> = [3, 5, 9]
console.print(xs.first(), xs.last(), length(xs))
xs.clear()
console.print(length(xs))
let ys:list<string> = ["甲", "乙"]
console.print(ys.first(), ys.last())
ys.clear()
console.print(length(ys))
`)
	want := "3 9 3\n0\n甲 乙\n0\n"
	if got != want || code != 0 {
		t.Fatalf("一头一尾与清空不对：\n got %q 码 %d\nwant %q", got, code, want)
	}

	for _, which := range []string{"first", "last"} {
		got, code := run(t, `
let xs:list<int> = []
console.print(xs.`+which+`())
`)
		if code != 1 || !strings.Contains(got, "10031): index out of bounds") {
			t.Fatalf("空表取 %s 得到 %q 码 %d，要 10031 那一句", which, got, code)
		}
	}
}

// TestListClearBumpsVersion makes clearing an in-place change: a loop walking the container raises 10033 on its next round.
func TestListClearBumpsVersion(t *testing.T) {
	got, code := run(t, `
let xs:list<int> = [1, 2, 3]
for (v:int in xs) {
    xs.clear()
}
`)
	if code != 1 || !strings.Contains(got, "10033): collection modified during iteration") {
		t.Fatalf("遍历途中清空得到 %q 码 %d，要 10033 那一句", got, code)
	}
}

// TestListClearFreesStrings checks that clear destroys the text in every slot with no residue: 20,000 rounds each add freshly
// created text and clear it; the peak stays in the same band as "one container plus one text". Missing one destruction per round grows it by megabytes.
func TestListClearFreesStrings(t *testing.T) {
	if used := heapAt(t, `
for (i:int from 0 until 20000) {
    let xs:list<string> = []
    xs.add("甲" + "乙")
    xs.clear()
}
`); used > 2000 {
		t.Fatalf("每圈装一份再清空，峰值 %d 字节：那一格里的文本大概没拆", used)
	}
}

// TestHashSetOps checks that each of the three set operations returns a new set without changing either input; order is
// not guaranteed, so only lengths and membership are compared.
func TestHashSetOps(t *testing.T) {
	got, code := run(t, `
let a:hashset<int> = {1, 2, 3}
let b:hashset<int> = {3, 4}
let u:hashset<int> = a.union(b)
let i:hashset<int> = a.intersect(b)
let d:hashset<int> = a.difference(b)
console.print(length(u), length(i), length(d))
console.print(u.contains(1), u.contains(4), i.contains(3), i.contains(2))
console.print(d.contains(1), d.contains(3), length(a), length(b))
let s:hashset<string> = {}
let t:hashset<string> = {}
s.add("甲")
t.add("乙")
let w:hashset<string> = s.union(t)
console.print(length(w), w.contains("甲"), w.contains("乙"))
console.print(length(s.intersect(t)), length(s.difference(t)))
console.print(length(a.union(a)))
`)
	want := "4 1 2\n" +
		"true true true false\n" +
		"true false 3 2\n" +
		"2 true true\n" +
		"0 1\n" +
		"3\n"
	if got != want || code != 0 {
		t.Fatalf("集合三条不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestHashSetTextElements covers text elements: every slot in the new set is an independent copy, and the element is still
// present after both sides are destroyed. 20,000 rounds of uniting a set with itself must not grow the peak, proving neither the copied element nor the old slot leaks.
func TestHashSetTextElements(t *testing.T) {
	got, code := run(t, `
let s:hashset<string> = {}
s.add("甲" + "乙")
s.add("丙" + "丁")
let u:hashset<string> = s.union(s)
console.print(length(u), u.contains("甲乙"), u.contains("丙丁"))
`)
	if code != 0 || got != "2 true true\n" {
		t.Fatalf("文本元素并自己得到 %q 码 %d", got, code)
	}
	if used := heapAt(t, `
for (i:int from 0 until 20000) {
    let s:hashset<string> = {}
    s.add("甲" + "乙")
    let u:hashset<string> = s.union(s)
}
`); used > 2000 {
		t.Fatalf("两万圈自己并自己，峰值 %d 字节：拷进新表的那一份或旧表那一圈没拆", used)
	}
}

// TestMathExtras covers five math members: special values do not raise, pi is fixed, sine and cosine hit known points, and the squares sum to 1.
// The last digit of ln is a few ulps off the most precise value (x87 computes log2 then multiplies by ln(2), rounding twice),
// so this check uses a range and does not assert the final two digits.
func TestMathExtras(t *testing.T) {
	got, code := run(t, `
console.print(math.sine(0.0), math.cosine(0.0), math.natural_log(1.0))
console.print(math.pi())
console.print(math.sine(1.0) > 0.84, math.sine(1.0) < 0.85)
console.print(math.cosine(1.0) > 0.54, math.cosine(1.0) < 0.55)
console.print(math.natural_log(2.0) > 0.69, math.natural_log(2.0) < 0.7)
console.print(math.natural_log(0.0), math.natural_log(-1.0))
let half:float = 3.141592653589793 / 2.0
console.print(math.sine(half) > 0.99, math.sine(half) <= 1.0)
let s:float = math.sine(1.0)
let cc:float = math.cosine(1.0)
console.print(s * s + cc * cc > 0.9999999, s * s + cc * cc < 1.0000001)
`)
	want := "0.0 1.0 0.0\n" +
		"3.141592653589793\n" +
		"true true\n" +
		"true true\n" +
		"true true\n" +
		"-Inf NaN\n" +
		"true true\n" +
		"true true\n"
	if got != want || code != 0 {
		t.Fatalf("数学那五条不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestMathRandomFloat checks that returned values lie in [0,1) and that at least two distinct values appear across 20,000 rounds.
// out counts out-of-range values; same is reset to 0 on the second distinct value (starting from the "all equal" assumption).
func TestMathRandomFloat(t *testing.T) {
	got, code := run(t, `
let out:int = 0
let first:float = math.random_float()
let same:int = 1
for (i:int from 0 until 2000) {
    let r:float = math.random_float()
    if (r < 0.0) {
        out = out + 1
    }
    if (r >= 1.0) {
        out = out + 1
    }
    if (r != first) {
        same = 0
    }
}
console.print(out, same)
`)
	if got != "0 0\n" || code != 0 {
		t.Fatalf("随机小数不对: got %q 码 %d，要 \"0 0\\n\"（没有越界、且见过不同的数）", got, code)
	}
}

// TestPrintError checks that console.print_error writes to standard error and console.print still writes to standard output: when
// stdout is redirected, error output does not mix into the file. Both streams are checked separately, and fractions and containers use the same printing path.
func TestPrintError(t *testing.T) {
	r := exetest.Run(t, build(t, `
console.print_error("这句走标准错误")
console.print("这句走标准输出")
console.print_error(1, 2.5, "甲")
console.print(["甲", "乙"])
console.print_error(["丙"])
`), "t.exe")
	wantOut := "这句走标准输出\n[\"甲\", \"乙\"]\n"
	wantErr := "这句走标准错误\n1 2.5 甲\n[\"丙\"]\n"
	if r.Stdout != wantOut {
		t.Fatalf("标准输出多了或少了字：\n got %q\nwant %q", r.Stdout, wantOut)
	}
	if r.Stderr != wantErr {
		t.Fatalf("标准错误不对：\n got %q\nwant %q", r.Stderr, wantErr)
	}
	if r.Code != 0 {
		t.Fatalf("退出码是 %d，要 0", r.Code)
	}
}
