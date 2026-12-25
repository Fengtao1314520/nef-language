// Copyright 2026 Feng Tao (Nate)
//
// SPDX-License-Identifier: Apache-2.0
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// The command-line entry point of nf. check runs the front end: lexer,
// parser, static checker. build runs the whole chain and emits a standalone executable. ir
// stops at the intermediate code and prints the three-address code produced by lowering to
// standard output, writing no file. fmt lays out one source file with the editor's own rules,
// printing it or writing it back with -w (fmt.go). pack puts a package's source files into one
// .nfpack container and produces no executable; inspect audits such a container's manifest,
// dependency tree, and checksums without extracting or modifying it (inspect.go). `nf file.nf arg1
// arg2` compiles entirely in memory and executes straight away, leaving no intermediate file
// (run_windows.go). lsp starts the language server: it takes the editor's messages on standard
// input and answers with squiggles on standard output (internal/ls). dap starts the debugger:
// with no file it is the side that talks to the editor, with a file and --debuggee it is the
// debugged child process (dap_windows.go).
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"neflang.org/nf/internal/cache"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/codegen"
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/lower"
	"neflang.org/nf/internal/ls"
	"neflang.org/nf/internal/parser"
	"neflang.org/nf/internal/pe"
	"neflang.org/nf/internal/pkgload"
)

// version is the compiler's own version number. The repository has no release pipeline to
// manage this figure, so it defaults to dev and the shipped copy injects it with -ldflags "-X
// main.version=v0.4.0".
// Without it, "which build is this nf.exe" could only be inferred from the file's timestamp.
var version = "dev"

// targetTriple is the platform the tool chain produces for. Only Windows x64 ships in 1.0,
// so the value is fixed here; changing platform means changing it together with the backend.
const targetTriple = "windows-x64"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	if len(args) == 0 {
		fmt.Fprint(os.Stderr, topUsage)
		return 2
	}
	switch args[0] {
	case "--help", "-h":
		fmt.Print(topUsage)
		return 0
	case "help":
		if len(args) > 1 {
			return printSubHelp(args[1])
		}
		fmt.Print(topUsage)
		return 0
	case "--version", "-v":
		return cmdVersion(nil)
	case "run":
		return cmdRunSub(args[1:])
	case "test":
		return cmdTest(args[1:])
	case "api":
		return cmdAPI(args[1:])
	case "schema":
		return cmdSchema(args[1:])
	case "explain":
		return cmdExplain(args[1:])
	case "doc":
		return cmdDoc(args[1:])
	case "lock":
		return cmdLock(args[1:])
	case "tokens":
		return cmdTokens(args[1:])
	case "ir":
		return cmdIR(args[1:])
	case "fmt":
		return cmdFmt(args[1:])
	case "pack":
		return cmdPack(args[1:])
	case "inspect":
		return cmdInspect(args[1:])
	case "lsp":
		return cmdLSP(args[1:])
	case "dap":
		return cmdDAP(args[1:])
	case "version":
		return cmdVersion(args[1:])
	case "check":
		return cmdCheck(args[1:])
	case "build":
		return cmdBuild(args[1:])
	case "clean":
		return cmdClean(args[1:])
	default:
		if strings.HasPrefix(args[0], "-") {
			fmt.Fprintf(os.Stderr, "unknown flag %q\n%s", args[0], topUsage)
			return 2
		}
		if strings.HasSuffix(args[0], ".nf") {
			return cmdRun(args)
		}
		if fi, err := os.Stat(filepath.FromSlash(args[0])); err == nil && fi.IsDir() {
			return cmdRun(args)
		}
		fmt.Fprintf(os.Stderr, "unknown command %q\n", args[0])
		return 2
	}
}

func cmdCheck(args []string) int {
	p, err := parseCLI(args, []cliFlag{
		{Name: "--format", TakesVal: true},
		{Name: "--lint"},
		{Name: "--no-cache"},
		{Name: "-o", TakesVal: true},
	}, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if p.Help {
		return printSubHelp("check")
	}
	format := "text"
	if v, ok := p.Values["--format"]; ok {
		format = v
	}
	lint := p.Bools["--lint"]
	noCache := p.Bools["--no-cache"]
	if format != "text" && format != "json" {
		fmt.Fprintf(os.Stderr, "unknown format %q (expected text or json)\n", format)
		return 2
	}
	if len(p.Pos) == 0 {
		if format == "json" {
			report := newCheckReport("", 1)
			report.Diagnostics = append(report.Diagnostics, newCheckDiagnostic("cli", "", 0, 0, "expected a .nf file"))
			report.ErrorCount = 1
			if err := writeCheckReport(report); err != nil {
				fmt.Fprintf(os.Stderr, "cannot write JSON report: %v\n", err)
			}
			return 2
		}
		fmt.Fprintln(os.Stderr, "expected a .nf file")
		return 2
	}
	pk := pkgload.New()
	entry, projectDir, rerr := resolveEntryTarget(p.Pos[0], pk)
	if rerr != nil {
		if format == "json" {
			report := newCheckReport(p.Pos[0], 1)
			report.Diagnostics = append(report.Diagnostics, newCheckDiagnostic("io", p.Pos[0], 0, 0, rerr.Error()))
			report.ErrorCount = 1
			if err := writeCheckReport(report); err != nil {
				fmt.Fprintf(os.Stderr, "cannot write JSON report: %v\n", err)
			}
			return 1
		}
		fmt.Fprintln(os.Stderr, rerr)
		return 1
	}

	var store *cache.Store
	if !noCache && isProjectCacheTarget(p.Pos[0], projectDir) {
		lintOpt := "lint=0"
		if lint {
			lintOpt = "lint=1"
		}
		store = cache.New(projectDir, cache.BuildFingerprint(version, targetTriple, "cmd=check", lintOpt))
	}

	var errs []check.Error
	var checkWarns []check.Error
	var warns []*check.Error
	filesChecked := 0
	cacheHit := false

	if store != nil {
		if entries, _, ok := store.FastProbe(entry, fastProbeSource(pk)); ok {
			if ent := entries[filepath.ToSlash(entry)]; ent != nil {
				errs = fromCachedDiags(ent.CheckErrors)
				checkWarns = fromCachedDiags(ent.CheckWarnings)
				warns = fromCachedPtrDiags(ent.LintWarnings)
				filesChecked = len(entries)
				cacheHit = true
			}
		}
	}

	if !cacheHit {
		prog := &check.Program{Entry: entry}
		seen := map[string]bool{}
		if diag := loadProgram(prog, entry, seen, pk, ""); diag != nil {
			if format == "json" {
				report := newCheckReport(entry, 1)
				report.FilesChecked = len(prog.Files)
				report.Diagnostics = append(report.Diagnostics, newLoadDiagnostic(diag))
				report.ErrorCount = 1
				if err := writeCheckReport(report); err != nil {
					fmt.Fprintf(os.Stderr, "cannot write JSON report: %v\n", err)
				}
				return 1
			}
			printLoadDiagnostic(diag)
			return 1
		}
		var facts *check.Facts
		errs, facts = check.RunWithFacts(prog, true)
		sort.SliceStable(errs, func(i, j int) bool { return errs[i].Error() < errs[j].Error() })
		if facts != nil {
			checkWarns = append(checkWarns, facts.Warnings...)
			sort.SliceStable(checkWarns, func(i, j int) bool { return checkWarns[i].Error() < checkWarns[j].Error() })
		}
		if lint {
			warns = check.Lint(prog)
			sort.SliceStable(warns, func(i, j int) bool { return warns[i].Error() < warns[j].Error() })
		}
		filesChecked = len(prog.Files)
		if store != nil {
			hashes, deps := collectProgramGraph(prog, pk)
			saveProgramModules(store, entry, hashes, deps, errs, checkWarns, warns)
		}
	}
	if format == "json" {
		report := newCheckReport(entry, len(errs)+len(checkWarns)+len(warns))
		report.FilesChecked = filesChecked
		for _, e := range errs {
			related := make([]checkRelated, 0, len(e.Related))
			for _, r := range e.Related {
				related = append(related, checkRelated{
					File:    filepath.ToSlash(r.File),
					Line:    r.Line,
					Col:     r.Col,
					Message: r.Msg,
				})
			}
			report.Diagnostics = append(report.Diagnostics, checkDiagnostic{
				Stage:    "check",
				Severity: "error",
				Code:     extractDiagCode(e.Msg),
				File:     filepath.ToSlash(e.File),
				Line:     e.Line,
				Col:      e.Col,
				Message:  e.Msg,
				Related:  related,
			})
		}
		for _, w := range checkWarns {
			report.Diagnostics = append(report.Diagnostics, checkDiagnostic{
				Stage:    "check",
				Severity: "warning",
				Code:     extractDiagCode(w.Msg),
				File:     filepath.ToSlash(w.File),
				Line:     w.Line,
				Col:      w.Col,
				Message:  w.Msg,
				Related:  make([]checkRelated, 0),
			})
		}
		report.ErrorCount = len(errs)
		for _, w := range warns {
			related := make([]checkRelated, 0, len(w.Related))
			for _, r := range w.Related {
				related = append(related, checkRelated{
					File:    filepath.ToSlash(r.File),
					Line:    r.Line,
					Col:     r.Col,
					Message: r.Msg,
				})
			}
			report.Diagnostics = append(report.Diagnostics, checkDiagnostic{
				Stage:    "lint",
				Severity: "warning",
				Code:     extractDiagCode(w.Msg),
				File:     filepath.ToSlash(w.File),
				Line:     w.Line,
				Col:      w.Col,
				Message:  w.Msg,
				Related:  related,
			})
		}
		if err := writeCheckReport(report); err != nil {
			fmt.Fprintf(os.Stderr, "cannot write JSON report: %v\n", err)
			return 1
		}
		if report.ErrorCount > 0 {
			return 1
		}
		return 0
	}
	for _, e := range errs {
		fmt.Fprintln(os.Stderr, e.Error())
		for _, r := range e.Related {
			fmt.Fprintf(os.Stderr, "  note: %s:%d:%d: %s\n", filepath.ToSlash(r.File), r.Line, r.Col, r.Msg)
		}
	}
	for _, w := range checkWarns {
		fmt.Fprintf(os.Stderr, "%s:%d:%d: warning: %s\n", filepath.ToSlash(w.File), w.Line, w.Col, w.Msg)
	}
	for _, w := range warns {
		fmt.Fprintf(os.Stderr, "%s:%d:%d: warning: %s\n", filepath.ToSlash(w.File), w.Line, w.Col, w.Msg)
		for _, r := range w.Related {
			fmt.Fprintf(os.Stderr, "  note: %s:%d:%d: %s\n", filepath.ToSlash(r.File), r.Line, r.Col, r.Msg)
		}
	}
	if len(errs) > 0 {
		fmt.Fprintf(os.Stderr, "found %d error(s)\n", len(errs))
		return 1
	}
	fmt.Printf("checked %d file(s)\n", filesChecked)
	return 0
}

type checkReport struct {
	Version      string            `json:"version"`
	Format       string            `json:"format"`
	Entry        string            `json:"entry"`
	FilesChecked int               `json:"files_checked"`
	ErrorCount   int               `json:"error_count"`
	Diagnostics  []checkDiagnostic `json:"diagnostics"`
}

type checkDiagnostic struct {
	Stage    string         `json:"stage"`
	Severity string         `json:"severity"`
	Code     string         `json:"code"`
	File     string         `json:"file"`
	Line     int            `json:"line"`
	Col      int            `json:"col"`
	Message  string         `json:"message"`
	Related  []checkRelated `json:"related"`
}

type checkRelated struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Col     int    `json:"col"`
	Message string `json:"message"`
}

func newCheckReport(entry string, capacity int) checkReport {
	return checkReport{
		Version:     "1",
		Format:      "json",
		Entry:       filepath.ToSlash(entry),
		Diagnostics: make([]checkDiagnostic, 0, capacity),
	}
}

func newCheckDiagnostic(stage, file string, line, col int, message string) checkDiagnostic {
	return checkDiagnostic{
		Stage:    stage,
		Severity: "error",
		File:     filepath.ToSlash(file),
		Line:     line,
		Col:      col,
		Message:  message,
		Related:  make([]checkRelated, 0),
	}
}

func newLoadDiagnostic(diag *loadDiag) checkDiagnostic {
	return checkDiagnostic{
		Stage:    diag.stage,
		Severity: "error",
		File:     filepath.ToSlash(diag.file),
		Line:     diag.line,
		Col:      diag.col,
		Message:  diag.msg,
		Related:  make([]checkRelated, 0),
		Code:     extractDiagCode(diag.msg),
	}
}

func writeCheckReport(report checkReport) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetEscapeHTML(false)
	return enc.Encode(report)
}

var diagnosticCodePattern = regexp.MustCompile(`^(?:\[(E[0-9]{4})\]|(E[0-9]{4}):)`)

func extractDiagCode(msg string) string {
	matches := diagnosticCodePattern.FindStringSubmatch(msg)
	if len(matches) == 0 {
		return ""
	}
	if matches[1] != "" {
		return matches[1]
	}
	return matches[2]
}

// compileIR runs front end through intermediate code: check then lower. `nf ir` stops here
// and compileChain appends the emit step after it. Whatever step fails, its message is printed
// verbatim.
func compileIR(prog *check.Program) (*ir.Prog, bool) {
	errs, facts := check.RunWithFacts(prog, true)
	sort.SliceStable(errs, func(i, j int) bool { return errs[i].Error() < errs[j].Error() })
	for _, e := range errs {
		fmt.Fprintln(os.Stderr, e.Error())
	}
	if facts != nil {
		for _, w := range facts.Warnings {
			fmt.Fprintf(os.Stderr, "%s:%d:%d: warning: %s\n", filepath.ToSlash(w.File), w.Line, w.Col, w.Msg)
		}
	}
	if len(errs) > 0 {
		fmt.Fprintf(os.Stderr, "found %d error(s)\n", len(errs))
		return nil, false
	}
	p, err := lower.Run(prog, facts)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		if les, ok := err.(lower.Errors); ok && len(les) > 1 {
			fmt.Fprintf(os.Stderr, "found %d error(s)\n", len(les))
		}
		return nil, false
	}
	return p, true
}

// compileChain runs front end through machine code: check, intermediate code, emit. It
// returns the assembler, the data layout and the entry offset inside the code, because the two
// paths - producing an exe and running straight out of memory - each append their own last
// step after it. Whatever step fails, its message is printed verbatim.
func compileChain(prog *check.Program) (*codegen.Linker, *codegen.DataLayout, int, bool) {
	p, ok := compileIR(prog)
	if !ok {
		return nil, nil, 0, false
	}
	l := codegen.NewLinker()
	d := codegen.BuildData(p)
	entry, err := codegen.Emit(p, l, d)
	if err != nil {
		fmt.Fprintln(os.Stderr, "code generation failed:", err)
		return nil, nil, 0, false
	}
	return l, d, entry, true
}

// compileAll runs front end all the way to the product: check, intermediate code, machine
// code, PE bytes.
func compileAll(prog *check.Program, version, originalFilename string) ([]byte, bool) {
	l, d, entry, ok := compileChain(prog)
	if !ok {
		return nil, false
	}
	exe, err := l.BuildWithVersion(d.User, entry, pe.VersionInfo{
		Version:          version,
		OriginalFilename: originalFilename,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "image assembly failed:", err)
		return nil, false
	}
	return exe, true
}

// cmdBuild produces one standalone executable: by default next to the source file
// with the same name plus the local suffix, while a name given by -o is taken as the base name -
// the local suffix is added when it is missing and never doubled. The product
// runs by itself - this machine needs neither nf nor any runtime. The suffix is added because on
// Windows a product without one cannot be started by double-clicking, and another program looking
// for "name.exe" gets "file not found".
func cmdBuild(args []string) int {
	p, err := parseCLI(args, []cliFlag{
		{Name: "-o", TakesVal: true},
		{Name: "--no-cache"},
	}, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if p.Help {
		return printSubHelp("build")
	}
	out := p.Values["-o"]
	noCache := p.Bools["--no-cache"]
	if len(p.Pos) == 0 {
		fmt.Fprintln(os.Stderr, "expected a .nf file")
		return 2
	}
	pk := pkgload.New()
	entry, projectDir, rerr := resolveEntryTarget(p.Pos[0], pk)
	if rerr != nil {
		fmt.Fprintln(os.Stderr, rerr)
		return 1
	}
	if out == "" {
		out = strings.TrimSuffix(entry, ".nf") + exeSuffix()
	} else if !strings.HasSuffix(strings.ToLower(out), exeSuffix()) {
		out += exeSuffix()
	}

	var store *cache.Store
	if !noCache && isProjectCacheTarget(p.Pos[0], projectDir) {
		store = cache.New(projectDir, cache.BuildFingerprint(version, targetTriple, "cmd=build"))
	}

	var exe []byte
	if store != nil {
		if _, entryKey, ok := store.FastProbe(entry, fastProbeSource(pk)); ok {
			if cachedBin, hit := store.LoadBuild(entryKey, filepath.Base(out)); hit {
				exe = cachedBin
			}
		}
	}

	if exe == nil {
		prog := &check.Program{Entry: entry}
		seen := map[string]bool{}
		if !load(prog, entry, seen, pk, "") {
			return 1
		}
		var ok bool
		exe, ok = compileAll(prog, version, filepath.Base(out))
		if !ok {
			return 1
		}
		if store != nil {
			hashes, deps := collectProgramGraph(prog, pk)
			entryKey := saveProgramModules(store, entry, hashes, deps, nil, nil, nil)
			// Best-effort cache write: failing to persist must not fail the build.
			_ = store.SaveBuild(entryKey, filepath.Base(out), exe)
		}
	}
	if err := os.WriteFile(out, exe, 0o755); err != nil {
		fmt.Fprintf(os.Stderr, "%s: cannot write output: %v\n", out, err)
		return 1
	}
	fmt.Println(out)
	return 0
}

// exeSuffix is this machine's executable file suffix. Only Windows x64 is produced today.
func exeSuffix() string { return ".exe" }

// load reads one file and pulls in its imports recursively; any step that fails prints its
// message on standard error. pk records this pass's loading state (containers already opened,
// nf.json files already read) and root is the package root this file belongs to: the project's
// own files pass empty, a file inside a package passes that package's root, and a `./` file
// imported by a package belongs to the same package.
func load(p *check.Program, path string, seen map[string]bool, pk *pkgload.Loader, root string) bool {
	diag := loadProgram(p, path, seen, pk, root)
	if diag != nil {
		printLoadDiagnostic(diag)
		return false
	}
	return true
}

type loadDiag struct {
	stage string
	file  string
	msg   string
	line  int
	col   int
}

func printLoadDiagnostic(diag *loadDiag) {
	switch diag.stage {
	case "io":
		if diag.msg == "cannot read file" {
			fmt.Fprintf(os.Stderr, "%s: cannot read file\n", diag.file)
		} else {
			fmt.Fprintln(os.Stderr, diag.msg)
		}
	case "lex", "parse":
		if diag.line > 0 || diag.col > 0 {
			fmt.Fprintf(os.Stderr, "%s:%d:%d: error: %s\n", diag.file, diag.line, diag.col, diag.msg)
		} else {
			fmt.Fprintf(os.Stderr, "%s: %s\n", diag.file, diag.msg)
		}
	}
}

func loadProgram(p *check.Program, path string, seen map[string]bool, pk *pkgload.Loader, root string) *loadDiag {
	if p.PkgRefs == nil {
		p.PkgRefs = map[string]string{}
	}
	if p.PkgRoots == nil {
		p.PkgRoots = map[string]string{}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return &loadDiag{stage: "io", file: filepath.ToSlash(path), msg: err.Error()}
	}
	// Normalise deduplication keys to the spelling actually on disk first: `./A.nf` and `./a.nf` are the same file
	// on a case-insensitive system, and registering both would define the same item twice; one file reached by several paths
	// counts once. File.Path keeps the spelling as written, so paths in diagnostics do not grow longer.
	key := filepath.ToSlash(pkgload.RealCase(abs))
	if seen[key] {
		return nil
	}
	seen[key] = true
	src, ok := pk.ReadSource(key)
	if !ok {
		// Do not print the system error object verbatim: it carries an English message and the full absolute path;
		// what needs saying is "which import could not find its file".
		return &loadDiag{stage: "io", file: filepath.ToSlash(path), msg: "cannot read file"}
	}
	toks, lerr := lexer.Lex(src)
	if lerr != nil {
		var le *lexer.Error
		if errors.As(lerr, &le) {
			return &loadDiag{stage: "lex", file: filepath.ToSlash(path), line: le.Line, col: le.Col, msg: le.Msg}
		}
		return &loadDiag{stage: "lex", file: filepath.ToSlash(path), msg: lerr.Error()}
	}
	f, perr := parser.Parse(filepath.ToSlash(path), toks)
	if perr != nil {
		var pe *parser.Error
		if errors.As(perr, &pe) {
			return &loadDiag{stage: "parse", file: filepath.ToSlash(path), line: pe.Line, col: pe.Col, msg: pe.Msg}
		}
		return &loadDiag{stage: "parse", file: filepath.ToSlash(path), msg: perr.Error()}
	}
	given := filepath.ToSlash(path)
	if root != "" {
		p.PkgRoots[given] = root
	}
	p.Files = append(p.Files, f)
	for _, imp := range f.Imports {
		if imp.Package != "" {
			// The whole-module import: pk resolves the package root and facade file, and the facade is then traversed recursively.
			newRoot, facade, rerr := pk.Resolve(p, given, imp.Path, root)
			if rerr != nil {
				return &loadDiag{stage: "io", file: given, msg: rerr.Error()}
			}
			if p.Facades == nil {
				p.Facades = map[string]bool{}
			}
			// The facade is the package's outward-facing file. The check that a facade cannot export a dependency's types
			// applies only to it; other files in the package are not subject to that rule.
			p.Facades[filepath.ToSlash(facade)] = true
			if diag := loadProgram(p, facade, seen, pk, newRoot); diag != nil {
				return diag
			}
			continue
		}
		// The braced form: the path must start with ./ or ../. Statements with another spelling are not looked up on disk;
		// the checker reports them instead.
		if !check.IsLocalImportPath(imp.Path) {
			continue
		}
		// Use the same path rules as the checker and the lowering pass (check.ResolveImportPath): when a path from the command line
		// contains directories, computing it independently here yields "the checker accepts it, the back end does not".
		target := check.ResolveImportPath(given, imp.Path)
		// A file in a package reaching another part of that package belongs to the same package; files outside the package must not be
		// registered as belonging to it - otherwise "a file in a package may import only files in the same package" cannot be diagnosed,
		// and the container fails to compile for its consumer (the outside files never entered the container).
		next := root
		if root != "" && !strings.HasPrefix(target, root+"/") {
			next = ""
		}
		if diag := loadProgram(p, target, seen, pk, next); diag != nil {
			return diag
		}
	}
	return nil
}

// cmdIR prints the lowered intermediate code to standard output, one instruction per line.
// It walks the first half of `nf build`: check then
// lower, stopping at intermediate code with no machine code and no file written. The output is
// identical, character for character, to what ir.Dump prints in the unit tests.
func cmdIR(args []string) int {
	p, err := parseCLI(args, nil, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if p.Help {
		return printSubHelp("ir")
	}
	if len(p.Pos) == 0 {
		fmt.Fprintln(os.Stderr, "expected a .nf file")
		return 2
	}
	pk := pkgload.New()
	entry, _, rerr := resolveEntryTarget(p.Pos[0], pk)
	if rerr != nil {
		fmt.Fprintln(os.Stderr, rerr)
		return 1
	}
	prog := &check.Program{Entry: entry}
	seen := map[string]bool{}
	if !load(prog, entry, seen, pk, "") {
		return 1
	}
	irProg, ok := compileIR(prog)
	if !ok {
		return 1
	}
	fmt.Print(ir.Dump(irProg))
	return 0
}

func cmdLSP(args []string) int {
	p, err := parseCLI(args, nil, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if p.Help {
		return printSubHelp("lsp")
	}
	ls.SetVersion(version)
	if err := ls.Serve(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "language server:", err)
		return 1
	}
	return 0
}

// cmdVersion reports which version the compiler itself is. It reads nothing and always
// exits 0 - scripts use it to check whether the compiler is installed.
func cmdVersion(args []string) int {
	if len(args) > 0 {
		p, err := parseCLI(args, nil, false)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		if p.Help {
			return printSubHelp("version")
		}
	}
	// The target triple follows the version number: this release ships only Windows x64, and scripts use it to confirm the platform of the binary.
	fmt.Printf("nf %s %s\n", version, targetTriple)
	return 0
}

// cmdTokens cuts a file into its token stream and prints one token per line as kind:text.
// The site's syntax highlighter uses it as the reference: highlighter and compiler must
// recognise the same set of tokens.
func cmdTokens(args []string) int {
	p, err := parseCLI(args, nil, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if p.Help {
		return printSubHelp("tokens")
	}
	if len(p.Pos) == 0 {
		fmt.Fprintln(os.Stderr, "expected a .nf file")
		return 2
	}
	src, err := os.ReadFile(p.Pos[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	toks, lerr := lexer.Lex(string(src))
	if lerr != nil {
		var le *lexer.Error
		if errors.As(lerr, &le) {
			fmt.Fprintf(os.Stderr, "%s:%d:%d: error: %s\n", p.Pos[0], le.Line, le.Col, le.Msg)
		} else {
			fmt.Fprintf(os.Stderr, "%v\n", lerr)
		}
		return 1
	}
	for _, t := range toks {
		text := t.Text
		if t.Kind == lexer.EOF {
			break
		}
		if t.Kind == lexer.NL {
			text = `\n`
		}
		fmt.Printf("%s:%s\n", t.Kind, text)
	}
	return 0
}
