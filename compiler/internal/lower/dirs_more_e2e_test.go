// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// dirs_more_e2e_test.go covers two directory and copy-related members:
// file.copy copies the whole file (overwrites if the target exists, consistent with file.write),
// file.ensure_directories creates all missing levels at once (using only kernel32's
// CreateDirectoryW, one level at a time).
// Both actually create and delete in a temporary directory.

// TestFileCopyOverwrites: copy one, then copy again to overwrite; error codes split two ways:
// source not existing is 10041, target being a directory is 10042.
func TestFileCopyOverwrites(t *testing.T) {
	dir := t.TempDir()
	d := filepath.ToSlash(dir)
	src := d + "/源.txt"
	dst := d + "/标.txt"
	got, code := run(t, `
let src:string = "`+src+`"
let dst:string = "`+dst+`"
file.write(src, "一")
file.copy(src, dst)
console.print(file.read(dst), file.size(dst))
file.write(src, "二二三")
file.copy(src, dst)
console.print(file.read(dst), file.size(dst))
console.print(file.exists(src), file.exists(dst))
`)
	want := "一 3\n二二三 9\ntrue true\n"
	if got != want || code != 0 {
		t.Fatalf("the copy case is wrong:\n got %q code %d\nwant %q", got, code, want)
	}

	got, code = run(t, `file.copy("`+d+`/没有这个文件.txt", "`+dst+`")`)
	if code != 1 || !strings.Contains(got, "10041): cannot read this file") {
		t.Fatalf("source not present got %q code %d, want the 10041 message", got, code)
	}
	// Target is a directory: CopyFileW does not accept this input, reports "cannot write"
	got, code = run(t, `file.copy("`+src+`", "`+d+`")`)
	if code != 1 || !strings.Contains(got, "10042): cannot write to this file") {
		t.Fatalf("target is a directory got %q code %d, want the 10042 message", got, code)
	}
	// Copy is byte-by-byte: binary content must not change after copying
	bin := d + "/二进制.bin"
	if err := os.WriteFile(bin, []byte{0xFF, 0xFE, 0x00, 0x41}, 0o644); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	got, code = run(t, `
let a:string = "`+bin+`"
let b:string = "`+d+`/副本.bin"
file.copy(a, b)
let left:Bytes = file.read_bytes(a)
let right:Bytes = file.read_bytes(b)
console.print(length(left), length(right))
let bad:int = 0
for (i:int from 0 until length(left)) {
    if (left[i] != right[i]) {
        bad = bad + 1
    }
}
console.print(bad)
`)
	if got != "4 4\n0\n" || code != 0 {
		t.Fatalf("byte-by-byte copy changed: got %q code %d", got, code)
	}
}

// TestFileCreateDirectories: creates three levels at once, calls again when already complete,
// returns false when the previous segment is a file.
// The difference from the single-level version is the judgment semantics: that one judges "was a
// new level created" (existing counts as false), this one judges "are the directories on this path
// complete" (already complete counts as true).
func TestFileCreateDirectories(t *testing.T) {
	dir := t.TempDir()
	d := filepath.ToSlash(dir)
	deep := d + "/甲/乙/丙"
	got, code := run(t, `
let deep:string = "`+deep+`"
console.print(file.ensure_directories(deep))
console.print(file.is_directory(deep))
console.print(file.ensure_directories(deep))
let p:string = path.join(deep, "写这里.txt")
file.write(p, "内容")
console.print(file.read(p))
console.print(file.ensure_directories(p + "/下面"))
console.print(file.ensure_directories("`+d+`/丁"))
`)
	want := "true\ntrue\ntrue\n内容\nfalse\ntrue\n"
	if got != want || code != 0 {
		t.Fatalf("一次建齐那几条不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
	if _, err := os.Stat(filepath.FromSlash(deep)); err != nil {
		t.Fatalf("程序说建齐了，磁盘上却没有：%v", err)
	}

	// existing directory answers true because the test is whether the chain is complete).
	one := filepath.ToSlash(filepath.Join(dir, "单独一层"))
	got, code = run(t, `
let one:string = "`+one+`"
console.print(file.ensure_directories(one), file.ensure_directories(one))
console.print(file.is_directory(one))
`)
	if got != "true true\ntrue\n" || code != 0 {
		t.Fatalf("单层那一条走多层这条路得到 %q 码 %d", got, code)
	}

	// A path that no longer fits any fixed buffer is converted in full; the operating
	// system refuses to create it, so the library reports "could not create" rather than
	// a conversion error.
	long := strings.Repeat("很长", 4000)
	got, code = run(t, `console.print(file.ensure_directories("`+long+`"))`)
	if got != "false\n" || code != 0 {
		t.Fatalf("长得离谱的路径得到 %q 码 %d，要 false", got, code)
	}
}
