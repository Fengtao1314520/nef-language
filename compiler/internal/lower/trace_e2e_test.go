// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// trace_e2e_test.go pins the call chain printed for an uncaught throw: one line per frame, each "    position function",
// with no cap on depth; nothing is printed when the throw is caught or happens at the outermost user-code layer.
// The last case runs the sample program `samples/trace.nf`.
//
// What the table holds cannot be read back (the executable has no external entry for it), so these
// cases pin screen output; entry order and the return-address offset at slot zero are pinned in `internal/codegen` trace_test.go.
package lower_test

import (
	"os"
	"strings"
	"testing"

	"neflang.org/nf/internal/exetest"
)

// TestUncaughtThrowPrintsChain is the shape of an uncaught throw three frames deep: the innermost
// line is the function where the throw happened, each outer line says which call in that function was running, and the outermost line is the file top level.
func TestUncaughtThrowPrintsChain(t *testing.T) {
	got, code := run(t, `
method deep(n:int) {
    throw (135, "没人接")
}
method middle(n:int) {
    deep(n)
}
middle(2)
`)
	want := "error (135): 没人接 (at t.nf:3:5)\n" +
		"    t.nf:3:5 deep\n    t.nf:6:5 middle\n    t.nf:8:1 t.nf\n"
	if got != want || code != 1 {
		t.Fatalf("链的形状不对：\n got %q 码 %d\nwant %q 码 1", got, code, want)
	}
}

// TestCaughtThrowPrintsNoChain pins "the chain is given only when nothing catches": a caught throw
// still runs, with no extra line printed.
func TestCaughtThrowPrintsNoChain(t *testing.T) {
	got, code := run(t, `
method deep(n:int) {
    throw (135, "有人接")
}
method middle(n:int):int {
    deep(n)
    return 0
}
let v:int = 0
try {
    v = middle(1)
} catch (code, msg, at) {
    console.print("接住了", code, msg)
}
console.print(v)
`)
	if code != 0 {
		t.Fatalf("接住之后退出码该是 0：%d（屏幕：%q）", code, got)
	}
	if strings.Contains(got, "    ") {
		t.Fatalf("有人接住的抛出不该打链：%q", got)
	}
	if want := "接住了 135 有人接\n0\n"; got != want {
		t.Fatalf("接住那一路的屏幕不对：\n got %q\nwant %q", got, want)
	}
}

// TestThrowInTopLevelPrintsNoChain pins that nothing is printed when the table has no matching entry:
// its position is already carried in the error message.
func TestThrowInTopLevelPrintsNoChain(t *testing.T) {
	got, code := run(t, `
let n:int = 1
throw (136, "就在顶层")
`)
	want := "error (136): 就在顶层 (at t.nf:3:1)\n"
	if got != want || code != 1 {
		t.Fatalf("顶层抛出该只有一行：\n got %q 码 %d\nwant %q 码 1", got, code, want)
	}
}

// TestChainIsNotCapped pins "print all frames, no depth cap" with 70 levels of recursion, and also the
// growth of the position-capture buffer: the first block holds 64 entries, and from entry 65 a larger
// block is used, the copied entries are moved over, and the old one is returned on the spot. There is one more line than frames: the outermost line is the top level that called the deepest frame.
func TestChainIsNotCapped(t *testing.T) {
	got, code := run(t, `
method down(n:int) {
    if (n <= 0) {
        throw (150, "到底了")
    }
    down(n - 1)
}
down(70)
`)
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if code != 1 {
		t.Fatalf("退出码该是 1：%d（屏幕开头：%q）", code, lines[0])
	}
	if len(lines) != 1+72 {
		t.Fatalf("该是 1 行提示加 72 行链（71 层 down 与顶层）：%d 行", len(lines))
	}
	for _, line := range lines[1:] {
		if !strings.HasPrefix(line, "    ") {
			t.Fatalf("链上有一行没缩进：%q", line)
		}
	}
	if want := "    t.nf:4:9 down"; lines[1] != want {
		t.Fatalf("最里那一行不对：\n got %q\nwant %q", lines[1], want)
	}
	if last := lines[len(lines)-1]; !strings.HasSuffix(last, " t.nf") {
		t.Fatalf("最外那一行该是文件的顶层：%q", last)
	}
}

// TestRuntimeThrowCarriesChain pins that throws raised by the runtime also carry a chain: an
// out-of-range index (10031) two frames deep shows which layers it passed through, while the position remains that of the offending step.
func TestRuntimeThrowCarriesChain(t *testing.T) {
	got, code := run(t, `
method pick(xs:list<int>):int {
    return xs[9]
}
method wrapper():int {
    return pick([1, 2, 3])
}
console.print(wrapper())
`)
	if code != 1 {
		t.Fatalf("越界该以 1 收场：%d（屏幕：%q）", code, got)
	}
	if !strings.HasPrefix(got, "error (10031): index out of bounds (at t.nf:3:14)\n") {
		t.Fatalf("第一行不对：%q", got)
	}
	if !strings.Contains(got, "    t.nf:3:14 pick\n") || !strings.Contains(got, "    t.nf:6:12 wrapper\n") {
		t.Fatalf("链里缺了那两层：%q", got)
	}
}

// TestCatchTraceNameHoldsTheChain pins the catch block's fourth name: writing `trace` gives a text
// with the whole chain, the same as the screen section (one line per frame, prefixed with four
// spaces). The first three names are unchanged, and writing only three is still valid.
// TestSampleTracePrintsChain compiles `samples/trace.nf` into a real executable and runs it: first
// lines under the error message. The sample exits with `1`, the ending it is meant to show.
func TestSampleTracePrintsChain(t *testing.T) {
	const path = "../../../samples/trace.nf"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读样例失败：%v", err)
	}
	r := exetest.Run(t, buildAt(t, path, string(raw)), "trace.exe")
	want := "caught:  10031   index out of bounds\n" +
		"at:  trace.nf:15:17\n" +
		"call chain:\n" +
		"    trace.nf:15:17 read_word\n" +
		"    trace.nf:19:12 first_of\n" +
		"    trace.nf:27:11 trace.nf\n" +
		"\n" +
		"continuing after catch:  14\n" +
		"the next throw is uncaught\n" +
		"error (10031): index out of bounds (at trace.nf:15:17)\n" +
		"    trace.nf:15:17 read_word\n" +
		"    trace.nf:19:12 first_of\n" +
		"    trace.nf:41:15 trace.nf\n"
	got := r.Stdout + r.Stderr
	if got != want || r.Code != 1 {
		t.Fatalf("trace.nf 跑出来是 %q 码 %d，要\n%q码 1", got, r.Code, want)
	}
}

func TestCatchTraceNameHoldsTheChain(t *testing.T) {
	got, code := run(t, `
method deep(n:int) {
    throw (135, "有人接")
}
method middle(n:int):int {
    deep(n)
    return 0
}
let v:int = 0
try {
    v = middle(1)
} catch (code, msg, at, trace) {
    console.print(code, msg, at)
    console.print(trace)
}
console.print(v)
`)
	want := "135 有人接 t.nf:3:5\n" +
		"    t.nf:3:5 deep\n    t.nf:6:5 middle\n    t.nf:11:9 t.nf\n\n" + "0\n"
	if got != want || code != 0 {
		t.Fatalf("第四个名字不对：\n got %q 码 %d\nwant %q 码 0", got, code, want)
	}
}

// TestCatchThreeNamesStillWork pins "the fourth name may be omitted": a three-name catch block is
// unchanged and emits no extra @trace_text at its head (no chain on screen, no extra heap block).
func TestCatchThreeNamesStillWork(t *testing.T) {
	got, code := run(t, `
method deep(n:int) {
    throw (135, "有人接")
}
let v:int = 0
try {
    deep(1)
    v = 9
} catch (code, msg, at) {
    console.print("接住了", code, at)
}
console.print(v)
`)
	want := "接住了 135 t.nf:3:5\n0\n"
	if got != want || code != 0 {
		t.Fatalf("三个名字的接住块变了：\n got %q 码 %d\nwant %q 码 0", got, code, want)
	}
}
