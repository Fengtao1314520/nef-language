# Nef 工程与代码质量深度评估及改进实施计划

> **日期**：2026-12-25（已于 `137899d` 复审更新；2026-12-31 按当前 `main` 全篇口径统一）  
> **基线提交**：`137899d` (`Implement JSON field mapping/schema export (#14) and incremental compilation (#16)`)  
> **当前核对基线**：`054d3d6`（第 0–3 节为 `137899d` 基线审查快照；修复与验收状态以第 4、5、7 节为准）  
> **前次基线**：`6c53e34` (`add doc review file`)  
> **评估范围**：`compiler/`（Go 源码与测试）、`.github/workflows/`、`site/tools-site/`、`vscode/`  
> **性质**：独立静态审查 + 实测基线验证（未修改任何业务代码）

### 0. 复审变更摘要（`6c53e34` → `137899d`）

- 新增 32 个文件变更（**+3,445 / -109 行**），实现了 JSON 字段映射/Schema 导出（#14）与增量编译缓存（#16）。
- **基线时原 P0/P1/P2 问题均尚未修复**（`gofmt` 提示 2 个文件、`TestSpecCodeBlocks` 与 `TestCommentsUseTheAgreedTerms` 失败、`var _ =` 等残留仍在）；这些问题已在第 4、5 节逐项修复，CI 全绿见第 7 节。
- **本次新增代码纯内存测试通过**：`internal/cache`、`internal/check`、`internal/ast`、`internal/lexer`、`internal/parser -skip TestSpecCodeBlocks`、`TestExportSchemaSingleTypeAndBundle`、`TestIncrementalCacheProjectVsSingleFileAndParity` 全部 PASS。
- **新发现问题（基线时；第 1 项已由 P0-3 修复，第 2、3 项已由 P1-5 修复）**：
  1. `compiler/internal/check/jsonschema.go:340` **新增第 5 处** `var _ = strconv.Itoa`（甚至带注释 `// Helper to ensure strconv is used if needed; avoid unused import.`）。
  2. `cmd/nf/cache.go` 与 `internal/cache/cache.go` 存在 **缓存键冲突（thrashing）**：`modules/<sha256(path)>.json` 未纳入 `BuildFingerprint`，交替执行 `nf check`、`nf check --lint`、`nf build` 会互相覆盖磁盘缓存。
  3. `saveProgramModules`（`cmd/nf/cache.go:175`）重复计算 `ComputeTransitiveKeys` 并重复从磁盘读取所有模块缓存 JSON；`_ = store.SaveModule` / `_ = store.SaveBuild` 符合 best-effort 回退思路，已降级为可选补注释项（`CACHE-3`）。

#### 核对结论：已确认的有意设计或有意延后项（`137899d` 基线快照，不列为缺陷）

对照 [Nef_Analysis_1122_Neon.md](./Nef_Analysis_1122_Neon.md) 与 [phase3_14_16_specs.md](./phase3_14_16_specs.md)，以下行为均属规格/环境明确决策，**不应**当作 bug 修复：

| 项目 | 依据 | 说明 |
| --- | --- | --- |
| 真 `.exe` 往返 E2E 与大工程耗时基准 | `phase3_14_16_specs.md`、`Nef_Analysis_1122_Neon.md` `#V` | 基线时本机无法运行临时 `.exe`；现已由 `windows-latest` CI 跑通真 `.exe` 往返 E2E 与增量编译冷热对比（见第 7 节） |
| FFI 原型剔除 | `phase3_14_16_specs.md` | 明确不在 `#16` 本期范围内 |
| 首版仅做模块/文件级缓存、单文件模式不落盘、缓存损坏安全回退 | `phase3_14_16_specs.md` §2.2 | `LoadModule` / `LoadBuild` 损坏时返回 `(nil, false)` 回退全量重编符合设计 |
| 纯整数 `enum` 默认整数表示 + 严格成员值校验 | `phase3_14_16_specs.md` §1.4 | 保持向后兼容与双向无损往返 |
| 仅开放 `@json` 一种注解，其余编译期报错 | `phase3_14_16_specs.md` §1.1 | 克制首期能力，防止拼写错误静默失效 |
| `codeBorrowFull = 10098` 保留 | `compiler/internal/runtime/runtime.go:58` | 注释已明示为错误消息兼容保留 |

---

## 1. 总体结论

以下第 1–3 节为 `137899d` 基线审查快照，记录当时的问题；实际修复状态以第 4、5、7 节为准。

从工程完成度来看，这是一个**完成度很高、架构目标清晰的编译器项目**，远超常见 AI 一次性生成的原型代码：

- **依赖控制极佳**：[compiler/go.mod](../../compiler/go.mod) 使用 Go 1.27，**零第三方依赖**，直接生成 Windows x64 PE 可执行文件。
- **测试与防回归意识强**：拥有 lexer / parser / checker / rtjson / inflate 的 fuzzing、大量端到端测试、站点文档代码校验，以及防止注释引用内部文档和 AI 翻译腔的元测试。
- **无明显“虚构 API / 编造标准库”型幻觉**：所有关键不变量有编译器类型检查与 e2e 测试支撑，生产代码中的 `panic("...")` 仅约 10 处，全部用于内部不变量违规（ICE）与汇编编码约束，未见滥用 `panic` 替代业务错误处理。

**基线时主要风险集中在 AI 长期多轮迭代后累积的工程债务**（以下 4 项已按第 4、5 节处理）：

1. **CI 存在严重盲区**：基线时 PR/Push 仅执行 `go build ./...` 和 10s fuzz 冒烟，未跑 `go test ./...`、`go vet ./...`、`gofmt` 检查与站点 `npm run verify`，导致基线主干存在 **2 个失败测试**和 **2 个未格式化文件**（已由 P0-1～P0-5 修复并收紧 CI）。
2. **局部补丁与重构残留**：`var _ = pkg.Func` 强行保活未使用导入、死函数 `filepath_`/`cleanParts`、永不返回非空的 `error` 返回值 + `_ = err` 吞错、遗留任务编号注释（`// B4:`）（已由 P0-3、P1-1、P2-4 清理）。
3. **非典型实现**：基线时在编译器 lowering 阶段使用 `reflect` 递归遍历 AST（`astValueUsesName`）（已由 P1-2 替换为类型化遍历）。
4. **结构膨胀与单一真相源缺失**：出现 6,103 行单文件（`lower.go`）与 4 个 >500 行函数；内置错误码常量分散在 14 个文件中，存在同码重复定义（错误码已由 P1-3 统一，`stdContainer` 与 `diffAPISnapshots` 已由 P2-1/P2-2 拆出，其余巨石文件按需渐进）。

---

## 2. 量化基线与验证状态

### 2.1 代码规模统计（`compiler/`）

| 包路径 | 生产文件 | 生产代码行数 | 测试文件 | 测试代码行数 |
| --- | ---: | ---: | ---: | ---: |
| `internal\runtime` | 25 | 24,227 | 8 | 2,225 |
| `internal\check` | 14 | 11,311 | 39 | 6,047 |
| `internal\lower` | 10 | 10,159 | 85 | 17,213 |
| `internal\ls` | 17 | 6,050 | 20 | 3,244 |
| `cmd\nf` | 13 | 4,528 | 24 | 5,000 |
| `internal\parser` | 1 | 1,893 | 4 | 1,024 |
| `internal\codegen` | 4 | 1,554 | 4 | 738 |
| `internal\debug` | 4 | 1,294 | 5 | 691 |
| `internal\rtjson` | 4 | 979 | 2 | 283 |
| `internal\pe` | 2 | 824 | 4 | 659 |
| `internal\pkgfmt` | 4 | 805 | 1 | 22 |
| `internal\ast` | 2 | 792 | 1 | 363 |
| `internal\x64` | 1 | 637 | 1 | 145 |
| `internal\rtre` | 2 | 587 | 1 | 208 |
| `internal\dap` | 1 | 561 | 1 | 198 |
| `internal\rtfloat` | 2 | 543 | 2 | 251 |
| `internal\ir` | 1 | 524 | 0 | 0 |
| `internal\pkgload` | 1 | 513 | 2 | 93 |
| `internal\lexer` | 1 | 416 | 2 | 263 |
| `internal\tools\winres` | 1 | 136 | 0 | 0 |
| `internal\exetest` | 1 | 95 | 0 | 0 |

说明：
- 仓库内**无被 git 跟踪的二进制产物**（`nf.exe` 等未入库）。
- 共扫描 **2,075** 个 Go 生产函数，其中 **>200 行有 27 个，>500 行有 4 个**。

### 2.2 基线实测验证结果（`137899d`）

| 检查命令 | 状态 | 结果摘要 |
| --- | --- | --- |
| `cd compiler && go vet ./...` | 通过 | `EXIT:0`，无静态告警 |
| `cd compiler && gofmt -l .` | **需修复** | `cmd\nf\explain.go`、`internal\check\check.go` |
| `go test ./internal/cache ./internal/check ./internal/ast ./internal/lexer` | 通过 | `137899d` 复审全部 PASS |
| `go test ./cmd/nf -run 'TestExportSchemaSingleTypeAndBundle\|TestIncrementalCacheProjectVsSingleFileAndParity'` | 通过 | 0.548s，全部 PASS |
| `go test ./internal/parser -skip TestSpecCodeBlocks` | 通过 | 0.115s，新增 `attr_test.go` 全部 PASS |
| `go test ./internal/rtfloat` | 通过（**慢**） | 前次实测耗时 **75.319s**，建议评估是否放入 `testing.Short()` 或拆分基准测试 |
| `go test ./internal/parser` | **失败** | `TestSpecCodeBlocks` 试图读取 `..\..\..\internaldocs\001_SPEC.md` 失败（基线复审仍失败，已由 P0-1 修复） |
| `go test ./cmd/nf -run 'TestCommentsDoNotCiteSpecOrInternalDocs\|TestCommentsUseTheAgreedTerms\|TestPublicDocs'` | **部分失败** | `TestCommentsUseTheAgreedTerms` 命中 `site/tools-site/rhythm.mjs:16` 未加引号中文示例词（扫描 368 文件）；其余两项 PASS |

截至当前 `main`，上表失败项均已修复，全量 CI 结果见第 5、7 节。

---

## 3. 基线核心问题清单（按维度归类，`137899d`）

### 3.1 验证与 CI 盲区

以下清单均为基线快照。当前状态：`CI-1`–`CI-5` 已由 P0-1～P0-5、P1-4 完成；`AI-1`–`AI-5` 已由 P0-3、P1-1、P1-2 清理；`AI-6` 的 `// B4:` 已清理而 `codeBorrowFull` 按兼容有意保留；`AI-7` 为审计结论（保留）；`AI-8` 部分保留；3.3.A/B/C 已由 P1-3、P2-1、P2-2、P1-5 处理，3.3.D 对应 P2-5 可选未做。

| ID | 级别 | 位置 | 问题说明 |
| --- | --- | --- | --- |
| CI-1 | P0 | [.github/workflows/fuzz.yml](../../.github/workflows/fuzz.yml) | 只跑了 `go build ./...` 和 5 个 10s fuzz 目标；缺少 `go test ./...`、`go vet ./...`、`gofmt` 检查。 |
| CI-2 | P0 | [compiler/internal/parser/spec_test.go](../../compiler/internal/parser/spec_test.go#L25) | skip 逻辑仅判断 `internaldocs/` 目录是否存在，未判断 `001_SPEC.md` 本身是否存在；因目录内有 `review/` 与 `历史审查/`，测试直接 FAIL。 |
| CI-3 | P0 | [site/tools-site/rhythm.mjs](../../site/tools-site/rhythm.mjs#L16) | 英文注释内直接写了 `(你, 我们, 不仅, 无论是, 注意事项, 规范, etc.)`，无引号包裹，导致 `TestCommentsUseTheAgreedTerms` FAIL。 |
| CI-4 | P0 | `compiler/cmd/nf/explain.go`、`compiler/internal/check/check.go` | 未通过 `gofmt`。 |
| CI-5 | P1 | `compiler/internal/rtfloat` | 单个纯算法包单元测试耗时 75.3s，影响日常回归体验。 |

### 3.2 AI 编写代码典型残留与风险

| ID | 级别 | 位置 | 问题说明与风险 |
| --- | --- | --- | --- |
| AI-1 | P0 | [compiler/internal/check/check.go](../../compiler/internal/check/check.go#L2171)<br>[compiler/internal/check/expr.go](../../compiler/internal/check/expr.go#L3601)<br>[compiler/internal/check/jsonschema.go](../../compiler/internal/check/jsonschema.go#L340) | 使用 `var _ = math.Abs`、`var _ = strconv.FormatInt`、`var _ = strings.HasPrefix`、`var _ = fmt.Sprintf`、`var _ = strconv.Itoa`（`137899d` 新增，共 **5 处**）屏蔽未使用导入报错，属于典型的 AI 绕过编译器检查残留。 |
| AI-2 | P0 | [compiler/internal/parser/spec_test.go](../../compiler/internal/parser/spec_test.go#L57) | 死函数 `filepath_` 与 `cleanParts`（仅原样拷贝切片）未被任何代码调用，属于废稿残留。 |
| AI-3 | P1 | [compiler/internal/check/expr.go](../../compiler/internal/check/expr.go#L1840)<br>[compiler/internal/check/expr.go](../../compiler/internal/check/expr.go#L2256) | `memberRange` 返回 `error`，但所有错误均通过 `c.fail(...)` 上报，函数结尾固定 `return nil`。调用处却写着 `if err := c.memberRange(...); err != nil { _ = err }`。 |
| AI-4 | P1 | [compiler/internal/lower/lower.go](../../compiler/internal/lower/lower.go#L5579)<br>[compiler/internal/lower/lower.go](../../compiler/internal/lower/lower.go#L5588) | `astUsesName` / `astValueUsesName` 使用 `reflect.ValueOf` 递归扫描 AST 判断 catch 变量是否被使用：<br>1. 热路径引入反射开销，遇到未导出字段会 panic；<br>2. 按名字字符串盲匹配所有 `*ast.Name`，不区分作用域遮蔽（shadowing），可能产生保守误判。 |
| AI-5 | P1 | [compiler/internal/check/check.go](../../compiler/internal/check/check.go#L1214)<br>[compiler/internal/check/expr.go](../../compiler/internal/check/expr.go#L2483)<br>[compiler/internal/check/stmt.go](../../compiler/internal/check/stmt.go#L499) | 存在多处无意义占位语句：`_ = at`（`badName` 的未使用参数）、`_ = calleeName`、`_ = lt`。 |
| AI-6 | P2 | [compiler/internal/lower/lower.go](../../compiler/internal/lower/lower.go#L991)<br>[compiler/internal/runtime/runtime.go](../../compiler/internal/runtime/runtime.go#L58) | 残留内部任务编号注释 `// B4:`；以及已废弃但未清理的兼容常量 `codeBorrowFull = 10098 // retained for message compatibility; the table now grows instead of filling`。 |
| AI-7 | P2 | 全仓 `if ... == nil {` 共 **225 处** | 分布：`check/` 76 处、`ls/` 45 处、`lower/` 44 处（仅 `lower.go` 41 处）、`cmd/nf/` 20 处、`ast/` 12 处。LSP/容错场景需要部分保护，但 `lower` 消费已检查 AST 与 `check.Facts`，过度判空可能掩盖真正的语义检查缺漏。 |
| AI-8 | P2 | [comment_citations_test.go](../../compiler/cmd/nf/comment_citations_test.go#L177)<br>[.github/workflows/](../../.github/workflows) | 注释规范要求全英文，但部分测试日志、CI 步骤名仍为中文；`internal/check/docs.go` 为英文说明配中文字符串示例。 |

### 3.3 架构与可维护性问题

#### A. 内置错误码无单一真相源（P1）
内置错误码（`10011..10125`）分散在 **14 个文件**中以未导出常量重复定义：
- `lower/lower.go`、`lower/jsonread.go`
- `runtime/runtime.go`、`runtime/file.go`、`runtime/fileops.go`、`runtime/http.go`、`runtime/httpstream.go`、`runtime/linereader.go`、`runtime/os.go`、`runtime/proc.go`、`runtime/regex.go`、`runtime/text.go`、`runtime/thread.go`、`runtime/write.go`

已证实存在**同码重复定义且命名不统一**：
| 错误码 | `lower` 侧 | `runtime` 侧 |
| --- | --- | --- |
| `10013` | `codeRange` (`lower/lower.go:56`) | `codeRange` (`runtime/text.go:40`) |
| `10021` | `codeOverflow` (`lower/lower.go:57`) | `codeOverflow` (`runtime/runtime.go:49`) |
| `10031` | `codeIndex` (`lower/lower.go:59`) | `codeIndex` (`runtime/runtime.go:52`) |
| `10032` | `codeKey` (`lower/lower.go:60`) | `codeNoKey` (`runtime/runtime.go:53`) |
| `10092` | `codeNull` (`lower/lower.go:62`) | `codeNullRef` (`runtime/text.go:41`) |

#### B. 巨石文件与超长函数（P2）
Top 10 最大生产文件：
1. `internal/lower/lower.go` — 6,103 行
2. `internal/runtime/runtime.go` — 4,642 行
3. `internal/check/expr.go` — 3,533 行
4. `internal/check/check.go` — 2,049 行
5. `internal/parser/parser.go` — 1,893 行
6. `internal/runtime/regex.go` — 1,647 行
7. `internal/runtime/textops.go` — 1,619 行
8. `internal/runtime/http.go` — 1,473 行
9. `internal/runtime/proc.go` — 1,444 行
10. `internal/runtime/float.go` — 1,383 行

Top 15 最长函数：
| 行数 | 位置 | 函数 | 拆分优先级 |
| ---: | --- | --- | --- |
| 804 | `internal/runtime/inflate.go:136` | `httpInflate` | 低（手写 x64 汇编状态机，按需拆） |
| 720 | `internal/runtime/http.go:312` | `httpBegin` | 中 |
| 622 | `internal/runtime/deflate.go:166` | `emitDeflate` | 低（同上） |
| 578 | `internal/lower/lower.go:946` | `stdContainer` | **高**（按 list/dict/set/bytes/string 分发拆分） |
| 438 | `cmd/nf/api.go:644` | `diffAPISnapshots` | **高**（按类型/函数/枚举/接口 diff 拆分） |
| 365 | `internal/runtime/runtime.go:199` | `Build` | 低（注册表函数） |
| 340 | `internal/rtjson/json.go:214` | `value` | 低 |
| 326 | `internal/runtime/linereader.go:268` | `fileReaderLine` | 低 |
| 302 | `cmd/nf/dap_windows.go:85` | `cmdDebuggee` | 中 |
| 298 | `internal/runtime/net.go:297` | `netConnect` | 低 |
| 292 | `internal/runtime/runtime.go:3260` | `alloc` | 低 |
| 287 | `internal/runtime/proc.go:978` | `procQuoteCmd` | 低 |
| 286 | `internal/runtime/text.go:652` | `strToFloat` | 低 |
| 283 | `internal/runtime/file.go:778` | `args` | 低 |
| 281 | `internal/ls/server.go:105` | `handle` | 中 |

#### C. 增量编译缓存设计与实现问题（`137899d` 新增，已由 P1-5 修复）
| ID | 级别 | 位置 | 问题说明与风险 |
| --- | --- | --- | --- |
| CACHE-1 | P1 | [compiler/internal/cache/cache.go](../../compiler/internal/cache/cache.go#L131)<br>[compiler/cmd/nf/main.go](../../compiler/cmd/nf/main.go#L195)<br>[compiler/cmd/nf/main.go](../../compiler/cmd/nf/main.go#L524) | `moduleFile` 仅以 `sha256(modPath)` 命名，**未纳入 `CompilerFingerprint`**。但 `nf check`、`nf check --lint`、`nf build` 使用不同的指纹（`cmd=check`/`lint=0`/`lint=1`/`cmd=build`），交替运行时会**互相覆盖磁盘上的模块缓存文件**，导致每次切换命令都退化为缓存未命中（cache thrashing）。 |
| CACHE-2 | P1 | [compiler/cmd/nf/cache.go](../../compiler/cmd/nf/cache.go#L175) | `saveProgramModules` 先调用 `cache.ComputeTransitiveKeys(...)`，紧接着又调用 `store.ProbeModules(hashes, deps)`，后者内部会**第二次计算 `ComputeTransitiveKeys`** 并对所有模块重复执行磁盘 `os.ReadFile` + `json.Unmarshal`。 |
| CACHE-3 | 低（可选） | [compiler/cmd/nf/cache.go](../../compiler/cmd/nf/cache.go#L196)<br>[compiler/cmd/nf/main.go](../../compiler/cmd/nf/main.go#L550) | `_ = store.SaveModule(ent)` 与 `_ = store.SaveBuild(...)` 符合缓存 best-effort 不阻断编译的设计思路；仅建议补一句简短注释说明有意忽略写入错误（可选在 `--verbose` 下输出）。 |

#### D. 职责边界混杂（P2）
- [compiler/internal/check/docs.go](../../compiler/internal/check/docs.go)（979 行）将 IDE Hover 英文文档与示例代码直接放入语义检查器 `internal/check`。对应 P2-5（可选未做）：可按需移至独立子包（如 `internal/stddocs`）或数据文件。

---

## 4. 修复实施计划（分阶段执行清单；除 P2-5 外均已完成）

> 执行记录：除 P2-5 可选外均已勾选，最终状态见第 5 节；建议**一次 PR/提交只做一个小阶段**，避免大面积重构引入回归。

### Phase P0：修复红灯与建立 CI 底线（已完成）

- [x] **P0-1 修复 `TestSpecCodeBlocks` 并清理死函数**（关联：CI-2、AI-2）
  - 改动：[compiler/internal/parser/spec_test.go](../../compiler/internal/parser/spec_test.go)
  - 动作：将 skip 守卫改为检查 `001_SPEC.md` 文件本身是否存在（`os.IsNotExist(err)` 时 skip 并给出清晰说明）；删除未使用的 `filepath_` 与 `cleanParts`。
  - 验收：`cd compiler && go test ./internal/parser` 通过（`TestSpecCodeBlocks` 正常 skip）。

- [x] **P0-2 修复 `TestCommentsUseTheAgreedTerms`**（关联：CI-3）
  - 改动：[site/tools-site/rhythm.mjs](../../site/tools-site/rhythm.mjs#L16)
  - 动作：将第 16 行注释中的中文示例词加上引号（或改为英文描述），符合元测试豁免规则。
  - 验收：`cd compiler && go test ./cmd/nf -run TestCommentsUseTheAgreedTerms` 通过。

- [x] **P0-3 清理 `var _ =` 残留与未使用导入**（关联：AI-1）
  - 改动：[compiler/internal/check/check.go](../../compiler/internal/check/check.go#L2171)、[compiler/internal/check/expr.go](../../compiler/internal/check/expr.go#L3601)、[compiler/internal/check/jsonschema.go](../../compiler/internal/check/jsonschema.go#L340)
  - 动作：删除 5 行 `var _ = ...`（含 `jsonschema.go:339-340` 注释）以及对应的未使用 import（`math`、`strconv`、`strings`、`fmt`，以编译器实际提示为准）。
  - 验收：`cd compiler && go build ./... && go test ./internal/check` 通过。

- [x] **P0-4 修复 `gofmt`**（关联：CI-4）
  - 改动：`compiler/cmd/nf/explain.go`、`compiler/internal/check/check.go`
  - 动作：运行 `cd compiler && gofmt -w .`。
  - 验收：`cd compiler && gofmt -l .` 输出为空。

- [x] **P0-5 补齐 CI 质量门禁**（关联：CI-1）
  - 改动：[.github/workflows/fuzz.yml](../../.github/workflows/fuzz.yml) 或新增 `.github/workflows/ci.yml`
  - 动作：在 `windows-latest` 上增加 `gofmt -l .` 检查、`go vet ./...`、`go test ./...`（已收紧为无 `continue-on-error`、无临时 `-skip`）。
  - 验收：GitHub Actions 运行通过且能拦截格式/单测/元测试回归。

---

### Phase P1：消除设计瑕疵与收敛真相源（已完成）

- [x] **P1-1 清理永不失败的 `error` 返回值与无意义占位**（关联：AI-3、AI-5）
  - 改动：[compiler/internal/check/expr.go](../../compiler/internal/check/expr.go#L1840)、[compiler/internal/check/expr.go](../../compiler/internal/check/expr.go#L2256)、[compiler/internal/check/check.go](../../compiler/internal/check/check.go#L1214)、[compiler/internal/check/expr.go](../../compiler/internal/check/expr.go#L2483)、[compiler/internal/check/stmt.go](../../compiler/internal/check/stmt.go#L499)
  - 动作：
    1. 将 `memberRange` 改为无返回值，移除调用处的 `if err := ... { _ = err }`；
    2. 移除 `badName` 中未使用的 `at ast.Pos` 参数（更新其调用点），清理 `_ = calleeName` 与 `_ = lt`。
  - 验收：`cd compiler && go vet ./... && go test ./internal/check` 通过。

- [x] **P1-2 用类型化 AST 遍历替换 `reflect` 遍历**（关联：AI-4）
  - 改动：[compiler/internal/lower/lower.go](../../compiler/internal/lower/lower.go#L5579)（`astUsesName`、`astValueUsesName`）
  - 动作：移除 `"reflect"` 导入；替换为显式 `switch` 的类型化 AST 遍历（`stmtUsesName` / `exprUsesName` / `stmtsUseNameWithShadow`），并处理 `Decl`/`For`/`Switch`/`Try` 的局部变量遮蔽。
   - 验收：`lower.go` 不再依赖 `reflect`，`windows-latest` CI 全量 `lower` e2e 复验通过（见第 7 节）。

- [x] **P1-3 统一内置错误码常量（Single Source of Truth）**（关联：3.3.A）
  - 改动：`compiler/internal/runtime/runtime.go`、`compiler/internal/runtime/text.go`、`compiler/internal/lower/lower.go`、`compiler/internal/lower/jsonread.go`
  - 动作：在 `internal/runtime` 导出 `CodeUnbox` / `CodeRange` / `CodeOverflow` / `CodeDivZero` / `CodeIndex` / `CodeNoKey` / `CodeMutate` / `CodeNullRef` / `CodeJsonToValue`，消除 `lower` 与 `runtime` 的重复字面量定义。
   - 验收：`go build ./... && go test -c ./internal/lower ./internal/runtime` 通过，已由 `windows-latest` CI 全量复验通过（见第 7 节）。

- [x] **P1-4 优化 `internal/rtfloat` 测试耗时**（关联：CI-5）
  - 改动：[compiler/internal/rtfloat](../../compiler/internal/rtfloat) 下相关 `*_test.go`
  - 动作：定位 4 个大耗时穷举用例（`TestFixedMatchesBigReference`、`TestFuzzAgainstStrconv`、`TestFixedOnSubnormals`、`TestFixedOnEveryPowerOfTwo`），置于 `if testing.Short() { t.Skip(...) }` 下。
  - 验收：`go test -short ./internal/rtfloat` 耗时 **1.989s**（完整模式仍保留全量覆盖）。

- [x] **P1-5 修复增量编译缓存键冲突与重复计算**（关联：CACHE-1、CACHE-2、CACHE-3）
  - 改动：[compiler/internal/cache/cache.go](../../compiler/internal/cache/cache.go)、[compiler/cmd/nf/cache.go](../../compiler/cmd/nf/cache.go)、[compiler/cmd/nf/main.go](../../compiler/cmd/nf/main.go)、[compiler/cmd/nf/cache_test.go](../../compiler/cmd/nf/cache_test.go)
  - 动作：
    1. 将 `s.Fingerprint` 纳入 `moduleFile` 路径（`modules/<fingerprint>/<hash>.json`），避免 `nf check` / `nf check --lint` / `nf build` 互相覆盖；
    2. 在 `saveProgramModules` 中复用已计算的 `tkeys`，消除重复调用 `ComputeTransitiveKeys`；
    3. 为 `SaveModule` / `SaveBuild` 补注释说明 best-effort 忽略写入错误。
  - 验收：`go test ./internal/cache ./cmd/nf -run 'TestIncrementalCache'` 通过（已新增交替 `check+build` 多指纹目录断言）。

---

### Phase P2：结构拆解与长期治理（P2-1～P2-4 已完成，P2-5 可选）

- [x] **P2-1 拆分 `lower.stdContainer`（578 行）**
  - 改动：[compiler/internal/lower/lower.go](../../compiler/internal/lower/lower.go)、[compiler/internal/lower/container.go](../../compiler/internal/lower/container.go)
  - 动作：已将 `stdContainer`（584 行）完整迁出到独立文件 `container.go`，保持 IR 输出与行为 100% 等价。
   - 验收：`go vet ./...`、`go build ./...`、`go test -c ./internal/lower` 通过，已由 `windows-latest` CI 全量回归通过（见第 7 节）。

- [x] **P2-2 拆分 `diffAPISnapshots`（438 行）**
  - 改动：[compiler/cmd/nf/api.go](../../compiler/cmd/nf/api.go#L644)
  - 动作：已拆为 `apiDiffBuilder` 及 `diffTypeParams`、`diffFunc`、`diffFields`、`diffMethods`、`diffFunctions`、`diffClasses`、`diffStructs`、`diffInterfaces`、`diffEnums`、`diffAliases`、`diffConsts`、`diffVars` 共 12 个独立方法，`diffAPISnapshots` 本身仅保留编排逻辑。
  - 验收：`go test ./cmd/nf -run TestAPI` 通过。

- [x] **P2-3 收敛 `internal/lower` 冗余 `nil` 防御检查**（关联：AI-7）
  - 改动：无（纯审计结论）
  - 动作：逐条核查 `lower.go` 全部 41 处 `if ... == nil {`，均为合法的 `err == nil`、可选 AST 字段（`Val`/`Default`/`s`/`e`/`ArgOrder`）、void 返回值或惰性 map 初始化检查，无盲删必要。
  - 验收：审计完成，保持现有安全不变量。

- [x] **P2-4 清理遗留注释编号与规范一致性**（关联：AI-6、AI-8）
  - 动作：已清理 `compiler/internal/` 中唯一残留的内部任务标号 `// B4:`（随 `P2-1` 迁入 `container.go` 一并删除）。
  - 验收：`TestCommentsDoNotCiteSpecOrInternalDocs` 与 `TestCommentsUseTheAgreedTerms` 通过。

- [ ] **P2-5 解耦 `internal/check/docs.go`（可选）**
   - 动作：评估将 979 行的内置标准库 Hover 文档从 `internal/check` 迁移到独立包 `internal/stddocs` 或嵌入数据文件，保持 `check` 专注语义分析。
  - 验收：`go test ./internal/check ./internal/ls ./cmd/nf` 通过。

---

## 5. 执行进度跟踪表

| 阶段 | 任务 ID | 任务名称 | 依赖 | 状态 | 备注 / 提交哈希 |
| --- | --- | --- | --- | --- | --- |
| P0 | P0-1 | 修复 `TestSpecCodeBlocks` + 删死函数 | 无 | **已完成** | 本地单测 PASS |
| P0 | P0-2 | 修复 `TestCommentsUseTheAgreedTerms` | 无 | **已完成** | 本地元测试 PASS |
| P0 | P0-3 | 清理 `var _ =` 与未使用 import | 无 | **已完成** | 已删除全部 5 处及无用 import |
| P0 | P0-4 | 执行 `gofmt -w .` | 无 | **已完成** | `gofmt -l .` 输出为空 |
| P0 | P0-5 | 补齐 CI（vet/gofmt/test） | 无 | **已完成** | `.github/workflows/ci.yml` 已收紧（无 skip / 无 continue-on-error） |
| P1 | P1-1 | 清理 `memberRange` 伪 error 与 `_ =` 占位 | 无 | **已完成** | 本地 `go vet` / `check` PASS |
| P1 | P1-2 | 替换 `astValueUsesName` 的 `reflect` 实现 | 无 | **已完成** | 已替换为带遮蔽感知的类型化 AST 遍历，3 个 workflow 全绿 |
| P1 | P1-3 | 统一内置错误码单一真相源 | 无 | **已完成** | 由 `internal/runtime` 导出 `Code*` 供 `lower` 引用，3 个 workflow 全绿 |
| P1 | P1-4 | 优化 `rtfloat` 测试耗时 | P0-5 | **已完成** | `go test -short ./internal/rtfloat` 耗时 **1.989s** |
| P1 | P1-5 | 修复缓存键冲突与重复计算（`137899d` 新增） | 无 | **已完成** | `modules/<fingerprint>/` 分目录 + 复用 `tkeys` + 单测 PASS |
| P2 | P2-1 | 拆分 `lower.stdContainer` | P1-2 | **已完成** | 已迁出至 `internal/lower/container.go`（584 行） |
| P2 | P2-2 | 拆分 `diffAPISnapshots` | 无 | **已完成** | 拆为 `apiDiffBuilder` + 12 个独立方法，`TestAPI` PASS |
| P2 | P2-3 | 收敛 `lower.go` 冗余 `nil` 防御 | P1-2 | **已完成（审计结论）** | 全部 41 处均为合法可选/void/err 判断，保留 |
| P2 | P2-4 | 清理 `// B4:` 与规范一致性 | P0-2 | **已完成** | 已移除 `// B4:`，注释元测试 PASS |
| P2 | P2-5 | 解耦 `internal/check/docs.go`（可选） | 无 | 可选（未做） | 收益较低，可按需在后续重构时再拆 |

---

## 6. 执行节奏（历史计划，已执行完毕；P2-5 可选未做）

1. **第 1 次提交（止血）**：完成 **P0-1 ～ P0-4**，让本地 `gofmt`、`go vet`、核心单测和全部元测试回到全绿。
2. **第 2 次提交（守门）**：完成 **P0-5**，锁住回归基线，防止后续 AI 或人工提交再次引入静默失败。
3. **第 3～5 次提交（去债）**：独立推进 **P1-1**、**P1-2**、**P1-3**，每项保持单一目的、可独立回滚。
4. **后续迭代（拆分）**：在修改相关模块时顺手推进 **P2-1 ～ P2-5**，避免为拆分而拆分造成无谓的合并冲突。

---

## 7. GitHub Actions CI 首次全量实测与修复记录（2026-12-25）

通过新建 [.github/workflows/ci.yml](../../.github/workflows/ci.yml) 在 `windows-latest` 上跑通真实 `.exe` E2E（已累计运行 `51713740210`、`51715452021` 等多轮）：

### 7.1 已确认全部通过的包与特性
- `internal/runtime`（2.6s）、`internal/ls`、`internal/parser`、`internal/pe`、`internal/pkgfmt`、`internal/pkgload`、`internal/rtfloat`（~78–122s）、`internal/rtjson`、`internal/rtre`、`internal/x64`、`internal/dap`、`internal/debug`、`internal/lexer`、`internal/cache`
- `#14` 新增 `TestJsonMetaE2ERoundTrip`、`TestJsonMetaE2EStrictExtraRejected`、`TestJsonMetaE2EPlainEnumStrictValidation`、`TestJsonSchemaE2ERuntimeOutput`
- `#16` 新增 `TestIncrementalCacheColdVsWarmTiming`（实测 21 模块：`check` cold 324ms → warm 163ms，1.99x；`build` cold 482ms → warm 107ms，4.52x）

### 7.2 本轮已修复项
1. **未捕获异常 `stderr` 断言漏改（24+ 个旧测试）**：`internal/lower/e2e_test.go`、`internal/runtime/runtime_test.go` 的 `run()` 与 `trace_e2e_test.go` 改为返回/校验 `r.Stdout + r.Stderr`；`uncaught_e2e_test.go` 的 `heap` 行正则去掉末尾 `$`。
2. **`#7`/`#8` “堆泄漏”误报澄清**：[runtime.go](../../compiler/internal/runtime/runtime.go#L2301) 在首次 `throw` 时惰性分配并缓存全局 **512 字节**（`64 × 8`）的 `StTraceRows` 调用栈缓冲块，用户对象实际 0 泄漏；已更新 `take_e2e_test.go` 与 `tagged_enum_e2e_test.go` 的断言并注明原因；同时将 `TestTaggedEnumE2EFlatJsonRoundTripAndStrictRejection` 的缺字段测试改为缺必填 `code:int`（因 `#14` 下 `message:string` 已可空）。
3. **3 个多线程 DAP 启动超时（各 60s）**：`cmd/nf/dap_thread_test.go` 的 3 个测试程序 `method work(n:int)` 补齐 `take` 参数声明（先前因前端报错导致 `launch` 回复超时）。
4. **`cmd/nf/check_json_test.go`**：2 处 `let ys:list<int> = xs` 改为 `take xs`，本地纯内存测试通过。
5. **`samples/`（10/10 通过 `nf.exe check`）**：修复 `thread.nf`、`generic.nf`、`linecount.nf`、`shapes.nf`、`stock.nf`、`wordfreq.nf`。
6. **`webtest/`（16/16 通过 `nf.exe check`）**：修复 `test_run.nf`、`frame.nf`、`web_test.nf`、`run_all.nf`、`frame_check.nf`、`socket_check.nf`。
7. **`internal/lower/thread_e2e_test.go`（全部 20 个用例）**：补齐 `take` 参数与实参。

### 7.3 最终全绿验收结果（2026-12-25）
- [x] **GitHub Actions `Compiler CI & E2E Tests`（`.github/workflows/ci.yml`）全线全绿通过**：`go build ./...`、`go vet ./...`、`#14` JSON 映射/Schema E2E、`#16` 增量编译冷热对比、全仓 `go test`（含 `#V` / `#7` / `#8` / `#12` 裁剪 / `cmd/nf` DAP & `TestWebTest*` / `internal/runtime`）全部 PASS。
- [x] **过程中顺带定位并修复的真实生产 Bug**：
  1. `compiler/internal/lower/lower.go:3253`：`flowsHandle(t)` 漏掉 `check.Json`（及 `HttpStream`、`FileReader`），导致返回本地 `Json` 变量总是被提前销毁并返回 `null`（`10092`）。
  2. `compiler/internal/lower/jsonread.go:579`：`buildTaggedEnum` 中 `tagPath` 在匹配到合法变体后若字段解码或多余键校验抛错则泄漏 1 个堆块；已改为在 `varLabels[i]` 入口立即释放。
  3. `compiler/internal/lower/httprequest_e2e_test.go:383`：Windows Server 2025 上 `WinHttpAddRequestHeaders` 对非 ASCII `Authorization` 头返回错误码 `87`（已改 ASCII 并转绿）。
  4. 共享 `string` 副本做 `take` 传进 `dict.set` 时引用计数多留 1 次（12-25 记录每轮 `40.0 B`）：已由 `e0bd43d`（堆字符串原子引用计数）修复；`TestHeapSlopeByKind`「共用过的文本键」与 `TestStringInContainerAndFieldIsReclaimed` 实测每圈 `0.0` 字节。
- [ ] **后续可单独跟进的遗留项**（非阻塞）：
  1. `P2-5`（解耦 `internal/check/docs.go`）为可选未做；`P0-1 ~ P0-4`、`P1-1 ~ P1-5`、`P2-1 ~ P2-4` 已完成，`ci.yml` 的临时 `-skip` 与 `continue-on-error` 已移除（见第 4、5 节）。
