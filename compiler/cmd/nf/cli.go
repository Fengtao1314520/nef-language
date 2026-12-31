// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"neflang.org/nf/internal/pkgfmt"
	"neflang.org/nf/internal/pkgload"
)

type cliFlag struct {
	Name     string
	TakesVal bool
}

type cliParsed struct {
	Help    bool
	Values  map[string]string
	Bools   map[string]bool
	Pos     []string
	AfterDD []string
	HasDD   bool
}

// parseCLI parses flags and positional arguments using a uniform rule across subcommands.
// When stopAtFirstPos is true, parsing stops once the first positional argument is seen
// (used by `nf run` so trailing script flags pass through untouched), while `--` always
// splits `nf` flags from script arguments.
func parseCLI(args []string, defs []cliFlag, stopAtFirstPos bool) (*cliParsed, error) {
	p := &cliParsed{
		Values: map[string]string{},
		Bools:  map[string]bool{},
	}
	byName := make(map[string]cliFlag, len(defs))
	for _, d := range defs {
		byName[d.Name] = d
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			p.HasDD = true
			p.AfterDD = append([]string(nil), args[i+1:]...)
			break
		}
		if stopAtFirstPos && len(p.Pos) > 0 {
			p.Pos = append(p.Pos, args[i:]...)
			break
		}
		if a == "--help" || a == "-h" {
			p.Help = true
			continue
		}
		if strings.HasPrefix(a, "-") && a != "-" {
			name, val, hasEq := strings.Cut(a, "=")
			def, ok := byName[name]
			if !ok {
				return nil, fmt.Errorf("unknown flag %q", name)
			}
			if def.TakesVal {
				if hasEq {
					p.Values[name] = val
				} else {
					if i+1 >= len(args) || args[i+1] == "--" {
						return nil, fmt.Errorf("%s requires a value", name)
					}
					i++
					p.Values[name] = args[i]
				}
				continue
			}
			if hasEq {
				return nil, fmt.Errorf("flag %s does not take a value", name)
			}
			p.Bools[name] = true
			continue
		}
		p.Pos = append(p.Pos, a)
		if stopAtFirstPos {
			// Check whether the immediate next argument is `--` (e.g. `nf run app.nf -- --flag`).
			if i+1 < len(args) && args[i+1] == "--" {
				p.HasDD = true
				p.AfterDD = append([]string(nil), args[i+2:]...)
			} else {
				p.AfterDD = append([]string(nil), args[i+1:]...)
			}
			break
		}
	}
	return p, nil
}

const topUsage = `usage: nf <command> [options] [args]
       nf <file.nf> [args...]

Commands:
  run       Compile in memory and run a .nf file or project (.)
  check     Type-check and ownership-check a .nf file or project (.)
  build     Compile a .nf file or project (.) to a standalone executable
  clean     Remove the incremental build cache (.nf-cache/)
  test      Discover and run .nf test files in memory
  api       Export public package API signatures or diff two versions
  schema    Export compile-time JSON Schema for a .nf file or specific type
  explain   Explain ownership creation, handoff, borrow, and invalidation
  doc       Statically check NEF code examples in Markdown documentation
  lock      Generate or verify nf.lock.json dependency hashes
  pack      Package a library into a .nfpack archive
  inspect   Audit a .nfpack archive without extracting
  fmt       Format a .nf source file
  tokens    Print lexical tokens of a .nf file
  ir        Print lowered IR of a .nf file
  lsp       Start the Language Server Protocol server
  dap       Start the Debug Adapter Protocol server
  version   Print the compiler version and target

Global options:
  -h, --help      Show help for nf or a subcommand
  -v, --version   Print compiler version
`

var subHelps = map[string]string{
	"run": `usage: nf run [options] <file.nf|dir> [--] [script args...]
       nf <file.nf> [script args...]

Compile and execute a .nf program or project (.) in memory without writing a temporary .exe.
Use '--' to separate nf flags from script arguments.

Options:
  -h, --help   Show this help message
`,
	"check": `usage: nf check [options] <file.nf|dir>

Run lexing, parsing, type checking, and ownership checking.

Options:
  --format <text|json>   Output format (default: text)
  --lint                 Run non-blocking lint checks
  --no-cache             Bypass the incremental cache and run a full check
  -h, --help             Show this help message
`,
	"clean": `usage: nf clean [dir]

Remove the incremental compilation cache (.nf-cache/) from dir (default: .).

Options:
  -h, --help             Show this help message
`,
	"schema": `usage: nf schema <file.nf|dir> [TypeName]

Export a Draft 2020-12 JSON Schema at compile time (zero runtime reflection).
When TypeName is omitted, exports a $defs bundle for all concrete types in the entry file.

Options:
  -h, --help             Show this help message
`,
	"build": `usage: nf build [options] <file.nf|dir>

Compile a .nf file or project (.) into a standalone native executable.

Options:
  -o <output>   Output executable path (adds .exe if omitted)
  --no-cache    Bypass the incremental cache and run a full rebuild
  -h, --help    Show this help message
`,
	"test": `usage: nf test [path...] [options]

Discover and execute test .nf files (*_test.nf, test_*.nf, *_check.nf) in memory.
When path is omitted or '.', reads test_dir from nf.json if present.
Test files may declare '// @case <name>' and '// @external' metadata comments.

Options:
  --filter <pattern>     Run only tests whose path or case name contains pattern
  --offline              Skip tests marked '// @external'
  --external-only        Run only tests marked '// @external'
  --leak-check           Three-point resource leak check (T0 vs T1 differential + T2 gate)
  --leak-rounds <n>      Workload rounds for --leak-check (default: 50, minimum: 2)
  --format <text|json>   Output format (default: text)
  --timeout <ms>         Per-test timeout in milliseconds (default: 30000)
  -h, --help             Show this help message
`,
	"lock": `usage: nf lock [dir] [options]

Generate or verify nf.lock.json dependency content hashes for a project.

Options:
  --check      Verify existing nf.lock.json without modifying it
  -h, --help   Show this help message
`,
	"api": `usage: nf api [--format text|json] <file.nf|dir>
       nf api diff [--format text|json] <old> <new>

Export exported public signatures (including take parameters and tagged enums)
or compare two API snapshots / .nf entries for breaking changes.

Options:
  --format <text|json>   Output format (default: text)
  -h, --help             Show this help message
`,
	"explain": `usage: nf explain [options] <file.nf|dir>

Explain object creation, take ownership transfers, borrow-table pruning,
reassignment recovery, and invalidation reasons from check.Facts / OwnershipPlan.

Options:
  --symbol <name>        Filter explanations to a specific symbol or field name
  --line <n>             Filter explanations touching 1-based source line n
  --format <text|json>   Output format (default: text)
  -h, --help             Show this help message
`,
	"doc": `usage: nf doc [options] <file.md|dir>...

Extract fenced NEF code examples (` + "```nf" + `, ` + "```nf-bad" + `, ` + "```nf-frag" + `) from Markdown
documentation and verify them statically with lexer, parser, and checker.

Options:
  --format <text|json>   Output format (default: text)
  -h, --help             Show this help message
`,
	"pack": `usage: nf pack <facade.nf> [-o <archive.nfpack>]

Package a library directory and its dependencies into a .nfpack archive.

Options:
  -o <archive>   Output .nfpack file path
  -h, --help     Show this help message
`,
	"inspect": `usage: nf inspect <package.nfpack>

Audit a .nfpack archive's manifest, dependency tree, and SHA-256 checksums.

Options:
  -h, --help   Show this help message
`,
	"fmt": `usage: nf fmt [-w] <file.nf>

Format a .nf source file using the standard formatter.

Options:
  -w           Write result back to file instead of stdout
  -h, --help   Show this help message
`,
	"tokens": `usage: nf tokens <file.nf>

Print the lexical token stream of a .nf file.

Options:
  -h, --help   Show this help message
`,
	"ir": `usage: nf ir <file.nf>

Print the lowered intermediate representation of a .nf file or project (.).

Options:
  -h, --help   Show this help message
`,
	"lsp": `usage: nf lsp

Start the Language Server Protocol server over stdin/stdout.

Options:
  -h, --help   Show this help message
`,
	"dap": `usage: nf dap [program.nf --debuggee <port> [--break-on-throw] [args...]]

Start the Debug Adapter Protocol server over stdin/stdout.

Options:
  -h, --help   Show this help message
`,
	"version": `usage: nf version

Print the compiler version and target triple.

Options:
  -h, --help   Show this help message
`,
}

func printSubHelp(sub string) int {
	text, ok := subHelps[sub]
	if !ok {
		fmt.Fprintf(os.Stderr, "unknown help topic %q\n", sub)
		return 2
	}
	fmt.Print(text)
	return 0
}

// resolveEntryTarget resolves a CLI target (either a .nf file path or a project directory
// such as ".") into the canonical entry .nf path, validating nf.json compiler constraints
// and nf.lock.json hashes when present.
func resolveEntryTarget(target string, pk *pkgload.Loader) (string, string, error) {
	cleaned := filepath.FromSlash(target)
	info, statErr := os.Stat(cleaned)
	var entry string
	var projectDir string
	if statErr == nil && info.IsDir() {
		projectDir = filepath.ToSlash(cleaned)
		manifest := filepath.ToSlash(filepath.Join(cleaned, pkgfmt.Manifest))
		meta, ok := pk.RootMeta(projectDir)
		if !ok {
			if _, err := os.Stat(filepath.FromSlash(manifest)); err == nil {
				if _, rerr := pkgfmt.ReadMeta(manifest); rerr != nil {
					return "", "", rerr
				}
			}
			// Fallback to main.nf when nf.json is absent.
			fallback := filepath.ToSlash(filepath.Join(cleaned, "main.nf"))
			if _, err := os.Stat(filepath.FromSlash(fallback)); err == nil {
				entry = fallback
			} else {
				return "", "", fmt.Errorf("%s: missing %s or main.nf", projectDir, pkgfmt.Manifest)
			}
		} else {
			if meta.Compiler != "" {
				if err := pkgfmt.CheckCompilerVersion(meta.Compiler, version); err != nil {
					return "", "", err
				}
			}
			if meta.Entry != "" {
				entry = filepath.ToSlash(filepath.Join(cleaned, filepath.FromSlash(meta.Entry)))
			} else {
				fallback := filepath.ToSlash(filepath.Join(cleaned, "main.nf"))
				if _, err := os.Stat(filepath.FromSlash(fallback)); err == nil {
					entry = fallback
				} else {
					return "", "", fmt.Errorf("%s: nf.json has no 'entry' field and no main.nf found", projectDir)
				}
			}
		}
	} else {
		entry = filepath.ToSlash(target)
		projectDir = pk.OwnerDir(entry)
		if meta, ok := pk.RootMeta(projectDir); ok && meta.Compiler != "" {
			if err := pkgfmt.CheckCompilerVersion(meta.Compiler, version); err != nil {
				return "", "", err
			}
		}
	}
	if projectDir != "" {
		if err := pk.VerifyProjectLock(projectDir); err != nil {
			return "", "", err
		}
	}
	return entry, projectDir, nil
}
