// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// elemwant_e2e_test.go covers the other half of byte element expected type landing on the
// backend: after the checker recognizes each container item as byte, what is stored in the slot,
// read back, and printed should all be the same number - exactly matching the already-working
// `file.read_bytes` path result.
func TestByteLiteralCells(t *testing.T) {
	got, code := run(t, `
let xs:list<byte> = [0, 255, 128]
console.print(length(xs), xs[0], xs[1], xs[2])
xs[1] = 7
console.print(xs[1])
let d:dict<string, byte> = {"a": 7, "b": 200}
console.print(d["a"], d["b"])
let s:hashset<byte> = {1, 2, 2}
console.print(s.contains(2), s.contains(3), length(s))
`)
	want := "3 0 255 128\n7\n7 200\ntrue false 2\n"
	if got != want || code != 0 {
		t.Fatalf("byte literals landing in container are wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestByteLiteralSameAsReadBytes: the same byte sequence goes through two paths: one is a
// `list<byte>` literal (8 bytes per slot), the other is the `bytes` block returned by
// `file.read_bytes` (1 byte per slot). The numbers read back from both must be exactly the same -
// a mismatch means the type recognized at the element layer does not match the runtime slot, or
// the narrow-slot read method read too wide.
func TestByteLiteralSameAsReadBytes(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "three.bin")
	if err := os.WriteFile(p, []byte{0xFF, 0x00, 0x41}, 0o644); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	pp := filepath.ToSlash(p)
	got, code := run(t, `
let from_file:Bytes = file.read_bytes("`+pp+`")
let from_lit:list<byte> = [255, 0, 65]
console.print(from_file[0], from_file[1], from_file[2])
console.print(from_lit[0], from_lit[1], from_lit[2])
`)
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if code != 0 || len(lines) != 2 {
		t.Fatalf("both paths must run: got %q code %d", got, code)
	}
	if lines[0] != lines[1] {
		t.Fatalf("same byte sequence prints differently on two paths: file path %q, literal path %q", lines[0], lines[1])
	}
	if lines[0] != "255 0 65" {
		t.Fatalf("byte count is wrong: %q", lines[0])
	}
}
