// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// dirs_time_e2e_test.go covers the remaining four directory actions and time.sleep:
// file.make_directory, file.is_directory, file.rename, file.remove_directory, time.sleep.
// Error code rules: cannot-create and cannot-rename each get a new number (10046, 10047),
// removing an empty directory reuses 10041, only the sentence changes.

// TestFileCreateDirectory: creates one level of directory: new creation returns true, calling
// again returns false (already exists, not an error); a same-named file on the target path also
// returns false (Windows returns the "already exists" error code); only when the parent level does
// not exist does it throw 10046.
func TestFileCreateDirectory(t *testing.T) {
	dir := t.TempDir()
	gone := filepath.ToSlash(filepath.Join(dir, "没有的那一层", "里面"))
	newDir := filepath.ToSlash(filepath.Join(dir, "新建的这一层"))
	clash := filepath.ToSlash(filepath.Join(dir, "文件.txt"))
	got, code := run(t, `
let d:string = "`+newDir+`"
console.print(file.make_directory(d), file.is_directory(d))
console.print(file.make_directory(d))
`)
	want := "true true\nfalse\n"
	if got != want || code != 0 {
		t.Fatalf("the two directory creation cases are wrong:\n got %q code %d\nwant %q", got, code, want)
	}
	// Conflict with a same-named file: Windows returns the "already exists" error code, so it
	// returns false, does not throw.
	if err := os.WriteFile(filepath.Join(dir, "文件.txt"), []byte("甲"), 0o644); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	got, code = run(t, `console.print(file.make_directory("`+clash+`"), file.is_directory("`+clash+`"))`)
	if got != "false false\n" || code != 0 {
		t.Fatalf("hitting a same-named file should return false: %q code %d", got, code)
	}
	got, code = run(t, `console.print(file.make_directory("`+gone+`"))`)
	if code != 1 || !strings.Contains(got, "10046): cannot create this directory") {
		t.Fatalf("parent level missing should throw 10046: %q code %d", got, code)
	}
}

// TestFileIsDirectory: three cases each once: directory true, file false, not existing at all
// also false (only returns the judgment, does not throw).
// An empty path is "invalid parameter", throws the 10051 message, same number as file.exists.
func TestFileIsDirectory(t *testing.T) {
	dir := t.TempDir()
	aFile := filepath.Join(dir, "一个文件.txt")
	if err := os.WriteFile(aFile, []byte("甲"), 0o644); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	got, code := run(t, `
let d:string = "`+filepath.ToSlash(dir)+`"
console.print(file.is_directory(d), file.is_directory("`+filepath.ToSlash(aFile)+`"))
console.print(file.is_directory("`+filepath.ToSlash(filepath.Join(dir, "根本没有这一项"))+`"))
`)
	if got != "true false\nfalse\n" || code != 0 {
		t.Fatalf("is_directory three cases are wrong:\n got %q code %d", got, code)
	}
	got, code = run(t, `console.print(file.is_directory(""))`)
	if code != 1 || !strings.Contains(got, "10051): this path is not usable on this machine") {
		t.Fatalf("empty path should throw 10051: %q code %d", got, code)
	}
}

// TestFileRenameMovesFile: verifies renaming: old name disappears, new name exists, content moves
// with it; renaming a name that does not exist at all throws the 10047 message.
func TestFileRenameMovesFile(t *testing.T) {
	dir := t.TempDir()
	oldName := filepath.ToSlash(filepath.Join(dir, "旧的.txt"))
	newName := filepath.ToSlash(filepath.Join(dir, "新的.txt"))
	if err := os.WriteFile(filepath.Join(dir, "旧的.txt"), []byte("三段"), 0o644); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	got, code := run(t, `
let o:string = "`+oldName+`"
let n:string = "`+newName+`"
file.rename(o, n)
console.print(file.exists(o), file.exists(n), file.read(n))
`)
	want := "false true 三段\n"
	if got != want || code != 0 {
		t.Fatalf("改名不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
	got, code = run(t, `file.rename("`+filepath.ToSlash(filepath.Join(dir, "没有这个.nf"))+`", "`+newName+`")`)
	if code != 1 || !strings.Contains(got, "10047): cannot rename this file") {
		t.Fatalf("改一个不在的名字该抛 10047：%q 码 %d", got, code)
	}
}

// TestFileRemoveDirectory: an empty directory can be removed; a nonempty one raises 10041 with the
// "cannot remove directory" message. This version does not recurse into subdirectories or remove contents with the directory.
func TestFileRemoveDirectory(t *testing.T) {
	dir := t.TempDir()
	full := filepath.Join(dir, "里面有东西")
	if err := os.Mkdir(full, 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	if err := os.WriteFile(filepath.Join(full, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	empty := filepath.ToSlash(filepath.Join(dir, "空的一层"))
	got, code := run(t, `
let d:string = "`+empty+`"
console.print(file.make_directory(d), file.is_directory(d))
file.remove_directory(d)
console.print(file.is_directory(d))
`)
	want := "true true\nfalse\n"
	if got != want || code != 0 {
		t.Fatalf("空目录那一趟不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
	got, code = run(t, `file.remove_directory("`+filepath.ToSlash(full)+`")`)
	if code != 1 || !strings.Contains(got, "10041): cannot delete this directory") {
		t.Fatalf("里面有东西该抛 10041 那一句：%q 码 %d", got, code)
	}
}

// TestTimeSleep checks that waiting really happens (wall time is at least the requested milliseconds);
// a negative argument is not treated as "wait four billion milliseconds" - the negative side is treated as 0 and execution continues.
func TestTimeSleep(t *testing.T) {
	began := time.Now()
	got, code := run(t, `
time.sleep(400)
console.print("等完了")
`)
	spent := time.Since(began)
	if got != "等完了\n" || code != 0 {
		t.Fatalf("等一会儿不对: got %q 码 %d", got, code)
	}
	if spent < 300*time.Millisecond {
		t.Fatalf("只过了 %v，那 400 毫秒没等", spent)
	}
	got, code = run(t, `
time.sleep(0)
time.sleep(0 - 1)
console.print("负数没卡住")
`)
	if got != "负数没卡住\n" || code != 0 {
		t.Fatalf("0 与负的那一条不对：%q 码 %d", got, code)
	}
}
