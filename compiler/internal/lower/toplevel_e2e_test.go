// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// toplevel_e2e_test.go verifies "where destruction happens at the top level".
//
// Top-level names live in **static slots**, not frame slots: a function in this file may be called
// from another file's top level, long after this file's top level has finished, and the slot must
// still be readable. So the end of this layer is not "the last line of this file" but "the whole
// program has finished" - registered in nef.main after all nef.top.* calls and before @exit.
// Two tests check each end: the IR one checks "where it is placed and who does not register", and the run-time one checks "the lifetime is long enough".

package lower_test

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/exetest"
	"neflang.org/nf/internal/ir"
)

// destroyAt lists which slot each nef.destroy in this function releases and returns the position of @exit in the list.
func destroyAt(fn *ir.Func) (slots []string, exit, lastTop int) {
	exit, lastTop = -1, -1
	for i, in := range fn.Body {
		c, ok := in.(*ir.Call)
		if !ok {
			continue
		}
		switch {
		case c.Fn == "nef.destroy":
			slots = append(slots, c.Args[0].String())
		case c.Fn == "@exit":
			exit = i
		case strings.HasPrefix(c.Fn, "nef.top."):
			lastTop = i
		}
	}
	return
}

// TestTopLevelDestroysAtProgramEnd checks the registrations in the IR.
//
// Static slot numbers follow declaration order: kept=@0, xs=@1, given=@2, while the args slot comes
// after all files' top-level names, so it is @3. Three registrations are expected: xs (a freshly
// created block), given (handed to take, which did not take it away - see below), and args (the rule
// treats it as a `let` at the entry file's top level). The one that must stay out is kept, an
// `export shared` name, which the rule explicitly excludes from destruction.
// The given entry is the relaxed half: having been handed over does not mean it is no longer mine -
// **the parameter did not keep the value inside its own function** (no return, field write, container
// insert, or further handover), so after the callee nobody holds the block and this slot is still the
// holder (`Facts.Consumed`). Conversely, if the callee takes it away, there is no registration, even
// at the cost of a leak (the "handed to a taking-over function" case in heap_e2e_test.go checks that side).
// Release order is the reverse of registration: given, xs, args (args was registered first, so it is released last).
//
// That code is its own `nef.release_top` rather than inline in nef.main: `exit` can be called at
// place callable from anywhere.
func TestTopLevelDestroysAtProgramEnd(t *testing.T) {
	p := progOf(t, `
class Bag {
    n:int
}
method take(b:Bag) {
}
export shared kept:list<string> = ["甲"]
let xs:list<int> = [1, 2]
let given:Bag = new Bag(n: 3)
take(given)
for (i:int from 0 until 2) {
    let perLoop:list<int> = [i]
}
console.print(length(xs), length(kept))
`)
	main := findFn(p, "nef.main")
	if main == nil {
		t.Fatal("nef.main 没排出来")
	}
	release := findFn(p, "nef.release_top")
	if release == nil {
		t.Fatal("nef.release_top 没排出来")
	}
	slots, _, _ := destroyAt(release)
	if strings.Join(slots, " ") != "@2 @1 @3" {
		t.Fatalf("程序尽头那份记录不对：%v（要 @2 @1 @3：只有 shared 的 @0 不许进来）", slots)
	}
	if _, _, _ = destroyAt(main); len(main.Body) == 0 {
		t.Fatal("nef.main is empty")
	}
	// nef.main should have no loose destructions left: that section is gathered into nef.release_top
	_, _, lastTop := destroyAt(main)
	for _, in := range main.Body {
		if c, ok := in.(*ir.Call); ok && c.Fn == "nef.destroy" {
			t.Fatalf("nef.main 里散着一笔析构 %v——尽头那一段应该在 nef.release_top 里", c.Args[0])
		}
	}
	call := -1
	exit := -1
	for i, in := range main.Body {
		if c, ok := in.(*ir.Call); ok && c.Fn == "@exit" {
			exit = i
			break
		}
	}
	if exit < 0 {
		t.Fatal("nef.main 里没有 @exit")
	}
	for i := 0; i < exit; i++ {
		if c, ok := main.Body[i].(*ir.Call); ok && c.Fn == "nef.release_top" {
			call = i
		}
	}
	if call < 0 {
		t.Fatal("nef.main 没叫 nef.release_top")
	}
	if !(lastTop < call && call < exit) {
		t.Fatalf("nef.release_top 要排在各文件顶层都调完、@exit 之前：最后一调 %d、叫它 %d、@exit %d", lastTop, call, exit)
	}

	// A slot in a top-level loop body is a frame slot: it belongs to this layer and is released each round,
	// never saved up until program end. This is a verified constraint - classifying by "is the frame
	// and over and faulting on the spot at run time.
	tfn := findFn(p, "nef.top.t.nf")
	if tfn == nil {
		t.Fatal("nef.top.t.nf 没排出来")
	}
	loopSlots, _, _ := destroyAt(tfn)
	uniq := map[string]bool{}
	for _, s := range loopSlots {
		if !strings.HasPrefix(s, "%") {
			t.Fatalf("顶层循环体里那一号应作为帧槽在本帧还掉，实际还的是 %s", s)
		}
		uniq[s] = true
	}
	// Two entries are expected: one release per round plus one end-of-frame cleanup record (the frame
	// ignores a null handle, so the repeated release has no cost and no error.
	if len(uniq) != 1 {
		t.Fatalf("循环体里只有一个号，本帧还的位置该只有一格，实际 %v", loopSlots)
	}
}

// TestTopLevelStaticSlotOutlivesItsFile is the run-time control: stock.nf's top level builds a list
// and its own function is called from the entry file's top level - at that moment stock's top level
// destroyed block. Both sources are in testdata/toplevel.
func TestTopLevelStaticSlotOutlivesItsFile(t *testing.T) {
	r := exetest.Run(t, buildFiles(t,
		srcFile{"main.nf", "../../testdata/toplevel/main.nf"},
		srcFile{"stock.nf", "../../testdata/toplevel/stock.nf"},
	), "toplevel.exe")
	want := "3 甲乙丙 3\n"
	if r.Stdout != want || r.Code != 0 {
		t.Fatalf("顶层那一号没活到程序尽头：\n got %q 码 %d\nwant %q", r.Stdout, r.Code, want)
	}
}
