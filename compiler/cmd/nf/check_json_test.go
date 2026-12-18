// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runCheckCaptured(t *testing.T, args ...string) (string, string, int) {
	t.Helper()
	dir := t.TempDir()
	stdoutFile, err := os.Create(filepath.Join(dir, "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	stderrFile, err := os.Create(filepath.Join(dir, "stderr"))
	if err != nil {
		stdoutFile.Close()
		t.Fatal(err)
	}
	oldStdout, oldStderr := os.Stdout, os.Stderr
	os.Stdout, os.Stderr = stdoutFile, stderrFile
	code := cmdCheck(args)
	os.Stdout, os.Stderr = oldStdout, oldStderr
	if err := stdoutFile.Close(); err != nil {
		t.Fatal(err)
	}
	if err := stderrFile.Close(); err != nil {
		t.Fatal(err)
	}
	stdout, err := os.ReadFile(filepath.Join(dir, "stdout"))
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := os.ReadFile(filepath.Join(dir, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	return string(stdout), string(stderr), code
}

func writeCheckSource(t *testing.T, dir, name, source string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func decodeCheckReport(t *testing.T, stdout string) checkReport {
	t.Helper()
	var report checkReport
	if err := json.Unmarshal([]byte(stdout), &report); err != nil {
		t.Fatalf("stdout is not a valid JSON report: %v\n%s", err, stdout)
	}
	return report
}

func TestCheckFormatJSONPass(t *testing.T) {
	dir := t.TempDir()
	writeCheckSource(t, dir, "dep.nf", "export const value:int = 5\n")
	entry := writeCheckSource(t, dir, "main.nf", "import { value } from \"./dep.nf\"\nconsole.print(value)\n")

	stdout, stderr, code := runCheckCaptured(t, "--format", "json", entry)
	if code != 0 || stderr != "" {
		t.Fatalf("exit %d, stderr %q; want exit 0 and empty stderr", code, stderr)
	}
	report := decodeCheckReport(t, stdout)
	if report.Version != "1" || report.Format != "json" || report.FilesChecked != 2 ||
		report.ErrorCount != 0 || len(report.Diagnostics) != 0 {
		t.Fatalf("unexpected report: %+v", report)
	}
	if !strings.Contains(stdout, `"diagnostics":[]`) {
		t.Fatalf("empty diagnostics must serialize as []: %s", stdout)
	}
}

func TestCheckFormatJSONLexAndParseError(t *testing.T) {
	tests := []struct {
		name  string
		src   string
		stage string
	}{
		{name: "lex", src: "let text:string = \"unfinished\n", stage: "lex"},
		{name: "parse", src: "console.print(1\n", stage: "parse"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry := writeCheckSource(t, t.TempDir(), "bad.nf", tt.src)
			stdout, stderr, code := runCheckCaptured(t, entry, "--format=json")
			if code != 1 || stderr != "" {
				t.Fatalf("exit %d, stderr %q; want exit 1 and empty stderr", code, stderr)
			}
			report := decodeCheckReport(t, stdout)
			if len(report.Diagnostics) != 1 {
				t.Fatalf("got %d diagnostics, want 1", len(report.Diagnostics))
			}
			diag := report.Diagnostics[0]
			if diag.Stage != tt.stage || diag.Line <= 0 || diag.Col <= 0 || diag.Message == "" {
				t.Fatalf("unexpected diagnostic: %+v", diag)
			}
			if !strings.Contains(stdout, `"related":[]`) {
				t.Fatalf("empty related must serialize as []: %s", stdout)
			}
		})
	}
}

func TestCheckFormatJSONCheckErrorWithRelated(t *testing.T) {
	entry := writeCheckSource(t, t.TempDir(), "moved.nf", ""+
		"let wrong:list<int> = [\"x\"]\n"+
		"let xs:list<int> = [1]\n"+
		"let ys:list<int> = xs\n"+
		"console.print(xs)\n")

	stdout, stderr, code := runCheckCaptured(t, "--format=json", entry)
	if code != 1 || stderr != "" {
		t.Fatalf("exit %d, stderr %q; want exit 1 and empty stderr", code, stderr)
	}
	report := decodeCheckReport(t, stdout)
	if report.ErrorCount != len(report.Diagnostics) || report.ErrorCount == 0 {
		t.Fatalf("unexpected error count/report: %+v", report)
	}
	for _, diag := range report.Diagnostics {
		if diag.Stage != "check" {
			t.Fatalf("diagnostic stage is %q, want check", diag.Stage)
		}
		if len(diag.Related) > 0 {
			related := diag.Related[0]
			if related.File == "" || related.Line <= 0 || related.Col <= 0 || related.Message == "" {
				t.Fatalf("related location is incomplete: %+v", related)
			}
			if !strings.Contains(stdout, "<") || !strings.Contains(stdout, ">") {
				t.Fatalf("generic type text is missing from check diagnostic: %s", stdout)
			}
			if strings.Contains(stdout, `\u003c`) || strings.Contains(stdout, `\u003e`) {
				t.Fatalf("HTML characters were escaped in JSON output: %s", stdout)
			}
			return
		}
	}
	t.Fatalf("no diagnostic has related locations: %+v", report.Diagnostics)
}

func TestCheckFormatJSONIOAndCLIError(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing.nf")
	stdout, stderr, code := runCheckCaptured(t, missing, "--format", "json")
	if code != 1 || stderr != "" {
		t.Fatalf("missing file: exit %d, stderr %q; want exit 1 and empty stderr", code, stderr)
	}
	report := decodeCheckReport(t, stdout)
	if len(report.Diagnostics) != 1 {
		t.Fatalf("missing file report has %d diagnostics, want 1", len(report.Diagnostics))
	}
	diag := report.Diagnostics[0]
	if diag.Stage != "io" || diag.Line != 0 || diag.Col != 0 || diag.Message != "cannot read file" {
		t.Fatalf("unexpected I/O diagnostic: %+v", diag)
	}

	stdout, stderr, code = runCheckCaptured(t, "--format", "json")
	if code != 2 || stderr != "" {
		t.Fatalf("missing entry: exit %d, stderr %q; want exit 2 and empty stderr", code, stderr)
	}
	report = decodeCheckReport(t, stdout)
	if report.Entry != "" || report.FilesChecked != 0 || len(report.Diagnostics) != 1 ||
		report.Diagnostics[0].Stage != "cli" {
		t.Fatalf("unexpected CLI report: %+v", report)
	}
}

func TestCheckFormatFlagValidationAndPlacement(t *testing.T) {
	dir := t.TempDir()
	entry := writeCheckSource(t, dir, "main.nf", "console.print(1)\n")

	stdout, stderr, code := runCheckCaptured(t, "--format", "xml", entry)
	if code != 2 || stdout != "" || !strings.Contains(stderr, "unknown format") {
		t.Fatalf("invalid format: stdout %q stderr %q exit %d", stdout, stderr, code)
	}
	stdout, stderr, code = runCheckCaptured(t, "--format")
	if code != 2 || stdout != "" || !strings.Contains(stderr, "--format requires a value") {
		t.Fatalf("missing format value: stdout %q stderr %q exit %d", stdout, stderr, code)
	}

	stdoutAfter, stderr, code := runCheckCaptured(t, entry, "--format=json")
	if code != 0 || stderr != "" {
		t.Fatalf("format after path: exit %d, stderr %q", code, stderr)
	}
	stdoutBefore, stderr, code := runCheckCaptured(t, "--format", "json", entry, "-o", "ignored")
	if code != 0 || stderr != "" || stdoutBefore != stdoutAfter {
		t.Fatalf("format placement/-o differ: before %q after %q stderr %q exit %d",
			stdoutBefore, stdoutAfter, stderr, code)
	}

	stdout, stderr, code = runCheckCaptured(t, entry)
	if code != 0 || stderr != "" || stdout != "checked 1 file(s)\n" {
		t.Fatalf("default text contract changed: stdout %q stderr %q exit %d", stdout, stderr, code)
	}
}
