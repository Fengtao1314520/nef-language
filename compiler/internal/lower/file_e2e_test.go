// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"neflang.org/nf/internal/exetest"
)

// runStdin is the same as run, additionally passing the input bytes to the artifact process's
// stdin.
func runStdin(t *testing.T, src, stdin string) (string, int) {
	t.Helper()
	r := exetest.RunStdin(t, build(t, src), "t.exe", stdin)
	return r.Stdout, r.Code
}

// TestFileReadWhole: reads the whole file. Covers three boundary behaviors together:
// length counts code points not bytes, the leading BOM is stripped, `\r\n` is preserved as-is.
// The path contains Chinese, also verifying the UTF-8→UTF-16 conversion.
func TestFileReadWhole(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "有中文.txt")
	if err := os.WriteFile(p, append([]byte("\xEF\xBB\xBF"), []byte("第一行\r\n第二行\n")...), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	got, code := run(t, `
let body:string = file.read("`+filepath.ToSlash(p)+`")
console.print(length(body))
console.print(body == "第一行`+"\\u000D"+`\n第二行\n")
console.print(length(file.read("`+filepath.ToSlash(p)+`")) )
`)
	if code != 0 {
		t.Fatalf("code %d, output %q", code, got)
	}
	want := "9\ntrue\n9\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// TestFileReadFails: pins two error codes: cannot open is 10041, read content not valid UTF-8 is
// 10044.
func TestFileReadFails(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "坏字节.bin")
	if err := os.WriteFile(bad, []byte{0xFF, 0xFE, 0x41}, 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	cases := []struct{ src, want string }{
		{`console.print(file.read("` + filepath.ToSlash(bad) + `"))`, "10044): file is not valid UTF-8"},
		{`console.print(file.read("` + filepath.ToSlash(filepath.Join(dir, "没有这个文件.txt")) + `"))`, "10041): cannot read this file"},
	}
	for _, c := range cases {
		got, code := run(t, c.src+"\n")
		if code != 1 || !strings.Contains(got, c.want) {
			t.Fatalf("%s got %q code %d, want to contain %q", c.src, got, code, c.want)
		}
	}
}

// TestConsoleReadLines: verifies line-by-line reading: the `\n` at the end of a line does not
// enter the result, and the `\r` before it is also removed;
// when there is no more readable content, returns null (an empty line returns text of length 0,
// the two are distinguishable).
func TestConsoleReadLines(t *testing.T) {
	got, code := runStdin(t, `
let a:string = console.read()
let b:string = console.read()
let c:string = console.read()
console.print(a == "hello", b == "带中文的一行", c == null)
`, "hello\r\n带中文的一行\n")
	want := "true true true\n"
	if got != want || code != 0 {
		t.Fatalf("got %q code %d, want %q", got, code, want)
	}
}

// TestConsoleReadChunkBoundary feeds a line longer than the 4 KiB read chunk, an empty line,
// and a last line with no newline. The reader must carry the bytes after a newline into the next
// call and must not treat a chunk boundary as end of line.
func TestConsoleReadChunkBoundary(t *testing.T) {
	input := strings.Repeat("x", 4094) + "\n" + strings.Repeat("y", 5000) + "\n\n" + "z"
	got, code := runStdin(t, `
let a:string = console.read()
let b:string = console.read()
let c:string = console.read()
let d:string = console.read()
console.print(length(a), length(b), length(c), length(d))
`, input)
	want := "4094 5000 0 1\n"
	if got != want || code != 0 {
		t.Fatalf("got %q code %d, want %q", got, code, want)
	}
}

// TestSampleLineCount: runs linecount.nf: args, file.read, split, dict, try/catch are all in this
// sample.
// dict's iteration order is not guaranteed, so what is checked is "did all expected lines appear",
// not the order.
func TestSampleLineCount(t *testing.T) {
	const path = "../../../samples/linecount.nf"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读样例失败：%v", err)
	}
	src := string(raw)
	dir := t.TempDir()
	p := filepath.Join(dir, "喂给linecount.nf.txt")
	if err := os.WriteFile(p, []byte("甲\n乙丙\n\n丁\n"), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	exe := buildAt(t, path, src)
	r := exetest.Run(t, exe, "linecount.exe", filepath.ToSlash(p))
	lines := map[string]bool{}
	for _, l := range strings.Split(strings.TrimSuffix(r.Stdout, "\n"), "\n") {
		lines[l] = true
	}
	want := []string{"length  1 :  2  lines", "length  2 :  1  lines", "length  0 :  2  lines"}
	for _, w := range want {
		if !lines[w] {
			t.Fatalf("linecount.nf跑出来是 %q 码 %d，缺了 %q", r.Stdout, r.Code, w)
		}
	}
	if r.Code != 0 {
		t.Fatalf("linecount.nf退出码 %d，要 0（输出 %q）", r.Code, r.Stdout)
	}

	// No argument at all: take the `exit (100, ...)` path
	none := exetest.Run(t, exe, "linecount.exe")
	if !strings.Contains(none.Stdout, "expected a file path") || none.Code != 100 {
		t.Fatalf("不给参数时得到 %q 码 %d，要含那句提醒、码 100", none.Stdout, none.Code)
	}

	// Path given but unreadable: after catching it must still fail, not print a line and exit 0
	bad := exetest.Run(t, exe, "linecount.exe", filepath.ToSlash(filepath.Join(dir, "没有这个文件.txt")))
	if !strings.Contains(bad.Stdout, "cannot read:  10041") || bad.Code != 1 {
		t.Fatalf("读不到那个文件时得到 %q 码 %d，要含「cannot read:  10041」、码 1", bad.Stdout, bad.Code)
	}
}

// TestArgsFromCommandLine runs the executable with real arguments: the script name itself does not
// count; a non-ASCII argument, an argument with a space, and one with a backslash must round-trip unchanged under Windows argument parsing.
func TestArgsFromCommandLine(t *testing.T) {
	exe := build(t, `
console.print(length(args))
for (i:int from 0 until length(args)) {
    console.print(i, args[i])
}
`)
	r := exetest.Run(t, exe, "t.exe", "甲", "带 空格", `a\b`, `"引号里的"`)
	want := "4\n0 甲\n1 带 空格\n2 a\\b\n3 \"引号里的\"\n"
	if r.Stdout != want || r.Code != 0 {
		t.Fatalf("得到 %q 码 %d，要 %q", r.Stdout, r.Code, want)
	}
	none := exetest.Run(t, exe, "t.exe")
	if none.Stdout != "0\n" || none.Code != 0 {
		t.Fatalf("一个参数都不给时得到 %q 码 %d，要 \"0\\n\" 码 0", none.Stdout, none.Code)
	}
}

// TestConsoleReadEmpty with no input: the first read must return null (not empty text), with no raise and no block.
// The blank-line path is pinned by TestConsoleReadLines.
func TestConsoleReadEmpty(t *testing.T) {
	got, code := runStdin(t, "console.print(console.read() == null)\n", "")
	if got != "true\n" || code != 0 {
		t.Fatalf("得到 %q 码 %d", got, code)
	}
}

// TestFileOpenLinesE2E verifies streaming UTF-8 line reading (BOM strip, CRLF/LF, blank line, EOF null),
// idempotent close(), and 10124 when reading after close().
func TestFileOpenLinesE2E(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "lines.txt")
	if err := os.WriteFile(p, []byte("\xef\xbb\xbf甲\r\n\n乙丙\n"), 0o644); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	src := `
let r:FileReader = file.open_lines("` + filepath.ToSlash(p) + `")
let lines:list<string> = []
while (true) {
    let ln:string = r.read_line()
    if (ln == null) {
        break
    }
    lines.add(take ln)
}
console.print(length(lines), lines[0], length(lines[1]), lines[2])
r.close()
r.close()
try {
    let _after:string = r.read_line()
} catch (code, msg, at) {
    console.print(code)
}
`
	got, code := run(t, src)
	want := "3 甲 0 乙丙\n10124\n"
	if code != 0 || got != want {
		t.Fatalf("file.open_lines E2E mismatch:\n got %q code %d\nwant %q", got, code, want)
	}
}
