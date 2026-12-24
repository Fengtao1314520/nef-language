// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"testing"

	"neflang.org/nf/internal/ir"
)

func findIRFunc(t *testing.T, p *ir.Prog, name string) *ir.Func {
	t.Helper()
	for _, f := range p.Funcs {
		if f.Name == name {
			return f
		}
	}
	t.Fatalf("IR function %q not found", name)
	return nil
}

func padDestroyedSlots(f *ir.Func) map[ir.L]bool {
	out := map[ir.L]bool{}
	var padLbl ir.Label
	hasPad := false
	for _, in := range f.Body {
		if pa, ok := in.(*ir.PushAbandon); ok {
			padLbl = pa.Pad
			hasPad = true
			break
		}
	}
	if !hasPad {
		return out
	}
	inPad := false
	for _, in := range f.Body {
		if lbl, ok := in.(*ir.Lbl); ok && lbl.At == padLbl {
			inPad = true
			continue
		}
		if !inPad {
			continue
		}
		if cal, ok := in.(*ir.Call); ok && cal.Fn == "nef.destroy" && len(cal.Args) > 0 {
			if slot, ok := cal.Args[0].(ir.L); ok {
				out[slot] = true
			}
		}
	}
	return out
}

func TestTakeIRFieldMoveNullsSourceSlot(t *testing.T) {
	src := `
class Job { n:int }
class Holder { child:Job }
method extract(take h:Holder):Job {
    let y:Job = take h.child
    return y
}
let box:Holder = new Holder(child: new Job(n: 7))
let r:Job = extract(take box)
console.print(r.n)
`
	p := front(t, src, false)
	fn := findIRFunc(t, p, "extract")

	foundLoadThenNull := false
	for i := 0; i+1 < len(fn.Body); i++ {
		ld, ok1 := fn.Body[i].(*ir.Load)
		st, ok2 := fn.Body[i+1].(*ir.Store)
		if !ok1 || !ok2 {
			continue
		}
		k, isK := st.S.(ir.K)
		if ld.Base == st.Base && ld.Off == st.Off && isK && k == 0 {
			foundLoadThenNull = true
			break
		}
	}
	if !foundLoadThenNull {
		t.Fatalf("expected field Load immediately followed by Store 0 on take h.child:\n%s", ir.Dump(p))
	}
}

func TestTakeIRB2GuardSlotAcrossLaterArg(t *testing.T) {
	src := `
class Job { n:int }
method boom():int {
    throw (1, "boom")
}
method consume(take j:Job, n:int) {
    console.print(j.n, n)
}
method caller() {
    let a:Job = new Job(n: 1)
    consume(take a, boom())
}
caller()
`
	p := front(t, src, false)
	fn := findIRFunc(t, p, "caller")
	padSlots := padDestroyedSlots(fn)

	boomIdx, consumeIdx := -1, -1
	for i, in := range fn.Body {
		cal, ok := in.(*ir.Call)
		if !ok {
			continue
		}
		if cal.Fn == "boom" {
			boomIdx = i
		}
		if cal.Fn == "consume" {
			consumeIdx = i
		}
	}
	if boomIdx < 0 || consumeIdx < 0 || boomIdx >= consumeIdx {
		t.Fatalf("expected boom() before consume(): boom=%d consume=%d\n%s", boomIdx, consumeIdx, ir.Dump(p))
	}

	// Verify a source slot is zeroed BEFORE boom() AND a guard slot in PushAbandon is populated
	// before boom(), then zeroed between boom() and consume() (B2 -> B3 handoff).
	zeroedBeforeBoom := false
	var guardSlot ir.L
	hasGuardBeforeBoom := false
	for i := 0; i < boomIdx; i++ {
		mv, ok := fn.Body[i].(*ir.Mov)
		if !ok {
			continue
		}
		if d, ok := mv.D.(ir.L); ok {
			if k, isK := mv.S.(ir.K); isK && k == 0 && i > 0 {
				// Skip prologue zero-inits before PushAbandon.
				if padSlots[d] {
					zeroedBeforeBoom = true
				}
			}
			if _, isSrcL := mv.S.(ir.L); isSrcL && padSlots[d] {
				guardSlot = d
				hasGuardBeforeBoom = true
			}
		}
	}
	if !zeroedBeforeBoom || !hasGuardBeforeBoom {
		t.Fatalf("expected source zeroed and guard slot registered in PushAbandon before boom():\n%s", ir.Dump(p))
	}

	guardZeroedBeforeConsume := false
	for i := boomIdx + 1; i < consumeIdx; i++ {
		mv, ok := fn.Body[i].(*ir.Mov)
		if !ok {
			continue
		}
		if d, ok := mv.D.(ir.L); ok && d == guardSlot {
			if k, isK := mv.S.(ir.K); isK && k == 0 {
				guardZeroedBeforeConsume = true
				break
			}
		}
	}
	if !guardZeroedBeforeConsume {
		t.Fatalf("expected caller guard slot %v to be zeroed before calling consume() (B3):\n%s", guardSlot, ir.Dump(p))
	}
}

func TestTakeIRB3CalleeOwnsTakeParamInAbandonPad(t *testing.T) {
	src := `
class Job { n:int }
class Holder {
    x:Job
    method store(take a:Job) {
        boom()
        this.x = take a
    }
}
method boom() {
    throw (1, "boom")
}
let h:Holder = new Holder()
let j:Job = new Job(n: 5)
h.store(take j)
`
	p := front(t, src, false)
	fn := findIRFunc(t, p, "Holder.store")
	padSlots := padDestroyedSlots(fn)

	// ABI param %0 is `this`, %1 is incoming `a`.
	// Expect a distinct owned frame slot copied from %1 after PushAbandon, registered in padSlots,
	// and zeroed after boom() when `this.x = take a` executes.
	pushIdx, boomIdx := -1, -1
	for i, in := range fn.Body {
		if _, ok := in.(*ir.PushAbandon); ok && pushIdx < 0 {
			pushIdx = i
		}
		if cal, ok := in.(*ir.Call); ok && cal.Fn == "boom" {
			boomIdx = i
		}
	}
	if pushIdx < 0 || boomIdx < 0 || pushIdx >= boomIdx {
		t.Fatalf("expected PushAbandon before boom() in Holder.store:\n%s", ir.Dump(p))
	}

	var ownSlot ir.L
	copiedFromParam := false
	for i := pushIdx + 1; i < boomIdx; i++ {
		if mv, ok := fn.Body[i].(*ir.Mov); ok {
			if d, okD := mv.D.(ir.L); okD {
				if s, okS := mv.S.(ir.L); okS && s == ir.L(1) && d != ir.L(1) && padSlots[d] {
					ownSlot = d
					copiedFromParam = true
					break
				}
			}
		}
	}
	if !copiedFromParam {
		t.Fatalf("expected Holder.store to copy ABI param %%1 into a PushAbandon-owned slot before boom():\n%s", ir.Dump(p))
	}

	zeroedAfterBoom := false
	for i := boomIdx + 1; i < len(fn.Body); i++ {
		if mv, ok := fn.Body[i].(*ir.Mov); ok {
			if d, okD := mv.D.(ir.L); okD && d == ownSlot {
				if k, isK := mv.S.(ir.K); isK && k == 0 {
					zeroedAfterBoom = true
					break
				}
			}
		}
	}
	if !zeroedAfterBoom {
		t.Fatalf("expected owned param slot %v to be zeroed by 'this.x = take a':\n%s", ownSlot, ir.Dump(p))
	}
}

func TestTakeIRB4ContainerWriteGuardsAndZeroesSource(t *testing.T) {
	src := `
class Job { n:int }
method addOne() {
    let items:list<Job> = []
    let a:Job = new Job(n: 9)
    items.add(take a)
    console.print(length(items))
}
addOne()
`
	p := front(t, src, false)
	fn := findIRFunc(t, p, "addOne")
	padSlots := padDestroyedSlots(fn)

	listAddIdx := -1
	for i, in := range fn.Body {
		if cal, ok := in.(*ir.Call); ok && cal.Fn == "@list_add" {
			listAddIdx = i
			break
		}
	}
	if listAddIdx < 0 {
		t.Fatalf("expected @list_add call in addOne:\n%s", ir.Dump(p))
	}
	cal := fn.Body[listAddIdx].(*ir.Call)
	guard, ok := cal.Args[1].(ir.L)
	if !ok || !padSlots[guard] {
		t.Fatalf("expected @list_add value arg %v to be a PushAbandon-guarded slot (B4):\n%s", cal.Args[1], ir.Dump(p))
	}

	// Guard must be zeroed right after @list_add completes.
	if listAddIdx+1 >= len(fn.Body) {
		t.Fatalf("missing instruction after @list_add")
	}
	mv, ok := fn.Body[listAddIdx+1].(*ir.Mov)
	if !ok || mv.D != guard {
		t.Fatalf("expected Mov %v, 0 immediately after @list_add, got %#v:\n%s", guard, fn.Body[listAddIdx+1], ir.Dump(p))
	}
	if k, isK := mv.S.(ir.K); !isK || k != 0 {
		t.Fatalf("expected guard %v zeroed after @list_add, got %#v", guard, mv.S)
	}
}
