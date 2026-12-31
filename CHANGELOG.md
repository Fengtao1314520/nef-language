# Changelog

All notable changes to the Nef language, compiler, standard library, and toolchain are documented in this file.

中文更新记录：[CHANGELOG.zh-CN.md](CHANGELOG.zh-CN.md). Versioning rules and `1.x` compatibility commitments are documented in [site/about/066_versions.md](site/about/066_versions.md).

## [v1.1.0] - 2026-12-31

Second `1.x` MINOR release. Completes roadmap items `#1`–`#15` and the incremental-compilation part of `#16` (FFI remains out of scope). Existing v1.0.0 programs keep compiling and behaving the same way.

### Added

- **Bounded `Channel<T>`**: `channel.new<T>(cap)`, `clone`, `send(take val)`, `recv` and `close`, backed by a generational, atomically reference-counted handle table with a per-channel `SRWLOCK` and two condition variables. Handles can be cloned across threads; the last release destroys leftover elements by descriptor. Errors `10126`–`10129`; `NEF_LEAK_REPORT=1` reports `channels=`.
- **`nf test` filtering and groups**: `--filter` matches paths and `// @case` names; `--offline` and `--external-only` split cases marked `// @external`; JSON reports add `case` and `group`.
- **Three-point resource-leak checking**: `nf test --leak-check [--leak-rounds N]` compares a baseline and a workload process using `@leak_sample` (T1) and `@leak_report` (T2), adds a `leak` object to JSON reports, and ships an 18-case H0–H5 matrix in `tests/leak/` with `scripts/run-leak-matrix.ps1`.
- **Phase 1–3 roadmap items**: unified CLI and explicit `nf run ... -- ...`, named arguments, guard-clause narrowing, `const string`, `\r` and scientific notation, `interface method`, symmetric container methods, stderr for uncaught errors, `process.exec`, `file.open_lines`, `nf.json` entry and `nf.lock.json`, `OwnershipPlan` and `Writes` borrow pruning, single `take` ownership, tagged data enums and exhaustive `switch`, `nf api`/`api diff`/`explain`/`doc`, runtime routine pruning and `ir.Optimize`, `$"..."` string interpolation and `<T:Interface>` bounds, `@json` field mapping with optional fields, strict enum validation and `json.schema<T>()` / `nf schema`, and `.nf-cache/` incremental compilation with `--no-cache` and `nf clean`.
- **VS Code extension v1.1.0**: TextMate grammar adds `Channel`, `FileReader`, `channel`, `\r`, `@json` annotations and interpolated strings; its grammar check builds the current compiler sources.

### Changed

- `check-site.mjs`, `make-ledger.mjs` and `check-grammar.mjs` build the current compiler when the bundled root `nf.exe` is stale, so documentation checks follow source changes.
- The 4-thread x 50,000 small-allocation benchmark (best 117 ms) showed no lock contention requiring sharded free lists; the global `freeHeads` allocator stays as is.

### Fixed

- `@env_get` releases its temporary wide-character buffer through `@free`.
- `handsBackOne` treats static string literals as uniquely owned, closing a 64-byte-per-round leak from `try`/`catch` returns.
- `@proc_wait` no longer leaves a reclaimed process slot visible to `@proc_close`, fixing negative `activeProcs` counts.
- Fixed channel runtime issues found in E2E: `VirtualAlloc` argument order, RCX first-argument ABI, volatile register preservation across Win32 calls and `nef.destroy`, double destruction on closed-channel send, and null-handle tolerance in `@chan_release`.

## [v1.0.0] - 2026-12-05

First stable release. Language rules, standard library surface, and runtime behavior are frozen for `1.x`.

### Added

- **`json.to_value<T>`**: Typed JSON deserialization into `struct`, `class`, `list`, `dict`, and scalars with strict type checks and no implicit conversions; missing fields or type mismatches throw `10115` with the full JSON path.
- **`process.run`**: Synchronous subprocess execution returning `ProcessResult { exit_code, stdout, stderr }`, with optional working directory and concurrent stdout/stderr draining (`10116`, `10117`).
- **Compression in `bytes`**: Added `bytes.deflate_compress`, `bytes.deflate_decompress`, `bytes.gzip_compress`, and `bytes.gzip_decompress` supporting both raw deflate and zlib formats (`10119` on invalid input).
- **HTTP response headers and streaming**: Added `Response.header(name)` and `Response.header_all(name)`; added single-owner `HttpStream` and `http.stream` for chunked response reading via `read(max_bytes)` (`10120`–`10122`).
- **`nf inspect <pkg.nfpack>`**: Read-only package audit reporting manifest metadata, nested dependency tree, and per-entry SHA-256 verification status without unpacking or writing to disk.
- **PE version resources and icon**: `nf build` emits a `.rsrc` section containing standard `VS_VERSIONINFO` metadata; release `nf.exe` binaries include the Nef icon and file version information.
- **Dual-location ownership diagnostics**: Compile-time moved-value errors report both the original move site and the invalid reuse (with LSP `relatedInformation`); runtime borrow errors (`10097`) report the borrow origin.
- **Fuzzing and heap reporting**: Added five fuzz targets (lexer, parser, checker, JSON, inflate) with `.github/workflows/fuzz.yml`, and extended `NEF_HEAP=1` memory accounting.

### Changed

- **Atomic reference counting for strings**: Heap strings are now reclaimed via atomic reference counting instead of remaining allocated until process exit; oversized blocks (> 512 KiB) are recycled through a dedicated free list.
- **Dynamic runtime tables and buffers**: Borrow, process, and thread tables, wide-character/line buffers, and command-line argument buffers now grow on demand; directory traversal beyond 64 levels and paths reaching 32,767 wide characters report explicit errors (`10051`).
- **Generational handles**: `Process` and `Thread` handles encode a generation counter so stale handles cannot wait on or close reused slots; `Process.wait()` releases its slot immediately.
- **Interprocedural borrow analysis**: Write-summary analysis now covers class methods, interface implementations, named imports, and cross-package calls to catch more aliasing conflicts at compile time.
- **UTF-8 BOM support**: `.nf` source files and `nf.json` manifests accept a leading UTF-8 BOM.
- **Reserved names and generic depth**: Added `ProcessResult` and `HttpStream` to reserved built-in names; capped recursive generic instantiation at 32 levels with a compiler diagnostic instead of panicking.
- **Unified English CLI and LSP labels**: Translated remaining CLI stderr messages and LSP completion detail labels to English.

### Fixed

- Fixed a compiler panic in `http.request` when optional trailing arguments were omitted; omitted `timeout_ms` now defaults to `30000` ms across `http.get`, `http.post`, `http.request`, and `http.stream`.
- Fixed quadratic memory allocation in `string.repeat`, `json.render`, and container `console.print`, and slow byte-by-byte reading in `console.read`.
- Fixed multiple memory and handle safety bugs: `list<string>` headers misclassified as ref-counted strings, uninitialized slice frees on gzip failure, dangling buffers after regex compilation failure, per-thread regex and `procDir` buffer leaks, leaked handles on oversize `file.read`/`file.read_bytes`, unlocked thread directory reads during `thread.wait()`, static runtime messages misclassified as heap blocks, and zlib preset-dictionary rejection (`10119`).
- Fixed DAP call stack trimming above `nef.top.*`, `readMemory` offset and bounds handling, extra VS Code indentation after `]`, and a trailing code fence in standard library hover cards.

## [v0.9.2] - 2026-12-02

### Changed

- **Standardized diagnostic formats**: Unified compile-time errors to `file:line:col: error: msg`, runtime errors to `error (code): msg (at file:line:col)`, and JSON parse errors to `line N, column M: reason`.
- **English diagnostics and comments**: Translated all compiler, runtime, CLI, LSP, and DAP error messages and repository source comments to English.
- **LSP hover cards**: Updated hover output to display `nf` signature blocks, English descriptions, `Throws` contracts, and examples.

## [v0.9.1] - 2026-11-24

### Added

- **Positioned lowering diagnostics**: Lowering errors now include file, line, and column information in both CLI and LSP (`nf-lower`).
- **LSP improvements**: Added `workspace/symbol` support and compiler version reporting in `initialize`.
- **DAP composite inspection**: Variables view can now expand `list`, `dict`, `hashset`, `struct`, `class`, and `Json` values.

### Changed

- `console.print` escapes quotes, backslashes, and control characters when printing strings inside containers and fields.
- `dict` tracks tombstones and compacts/resizes tables on subsequent inserts.
- Package loader detects filesystem case sensitivity at startup and normalizes package cache keys.

### Fixed

- Fixed memory and concurrency safety bugs: uninitialized slot free on invalid base64 length, buffer overrun in wide-to-UTF-8 conversion, negative/out-of-bounds offset in `Socket.recv_into` (`10031`), shared mutable JSON parser state across threads, per-thread `time.elapsed()` frequency initialization, leaked OS handles on `file.*` error paths, and orphaned child processes when the process table is full (`10112`).
- Fixed buffer leaks on regex recompilation, leaked `GetAddrInfoW` results on `net.connect` timeout, HTTP port overflow, `string.repeat` scaling, non-finite floats serialized as JSON `null`, negative years in `time.format_utc`, leaked HTTP JSON request body buffers on error, and a missing path separator in `webtest/run_all.nf`.

## [v0.9.0] - 2026-11-22

### Added

- **`nf fmt <file.nf> [-w]`**: CLI formatter sharing the editor document-formatting rules.
- **Standard library additions**: Added `math.power(float, float)`, `math.power_int(int, int)`, `time.format_utc(seconds, pattern)`, `environment.names()`, `net.listen(port, address)`, `socket.peer_address()`, `socket.send_all(data)`, and `socket.recv_into(buffer, offset)`.

### Changed

- Extended compile-time borrow conflict checks to field paths (e.g., `f(box, box.xs[0])`).
- `path.directory_name` no longer keeps a trailing path separator (breaking change).
- `nf version` now prints the target platform (e.g., `nf v0.9.0 windows-x64`).

## [v0.8.7] - 2026-11-19

### Fixed

- Fixed missing `PopHandler` emissions on multiple early exits (`return`, `break`, `continue`) inside a `try` block, which could corrupt the exception handler chain and crash on method return.
- Fixed re-throwing inside `catch` prematurely clearing enclosing-scope variables before `finally` ran.
- Fixed memory leaks of temporary operands created in string concatenation expressions.

## [v0.8.6] - 2026-11-17

### Fixed

- Fixed `struct` block allocation and copy size calculation ignoring alignment padding after narrow fields (`boolean`, `byte`, `unicode`), which caused heap corruption or crashes during `json.from_value`, `console.print`, and struct copies.

## [v0.8.5] - 2026-11-16

### Added

- `list.remove`, `dict.remove`, and `hashset.remove` now return `boolean` indicating whether an element was removed.
- `list.sort_by(by)`: Stable in-place sorting with a `fn(T, T):int` comparator.
- `Json` values supported inside `list`, `dict`, `hashset`, and `class` fields.
- Type narrowing inside `if (o is C)` branches (including the right-hand side of `&&`).
- Compile-time rejection of aliasing calls such as `f(a, a[0])` when the callee mutates `a`.

### Changed

- Unified parameter order for `http.request`, `http.get`, and `http.post` (URL, body, headers, timeout) with defaults (`headers = []`, `timeout_ms = 30000`).
- Canonicalized the byte-buffer type name to `Bytes` (lowercase `bytes` remains accepted).

### Fixed

- `console.read()` now returns `null` on EOF instead of `""`, distinguishing EOF from empty lines.
- Fixed stack overflow (`@die_stack`) occasionally returning a non-`1` exit code.
- Fixed backend lowering lookup for `json.to_int` and `json.to_float`.

## [v0.8.3] - 2026-11-14

### Added

- `Json` construction and mutation API: `json.new_object()`, `json.new_array()`, `json.from_value(value)`, `tree.to_json()`, `set`, `add`, `insert_at`, `remove`, `remove_at`, `clear`, and index assignment (`tree[k] = v`, `tree[i] = v`).
- Error code `10114` for mismatched JSON container kind (object vs. array).
- `http.post` and `http.request` accept `Json` directly as the request body.

### Changed

- Moved `json.*` read operations onto `Json` methods and indexing (`tree[key]`, `tree[index]`, `tree.contains`, `length(tree)`, `tree.take_at`, `tree.kind`, `tree.keys`, `tree.take`, `tree.to_*`); missing keys and out-of-bounds indices return `null`.

### Fixed

- Fixed a per-call memory leak when rendering JSON objects.

## [v0.8.2] - 2026-11-13

### Added

- Per-thread runtime borrow table and release guards: freeing a borrowed block throws `10097`; exceeding concurrent borrow capacity throws `10098`.

### Changed

- Simplified ownership model: all user function and method parameters are read-only borrows by default, and `string` values are immutable shared handles.

### Removed

- Removed the `ref` parameter keyword.

### Fixed

- Compile-time rejection of top-level `let` variables referenced before their declaration.

## [v0.8.0] - 2026-11-12

### Added

- Built-in RFC 1951 deflate decompression for `Content-Encoding: deflate` HTTP responses (supporting both zlib-wrapped and raw deflate; throws `10113` on invalid payload).
- Optional `headers` parameter on `http.get` and `http.post`.
- Line breaks allowed before `=` right-hand values, `new C(` arguments, and named `struct`/container `{` literals.

### Changed

- `max_body_bytes` is enforced on decompressed HTTP response sizes as well as compressed sizes.

### Fixed

- Added `contributes.breakpoints` for `.nf` files in the VS Code extension so breakpoints can be set in the editor.

## [v0.7.0] - 2026-11-11

### Added

- Low-level `http.request` supporting `GET`, `POST`, `PUT`, `DELETE`, `PATCH`, `HEAD`, and `OPTIONS`, custom request headers, `max_body_bytes` limits (`10106`, `10107`), per-request `ignore_cert_error`, and automatic gzip decompression.
- Error codes `10108` (unknown HTTP method) and `10109` (invalid request header); default parameter values shown in stdlib signatures and hover docs.

### Changed

- HTTP requests containing `Authorization`, `Cookie`, or `Proxy-Authorization` headers no longer follow 30x redirects automatically.

### Fixed

- Fixed a crash when parsing HTTP URLs with an explicit port and no path (e.g., `http://127.0.0.1:8080`).
- Fixed memory leaks of temporary values created directly in read-only borrow argument or receiver positions.

## [v0.6.0] - 2026-11-09

### Added

- **Monomorphized generics**: Type parameters on `class`, `struct`, top-level functions, and methods (`class Basket<Item>`, `method twice<T>(v:T):T`), with type argument inference and cross-package instantiation.
- **Value-passing threads**: `thread.start(fn, value)` returning `Thread<T>` and `t.wait()` (`10094`–`10096`), with per-thread runtime state and isolated thread stack-overflow handling.
- **Editor and debugging**: LSP find-references (`Shift+F12`), rename (`F2`), document formatting (`Shift+Alt+F`), generic-aware completion/hover/signature help, and DAP inspection of generic instance fields.

### Fixed

- Fixed oversized allocations (> 512 KiB) corrupting the exception handler head on free; allocations exceeding the 4 GiB block-header limit now throw `10091`.
- Fixed diagnostics when passing an uninstantiated generic function as a `fn` value.

## [v0.5.5] - 2026-11-05

### Added

- Container reads (`xs[0]`, `d[k]`, `xs.first()`, etc.) return read-only borrows without moving elements out; added `json.take` and `json.take_item`.
- `try` / `finally` blocks.
- Stack traces on uncaught throws and optional fourth `catch (code, msg, at, trace)` binding.
- Per-file SHA-256 checksum verification in `.nfpack` archives.
- LSP document symbols, folding ranges, semantic tokens, and signature help; DAP `breakOnThrow` option and `examples/launch.json`.

### Changed

- VS Code extension no longer bundles `nf.exe`; locates `nf` via the `nf.path` setting or `PATH`.
- Standardized terminology for `export`, `import`, boxing, and unboxing.

### Fixed

- Fixed reading `enum` fields on `struct` and `class` values.
- Reduced runtime overhead of source-position tracking on throwable operations.
- Fixed DAP caller frame line mapping and non-zero exit codes in `samples/linecount.nf` and `samples/rpn.nf`.

## [v0.5.0] - 2026-10-30

### Added

- First-class function values (`fn(T):R`) for non-capturing top-level functions.
- Source file/line/column locations on throws (`catch (code, msg, at)`).
- Multi-line container, `struct`, `new`, and argument lists.
- LSP go-to-definition (`F12`).

### Changed

- `nf build -o` automatically appends `.exe` when omitted.

### Fixed

- Fixed an ownership bug when inserting a local string key via `dict[k] = v`.

## [v0.4.1] - 2026-10-28

### Changed

- Split licensing into Apache-2.0 (`LICENSE`) and `LICENSE-EXCEPTION`, added Apache-2.0 headers across `compiler/`, and published third-party license notices for the documentation site.
- Standardized repository code comments and removed references to local-only documents.

## [v0.4.0] - 2026-10-27

### Added

- Read-only borrow parameter annotation `ref` (superseded by default parameter borrowing in `v0.8.2`).

## [v0.3.1] - 2026-10-26

### Added

- Compile-time type checking for `for` loop variable annotations.
- `process` module and `Process` handle, plus `text.escape_json`, `bytes.to_base64`, `bytes.from_base64`, and `bytes.join`.
- Access to package `export const` values and top-level `const` default parameter values.

### Fixed

- Fixed cleanup metadata corruption on function calls with 5 or more arguments.

## [v0.2.0] - 2026-10-11

### Added

- Binary file I/O (`file.read_bytes`, `file.write_bytes`) and 13 standard library operations (sorting, search, dict keys/values, string trimming, square root, sleep, directory operations).

### Changed

- Renamed abbreviated standard library members to full names (`math.absolute_value`, `math.ceiling`, `math.minimum`, `math.maximum`, `math.power`, `environment.current_directory`).

## [v0.1.0] - 2026-10-10

### Added

- Initial versioned compiler (`nf.exe`, single Go module with zero third-party dependencies) emitting standalone x86-64 Windows PE executables.
- Static type checker, single-owner memory management without GC, `try`/`catch`, containers, `struct`, `class`, `interface`, `enum`, standard library, CLI subcommands, and `samples/` end-to-end programs.
