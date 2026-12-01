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
	want := []string{"长 1 的行有 2 行", "长 2 的行有 1 行", "长 0 的行有 2 行"}
	for _, w := range want {
		if !lines[w] {
			t.Fatalf("linecount.nf跑出来是 %q 码 %d，缺了 %q", r.Stdout, r.Code, w)
		}
	}
	if r.Code != 0 {
		t.Fatalf("linecount.nf退出码 %d，要 0（输出 %q）", r.Code, r.Stdout)
	}

	// 一个参数都不给：走 exit (100, …) 那条路径
	none := exetest.Run(t, exe, "linecount.exe")
	if !strings.Contains(none.Stdout, "要给我一个文件路径") || none.Code != 100 {
		t.Fatalf("不给参数时得到 %q 码 %d，要含那句提醒、码 100", none.Stdout, none.Code)
	}

	// 路径给了但读不到：接住之后仍然要报失败，不能印一句就退出 0
	bad := exetest.Run(t, exe, "linecount.exe", filepath.ToSlash(filepath.Join(dir, "没有这个文件.txt")))
	if !strings.Contains(bad.Stdout, "读不了: 10041") || bad.Code != 1 {
		t.Fatalf("读不到那个文件时得到 %q 码 %d，要含「读不了: 10041」、码 1", bad.Stdout, bad.Code)
	}
}

// TestArgsFromCommandLine 实际携带参数运行产物：脚本名本身不计入；中文参数、含空格的一项、
// 含反斜杠的一项都要原样返回（按 Windows 的参数解析规则）。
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

// TestConsoleReadEmpty 没有输入时：第一次读取就应得到 null（不是空文本），不抛出也不阻塞。
// 空行那一路由 TestConsoleReadLines 钉住。
func TestConsoleReadEmpty(t *testing.T) {
	got, code := runStdin(t, "console.print(console.read() == null)\n", "")
	if got != "true\n" || code != 0 {
		t.Fatalf("得到 %q 码 %d", got, code)
	}
}
