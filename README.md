# Nef

A statically typed, compiled programming language for Windows x64 with compile-time ownership, no garbage collector, and direct native code generation.

[![License](https://img.shields.io/badge/license-Apache--2.0%20with%20Nef%20Output%20Exception-green)](LICENSE)
[![Docs](https://img.shields.io/badge/docs-CC%20BY%204.0-yellow)](nef-licensing/LICENSE-DOCS.md)
[![Platform](https://img.shields.io/badge/platform-Windows%20x64-lightgrey)](#requirements)

[Documentation](https://fengtao1314520.github.io/nef-language/) · [Changelog](CHANGELOG.md) · [中文文档](README.zh-CN.md)

## Example

```nf
method sum(xs:list<int>):int {
    let total:int = 0
    for (x:int in xs) {
        total = total + x
    }
    return total
}

let name:string = "Nef"
let nums:list<int> = [1, 2, 3, 4]
console.print("hello, " + name + "; sum = " + number.to_string(sum(nums)))
```

Save as `hello.nf` and run:

```powershell
.\nf.exe hello.nf
# hello, Nef; sum = 10
```

Passing `nums` to `sum` creates a read-only borrow, leaving `nums` valid at the call site. Reading a container slot such as `nums[0]` also yields a read-only borrow and cannot be moved into a variable, field, or return value; to transfer ownership out of a container, use `list.remove_at(index)`, `dict.take(key)`, or `json.take(key)`. Strings are immutable and shared across handles.

## Features

- **Compile-time ownership, no GC**: Ownership is determined by position. Assigning to a name, writing into a field or container slot, boxing, or returning transfers ownership; reading a position or passing an argument yields a read-only borrow. The compiler inserts frees at the end of the last owner's scope in reverse declaration order.
- **Direct x86-64 code generation**: The compiler is written in Go with zero third-party dependencies and emits standalone Windows PE executables directly. Compiled programs call only OS libraries (`kernel32`, `ws2_32`, `winhttp`), with no separate runtime to install and no C runtime linkage.
- **One pipeline, two execution modes**: `nf file.nf` compiles in memory and runs without intermediate files; `nf build file.nf` writes a standalone `.exe`. Both run the same type-checker and emit the same machine code.
- **Monomorphized generics with single-interface bounds**: `class`, `struct`, `enum`, top-level functions, and methods accept type parameters (`class Bucket<Item>`, `method show<T:Printable>(item:T)`). Constrained bodies are checked early at declaration time with full LSP completion; each concrete instantiation generates its own layout and machine code.
- **Value-passing threads**: `thread.start(fn, value)` runs a function on a new thread and returns `Thread<T>`; `wait()` joins the thread and returns the result. There are no locks or condition variables: one value moves in, one value moves out.
- **Standard library and toolchain**: Ships with a 15-group standard library (text, containers, files, time, math, JSON, regular expressions, TCP/HTTP, processes, threads), source-distributed packages (`.nfpack`), formatter (`nf fmt`), language server (`nf lsp`), debug adapter (`nf dap`), and a VS Code extension.

## Quick Start

### 1. Get `nf.exe`

- **Prebuilt binaries**: Download `nf.exe` and the VS Code extension (`.vsix`) from the GitHub Releases page.
- **Build from source** (requires Windows x64 and Go 1.27+):

```powershell
cd compiler
go build -trimpath -o ..\nf.exe .\cmd\nf
```

`.\nf.exe version` prints the version and target platform (`nf dev windows-x64` for local builds). To embed a release version, append `-ldflags "-X main.version=vX.Y.Z"`.

### 2. Run or build a program

```powershell
.\nf.exe samples\shapes.nf
.\nf.exe build samples\stock.nf -o stock.exe
.\stock.exe
```

## CLI Reference

| Command | Description |
| --- | --- |
| `nf file.nf [args...]` | Compile in memory and run without intermediate files |
| `nf build file.nf [-o out.exe]` | Emit a standalone Windows x64 executable |
| `nf pack facade.nf [-o pkg.nfpack]` | Pack package sources into a `.nfpack` archive |
| `nf inspect pkg.nfpack` | Read-only audit of package metadata, dependency tree, and entry checksums |
| `nf check file.nf [--format json] [--lint]` | Run lexer, parser, and static checker; diagnostics include file, line, and column |
| `nf test [path...] [--filter pat] [--format json]` | Discover and run `.nf` test files in memory |
| `nf api [--format json] <file.nf\|dir>` / `nf api diff <old> <new>` | Export public API signatures (including `take`, tagged enums, bounds) or diff breaking changes |
| `nf explain [--symbol name] [--line n] <file.nf\|dir>` | Explain object creation, `take` handoffs, borrow pruning, and invalidation reasons |
| `nf doc [--format json] <file.md\|dir>...` | Statically check fenced `nf`/`nf-bad` code examples in Markdown documentation |
| `nf lock [dir] [--check]` | Generate or verify `nf.lock.json` dependency SHA-256 hashes |
| `nf tokens file.nf` | Print the token stream (`kind:text`, one per line) |
| `nf ir file.nf` | Print the lowered intermediate code without emitting machine code |
| `nf fmt file.nf [-w]` | Format a source file to stdout, or write back in place with `-w` |
| `nf lsp` | Language server over stdio (same checking rules as `nf check`) |
| `nf dap` | Debug adapter for VS Code (breakpoints, stepping, call stack, variables, `breakOnThrow`) |
| `nf version` | Print compiler version and platform; always exits with code 0 |

## Requirements

- **Platform**: Windows x64 only. Generated executables import `kernel32`, `ws2_32`, and `winhttp`; there is no cross-platform layer yet.
- **Compiler build**: Go 1.27 or newer (tested on `go1.27.1 windows/amd64`).
- **Docs site and VS Code extension**: Node.js and npm.

## Repository Layout

| Path | Contents |
| --- | --- |
| `compiler/` | Go source of the toolchain (single module, zero third-party dependencies) |
| `samples/` | Ten example programs, each covered by an end-to-end test |
| `webtest/` | Browser automation test library and runner written in Nef |
| `site/` | Documentation website (VitePress) and automated verification scripts |
| `vscode/` | VS Code extension (highlighting, diagnostics, completion, hover, go-to-definition, references, rename, formatting, F5 debugging) |
| `.github/workflows/` | GitHub Actions workflows for deploying the documentation site and running fuzz tests |
| `nef-licensing/` | CLA, trademark policy, contribution guide, docs license, and file header templates |
| `CHANGELOG.md` / `CHANGELOG.zh-CN.md` | Release history and per-version changes (English / Chinese) |

## Testing

Run the compiler and end-to-end test suite:

```powershell
cd compiler
go test ./...
```

The suite checks language rules, lowered IR, compiler error messages, and end-to-end execution of every program in `samples/`.

Run the documentation site verification suite:

```powershell
cd site
npm run verify
```

This compiles every `nf` snippet on the site, checks that intentional error examples fail with the exact compiler output, and compares runtime outputs against actual execution.

## Documentation & Contributing

- **Documentation**: Online site at [Nef](https://fengtao1314520.github.io/nef-language/) (sources in [site/](site/), currently Chinese-only). Versioning rules and `1.x` compatibility commitments are documented in [site/about/066_versions.md](site/about/066_versions.md). Changes per release are listed in [CHANGELOG.md](CHANGELOG.md).
- **Contributing**: Read [nef-licensing/CONTRIBUTING.md](nef-licensing/CONTRIBUTING.md) and the [Contributor License Agreement](nef-licensing/CONTRIBUTOR_LICENSE_AGREEMENT.md) before opening a pull request.
  - Compiler error messages are part of the interface: tests and docs record exact compiler output rather than paraphrased text.
  - When a check fails, do not edit test expectations just to make it pass. Only an intentional language change may alter expectations, and the rule must be updated in the site documentation first.

## License

- **Code** (compiler, toolchain, runtime, standard library, VS Code extension): Apache License 2.0 with the **Nef Output Exception** — machine code generated by `nf` is not subject to copyleft claims. See [LICENSE](LICENSE), [LICENSE-EXCEPTION](LICENSE-EXCEPTION), and [NOTICE](NOTICE).
- **Documentation and website prose**: [CC BY 4.0](nef-licensing/LICENSE-DOCS.md). Scripts under `site/tools-site/` and `site/.vitepress/` follow the code license above.
- **Trademark**: The name "Nef" is governed by [nef-licensing/TRADEMARK_POLICY.md](nef-licensing/TRADEMARK_POLICY.md).
- **Samples and documentation snippets**: Programs under `samples/`, as well as code snippets in this README and on the documentation site, carry no license restriction and require no attribution (see [NOTICE](NOTICE)).

## Acknowledgments

The compiler, standard library, documentation site, VS Code extension, and this README were developed with opencode, deepseek, and workbuddy. Language design, architecture, and all merge decisions remained with the author.
