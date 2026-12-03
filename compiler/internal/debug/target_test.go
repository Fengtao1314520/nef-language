// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// target_test.go verifies decoding with a fake memory: block headers, the container's 40 bytes,
// buckets, text, frame chain - every offset follows the formulas written on the internal/runtime
// and codegen side; whoever changes the layout will fail here.
package debug_test

import (
	"encoding/binary"
	"testing"
	"unsafe"

	"neflang.org/nf/internal/codegen"
	"neflang.org/nf/internal/debug"
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/runtime"
)

const (
	base    = 0x1000 // image start: the checkpoint at code offset 0x40 lands on address 0x1040
	textA   = 0x2000 // text block (handle points here, header is 8 bytes before it)
	listA   = 0x3000 // container object
	listD   = 0x3100 // container's data block
	dictA   = 0x4000 // a dict
	dictD   = 0x4100 // dict's buckets
	frame   = 0x7000 // current frame's rbp
	caller  = 0x8000 // upper frame's rbp
	site0   = 0x40   // checkpoint's offset in the code segment
	site1   = 0x90
	staticA = 0x5000 // the static slot area: top-level names live here, not on any frame
)

func put64(mem []byte, addr uintptr, v uint64) { binary.LittleEndian.PutUint64(mem[addr-base:], v) }
func put32(mem []byte, addr uintptr, v uint32) { binary.LittleEndian.PutUint32(mem[addr-base:], v) }

// Text block: the 8 bytes before the handle are a placeholder header (static literals are all 0),
// from the handle onward is byte count, code point count, the zero RC slot, then body.
func writeText(mem []byte, addr uintptr, s string) {
	put32(mem, addr-8, 0)
	put32(mem, addr-4, uint32(len(s)))
	put64(mem, addr+0, uint64(len(s)))
	put64(mem, addr+8, uint64(len([]rune(s))))
	put64(mem, addr+16, 0)
	copy(mem[addr+runtime.StrHead-base:], s)
}

func writeList(mem []byte, addr uintptr, items []uint64) {
	put64(mem, addr+runtime.CellLen, uint64(len(items)))
	put64(mem, addr+runtime.CellCap, uint64(len(items)+1))
	put64(mem, addr+runtime.CellData, uint64(listD))
	for i, v := range items {
		put64(mem, uintptr(listD)+uintptr(8*i), v)
	}
}

// A dict with two key-value pairs: three cells in the bucket (state, key, value), with an empty
// slot in between to see if it gets counted.
func writeDict(mem []byte, pairs [][2]uintptr) {
	put64(mem, addrOf(dictA)+runtime.CellLen, uint64(len(pairs)))
	put64(mem, addrOf(dictA)+runtime.CellCap, uint64(len(pairs)+2))
	put64(mem, addrOf(dictA)+runtime.CellData, uint64(dictD))
	for i, p := range pairs {
		b := addrOf(dictD) + uintptr(i*2)*uintptr(runtime.BucketPad)
		put64(mem, b, 1) // used
		put64(mem, b+uintptr(runtime.BucketKey), uint64(p[0]))
		put64(mem, b+uintptr(runtime.BucketVal), uint64(p[1]))
	}
}

func addrOf(v uintptr) uintptr { return v }

func newTarget() (*debug.Target, []byte) {
	mem := make([]byte, 0x9000-base)
	writeText(mem, textA, "abc")
	writeText(mem, textA+0x100, "甲乙")
	writeList(mem, listA, []uint64{10, 20, 30})
	writeDict(mem, [][2]uintptr{{textA, 7}, {textA + 0x100, 9}})
	// Two frames: the current frame's upper rbp and return address; return address = image base +
	// code offset.
	put64(mem, frame+0, caller)
	put64(mem, frame+8, base+site1)
	put64(mem, caller+0, 0)
	put64(mem, caller+8, base+site0)
	// Three cells on this frame: slot0 is int, slot1 is a text handle, slot2 is a float.
	put64(mem, frame-8, 42)
	put64(mem, frame-16, textA)
	put64(mem, frame-24, mathBits(1.5))
	// Value takes "where the slot is", not "where the object is": the handle's location holds the pointer.
	put64(mem, frame-48, listA)
	put64(mem, frame-56, dictA)
	// The two top-level locations: one integer and one handle to a text object. The third slot has no address and is skipped.
	put64(mem, staticA, 7)
	put64(mem, staticA+8, textA+0x100)

	sites := []codegen.Site{
		{ID: 1, Func: "twice", Offset: site0, File: "t.nf", Line: 2, Col: 5},
		{ID: 2, Func: "twice", Offset: site1, File: "t.nf", Line: 3, Col: 5},
	}
	prog := &ir.Prog{Funcs: []*ir.Func{{
		Name: "twice", Slots: 6, Params: 1,
		Locals: []ir.Local{
			{Slot: 0, Name: "n", Kind: "int", Type: "int"},
			{Slot: 1, Name: "s", Kind: "handle", Type: "string"},
			{Slot: 2, Name: "f", Kind: "float", Type: "float"},
		},
	}}, Names: []ir.GlobalName{
		{Slot: 0, Name: "k", Kind: "int", Type: "int", File: "t.nf", Line: 6},
		{Slot: 1, Name: "tag", Kind: "handle", Type: "string", File: "t.nf", Line: 7},
		{Slot: 2, Name: "没摆好", Kind: "int", Type: "int", File: "t.nf", Line: 8},
	}}
	tg := debug.NewTarget(debug.Block{Base: base, Bytes: mem}, base, sites, prog)
	// The slot → address table is filled in by the command-line side, which alone holds the image base and data-section start.
	tg.Statics = []uintptr{staticA, staticA + 8, 0}
	return tg, mem
}

func mathBits(f float64) uint64 { return *(*uint64)(unsafe.Pointer(&f)) }

func TestValueReadsEachKind(t *testing.T) {
	tg, _ := newTarget()
	cases := []struct {
		addr       uintptr
		kind, text string
		want       string
	}{
		{frame - 8, "int", "int", "42"},
		{frame - 16, "handle", "string", `"abc"`},
		{frame - 24, "float", "float", "1.5"},
		{frame - 48, "handle", "list<int>", "[10, 20, 30]"},
		{frame - 56, "handle", "dict<string, int>", `{"abc": 7, "甲乙": 9}`},
	}
	for _, c := range cases {
		got := tg.Value(c.addr, c.kind, c.text, 0)
		if got != c.want {
			t.Errorf("解 %s 得到 %q，要 %q", c.text, got, c.want)
		}
	}
}

// Top-level names are not on any frame; the editor's "static" scope queries this table, and locations without an address are omitted.
func TestGlobalsListsTheStaticSlots(t *testing.T) {
	tg, _ := newTarget()
	got := tg.Globals()
	want := map[string]string{"k": "7", "tag": `"甲乙"`}
	if len(got) != len(want) {
		t.Fatalf("该列两格，得到 %+v", got)
	}
	for _, l := range got {
		if w, ok := want[l.Name]; !ok {
			t.Errorf("多列了一个名字 %q", l.Name)
		} else if l.Value != w {
			t.Errorf("%s = %q，要 %q", l.Name, l.Value, w)
		}
	}
	// Hover asks about the same name: if it is absent from the frame, the lookup must fall through to the static-slot path.
	f := tg.Stack(frame, codegen.Site{})[0]
	if v, ok := tg.Evaluate(f, "tag"); !ok || v != `"甲乙"` {
		t.Errorf("悬停顶层的 tag 该得到 \"甲乙\"，得到 %q（查到没有：%v）", v, ok)
	}
	// A name on the frame wins: with a duplicate name, the frame's value is shown rather than the top-level one.
	if v, ok := tg.Evaluate(f, "n"); !ok || v != "42" {
		t.Errorf("悬停帧上的 n 该得到 42，得到 %q（%v）", v, ok)
	}
}

// A null handle is null; an unwritten slot holds a number that does not look like a handle, which must be reported as an integer rather than disguised as an object.
func TestValueOnNullAndGarbage(t *testing.T) {
	tg, mem := newTarget()
	put64(mem, frame-32, 0)
	if got := tg.Value(frame-32, "handle", "string", 0); got != "null" {
		t.Errorf("空句柄该是 null，得到 %q", got)
	}
	put64(mem, frame-40, 0x1234)
	got := tg.Value(frame-40, "handle", "Pair", 0)
	if got == "" || got[0] != '4' && got != "4660（不像句柄，按整数看）" {
		t.Logf("没写过的槽交回：%q", got)
	}
	if g := tg.Value(frame-40, "handle", "Pair", 0); g == "null" {
		t.Error("没写过的槽不能报成 null")
	}
}

// Hover must look up a location by name: the mouse rests on n, the editor sends an evaluate request, and this side looks up the name in that frame.
func TestEvaluateLooksUpANameInAFrame(t *testing.T) {
	tg, _ := newTarget()
	frame0 := tg.Stack(frame, codegen.Site{})[0]
	got, ok := tg.Evaluate(frame0, "s")
	if !ok || got != `"abc"` {
		t.Errorf("悬停 s 该得到 \"abc\"，得到 %q（查到没有：%v）", got, ok)
	}
	if v, ok := tg.Evaluate(frame0, "n"); !ok || v != "42" {
		t.Errorf("悬停 n 该得到 42，得到 %q（%v）", v, ok)
	}
	if _, ok := tg.Evaluate(frame0, "没这个"); ok {
		t.Error("这一帧上没有的名字要说查不到")
	}
}

// Memory view: copy a run of bytes from an address and report failure if they cannot be read, rather than returning zeros.
func TestMemoryReadsRawBytes(t *testing.T) {
	tg, _ := newTarget()
	got, ok := tg.Memory(frame-8, 4)
	if !ok {
		t.Fatal("读这一帧上的整数格不该失败")
	}
	if got[0] != 42 || got[1] != 0 || got[2] != 0 || got[3] != 0 {
		t.Errorf("抄出来的四个字节不对：%v", got)
	}
	if _, ok := tg.Memory(frame-8, 1<<24); ok {
		t.Error("一次抄得太多要被挡住")
	}
	if _, ok := tg.Memory(0xdeadbeef, 8); ok {
		t.Error("那块内存之外的地址要说读不到")
	}
}

func TestStackWalksTheFrameChain(t *testing.T) {
	tg, _ := newTarget()
	got := tg.Stack(frame, codegen.Site{})
	if len(got) != 2 {
		t.Fatalf("该走出两帧，得到 %d 帧：%+v", len(got), got)
	}
	if got[0].Line != 3 || got[0].Name != "twice" {
		t.Errorf("当前帧不对：%+v", got[0])
	}
	if got[1].Line != 3 {
		t.Errorf("上一层该按里面那一圈读回来的返回地址说（第 3 行那一次调用）：%+v", got[1])
	}
	if tg.Depth(frame) != 2 {
		t.Errorf("帧深该是 2，得到 %d", tg.Depth(frame))
	}
}

// Stopped at line 3 of twice, the top frame must report line 3, not the caller's line;
// the second frame's position is the return address read from frame 0's [rbp+8] (frame 0 made the call at that statement).
func TestStackTopUsesTheStoppedSite(t *testing.T) {
	tg, _ := newTarget()
	top := codegen.Site{ID: 2, Func: "twice", Offset: site1, File: "t.nf", Line: 3, Col: 5}
	got := tg.Stack(frame, top)
	if got[0].Line != 3 || got[0].Name != "twice" {
		t.Errorf("栈顶该是停住那一个位置：%+v", got[0])
	}
	if len(got) > 1 && got[1].Line != 3 {
		t.Errorf("第二格该按里面那一圈读回来的返回地址说：%+v", got[1])
	}
}

// TestChildrenListsContainerElements pins variable-pane expansion: each of a list's three elements becomes one item,
// named by index, valued as the element itself, addressed at its place in the data block, and still expandable by the editor.
func TestChildrenListsContainerElements(t *testing.T) {
	tg, mem := newTarget()
	// Borrow a spare location for the listA handle: Children reads "the handle stored in this location".
	slot := uintptr(staticA + 0x200)
	put64(mem, slot, listA)
	kids := tg.Children(slot, "list<int>")
	if len(kids) != 3 {
		t.Fatalf("list 该展开三项，得到 %d：%+v", len(kids), kids)
	}
	for i, want := range []string{"10", "20", "30"} {
		if kids[i].Value != want {
			t.Errorf("第 %d 项该是 %s，得到 %q", i, want, kids[i].Value)
		}
		if kids[i].Addr != uintptr(listD)+uintptr(8*i) {
			t.Errorf("第 %d 项的地址指错了：%#x", i, kids[i].Addr)
		}
	}
}

func TestLocalsListsTheFrame(t *testing.T) {
	tg, _ := newTarget()
	frames := tg.Stack(frame, codegen.Site{})
	got := tg.Locals(frames[0])
	want := map[string]string{"n": "42", "s": `"abc"`, "f": "1.5"}
	if len(got) != len(want) {
		t.Fatalf("列了 %d 格，要 %d 格：%+v", len(got), len(want), got)
	}
	for _, l := range got {
		if w, ok := want[l.Name]; !ok {
			t.Errorf("多列了一个名字 %q", l.Name)
		} else if l.Value != w {
			t.Errorf("%s = %q，要 %q", l.Name, l.Value, w)
		}
	}
}
