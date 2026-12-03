// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// proc_run_e2e_test.go covers the synchronous process tier: both output streams are captured
// concurrently, the working directory is honoured, a non-zero exit code is returned verbatim,
// failed starts keep the old 10111 error, and repeated calls do not grow the language heap.
// All children are cmd.exe; no third-party program is needed on Windows.

func TestProcessRunBasicAndNonZero(t *testing.T) {
	got, code := run(t, `
let r:ProcessResult = process.run("cmd.exe /c \"echo out & echo err 1>&2 & exit 7\"")
console.print(r.exit_code, length(r.stdout) > 0, length(r.stderr) > 0)
let q:ProcessResult = process.run("cmd.exe /c exit 0")
console.print(q.exit_code, length(q.stdout), length(q.stderr))
`)
	want := "7 true true\n0 0 0\n"
	if got != want || code != 0 {
		t.Fatalf("同步执行那一趟不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

func TestProcessRunDrainsBothStreams(t *testing.T) {
	// 1500 lines of 50 digits = 76,500 bytes on each stream. A reader that waited for the
	// child to finish before reading the other pipe would deadlock on the first full pipe.
	const line = "12345678901234567890123456789012345678901234567890"
	quote := func(s string) string { return strings.ReplaceAll(s, `"`, `\"`) }
	outCmd := quote(`cmd.exe /c "for /L %i in (1,1,1500) do @echo ` + line + `"`)
	errCmd := quote(`cmd.exe /c "for /L %i in (1,1,1500) do @echo ` + line + ` 1>&2"`)
	src := `let o:ProcessResult = process.run("` + outCmd + `")
let e:ProcessResult = process.run("` + errCmd + `")
console.print(o.exit_code, length(o.stdout) > 65536, length(o.stderr))
console.print(e.exit_code, length(e.stdout), length(e.stderr) > 65536)
`
	got, code := run(t, src)
	want := "0 true 0\n0 0 true\n"
	if got != want || code != 0 {
		t.Fatalf("双流大输出不对（可能死锁或截断）：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

func TestProcessRunWorkingDirectory(t *testing.T) {
	dir := filepath.ToSlash(t.TempDir())
	got, code := run(t, `let r:ProcessResult = process.run("cmd.exe /c cd", "`+dir+`")
console.print(text.from_bytes(r.stdout))
let q:ProcessResult = process.run("cmd.exe /c cd", "")
console.print(q.exit_code, length(q.stdout) > 0, r.exit_code)
`)
	if code != 0 {
		t.Fatalf("工作目录那一趟退出码 %d：%q", code, got)
	}
	lines := strings.Split(strings.TrimSpace(got), "\n")
	shown := strings.ReplaceAll(lines[0], `\`, "/")
	if !strings.Contains(shown, dir) {
		t.Fatalf("子进程没在指定目录里启动：%q，目录 %q", got, dir)
	}
	if len(lines) < 2 || strings.TrimSpace(lines[len(lines)-1]) != "0 true 0" {
		t.Fatalf("空工作目录没回落到当前目录：%q", got)
	}
}

func TestProcessRunNotFound(t *testing.T) {
	got, code := run(t, `let r:ProcessResult = process.run("没有这个程序.exe")
`)
	if code != 1 || !strings.Contains(got, "10111): failed to start process (system code 2)") {
		t.Fatalf("不存在的程序该抛 10111：got %q 码 %d", got, code)
	}
}

func TestProcessRunNoHeapGrowth(t *testing.T) {
	tmpl := `let total:int = 0
for (i:int from 0 until @N@) {
    let r:ProcessResult = process.run("cmd.exe /c exit 0")
    total = total + r.exit_code + length(r.stdout) + length(r.stderr)
}
console.print(total)
`
	a := heapAt(t, strings.ReplaceAll(tmpl, "@N@", strconv.Itoa(20)))
	b := heapAt(t, strings.ReplaceAll(tmpl, "@N@", strconv.Itoa(120)))
	if per := float64(b-a) / 100; per > 64 {
		t.Errorf("每轮同步执行的堆增长 %.1f 字节，不该持续涨（%d -> %d）", per, a, b)
	}
}
