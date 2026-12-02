// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// abandon_e2e_test.go covers the release logic for intermediate frames crossed by a throw.
//
// A throw walks outward from the frame that wrote throw until the catch block: handles registered
// in the current frame are released before @throw; without cross-frame handling, handles
// registered in intermediate frames are never released, and those registered in the catch block's
// own try body are likewise never released.
// Leaks are in whole-block units, manifesting as steadily growing per-round heap usage in the
// "throw across two frames" case in heap_e2e_test.go.
//
// The mechanism attaches in-frame cleanup records to the handler chain: a frame that registered
// handles appends one at the start (@push_abandon); when @throw_walk reaches it, it jumps into
// that frame's tail cleanup code, and after release completes calls @throw_walk to continue
// outward.
// Both sides must be pinned: no missed releases, and **no extra releases** - the names the catch
// block still reads must remain valid.

package lower_test

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/ir"
)

// crossSrc is three frames: top catches, middle is the intermediate frame (registered one
// handle), deep writes throw.
// All three frames hold objects; the held that the catch block reads is declared outside the try
// - none of it may be released.
const crossSrc = `
method deep(n:int) {
    throw (130, "从最里头抛")
}

method middle(n:int):int {
    let mid:list<int> = [n, n]
    deep(n)
    return length(mid)
}

method top(n:int):int {
    let held:list<int> = [1, 2, 3]
    try {
        let inner:list<int> = [n]
        let walked:int = middle(n)
        return walked + length(inner) + length(held)
    } catch (code, msg, at) {
        console.print(code, msg, length(held))
        return 0 - code
    }
}

console.print(top(7))
`

// TestCrossFrameThrowReleasesMiddleFrames is the end-to-end case: registrations in the
// intermediate frame and the catch block's level are all released, while handles declared outside
// the try are still readable in the catch block - releasing them would destroy objects still in
// use.
func TestCrossFrameThrowReleasesMiddleFrames(t *testing.T) {
	got, code := run(t, crossSrc)
	if want := "130 从最里头抛 3\n-130\n"; got != want || code != 0 {
		t.Fatalf("cross-frame throw trip is wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestCrossFrameThrowPadsChainBalance checks the handler chain's release pairing: throwing
// outward again from a catch block, each layer releases its own; the catch block can read handles
// registered in the outer try body (it has been walked once by the inner throw, and the slot
// being zeroed is the correct state).
func TestCrossFrameThrowPadsChainBalance(t *testing.T) {
	got, code := run(t, `
method boom(n:int) {
    let xs:list<int> = [n]
    throw (134, "跨帧嵌套")
}
method outer(n:int):int {
    let a:list<int> = [1]
    try {
        let b:list<int> = [2, 3]
        try {
            let c:list<int> = [3]
            boom(n)
        } catch (c1, m1, at1) {
            console.print(c1, m1, length(b))
            throw (c1, m1)
        }
    } catch (c2, m2, at2) {
        console.print(c2, m2, length(a))
        return length(a)
    }
    return 0
}
console.print(outer(9))
`)
	if want := "134 跨帧嵌套 2\n134 跨帧嵌套 1\n1\n"; got != want || code != 0 {
		t.Fatalf("接住块里再往外抛这一趟不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestCaughtThrowKeepsChainForLaterOne pins this: after the catch block finishes and the frame exits
// through Ret, the handler chain must be clean. If the mark is not removed, a later uncaught throw
// process exits 0. The catch-block path once had the same problem; this case covers the frame cleanup record path.
func TestCaughtThrowKeepsChainForLaterOne(t *testing.T) {
	got, code := run(t, `
method deep(n:int) {
    throw (131, "中间帧抛")
}
method middle(n:int):int {
    let mid:list<int> = [n]
    deep(n)
    return length(mid)
}
method caught():int {
    try {
        return middle(1)
    } catch (c, m, at) {
        return 0 - c
    }
}
let x:int = caught()
console.print(x)
throw (132, "这一趟没人接")
`)
	if want := "-131\nerror (132): 这一趟没人接 (at t.nf:19:1)\n"; got != want || code != 1 {
		t.Fatalf("接住之后再抛不对：\n got %q 码 %d\nwant %q 码 1", got, code, want)
	}
}

// TestUncaughtThrowStillReleasesFrames covers an extra effect of that mechanism: the uncaught path
// also walks the chain head frame by frame, with all intermediate frames released before the "error"
// container installed in a layer is destroyed" does not depend on whether a catch block exists.
func TestUncaughtThrowStillReleasesFrames(t *testing.T) {
	got, code := run(t, `
class Row {
    kids:list<int>
}
method deep(n:int) {
    throw (135, "没人接")
}
method middle(n:int) {
    let r:Row = new Row(kids: [n, n, n])
    deep(n)
}
middle(2)
`)
	if want := "error (135): 没人接 (at t.nf:6:5)\n" +
		"    t.nf:6:5 deep\n    t.nf:10:5 middle\n    t.nf:12:1 t.nf\n"; got != want || code != 1 {
		t.Fatalf("没人接那一条不对：\n got %q 码 %d\nwant %q 码 1", got, code, want)
	}
}

// TestThrowIntoUntakenBranch pins the slot zeroed at entry: a branch never taken may still have
// if a stale value from an earlier call remained in that slot, the release would treat an invalid value as a handle.
func TestThrowIntoUntakenBranch(t *testing.T) {
	got, code := run(t, `
method risky(n:int):int {
    if (n > 1000) {
        let far:list<int> = [n]
        return length(far)
    }
    throw (136, "没走到那一支")
    return 0
}
let total:int = 0
for (i:int from 0 until 5) {
    try {
        total = total + risky(i)
    } catch (c, m, at) {
        total = total + c
    }
}
console.print(total)
`)
	if want := "680\n"; got != want || code != 0 {
		t.Fatalf("没走到的那一支：\n got %q 码 %d\nwant %q", got, code, want)
	}
	// On the IR side: entry first zeroes the registration slot, and the frame cleanup record is installed right after
	fn := findFn(progOf(t, `
method risky(n:int):int {
    let far:list<int> = [n]
    throw (136, "没走到那一支")
    return 0
}
console.print(risky(1))
`), "risky")
	if len(fn.Body) < 2 {
		t.Fatal("risky 的frame is empty")
	}
	mv, ok := fn.Body[0].(*ir.Mov)
	if !ok || mv.S != ir.K(0) {
		t.Fatalf("开场第一条该是把登记槽位抹成 0，实际 %s", fn.Body[0])
	}
	if _, ok := fn.Body[1].(*ir.PushAbandon); !ok {
		t.Fatalf("抹完零就该挂帧内清理记录，实际 %s", fn.Body[1])
	}
}

// findPad returns the start index in f.Body of the frame-tail cleanup section (it finds the Lbl matching the Pad label of the mark record).
func findPad(f *ir.Func) (int, ir.Label) {
	var pad ir.Label
	found := false
	for _, in := range f.Body {
		if pa, ok := in.(*ir.PushAbandon); ok {
			pad, found = pa.Pad, true
			break
		}
	}
	if !found {
		return -1, 0
	}
	for i, in := range f.Body {
		if l, ok := in.(*ir.Lbl); ok && l.At == pad {
			return i, pad
		}
	}
	return -1, pad
}

// TestAbandonPadShape pins the shape of that IR section: frame-tail cleanup code (release in reverse
// PopHandler is emitted by tryStmt itself and is outside this case.
func TestAbandonPadShape(t *testing.T) {
	p := progOf(t, crossSrc)
	for _, name := range []string{"middle", "top"} {
		f := findFn(p, name)
		if f == nil {
			t.Fatalf("%s 没排出来", name)
		}
		at, _ := findPad(f)
		if at < 0 {
			t.Fatalf("%s 没挂帧内清理记录（登记过东西的帧都要挂）", name)
		}
		last := f.Body[len(f.Body)-1]
		c, ok := last.(*ir.Call)
		if !ok || c.Fn != "@throw_walk" {
			t.Fatalf("%s 清理段的收尾不是叫 @throw_walk：%s", name, last)
		}
		n := 0
		for _, in := range f.Body[at+1:] {
			if x, ok := in.(*ir.Call); ok && x.Fn == "nef.destroy" {
				n++
			}
		}
		if n == 0 {
			t.Fatalf("%s 清理段里一笔都没还", name)
		}
	}
	// A frame that never registered a handle emits no mark: deep has one throw and no registered block
	if f := findFn(p, "deep"); f != nil {
		if at, _ := findPad(f); at >= 0 {
			t.Fatalf("deep 没登记过任何东西，不该挂帧内清理记录")
		}
	}
	// The mark before each Ret: middle and top each have one return
	for _, name := range []string{"middle", "top"} {
		f := findFn(p, name)
		for i, in := range f.Body {
			if _, isRet := in.(*ir.Ret); !isRet {
				continue
			}
			if i == 0 {
				t.Fatalf("%s 第一帧就是 Ret？", name)
			}
			// The cleanup section goes last in the frame, and the instruction before Ret must pop the mark (PopHandler)
			if _, ok := f.Body[i-1].(*ir.PopHandler); !ok {
				t.Fatalf("%s 第 %d 条是 Ret，前一条不是摘标记：%s", name, i, f.Body[i-1])
			}
		}
	}
}

// TestAbandonRecordLivesInFrame pins that the record is **allocated in a frame slot**, not on the
// heap: no heap allocation happens before the mark instruction, and the Rec handed to the mark is
// the highest-numbered of five consecutive slots. At run time the walker goes up five slots from
// the frame cleanup record would read slots used for something else.
func TestAbandonRecordLivesInFrame(t *testing.T) {
	p := progOf(t, crossSrc)
	f := findFn(p, "middle")
	if f == nil {
		t.Fatal("middle 没排出来")
	}
	if len(f.Body) < 2 {
		t.Fatal("middle 的frame is empty")
	}
	pa, ok := f.Body[1].(*ir.PushAbandon)
	if !ok {
		t.Fatalf("抹完零第二条该是挂标记，实际 %s", f.Body[1])
	}
	if int(pa.Rec)+1 != f.Slots {
		t.Fatalf("那五格该排在帧的最后（Rec=%d，帧槽 %d 格）", pa.Rec, f.Slots)
	}
	for _, in := range f.Body[:2] {
		if c, ok := in.(*ir.Call); ok && c.Fn == "@alloc" {
			t.Fatalf("挂标记之前不该向堆要东西：%s", in)
		}
	}
}

// TestAbandonPadReleasesEveryFrameOnce verifies the same thing with heap usage: three frames each
// heap usage at its starting level.
func TestAbandonPadReleasesEveryFrameOnce(t *testing.T) {
	const src = `
method deep(n:int) {
    throw (130, "从最里头抛")
}
method middle(n:int):int {
    let mid:list<int> = [n, n]
    let s:string = "甲" + "乙"
    deep(n)
    return length(mid)
}
method top(n:int):int {
    let held:list<int> = [1, 2, 3]
    try {
        let inner:dict<string, int> = {"甲": n}
        let walked:int = middle(n)
        return walked + length(inner) + length(held)
    } catch (code, msg, at) {
        return 0 - code + length(held)
    }
}
let total:int = 0
for (i:int from 0 until 20000) {
    total = total + top(i)
}
console.print(total)
`
	out, used := runHeap(t, src)
	// Each round: 0 - 130 + length(held) = -127, over 20,000 rounds
	if strings.TrimSpace(strings.Split(out, "\n")[0]) != "-2540000" {
		t.Fatalf("数不对：%q", out)
	}
	if used > 1<<20 {
		t.Fatalf("每圈抛一次、跨两帧接住，堆用量不该超过最初那一块：%d 字节", used)
	}
}
