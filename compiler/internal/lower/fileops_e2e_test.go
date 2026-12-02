// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fileops_e2e_test.go covers seven file-related members:
// three attributes (size/modified time/readonly), two directory (name/full path), two chunked
// (read a segment/overwrite a segment).
// Error code division: cannot get attribute is 10045, directory class is 10043; chunked read
// positions are counted in bytes, the end does not split code points.

// TestFileAttrs: measures three attributes together: byte count, seconds-scale, readonly flag.
// Modified time does not compare specific values (changes with time), only verifies it is "not
// later than the current time".
func TestFileAttrs(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(p, []byte("甲乙丙"), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	pp := filepath.ToSlash(p)
	got, code := run(t, `
let p:string = "`+pp+`"
console.print(file.size(p))
console.print(file.modified(p) <= time.now())
console.print(file.is_readonly(p))
`)
	if got != "9\ntrue\nfalse\n" || code != 0 {
		t.Fatalf("three attributes are wrong:\n got %q code %d\nwant %q", got, code, "9\ntrue\nfalse\n")
	}
	if err := os.Chmod(p, 0o444); err != nil {
		t.Fatalf("changing to readonly failed: %v", err)
	}
	got, code = run(t, `console.print(file.is_readonly("`+pp+`"))`)
	if got != "true\n" || code != 0 {
		t.Fatalf("readonly flag not recognized: got %q code %d", got, code)
	}
	if err := os.Chmod(p, 0o644); err != nil {
		t.Fatalf("changing back to writable failed: %v", err)
	}
}

// TestFileAttrCodes: verifies the two new error codes are each independent: path not existing is
// 10045, target being a directory is 10043.
// The design takes "two numbers each handle one thing", not merging directory class into the
// "cannot read" number.
func TestFileAttrCodes(t *testing.T) {
	dir := t.TempDir()
	gone := filepath.ToSlash(filepath.Join(dir, "没有这个文件.md"))
	asDir := filepath.ToSlash(dir)
	cases := []struct{ src, want string }{
		{`console.print(file.size("` + gone + `"))`, "10045): cannot get file attributes"},
		{`console.print(file.size("` + asDir + `"))`, "10043): that is a directory, not a file"},
		{`console.print(file.list_names("` + gone + `"))`, "10043): cannot open this directory"},
	}
	for _, c := range cases {
		got, code := run(t, c.src+"\n")
		if code != 1 || !strings.Contains(got, c.want) {
			t.Fatalf("%s got %q code %d, want to contain %q", c.src, got, code, c.want)
		}
	}
}

// TestFileListNamesAndPaths: covers this pair of members: the same directory, one returns names,
// one returns full paths.
// Dot entries (`.` and `..`) must not appear in the list - this directory holds only one file, and
// the length is the most direct evidence.
func TestFileListNamesAndPaths(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("hi"), 0o644); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	d := filepath.ToSlash(dir)
	got, code := run(t, `
let d:string = "`+d+`"
let names:list<string> = file.list_names(d)
let paths:list<string> = file.list_names_paths(d)
console.print(length(names), names[0])
console.print(length(paths))
console.print(paths[0] == path.join(d, "a.txt"))
`)
	want := "1 a.txt\n1\ntrue\n"
	if got != want || code != 0 {
		t.Fatalf("目录那两条不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestFileReadFromChunks checks two rules for chunked reads: positions are byte offsets, and a chunk never splits a code point in half.
// A three-byte character takes three bytes, so taking two bytes starting at byte one lands on two continuation bytes and returns empty text.
func TestFileReadFromChunks(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "three.txt")
	if err := os.WriteFile(p, []byte("甲乙丙"), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	pp := filepath.ToSlash(p)
	got, code := run(t, `
let p:string = "`+pp+`"
console.print(file.read_bytes_from(p, 0, 3) == "甲")
console.print(length(file.read_bytes_from(p, 1, 2)))
console.print(file.read_bytes_from(p, 3, 3) == "乙")
console.print(length(file.read_bytes_from(p, 0, 4)))
console.print(length(file.read_bytes_from(p, 999, 10)))
console.print(length(file.read_bytes_from(p, 0, 0)))
`)
	want := "true\n0\ntrue\n1\n0\n0\n"
	if got != want || code != 0 {
		t.Fatalf("分块读不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestFileWriteAtMiddle checks "overwriting a middle stretch": a six-byte file overwritten at byte
// three with two bytes keeps the head and tail and is not truncated; opening a missing file for writing reports 10042.
func TestFileWriteAtMiddle(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "abcdef.txt")
	if err := os.WriteFile(p, []byte("abcdef"), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	pp := filepath.ToSlash(p)
	got, code := run(t, `
let p:string = "`+pp+`"
file.write_at(p, 3, "XY")
console.print(file.read(p), file.size(p))
`)
	if got != "abcXYf 6\n" || code != 0 {
		t.Fatalf("盖中间那一段不对：\n got %q 码 %d\nwant %q", got, code, "abcXYf 6\n")
	}
	got, code = run(t, `file.write_at("`+
		filepath.ToSlash(filepath.Join(dir, "没有这个文件.txt"))+`", 0, "z")`)
	if code != 1 || !strings.Contains(got, "10042): cannot write to this file") {
		t.Fatalf("文件不在该报 10042：%q 码 %d", got, code)
	}
}
