// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package pe

import (
	"bytes"
	"debug/pe"
	"testing"
)

// TestParseWithDebugPe reads the product with Go's built-in debug/pe.
// It is a real implementation; if the header is assembled wrong, it refuses first, which is far
// more useful than the three words "cannot run".
//
// A pitfall once fallen into: the PE32+ magic is 0x20b; writing 0x10b (that is the 32-bit one)
// makes the loader only drop "not a valid Win32 application", while debug/pe reports the data
// directory count does not match.
func TestParseWithDebugPe(t *testing.T) {
	f, err := pe.NewFile(bytes.NewReader(helloExe(t)))
	if err != nil {
		t.Fatalf("debug/pe does not recognize this product: %v", err)
	}
	oh, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok {
		t.Fatal("the optional header was not recognized as PE32+")
	}
	if oh.Magic != 0x20b {
		t.Fatalf("magic is %x, want 0x20b", oh.Magic)
	}
	if len(f.Sections) != 3 {
		t.Fatalf("there should be three sections, .text, .data and .rsrc, actually %d", len(f.Sections))
	}
	if d := oh.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_IMPORT]; d.VirtualAddress == 0 || d.Size != 40 {
		t.Fatalf("the import table directory is not pointed correctly: %x:%x", d.VirtualAddress, d.Size)
	}
	if d := oh.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_RESOURCE]; d.VirtualAddress == 0 || d.Size == 0 {
		t.Fatalf("the resource directory is not pointed correctly: %x:%x", d.VirtualAddress, d.Size)
	}
}
