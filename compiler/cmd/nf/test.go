// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/pkgfmt"
	"neflang.org/nf/internal/pkgload"
)

type testReport struct {
	Version    string       `json:"version"`
	Format     string       `json:"format"`
	Target     string       `json:"target"`
	Total      int          `json:"total"`
	Passed     int          `json:"passed"`
	Failed     int          `json:"failed"`
	TimedOut   int          `json:"timed_out"`
	DurationMs int64        `json:"duration_ms"`
	Cases      []testResult `json:"cases"`
}

type testResult struct {
	File       string `json:"file"`
	Status     string `json:"status"` // "passed", "failed", "compile_error", "timeout"
	ExitCode   int    `json:"exit_code"`
	DurationMs int64  `json:"duration_ms"`
	Stdout     string `json:"stdout,omitempty"`
	Stderr     string `json:"stderr,omitempty"`
	Error      string `json:"error,omitempty"`
}

func cmdTest(args []string) int {
	p, err := parseCLI(args, []cliFlag{
		{Name: "--filter", TakesVal: true},
		{Name: "--format", TakesVal: true},
		{Name: "--timeout", TakesVal: true},
	}, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if p.Help {
		return printSubHelp("test")
	}

	format := "text"
	if v, ok := p.Values["--format"]; ok {
		format = v
	}
	if format != "text" && format != "json" {
		fmt.Fprintf(os.Stderr, "unknown format %q (expected text or json)\n", format)
		return 2
	}

	timeoutMs := 30000
	if v, ok := p.Values["--timeout"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			fmt.Fprintf(os.Stderr, "invalid --timeout value %q (expected positive integer ms)\n", v)
			return 2
		}
		timeoutMs = n
	}
	filter := p.Values["--filter"]

	targets := p.Pos
	if len(targets) == 0 {
		targets = []string{"."}
	}

	pk := pkgload.New()
	var files []string
	seen := map[string]bool{}
	for _, tgt := range targets {
		found, err := discoverTestFiles(tgt, pk)
		if err != nil {
			if format == "json" {
				rep := testReport{
					Version: "1",
					Format:  "json",
					Target:  filepath.ToSlash(tgt),
					Cases:   []testResult{{File: filepath.ToSlash(tgt), Status: "compile_error", ExitCode: 1, Error: err.Error()}},
					Total:   1,
					Failed:  1,
				}
				_ = writeTestReport(rep)
				return 1
			}
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		for _, f := range found {
			nf := filepath.ToSlash(f)
			if seen[nf] {
				continue
			}
			seen[nf] = true
			if filter != "" && !strings.Contains(nf, filter) {
				continue
			}
			files = append(files, nf)
		}
	}
	sort.Strings(files)

	targetLabel := filepath.ToSlash(strings.Join(targets, ","))
	if len(files) == 0 {
		if format == "json" {
			rep := testReport{
				Version: "1",
				Format:  "json",
				Target:  targetLabel,
				Cases:   make([]testResult, 0),
			}
			_ = writeTestReport(rep)
			return 1
		}
		fmt.Fprintln(os.Stderr, "no test files matched")
		return 1
	}

	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "cannot locate nf executable: %v\n", err)
		return 1
	}

	suiteStart := time.Now()
	rep := testReport{
		Version: "1",
		Format:  "json",
		Target:  targetLabel,
		Total:   len(files),
		Cases:   make([]testResult, 0, len(files)),
	}

	for _, f := range files {
		res := runOneTestFile(exe, f, time.Duration(timeoutMs)*time.Millisecond)
		rep.Cases = append(rep.Cases, res)
		switch res.Status {
		case "passed":
			rep.Passed++
		case "timeout":
			rep.TimedOut++
			rep.Failed++
		default:
			rep.Failed++
		}
	}
	rep.DurationMs = time.Since(suiteStart).Milliseconds()

	if format == "json" {
		if err := writeTestReport(rep); err != nil {
			fmt.Fprintf(os.Stderr, "cannot write JSON report: %v\n", err)
			return 1
		}
		if rep.Failed > 0 {
			return 1
		}
		return 0
	}

	for _, c := range rep.Cases {
		switch c.Status {
		case "passed":
			fmt.Printf("PASS %s (%dms)\n", c.File, c.DurationMs)
		case "timeout":
			fmt.Printf("TIMEOUT %s (%dms)\n", c.File, c.DurationMs)
		case "compile_error":
			fmt.Printf("COMPILE_ERROR %s (%dms)\n", c.File, c.DurationMs)
		default:
			fmt.Printf("FAIL %s (exit %d, %dms)\n", c.File, c.ExitCode, c.DurationMs)
		}
		if c.Status != "passed" {
			if strings.TrimSpace(c.Stderr) != "" {
				for _, ln := range strings.Split(strings.TrimRight(c.Stderr, "\r\n"), "\n") {
					fmt.Fprintf(os.Stderr, "  %s\n", ln)
				}
			} else if c.Error != "" {
				fmt.Fprintf(os.Stderr, "  %s\n", c.Error)
			}
		}
	}
	fmt.Printf("summary: %d passed, %d failed, %d timed out (%d total, %dms)\n",
		rep.Passed, rep.Failed, rep.TimedOut, rep.Total, rep.DurationMs)
	if rep.Failed > 0 {
		return 1
	}
	return 0
}

func writeTestReport(rep testReport) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	return enc.Encode(rep)
}

func discoverTestFiles(target string, pk *pkgload.Loader) ([]string, error) {
	cleaned := filepath.FromSlash(target)
	info, err := os.Stat(cleaned)
	if err != nil {
		return nil, fmt.Errorf("%s: cannot access path", filepath.ToSlash(target))
	}
	if !info.IsDir() {
		projDir := pk.OwnerDir(filepath.ToSlash(cleaned))
		if meta, ok := pk.RootMeta(projDir); ok && meta.Compiler != "" {
			if err := pkgfmt.CheckCompilerVersion(meta.Compiler, version); err != nil {
				return nil, err
			}
		}
		if err := pk.VerifyProjectLock(projDir); err != nil {
			return nil, err
		}
		return []string{filepath.ToSlash(cleaned)}, nil
	}

	dirSlash := filepath.ToSlash(cleaned)
	scanRoot := cleaned
	if meta, ok := pk.RootMeta(dirSlash); ok {
		if meta.Compiler != "" {
			if err := pkgfmt.CheckCompilerVersion(meta.Compiler, version); err != nil {
				return nil, err
			}
		}
		if meta.TestDir != "" {
			scanRoot = filepath.Join(cleaned, filepath.FromSlash(meta.TestDir))
			if _, serr := os.Stat(scanRoot); serr != nil {
				return nil, fmt.Errorf("%s: configured test_dir %q not found", dirSlash, meta.TestDir)
			}
		}
	}
	if err := pk.VerifyProjectLock(dirSlash); err != nil {
		return nil, err
	}

	var out []string
	err = filepath.WalkDir(scanRoot, func(p string, d os.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		name := d.Name()
		if d.IsDir() {
			if name == "libs" || name == ".git" || name == "node_modules" || name == ".vitepress" || name == "dist" {
				return filepath.SkipDir
			}
			return nil
		}
		if isTestFileName(name) {
			out = append(out, filepath.ToSlash(p))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func isTestFileName(base string) bool {
	if !strings.HasSuffix(base, ".nf") {
		return false
	}
	return strings.HasSuffix(base, "_test.nf") || strings.HasPrefix(base, "test_") || strings.HasSuffix(base, "_check.nf")
}

func runOneTestFile(nfExe, file string, timeout time.Duration) testResult {
	start := time.Now()

	// Pre-flight front-end check so compile errors are cleanly distinguished from runtime failures.
	if errMsg := preflightCompileCheck(file); errMsg != "" {
		return testResult{
			File:       file,
			Status:     "compile_error",
			ExitCode:   1,
			DurationMs: time.Since(start).Milliseconds(),
			Stderr:     errMsg,
			Error:      "compilation failed",
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, nfExe, "run", file)
	cmd.WaitDelay = 200 * time.Millisecond
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	elapsed := time.Since(start).Milliseconds()

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return testResult{
			File:       file,
			Status:     "timeout",
			ExitCode:   -1,
			DurationMs: elapsed,
			Stdout:     stdout.String(),
			Stderr:     stderr.String(),
			Error:      fmt.Sprintf("timed out after %dms", timeout.Milliseconds()),
		}
	}
	if err == nil {
		return testResult{
			File:       file,
			Status:     "passed",
			ExitCode:   0,
			DurationMs: elapsed,
			Stdout:     stdout.String(),
			Stderr:     stderr.String(),
		}
	}
	code := 1
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	}
	errStr := stderr.String()
	status := "failed"
	if looksLikeCompileFailure(errStr) {
		status = "compile_error"
	}
	return testResult{
		File:       file,
		Status:     status,
		ExitCode:   code,
		DurationMs: elapsed,
		Stdout:     stdout.String(),
		Stderr:     errStr,
		Error:      err.Error(),
	}
}

func preflightCompileCheck(entry string) string {
	prog := &check.Program{Entry: entry}
	seen := map[string]bool{}
	pk := pkgload.New()
	if diag := loadProgram(prog, entry, seen, pk, ""); diag != nil {
		if diag.line > 0 || diag.col > 0 {
			return fmt.Sprintf("%s:%d:%d: error: %s\n", diag.file, diag.line, diag.col, diag.msg)
		}
		return diag.msg + "\n"
	}
	errs := check.Run(prog)
	if len(errs) == 0 {
		return ""
	}
	sort.SliceStable(errs, func(i, j int) bool { return errs[i].Error() < errs[j].Error() })
	var b strings.Builder
	for _, e := range errs {
		b.WriteString(e.Error())
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "found %d error(s)\n", len(errs))
	return b.String()
}

func looksLikeCompileFailure(stderr string) bool {
	return strings.Contains(stderr, ": error:") ||
		strings.Contains(stderr, "found ") && strings.Contains(stderr, " error(s)") ||
		strings.Contains(stderr, "cannot create in-memory image:")
}
