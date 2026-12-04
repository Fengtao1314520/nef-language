// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package runtime_test

import (
	"encoding/binary"
	"strings"
	"testing"
	"unicode/utf16"

	"neflang.org/nf/internal/runtime"
	"neflang.org/nf/internal/x64"
)

// TestBorrowTableGrows drives the table past both the old 64-slot ceiling and the
// first heap allocation, then reads the count and the first and last borrowed handles.
func TestBorrowTableGrows(t *testing.T) {
	d := newDrv(t)
	for i := 0; i < 200; i++ {
		d.a.MovImm(x64.RCX, int64(1000+i))
		d.call("@borrow_add")
	}
	d.a.MovLoad(x64.RCX, x64.R12, runtime.StateAt("borrowTop"))
	d.call("@put_int")
	d.nl()
	d.a.MovLoad(x64.RAX, x64.R12, runtime.StateAt("borrowTable"))
	d.a.MovLoad(x64.RCX, x64.RAX, 0)
	d.call("@put_int")
	d.nl()
	d.a.MovLoad(x64.RAX, x64.R12, runtime.StateAt("borrowTable"))
	d.a.MovLoad(x64.RCX, x64.RAX, 199*16) // slots are now handle + caller position
	d.call("@put_int")
	d.nl()
	got, code := run(t, d.finish(t, 0))
	if got != "200\n1000\n1199\n" || code != 0 {
		t.Fatalf("借用表跨过 64 槽之后得到 %q 码 %d", got, code)
	}
}

// TestBorrowTablePastOnePage drives the table well past the first VirtualAlloc page. A
// request that stops at the recorded capacity looks fine while the page still has room,
// then writes straight over the end of the allocation; reading the last slot catches it.
func TestBorrowTablePastOnePage(t *testing.T) {
	d := newDrv(t)
	for i := 0; i < 400; i++ {
		d.a.MovImm(x64.RCX, int64(1000+i))
		d.call("@borrow_add")
	}
	d.a.MovLoad(x64.RAX, x64.R12, runtime.StateAt("borrowTable"))
	d.a.MovLoad(x64.RCX, x64.RAX, 399*16)
	d.call("@put_int")
	d.nl()
	got, code := run(t, d.finish(t, 0))
	if got != "1399\n" || code != 0 {
		t.Fatalf("borrow slot 399 = %q code=%d, want 1399", got, code)
	}
}

// TestBorrowedBlockThrowNamesBorrowSite checks the second half of the 16-byte slot: a
// 10097 must name the call that borrowed the block, even after the current position has
// moved on to the release point.
func TestBorrowedBlockThrowNamesBorrowSite(t *testing.T) {
	d := newDrv(t)
	// The caller's SetPos text, in the same string-object shape @put_str reads.
	pos := d.addString("t.nf:5:8")
	d.lea(pos, x64.RCX)
	d.a.MovStore(x64.R12, runtime.StThrowAt, x64.RCX)

	// A real heap block: static literals carry a zero header and are skipped by the guard.
	d.alloc(16, 0)
	d.save(0)
	d.a.MovLoad(x64.RCX, x64.RBP, -8)
	d.call("@borrow_add")

	// Forget the caller's position. The throw can only learn it from the borrow slot.
	d.a.Xor(x64.RAX, x64.RAX)
	d.a.MovStore(x64.R12, runtime.StThrowAt, x64.RAX)
	d.a.MovLoad(x64.RCX, x64.RBP, -8)
	d.call("@free_guarded")

	got, code := run(t, d.finish(t, 0))
	want := "error (10097): the block to reclaim is currently borrowed (at t.nf:5:8)\n"
	if got != want || code != 1 {
		t.Fatalf("10097 没带上借用来源：\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestWideCommandLineGrows places a command line with a 5000-character argument in the
// host cmdW slot, then checks that @args returns one argument of exactly that length.
func TestWideCommandLineGrows(t *testing.T) {
	d := newDrv(t)
	arg := strings.Repeat("x", 5000)
	wide := utf16.Encode([]rune("prog " + arg))
	wide = append(wide, 0)
	data := make([]byte, len(wide)*2)
	for i, r := range wide {
		binary.LittleEndian.PutUint16(data[i*2:], r)
	}
	off := len(d.data)
	d.data = append(d.data, data...)
	d.staticAddr(t, "cmdW", x64.RAX)
	d.lea(off, x64.RBX)
	d.a.MovStore(x64.RAX, 0, x64.RBX)

	d.call("@args")
	d.save(0)
	d.a.MovLoad(x64.RCX, x64.RAX, runtime.CellLen)
	d.call("@put_int")
	d.nl()
	d.a.MovLoad(x64.RCX, x64.RBP, -8)
	d.a.MovImm(x64.RDX, 0)
	d.call("@list_at")
	d.a.MovLoad(x64.RCX, x64.RAX, 0)
	d.a.MovLoad(x64.RCX, x64.RCX, runtime.StrBytes)
	d.call("@put_int")
	d.nl()
	got, code := run(t, d.finish(t, 0))
	if got != "1\n5000\n" || code != 0 {
		t.Fatalf("长命令行得到 %q 码 %d", got, code)
	}
}

// TestToWideGrows checks the same dynamic buffer on the path side: a 5000-byte path
// must convert fully instead of stopping at the old 4096-wide-character cap.
func TestToWideGrows(t *testing.T) {
	d := newDrv(t)
	d.lea(d.addString(strings.Repeat("x", 5000)), x64.RCX)
	d.a.LeaMem(x64.RDX, x64.R12, runtime.StateAt("wPath"))
	d.call("@to_wide")
	d.a.Mov(x64.RCX, x64.RAX)
	d.call("@put_int")
	d.nl()
	got, code := run(t, d.finish(t, 0))
	if got != "10000\n" || code != 0 {
		t.Fatalf("长路径转换得到 %q 码 %d", got, code)
	}
}
