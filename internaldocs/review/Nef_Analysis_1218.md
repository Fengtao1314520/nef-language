# NEF 工程审查与 Windows 阶段收尾评估

- **文档版本**：v2.4
- **审查日期**：2026-12-18
- **基线提交**：`c9a69e6`（2026-12-18 `fix P0 nf check command line`）
- **参考文档**：[Nef_Analysis_1208.md](./Nef_Analysis_1208.md)、[Nef_Analysis_1214.md](./Nef_Analysis_1214.md)、[v1.1_specs.md](./v1.1_specs.md)

## 1. 范围与原则

在启动下一阶段之前，先保障并完善当前 Windows 版本（包括缺陷修复、功能改进与性能优化）。后续跨平台本质上是基于 Windows 现有能力的迁移，因此在 Windows 上先把运行时、CLI、LSP 与 DAP 打磨稳定是前置基础。

本文档仅聚焦当前 Windows 工程的核查与待办事项，不包含任何跨平台迁移事务。

## 2. 历史审查项核查

对照 2026-12-08 与 2026-12-14 两份报告及最新提交 `c9a69e6`，当前各项状态如下。

### 2.1 已完成事项

| 类别 | 事项 | 状态 | 依据 |
| --- | --- | --- | --- |
| v1.0.0 交付 | 5 项新增能力、容量上限消除、UTF-8 BOM、PE `.rsrc` 规范化、4 轮交叉审查修复 | 已完成 | `CHANGELOG.md` 归档及 `release/v1.0.0/` 产物 |
| 堆内存回收 | `hashset<string>` 退出时 32 字节残留 | 已完成 | 200 次 `add`/`remove` 实测 `NEF_HEAP=1` 仍在使用列为 `0 0` |
| 编辑器支持 | LSP 语义 Token 与 TextMate 高亮修正 | 已完成 | 提交 `3ef07bc`；`go test ./internal/ls ./internal/dap` 通过 |
| 文档清理 | `site/reference/034_syntax.md` 与 `site/about/064_design.md` 口径修正 | 已完成 | 提交 `a62c0c0`；`npm run verify` 通过 |
| CLI 诊断 | `nf check --format json` 实现与单元测试 | 已完成 | 提交 `c9a69e6`；`go test ./cmd/nf -run TestCheck -count=1` 通过 |
| 运行时修复 | `@die_stack` 进入前 `RSP` 16 字节对齐修复 | 已完成 | 提交 `c9a69e6`（`compiler/internal/runtime/runtime.go`） |
| 基线采集 | `v1.0.0` 在 `samples/` 上的耗时、体积与堆报告基线 | 已完成 | 见第 3.2 节实测数据表 |

### 2.2 Windows 当前版本未完成事项

下表列出当前 Windows 版本仍需处理的改进、修复与优化事项，并通过“对应任务”关联第 4 章的执行拆分。

| 事项编号 | 类别 | 事项 | 当前状态 | 对应任务 |
| --- | --- | --- | --- | --- |
| `PRE-1` | 堆内存核查 | `samples/` 退出堆报告非 `0 0` 项核查 | 未开始；`stock.nf`、`shapes.nf`、`rpn.nf` 退出时仍在使用列非零 | Card A |
| `PRE-2` | CLI 与静态检查 | `nf check` 文本模式 `Related` 位置与 `const` 查重警告 | 未开始；默认文本输出尚未打印关联位置，`const` 查重未实现 | Card D |
| `PRE-3` | 运行时优化 | Windows 运行时已知性能瓶颈评估与优化 | 未评估；`sort_by` 插入排序、`@free_guarded` 线性扫描、正则重编译待处理 | Card A |
| `PRE-4` | LSP 依赖刷新 | `nf lsp` 跨文件依赖增量刷新 | 未开始；修改被导入文件时不会刷新已打开上游文件的诊断（见 `v1.1_specs.md` 规格卡 B） | Card B |
| `PRE-5` | LSP 工程索引 | `workspace/symbol` 仅扫已打开文件、反向引用/重命名缺少上游索引 | 未开始；`server.go:318` 无工程级磁盘索引，被导入文件内发起 `references`/`rename` 看不到未打开上游 | Card B |
| `PRE-6` | DAP 调试完善 | `nf dap` 多线程调试可见性 | 未开始；当前固定返回单线程 `threadID`（见 `v1.1_specs.md` 规格卡 C） | Card C |

注：`site/about/068_limits.md` 中列出的语言与标准库裁剪项（如无闭包、无字符串插值、`list` 无 `contains`、正则子集等）属于已定型设计边界，不计入未完成事项。

## 3. Windows 侧技术说明与基线

### 3.1 重点事项说明

- **`PRE-1` 堆报告核查**：实测中 `stock.nf`（`2 64`）、`shapes.nf`（`1 8`）、`rpn.nf`（`2 576`）退出时 `NEF_HEAP=1` 第 3、4 列仍非零，需确认是顶层变量生命周期设计使然，还是存在释放遗漏。
- **`PRE-2` CLI 增强边界**：`nf check` 文本模式增加 `Related` 位置需兼容既有测试；`const` 重复值检测受 `1.x` 兼容承诺约束，须实现为非阻断警告或显式选项。
- **`PRE-3` 运行时优化评估**：`site/about/068_limits.md` 已记录 `list.sort_by`（平方级插入排序）、`@free_guarded`（线性扫描借用表）与正则重编译等性能局限，需评估并优化高收益项。
- **`PRE-4` / `PRE-5` LSP 工程能力补齐**：当前 `nf lsp` 已具备单文件及向下 `import` 的诊断、补全、悬停、定义跳转、引用、重命名、语义高亮等 16 个方法，但缺少反向依赖刷新（`PRE-4`）与工程级文件索引（`PRE-5`），导致多文件开发时“改下游不刷上游”及“库内重命名/Ctrl+T 搜不全”。
- **`PRE-6` DAP 多线程支持**：接入 Windows Debug API 线程创建与退出事件，使 `thread.start` 派生线程在断点命中时可被枚举并独立查看调用栈与变量。

### 3.2 `v1.0.0` Windows 量化基线数据

测试环境：Windows x64，`nf.exe version` 输出 `nf dev windows-x64`。

| 示例文件 | `nf check` 耗时 (ms) | 直接运行耗时 (ms) | `nf build` 产物体积 (bytes) | `NEF_HEAP=1` 末行输出 |
| --- | --- | --- | --- | --- |
| `samples/shopping.nf` | 118.5 | 148.9 | 161280 | `heap 240 200 0 0 2 70 0 0` |
| `samples/stock.nf` | 83.4 | 101.9 | 165888 | `heap 1344 1048 2 64 1 40 0 0` |
| `samples/shapes.nf` | 64.6 | 80.3 | 167424 | `heap 384 296 1 8 2 66 0 0` |
| `samples/rpn.nf` | 62.0 | 78.9 | 171520 | `heap 1304 584 2 576 2 76 0 0` |

## 4. 执行任务拆分

以下任务卡用于逐项推进第 2.2 节中的 Windows 阶段事项。每项任务完成后，须运行对应验收命令，并将本表“状态”列更新为 `已完成`，同时同步更新第 2.2 节对应事项状态。

通用约束：遵守 `1.x` 向后兼容承诺；仅修改任务指定文件；不引入第三方 Go 依赖；Go 注释与错误文本保持全英文；不修改 `check.Facts` 既有字段语义。

| 任务 | 对应事项 | 状态 | 任务内容 | 修改文件范围 | 验收命令 |
| --- | --- | --- | --- | --- | --- |
| Card A | `PRE-1`, `PRE-3` | 未开始 | 核查 `samples/` 堆报告非 `0 0` 原因；评估并优化 `sort_by`、借用表与正则重编译等运行时瓶颈 | `compiler/internal/runtime/`（如需修改） | `cd compiler && go test ./internal/runtime -count=1` |
| Card B | `PRE-4`, `PRE-5` | 未开始 | 按 `v1.1_specs.md` 规格卡 B 实现 `nf lsp` 跨文件依赖增量刷新，并评估/补齐工程级索引与跨文件引用范围 | `compiler/internal/ls/` | `cd compiler && go test ./internal/ls -count=1` |
| Card C | `PRE-6` | 未开始 | 按 `v1.1_specs.md` 规格卡 C 实现 `nf dap` 多线程调试可见性 | `compiler/internal/dap/dap.go`、`cmd/nf/dap_windows.go`、`internal/debug/` | `cd compiler && go test ./internal/dap ./internal/debug ./cmd/nf -count=1` |
| Card D | `PRE-2` | 未开始 | CLI 文本 `Related`、`const` 警告（可选）及 `site/tools/` 文档同步 | `compiler/cmd/nf/`、`internal/check/`、`site/tools/` | `cd compiler && go test ./internal/check -count=1` 与 `cd site && npm run verify` |
| Card E | 全量收尾 | 未开始 | 只读交叉审查 `git diff` 并执行全量回归验证 | 只读审查 | `cd compiler && gofmt -l . && go vet ./... && go test -p 1 ./... -count=1` |

## 5. 执行顺序、模型选择与会话模板

### 5.1 推荐执行顺序与模型分工

建议按“**先底层运行时 → 再前端 CLI → 再 IDE（LSP）→ 再调试器（DAP）→ 最后交叉审查**”的顺序推进，每张卡片开一个独立的新会话，验收通过后再进入下一张。

| 执行顺序 | 任务卡片 | 对应事项 | 推荐模型类型 | 原因说明 |
| --- | --- | --- | --- | --- |
| 1 | Card A | `PRE-1`, `PRE-3` | 高阶模型 | 涉及 `runtime` 汇编生成代码与堆生命周期排查，容错率要求高 |
| 2 | Card D | `PRE-2` | 轻量 / 快速模型 | 改动集中在 `cmd/nf`、`check` 与文档，逻辑明确、单测易验证 |
| 3 | Card B | `PRE-4`, `PRE-5` | 中阶模型（或轻量模型按规格卡执行） | `PRE-4` 已有 `v1.1_specs.md` 规格卡 B；`PRE-5` 需评估工作区索引范围 |
| 4 | Card C | `PRE-6` | 高阶模型 | 涉及 Windows Debug API 多线程事件与并发断点竞态，难度最高 |
| 5 | Card E | 全量收尾 | 高阶模型（只读审查） | 仅读取 `git diff` 审查竞态、泄漏与兼容性，随后跑全量回归 |

### 5.2 各卡片标准会话模板（可直接复制开新窗口）

#### 1. Card A 对话模板（高阶模型）

```markdown
请完成 `internaldocs/review/Nef_Analysis_1218.md` 中的 **Card A（`PRE-1`、`PRE-3`）**。

必读文件：
- `internaldocs/review/Nef_Analysis_1218.md`
- `site/about/068_limits.md`
- `compiler/internal/runtime/` 相关文件（根据排查需要按需读取，不要全仓扫描）

任务要求：
1. `PRE-1`：用 `.\nf.exe` 和 `NEF_HEAP=1` 排查 `samples/stock.nf`、`shapes.nf`、`rpn.nf` 退出时第 3、4 列非 `0 0` 的原因，确认是顶层变量设计行为还是释放遗漏；若有遗漏则修复。
2. `PRE-3`：评估 `list.sort_by`（插入排序）、`@free_guarded`（线性扫描借用表）与正则重编译的优化成本与收益，给出书面结论；若存在低风险高收益项可直接优化。
3. 约束：遵守 1.x 向后兼容；不引入第三方依赖；Go 注释与错误文本全英文；只改必要文件。
4. 验收：运行 `cd compiler && go test ./internal/runtime -count=1`（若本机安全策略拦截临时目录执行，需注明并运行 `go test ./internal/lower ./internal/check -count=1` 等可运行测试），并将结论与状态更新回 `internaldocs/review/Nef_Analysis_1218.md` 第 2.2 节与第 4 章。
```

#### 2. Card D 对话模板（轻量 / 快速模型）

```markdown
请完成 `internaldocs/review/Nef_Analysis_1218.md` 中的 **Card D（`PRE-2`）**。

必读文件：
- `internaldocs/review/Nef_Analysis_1218.md`
- `compiler/cmd/nf/main.go`
- `compiler/internal/check/check.go`
- `site/tools/059_cli.md`

任务要求：
1. 在不破坏既有 `cmd/nf` 测试断言的前提下，为 `nf check` 默认文本模式补充 `Related` 关联位置输出（若与既有测试冲突则改为通过显式开关或保持兼容）。
2. 评估并在 `compiler/internal/check/` 增加 `const` 重复数值的非阻断警告（通过显式 `--lint` 选项或非阻断警告实现，绝不返回非 0 退出码破坏旧代码）。
3. 同步更新 `site/tools/059_cli.md` 文档中与 `nf check --format json` / 新增选项相关的说明。
4. 验收：运行 `cd compiler && go test ./cmd/nf -run TestCheck -count=1`、`cd compiler && go test ./internal/check -count=1` 及 `cd site && npm run verify`，通过后更新 `Nef_Analysis_1218.md` 第 2.2 节与第 4 章状态。
```

#### 3. Card B 对话模板（中阶模型）

```markdown
请完成 `internaldocs/review/Nef_Analysis_1218.md` 中的 **Card B（`PRE-4`、`PRE-5`）**。

必读文件：
- `internaldocs/review/Nef_Analysis_1218.md`
- `internaldocs/review/v1.1_specs.md` 中的 **规格卡 B**
- `compiler/internal/ls/server.go`、`diagnostic.go`、`references.go`、`rename.go`

任务要求：
1. 严格按 `v1.1_specs.md` 规格卡 B 实现 `PRE-4`（`nf lsp` 跨文件依赖增量刷新、Overlay 内存优先读取与 5 个单元测试）。
2. 针对 `PRE-5`（`workspace/symbol` 仅扫已打开文件、被导入文件内发起 `references`/`rename` 缺少上游索引），基于本次建立的工程依赖信息完成实现或给出最小可行方案并补充测试。
3. 约束：只修改 `compiler/internal/ls/` 下文件；不引入第三方依赖；注释全英文。
4. 验收：运行 `cd compiler && go test ./internal/ls -count=1` 通过，同步更新 `site/tools/061_editors.md`（如适用）及 `Nef_Analysis_1218.md` 第 2.2 节与第 4 章状态。
```

#### 4. Card C 对话模板（高阶模型）

```markdown
请完成 `internaldocs/review/Nef_Analysis_1218.md` 中的 **Card C（`PRE-6`）**。

必读文件：
- `internaldocs/review/Nef_Analysis_1218.md`
- `internaldocs/review/v1.1_specs.md` 中的 **规格卡 C**
- `compiler/internal/dap/dap.go`、`compiler/cmd/nf/dap_windows.go`、`compiler/internal/debug/session.go`、`target.go`、`wire.go`

任务要求：
1. 严格按 `v1.1_specs.md` 规格卡 C 实现 Windows 多线程调试可见性（活动线程表、`wire.go` 扩展、`dap.go` 多线程路由与 `frameId`/`varRef` 隔离、并发断点竞态防护）。
2. 编写基于 `thread.start` 的多线程端到端测试。
3. 约束：只修改 `compiler/internal/dap/`、`compiler/internal/debug/`、`compiler/cmd/nf/dap_windows.go`；注释与错误文案全英文。
4. 验收：运行 `cd compiler && go test ./internal/dap ./internal/debug ./cmd/nf -run TestDAP -count=1` 全部通过，同步更新 `Nef_Analysis_1218.md` 第 2.2 节与第 4 章状态。
```

#### 5. Card E 对话模板（高阶模型，只读交叉审查）

```markdown
请执行 `internaldocs/review/Nef_Analysis_1218.md` 中的 **Card E（全量收尾交叉审查）**。

任务要求：
1. 仅做只读代码审查与回归验证（除非发现明确缺陷再报告）：执行 `git diff` 检查前面 Card A–D 的全部改动。
2. 重点排查：并发竞态与线程安全、内存或系统句柄泄漏、是否破坏 `1.x` 向后兼容、文档与实现是否一致。
3. 运行全量验证：`cd compiler && gofmt -l . && go vet ./... && go test -p 1 ./... -count=1`、`cd vscode && npm run check && npm run compile`、`cd site && npm run verify`。
4. 汇总审查结果并更新 `Nef_Analysis_1218.md` 第 4 章 Card E 状态。
```
