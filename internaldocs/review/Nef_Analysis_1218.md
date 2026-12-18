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
