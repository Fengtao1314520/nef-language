// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// pad_e2e_test.go covers the **exit cleanup code** on early-exit paths: throwing an exception and
// normal completion have the same release behavior; already-built values are released as usual.
//
// Both ends must be pinned: one end is "don't miss" - missing means whole-block growth per round,
// that side is covered by heap_e2e_test.go's per-round growth table; the other end is **don't
// release early** - the catch block and the caller's names still need to be read, releasing early
// equals dismantling memory still in use.
// The tests below cover the second end.

package lower_test

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/ir"
)

// padBefore counts the number of exit cleanup code entries "immediately before the first
// instruction matching the predicate": walking back from that point, only recognizing "nef.destroy
// + immediately following zero-clear" as pairs, stopping when encountering other instructions.
// Only counting the immediately adjacent segment is to avoid including cleanup at other positions
// in the same function (the null check before reading a field also has a segment).
func padBefore(fn *ir.Func, predicate func(in ir.Inst) bool) int {
	at := -1
	for i, in := range fn.Body {
		if predicate(in) {
			at = i
			break
		}
	}
	if at < 0 {
		return -1
	}
	n := 0
	for i := at - 1; i >= 0; i-- {
		if mv, ok := fn.Body[i].(*ir.Mov); ok && mv.S == ir.K(0) {
			continue
		}
		if c, ok := fn.Body[i].(*ir.Call); ok && c.Fn == "nef.destroy" {
			n++
			continue
		}
		break
	}
	return n
}

func isThrow(in ir.Inst) bool {
	c, ok := in.(*ir.Call)
	return ok && c.Fn == "@throw"
}

func isDie(in ir.Inst) bool {
	c, ok := in.(*ir.Call)
	return ok && c.Fn == "@die"
}

func isReleaseTop(in ir.Inst) bool {
	c, ok := in.(*ir.Call)
	return ok && c.Fn == releaseName
}

func isRet(in ir.Inst) bool {
	_, ok := in.(*ir.Ret)
	return ok
}

const releaseName = "nef.release_top"

// TestThrowPadStopsAtTryBody: verifies that a throw only releases up to the "try body that
// catches it" level: the `keep` outside the try body is still to be read by the catch block, not a
// single entry may be released.
func TestThrowPadStopsAtTryBody(t *testing.T) {
	p := progOf(t, `
method f():int {
    let keep:list<int> = [1, 2, 3]
    try {
        let inner:list<int> = [9]
        throw (120, "里头抛")
    } catch (code, msg, at) {
        console.print(code, msg, length(keep))
    }
    return length(keep)
}
console.print(f())
`)
	got, code := run(t, `
method f():int {
    let keep:list<int> = [1, 2, 3]
    try {
        let inner:list<int> = [9]
        throw (120, "里头抛")
    } catch (code, msg, at) {
        console.print(code, msg, length(keep))
    }
    return length(keep)
}
console.print(f())
`)
	if want := "120 里头抛 3\n3\n"; got != want || code != 0 {
		t.Fatalf("the catch block cannot read the one outside the try anymore:\n got %q code %d\nwant %q", got, code, want)
	}
	// Intermediate code side: before the throw, only one entry should be released (inner); releasing
	// the whole frame would be two entries
	fn := findFn(p, "f")
	if n := padBefore(fn, isThrow); n != 1 {
		t.Fatalf("the exit cleanup code before throw should only return the try body level (one entry), actually %d entries", n)
	}
}

// TestThrowPadReleasesThrowingFrame checks that a throw releases everything registered in **this frame**:
// the abandoned frame can no longer be read, and retaining it grows the heap by a whole block each round (the per-round growth test checks the same thing).
// Using a name outside the frame from inside the catch block is also checked here.
func TestThrowPadReleasesThrowingFrame(t *testing.T) {
	got, code := run(t, `
method boom(n:int) {
    let xs:list<int> = [n]
    let d:dict<string, int> = {"甲": n}
    throw (121, "炸了")
}
let held:list<int> = [7]
let total:int = 0
for (i:int from 0 until 5) {
    try {
        boom(i)
    } catch (code, msg, at) {
        total = total + code + length(held)
    }
}
console.print(total, held[0])
`)
	// Five additions of 121, length(held)=1, and held[0]=7: the catch block still reads the value outside this frame rather than a value from the abandoned frame.
	if want := "610 7\n"; got != want || code != 0 {
		t.Fatalf("抛出这一路与接住块不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestReturnHandleKeepsSource checks that `return` of a field handle **must not** free the source block:
// the caller receiving the return value is holding that memory, and freeing it early destroys an object in use.
// Missing this constraint leaves 104 bytes per round (the growth test in heap_e2e_test.go has a deliberately marked "should leak" control).
func TestReturnHandleKeepsSource(t *testing.T) {
	src := `
method hand(n:int):list<int> {
    let kept:list<int> = [n]
    return kept
}
let got:list<int> = hand(5)
console.print(length(got), got[0])
`
	got, code := run(t, src)
	if want := "1 5\n"; got != want || code != 0 {
		t.Fatalf("交出去的句柄被退出清理代码拆掉了：\n got %q 码 %d\nwant %q", got, code, want)
	}
	fn := findFn(progOf(t, src), "hand")
	if n := padBefore(fn, isRet); n != 0 {
		t.Fatalf("return 交的是一个作废出来的名字，Ret 之前一笔都不许还，实际 %d 笔", n)
	}
}

// TestExitReleasesFrameAndTop checks `exit`: the whole frame is cleaned up and the top-level cleanup is called as well.
func TestExitReleasesFrameAndTop(t *testing.T) {
	src := `
class Bag {
    n:int
}
let top:Bag = new Bag(n: 1)
method leave() {
    let xs:list<int> = [1, 2]
    exit (100, "走人")
}
leave()
console.print("不该到这里")
`
	got, code := run(t, src)
	if code != 100 {
		t.Fatalf("exit 的退出码是 %d，要 100：%q", code, got)
	}
	if strings.Contains(got, "不该到这里") {
		t.Fatalf("exit 之后还跑到了下一行：%q", got)
	}
	fn := findFn(progOf(t, src), "leave")
	if n := padBefore(fn, isReleaseTop); n != 1 {
		t.Fatalf("exit 之前该把本帧那一笔还掉，实际 %d 笔", n)
	}
	// Order is fixed too: release this frame first, then call the top-level cleanup, and only then @die runs.
	rk, dk := -1, -1
	for i, in := range fn.Body {
		if isReleaseTop(in) && rk < 0 {
			rk = i
		}
		if isDie(in) {
			dk = i
			break
		}
	}
	if !(rk >= 0 && dk > rk) {
		t.Fatalf("exit 那一处的次序不是「本帧→顶层→@die」：nef.release_top 在第 %d 条，@die 在第 %d 条", rk, dk)
	}
}

// TestEarlyExitOutOfTryPopsHandler checks that the handler record is popped when leaving a try body early.
//
// The `try { return 1 }` path does not go through a catch and therefore never reaches PopHandler - a record pointing
// at an **already abandoned frame** is left at the head of the chain. More than those 32 bytes leak: any later uncaught throw
// hits that record first, jumps into the dead frame's handler, and the program silently exits with code 0. The fix follows the
// same approach as exit cleanup: early-return paths pop their records first, from the innermost outward.
func TestEarlyExitOutOfTryPopsHandler(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"return 跳出去", `
method leaveByReturn():int {
    try {
        return 1
    } catch (c, m, at) {
        return 2
    }
}
let x:int = leaveByReturn()
console.print(x)
throw (120, "该由程序终止接手")
`, "1\nerror (120): 该由程序终止接手 (at t.nf:11:1)\n"},
		{"break 跳出去", `
method leaveByBreak():int {
    for (i:int from 0 until 1) {
        try {
            break
        } catch (c, m, at) {
            return 2
        }
    }
    return 5
}
let x:int = leaveByBreak()
console.print(x)
throw (121, "也一样")
`, "5\nerror (121): 也一样 (at t.nf:14:1)\n"},
	}
	for _, one := range cases {
		got, code := run(t, one.src)
		if got != one.want || code != 1 {
			t.Errorf("%s：得到 %q 码 %d，要 %q 码 1", one.name, got, code, one.want)
		}
	}
}

// TestNestedTryEarlyExit checks the reverse: popping records must not remove **the one that should catch this throw**.
// The inner try throws and catches; the two outer records are left for a later real throw. The inner catch finishing is
// a normal path, where PopHandler is emitted by tryStmt itself.
func TestNestedTryEarlyExit(t *testing.T) {
	got, code := run(t, `
method nested():int {
    try {
        try {
            throw (120, "里层抛")
        } catch (c1, m1, at1) {
            console.print(c1, m1)
        }
        return 1
    } catch (c2, m2, at2) {
        return 2
    }
}
console.print(nested())
`)
	if want := "120 里层抛\n1\n"; got != want || code != 0 {
		t.Fatalf("嵌套 try 的早退路不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}
