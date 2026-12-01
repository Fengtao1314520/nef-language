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
		if code != 1 || !strings.Contains(got, "10012): text cannot be read as a number") {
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

// TestStringPadAboveTopBandThenThrow 走一遍补位那一段翻倍凑长度的路，结果比堆上最大那一档
// 还大，然后来一句没人接住的抛出。
//
// 2026-11-07 之前这一处是把进程让操作系统终止：还回去的那一块比最大那一档大时，档号排到了
// freeHeads 那一张之外，而紧挨在它后面的静态格子就是处理器链的头，于是抛出照着改过的头去跳。
// 现在要的是那一句正常打出来、退出码 1。600000 个码点这一种宽度挑的是"刚跨过 512 KiB 那一档"
// 的最小形状，跑一遍不到一百毫秒，不靠本机内存多大。
// 块头那个位置记不下的宽度（4 GiB 以上）不放在这一条里：走到那一步要真拿出约 2 GiB，
// 它在 internal/runtime 那一侧按一次分配钉住（TestAllocAboveHeaderSizeReportsOutOfMemory）。
//
// en: TestStringPadAboveTopBandThenThrow walks the doubling that builds the padding run, asks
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
	if code != 1 || !strings.Contains(got, "600000\n") || !strings.Contains(got, "出错了（7）：补位之后抛出") {
		t.Fatalf("比最大那一档还大的补位之后抛出该正常打那一句：got %q 码 %d", got, code)
	}
}

// TestDictGet 键存在时与 d[键] 是同一种读法（读走）；键不存在时返回传入的默认值。
// 默认值是交出去的：没命中键的那一份归调用方，命中键时没用上的那一份当场析构。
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

// TestDictGetWithListValue 值类型是容器时同样适用：命中读回来的是表里那一只，没命中是默认那一只，
// 两种都是借来看一眼，字典与默认值都不动。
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
	// 一个 list 由容器对象 40 字节加数据块 40 字节构成：每轮漏掉无人接住的默认值，峰值就是 1.6 MB。
	// 度量的是峰值；析构之后可以复用，所以这一条核对"没有涨上去"。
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

// TestListFirstLastClear 覆盖 first／last 与 clear。空容器取 first／last 走下标边界检查（10031）。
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
		if code != 1 || !strings.Contains(got, "10031）：下标越界") {
			t.Fatalf("空表取 %s 得到 %q 码 %d，要 10031 那一句", which, got, code)
		}
	}
}

// TestListClearBumpsVersion 清空是就地修改：正在遍历这个容器的循环，下一轮抛 10033 号。
func TestListClearBumpsVersion(t *testing.T) {
	got, code := run(t, `
let xs:list<int> = [1, 2, 3]
for (v:int in xs) {
    xs.clear()
}
`)
	if code != 1 || !strings.Contains(got, "10033）：遍历途中改了容器") {
		t.Fatalf("遍历途中清空得到 %q 码 %d，要 10033 那一句", got, code)
	}
}

// TestListClearFreesStrings 验证 clear 析构每个位置里的文本、没有残留：两万圈各放入一份当场创建的文本再清空，
// 峰值与"一个容器＋一份文本"同一档；每轮漏析构一个位置就会涨到几兆。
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

// TestHashSetOps 三条集合运算各返回一个新的 set，两侧都不改动；顺序不保证，所以只核对长度与成员是否存在。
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

// TestHashSetTextElements 覆盖文本元素：新 set 里每个位置都是独立拷贝，两侧析构后那个元素仍可查。
// 两万圈自己并自己峰值不增长，才能说明"拷进新 set 的那一份"与"旧 set 里那个位置"都没有漏。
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

// TestMathExtras 覆盖五条数学成员：特殊值不抛出、π 是固定值、正弦余弦落在已知点位、平方和为 1。
// ln 的末位与最高精度值相差几个 ulp（x87 用 log₂ 再乘 ln(2) 计算，两步各有一次舍入），
// 所以这里按区间核对，不断言最后两位。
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

// TestMathRandomFloat 验证返回的数落在 [0,1) 内，且两万圈里至少出现过两个不同的数。
// out 统计越界次数；same 在遇到第二个不同的数时清成 0（初始按"全都相同"记）。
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
		t.Fatalf("随机小数不对：got %q 码 %d，要 \"0 0\\n\"（没有越界、且见过不同的数）", got, code)
	}
}

// TestPrintError 验证 console.print_error 写入标准错误流、console.print 仍写标准输出流：重定向标准输出时，
// 错误输出不会混进文件。两个流分别核对，小数、容器等值也走这同一条打印路径。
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
