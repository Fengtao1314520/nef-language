// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package runtime_test

import (
	"testing"

	"neflang.org/nf/internal/x64"
)

// TestProcessGenerationalHandleReuse calls the process runtime directly: the first wait must free
// its table slot, the next start must reuse that slot with a new generation, and closing the stale
// handle must not affect the new child. The wait on the new handle is the proof that its OS handle
// survived the stale close.
func TestProcessGenerationalHandleReuse(t *testing.T) {
	d := newDrv(t)
	cmd := d.addString("cmd.exe /c exit 0")

	d.lea(cmd, x64.RCX)
	d.call("@proc_start")
	d.save(0) // first handle

	d.printHandleParts(0)
	d.a.MovLoad(x64.RCX, x64.RBP, -8)
	d.call("@proc_wait")
	d.a.Mov(x64.RCX, x64.RAX)
	d.call("@put_int") // exit code of the first child
	d.nl()

	d.lea(cmd, x64.RCX)
	d.call("@proc_start")
	d.save(1) // second handle, expected to reuse the slot

	d.printHandleParts(1)
	d.a.MovLoad(x64.RCX, x64.RBP, -8)
	d.call("@proc_close") // stale handle: must be a no-op
	d.a.MovLoad(x64.RCX, x64.RBP, -16)
	d.call("@proc_wait") // still valid: the stale close did not kill it
	d.a.Mov(x64.RCX, x64.RAX)
	d.call("@put_int")
	d.nl()

	got, code := run(t, d.finish(t, 0))
	want := "1\n1\n0\n2\n1\n0\n"
	if got != want || code != 0 {
		t.Fatalf("generational process handle: got %q code %d, want %q", got, code, want)
	}
}

// printHandleParts prints the generation and the 1-based flat index of a saved handle.
func (d *drv) printHandleParts(n int) {
	off := int32(-8 * (n + 1))
	d.a.MovLoad(x64.RCX, x64.RBP, off)
	d.a.ShrImm(x64.RCX, 32)
	d.call("@put_int")
	d.nl()
	d.a.MovLoad(x64.RCX, x64.RBP, off)
	d.a.ShlImm(x64.RCX, 32)
	d.a.ShrImm(x64.RCX, 32)
	d.call("@put_int")
	d.nl()
}
