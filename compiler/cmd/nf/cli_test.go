// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"neflang.org/nf/internal/pkgload"
)

func runNfFull(t *testing.T, exe string, dir string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(exe, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	var stdout, stderr strings.Builder
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else {
			t.Fatalf("cannot run %s: %v", exe, err)
		}
	}
	return stdout.String(), stderr.String(), code
}

func TestCLIHelpVersionAndRunSeparator(t *testing.T) {
	nf := nfExe(t)

	for _, args := range [][]string{{"--help"}, {"-h"}, {"help"}} {
		out, errOut, code := runNfFull(t, nf, "", args...)
		if code != 0 || errOut != "" || !strings.Contains(out, "Commands:") {
			t.Fatalf("%v failed: code=%d out=%q err=%q", args, code, out, errOut)
		}
	}
	for _, sub := range []string{"run", "check", "build", "test", "lock", "pack", "inspect", "fmt", "tokens", "ir", "lsp", "dap", "version"} {
		out, errOut, code := runNfFull(t, nf, "", sub, "--help")
		if code != 0 || errOut != "" || !strings.Contains(out, "usage: nf "+sub) {
			t.Fatalf("%s --help failed: code=%d out=%q err=%q", sub, code, out, errOut)
		}
	}
	for _, args := range [][]string{{"--version"}, {"-v"}, {"version"}} {
		out, errOut, code := runNfFull(t, nf, "", args...)
		if code != 0 || errOut != "" || !strings.HasPrefix(out, "nf ") {
			t.Fatalf("%v failed: code=%d out=%q err=%q", args, code, out, errOut)
		}
	}
	// Unknown flag at top level or subcommand exits 2.
	if _, _, code := runNfFull(t, nf, "", "--bogus-flag"); code != 2 {
		t.Fatalf("unknown top-level flag should exit 2, got %d", code)
	}
	if _, _, code := runNfFull(t, nf, "", "check", "--bogus-flag", "x.nf"); code != 2 {
		t.Fatalf("unknown subcommand flag should exit 2, got %d", code)
	}

	// Explicit `nf run` with `--` separating script flags such as `--help`
	dir := t.TempDir()
	script := write(t, dir, "echo_args.nf", `
for (a:string in args) {
    console.print(a)
}
`)
	out, errOut, code := runNfFull(t, nf, "", "run", script, "--", "--help", "alpha")
	if code != 0 || errOut != "" || out != "--help\nalpha\n" {
		t.Fatalf("nf run with -- failed: code=%d out=%q err=%q", code, out, errOut)
	}
	// Shortcut `nf file.nf --help` forwards `--help` to script args
	out2, errOut2, code2 := runNfFull(t, nf, "", script, "--help", "beta")
	if code2 != 0 || errOut2 != "" || out2 != "--help\nbeta\n" {
		t.Fatalf("shortcut nf file.nf failed: code=%d out=%q err=%q", code2, out2, errOut2)
	}
}

func TestNativeTestRunner(t *testing.T) {
	nf := nfExe(t)
	root := t.TempDir()

	write(t, root, "pass_test.nf", `
console.print("noisy stdout from pass_test")
let sum:int = 1 + 2
if (sum != 3) {
    throw (206, "sum mismatch")
}
`)
	write(t, root, "fail_assert_test.nf", `
console.print("before assert")
throw (206, "assertion failed")
`)
	write(t, root, "fail_exit_test.nf", `
exit (7, "custom non-zero exit")
`)
	write(t, root, "compile_err_test.nf", `
let x:int = "bad"
`)
	write(t, root, "timeout_test.nf", `
time.sleep(2000)
`)
	// Helper file without _test suffix must NOT be discovered by directory scan.
	write(t, root, "helper.nf", `
throw (99, "helper should not run as a test")
`)

	// 1. Run filtered passing test in text mode
	out, errOut, code := runNfFull(t, nf, root, "test", ".", "--filter", "pass_test")
	if code != 0 || errOut != "" || !strings.Contains(out, "PASS ") || !strings.Contains(out, "1 passed, 0 failed") {
		t.Fatalf("filtered pass_test failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// 2. Run all tests in JSON mode with tight timeout; test stdout must not pollute JSON stdout
	jsonOut, _, code := runNfFull(t, nf, root, "test", ".", "--format", "json", "--timeout", "400")
	if code != 1 {
		t.Fatalf("suite with failures should exit 1, got %d\nout=%s", code, jsonOut)
	}
	var rep testReport
	if err := json.Unmarshal([]byte(jsonOut), &rep); err != nil {
		t.Fatalf("nf test --format json output polluted or invalid JSON: %v\n%s", err, jsonOut)
	}
	if rep.Total != 5 || rep.Passed != 1 || rep.Failed != 4 || rep.TimedOut != 1 {
		t.Fatalf("unexpected test summary: %+v", rep)
	}
	statuses := map[string]string{}
	for _, c := range rep.Cases {
		statuses[filepath.Base(c.File)] = c.Status
	}
	if statuses["pass_test.nf"] != "passed" ||
		statuses["fail_assert_test.nf"] != "failed" ||
		statuses["fail_exit_test.nf"] != "failed" ||
		statuses["compile_err_test.nf"] != "compile_error" ||
		statuses["timeout_test.nf"] != "timeout" {
		t.Fatalf("unexpected per-case statuses: %+v", statuses)
	}
}

func TestProjectEntryTestDirCompilerAndLock(t *testing.T) {
	nf := nfExe(t)
	root := t.TempDir()

	write(t, root, "libs/greet/nf.json", `{"name":"greet","version":"1.0","deps":{}}`)
	greetFile := write(t, root, "libs/greet/greet.nf", `export method hello():string { return "hello-proj" }`)
	write(t, root, "src/app.nf", `import greet from "libs/greet"
console.print(greet.hello())
`)
	write(t, root, "tests/app_test.nf", `import greet from "../libs/greet/greet.nf"
`)
	// Overwrite tests/app_test.nf to import package greet cleanly:
	write(t, root, "tests/app_test.nf", `import greet from "libs/greet"
if (greet.hello() != "hello-proj") {
    throw (206, "bad greeting")
}
`)
	write(t, root, "nf.json", `{
  "entry": "src/app.nf",
  "test_dir": "tests",
  "compiler": ">=1.0.0",
  "deps": { "greet": "1.0" }
}`)

	// Project-level check/run/test with `.`
	out, errOut, code := runNfFull(t, nf, root, "check", ".")
	if code != 0 || !strings.Contains(out, "checked 2 file(s)") {
		t.Fatalf("nf check . failed: code=%d out=%q err=%q", code, out, errOut)
	}
	out, errOut, code = runNfFull(t, nf, root, "run", ".")
	if code != 0 || out != "hello-proj\n" {
		t.Fatalf("nf run . failed: code=%d out=%q err=%q", code, out, errOut)
	}
	out, errOut, code = runNfFull(t, nf, root, "test", ".")
	if code != 0 || !strings.Contains(out, "1 passed, 0 failed") {
		t.Fatalf("nf test . failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// Lockfile generation and verification
	out, errOut, code = runNfFull(t, nf, root, "lock", ".")
	if code != 0 || !strings.Contains(out, "wrote ") {
		t.Fatalf("nf lock . failed: code=%d out=%q err=%q", code, out, errOut)
	}
	out, errOut, code = runNfFull(t, nf, root, "lock", ".", "--check")
	if code != 0 || !strings.Contains(out, "verified ") {
		t.Fatalf("nf lock . --check failed: code=%d out=%q err=%q", code, out, errOut)
	}

	// Tamper with libs/greet/greet.nf keeping version 1.0 -> check/run/test/lock --check must fail
	if err := os.WriteFile(greetFile, []byte(`export method hello():string { return "tampered" }`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, errOut, code := runNfFull(t, nf, root, "run", "."); code != 1 || !strings.Contains(errOut, "content hash mismatch") {
		t.Fatalf("tampered dependency should fail nf run .: code=%d err=%q", code, errOut)
	}
	if _, errOut, code := runNfFull(t, nf, root, "lock", ".", "--check"); code != 1 || !strings.Contains(errOut, "content hash mismatch") {
		t.Fatalf("tampered dependency should fail nf lock --check: code=%d err=%q", code, errOut)
	}

	// Compiler version constraint mismatch
	write(t, root, "nf.json", `{
  "entry": "src/app.nf",
  "compiler": ">=99.0.0"
}`)
	if _, errOut, code := runNfFull(t, nf, root, "check", "."); code != 1 || !strings.Contains(errOut, "does not satisfy") {
		t.Fatalf("unsatisfied compiler version should fail nf check .: code=%d err=%q", code, errOut)
	}
	// Also test resolveEntryTarget directly on pkgload
	pk := pkgload.New()
	if _, _, err := resolveEntryTarget(root, pk); err == nil {
		t.Fatal("expected resolveEntryTarget error for compiler constraint >=99.0.0")
	}
}
