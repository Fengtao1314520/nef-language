// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// main_test.go pins the command-line side too: `nf file.nf` is "compile in memory and run
// directly", and its output must be byte-for-byte identical to the exe sealed from the same
// chain.
//
// These can only spawn real subprocesses: the artifact's exit is ExitProcess, and running it in
// the test process would take the test down with it.
package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/exetest"
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/pkgload"
)

// stackLine is the line to expect when that stack line is hit. The message is printed by the
// runtime; the stack test in internal/lower pins the same sentence, written in both places, so
// changing the runtime message fails both tests.
const stackLine = "error (10093): call nesting too deep, stack exhausted\n"

var (
	cachedNfOnce sync.Once
	cachedNfPath string
	cachedNfErr  error
)

// nfExe builds a fresh nf once per test binary run into a fixed temp path so firewall rules remain stable.
func nfExe(t *testing.T) string {
	t.Helper()
	cachedNfOnce.Do(func() {
		dir := filepath.Join(os.TempDir(), "nf-test-bin")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			cachedNfErr = err
			return
		}
		out := filepath.Join(dir, "nf.exe")
		cmd := exec.Command("go", "build", "-o", out, "./cmd/nf")
		cmd.Dir = moduleDir(t)
		if b, err := cmd.CombinedOutput(); err != nil {
			cachedNfErr = &execBuildError{err: err, out: string(b)}
			return
		}
		cachedNfPath = out
	})
	if cachedNfErr != nil {
		t.Fatalf("building nf failed: %v", cachedNfErr)
	}
	return cachedNfPath
}

type execBuildError struct {
	err error
	out string
}

func (e *execBuildError) Error() string {
	return e.err.Error() + "\n" + e.out
}

// repoRoot is one level above the Go project: the three sample programs live under samples/ there.
func repoRoot(t *testing.T) string {
	t.Helper()
	return filepath.Dir(moduleDir(t))
}

// moduleDir is the Go project level (where go.mod lives); building nf must run there:
// the test's own working directory is cmd/nf, two levels up is it.
func moduleDir(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatalf("cannot determine working directory: %v", err)
	}
	return filepath.Dir(filepath.Dir(wd))
}

func runNf(t *testing.T, exe string, args ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(exe, args...)
	var out, errOut strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &errOut
	err := cmd.Run()
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("cannot run nf: %v (%s)", err, errOut.String())
		}
		code = ee.ExitCode()
	}
	if errOut.Len() > 0 {
		t.Logf("nf stderr: %q", errOut.String())
	}
	return out.String(), code
}

// TestBuildAddsExeSuffix pins `-o` as a base name: the local suffix is appended when missing
// and never doubled. A product without one cannot be started by double-clicking, and another
// program looking for "name.exe" only gets "file not found".
func TestBuildAddsExeSuffix(t *testing.T) {
	nf := nfExe(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "tiny.nf")
	if err := os.WriteFile(src, []byte("console.print(1 + 2)\n"), 0o644); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	base := filepath.Join(dir, "app")
	if _, code := runNf(t, nf, "build", src, "-o", base); code != 0 {
		t.Fatalf("nf build -o without suffix exit code is %d", code)
	}
	if _, err := os.Stat(base + ".exe"); err != nil {
		t.Fatalf("name without suffix did not produce .exe: %v", err)
	}
	if _, err := os.Stat(base); err == nil {
		t.Fatal("appended suffix but also left a product without suffix")
	}
	one := filepath.Join(dir, "one.exe")
	if _, code := runNf(t, nf, "build", src, "-o", one); code != 0 {
		t.Fatalf("nf build -o with suffix exit code is %d", code)
	}
	if _, err := os.Stat(one + ".exe"); err == nil {
		t.Fatal("name already had suffix, doubled it")
	}
	out, err := exec.Command(one).Output()
	if err != nil {
		t.Fatalf("running product failed: %v", err)
	}
	if string(out) != "3\n" {
		t.Fatalf("product gave %q, want \"3\\n\"", string(out))
	}
}

// TestRunInMemoryMatchesExe same program, two paths: run in memory and run the product itself,
// output must be identical.
func TestRunInMemoryMatchesExe(t *testing.T) {
	nf := nfExe(t)
	root := repoRoot(t)
	src := filepath.Join(root, "samples", "shopping.nf")
	jit, code := runNf(t, nf, src)
	if jit != "total  3  items, character count:  7\ndone\n" || code != 0 {
		t.Fatalf("in-memory run got %q code %d", jit, code)
	}
	out := filepath.Join(t.TempDir(), "shopping.exe")
	if _, code := runNf(t, nf, "build", src, "-o", out); code != 0 {
		t.Fatalf("nf build exit code is %d", code)
	}
	cmd := exec.Command(out)
	b, err := cmd.Output()
	if err != nil {
		t.Fatalf("running product failed: %v", err)
	}
	if string(b) != jit {
		t.Fatalf("product gave %q, in-memory run gave %q, two paths differ", string(b), jit)
	}
}

// TestRunPassesArgs arguments must really reach `args`; the script name itself is not one;
// when none are given, linecount.nf goes through exit (100, …), and that number must become the
// process exit code as-is.
func TestRunPassesArgs(t *testing.T) {
	nf := nfExe(t)
	root := repoRoot(t)
	src := filepath.Join(root, "samples", "linecount.nf")
	p := filepath.Join(t.TempDir(), "input.txt")
	if err := os.WriteFile(p, []byte("甲\n乙丙\n"), 0o644); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	got, code := runNf(t, nf, src, p)
	if code != 0 {
		t.Fatalf("linecount.nf with args, exit code %d, output %q", code, got)
	}
	for _, w := range []string{"length  1 :  1  lines", "length  2 :  1  lines"} {
		if !strings.Contains(got, w) {
			t.Fatalf("output %q missing %q", got, w)
		}
	}
	none, code := runNf(t, nf, src)
	if code != 100 || !strings.Contains(none, "expected a file path") {
		t.Fatalf("no args got %q code %d, want the reminder and code 100", none, code)
	}
}

// TestRunProjectByPath pins the "point at a file inside from outside the project directory and
// run it" rule: `nf someDir/main.nf` where main.nf writes `import ... from "./stock.nf"` - the
// paths computed by loading, checking, and lowering-to-execution-order must all be the same name.
// If each goes its own way - filepath.Join strips "./", lowering only trims "./" at the head of
// the whole string - running from outside the project directory reports "the backend cannot
// recognize the file someDir/./stock.nf", while cd-ing into the directory and running is fine.
// Now all three share the one rule from check.ResolveImportPath.
func TestRunProjectByPath(t *testing.T) {
	nf := nfExe(t)
	src := filepath.Join(repoRoot(t), "compiler", "testdata", "toplevel", "main.nf")
	want := "3 甲乙丙 3\n"
	jit, code := runNf(t, nf, src)
	if jit != want || code != 0 {
		t.Fatalf("running this two-file project directly by path: %q code %d, want %q", jit, code, want)
	}
	out := filepath.Join(t.TempDir(), "toplevel.exe")
	if _, code := runNf(t, nf, "build", src, "-o", out); code != 0 {
		t.Fatalf("the exit code of nf build is %d", code)
	}
	b, err := exec.Command(out).Output()
	if err != nil {
		t.Fatalf("failed to run the product: %v", err)
	}
	if string(b) != want {
		t.Fatalf("the product gives %q, running directly in memory gives %q", string(b), jit)
	}
}

// TestRunReportsBadProgram does not execute when the frontend does not pass: the error must say
// clearly which one it is, exit code 1.
func TestRunReportsBadProgram(t *testing.T) {
	nf := nfExe(t)
	p := filepath.Join(t.TempDir(), "坏程序.nf")
	if err := os.WriteFile(p, []byte("let x:int = \"不是数\"\n"), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	_, code := runNf(t, nf, p)
	if code != 1 {
		t.Fatalf("the exit code of the bad program is %d, want 1", code)
	}
}

// TestVersionRunsQuietly pins `nf version`: scripts use it to probe "is it installed" and
// "for which platform", so it does not read files, does not write to stderr, the exit code is
// always 0, and the one line it prints is "nf <version> windows-x64".
func TestVersionRunsQuietly(t *testing.T) {
	nf := nfExe(t)
	out, code := runNf(t, nf, "version")
	if code != 0 {
		t.Fatalf("nf version 退出码 %d，要 0", code)
	}
	line := strings.TrimRight(out, "\r\n")
	if !strings.HasPrefix(line, "nf ") || !strings.HasSuffix(line, " windows-x64") {
		t.Fatalf("`nf version` 该印「nf <版本号> windows-x64」，得到 %q", out)
	}
	if strings.Contains(line, "\n") {
		t.Fatalf("版本号就该一行，得到 %q", out)
	}
}

// TestIRSubcommandPrintsDump pins the `nf ir` command line entry: `nf ir file.nf` prints the lowered
// intermediate code, byte-for-byte identical to `ir.Dump` in the unit tests, without writing any file; a front-end failure exits 1, a missing file 2.
func TestIRSubcommandPrintsDump(t *testing.T) {
	nf := nfExe(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "两个数.nf")
	if err := os.WriteFile(src, []byte("let n:int = 2\nconsole.print(n + 1)\n"), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	got, code := runNf(t, nf, "ir", src)
	if code != 0 {
		t.Fatalf("`nf ir` 退出码 %d，要 0", code)
	}
	if want := dumpInProcess(t, src); got != want {
		t.Fatalf("`nf ir` 印的不是 `ir.Dump` 那一份：\n got %d 字节\nwant %d 字节", len(got), len(want))
	}
	if !strings.Contains(got, "func nef.main (slots=") || !strings.HasPrefix(got, "globals=") {
		t.Fatalf("印出来的不像中间码：\n%s", got)
	}
	// A read-only command must not leave artifacts behind.
	if b, err := os.ReadDir(dir); err == nil {
		for _, one := range b {
			if strings.HasSuffix(one.Name(), ".exe") {
				t.Fatalf("`nf ir` 落了一份产物 %s", one.Name())
			}
		}
	}
	if _, code := runNf(t, nf, "ir"); code != 2 {
		t.Fatalf("`nf ir` 不给文件该是码 2，得到 %d", code)
	}
	bad := filepath.Join(dir, "坏程序.nf")
	if err := os.WriteFile(bad, []byte("let x:int = \"不是数\"\n"), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	if _, code := runNf(t, nf, "ir", bad); code != 1 {
		t.Fatalf("前端没过时 `nf ir` 该是码 1，得到 %d", code)
	}
}

// dumpInProcess runs the same pipeline (load → check → lower) inside the test process and returns the `ir.Dump` text,
// so the CLI output can be compared with what the same compiler computed, not a separate printing implementation.
func dumpInProcess(t *testing.T, path string) string {
	t.Helper()
	entry := filepath.ToSlash(path)
	prog := &check.Program{Entry: entry}
	seen := map[string]bool{}
	if !load(prog, entry, seen, pkgload.New(), "") {
		t.Fatalf("装载 %s 没过", entry)
	}
	p, ok := compileIR(prog)
	if !ok {
		t.Fatalf("降级 %s 没过", entry)
	}
	return ir.Dump(p)
}

// TestTokensSubcommandPrintsStream pins the `nf tokens file.nf` command used by the site's syntax-highlighting check
// TestTokensSubcommandPrintsStream pins `nf tokens file.nf` — the reference the site's
// highlight check reads. One "kind:text" per line, end-of-line tokens printed as `nl:\n`,
// no eof line, exit 2 without a file, exit 1 with a line/column message on stderr when lexing fails.
func TestTokensSubcommandPrintsStream(t *testing.T) {
	nf := nfExe(t)
	dir := t.TempDir()
	src := filepath.Join(dir, "两个数.nf")
	if err := os.WriteFile(src, []byte("let n:int = 2\nconsole.print(n + 1)\n"), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	want := "name:let\nname:n\nop::\nname:int\nop:=\nnum:2\nnl:\\n\n" +
		"name:console\nop:.\nname:print\nop:(\nname:n\nop:+\nnum:1\nop:)\nnl:\\n\n"
	got, code := runNf(t, nf, "tokens", src)
	if code != 0 {
		t.Fatalf("`nf tokens` 退出码 %d，要 0", code)
	}
	if got = strings.ReplaceAll(got, "\r\n", "\n"); got != want {
		t.Fatalf("`nf tokens` 给\n%s\n要\n%s", got, want)
	}
	if _, code := runNf(t, nf, "tokens"); code != 2 {
		t.Fatalf("`nf tokens` 不给文件该是码 2，得到 %d", code)
	}
	bad := filepath.Join(dir, "坏文件.nf")
	if err := os.WriteFile(bad, []byte("let x = \"\n"), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	cmd := exec.Command(nf, "tokens", bad)
	errOut := &strings.Builder{}
	cmd.Stderr = errOut
	if err := cmd.Run(); err == nil {
		t.Fatalf("词法不过的 `nf tokens` 居然退了 0")
	} else if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 1 {
		t.Fatalf("词法不过时 `nf tokens` 该是码 1，得到 %v", err)
	}
	if s := errOut.String(); !strings.Contains(s, ":1:10: error:") {
		t.Fatalf("词法错误该说清行列，标准错误得到 %q", s)
	}
}

// TestDeepRecursionSameInBothModes pins that the "stack exhausted" message is byte-for-byte identical in direct execution and in a built binary.
// The threshold is computed as "stack base for this segment minus the language-mandated 8 MiB", and both paths read the same
// `pe.StackReserve` value: the binary header records it and direct execution requests that much stack for the thread. If they diverge, the symptom is
// the same program printing a diagnostic on one path and being killed outright by the operating system on the other.
// Both programs share testdata/stack/ with the stack tests in internal/lower.
func TestDeepRecursionSameInBothModes(t *testing.T) {
	nf := nfExe(t)
	src := filepath.Join(moduleDir(t), "testdata", "stack", "deep.nf")
	cmd := exec.Command(nf, src)
	var ranOut, ranErr strings.Builder
	cmd.Stdout = &ranOut
	cmd.Stderr = &ranErr
	err := cmd.Run()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		t.Fatalf("running nf failed: %v", err)
	}
	if ranOut.String() != "" || ranErr.String() != stackLine || code != 1 {
		t.Fatalf("直跑收尾不对：\n stdout %q stderr %q 码 %d\nwant stderr %q 码 1", ranOut.String(), ranErr.String(), code, stackLine)
	}
	built := filepath.Join(t.TempDir(), "deep.exe")
	if _, code := runNf(t, nf, "build", src, "-o", built); code != 0 {
		t.Fatalf("编产物没成功，退出码 %d", code)
	}
	r := exetest.RunPath(t, built)
	if r.Stdout != ranOut.String() || r.Stderr != ranErr.String() || r.Code != code {
		t.Fatalf("两条路收尾不一样：直跑 out=%q err=%q 码 %d；产物 out=%q err=%q 码 %d",
			ranOut.String(), ranErr.String(), code, r.Stdout, r.Stderr, r.Code)
	}
}

// TestLSPSubcommandSpeaksProtocol pins the `nf lsp` path: the first byte on standard output is the framing header.
// Any extra line at startup (a version number or a banner) invalidates the protocol session, and only launching a real
// process catches that. After exit the process code must be 0 so the editor does not report "server exited unexpectedly".
func TestLSPSubcommandSpeaksProtocol(t *testing.T) {
	nf := nfExe(t)
	cmd := exec.Command(nf, "lsp")
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatalf("接不上标准输入：%v", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("接不上标准输出：%v", err)
	}
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	if err := cmd.Start(); err != nil {
		t.Fatalf("起不来 nf lsp：%v", err)
	}

	req := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{}}}`
	quit := `{"jsonrpc":"2.0","method":"exit"}`
	if _, err := io.WriteString(stdin, lspFrame(req)+lspFrame(quit)); err != nil {
		t.Fatalf("喂不进报文：%v", err)
	}
	stdin.Close()

	out, err := io.ReadAll(stdout)
	if err != nil {
		t.Fatalf("读不回报文：%v", err)
	}
	if err := cmd.Wait(); err != nil {
		t.Fatalf("nf lsp 这一趟没干净收尾：%v（标准错误 %q）", err, errOut.String())
	}
	if !bytes.HasPrefix(out, []byte("Content-Length: ")) {
		t.Fatalf("标准输出的头一个字节不是分帧头，前 40 字节是 %q", out[:min(40, len(out))])
	}
	if !bytes.Contains(out, []byte(`"textDocumentSync"`)) {
		t.Errorf("initialize 的答复里没有 textDocumentSync：%q", out)
	}
	if errOut.Len() > 0 {
		t.Logf("nf lsp 的标准错误：%q", errOut.String())
	}
}

func lspFrame(body string) string {
	return "Content-Length: " + strconv.Itoa(len(body)) + "\r\n\r\n" + body
}

// Two files each import a different item under the same local name without overwriting each other: the name table keys on
// "this file plus this name" - `limit` in main refers to a.nf's and in mid to b.nf's;
// if names were registered globally, both sites would read the same static slot.
func TestSameLocalNameInTwoFiles(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "a.nf", `export const limit:int = 7`)
	write(t, root, "b.nf", `export const limit:int = 9`)
	write(t, root, "mid.nf", `import { limit } from "./b.nf"

export method show():int {
    return limit
}
`)
	write(t, root, "main.nf", `import { limit } from "./a.nf"
import { show } from "./mid.nf"

console.print(limit, show())
`)
	if got := runEntry(t, exe, filepath.Join(root, "main.nf")); got != "7 9\n" {
		t.Fatalf("两份文件各自的 limit 该读到自己那一份，实际输出：%q", got)
	}
}

// When running inside the project directory (entry point given as a bare file name `main.nf`), the braced import into a package must be diagnosed correctly.
// The package root is built from "." (`./libs/greet/greet.nf`), while the import computes its own key as
// `libs/greet/greet.nf` - the missing "./" makes two distinct keys, so the user gets "imported file not found"
// even though the file is on disk, and ends up checking their own path spelling.
func TestBraceIntoPackageSaysSoFromARelativeEntry(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "libs/greet/nf.json", `{"name": "greet", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/greet/greet.nf", `export struct Pair {
    left:int
}

export method make():Pair {
    return Pair { left: 1 }
}
`)
	write(t, root, "main.nf", `import greet from "libs/greet"
import { Pair } from "./libs/greet/greet.nf"

console.print(greet.make())
`)
	out, code := nfRunIn(t, root, exe, "check", "main.nf")
	if code != 1 || !strings.Contains(out, "belongs to a package; use 'import <alias> from") {
		t.Errorf("这一句该说花括号伸不进包（%d）：%s", code, out)
	}
}

// The `from` path of a braced import must start with ./ or ../. If it reaches the file reader, the error is
// "libs/greet: cannot read this file" - that is a directory, not a file, and it misses the root cause: the braces.
func TestBraceImportPathMustStartWithDot(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "libs/greet/nf.json", `{"name": "greet", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/greet/greet.nf", `export method twice(n:int):int { return n * 2 }`)
	write(t, root, "main.nf", `import { twice } from "libs/greet"

console.print(twice(3))
`)
	out, code := nfRun(t, exe, "check", filepath.Join(root, "main.nf"))
	if code != 1 || !strings.Contains(out, "named import path 'libs/greet' must start with './' or '../'") {
		t.Errorf("该说路径要 ./ 或 ../ 开头（%d）：%s", code, out)
	}
}

// Two packages are siblings: `libs/greet` imports `libs/shout`, and lookup must continue up to the directory the command was run from.
// With a bare entry file name (`nf main.nf`) the package root starts at ".", so the last step up is that directory;
// without it the diagnostic says "libs/shout in this import is unrecognised" even though the package sits next to main.nf.
func TestSiblingPackageFoundFromARelativeEntry(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "libs/shout/nf.json", `{"name": "shout", "version": "2.0", "deps": {}}`)
	write(t, root, "libs/shout/shout.nf", `export method shoutOnce(s:string):string { return s + "!" }`)
	write(t, root, "libs/greet/nf.json", `{"name": "greet", "version": "1.0", "deps": {"shout": "2.0"}}`)
	write(t, root, "libs/greet/greet.nf", `import shout from "libs/shout"

export method greet(name:string):string { return shout.shoutOnce(name) }
`)
	write(t, root, "main.nf", `import greet from "libs/greet"

console.print(greet.greet("甲"))
`)
	out, code := nfRunIn(t, root, exe, "main.nf")
	if code != 0 || !strings.Contains(out, "甲!") {
		t.Errorf("站在工程目录里跑该印「甲!」（%d）：%s", code, out)
	}
}

// A file in a package may import only files in the same package. The loader must register every file a package reaches as
// belonging to that package, but not files reached outside it - otherwise the CLI reports "check passed: 3 files"
// and the delivered container fails to compile for the consumer (the files outside the package never entered it).
func TestPackageFileReachingOutOfItsOwnDir(t *testing.T) {
	exe := nfExe(t)
	root := t.TempDir()
	write(t, root, "util.nf", `export method far():int { return 1 }`)
	write(t, root, "libs/greet/nf.json", `{"name": "greet", "version": "1.0", "deps": {}}`)
	write(t, root, "libs/greet/greet.nf", `import { far } from "../../util.nf"

export method value():int {
    return far()
}
`)
	write(t, root, "main.nf", `import greet from "libs/greet"

console.print(greet.value())
`)
	out, code := nfRunIn(t, root, exe, "check", "main.nf")
	if code != 1 || !strings.Contains(out, "package file cannot import '../../util.nf' from outside its own package") {
		t.Errorf("这一句该拦下来（%d）：%s", code, out)
	}
}
