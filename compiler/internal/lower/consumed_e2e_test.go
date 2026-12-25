// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// consumed_e2e_test.go covers the "did the receiving side keep it" half of the hand-out ledger
// rules.
//
// Previously "a value was handed out" was never registered, so each round leaked a whole block
// (measured 88 bytes/round).
// The current criterion has two layers: arguments are read-only borrows, so parameters of
// user-written functions and methods no longer take the copy from the caller; the name does not
// become invalid, and the source position is still released by the caller's frame. Only five
// positions take over - handing to a name, writing into a `class` field, writing into a container
// position, boxing, and `return` to the position that catches it - after these five, the source
// position must not release one extra time.
// Two holders releasing the same block equals wrongly destroying the other's memory, so
// registration errs on the conservative side.
//
// Both ends must be covered: after release, the program result is still correct (the leak side is
// measured by heap_e2e_test.go's per-round growth table); and the **no double release** side can
// only be verified by actual runs - destroying a block held by someone else shows up as numeric
// errors after dozens of rounds or an immediate segfault.

package lower_test

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/ir"
)

// dropCallee only reads the length, does not take it.
const dropCallee = `
method use(xs:list<int>):int {
    return length(xs)
}
`

// destroyedSlots returns the set of positions released by each nef.destroy in this function
// (static slots written as @N).
func destroyedSlots(fn *ir.Func) map[string]bool {
	out := map[string]bool{}
	for _, in := range fn.Body {
		if c, ok := in.(*ir.Call); ok && c.Fn == "nef.destroy" {
			out[c.Args[0].String()] = true
		}
	}
	return out
}

// TestConsumedArgFreedByCaller is the minimal case: the top level hands a static slot to a
// function that does not take it; this release should appear in the record at the end of the
// program (handed out ≠ not my job to release). The release position is in `nef.release_top` -
// top-level names live in static slots.
// Static slot numbering: acc=@0, the entry top-level args=@1 (the rule counts it as a `let` in
// the entry top level).
func TestConsumedArgFreedByCaller(t *testing.T) {
	src := dropCallee + `
let acc:list<int> = [1, 2, 3]
console.print(use(acc))
`
	got, code := run(t, src)
	if want := "3\n"; got != want || code != 0 {
		t.Fatalf("after handing to a function that does not take it, even the numbers are wrong:\n got %q code %d\nwant %q", got, code, want)
	}
	slots := destroyedSlots(findFn(progOf(t, src), releaseName))
	if !slots["@0"] {
		t.Fatalf("acc (@0) should be returned at the end of the program, the end record is %v", keys(slots))
	}
}

// TestAnonymousArgFreedAtCallSite covers the **nameless** half: `use([1, 2, 3])`,
// `count("a" + "b")`, `hold(new Bag(n: i))` - a block freshly created by an expression, with no
// second holder besides the call-site position register, and the callee does not take it, so the
// call layer registers it and releases it at the block tail (this family previously leaked whole
// blocks).
func TestAnonymousArgFreedAtCallSite(t *testing.T) {
	src := `
class Bag {
    n:int
}
method use(xs:list<int>):int {
    return length(xs)
}
method count(s:string):int {
    return length(s)
}
method hold(b:Bag) {
}
let total:int = 0
for (i:int from 0 until 2000) {
    total = total + use([i, i, i]) + count("甲" + "乙")
    hold(new Bag(n: i))
}
console.print(total)
`
	// 3 + 2 = 5 per round
	out, used := runHeap(t, src)
	if strings.TrimSpace(out) != "10000" {
		t.Fatalf("没名字的新造一块跑两千圈数不对：%q", out)
	}
	if used > 1<<20 {
		t.Fatalf("交出去的三处都该有持有者，两千圈不该涨出最初那一块：%d 字节", used)
	}
	// On the IR side, the slot at the call site is the only holder at this layer (the same path may be
	// taken three times - exit-cleanup code, end of body, and the frame cleanup record - and each release zeroes the slot, so the count is of slots, not of releases).
	top := findFn(progOf(t, `
method use(xs:list<int>):int {
    return length(xs)
}
let total:int = 0
total = total + use([1, 2])
console.print(total)
`), "nef.top.t.nf")
	if got := keys(destroyedSlots(top)); len(got) != 1 || got[0][0] != '%' {
		t.Fatalf("调用点那个位置该是本层唯一的持有者，实际还的是 %v", got)
	}
}

// TestAnonymousArgKeptFreedAtReceiver covers the other side of the handover rule: a block freshly
// created by an expression is taken in by a container, then taken out and handed to a name ⇒ the
// creation site must not release it on the spot (that would be too early), while the `got` slot is
// registered as holder and released at end of body.
// Both ends are pinned: output stays correct (an early release would read a destroyed block), and the
// end-of-body release is present. The old "callee returns the argument unchanged" line no longer
// `thread.start`, are covered elsewhere.
func TestAnonymousArgKeptFreedAtReceiver(t *testing.T) {
	src := `
let total:int = 0
for (i:int from 0 until 500) {
    let bag:list<list<int>> = []
    bag.add([i, i])
    let got:list<int> = bag.remove_at(0)
    total = total + length(got) + got[0]
}
console.print(total)
`
	// 2 + i per round: 500×2 + (0+1+...+499) = 1,000 + 124,750
	got, code := run(t, src)
	if want := "125750\n"; got != want || code != 0 {
		t.Fatalf("被调方带走的写法被多还了一笔：\n got %q 码 %d\nwant %q", got, code, want)
	}
	if n := destroysIn(findFn(progOf(t, src), "nef.top.t.nf")); n == 0 {
		t.Fatalf("转手回来那个位置该在块尾还掉，实际一笔没有")
	}
}

// keys flattens a map's keys into a slice to make the error shorter.
func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// destroysIn counts how many nef.destroy releases are in this one function.
func destroysIn(fn *ir.Func) int {
	n := 0
	for _, in := range fn.Body {
		if c, ok := in.(*ir.Call); ok && c.Fn == "nef.destroy" {
			n++
		}
	}
	return n
}

// TestKeptArgNotFreedByCaller checks the reverse: after a value is handed over, the source slot must
// never release it again - writing it into a container slot, a class field, a thread's entry point,
// or a box are all taking-over slots, and the block then has another source (or is unowned, which
// would be a leak, not an error). Every section states which slots **should** be released: they are
// holders themselves, and releasing them destroys the block in their slot, so the handed-in slot must never release a second time.
//
// The old "argument handed to a user function and kept by the callee" cases no longer hold:
// a system-handle parameter and `thread.start`'s second argument, and this uses the latter.
func TestKeptArgNotFreedByCaller(t *testing.T) {
	cases := []struct {
		name string
		src  string
		// denied is this section's source slot (it must not appear in the final list)
		denied string
		// extra lists the slot numbers that **should** be released in this section, written out so a drift in static slot numbering is noticed.
		extra []string
		want  string
	}{
		{"写进容器那一个位置", `
let acc:list<int> = [9]
let outer:list<list<int>> = []
outer.add(take acc)
console.print(length(outer[0]))
`, "@0", []string{"@1"}, "1\n"},
		{"写进 class 字段那一个位置", `
class Box {
    held:list<int>
}
let box:Box = new Box(held: [])
let acc:list<int> = [3, 4, 5]
box.held = take acc
console.print(length(box.held))
`, "@1", []string{"@0"}, "3\n"},
		{"交进另一条线程的入口", `
class Row {
    kids:list<int>
}
method work(take row:Row):int {
    return length(row.kids)
}
let r:Row = new Row(kids: [1, 2])
let t:Thread<int> = thread.start(work, take r)
console.print(t.wait())
`, "@0", nil, "2\n"},
		{"装进盒子", `
class Bag {
    n:int
}
let acc:Bag = new Bag(n: 1)
let o:object = (take acc) as object
console.print(((take o) as Bag).n)
`, "@0", nil, "1\n"},
	}
	for _, one := range cases {
		got, code := run(t, one.src)
		if strings.TrimSpace(got) != strings.TrimSpace(one.want) || code != 0 {
			t.Errorf("%s：跑出来 %q 码 %d，要 %q", one.name, got, code, one.want)
		}
		fn := findFn(progOf(t, one.src), releaseName)
		slots := destroyedSlots(fn)
		if slots[one.denied] {
			// Under Phase 2 #7 single `take`, the source slot may remain in the cleanup block as
			// long as it is explicitly zeroed right after the hand-over (making nef.destroy a no-op).
			zeroed := false
			for _, in := range fn.Body {
				if mv, ok := in.(*ir.Mov); ok && mv.D.String() == one.denied {
					if k, isK := mv.S.(ir.K); isK && int64(k) == 0 {
						zeroed = true
						break
					}
				}
			}
			if !zeroed {
				t.Errorf("%s：那一块已经交出去了，源位置 %s 既在析构列表里又没有置零，实际记录是 %v", one.name, one.denied, keys(slots))
			}
		}
		for _, s := range one.extra {
			if !slots[s] {
				t.Errorf("%s：位置 %s 本该在这一本记录里，实际是 %v", one.name, s, keys(slots))
			}
		}
	}
}

// TestConsumedMixedStress is a "thousands of rounds without crashing" stress case: three kinds of
// slot mix in one round - handing a value to a read-only-borrow function (released in this frame),
// writing a container slot (the source name becomes invalid after handing over), writing a container
// slot then taking it out for a name (released by the catching slot), and modifying it in place
// free list intact for this test to pass.
func TestConsumedMixedStress(t *testing.T) {
	src := `
class Box {
    held:list<int>
}
method use(xs:list<int>):int {
    return length(xs)
}
method grow(xs:list<int>) {
    xs.add(9)
}
method boom(xs:list<int>) {
    throw (141, "交进去的时候抛")
}
let total:int = 0
for (i:int from 0 until 3000) {
    let a:list<int> = [i]
    let b:list<int> = [i, i]
    let c:list<int> = [i, i, i]
    let e:list<int> = [i, i, i, i]
    let f:list<int> = [i, i, i, i, i]
    total = total + use(a)
    total = total + length(f)
    grow(f)
    let box:Box = new Box(held: [])
    box.held = take b
    let bag:list<list<int>> = []
    bag.add(take c)
    let got:list<int> = bag.remove_at(0)
    total = total + length(got) + length(box.held)
    try {
        boom(e)
    } catch (code, msg, at) {
        total = total + code
    }
}
console.print(total)
`
	// One round's ledger: use(a)=1, length(f)=5, length(got)=3, length(box.held)=2, code=141 ⇒ 152 per round
	if got, code := run(t, src); got != "456000\n" || code != 0 {
		t.Fatalf("混着跑三千圈不对：\n got %q 码 %d\nwant 456000\n（一圈 152＝1+5+3+2+141）", got, code)
	}
}
