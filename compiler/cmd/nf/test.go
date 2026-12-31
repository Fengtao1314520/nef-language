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
	File       string           `json:"file"`
	Case       string           `json:"case,omitempty"`
	Group      string           `json:"group,omitempty"`
	Status     string           `json:"status"` // "passed", "failed", "compile_error", "timeout"
	ExitCode   int              `json:"exit_code"`
	DurationMs int64            `json:"duration_ms"`
	Stdout     string           `json:"stdout,omitempty"`
	Stderr     string           `json:"stderr,omitempty"`
	Error      string           `json:"error,omitempty"`
	Leak       *leakCheckResult `json:"leak,omitempty"`
}

type testMeta struct {
	Case     string
	External bool
}

type testRunOptions struct {
	timeout    time.Duration
	leakCheck  bool
	leakRounds int
}

func cmdTest(args []string) int {
	p, err := parseCLI(args, []cliFlag{
		{Name: "--filter", TakesVal: true},
		{Name: "--format", TakesVal: true},
		{Name: "--timeout", TakesVal: true},
		{Name: "--offline"},
		{Name: "--external-only"},
		{Name: "--leak-check"},
		{Name: "--leak-rounds", TakesVal: true},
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
	leakRounds := 50
	if v, ok := p.Values["--leak-rounds"]; ok {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 1 {
			fmt.Fprintf(os.Stderr, "invalid --leak-rounds value %q (expected integer >= 2)\n", v)
			return 2
		}
		leakRounds = n
	}
	leakCheck := p.Bools["--leak-check"]
	offline := p.Bools["--offline"]
	externalOnly := p.Bools["--external-only"]
	if offline && externalOnly {
		fmt.Fprintln(os.Stderr, "--offline and --external-only cannot be combined")
		return 2
	}
	filter := p.Values["--filter"]

	targets := p.Pos
	if len(targets) == 0 {
		targets = []string{"."}
	}

	pk := pkgload.New()
	type discovered struct {
		file string
		meta testMeta
	}
	var cases []discovered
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
			meta := readTestMeta(f)
			if filter != "" && !strings.Contains(nf, filter) && !strings.Contains(meta.Case, filter) {
				continue
			}
			if offline && meta.External {
				continue
			}
			if externalOnly && !meta.External {
				continue
			}
			cases = append(cases, discovered{file: nf, meta: meta})
		}
	}
	sort.Slice(cases, func(i, j int) bool { return cases[i].file < cases[j].file })

	targetLabel := filepath.ToSlash(strings.Join(targets, ","))
	if len(cases) == 0 {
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

	opts := testRunOptions{
		timeout:    time.Duration(timeoutMs) * time.Millisecond,
		leakCheck:  leakCheck,
		leakRounds: leakRounds,
	}
	suiteStart := time.Now()
	rep := testReport{
		Version: "1",
		Format:  "json",
		Target:  targetLabel,
		Total:   len(cases),
		Cases:   make([]testResult, 0, len(cases)),
	}

	for _, item := range cases {
		res := runOneTestFile(exe, item.file, item.meta, opts)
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
		suffix := ""
		if c.Leak != nil {
			if c.Leak.Passed {
				suffix = " leak=clean"
			} else {
				suffix = " leak=leaked"
			}
		}
		switch c.Status {
		case "passed":
			fmt.Printf("PASS %s (%dms)%s\n", c.File, c.DurationMs, suffix)
		case "timeout":
			fmt.Printf("TIMEOUT %s (%dms)%s\n", c.File, c.DurationMs, suffix)
		case "compile_error":
			fmt.Printf("COMPILE_ERROR %s (%dms)%s\n", c.File, c.DurationMs, suffix)
		default:
			fmt.Printf("FAIL %s (exit %d, %dms)%s\n", c.File, c.ExitCode, c.DurationMs, suffix)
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

// readTestMeta extracts zero-language-invasion test metadata from leading comment lines:
// `// @case <name>` names a case for --filter, and `// @external` (or `// @tag external`)
// marks a case that needs external/local-network resources for --offline / --external-only.
func readTestMeta(file string) testMeta {
	base := strings.TrimSuffix(filepath.Base(file), ".nf")
	meta := testMeta{Case: base}
	data, err := os.ReadFile(file)
	if err != nil {
		return meta
	}
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, "//") {
			if line == "" {
				continue
			}
			break
		}
		body := strings.TrimSpace(strings.TrimPrefix(line, "//"))
		if name, ok := strings.CutPrefix(body, "@case "); ok {
			if n := strings.TrimSpace(name); n != "" {
				meta.Case = n
			}
		} else if body == "@external" || body == "@tag external" {
			meta.External = true
		}
	}
	return meta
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

func runOneTestFile(nfExe, file string, meta testMeta, opts testRunOptions) testResult {
	start := time.Now()
	group := "offline"
	if meta.External {
		group = "external"
	}
	base := testResult{
		File:  file,
		Case:  meta.Case,
		Group: group,
	}

	// Pre-flight front-end check so compile errors are cleanly distinguished from runtime failures.
	if errMsg := preflightCompileCheck(file); errMsg != "" {
		base.Status = "compile_error"
		base.ExitCode = 1
		base.DurationMs = time.Since(start).Milliseconds()
		base.Stderr = errMsg
		base.Error = "compilation failed"
		return base
	}

	if opts.leakCheck {
		return runLeakCheckedTestFile(nfExe, base, opts)
	}

	ctx, cancel := context.WithTimeout(context.Background(), opts.timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, nfExe, "run", file)
	cmd.WaitDelay = 200 * time.Millisecond
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	err := cmd.Run()
	elapsed := time.Since(start).Milliseconds()

	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		base.Status = "timeout"
		base.ExitCode = -1
		base.DurationMs = elapsed
		base.Stdout = stdout.String()
		base.Stderr = stderr.String()
		base.Error = fmt.Sprintf("timed out after %dms", opts.timeout.Milliseconds())
		return base
	}
	if err == nil {
		base.Status = "passed"
		base.DurationMs = elapsed
		base.Stdout = stdout.String()
		base.Stderr = stderr.String()
		return base
	}
	code := 1
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	}
	errStr := stderr.String()
	base.Status = "failed"
	if looksLikeCompileFailure(errStr) {
		base.Status = "compile_error"
	}
	base.ExitCode = code
	base.DurationMs = elapsed
	base.Stdout = stdout.String()
	base.Stderr = errStr
	base.Error = err.Error()
	return base
}

type leakRun struct {
	stdout   string
	stderr   string
	exitCode int
	timedOut bool
	err      error
}

// runLeakCheckedTestFile executes the same test file twice with NEF_LEAK_ROUNDS=1 (T0)
// and NEF_LEAK_ROUNDS=opts.leakRounds (T1), collecting both @leak_sample (before top-level
// teardown) and @leak_report (at exit) from each isolated process.
func runLeakCheckedTestFile(nfExe string, base testResult, opts testRunOptions) testResult {
	start := time.Now()
	rounds := []int{1, opts.leakRounds}
	runs := make([]leakRun, 2)
	for i, n := range rounds {
		ctx, cancel := context.WithTimeout(context.Background(), opts.timeout)
		// Drive round count and fixture paths through script arguments rather than
		// environment.get in NEF: the child process reads args[0..3] with zero heap residue.
		cmd := exec.CommandContext(ctx, nfExe, "run", base.File, "--",
			strconv.Itoa(n), envOrDash("LEAK_TEST_FILE"), envOrDash("LEAK_NET_PORT"), envOrDash("LEAK_HTTP_URL"))
		cmd.WaitDelay = 200 * time.Millisecond
		cmd.Env = withEnv(os.Environ(), "NEF_LEAK_REPORT=1", "NEF_LEAK_SAMPLE=1")
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		err := cmd.Run()
		runs[i] = leakRun{
			stdout: stdout.String(),
			stderr: stderr.String(),
			err:    err,
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			runs[i].timedOut = true
		} else if err == nil {
			runs[i].exitCode = 0
		} else {
			var ee *exec.ExitError
			if errors.As(err, &ee) {
				runs[i].exitCode = ee.ExitCode()
			} else {
				runs[i].exitCode = 1
			}
		}
		cancel()
		if runs[i].timedOut || runs[i].err != nil {
			break
		}
	}

	base.DurationMs = time.Since(start).Milliseconds()
	base.Stdout = runs[0].stdout + runs[1].stdout
	base.Stderr = runs[0].stderr + runs[1].stderr

	for _, r := range runs {
		if r.timedOut {
			base.Status = "timeout"
			base.ExitCode = -1
			base.Error = fmt.Sprintf("timed out after %dms", opts.timeout.Milliseconds())
			return base
		}
		if r.err != nil {
			base.Status = "failed"
			if looksLikeCompileFailure(r.stderr) {
				base.Status = "compile_error"
			}
			base.ExitCode = r.exitCode
			base.Error = r.err.Error()
			return base
		}
	}

	t0Pre, t0PreOK, e0 := parseLeakSampleLine(runs[0].stdout)
	_, t0ExitOK, e1 := parseLeakLine(runs[0].stdout)
	t1Pre, t1PreOK, e2 := parseLeakSampleLine(runs[1].stdout)
	t1Exit, t1ExitOK, e3 := parseLeakLine(runs[1].stdout)
	if e0 != nil || e1 != nil || e2 != nil || e3 != nil {
		err := firstErr(e0, e1, e2, e3)
		base.Status = "failed"
		base.Error = "leak report parse error: " + err.Error()
		base.Leak = &leakCheckResult{Checked: true, Error: base.Error}
		return base
	}
	chk := evaluateLeakCheck(t0Pre, t1Pre, t1Exit, t0PreOK && t0ExitOK, t1PreOK, t1ExitOK)
	base.Leak = &chk
	if !chk.Passed {
		base.Status = "failed"
		base.ExitCode = 1
		base.Error = "resource leak detected (delta_live_blocks=" + strconv.FormatInt(chk.DeltaLiveBlocks, 10) +
			", delta_live_bytes=" + strconv.FormatInt(chk.DeltaLiveBytes, 10) + ")"
		return base
	}
	base.Status = "passed"
	return base
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

func envOrDash(key string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return "-"
}

// withEnv replaces any existing entries for the given KEY=VALUE pairs so child processes
// on Windows (where GetEnvironmentVariableW returns the first duplicate) see exact values.
func withEnv(base []string, pairs ...string) []string {
	want := make(map[string]string, len(pairs))
	for _, kv := range pairs {
		k, _, _ := strings.Cut(kv, "=")
		want[strings.ToUpper(k)] = kv
	}
	out := make([]string, 0, len(base)+len(pairs))
	for _, kv := range base {
		k, _, _ := strings.Cut(kv, "=")
		if _, found := want[strings.ToUpper(k)]; !found {
			out = append(out, kv)
		}
	}
	return append(out, pairs...)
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
