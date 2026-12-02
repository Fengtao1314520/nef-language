// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// finally_e2e_test.go pins the `finally` segment: all four exits must run it first, and only
// once.
//
// The four exits are: normal completion, `return`, throw (two kinds: caught and uncaught), and
// breaking out of a loop (`break` and `continue`).
// The throw path further splits into three: caught at this level, no catch written at this level,
// and a new throw from inside the catch block.

package lower_test

import (
	"testing"
)

func TestFinallyOnEveryExit(t *testing.T) {
	got, code := run(t, `
method clean_return(n:int):int {
    try {
        console.print("体里", n)
        return n * 2
    } finally {
        console.print("收尾", n)
    }
}

console.print(clean_return(3))

try {
    console.print("走完")
} finally {
    console.print("收尾一")
}

try {
    console.print("抛出一条")
    throw (120, "故意的")
} catch (c, m, at) {
    console.print("接住:", c, m)
} finally {
    console.print("收尾二")
}

try {
    try {
        console.print("里面接住再抛出")
        throw (121, "里面那条")
    } catch (c2, m2, at2) {
        console.print("里面接住:", c2, m2)
        throw (122, "外面那条")
    } finally {
        console.print("收尾三")
    }
} catch (c3, m3, at3) {
    console.print("外面接住:", c3, m3)
}

console.print("都跑完了")
`)
	want := "体里 3\n收尾 3\n6\n走完\n收尾一\n抛出一条\n接住: 120 故意的\n收尾二\n" +
		"里面接住再抛出\n里面接住: 121 里面那条\n收尾三\n外面接住: 122 外面那条\n都跑完了\n"
	if got != want || code != 0 {
		t.Fatalf("得到 %q 码 %d，要 %q 码 0", got, code, want)
	}
}

func TestFinallyRunsOncePerLoopExit(t *testing.T) {
	got, code := run(t, `
let hits:int = 0
for (i:int from 0 until 4) {
    try {
        if (i == 2) {
            break
        }
        if (i == 3) {
            continue
        }
        console.print("跑", i)
    } finally {
        hits = hits + 1
        console.print("收尾", i)
    }
}
console.print("一共", hits)
`)
	// Rounds 0 and 1 finish; round 2 runs once before break, and round 3 is never entered (break left the loop)
	want := "跑 0\n收尾 0\n跑 1\n收尾 1\n收尾 2\n一共 3\n"
	if got != want || code != 0 {
		t.Fatalf("得到 %q 码 %d，要 %q", got, code, want)
	}
}

func TestFinallyWithoutCatchKeepsPropagating(t *testing.T) {
	got, code := run(t, `
try {
    throw (120, "没人接")
} catch (c, m, at) {
    console.print("接住:", c, m)
} finally {
    console.print("接住这一段也要收尾")
}

try {
    console.print("这一层没有 catch")
    throw (121, "往外走的那条")
} finally {
    console.print("没 catch 也要收尾")
}
`)
	// catch, so its finally runs and hands the throw outward.
	want := "接住: 120 没人接\n接住这一段也要收尾\n这一层没有 catch\n没 catch 也要收尾\nerror (121): 往外走的那条 (at t.nf:12:5)\n"
	if got != want || code != 1 {
		t.Fatalf("得到 %q 码 %d，要 %q 码 1", got, code, want)
	}
}

func TestFinallyNestedOrder(t *testing.T) {
	got, code := run(t, `
try {
    try {
        console.print("最里")
        throw (120, "从最里抛出")
    } finally {
        console.print("里层收尾")
    }
} catch (c, m, at) {
    console.print("外层接住:", c, m)
} finally {
    console.print("外层收尾")
}
`)
	want := "最里\n里层收尾\n外层接住: 120 从最里抛出\n外层收尾\n"
	if got != want || code != 0 {
		t.Fatalf("得到 %q 码 %d，要 %q", got, code, want)
	}
}

// Values inside the finally must be returned under the same rule: round after round, not one extra block remains.
func TestFinallyKeepsHeapFlat(t *testing.T) {
	const tmpl = `
let total:int = 0
for (i:int from 0 until @N@) {
    try {
        let acc:list<int> = [i]
        total = total + acc[0]
    } finally {
        let tag:list<string> = ["甲"]
        total = total + length(tag)
    }
}
console.print(total)
`
	per := heapSlope(t, tmpl)
	if per > 2 {
		t.Fatalf("每圈多要 %v 字节，收尾那一段把值漏下了\n%s", per, tmpl)
	}
}

// Pins "a throw from the catch block still runs the finally, and the finally can read the
// enclosing body's names". The throw lands on this frame's own "run the cleanup, then pass it
// out" handler, so unwinding must stop at this layer. Unwinding to the enclosing layer (as it
// did) zeroed the names declared in the block that wraps this try, and the finally's read of one
// threw 10092 - the outer catch saw that code instead of the original 9002.
// Pins "a throw from the catch block still runs the finally, and the finally can read the
// enclosing body's names". The throw lands on this frame's own "run the cleanup, then pass it
// out" handler, so unwinding must stop at this layer. Unwinding to the enclosing layer (as it
// did) zeroed the names declared in the block that wraps this try, and the finally's read of one
// threw 10092 - the outer catch saw that code instead of the original 9002.
func TestFinallySeesTheEnclosingBody(t *testing.T) {
	got, code := run(t, `
method f():string {
    let seen:string = "?"
    try {
        let inside:string = "外层体里的名字"
        try {
            throw (9001, "最里")
        } catch (c, m, at) {
            throw (9002, "接住块里再抛")
        } finally {
            seen = inside
            console.print("收尾看到 [" + seen + "]")
        }
    } catch (c2, m2, at2) {
        console.print("外面接住", c2, m2)
    }
    return seen
}

console.print("结果 [" + f() + "]")
`)
	want := "收尾看到 [外层体里的名字]\n外面接住 9002 接住块里再抛\n结果 [外层体里的名字]\n"
	if got != want || code != 0 {
		t.Fatalf("得到 %q 码 %d，要 %q 码 0", got, code, want)
	}
}
