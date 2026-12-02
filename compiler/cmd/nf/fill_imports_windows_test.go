// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// fill_imports_windows_test.go pins the back-fill on the "run directly in memory" side: with no
// loader to fill the import table, the host must ask for each address by the module name each
// slot carries, and asking the wrong module fills in somebody else's function. The network layer
// adds two modules at once (winsock and winhttp), so this is fixed first.
package main

import (
	"encoding/binary"
	"syscall"
	"testing"

	"neflang.org/nf/internal/pe"
)

func allocPage(t *testing.T) uintptr {
	t.Helper()
	// Must use the same path the host uses to place the image: VirtualAlloc is not in Go's
	// syscall package, so ask kernel32 directly.
	p, _, errno := syscall.SyscallN(procVirtualAlloc.Addr(), 0, uintptr(0x1000),
		uintptr(memCommitReserve), uintptr(pageExecuteReadWrite))
	if p == 0 {
		t.Fatalf("cannot allocate a page of memory: %v", errno)
	}
	free := kernel32.NewProc("VirtualFree")
	t.Cleanup(func() { syscall.SyscallN(free.Addr(), p, 0, 0x8000 /* MEM_RELEASE */) })
	return p
}

func readSlots(t *testing.T, base uintptr, n int) []uint64 {
	t.Helper()
	bs, ok := procReader{}.Read(base, 8*n)
	if !ok {
		t.Fatalf("cannot read back the %d import addresses", n)
	}
	out := make([]uint64, n)
	for i := range out {
		out[i] = binary.LittleEndian.Uint64(bs[i*8:])
	}
	return out
}

// TestFillImportsAsksEachModuleOnce asks one function from each of three real modules: kernel32
// and ntdll are already loaded in every process, ws2_32 is the one not yet loaded in this run -
// the third is what truly exercises "use LoadLibraryW rather than GetModuleHandleW": the latter
// returns 0 for an unloaded module, and filling in a zero address is a null pointer.
func TestFillImportsAsksEachModuleOnce(t *testing.T) {
	base := allocPage(t)
	slots := []pe.IatSlot{
		{At: 0, DLL: "kernel32.dll", Name: "WriteFile"},
		{At: 8, DLL: "ntdll.dll", Name: "RtlGetVersion"},
		{At: 16, DLL: "ws2_32.dll", Name: "WSAStartup"},
	}
	if code := fillImports(base, slots); code != 0 {
		t.Fatalf("import table not filled, exit code %d", code)
	}
	got := readSlots(t, base, len(slots))
	want := []uintptr{
		kernel32.NewProc("WriteFile").Addr(),
		syscall.NewLazyDLL("ntdll.dll").NewProc("RtlGetVersion").Addr(),
		syscall.NewLazyDLL("ws2_32.dll").NewProc("WSAStartup").Addr(),
	}
	for i, w := range want {
		if got[i] == 0 {
			t.Fatalf("%s slot has no address", slots[i].DLL)
		}
		if got[i] != uint64(w) {
			t.Fatalf("%s slot is %x, want %x (asking the wrong module gives this mismatch)",
				slots[i].DLL, got[i], w)
		}
	}
}

// TestFillImportsRefusesAnUnknownModule pins the failure side: an unresolvable module must be
// named, and control flow must not jump into a null address.
func TestFillImportsRefusesAnUnknownModule(t *testing.T) {
	base := allocPage(t)
	slots := []pe.IatSlot{{At: 0, DLL: "nef_no_such_module.dll", Name: "WriteFile"}}
	if code := fillImports(base, slots); code != 1 {
		t.Fatalf("asking for a nonexistent module should return 1, got %d", code)
	}
	if got := readSlots(t, base, 1); got[0] != 0 {
		t.Fatalf("if filling did not succeed, nothing should be written to that slot, actually %x", got[0])
	}
}
