// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package runtime_test

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"neflang.org/nf/internal/exetest"
	"neflang.org/nf/internal/pe"
	"neflang.org/nf/internal/runtime"
	"neflang.org/nf/internal/x64"
)

// These tests do not go through the emitter and lowering: manually constructs a snippet that
// calls the runtime routine entry, seals it as a PE and actually runs it.
// The runtime routines are the landing point for everything that follows; they must first be able
// to self-verify independently.
type drv struct {
	a     *x64.Asm
	rt    runtime.Blob
	lbl   map[string]x64.Label
	next  x64.Label
	data  []byte
	patch []pe.Patch
}

func newDrv(t *testing.T) *drv {
	t.Helper()
	d := &drv{a: x64.New(), rt: runtime.Build(), lbl: map[string]x64.Label{}, next: 1}
	for _, p := range d.rt.Parts {
		d.lbl[p.Name] = d.next
		d.next++
	}
	d.a.Push(x64.RBP)
	d.a.Mov(x64.RBP, x64.RSP)
	d.a.AddImm(x64.RSP, -0x100)
	// This driver code itself is the process entry; the real path here first asks for this
	// thread's state block (R12 is its start), otherwise the throw, print, and stack-bottom
	// positions all read unprepared memory.
	d.call("@state_init")
	return d
}

func (d *drv) label() x64.Label {
	l := d.next
	d.next++
	return l
}

func (d *drv) call(name string) { d.a.Call(d.lbl[name]) }

// addString accepts a text in the shape of "byte count + code point count + RC slot + UTF-8 bytes".
func (d *drv) addString(s string) int {
	off := len(d.data)
	var hdr [runtime.StrHead]byte
	binary.LittleEndian.PutUint64(hdr[0:], uint64(len(s)))
	binary.LittleEndian.PutUint64(hdr[8:], uint64(utf8.RuneCountInString(s)))
	d.data = append(d.data, hdr[:]...)
	d.data = append(d.data, s...)
	return off
}

func (d *drv) lea(off int, reg int) {
	at := d.a.LeaRIP(reg)
	d.patch = append(d.patch, pe.Patch{At: at, Sec: pe.SecData, Off: off})
}

// staticAddr gets the address of that position in the runtime static data into reg. What the
// test needs to read/write is the runtime's own batch (wsadata and wsaOnce are both in the static
// segment, not in each thread's state block), so the address is computed as after the driver's
// own data segment, plus the offset in the runtime data.
func (d *drv) staticAddr(t *testing.T, name string, reg int) {
	t.Helper()
	off, ok := d.rt.DataAt[name]
	if !ok {
		t.Fatalf("%s is not in the static data", name)
	}
	d.lea(len(d.data)+off, reg)
}

func (d *drv) putInt(v int64) {
	d.a.MovImm(x64.RCX, v)
	d.call("@put_int")
}

func (d *drv) putStr(s string) {
	d.lea(d.addString(s), x64.RCX)
	d.call("@put_str")
}

func (d *drv) putChar(cp int64) {
	d.a.MovImm(x64.RCX, cp)
	d.call("@put_char")
}

func (d *drv) putBool(v bool) {
	n := int64(0)
	if v {
		n = 1
	}
	d.a.MovImm(x64.RCX, n)
	d.call("@put_bool")
}

func (d *drv) nl()    { d.call("@put_nl") }
func (d *drv) space() { d.call("@put_space") }

// printOutLen prints how many bytes this thread's line buffer has accumulated (the slot in the state block, without adding a new line).
// The line-building path must expose its length to pin down "nothing is written out before a newline".
func (d *drv) printOutLen() {
	d.a.MovLoad(x64.RCX, x64.R12, runtime.StateAt("outLen"))
	d.call("@put_int")
}

// alloc calls @alloc: byte count and runtime type tag go in, the returned address comes back in rax.
func (d *drv) alloc(size, tag int64) {
	d.a.MovImm(x64.RCX, size)
	d.a.MovImm(x64.RDX, tag)
	d.call("@alloc")
}

// save stores rax into the n-th local slot of the driver frame, so it survives calls to other routines.
func (d *drv) save(n int) { d.a.MovStore(x64.RBP, int32(-8*(n+1)), x64.RAX) }

// store writes an 8-byte value to [obj(n)+disp], where obj(n) is the address in the n-th slot.
func (d *drv) store(n int, disp int32, v int64) {
	d.a.MovLoad(x64.RSI, x64.RBP, int32(-8*(n+1)))
	d.a.MovImm(x64.RDX, v)
	d.a.MovStore(x64.RSI, disp, x64.RDX)
}

func (d *drv) store8(n int, disp int32, v int64) {
	d.a.MovLoad(x64.RSI, x64.RBP, int32(-8*(n+1)))
	d.a.MovImm(x64.RDX, v)
	d.a.MovStore8(x64.RSI, disp, x64.RDX)
}

func (d *drv) loadAndPrint(n int, disp int32) {
	d.a.MovLoad(x64.RAX, x64.RBP, int32(-8*(n+1)))
	d.a.MovLoad(x64.RCX, x64.RAX, disp)
	d.call("@put_int")
	d.nl()
}

// load8AndPrint reads back one byte at a time, verifying store8's byte-wise storage.
func (d *drv) load8AndPrint(n int, disp int32) {
	d.a.MovLoad(x64.RAX, x64.RBP, int32(-8*(n+1)))
	d.a.MovZX8(x64.RCX, x64.RAX, disp)
	d.call("@put_int")
	d.nl()
}

// headerAndPrint reads the 8-byte block header before the object: disp -8 gets the runtime type tag, -4 the size.
func (d *drv) headerAndPrint(n int, disp int32) {
	d.a.MovLoad(x64.RAX, x64.RBP, int32(-8*(n+1)))
	d.a.MovZX32(x64.RCX, x64.RAX, disp)
	d.call("@put_int")
	d.nl()
}

// free releases the block in the n-th slot (@free takes a data pointer, which is exactly what the slot holds).
func (d *drv) free(n int) {
	d.a.MovLoad(x64.RCX, x64.RBP, int32(-8*(n+1)))
	d.call("@free")
}

// addrOf loads the address in the n-th slot into rax (compared immediately afterwards with sameAndPrint).
// Getting the address back and `save` storing it are two directions of the same operation; the slot holds that data pointer.
func (d *drv) addrOf(n int) { d.a.MovLoad(x64.RAX, x64.RBP, int32(-8*(n+1))) }

// sameAndPrint compares "the address in hand" (rax) with the address in the n-th slot and prints 1 or 0.
//
// The address itself changes on every run (VirtualAlloc does not pick a fixed location), so what is compared is equality, not an absolute value -
// "reuse after free" is exactly what this verifies: a returned block must be taken back unchanged by the next allocation.
// Clear with xor first, compare last, then setcc: getting this order wrong once wipes the flags just about to be checked.
func (d *drv) sameAndPrint(n int) {
	d.a.MovLoad(x64.RDX, x64.RBP, int32(-8*(n+1)))
	d.a.Xor(x64.RCX, x64.RCX)
	d.a.Cmp(x64.RAX, x64.RDX)
	d.a.Setcc(x64.E, x64.RCX)
	d.a.MovZX8Reg(x64.RCX)
	d.call("@put_int")
	d.nl()
}

// ---- small wrappers for the four list routines: handles are always kept in the n-th local slot of the driver frame ----

func (d *drv) listNew(n, tag int64) {
	d.a.MovImm(x64.RCX, n)
	d.a.MovImm(x64.RDX, tag)
	d.call("@list_new")
}

func (d *drv) listAdd(hn int, v int64) {
	d.a.MovLoad(x64.RCX, x64.RBP, int32(-8*(hn+1)))
	d.a.MovImm(x64.RDX, v)
	d.call("@list_add")
}

// listRemove deletes one element. r8 is the "how to compare for equality" mode, with the same rule as the lowering side's `keyMode`:
// 0 compares 64-bit values, 1 compares text content. This argument must be explicit - reusing a leftover value
// leaves the path taken undefined (@list_remove once compared the direction backwards, and this test only happened to pass because of a leftover r8).
func (d *drv) listRemove(hn int, v int64, mode int64) {
	d.a.MovLoad(x64.RCX, x64.RBP, int32(-8*(hn+1)))
	d.a.MovImm(x64.RDX, v)
	d.a.MovImm(x64.R8, mode)
	d.call("@list_remove")
}

// listAt takes the address of that position and stores it in the on-th local slot - reads, writes and handovers in intermediate code all go through this one address.
func (d *drv) listAt(hn int, idx int64, on int) {
	d.a.MovLoad(x64.RCX, x64.RBP, int32(-8*(hn+1)))
	d.a.MovImm(x64.RDX, idx)
	d.call("@list_at")
	d.a.MovStore(x64.RBP, int32(-8*(on+1)), x64.RAX)
}

func (d *drv) cellPrint(on int) {
	d.a.MovLoad(x64.RAX, x64.RBP, int32(-8*(on+1)))
	d.a.MovLoad(x64.RCX, x64.RAX, 0)
	d.call("@put_int")
	d.nl()
}

func (d *drv) cellSet(on int, v int64) {
	d.a.MovLoad(x64.RAX, x64.RBP, int32(-8*(on+1)))
	d.a.MovImm(x64.RDX, v)
	d.a.MovStore(x64.RAX, 0, x64.RDX)
}

// listLen reads the container's first slot: length(a) in intermediate code is exactly this Load, no separate routine.
func (d *drv) listLen(hn int) {
	d.a.MovLoad(x64.RAX, x64.RBP, int32(-8*(hn+1)))
	d.a.MovLoad(x64.RCX, x64.RAX, 0)
	d.call("@put_int")
	d.nl()
}

// finish appends the whole runtime blob, translates its internal fixups, then links it into a PE.
func (d *drv) finish(t *testing.T, exitCode int64) []byte {
	t.Helper()
	d.a.MovImm(x64.RCX, exitCode)
	d.call("@exit")

	base := d.a.PC()
	for i, p := range d.rt.Parts {
		d.a.Mark(d.lbl[p.Name])
		end := len(d.rt.Code)
		if i+1 < len(d.rt.Parts) {
			end = d.rt.Parts[i+1].Off
		}
		d.a.Append(d.rt.Code[p.Off:end])
	}
	for _, p := range d.rt.Parts {
		for _, r := range p.Refs {
			patch := pe.Patch{At: base + r.At}
			switch r.Kind {
			case runtime.RefData:
				patch.Sec = pe.SecData
				patch.Off = len(d.data) + d.rt.DataAt[r.Name]
			case runtime.RefIAT:
				patch.Sec = pe.SecIAT
				patch.Off = r.Off
			case runtime.RefRoutine:
				continue
			default:
				t.Fatalf("未知的引用种类 %d", r.Kind)
			}
			d.patch = append(d.patch, patch)
		}
	}
	code, err := d.a.Finish()
	if err != nil {
		t.Fatalf("驱动代码没落出来：%v", err)
	}
	data := append(append([]byte{}, d.data...), d.rt.Data...)
	imports := make([]pe.Import, 0, len(d.rt.Imports))
	for _, imp := range d.rt.Imports {
		imports = append(imports, pe.Import{DLL: imp.DLL, Name: imp.Name})
	}
	exe, err := pe.Build(pe.Layout{
		Code:    code,
		Data:    data,
		Entry:   0,
		Imports: imports,
		Patches: d.patch,
	})
	if err != nil {
		t.Fatalf("PE 没装起来：%v", err)
	}
	return exe
}

// run actually executes the build and returns standard output and the exit code. The linking and running part is shared (internal/exetest).
func run(t *testing.T, exe []byte) (string, int) {
	t.Helper()
	r := exetest.Run(t, exe, "rt.exe")
	return r.Stdout, r.Code
}

func TestPutInt(t *testing.T) {
	vals := []int64{0, 1, 9, 10, 42, -7, 999, 1000, math.MaxInt64, math.MinInt64, -1, -1000000}
	d := newDrv(t)
	for _, v := range vals {
		d.putInt(v)
		d.nl()
	}
	got, _ := run(t, d.finish(t, 0))
	var want bytes.Buffer
	for _, v := range vals {
		want.WriteString(strconv.FormatInt(v, 10))
		want.WriteString("\n")
	}
	if got != want.String() {
		t.Fatalf("印出来的整数不对：\n got %q\nwant %q", got, want.String())
	}
}

func TestPutStrAndChar(t *testing.T) {
	d := newDrv(t)
	d.putStr("书包 abc")
	d.nl()
	for _, r := range []rune{'a', 0x7F, 0x80, '¢', 0x7FF, '中', 0x800, 0xFFFF, 0x10000, '𝓪'} {
		d.putChar(int64(r))
	}
	d.nl()
	d.putStr("")
	d.nl()
	got, _ := run(t, d.finish(t, 0))
	var want bytes.Buffer
	want.WriteString("书包 abc\n")
	for _, r := range []rune{'a', 0x7F, 0x80, '¢', 0x7FF, '中', 0x800, 0xFFFF, 0x10000, '𝓪'} {
		want.WriteRune(r)
	}
	want.WriteString("\n\n")
	if got != want.String() {
		t.Fatalf("文本与码点不对：\n got %q\nwant %q", got, want.String())
	}
}

func TestPutBoolSpace(t *testing.T) {
	d := newDrv(t)
	d.putBool(true)
	d.space()
	d.putBool(false)
	d.nl()
	got, _ := run(t, d.finish(t, 0))
	if got != "true false\n" {
		t.Fatalf("布尔与空格不对：%q", got)
	}
}

// @throw takes the "uncaught" path: output line, exit code 1.
// try/catch frame chains are not implemented yet, so every throw lands here.
func TestThrow(t *testing.T) {
	d := newDrv(t)
	d.lea(d.addString("index out of bounds"), x64.RDX)
	d.a.MovImm(x64.RCX, 10031)
	d.call("@throw")
	got, code := run(t, d.finish(t, 0))
	if got != "error (10031): index out of bounds\n" || code != 1 {
		t.Fatalf("抛出的形状不对：out=%q code=%d", got, code)
	}
}

func TestExitCode(t *testing.T) {
	d := newDrv(t)
	d.putInt(7)
	_, code := run(t, d.finish(t, 42))
	if code != 42 {
		t.Fatalf("退出码是 %d，要 42", code)
	}
}

// TestStdoutHandleCached verifies the handle cache in @write: three consecutive writes must all come out in full,
// if the cache did not take effect or got corrupted, the later segments would be missing from the output.
func TestStdoutHandleCached(t *testing.T) {
	d := newDrv(t)
	for i := int64(1); i <= 3; i++ {
		d.putInt(i)
		d.putStr("号")
		d.nl()
	}
	got, _ := run(t, d.finish(t, 0))
	if got != "1号\n2号\n3号\n" {
		t.Fatalf("连写三次不对：%q", got)
	}
}

// TestAlloc verifies the allocation set: carve a block, write into it, read it back across another routine, and check the runtime type tag and size in the header.
// Three cases cover three paths: the first grows an empty heap (necessarily VirtualAlloc), the second keeps carving in the same block,
// the third is bigger than a whole block - after switching blocks the contents of the first two must still be there.
//
// The failure branch for code 10091 is not covered here: it requires VirtualAlloc to actually refuse every time.
func TestAlloc(t *testing.T) {
	d := newDrv(t)
	d.alloc(24, 7)
	d.save(0)
	d.alloc(40, 8)
	d.save(1)
	d.alloc(0x200000, 9)
	d.save(2)

	d.store(0, 0, 111)
	d.store(0, 8, 222)
	d.store(0, 16, 333)
	d.store(1, 0, 444)
	d.store(1, 32, 555)
	d.store(2, 0, 666)
	d.store8(2, 0x1FFFFF, 200)

	d.loadAndPrint(0, 0)
	d.loadAndPrint(0, 8)
	d.loadAndPrint(0, 16)
	d.loadAndPrint(1, 0)
	d.loadAndPrint(1, 32)
	d.loadAndPrint(2, 0)
	d.load8AndPrint(2, 0x1FFFFF)
	d.headerAndPrint(0, -8) // runtime type tag
	d.headerAndPrint(0, -4) // size
	d.headerAndPrint(1, -4)
	d.headerAndPrint(2, -8)
	d.headerAndPrint(2, -4)

	got, code := run(t, d.finish(t, 0))
	want := "111\n222\n333\n444\n555\n666\n200\n7\n24\n40\n9\n2097152\n"
	if got != want {
		t.Fatalf("堆上读写不对：\n got %q\nwant %q\n码 %d", got, want, code)
	}
}

// TestAllocOutOfMemory verifies the failure branch of code 10091: request 2^62 bytes at once, VirtualAlloc must refuse,
// and the result should immediately end in the shape of an "uncaught exception" - output line, exit code 1.
//
// That value is chosen not to depend on the local machine: it is far above the user address-space limit (128 TiB),
// so it relies neither on memory pressure nor on the page-file size; on any machine this is a request that must fail.
func TestAllocOutOfMemory(t *testing.T) {
	d := newDrv(t)
	d.alloc(int64(1)<<62, 1)
	d.save(0)
	got, code := run(t, d.finish(t, 0))
	if got != "error (10091): cannot get memory from the operating system\n" || code != 1 {
		t.Fatalf("要不到内存的形状不对：out=%q code=%d", got, code)
	}
}

// TestFreeAboveTopBandKeepsHandlerChain pins this: after a block larger than the biggest
// band is returned to the heap, a throw still works. The band number used to advance past the
// freeHeads table, which has 73 slots, and the static cell right behind that table is the head
// of the handler chain - returning a 600 KiB text block therefore rewrote the chain head with
// that block's address, and the next uncaught throw jumped to it: the process ended with no
// output at all (measured 2026-11-07). The throw itself uses code 10031, unrelated to the heap,
// so this only asks whether that line gets printed with exit code 1.
func TestFreeAboveTopBandKeepsHandlerChain(t *testing.T) {
	d := newDrv(t)
	d.alloc(600*1024, 6)
	d.save(0)
	d.free(0)
	d.lea(d.addString("index out of bounds"), x64.RDX)
	d.a.MovImm(x64.RCX, 10031)
	d.call("@throw")
	got, code := run(t, d.finish(t, 0))
	if got != "error (10031): index out of bounds\n" || code != 1 {
		t.Fatalf("还回大块的文本之后抛出不对：out=%q code=%d", got, code)
	}
}

// TestAllocAboveHeaderSizeReportsOutOfMemory pins the check at the door: the header's size
// field is four bytes, so a request above 4294967295 bytes is stored as some other number and
// every step below it (chaining, splitting, wiping) follows that wrong figure. Such a request
// leaves through the same exit as one VirtualAlloc cannot serve: code 10091, independent of how
// much memory the machine has.
func TestAllocAboveHeaderSizeReportsOutOfMemory(t *testing.T) {
	d := newDrv(t)
	d.alloc(4294967296, 6)
	d.save(0)
	got, code := run(t, d.finish(t, 0))
	if got != "error (10091): cannot get memory from the operating system\n" || code != 1 {
		t.Fatalf("记不进块头那个位置的这一笔不对：out=%q code=%d", got, code)
	}
}

// TestStateBlockPerThreadIsolation pins the core of this segment: the throw cells, the print
// direction and the stack floor now live in each thread's own block, and the two blocks do not
// reach each other. The program has one thread today, so this driver asks @state_init twice, the
// way two threads would each prepare theirs: the two addresses differ; a number written into the
// block on hand still reads back as that first block's own value when R12 goes back to it, while
// the second block reads the zero it started with. Once segment 6 starts a second thread, this is
// what that thread must not see. The test writes and reads the cells directly rather than going
// through a throw - the tests for that path already exist.
func TestStateBlockPerThreadIsolation(t *testing.T) {
	d := newDrv(t)
	d.save(0) // return value of the @state_init call at the start of newDrv: the start of the first block
	d.a.MovImm(x64.RCX, 7)
	d.a.MovStore(x64.R12, runtime.StThrowCode, x64.RCX) // place a marker in the first block
	d.call("@state_init")
	d.save(1)
	d.sameAndPrint(0) // 1 = both calls got the same block, which would mean it is not one copy per thread
	d.a.MovLoad(x64.RCX, x64.R12, runtime.StThrowCode)
	d.call("@put_int") // the second block is clean: 0
	d.nl()
	d.addrOf(0)
	d.a.Mov(x64.R12, x64.RAX) // switch R12 back to the first block
	d.a.MovLoad(x64.RCX, x64.R12, runtime.StThrowCode)
	d.call("@put_int") // the 7 in the first block is still there
	d.nl()
	got, code := run(t, d.finish(t, 0))
	if got != "0\n0\n7\n" || code != 0 {
		t.Fatalf("两份状态块没隔开：\n got %q 码 %d\nwant \"0\\n0\\n7\\n\"", got, code)
	}
}

// TestStateBlockLayout pins the list against the st* numbers, cell by cell, and the block's
// size to a multiple of 8. The list is what both the runtime and the emit step read, so a wrong
// number makes the throw path touch someone else's cell - and how it goes wrong depends on the
// sizes ahead of it, which neither compiling nor running would notice.
func TestStateBlockLayout(t *testing.T) {
	cases := []struct {
		off  int32
		name string
	}{
		{runtime.StHTop, "hTop"},
		{runtime.StThrowCode, "throwCode"},
		{runtime.StThrowMsg, "throwMsg"},
		{runtime.StThrowAt, "throwAt"},
		{runtime.StOutErr, "outErr"},
		{runtime.StTraceRows, "traceRows"},
		{runtime.StTraceRowsN, "traceRowsN"},
		{runtime.StTraceRowsCap, "traceRowsCap"},
		{runtime.StTraceAt, "traceAt"},
		{runtime.StTraceRbp, "traceRbp"},
		{runtime.StTraceBusy, "traceBusy"},
		{runtime.StStackFloor, "stackFloor"},
		{runtime.StDefaultHandler, "defaultHandler"},
		{runtime.StReleasing, "releasing"},
		{runtime.StThreadError, "threadError"},
		{runtime.StSelfEntry, "selfEntry"},
	}
	for _, c := range cases {
		if got := runtime.StateAt(c.name); got != c.off {
			t.Errorf("%s 的号对不上：清单算出 %d，常量写着 %d", c.name, got, c.off)
		}
	}
	if runtime.StateBytes()%8 != 0 {
		t.Errorf("状态块的大小没进到 8 的倍数：%d", runtime.StateBytes())
	}
}

// TestFreeReusesBlock verifies the three hard requirements of "reuse after free": a returned block must be taken back unchanged by the next allocation in the same bin,
// it must come back with its data area zeroed (that cleanliness is free in a bump-only heap, but with reuse we must wipe it ourselves),
// and freeing it a second time is a no-op rather than a broken list.
//
// The last one is a static-shape rule: freeing a block whose header size is written as 0 must do nothing. Every literal in the static text pool
// has exactly such an all-zero placeholder header in front of it - without this guard, destroying a name pointing at a literal would go and unpick the heap's record table.
func TestFreeReusesBlock(t *testing.T) {
	d := newDrv(t)
	d.alloc(24, 7)
	d.save(0)
	d.store(0, 0, 111)
	d.loadAndPrint(0, 0)    // 111
	d.headerAndPrint(0, -4) // 24: the header records the data size
	d.free(0)

	d.alloc(24, 9)
	d.save(1)
	d.sameAndPrint(0)       // 1: the same block was taken back by the next allocation
	d.loadAndPrint(1, 0)    // 0: zeroed before return
	d.headerAndPrint(1, -8) // 9: the runtime type tag follows this allocation
	d.headerAndPrint(1, -4) // 24: the size slot unchanged

	// Three frees still leave one entry: the mark in the header recognises "already on the list"
	d.free(1)
	d.free(1)
	d.free(1)
	d.alloc(24, 1)
	d.save(2)
	d.sameAndPrint(1) // 1: the block taken back is still the same
	d.alloc(24, 2)
	d.save(3)
	d.sameAndPrint(2) // 0: the list is empty, this allocation carved a fresh block

	d.store(2, -4, 0) // write 0 into the size slot: treat it as not on the heap
	d.free(2)
	d.alloc(24, 3)
	d.save(4)
	d.sameAndPrint(2) // 0: it did not enter the list, so a different block was taken back

	got, code := run(t, d.finish(t, 0))
	want := "111\n24\n1\n0\n9\n24\n1\n0\n0\n"
	if got != want {
		t.Fatalf("还自由不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestFreeListGrow verifies that container growth really returns the old data block: after the capacity is exceeded and the data moved,
// the old block's address must appear unchanged in the next allocation of the same bin.
//
// Doubling once from the minCap bin is the smallest trigger; all five slots of data must still be there - returning the old block and moving the data are the two ends
// of the same piece of code, so an error at one end shows up at the other.
func TestFreeListGrow(t *testing.T) {
	d := newDrv(t)
	d.listNew(0, 7)
	d.save(0) // container object
	d.addrOf(0)
	d.a.MovLoad(x64.RAX, x64.RAX, runtime.CellData)
	d.save(1) // the old data block

	for _, v := range []int64{11, 22, 33, 44, 55} {
		d.listAdd(0, v) // the fifth item breaks minCap=4, doubling and moving once
	}
	d.listLen(0)
	for i := int64(0); i < 5; i++ {
		d.listAt(0, i, 2)
		d.cellPrint(2)
	}

	d.alloc(4*8, 0) // an allocation in the same bin as the old block
	d.save(3)
	d.sameAndPrint(1) // 1: the old data block is back on the list

	got, code := run(t, d.finish(t, 0))
	want := "5\n11\n22\n33\n44\n55\n1\n"
	if got != want {
		t.Fatalf("容器扩缩还旧块不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestList walks through the four list routines: create an empty container, add, read and write by index,
// keep the earlier items after capacity is exceeded (the doubling move is where things are most easily lost), and remove a middle item so everything after it shifts down.
// All elements are integers: these four routines only move 8 bytes and do not inspect what is inside.
func TestList(t *testing.T) {
	d := newDrv(t)
	d.listNew(0, 7)
	d.save(0)
	for _, v := range []int64{11, 22, 33} {
		d.listAdd(0, v)
	}
	d.listLen(0)
	d.listAt(0, 1, 1)
	d.cellPrint(1)
	d.cellSet(1, 99)
	d.listAt(0, 1, 1)
	d.cellPrint(1)
	for _, v := range []int64{44, 55, 66, 77} { // the fifth add doubles capacity from 4 to 8
		d.listAdd(0, v)
	}
	d.listLen(0)
	d.listAt(0, 0, 1)
	d.cellPrint(1)
	d.listAt(0, 6, 1)
	d.cellPrint(1)
	d.listRemove(0, 99, 0) // holding a number: compare those 64 bits
	d.listLen(0)
	d.listAt(0, 1, 1)
	d.cellPrint(1)
	d.listAt(0, 5, 1)
	d.cellPrint(1)

	got, code := run(t, d.finish(t, 0))
	want := "3\n22\n99\n7\n11\n77\n6\n33\n77\n"
	if got != want {
		t.Fatalf("list 不对：\n got %q\nwant %q\n码 %d", got, want, code)
	}
}

// TestListIndexThrows verifies code 10031: both an index past the length and a negative index are out of bounds and throw on the spot.
func TestListIndexThrows(t *testing.T) {
	for _, idx := range []int64{3, 99, -1} {
		d := newDrv(t)
		d.listNew(0, 7)
		d.save(0)
		for _, v := range []int64{5, 6, 7} {
			d.listAdd(0, v)
		}
		d.listAt(0, idx, 1)
		got, code := run(t, d.finish(t, 0))
		if got != "error (10031): index out of bounds\n" || code != 1 {
			t.Fatalf("下标 %d：out=%q code=%d", idx, got, code)
		}
	}
}

// ---- small wrappers for dict/hashset: the table handle is kept in the n-th local slot ----

func (d *drv) mapNew(n, tag, mode int64) {
	d.a.MovImm(x64.RCX, n)
	d.a.MovImm(x64.RDX, tag)
	d.a.MovImm(x64.R8, mode)
	d.call("@map_new")
}

// mapKey puts the key into rdx: when off is not -1 the key is the address offset of a text object, otherwise it is the number itself.
func (d *drv) mapKey(key int64, off int) {
	if off >= 0 {
		d.lea(off, x64.RDX)
		return
	}
	d.a.MovImm(x64.RDX, key)
}

func (d *drv) mapPut(hn int, key int64, off int, val int64) {
	d.a.MovLoad(x64.RCX, x64.RBP, int32(-8*(hn+1)))
	d.mapKey(key, off)
	d.a.MovImm(x64.R8, val)
	d.call("@map_put")
}

// mapVal looks up a key and prints its value: @map_at returns the address of the slot holding the value.
func (d *drv) mapVal(hn int, key int64, off int) {
	d.a.MovLoad(x64.RCX, x64.RBP, int32(-8*(hn+1)))
	d.mapKey(key, off)
	d.call("@map_at")
	d.a.MovLoad(x64.RCX, x64.RAX, 0)
	d.call("@put_int")
	d.nl()
}

func (d *drv) mapContains(hn int, key int64, off int) {
	d.a.MovLoad(x64.RCX, x64.RBP, int32(-8*(hn+1)))
	d.mapKey(key, off)
	d.call("@map_contains")
	d.call("@put_bool")
	d.nl()
}

func (d *drv) mapRemove(hn int, key int64, off int) {
	d.a.MovLoad(x64.RCX, x64.RBP, int32(-8*(hn+1)))
	d.mapKey(key, off)
	d.call("@map_remove")
}

// mapRemoved deletes a key and prints the returned value: the value of the removed entry, or 0 when nothing was removed.
func (d *drv) mapRemoved(hn int, key int64, off int) {
	d.mapRemove(hn, key, off)
	d.a.Mov(x64.RCX, x64.RAX)
	d.call("@put_int")
	d.nl()
}

func (d *drv) mapLen(hn int) {
	d.a.MovLoad(x64.RAX, x64.RBP, int32(-8*(hn+1)))
	d.a.MovLoad(x64.RCX, x64.RAX, 0)
	d.call("@put_int")
	d.nl()
}

// TestDictIntKeys walks through integer keys: add, query, update, delete, existence check, plus one key that is not found.

// The rule TestFreeListKeepsUndersized verifies: bins are bounded by powers of two, and a block in a bin may be smaller than this request.
// Data sizes 1120 and 1920 are both in the bin bounded by 2048: if @alloc looked only at the bin and not at the size recorded in the block's own header,
// it would hand the smaller block to someone asking for more - the tail would be written into the neighbouring block, and later, while rehashing buckets, one would read a
// position with state=1 and key 106; @hash would dereference 106 as a pointer and the whole program would fault.
// **The values in this test are in the high range**: the low range is binned exactly by 8 bytes, leaving only one size per bin,
// so "a smaller block in the same bin" only happens in the high range, and only high-range sizes can cover this path.
func TestFreeListKeepsUndersized(t *testing.T) {
	d := newDrv(t)
	d.alloc(1120, 7)
	d.save(0)
	d.free(0)

	d.alloc(1920, 9)
	d.save(1)
	d.addrOf(1)
	d.sameAndPrint(0)       // 0: the smaller block does not stand in for the larger request
	d.headerAndPrint(1, -4) // 1920: the returned block itself is big enough for this request
	d.headerAndPrint(1, -8) // 9: the runtime type tag follows this allocation

	// the smaller block is still fully on the list: ask for the same size again and get it back unchanged
	d.alloc(1120, 5)
	d.save(2)
	d.addrOf(2)
	d.sameAndPrint(0) // 1

	got, code := run(t, d.finish(t, 0))
	want := "0\n1920\n9\n1\n"
	if got != want {
		t.Fatalf("偏小的块被拿去顶大的一笔：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestFreeListSplitsBigBlock verifies the large-block split rule: **if the block taken off the list is larger than the request, split it in two** -
// rewrite the used half's size to the requested size and link the remainder into its own bin.
// It cures the family of bugs where the whole block was handed out with its size unchanged: when a bin is asked alternately for a large and a small block, the small request takes the large block,
// and the next large request finds only a small one on the list => link it back, bump => **one extra whole block per round**.
//
// Numbers: data 1920 (total 1928) and data 1120 (total 1128) are in the same bin bounded by 2048 => remainder 800,
// the split-off piece is 800 total (new header 8 + data 792), which lands in the bin bounded by 1024; the two block starts differ by 1128.
// **The values in this test are in the high range**: after the low range is binned exactly by 8 bytes each bin has only one size,
// so "larger than the request" cannot happen there => both the split case and the "cannot split" case can only be covered with high-range sizes.
func TestFreeListSplitsBigBlock(t *testing.T) {
	d := newDrv(t)
	d.alloc(1920, 7)
	d.save(0)
	d.free(0) // the block of total 1928 enters the list (bin bounded by 2048)

	d.alloc(1120, 9) // a smaller allocation in the same bin: one split
	d.save(1)
	d.addrOf(1)
	d.sameAndPrint(0)       // 1: what comes back is still the original block start (the tail piece was cut off)
	d.headerAndPrint(1, -4) // 1120: the used half's size is rewritten to match this request
	d.headerAndPrint(1, -8) // 9: the runtime type tag follows this allocation

	d.alloc(792, 5) // the remaining piece (800 total) is exactly enough for this request
	d.save(2)
	d.headerAndPrint(2, -4) // 792: its size is the one written when it was cut
	// the distance between the two blocks = total size of the used half (data 1120 + header 8) = 1128 (addresses change each run, compare the difference)
	d.a.MovLoad(x64.RAX, x64.RBP, -24)
	d.a.MovLoad(x64.RCX, x64.RBP, -8)
	d.a.Sub(x64.RAX, x64.RCX)
	d.a.AddImm(x64.RAX, -1128)
	d.a.Mov(x64.RCX, x64.RAX)
	d.call("@put_int")
	d.nl()

	// the split-off piece must not have its list broken by a double free: free it twice (the second recognises the mark in the runtime type tag, i.e. a no-op),
	// then ask for the same size again and get that same piece back.
	d.free(2)
	d.free(2)
	d.alloc(792, 6)
	d.save(3)
	d.addrOf(3)
	d.sameAndPrint(2) // 1: the list is not broken

	// The "cannot split" bin still hands out the whole block with the size slot unchanged: remainder 1920-1912 = 8, too small for a header plus 8 bytes.
	d.alloc(1920, 3)
	d.save(4)
	d.free(4)
	d.alloc(1912, 4) // remainder 8 < 16 => no split
	d.save(5)
	d.addrOf(5)
	d.sameAndPrint(4)       // 1: the whole block handed out
	d.headerAndPrint(5, -4) // 1920: no split, so the size is unchanged

	got, code := run(t, d.finish(t, 0))
	want := "1\n1120\n9\n792\n0\n1\n1\n1920\n"
	if got != want {
		t.Fatalf("大块没拆两半（或者拆坏了链）：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestFreeListExactBins pins the invariant bought by the low-range binning rule: one size per bin in the low range,
// so a large and a small block differing by only 8 bytes no longer take each other's place - the large-block split rule cannot split this pair (the remainder cannot hold a header),
// only bins at 8-byte granularity solve it (the measured extra 32/64 bytes per round came from exactly this pair).
//
// Data 16 (total 24) and data 24 (total 32): under the old power-of-two bins they were both in the bin bounded by 32, so the smaller request would take the larger block.
func TestFreeListExactBins(t *testing.T) {
	d := newDrv(t)
	d.alloc(16, 7)
	d.save(0)
	d.alloc(24, 8)
	d.save(1)
	d.addrOf(1)
	d.sameAndPrint(0) // 0: each gets its own block
	d.free(0)
	d.free(1)

	// Each is returned to its own bin: ask for the larger one first, and the block that comes back is the larger one, with its header size untouched
	d.alloc(24, 9)
	d.save(2)
	d.addrOf(2)
	d.sameAndPrint(1)       // 1
	d.headerAndPrint(2, -4) // 24

	// the smaller block was not taken over: it is still on the list waiting for a request of its own size
	d.alloc(16, 5)
	d.save(3)
	d.addrOf(3)
	d.sameAndPrint(0) // 1

	got, code := run(t, d.finish(t, 0))
	want := "0\n1\n24\n1\n"
	if got != want {
		t.Fatalf("低段没按尺寸精确分档：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

func TestDictIntKeys(t *testing.T) {
	d := newDrv(t)
	d.mapNew(0, 8, 0)
	d.save(0)
	d.mapPut(0, 5, -1, 77)
	d.mapPut(0, 6, -1, 88)
	d.mapLen(0)
	d.mapVal(0, 5, -1)
	d.mapPut(0, 5, -1, 99) // adding the same key again updates the value, it must not create a second entry
	d.mapLen(0)
	d.mapVal(0, 5, -1)
	d.mapContains(0, 6, -1)
	d.mapContains(0, 7, -1)
	d.mapRemoved(0, 5, -1) // the deleted entry brings its value back: 99
	d.mapContains(0, 5, -1)
	d.mapLen(0)
	d.mapRemoved(0, 5, -1) // deleting the same key again: nothing deleted returns 0, and the value slot was already cleared by the previous delete
	got, code := run(t, d.finish(t, 0))
	want := "2\n77\n2\n99\ntrue\nfalse\n99\nfalse\n1\n0\n"
	if got != want {
		t.Fatalf("整数键不对：\n got %q\nwant %q\n码 %d", got, want, code)
	}
}

// TestDictTextKeys walks through text keys: two texts that are *different objects with the same content* must key the same (equality compares content).
// Comparing handles only would not catch this - it is precisely the case where content comparison is wrongly treated as identity comparison.
func TestDictTextKeys(t *testing.T) {
	one := 0
	two := 0
	d := newDrv(t)
	one = d.addString("书包")
	two = d.addString("书包") // same content, a different object
	other := d.addString("雨伞")
	if one == two {
		t.Fatalf("测试自己没构造出两块对象：%d", one)
	}
	d.mapNew(0, 8, 1)
	d.save(0)
	d.mapPut(0, 0, one, 11)
	d.mapVal(0, 0, two) // look up with the other one: must hit
	d.mapContains(0, 0, other)
	d.mapPut(0, 0, two, 22) // write the same key once more: update the value, no extra entry
	d.mapLen(0)
	d.mapVal(0, 0, one)
	got, _ := run(t, d.finish(t, 0))
	want := "11\nfalse\n1\n22\n"
	if got != want {
		t.Fatalf("文本键不对：\n got %q\nwant %q", got, want)
	}
}

// TestDictMissingKey verifies that looking up a missing key throws code 10032 (the language says a read throws; a write is what creates an entry).
func TestDictMissingKey(t *testing.T) {
	d := newDrv(t)
	d.mapNew(0, 8, 0)
	d.save(0)
	d.mapPut(0, 1, -1, 5)
	d.mapVal(0, 2, -1)
	got, code := run(t, d.finish(t, 0))
	if got != "error (10032): key not found\n" || code != 1 {
		t.Fatalf("得到 %q 码 %d", got, code)
	}
}

// TestDictGrow verifies that adding past three quarters of capacity doubles and rehashes: after the move nothing is missing and nothing is duplicated.
// The table starts with 8 slots; adding the seventh triggers one move.
func TestDictGrow(t *testing.T) {
	d := newDrv(t)
	d.mapNew(0, 8, 0)
	d.save(0)
	for i := int64(1); i <= 7; i++ {
		d.mapPut(0, i, -1, i*10)
	}
	d.mapLen(0)
	var want strings.Builder
	want.WriteString("7\n")
	for i := int64(1); i <= 7; i++ {
		d.mapVal(0, i, -1)
		fmt.Fprintf(&want, "%d\n", i*10)
	}
	got, _ := run(t, d.finish(t, 0))
	if got != want.String() {
		t.Fatalf("搬家之后对不上：\n got %q\nwant %q", got, want.String())
	}
}

// TestDictTombstonesCompact verifies that a table with many deletes and few survivors counts tombstones toward the growth test:
// fill until it doubles, then delete down to one entry; inserting a new key then triggers a re-laying that clears tombstones so the table is no longer artificially fat.
func TestDictTombstonesCompact(t *testing.T) {
	d := newDrv(t)
	d.mapNew(0, 8, 0)
	d.save(0)
	// Insert 24: bucket count 8 -> 16 -> 32.
	for i := int64(1); i <= 24; i++ {
		d.mapPut(0, i, -1, i*10)
	}
	d.loadAndPrint(0, runtime.CellCap) // 32
	// Delete 23, leaving the 24th: 23 tombstones, 1 live, total already past three quarters (24).
	for i := int64(1); i <= 23; i++ {
		d.mapRemove(0, i, -1)
	}
	d.loadAndPrint(0, runtime.CellTomb) // 23
	// Insert one more key: the test (1+23+1)*4 > 32*3 holds, and the re-laying clears the tombstones.
	d.mapPut(0, 100, -1, 1000)
	d.loadAndPrint(0, runtime.CellCap)  // 4: only 2 live left, the re-laying shrinks the table back to the live count
	d.loadAndPrint(0, runtime.CellTomb) // 0
	d.mapLen(0)                         // 2
	d.mapVal(0, 24, -1)                 // 240: the old key is still there
	d.mapVal(0, 100, -1)                // 1000: the new key is there too
	want := "32\n23\n4\n0\n2\n240\n1000\n"
	got, code := run(t, d.finish(t, 0))
	if got != want || code != 0 {
		t.Fatalf("墓碑压缩不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestImportTableIsGroupedByModule verifies three shape rules of that table: every entry records which module it belongs to,
// names of the same module must be contiguous, and no entry may be registered more than once. If a name from another module is interleaved, the table is cut into two descriptors for the same
// module; the loader only recognises the first, so none of the functions in the second segment enter the build.
//
// The count threshold is a deliberate check: one extra name is one more thing for the build to resolve;
// when the count changes, rerun the performance of the four workloads and the heap readings of the six sample programs.
func TestImportTableIsGroupedByModule(t *testing.T) {
	const (
		kernel32 = "kernel32.dll"
		winsock  = "ws2_32.dll"
		winhttp  = "winhttp.dll"
		// 44 kernel32 names: 31 for files, directories, environment and time, plus the four for process,
		// plus the two needed by each thread's state block (request a slot number, register the block in that slot),
		// plus the two for the heap and print locks (acquire and release), the one for "end only this thread",
		// plus the two for starting a thread (CreateThread and the VirtualFree used to return that state block) and the two for enumerating the environment;
		// plus the 19 for winsock: startup and cleanup, plus the seventeen entries of the net group (including InetPtonW and getpeername);
		// plus the 11 for winhttp (the http group: nine for one-shot requests, plus one for appending a request header and one for setting a switch).
		namesBefore   = 77
		kernel32Names = 47
		winsockNames  = 19
		winhttpNames  = 11
	)
	imps := runtime.Build().Imports
	if len(imps) != namesBefore {
		t.Fatalf("导入表里的名字是 %d 个，从前数的是 %d 个",
			len(imps), namesBefore)
	}
	seen := map[runtime.Import]bool{}
	// runs records how many segments each module was arranged into: more than one means a name from another module was interleaved
	runs := map[string]int{}
	for i, imp := range imps {
		if imp.DLL == "" {
			t.Fatalf("第 %d 格 %s 没写它属于哪一个 DLL", i, imp.Name)
		}
		if seen[imp] {
			t.Fatalf("%s 的 %s 登记了两次", imp.DLL, imp.Name)
		}
		seen[imp] = true
		if i == 0 || imps[i-1].DLL != imp.DLL {
			runs[imp.DLL]++
		}
	}
	if len(runs) != 3 {
		t.Fatalf("这张表该排成三段（kernel32、winsock 与 winhttp），实际 %d 段：%v", len(runs), runs)
	}
	for dll, n := range runs {
		if n != 1 {
			t.Fatalf("%s 的名字分成 %d 段排了：同一个 DLL 的要连着排", dll, n)
		}
	}
	// The order of the segments is also fixed: the slot numbers of the 31 kernel32 slots are the numbers printed in the runtime type descriptor table and in `nf ir`;
	// a new segment may only be appended at the end, not inserted in the middle to shift them along.
	if imps[0].DLL != kernel32 || imps[kernel32Names].DLL != winsock {
		t.Fatalf("两段的位置变了：第 1 格是 %s，第 %d 格是 %s",
			imps[0].DLL, kernel32Names+1, imps[kernel32Names].DLL)
	}
	if got := countOf(imps, winsock); got != winsockNames {
		t.Fatalf("winsock 那一段是 %d 个名字，要的是 %d 个（开机与收尾两个 ＋ `net` 那一组十七条）", got, winsockNames)
	}
	// The third segment goes last: the slot numbers of the first two are the ones printed in the runtime type descriptor table and `nf ir`, and must not be moved by an inserted name.
	if imps[kernel32Names+winsockNames].DLL != winhttp {
		t.Fatalf("winhttp 那一段没排在最后：第 %d 格是 %s",
			kernel32Names+winsockNames+1, imps[kernel32Names+winsockNames].DLL)
	}
	if got := countOf(imps, winhttp); got != winhttpNames {
		t.Fatalf("winhttp 那一段是 %d 个名字，要的是 %d 个（`http` 那一组八条加关句柄与拆网址）", got, winhttpNames)
	}
}

// TestAllocFreeKeepLockRegisters pins that the lock/unlock steps do not clobber registers.
//
// The heap lock and the print lock are system calls; by the calling convention they wipe the caller-saved group (rax/rcx/rdx and r8-r11).
// The runtime's own layer uses rdx/r10/r11 as valid values in flight: @alloc and @free never touch these three from start to finish,
// so the calling routine may keep an address in r10 across the call. Before this was protected,
// after returning two texts the handle in r10 was gone and the OS terminated the process.
// The fix is to park those three slots in r13/r14/r15 (the callee-saved group) around lock and unlock, and read them back unchanged after the system call.
func TestAllocFreeKeepLockRegisters(t *testing.T) {
	d := newDrv(t)
	d.alloc(24, 7)
	d.save(0)
	d.alloc(24, 7)
	d.save(1)

	// The @free path: put three sentinels in, return one block, then move the three values into local slots of the driver frame.
	// They must be moved out unchanged before printing: the print routine itself uses r10/r11 for its moves, so reading while printing would be wiped by itself.
	d.a.MovImm(x64.RDX, 1000001)
	d.a.MovImm(x64.R10, 2000002)
	d.a.MovImm(x64.R11, 3000003)
	d.free(0)
	park := func(dst int, n int) {
		d.a.Mov(x64.RAX, dst)
		d.save(n)
	}
	park(x64.RDX, 3)
	park(x64.R10, 4)
	park(x64.R11, 5)
	printSlot := func(n int) {
		d.a.MovLoad(x64.RCX, x64.RBP, int32(-8*(n+1)))
		d.call("@put_int")
		d.nl()
	}
	printSlot(3)
	printSlot(4)
	printSlot(5)

	// The @alloc path: only r10/r11 are used as sentinels. rdx is an input for the runtime type tag in that routine and by convention is
	// dead after the call, so pinning it would freeze @alloc's internal spelling.
	d.a.MovImm(x64.R10, 4000004)
	d.a.MovImm(x64.R11, 5000005)
	d.a.MovImm(x64.RCX, 24)
	d.a.MovImm(x64.RDX, 8)
	d.call("@alloc")
	d.save(2)
	park(x64.R10, 7)
	park(x64.R11, 8)
	printSlot(7)
	printSlot(8)

	got, code := run(t, d.finish(t, 0))
	want := "1000001\n2000002\n3000003\n4000004\n5000005\n"
	if got != want || code != 0 {
		t.Fatalf("拿锁与放锁洗掉了寄存器：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestWriteKeepsLineUntilNewline pins the line-buffering path: nothing is written before a newline, and the length keeps growing;
// at a newline the whole line goes out at once and the length is reset to 0. The characters on screen are exactly the same as without buffering.
func TestWriteKeepsLineUntilNewline(t *testing.T) {
	d := newDrv(t)
	d.putStr("ab") // this segment is still in the buffer, nothing on screen yet
	d.printOutLen()
	d.nl() // end of line: the whole line goes out at once
	d.printOutLen()
	d.nl()
	got, code := run(t, d.finish(t, 0))
	if want := "ab2\n0\n"; got != want || code != 0 {
		t.Fatalf("攒行那一路不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestWriteOversizePieceBypassesBuffer pins the case of a piece longer than the whole line buffer: it does not enter the buffer and is written out in one go.
// whatever was already accumulated in the buffer is handed over first, so screen order is unchanged.
func TestWriteOversizePieceBypassesBuffer(t *testing.T) {
	d := newDrv(t)
	big := strings.Repeat("x", 70000) // longer than outBufCap (65536)
	d.putStr("ab")
	d.putStr(big)
	d.printOutLen() // that piece did not enter the buffer: length is still 0
	d.nl()
	got, code := run(t, d.finish(t, 0))
	if want := "ab" + big + "0\n"; got != want || code != 0 {
		t.Fatalf("比整块缓冲还长的那一笔不对：got %d 字节 码 %d，want %d 字节", len(got), code, len(want))
	}
}

// TestWriteFlushesWhenLineDoesNotFit pins the case where a line is not finished but the buffer is full:
// write out the accumulated part first, then keep buffering the rest. The characters on screen are exactly the same as if written in one go.
func TestWriteFlushesWhenLineDoesNotFit(t *testing.T) {
	d := newDrv(t)
	xs := strings.Repeat("x", 65000)
	ys := strings.Repeat("y", 30000)
	d.putStr(xs) // fits: 65000 bytes stay in the buffer
	d.printOutLen()
	d.putStr(ys) // 65000 + 5 + 30000 exceeds the whole buffer: the earlier part goes out first
	d.printOutLen()
	d.nl()
	got, code := run(t, d.finish(t, 0))
	if want := xs + "65000" + ys + "30000\n"; got != want || code != 0 {
		t.Fatalf("接不上那一截不对：got %d 字节 码 %d，want %d 字节", len(got), code, len(want))
	}
}

// TestWinsockStartRunsOnce pins the guard around winsock initialisation: calling @winsock_start a second time no longer calls the system routine.
//
// Checking only whether wsaOnce flipped cannot pin the "skipped" behaviour, so here we read the first byte of WSADATA:
// after the first call the system has written the low byte of the requested version there, 0x02; overwrite it with a sentinel and call again,
// and a real second initialisation would write 0x02 back. Sections 5 and 6 also start a second thread, and this pins the shape at that time.
func TestWinsockStartRunsOnce(t *testing.T) {
	d := newDrv(t)
	d.call("@winsock_start")
	d.staticAddr(t, "wsadata", x64.RAX)
	d.a.MovZX8(x64.RCX, x64.RAX, 0)
	d.call("@put_int") // 2: the system really initialised once
	d.nl()

	d.a.MovImm(x64.RCX, 153)
	d.staticAddr(t, "wsadata", x64.RAX)
	d.a.MovStore8(x64.RAX, 0, x64.RCX) // sentinel written in
	d.call("@winsock_start")
	d.staticAddr(t, "wsadata", x64.RAX)
	d.a.MovZX8(x64.RCX, x64.RAX, 0)
	d.call("@put_int") // still 153: that system call did not come a second time
	d.nl()

	d.staticAddr(t, "wsaOnce", x64.RAX)
	d.a.MovLoad(x64.RCX, x64.RAX, 0)
	d.call("@put_int") // the guard reads 1
	d.nl()
	got, code := run(t, d.finish(t, 0))
	if want := "2\n153\n1\n"; got != want || code != 0 {
		t.Fatalf("winsock 那一次初始化的护栏不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestThreadExitLastThreadEndsProcess pins the "last thread" branch of that step: call @thread_exit while another is alive,
// and when the count reaches 0 the whole tail is handed to @exit, so the exit code is the one passed in and nothing else appears on screen.
// Today the program has only one thread, and this pins the shape that path takes now.
func TestThreadExitLastThreadEndsProcess(t *testing.T) {
	d := newDrv(t) // the initial @state_init at startup already pushed the thread count to 1
	d.a.MovImm(x64.RCX, 3)
	d.a.MovImm(x64.RDX, 7) // this thread's own error code
	d.call("@thread_exit")
	d.nl() // unreachable: that one does not return
	got, code := run(t, d.finish(t, 0))
	if got != "" || code != 3 {
		t.Fatalf("最后一条线程结束要带走整个进程并留下退出码：\n got %q 码 %d\nwant 空输出 码 3", got, code)
	}
}

// TestThreadExitFlushesWhenAnotherRemains pins the "someone else remains" branch: the count is 2 on exit, so this is not the last thread,
// and after handing over its own line-buffer segment it calls ExitThread. There is no real second thread here; the same driver code calls
// @state_init twice to prepare two thread copies (same trick as TestStateBlockPerThreadIsolation): the second pushes the count to 2,
// and @thread_exit counts down to 1 and takes the "someone else remains" branch.
//
// Two readings pin two things. The screen has only the words "still here", with no heap usage line after it: the unterminated segment was handed
// over first, while the tail (`@heap_report` and `ExitProcess`) was not run at all - that part is reserved for the last thread.
// The exit code is not pinned to a specific value: when the process ends because the last remaining thread called ExitThread, that number comes from the OS,
// so here we only pin that it is not the 9 passed in (that number only takes effect in the "last thread" branch).
func TestThreadExitFlushesWhenAnotherRemains(t *testing.T) {
	t.Setenv("NEF_HEAP", "1")
	d := newDrv(t)
	d.call("@state_init") // second copy: thread count becomes 2
	d.putStr("还在")        // no newline: this segment is still buffered
	d.a.MovImm(x64.RCX, 9)
	d.a.MovImm(x64.RDX, 0)
	d.call("@thread_exit")
	d.nl() // unreachable
	got, code := run(t, d.finish(t, 0))
	if got != "还在" {
		t.Fatalf("还有别人时收尾不该走 @exit，那一截字却要先交出去：\n got %q\nwant \"还在\"", got)
	}
	if code == 9 {
		t.Fatalf("传进去的退出码只在该最后一条线程时生效，这一支却用了它：码 %d", code)
	}
}

// TestReleaseBeginIsPerThread pins that the release guard is per thread: once one thread has set "release in progress",
// a second thread still reads the initial 0 - sharing one slot would make the second thread skip its own top-level release.
// The three readings are 0 (first copy, first time), 0 (second copy, first time), 1 (back to the first copy, second time).
// Switching back to the first copy uses the start address saved earlier, putting it back in R12; this section still has only one thread,
// so the two prepared blocks stand in for two threads, same trick as TestStateBlockPerThreadIsolation.
func TestReleaseBeginIsPerThread(t *testing.T) {
	d := newDrv(t)
	d.save(0) // start of the first copy
	printBegin := func() {
		d.call("@release_begin")
		d.a.Mov(x64.RCX, x64.RAX)
		d.call("@put_int")
		d.nl()
	}
	printBegin()          // 0: first copy, first time
	d.call("@state_init") // second copy
	printBegin()          // 0: nobody has set this copy's slot yet
	d.addrOf(0)
	d.a.Mov(x64.R12, x64.RAX) // switch back to the first copy
	printBegin()              // 1: that copy's guard was set in the first round already
	got, code := run(t, d.finish(t, 0))
	if want := "0\n0\n1\n"; got != want || code != 0 {
		t.Fatalf("释放那一道护栏没按线程各一份：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestWaitPathsReleaseStateBlock pins that both waiting tails give that thread's state block
// back. The block is one 252,248-byte VirtualAlloc, outside the heap's accounting, so the NEF_HEAP
// per-round growth table cannot see it: drop the release and the screen, the exit code and every
// heap reading stay identical while committed memory keeps climbing over a long run. The pin reads
// the emitted reference list instead - each of @thread_wait and @thread_join must reference exactly
// one import-table slot holding VirtualFree. Deleting the impCall("VirtualFree") in threadTail turns
// both red at once.
func TestWaitPathsReleaseStateBlock(t *testing.T) {
	rt := runtime.Build()
	slot := -1
	for i, imp := range rt.Imports {
		if imp.Name == "VirtualFree" {
			slot = i
		}
	}
	if slot < 0 {
		t.Fatal("导入表里没有 VirtualFree，这一条测试钉的东西不存在")
	}
	for _, name := range []string{"@thread_wait", "@thread_join"} {
		hits := 0
		found := false
		for _, p := range rt.Parts {
			if p.Name != name {
				continue
			}
			found = true
			for _, r := range p.Refs {
				if r.Kind == runtime.RefIAT && r.Off == slot {
					hits++
				}
			}
		}
		if !found {
			t.Errorf("%s 不在例程清单里", name)
			continue
		}
		if hits != 1 {
			t.Errorf("%s 归还状态块那一句出现 %d 次，要正好一次：两次就是把同一块还两遍，零次就是漏", name, hits)
		}
	}
}

// heapLineValues parses all eight columns of the NEF_HEAP line: bump, on-chain,
// live blocks/payload, then scratch blocks/bytes and oversize blocks/bytes.
func heapLineValues(t *testing.T, out string) [8]int64 {
	t.Helper()
	re := regexp.MustCompile(`(?m)^heap (\d+) (\d+) (\d+) (\d+) (\d+) (\d+) (\d+) (\d+)\r?\n$`)
	m := re.FindStringSubmatchIndex(out)
	if m == nil {
		t.Fatalf("did not see the eight-column heap line: %q", out)
	}
	var nums [8]int64
	for i := range nums {
		n, err := strconv.ParseInt(out[m[2+2*i]:m[3+2*i]], 10, 64)
		if err != nil {
			t.Fatalf("heap line cannot be read as numbers: %q", out[m[0]:])
		}
		nums[i] = n
	}
	return nums
}

// TestHeapReportScratchColumns drives @buf_ensure itself: two cells, then a growth
// of the first one (which frees the old VirtualAlloc block), with no heapLock and no
// @alloc involved. The report's scratch pair must track the atomic counters exactly,
// and a later @buf_release of both cells must bring it back to 0/0.
func TestHeapReportScratchColumns(t *testing.T) {
	t.Setenv("NEF_HEAP", "1")
	build := func(release bool) []byte {
		d := newDrv(t)
		c1 := len(d.data)
		d.data = append(d.data, make([]byte, 8)...)
		c2 := len(d.data)
		d.data = append(d.data, make([]byte, 8)...)
		grow := func(cell, req int) {
			d.lea(cell, x64.RCX)
			d.a.MovImm(x64.RDX, int64(req))
			d.call("@buf_ensure")
		}
		grow(c1, 4096)
		grow(c2, 8192)
		grow(c1, 16384) // cancel 4104, charge 16392
		if release {
			for _, cell := range []int{c1, c2} {
				d.lea(cell, x64.RCX)
				d.call("@buf_release")
			}
		}
		return d.finish(t, 0)
	}
	got, code := run(t, build(false))
	if code != 0 {
		t.Fatalf("exit code %d, want 0:\n%s", code, got)
	}
	nums := heapLineValues(t, got)
	const wantBytes = int64(16392 + 8200) // full VirtualAlloc sizes: capacity slot + data
	if nums[4] != 2 || nums[5] != wantBytes {
		t.Fatalf("scratch 列应为 2 blocks / %d bytes，实得 %d / %d:\n%s", wantBytes, nums[4], nums[5], got)
	}
	if nums[2] != 0 || nums[3] != 0 {
		t.Fatalf("scratch 块不该进 live 列：%d / %d", nums[2], nums[3])
	}

	got, code = run(t, build(true))
	if code != 0 {
		t.Fatalf("exit code %d, want 0:\n%s", code, got)
	}
	nums = heapLineValues(t, got)
	if nums[4] != 0 || nums[5] != 0 {
		t.Fatalf("@buf_release 之后 scratch 列应归零，实得 %d / %d:\n%s", nums[4], nums[5], got)
	}
}

// TestHeapReportOversizeColumns pins the two ends of the oversize lens: a block
// larger than freeMaxTotal is charged when @alloc skips freeHeads, and @free cancels
// that charge without chaining the block (so it stays live by the original rule).
func TestHeapReportOversizeColumns(t *testing.T) {
	t.Setenv("NEF_HEAP", "1")
	build := func(freeIt bool) []byte {
		d := newDrv(t)
		d.alloc(600<<10, 0)
		d.save(0)
		if freeIt {
			d.free(0)
		}
		return d.finish(t, 0)
	}
	got, code := run(t, build(false))
	if code != 0 {
		t.Fatalf("exit code %d, want 0:\n%s", code, got)
	}
	nums := heapLineValues(t, got)
	if nums[6] != 1 || nums[7] != 600<<10 {
		t.Fatalf("超大块应记 1 block / %d bytes，实得 %d / %d:\n%s", int64(600<<10), nums[6], nums[7], got)
	}

	got, code = run(t, build(true))
	if code != 0 {
		t.Fatalf("exit code %d, want 0:\n%s", code, got)
	}
	nums = heapLineValues(t, got)
	if nums[6] != 0 || nums[7] != 0 {
		t.Fatalf("释放后 oversize 列应归零，实得 %d / %d:\n%s", nums[6], nums[7], got)
	}
	if nums[2] != 0 || nums[3] != 0 {
		t.Fatalf("释放后大块挂到 bigFree，live 列应归零：%d / %d", nums[2], nums[3])
	}
}

// A released block over 512 KiB goes on bigFree, not into the arena forever: the next large
// request must reuse it instead of asking the system for another chunk.
func TestOversizeBlockReused(t *testing.T) {
	t.Setenv("NEF_HEAP", "1")
	d := newDrv(t)
	d.alloc(600<<10, 0)
	d.save(0)
	d.free(0)
	d.alloc(600<<10, 0)
	d.save(1)
	got, code := run(t, d.finish(t, 0))
	if code != 0 {
		t.Fatalf("exit code %d, want 0:\n%s", code, got)
	}
	nums := heapLineValues(t, got)
	if nums[2] != 1 || nums[3] != 600<<10 {
		t.Fatalf("复用后应只有一块在用：live %d / %d", nums[2], nums[3])
	}
	if nums[6] != 1 || nums[7] != 600<<10 {
		t.Fatalf("复用后 oversize 列应为 1 / %d，实得 %d / %d", int64(600<<10), nums[6], nums[7])
	}
	if nums[0] >= 1<<20 {
		t.Fatalf("第二次 600 KiB 没有复用第一块：heap 累计 %d 字节", nums[0])
	}
}

// A list header must never carry tagStringRC: @alloc would stamp it RefTag and write the
// reference count over cData, so a direct @free would take the atomic-decrement path and the
// container would never come back. Text lists use tagString; @list_new also folds the producer
// tag to it, so a caller that passes the wrong one cannot create such a block.
func TestListHeaderNeverBecomesRCString(t *testing.T) {
	t.Setenv("NEF_HEAP", "1")
	d := newDrv(t)
	d.listNew(2, runtime.TagStringRC)
	d.save(0)
	d.a.MovLoad(x64.RCX, x64.RAX, 16) // cData
	d.call("@free")
	d.free(0)
	got, code := run(t, d.finish(t, 0))
	if code != 0 {
		t.Fatalf("exit code %d, want 0:\n%s", code, got)
	}
	nums := heapLineValues(t, got)
	if nums[2] != 0 || nums[3] != 0 {
		t.Fatalf("列表头被当成引用计数字符串，释放后仍计 live：%d / %d", nums[2], nums[3])
	}
}

// Cutting a block taken from a bin must charge the used half, not the block it came from.
// The old code stored the whole block's size before splitting and charged that; @free then
// subtracted only the new header size, so liveBytes drifted upward on every split.
func TestSplitChargesOnlyTheUsedHalf(t *testing.T) {
	t.Setenv("NEF_HEAP", "1")
	d := newDrv(t)
	d.alloc(1024, 0)
	d.save(0)
	d.free(0)
	d.alloc(16, 0)
	d.save(1)
	d.free(1)
	got, code := run(t, d.finish(t, 0))
	if code != 0 {
		t.Fatalf("exit code %d, want 0:\n%s", code, got)
	}
	nums := heapLineValues(t, got)
	if nums[2] != 0 || nums[3] != 0 {
		t.Fatalf("切分后记账没有回到零：live %d / %d", nums[2], nums[3])
	}
}

func countOf(imps []runtime.Import, dll string) int {
	n := 0
	for _, imp := range imps {
		if imp.DLL == dll {
			n++
		}
	}
	return n
}
