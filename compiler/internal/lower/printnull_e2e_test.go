// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/exetest"
)

// Rule: when printing an empty handle, the five reference types give the same output.
//
// The language behavior was long established as "printing an empty handle does not crash the
// program: that position outputs `null`"; the implementation once missed two places:
// `console.print` refused empty values before handing to `@put_str` (throwing 10092), while the
// three kinds `list`/`dict`/`hashset` went directly into the "count positions, read length" segment
// in the printer - the product was terminated by the OS after adding offset to 0 (exit code 139).
// Each segment below has been actually run; output is filled in according to measured results.

// TestPrintEmptyHandleEveryKind: one place for each of the five types, all print `null`, the
// program completes normally.
func TestPrintEmptyHandleEveryKind(t *testing.T) {
	got, code := run(t, `class Bag {
    v:int
}
let xs:list<list<int>> = [[1, 2]]
let one:list<int> = null
console.print(one, xs[0])
let s:string = null
console.print(s, 1, true)
let bs:list<Bag> = [new Bag(v: 3)]
let b:Bag = null
console.print(b, bs[0])
let ds:list<dict<string, int>> = [{"甲": 4}]
let d:dict<string, int> = null
console.print(d, ds[0])
let hs:list<hashset<int>> = [{5, 6}]
let h:hashset<int> = null
console.print(h, length(hs[0]))
`)
	want := "null [1, 2]\nnull 1 true\nnull Bag { v: 3 }\nnull {\"甲\": 4}\nnull 2\n"
	if got != want || code != 0 {
		t.Fatalf("the shape of printing an empty handle:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestPrintEmptyHandleInsideContainer: an empty handle stored in a container also prints `null`:
// the whole container is still output completely.
// That position is explicitly written as empty (`xs[0] = null`) - reading a position does not
// empty it.
func TestPrintEmptyHandleInsideContainer(t *testing.T) {
	got, code := run(t, `let xs:list<list<int>> = [[1], [2]]
xs[0] = null
console.print(xs)
let m:dict<string, list<int>> = {"甲": [1], "乙": [2]}
m["乙"] = null
console.print(m)
`)
	want := "[null, [2]]\n{\"甲\": [1], \"乙\": null}\n"
	if got != want || code != 0 {
		t.Fatalf("that cell in the container is empty:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestPrintIsNotAPoint: verifies that printing is not the same as accessing a member: an empty
// handle can print `null`, but accessing its members still throws 10092 as before.
// This confirms that the rule did not cancel the null check - `length`, member methods, and the
// concatenation side all still have their own checks.
func TestPrintIsNotAPoint(t *testing.T) {
	for _, one := range []struct {
		name string
		src  string
		want string
	}{
		{"count length", "let s:string = null\nconsole.print(length(s))\n",
			"error (10092): accessing a member or calling a method on an empty handle (at t.nf 2:15)\n"},
		{"dot member", "let s:string = null\nconsole.print(s.trim())\n",
			"error (10092): accessing a member or calling a method on an empty handle (at t.nf 2:17)\n"},
		{"concatenate in", "let s:string = null\nconsole.print(\"甲\" + s)\n",
			"error (10092): accessing a member or calling a method on an empty handle (at t.nf 2:21)\n"},
		{"as a path", "let s:string = null\nconsole.print(path.file_name(s))\n",
			"error (10092): accessing a member or calling a method on an empty handle (at t.nf 2:20)\n"},
	} {
		got, code := run(t, one.src)
		if got != one.want || code != 1 {
			t.Fatalf("%s: this place should still be blocked at 10092, got %q code %d", one.name, got, code)
		}
	}
}

// TestPrintEmptyHandleSameOnBothPaths 直跑与产物两条路径结果一致。
// 被修复的正是产物路径：容器那三种在 v0.2.0 上是退出码 139，直跑同样 139。
func TestPrintEmptyHandleSameOnBothPaths(t *testing.T) {
	const src = `let xs:list<string> = ["甲"]
xs[0] = null
console.print(xs[0], "甲")
`
	got, code := run(t, src)
	if got != "null 甲\n" || code != 0 {
		t.Fatalf("直跑那一条的形状不对：got %q 码 %d", got, code)
	}
	r := exetest.Run(t, build(t, src), "t.exe")
	if r.Stdout != "null 甲\n" || r.Code != 0 {
		t.Fatalf("产物与直跑不一样：got %q 码 %d", r.Stdout, r.Code)
	}
}

// TestPrintEmptyHandleKeepsHeap 验证每轮打印一次空句柄不多要内存：换出的那段文本每句都释放。
// 圈数取 200 与 5000 之差；`console.print` 现造的那一整段由释放窗口那一层归还。
func TestPrintEmptyHandleKeepsHeap(t *testing.T) {
	const tmpl = `let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<list<int>> = [[i]]
    let one:list<int> = null
    console.print(one)
    total = total + length(xs[0])
}
console.print(total)
`
	got, code := run(t, strings.ReplaceAll(tmpl, "@N@", "3"))
	if got != "null\nnull\nnull\n3\n" || code != 0 {
		t.Fatalf("先核对输出：got %q 码 %d", got, code)
	}
	if per := heapSlope(t, tmpl); per > 2 {
		t.Fatalf("每圈还留 %g 字节", per)
	}
}
