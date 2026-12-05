# Nef

![Version](https://img.shields.io/badge/version-v1.0.0-blue)
[![License](https://img.shields.io/badge/license-Apache--2.0%20with%20Nef%20Output%20Exception-green)](LICENSE)
[![Docs](https://img.shields.io/badge/docs-CC%20BY%204.0-yellow)](nef-licensing/LICENSE-DOCS.md)
[![Platform](https://img.shields.io/badge/platform-Windows%20x64-lightgrey)](#requirements)

中文说明见 [README.zh-CN.md](README.zh-CN.md).

Nef is a statically typed language: type annotations are mandatory, and there is
no garbage collection.

Ownership is decided by position. A value is moved when it is assigned to a name,
written into a field or a container slot, boxed, or returned; ownership goes with
it. Reading a position or passing an argument yields a read-only borrow that
leaves the source untouched. Text is the exception: it is immutable, so several
handles share one block.

The compiler determines the free points at compile time: they fall at the end of
the scope of the block's last owner, in reverse declaration order. The compiler
is written in Go, emits x86-64 machine code directly and produces a standalone
`.exe`.

A compiled program uses only a few facilities from the operating system: standard
output, memory, process exit, and the system libraries behind sockets and HTTP.
No runtime, nothing to install, no C runtime linkage.

## Contents

- [Highlights](#highlights)
- [Requirements](#requirements)
- [Build](#build)
- [A first program](#a-first-program)
- [Command line](#command-line)
- [Tests](#tests)
- [Repository layout](#repository-layout)
- [Contributing](#contributing)
- [License](#license)
- [Acknowledgments](#acknowledgments)

## Highlights

- Passing an argument or reading a position yields a read-only borrow. A value
  moves only when it is assigned to a name, written into a field or a container
  slot, boxed, or returned. Text is never copied: several handles point at one
  block. Frees run in reverse declaration order, fixed at compile time.
- Generics: `class`, `struct`, top-level functions and methods all take type
  parameters (`class Basket<Item>`). Each instantiation is monomorphized into
  its own code and shape; type parameters do not exist at runtime.
- Threads: `thread.start(fn, value)` runs a function on a new thread and returns
  a `Thread<T>`; `wait()` joins it and takes the result back. There are no locks
  and no condition variables: one value in, one value out.
- Checks and machine code are the same in both cases; there are two ways to run:
  `nf file.nf` compiles in memory and runs, `nf build` writes a standalone
  executable.
- A small standard library, fifteen groups: text, containers, files, time, math,
  JSON, regular expressions, networking (TCP and HTTP), processes, threads.
- Packages ship as source (`.nfpack`) and are compiled again by the project that
  uses them.
- A VS Code extension with syntax highlighting, diagnostics, completion, hover
  docs, go-to-definition, find-references, rename, document formatting and F5
  debugging, built on `nf lsp` and `nf dap`.
- `webtest/` - a browser automation test library written in Nef itself, the
  first external library for the language.

## Requirements

- Windows x64. The compiler and its output support this platform only. The
  generated PE imports `kernel32`, `ws2_32` and `winhttp`; there is no platform
  layer yet.
- Go 1.27 or newer to build the compiler; the test environment is
  `go version go1.27.1 windows/amd64`.
- Node.js and npm to build the website and the VS Code extension.

## Build

```text
cd compiler
go build -trimpath -o ../nf.exe ./cmd/nf
```

`nf.exe` is written to the repository root; it is the binary the samples run on.
`./nf.exe version` prints the version and target platform; a build without an
injected version prints `nf dev windows-x64`. To embed a version, append
`-ldflags "-X main.version=vX.Y.Z"` to the command above.

Each release publishes its `nf.exe` and its VS Code extension package on that
version's GitHub Releases page. [版本与兼容](site/about/066_versions.md) explains
what each version digit means and when it changes, and what `1.x` promises; the
site is Chinese-only for now. What changed in each version is recorded in
[CHANGELOG.md](CHANGELOG.md).

A sample can be run directly, or compiled into an executable:

```text
./nf.exe samples/shapes.nf
./nf.exe build samples/stock.nf -o stock.exe
./stock.exe
```

## A first program

```nf
let name:string = "Nef"
let xs:list<int> = [1, 2, 3]
let total:int = 0
for (x:int in xs) {
    total = total + x
}
console.print("hello, " + name + "; sum = " + number.to_string(total))
```

Save it as `hello.nf` and run `./nf.exe hello.nf`. Type annotations are part of
the declaration; `total = total + x` simply reassigns an `int`.

Reading `xs[0]` yields a read-only borrow and leaves the slot's content in place,
so a borrow cannot be assigned to a name, written into a field or another
container slot, or returned. Text differs: several handles share one block, so
`let s:string = xs[0]` is legal. To take an element and own it, use
`xs.remove_at(0)`; a dict has `d.take(key)`, a JSON tree has `tree.take(key)`.

## Command line

| Command | What it does |
| --- | --- |
| `nf file.nf [args...]` | Compile in memory and run; no intermediate files |
| `nf build file.nf [-o out.exe]` | Emit a standalone executable |
| `nf pack facade.nf [-o pkg.nfpack]` | Pack a package's sources into a `.nfpack` for other projects |
| `nf inspect pkg.nfpack` | Read-only audit of a package: metadata, dependency tree, checksum state of every entry. Nothing is unpacked or written to disk |
| `nf check file.nf` | Lex, parse and type-check; diagnostics carry file, line and column |
| `nf tokens file.nf` | Print the token stream (`kind:text`, one per line); the site highlighter is checked against it |
| `nf ir file.nf` | Print the lowered intermediate code, without emitting machine code |
| `nf fmt file.nf [-w]` | Lay out a source file with the editor's format-document rules; print to stdout, or write back with `-w` |
| `nf lsp` | Language server over stdio; same checking rules as `nf check` |
| `nf dap` | Debug adapter for VS Code: breakpoints, stepping, call stack, variables, and stopping on an uncaught throw (`breakOnThrow`) |
| `nf version` | Print the compiler version; exit code is always 0 |

## Tests

```text
cd compiler
go test ./...
```

The suite checks language rules and the lowered code, and it runs the programs.
Every file in `samples/` has an end-to-end test; several compile a real
executable, start it as a child process and compare the output line by line.

Every sentence the compiler prints to a user is recorded in
`compiler/testdata/报错文字.txt`. The tests copy it from the source and compare it
line by line, so rewording a message without regenerating that list fails the
suite.

Every `.go` file under `compiler/` carries the Apache-2.0 header from
`nef-licensing/templates/FILE_HEADER.txt`.

Comments state what the code does, why it does it that way and when that stops
being true. They do not cite section numbers of the language rules, decision
numbers, or
document names that do not exist in the published tree.

The website has its own checks (`npm run verify` in `site/`): every `nf` block
must compile; every block marked as a wrong form must be rejected, with an error
text equal to the compiler's output line; and every claimed output is compared
after the example has actually been run.

## Repository layout

| Path | Contents |
| --- | --- |
| `compiler/` | The Go source of the whole toolchain: one module, no third-party dependencies |
| `samples/` | Ten example programs; each one doubles as an end-to-end test |
| `webtest/` | Browser automation test library and test runner written in Nef |
| `site/` | The documentation website (VitePress) and its seven checks |
| `vscode/` | The VS Code extension |
| `.github/workflows/` | The GitHub Pages workflow that builds and publishes the documentation site |
| `nef-licensing/` | The remaining license texts: CLA, trademark policy, contribution flow, docs license, Apache original, header and exception templates |
| `CHANGELOG.md` | The record of changes in each version |

## Contributing

Read [nef-licensing/CONTRIBUTING.md](nef-licensing/CONTRIBUTING.md) and the
contributor license agreement next to it. Changes in this repository follow two
rules:

- Compiler error text is part of the interface. Tests and documentation record
  the sentences that a run actually produced, never ones written from memory.
- When an automated check fails, do not modify the expectation to make it pass.
  Only a change in the language rules may change an expectation, and the rule
  behind it must go into the language rules on the site first: the change is a
  language change, not a test fix.

## License

- Code (compiler, toolchain, runtime, standard library, extension): Apache
  License 2.0 with the **Nef Output Exception**: machine code generated by `nf`
  is not subject to any copyleft claim. The full text is [LICENSE](LICENSE), the
  exception is [LICENSE-EXCEPTION](LICENSE-EXCEPTION), and third-party
  attributions are in [NOTICE](NOTICE); all three ship with the VS Code extension
  package.
- Documentation and website prose: [CC BY 4.0](site/LICENSE). The
  scripts under `site/tools-site/` and `site/.vitepress/` are code and follow the
  entry above.
- The name "Nef" is governed by the
  [trademark policy](nef-licensing/TRADEMARK_POLICY.md).
- The ten programs under `samples/`, and the code printed in this README or on
  the documentation site, carry no license restriction: use them in your own
  programs under any terms, with no attribution. That statement is the last entry
  of the license summary in [NOTICE](NOTICE).

## Acknowledgments

The compiler, the standard library, the website, the VS Code extension and this
documentation were developed with opencode, deepseek and workbuddy. The language
design, the architecture and every merge decision remained with the author.
