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
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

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
		fmt.Fprintln(os.Stderr, "usage: nf check file.nf | nf build file.nf [-o output] | nf pack facade.nf [-o package] | nf inspect package.nfpack | nf file.nf | nf tokens file.nf | nf ir file.nf | nf fmt file.nf [-w] | nf lsp | nf dap | nf version")
		return 2
	}
	switch args[0] {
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
		return cmdLSP()
	case "dap":
		return cmdDAP(args[1:])
	case "version":
		return cmdVersion()
	case "check":
		return cmdCheck(args[1:])
	case "build":
		return cmdBuild(args[1:])
	default:
		if strings.HasSuffix(args[0], ".nf") {
			return cmdRun(args)
		}
		fmt.Fprintf(os.Stderr, "unknown command %q\n", args[0])
		return 2
	}
}

func cmdCheck(args []string) int {
	args = dropFlag(args, "-o")
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "expected a .nf file")
		return 2
	}
	entry := filepath.ToSlash(args[0])
	prog := &check.Program{Entry: entry}
	seen := map[string]bool{}
	pk := pkgload.New()
	if !load(prog, entry, seen, pk, "") {
		return 1
	}
	errs := check.Run(prog)
	sort.SliceStable(errs, func(i, j int) bool { return errs[i].Error() < errs[j].Error() })
	for _, e := range errs {
		fmt.Fprintln(os.Stderr, e.Error())
	}
	if len(errs) > 0 {
		fmt.Fprintf(os.Stderr, "found %d error(s)\n", len(errs))
		return 1
	}
	fmt.Printf("checked %d file(s)\n", len(prog.Files))
	return 0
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
	out := ""
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] == "-o" {
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "-o requires an output name")
				return 2
			}
			out = args[i+1]
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	if len(rest) == 0 {
		fmt.Fprintln(os.Stderr, "expected a .nf file")
		return 2
	}
	entry := filepath.ToSlash(rest[0])
	if out == "" {
		out = strings.TrimSuffix(entry, ".nf") + exeSuffix()
	} else if !strings.HasSuffix(strings.ToLower(out), exeSuffix()) {
		out += exeSuffix()
	}
	prog := &check.Program{Entry: entry}
	seen := map[string]bool{}
	pk := pkgload.New()
	if !load(prog, entry, seen, pk, "") {
		return 1
	}
	exe, ok := compileAll(prog, version, filepath.Base(out))
	if !ok {
		return 1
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

// dropFlag removes -o together with its value so that check can also accept build's
// argument shape.
func dropFlag(args []string, flag string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		if args[i] == flag {
			i++
			continue
		}
		out = append(out, args[i])
	}
	return out
}

// load reads one file and pulls in its imports recursively; any step that fails prints its
// message on standard error. pk records this pass's loading state (containers already opened,
// nf.json files already read) and root is the package root this file belongs to: the project's
// own files pass empty, a file inside a package passes that package's root, and a `./` file
// imported by a package belongs to the same package.
func load(p *check.Program, path string, seen map[string]bool, pk *pkgload.Loader, root string) bool {
	if p.PkgRefs == nil {
		p.PkgRefs = map[string]string{}
	}
	if p.PkgRoots == nil {
		p.PkgRoots = map[string]string{}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return false
	}
	// Normalise deduplication keys to the spelling actually on disk first: `./A.nf` and `./a.nf` are the same file
	// on a case-insensitive system, and registering both would define the same item twice; one file reached by several paths
	// counts once. File.Path keeps the spelling as written, so paths in diagnostics do not grow longer.
	key := filepath.ToSlash(pkgload.RealCase(abs))
	if seen[key] {
		return true
	}
	seen[key] = true
	src, ok := pk.ReadSource(key)
	if !ok {
		// Do not print the system error object verbatim: it carries an English message and the full absolute path;
		// what needs saying is "which import could not find its file".
		fmt.Fprintf(os.Stderr, "%s: cannot read file\n", path)
		return false
	}
	toks, lerr := lexer.Lex(src)
	if lerr != nil {
		var le *lexer.Error
		if errors.As(lerr, &le) {
			fmt.Fprintf(os.Stderr, "%s:%d:%d: error: %s\n", path, le.Line, le.Col, le.Msg)
		} else {
			fmt.Fprintf(os.Stderr, "%s: %v\n", path, lerr)
		}
		return false
	}
	f, perr := parser.Parse(filepath.ToSlash(path), toks)
	if perr != nil {
		var pe *parser.Error
		if errors.As(perr, &pe) {
			fmt.Fprintf(os.Stderr, "%s:%d:%d: error: %s\n", path, pe.Line, pe.Col, pe.Msg)
		} else {
			fmt.Fprintf(os.Stderr, "%s: %v\n", path, perr)
		}
		return false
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
				fmt.Fprintln(os.Stderr, rerr)
				return false
			}
			if p.Facades == nil {
				p.Facades = map[string]bool{}
			}
			// The facade is the package's outward-facing file. The check that a facade cannot export a dependency's types
			// applies only to it; other files in the package are not subject to that rule.
			p.Facades[filepath.ToSlash(facade)] = true
			if !load(p, facade, seen, pk, newRoot) {
				return false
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
		if !load(p, target, seen, pk, next) {
			return false
		}
	}
	return true
}

// cmdIR prints the lowered intermediate code to standard output, one instruction per line.
// It walks the first half of `nf build`: check then
// lower, stopping at intermediate code with no machine code and no file written. The output is
// identical, character for character, to what ir.Dump prints in the unit tests.
func cmdIR(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "expected a .nf file")
		return 2
	}
	entry := filepath.ToSlash(args[0])
	prog := &check.Program{Entry: entry}
	seen := map[string]bool{}
	pk := pkgload.New()
	if !load(prog, entry, seen, pk, "") {
		return 1
	}
	p, ok := compileIR(prog)
	if !ok {
		return 1
	}
	fmt.Print(ir.Dump(p))
	return 0
}

// cmdLSP starts the language server: it reads editor messages from standard input and writes replies and diagnostics to standard output.
//
// cmdLSP starts the language server: it takes the editor's messages on standard input and
// answers with responses and squiggles on standard output. This path does not read a
// file name from the command line but the current text inside the editor; the error wording and
// its line and column are the same ones `nf check` produces, only in a shape the editor can
// draw (internal/ls). Apart from the protocol's own messages, standard output must not carry a
// second byte.
func cmdLSP() int {
	ls.SetVersion(version)
	if err := ls.Serve(os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "language server:", err)
		return 1
	}
	return 0
}

// cmdVersion reports which version the compiler itself is. It reads nothing and always
// exits 0 - scripts use it to check whether the compiler is installed.
func cmdVersion() int {
	// The target triple follows the version number: this release ships only Windows x64, and scripts use it to confirm the platform of the binary.
	fmt.Printf("nf %s %s\n", version, targetTriple)
	return 0
}

// cmdTokens cuts a file into its token stream and prints one token per line as kind:text.
// The site's syntax highlighter uses it as the reference: highlighter and compiler must
// recognise the same set of tokens.
func cmdTokens(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "expected a .nf file")
		return 2
	}
	src, err := os.ReadFile(args[0])
	if err != nil {
		fmt.Fprintf(os.Stderr, "%v\n", err)
		return 1
	}
	toks, lerr := lexer.Lex(string(src))
	if lerr != nil {
		var le *lexer.Error
		if errors.As(lerr, &le) {
			fmt.Fprintf(os.Stderr, "%s:%d:%d: error: %s\n", args[0], le.Line, le.Col, le.Msg)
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
