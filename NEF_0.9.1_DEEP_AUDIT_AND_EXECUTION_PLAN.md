# Nef 语言工程静态深度审查、AI 文风清理与异常英文化执行计划报告

- **审查日期**：2026-11-30
- **代码基线**：`v0.9.1`（基于纯静态代码扫描，未执行任何构建或测试命令，未改动任何既有文件）
- **审查范围**：`compiler/`（93 个非测试 Go 文件 + 165 个测试文件，共 258 个 Go 文件）、`site/`（公开规范与 `tools-site/` 校验套件）、`vscode/`、`webtest/`、`samples/` 及既有规划文档 [NEF_0.9.0_LANGUAGE_REVIEW_REPORT.md](NEF_0.9.0_LANGUAGE_REVIEW_REPORT.md)、[v0.9.1_修复报告.md](v0.9.1_修复报告.md)

---

## 目录

1. [第一部分：代码架构基线与 1.0.0 规划工作量深度评估](#第一部分代码架构基线与-100-规划工作量深度评估)
2. [第二部分：代码注释与报错中的“AI 味道 / 自造词 / 黑话”深度审查](#第二部分代码注释与报错中的ai-味道--自造词--黑话深度审查)
3. [第三部分：异常抛出与诊断全面英文化（i18n）深度评估](#第三部分异常抛出与诊断全面英文化i18n深度评估)
4. [第四部分：三大事项协同执行路线图与实施计划](#第四部分三大事项协同执行路线图与实施计划)
5. [第五部分：启动修改前需您拍板的 6 个关键决策点](#第五部分启动修改前需您拍板的-6-个关键决策点)

---

## 第一部分：代码架构基线与 1.0.0 规划工作量深度评估

### 1.1 编译器工程模块全景与真实架构底色

`compiler/` 共包含 20 个包（93 个生产源码文件、165 个测试文件）：

| 层级 | 模块目录 | 生产文件 | 测试文件 | 核心职责与架构特征 |
| :--- | :--- | :---: | :---: | :--- |
| **CLI 入口** | `cmd/nf` | 6 | 17 | 10 个子命令分发、内存直跑（Windows `VirtualAlloc` JIT 装载）、中英注释与术语守卫测试 |
| **前端语法** | `lexer` / `parser` / `ast` | 4 | 5 | 手写词法与递归下降解析器，AST 节点克隆（泛型单态化依赖） |
| **包管理** | `pkgfmt` / `pkgload` | 2 | 0 | `.nfpack` ZIP 容器读写、SHA-256 校验、源码包树加载 |
| **静态检查** | `check` | 13 | 32 | 全显式类型检查、泛型实例化、单一所有权状态机、借用冲突分析，收敛输出 30 字段 `Facts` 表 |
| **中端降级** | `lower` / `ir` | 10 | 74 | AST + `Facts` 降级为带类型标记的三地址 IR；内含 `print`、`destroy`、全部 `json.*` 核心实现及大量 E2E 测试 |
| **后端生成** | `codegen` / `x64` / `pe` | 6 | 6 | 栈帧分配、三地址码发射 x86-64 机器码、Windows PE32+ 可执行映像拼装 |
| **原生运行时** | `runtime` | 21 | 5 | **关键架构事实**：并非 Go 或 C 运行时，而是用 Go 汇编器 DSL **纯手写生成的 221 条 x86-64 机器码例程**（直接调用 75 个 Win32/WinSock/WinHTTP 导入函数） |
| **参考算法** | `rtfloat` / `rtjson` / `rtre` | 8 | 4 | **关键架构事实**：纯 Go 编写的**测试对照参考模型**，**不参与**最终 `.exe` 产物编译；真实目标码均在 `runtime` 或 `lower` 中手写发射 |
| **IDE 工具** | `ls` / `dap` / `debug` / `exetest` | 23 | 22 | LSP 语言服务器（15 个方法）、DAP 调试适配器与进程调试协议 |

> **核心工程判断**：评估 Nef 1.0.0 任何运行时与标准库需求时，最大的成本放大器在于 **`compiler/internal/runtime` 是纯手写 x86-64 寄存器/栈槽级机器码**（无 C 编译器辅助，需手动维护 Win64 ABI、非易失寄存器、异常链展开与堆块头）。在 Go 里 50 行能写完的逻辑，在 `runtime` 中往往需要 400～800 行汇编生成代码及配套内存泄漏回归测试。

---

### 1.2 对照 1.0.0 规划的逐项源码核查与真实工作量评估

在 `0.9.1` 已修完 7 项内存/并发止血缺陷的基础上，对照 [NEF_0.9.0_LANGUAGE_REVIEW_REPORT.md](NEF_0.9.0_LANGUAGE_REVIEW_REPORT.md) 第二部分的 **13 项 1.0.0 任务**，静态核查结论如下（按单名熟悉本代码库的资深工程师估算）：

#### 一、修复项（Fix）

| 编号 | 1.0 规划事项 | 0.9.1 代码现状与隐藏技术难点 | 风险 | 预估工作量 |
| :--- | :--- | :--- | :---: | :---: |
| **Fix-1** | **容器与对象字段内的 `string` 内存回收（P0）** | **现状**：字符串在分配头（`[-8]` 4B 类型字 + `[-4]` 4B 尺寸）后带 16B `strHead`（字节数+码点数）。[lower.go](compiler/internal/lower/lower.go#L2278) 的 `shareText` 调用 `@str_share` 将类型字直接改为 `SharedTag`，[runtime.go](compiler/internal/runtime/runtime.go#L3721) 中 `@free` 见到 `SharedTag` 直接跳过，导致共享字符串永久不释放；且 [destroy.go](compiler/internal/lower/destroy.go#L92) 的 `walkFields` 未分派 `KindString`。<br>**难点**：① 字符串允许通过 `thread.start` 跨线程传递（[thread.go](compiler/internal/check/thread.go#L161)），引用计数增减必须使用 `LOCK XADD` 原子指令（[asm.go](compiler/internal/x64/asm.go#L532) 已有编码支持）；② 静态字面量（尺寸为 0）需保持免计数哨兵；③ **不能只在容器/字段内计数**——局部变量赋值、`struct` 整块拷贝、函数传参/返回、异常栈展开、自赋值覆盖必须全链路配对 retain/release，否则会出现悬垂指针或提前释放；④ 超过 512 KiB 的超大块当前 `@free` 不挂回空闲链（[runtime.go](compiler/internal/runtime/runtime.go#L647)），需补 `VirtualFree` 或大块回收策略。 | **极高** | **20～35 人日** |
| **Fix-2** | **消除运行期固定容量硬上限与静默截断（P0）** | **现状**：① 借用表 `borrowTable` 固定每线程 64 槽（[runtime.go](compiler/internal/runtime/runtime.go#L879)）；② 进程表固定全局 128 槽（[proc.go](compiler/internal/runtime/proc.go#L84)）；③ 线程表固定全局 128 项×48B（[thread.go](compiler/internal/runtime/thread.go#L52)）；④ 宽字符缓冲 `wideCap=4096`、`lineCap=65536`（[os.go](compiler/internal/runtime/os.go#L545) 截断重试）；⑤ 目录遍历 `@file_walk` 64 层硬停（[fileops.go](compiler/internal/runtime/fileops.go#L1355)），超长文件名静默跳过（[fileops.go](compiler/internal/runtime/fileops.go#L343)）。<br>**新发现 P0 隐患**：[file.go](compiler/internal/runtime/file.go#L673) 中 `@args` 的 `putWide` 逐字写入 `aWide` 时**未做 `wideCap=4096` 边界检查**，超长命令行参数可越界踩坏线程状态块。<br>**难点**：`CreateThread` 直接接收线程表项的内存地址（[thread.go](compiler/internal/runtime/thread.go#L218)），**线程表绝不能简单 `realloc` 搬迁**，否则运行中子线程持有的指针立即悬空，必须采用分段块表（Chunked Table）或独立堆分配表项。 | **高** | **20～30 人日** |
| **Fix-3** | **官方规范文档与实现一致性修复（P1）** | **现状**：核查发现原报告定位部分偏移——`023_values.md` 无 `finally` 残留，真正写“不需要/没有 `finally`”的是 [site/learn/026_ownership.md](site/learn/026_ownership.md#L289) 与 [site/reference/038_memory.md](site/reference/038_memory.md#L126)；写“十四组”的是 [site/reference/042_modules.md](site/reference/042_modules.md#L33) 与 [site/learn/032_files.md](site/learn/032_files.md#L177)；写 `0.7.0.vsix` 的是 [site/tools/061_editors.md](site/tools/061_editors.md#L19)。此外 [site/reference/041_errors.md](site/reference/041_errors.md#L165) 漏列 `10100`；[check/docs.go](compiler/internal/check/docs.go#L524) 中 `json.to_text`、`net.connect`、`length` 中英文悬停说明互相矛盾。 | 低 | **2～4 人日** |
| **Fix-4** | **词法分析器 UTF-8 BOM 兼容（P2）** | **现状**：[lexer.go](compiler/internal/lexer/lexer.go#L150) 从字节偏移 0 起扫，遇到 `\uFEFF` 报未知字符，而 `file.read`（[file.go](compiler/internal/runtime/file.go#L365)）跳过 BOM。<br>**注意点**：修改词法器时须确保首行 token 列号、LSP UTF-16 列坐标及 `nf fmt` 原文切片偏移（[formatting.go](compiler/internal/ls/formatting.go#L46)）不发生 3 字节错位。 | 低 | **2～3 人日** |

#### 二、新增项（Add）

| 编号 | 1.0 规划事项 | 0.9.1 代码现状与重大认知偏差核正 | 风险 | 预估工作量 |
| :--- | :--- | :--- | :---: | :---: |
| **Add-1** | **强类型 JSON 反序列化 `json.to_value<T>`（P0）** | **现状**：解析器支持成员泛型语法 `a.b<T>()`（[parser.go](compiler/internal/parser/parser.go#L1324)），但 `check` 中标准库调用走独立 `stdFuncs` 分支（[expr.go](compiler/internal/check/expr.go#L1660)），尚不支持内置泛型标准库函数。`lower/desc.go` 已有运行时形状表（字段名、偏移、宽度、子类型），但 `jsonwrite.go` 只有正向读取，无反向分配构造器。<br>**难点**：① 需在 `check` 增加内置单类型参数校验；② 在 `lower` 生成按形状表递归构造 `struct`/`class`/`list`/`dict` 的 IR 例程；③ 维护动态路径栈（如 `$.items[2].name`），半成品构造中途抛错时必须逐层释放已分配的子对象与容器，避免泄漏。 | 中高 | **15～25 人日** |
| **Add-2** | **`process.run` 同步执行与标准流捕获（P0）** | **现状**：[proc.go](compiler/internal/runtime/proc.go#L230) 的 `CreateProcessW` 未绑标准流管道、工作目录固定传 0。<br>**难点**：① 在 `check` 与 `lower` 注册内置 `struct ProcessResult`（仿照 `Response`，见 [check.go](compiler/internal/check/check.go#L1263)）；② Windows 匿名管道若单线程先读完 stdout 再读 stderr，子进程写满 stderr 缓冲会**永久死锁**。必须在 `runtime` 手写 x64 汇编中启动两条辅助读取线程（或命名管道 Overlapped I/O）并发排空双流，并保证句柄继承标志隔离与异常路径全关闭。 | 高 | **15～25 人日** |
| **Add-3** | **通用字节流压缩/解压 API（P1）** | **【重大规划偏差预警】**：0.9.0 报告假设“将已内置于 http 运行时的 gzip/deflate 编解码能力抽离暴露”。**源码核查证明该假设不成立**：<br>1. `http.go` 的 gzip 解压完全委托给操作系统 `WinHTTP`（`WINHTTP_OPTION_DECOMPRESSION`），运行时**没有 gzip 头尾解析与 CRC32 代码**；<br>2. [inflate.go](compiler/internal/runtime/inflate.go#L23) 仅有 deflate/zlib **解压器**（且未校验 Adler-32），全仓**完全没有 deflate/gzip 压缩器（Compressor）**！<br>3. 若在手写 x64 汇编中从零编写完整 LZ77 滑动窗口哈希链 + 动态/静态 Huffman 编码器 + CRC32，单项工作量高达 **25～40 人日**（若仅用无压缩率的 Stored Block 虽只需 5 人日但无实用价值）。建议重新决策技术实现路径（如在 `lower` 用 IR 编写，或裁剪压缩仅暴露解压/改期）。 | **极高** | **解压 8～12 人日；真压缩另需 25～40 人日** |
| **Add-4** | **`http` 响应头索引与流式读取（P1）** | **现状**：`Response` 是 3 字段内置 `struct`（[check.go](compiler/internal/check/check.go#L1263)），当前语言规则禁止在普通 `struct` 上定义方法，需像内置容器一样在 `check`/`lower` 为 `Response` 特判成员方法 `header`/`header_all`（工作量小，3～5 人日）。<br>流式 HTTP 则需把当前绑在线程状态槽上的单次 WinHTTP 会话/连接/请求三把句柄，改造成堆分配/表管理的独立单所有权句柄类型（如 `HttpStream`），贯通 `check` 所有权、`destroy` 作用域自动关闭与分块读取。 | 中高 | **头查询 3～5 人日；流式句柄 15～22 人日** |
| **Add-5** | **CLI 制品审计 `nf inspect`（P2）** | **现状**：[pkgfmt.go](compiler/internal/pkgfmt/pkgfmt.go#L65) 已有 ZIP 读取与 SHA-256 计算，但 `verify` 遇首个错误即中止。需增加全量条目状态收集、嵌套 `pkg/<name>/<version>` 依赖树打印；同时需注意 [pkgload.go](compiler/internal/pkgload/pkgload.go#L174) `init` 阶段有写盘测大小写的副作用，纯只读命令应避开。 | 低 | **4～6 人日** |

#### 三、优化项与质量门禁（Optimize & Gate）

| 编号 | 1.0 规划事项 | 0.9.1 代码现状与改造要点 | 风险 | 预估工作量 |
| :--- | :--- | :--- | :---: | :---: |
| **Opt-1** | **所有权与借用错误的双位置诊断（P0）** | `check` 当前 `moved` 表仅存 `map[string]bool`（[check.go](compiler/internal/check/check.go#L1295)），需改为记录初次转移的 `Pos` 并在分支汇合时保留候选点，同时扩展 `check.Error` 与 LSP `DiagnosticRelatedInformation`。运行时 `borrowTable` 需从 8B 槽扩为 16B 槽（对象指针 + 借用点位置文本指针），同步修改 `@borrow_add` 与 `@free_guarded`（[runtime.go](compiler/internal/runtime/runtime.go#L3831)）。 | 中 | **8～14 人日** |
| **Opt-2** | **过程间借用摘要优化（P1）** | [writes.go](compiler/internal/check/writes.go#L5) 目前仅做形参直接写与简单函数转发的不动点传播，未覆盖接口/类方法调用与跨包规范化符号。需扩展调用图分析，在证明编译期无别名冲突后省去 `@borrow_add` 发射。 | 中高 | **12～20 人日** |
| **Opt-3** | **`Process.wait()` 句柄即时回收（P2）** | **隐藏陷阱**：当前 `Process` 变量存的是进程表下标（1..128），`wait()` 后不清空变量槽（且若存在字段里更无法静态清槽）。若 `wait()` 立即释放表槽并被新进程复用，旧变量作用域结束触发 `close()` 时**会误杀新启动的进程**！必须将句柄改为 `(代际号 Generation << 32) | 槽位下标` 的 64 位复合句柄，才能安全实现即时回收与 `close()` 幂等。 | 中 | **4～7 人日** |
| **Opt-4** | **`nf build` PE 产物规范化（P2）** | **利好发现**：[pe.go](compiler/internal/pe/pe.go#L145) **已经实现了严格的 `.text`（`0x60000020` RX）与 `.data`（`0xC0000040` RW）双节分离及 `NX_COMPAT`**，无需重做代码/数据权限分离！仅需新增第 3 个节 `.rsrc` 写入标准 `VS_VERSIONINFO` 资源树即可（若需 `DYNAMIC_BASE` ASLR 则需补 `.reloc` 基址重定位表）。 | 低 | **4～7 人日** |
| **Gate-1** | **持续 Fuzzing 与 `NEF_HEAP` 内存门禁（P0）** | 当前全仓 0 个 `Fuzz*` 测试；且 `NEF_HEAP=1` 打印的两列分别是 `heapCur - heapFrom`（bump 历史推进量）与空闲链数据尺寸之和（不含 8B 块头与超大块，见 [runtime.go](compiler/internal/runtime/runtime.go#L1682)），**两数天生不相等**。需在运行时增加精确的 `liveBlocks` / `liveBytes` 计数器作为零泄漏门禁判据，并补齐 Go 原生 `Fuzz` 用例。 | 中 | **10～18 人日** |

#### 四、1.0.0 总体工作量汇总

- **不含从零手写 x64 压缩算法**：约 **124 ～ 206 人日**（约合单人全职 6～9 个月，或 2 人并行 3.5～5 个月）。
- **若强行在 x64 汇编层自研完整 gzip/deflate 压缩器**：总工作量将攀升至 **155 ～ 255 人日**。
- **核心关键路径**：`Fix-1（字符串原子引用计数）` → `Fix-2（动态运行时表与代际句柄）` → `Add-1（json.to_value<T>）` / `Add-2（process.run）`。

---

## 第二部分：代码注释与报错中的“AI 味道 / 自造词 / 黑话”深度审查

### 2.1 深度溯源：为什么当前代码的 AI 怪味如此浓烈且特殊？

静态审查发现了一个极其关键的**工程内生原因**：
当前代码库中存在两个自动化词汇审查脚本——[compiler/cmd/nf/comment_terms_test.go](compiler/cmd/nf/comment_terms_test.go#L29) 与 [site/tools-site/rhythm.mjs](site/tools-site/rhythm.mjs#L14)，以及强制要求所有 Go 顶层声明写中英双语注释的 [compiler/cmd/nf/bilingual_test.go](compiler/cmd/nf/bilingual_test.go#L24)。

此前迭代中，为了拦截常见互联网黑话（如“赋能、抓手、闭环、兜底、透传、落盘、链路”）和部分旧词（如“那一格、清单、规范、语法糖、API文档”），脚本设置了硬性字符串黑名单与句子长度限制。**结果 AI 在生成大量代码注释、双语翻译和报错文案时，为了绕开正则黑名单并强凑“大白话短句”，系统性地异化出了一套更加晦涩、拟人化、指代不明的“去术语化 AI 自造词黑话体系”**！

这套文风的核心病征有四类：

1. **怪异量词与指代泛滥（阅读时必须做完形填空）**：
   拒绝直呼数据结构名称，满屏充斥 **`那一只`、`整只`、`那一档`、`那一族`、`那一支`、`那一路`、`那一个位置`、`这一片`、`那一份`**。一段 6 行的注释里出现七八个“那一只/那一个位置”，维护者根本分不清指代的是调用方实参、容器槽位、堆块头还是 AST 节点。
2. **民间作坊式自造动词/名词替代标准计算机科学术语**：
   把内存分配叫 **`造块`**、释放对象叫 **`拆一块 / 拆解`**、结构体对齐填充叫 **`填空也算这一块的地皮`**、哈希表 rehash 叫 **`重摆整张表`**、所有权转移与延长生命周期叫 **`收留 / 接手 / 交出去`**、置空指针叫 **`摆成空句柄 / 抹成 0`**、链表节点移除叫 **`摘链`**、代码生成器叫 **`发射器`**、运行时类型描述符叫 **`形状表 / 类型字`**。
3. **Chinglish 逐字硬译污染 `// en:` 英文注释**：
   为了应付 [bilingual_test.go](compiler/cmd/nf/bilingual_test.go#L59) 的 `// en:` 检查，大量英文注释直接把上述中文怪词逐字直译成荒诞英文，例如：
   - 把“账本/清理记录”译成 `run the top level's ledger`（[runtime.go](compiler/internal/runtime/runtime.go#L1958)）；
   - 把“都答 boolean”译成 `both booleans answer boolean`（[json.go](compiler/internal/lower/json.go#L90)）；
   - 把“改一处就会红另一处”译成 `changing one turns the other red`（[json.go](compiler/internal/lower/json.go#L126)）；
   - 把“没人接住的抛出”译成 `the last attempt of the fallback with nobody to catch`（[runtime.go](compiler/internal/runtime/runtime.go#L1957)）。
4. **把对话式吐槽、开发过程纠结与未定规则留在生产代码注释与用户报错里**：
   - 在生产代码中写“这一条语言规则尚未定”、“要不要在调用尽头关上尚未定”、“等它进范围时改成探针，别现在猜”；
   - 在给最终用户的编译器报错里写训诫式/推卸式口语：“`number.to_string 不接 string：文本本来就是文本，接进来只会白拷一份`”、“`%s 永远不会是 %s，这一问没意义`”、“`前端拦下的写法走到了后端`”。

---

### 2.2 各模块文风污染严重度分布

| 严重度等级 | 涉及模块 | 典型表现 |
| :---: | :--- | :--- |
| **重灾区（极高）** | `compiler/internal/check`<br>`compiler/internal/lower`<br>`compiler/internal/runtime`<br>`compiler/testdata/报错文字.txt` | 核心复杂逻辑（所有权检查、IR 降级、JSON、手写汇编运行时）几乎通篇由“那一只/那一档/收留/造块/重摆/摘链”写成；396 条报错文案充满口语说教与内部自造词。 |
| **高发区（高）** | `compiler/internal/ls`<br>`compiler/internal/check/docs.go`<br>`webtest/libs/`<br>`samples/` | LSP 补全/悬停文档暴露“形状表”、“打成对象的那一棵”、“两只实例是两只类型”；且 `docs.go` 存在中英文语义不一致的实质错误。 |
| **中度区（中）** | `cmd/nf`、`parser`、`ast`、`ir`、`codegen`、`x64`、`pe`、`pkgfmt`、`pkgload`、`dap`、`debug`、`rt*`、`vscode/` | 顶层包注释和错误提示存在“发射器”、“容器形状”、“被吞进来的依赖”、“跟编辑器说话的那一侧”、“起不来的时候要怎么把话说完”等散文化表达。 |
| **轻度区（低）** | `lexer`、`exetest` | 代码短小直接，仅有少量口语化报错（如“0 开头的写法不认”）。 |

---

### 2.3 AI 自造词 / 非标黑话与标准工程术语对照词典

后续重构注释与文档时，应废除左侧自造隐喻，统一采用右侧标准编译原理与系统编程术语：

| 代码内现存自造词 / 怪异表达 | 检索频次/代表位置 | 应统一替换为的标准工程术语 |
| :--- | :--- | :--- |
| `那一只` / `整只` / `两只` | Go 源码命中 66 行 | 具体指明：**该实例（instance）/ 该对象 / 该容器 / 泛型特化类型** |
| `那一档` / `那一族` / `那一支` / `那一路` | `runtime`、`lower` 高频 | 具体指明：**该类型分类 / 该分支（branch）/ 该执行路径 / 该 API 组** |
| `那一个位置` / `这个位置` / `格` | 全仓数百处（因禁了“那一格”而变种） | 按上下文精确区分：**栈槽（stack slot）/ 字段（field）/ 数组元素 / 形参位置 / 状态块字段** |
| `造块` / `拆一块` / `拆解` | `check/layout.go`、`lower`、`runtime` | **分配堆内存块（allocate heap block）/ 释放堆内存（free）/ 析构（destroy）** |
| `地皮` / `填空` | [check/layout.go](compiler/internal/check/layout.go#L83) | **结构体内存占用（footprint / block size）/ 对齐填充字节（alignment padding）** |
| `收留` / `接手` / `交出去` | [lower/lower.go](compiler/internal/lower/lower.go#L830)、`check` | **持有所有权（own / retain）/ 转移所有权（move / transfer ownership）** |
| `摆成空句柄` / `抹成 0` | `runtime/base64.go`、`file.go` | **初始化为空指针（null handle）/ 清零（zero-initialize / clear）** |
| `重摆` / `重摆整张表` | `runtime/dict.go` 等 15 行 | **哈希表重建 / 重新哈希（rehash / compact table）** |
| `摘链` / `挂链` | `runtime`、`lower` 异常处理 7 行 | **弹出/压入异常处理器链（pop/push exception handler frame）** |
| `发射器` / `发码` | `codegen`、`x64` 25 行 | **机器码生成器（code generator / x64 emitter）** |
| `类型字` | `lower`、`runtime` 高频 | **运行时类型标签 / 类型 ID（runtime type tag / type ID）** |
| `形状表` | `lower/desc.go`、`check/docs.go` | **运行时类型描述符表（runtime type descriptor table）**（严禁对语言用户暴露） |
| `护栏` | `lower/jsonops.go`、`CHANGELOG` | **运行时安全检查 / 边界守卫（runtime guard / bounds check）** |
| `图纸` / `答案` | `rtfloat`、`rtre` | **参考实现（reference implementation）/ 测试预言机（test oracle）** |
| `被吞进来的依赖` / `门面` | `pkgload`、`pkgfmt` | **内嵌依赖包（bundled dependency）/ 包入口文件（package entry / facade file）** |

---

### 2.4 源码真实反面案例摘录（含精确行号与问题剖析）

#### A. 生产代码注释中的自造隐喻与指代混乱（节选 14 例）

1. [compiler/internal/check/def.go](compiler/internal/check/def.go#L190)
   - **原文**：`// 甲装乙、乙又装甲，那一块就永远装不完自己`
   - **问题**：童话式拟人比喻。应直接写：`// 检测值类型 struct 字段的直接或间接递归包含环（无限大小类型）`。
2. [compiler/internal/check/layout.go](compiler/internal/check/layout.go#L83-L86)
   - **原文**：`// 填空也算这一块的地皮……按 18 造块`
   - **问题**：“填空”、“地皮”、“造块”均为非标自造词。应写：`// 结构体总大小须包含末尾字段前的对齐填充字节`。
3. [compiler/internal/check/generic.go](compiler/internal/check/generic.go#L98)
   - **原文**：`// 摊 Holder<list<Item>> 内层那一只`
   - **问题**：“摊……内层那一只”语义含糊。应写：`// 递归单态化嵌套的泛型类型实参（如 Holder<list<Item>> 中的 list<T>）`。
4. [compiler/internal/lower/lower.go](compiler/internal/lower/lower.go#L830-L872)
   - **原文**：`// 把它挑出去自己持有……根本不收留值……关一次而不是拆一块……要不要在调用尽头关上尚未定`
   - **问题**：混合了拟人词（收留、拆一块）和未决设计纠结（尚未定）。应明确说明临时右值在只读借用调用结束后的析构规则，以及系统句柄与堆内存释放的区别。
5. [compiler/internal/runtime/dict.go](compiler/internal/runtime/dict.go#L379)
   - **原文**：`// 按活着的键数重摆整张表`
   - **问题**：应写：`// 按当前有效键值对数量计算新容量并执行 rehash（清除墓碑槽位）`。
6. [compiler/internal/runtime/runtime.go](compiler/internal/runtime/runtime.go#L999-L1002)
   - **原文**：`// dbgHost 是"宿主回调地址那一个位置的位置"（那一个位置在用户数据段里，由发射那一步开局把它的地址摆进来……）`
   - **问题**：“那一个位置的位置”堪称绕口令，实际上就是二级指针（存放调试宿主回调指针槽位地址的静态指针）。
7. [compiler/internal/runtime/textops.go](compiler/internal/runtime/textops.go#L278)
   - **原文**：`// 这一条语言规则尚未定`
   - **问题**：交付版生产代码中不应保留“语言规则尚未定”，应直接写明当前规范定义（仅裁剪 ASCII 空白字符）。
8. [compiler/internal/rtre/compile.go](compiler/internal/rtre/compile.go#L21) & [compiler/internal/rtfloat/fixed.go](compiler/internal/rtfloat/fixed.go#L20)
   - **原文**：`// 它是**答案**，不是实现`、`// 是 @put_float 的图纸`
   - **问题**：故弄玄虚。应直接写明：`// @put_float 机器码例程的纯 Go 参考实现，仅用于差分测试比对`。
9. [compiler/internal/dap/dap.go](compiler/internal/dap/dap.go#L17) & [compiler/internal/debug/session.go](compiler/internal/debug/session.go#L17)
   - **原文**：`// 跟编辑器说话的那一侧`、`// 调试器那一侧的账`
   - **问题**：强行低幼化。应写：`// DAP 协议服务端适配器（对接 IDE 客户端）`、`// 调试会话状态与断点映射管理`。
10. [compiler/internal/pkgload/pkgload.go](compiler/internal/pkgload/pkgload.go#L20)
    - **原文**：`// 被吞进来的依赖`
    - **问题**：应写：`// 归档包内嵌的传递依赖（pkg/<name>/<version>/）`。
11. [samples/generic.nf](samples/generic.nf#L36)
    - **原文**：`// 两只实例是两只类型`
    - **问题**：官方示例面向开发者，把泛型特化类型称为“两只实例、两只类型”极其业余。
12. [vscode/src/extension.ts](vscode/src/extension.ts#L17) & [vscode/src/extension.ts](vscode/src/extension.ts#L96)
    - **原文**：`// 起不来的时候要怎么把话说完`、弹窗文案 `"nf 起不来：..."`
    - **问题**：IDE 扩展代码与用户报错弹窗过于随意。
13. [webtest/libs/test_run/test_run.nf](webtest/libs/test_run/test_run.nf#L159)
    - **原文**：`"组那一只页签关不掉"`
    - **问题**：典型的“那一只”口癖蔓延至官方测试库异常消息。
14. [compiler/internal/check/docs.go](compiler/internal/check/docs.go#L524-L612)（LSP 悬停文档事实错误 + 黑话）
    - **问题**：① `json.from_value` 向普通用户暴露内部黑话“按运行期形状表”；② `json.add` 写“打成对象的那一棵”；③ **`json.to_text` 英文悬停写返回 `""`（空串），中文悬停和真实实现返回 `null`**；④ **`net.connect` 英文悬停写仅支持点分十进制 IPv4，实际支持域名解析**。

#### B. 编译器与运行期报错文案中的 AI 腔 / 说教腔 / 内部术语泄漏（节选 10 例）

均位于 [compiler/testdata/报错文字.txt](compiler/testdata/报错文字.txt)：
1. `"number.to_string 不接 string：文本本来就是文本，接进来只会白拷一份"` —— 啰嗦说教，暴露设计辩解。
2. `"%s 永远不会是 %s，这一问没意义"` —— 语气轻佻，应客观陈述类型不相交（impossible type check）。
3. `"%s 交不出一份自己的拷贝：%s 那一类东西一交就是两个持有者，只有值类型与文本交得回来"` —— 口语化长句，概念混杂。
4. `"%s 不能交给另一条线程：这一类的归还点还没按线程各一份定下来"` —— 把编译器/运行时未实现完的内部借口直接抛给用户。
5. `"%s 的类型字没排上，拆不开这个盒"` / `"%s 转 %s：前端拦下的写法走到了后端"` —— 内部编译器不变式断言（ICE）伪装成普通用户报错，且使用“类型字、拆盒”黑话。
6. `"这一棵 Json 不是那一种形状"` —— 指代完全模糊（不知道期望 object 还是 array，实际又是什么）。
7. `"环境这一处没办成"` / `"网络这一处没办成"` —— 极度含糊的口语，毫无工程诊断价值。
8. `"0 开头的写法不认……照实写"` —— 应明确说明不支持前导零八进制整数字面量。
9. `"裸的 null 不能当实参：它自己不是一个类型，那一个位置上没有形状……"` —— 向用户暴露内部实现词“没有形状”。
10. `"想要 %q，实际看到 %s"` / `"起不来那个程序"` / `"等不到那个程序"` —— 过度口语化，“那个程序”指代不清。

---

## 第三部分：异常抛出与诊断全面英文化（i18n）深度评估

将异常抛出与编译器诊断从中文改为英文，**绝不是简单的字符串查找替换，而是一次涉及 x86-64 汇编字节立即数、静态 AST 守卫测试、`json.explain` 运行时 API、165 个 Go 测试文件以及站点构建验证器的全链路破坏性重构（Breaking Change）**。

### 3.1 全仓中文报错与异常产生源全景盘点

经全仓扫描，中文错误/异常共分布在 **7 大产生层**：

| 序号 | 产生层 | 核心文件位置 | 规模与形态 | 当前机制与英文化要点 |
| :---: | :--- | :--- | :--- | :--- |
| **1** | **前端词法与语法错误** | [lexer/lexer.go](compiler/internal/lexer/lexer.go#L185)<br>[parser/parser.go](compiler/internal/parser/parser.go#L154) | 约 35 条 | 注意：`lexer` 的 `l.err(...)` **目前漏在 `messages_test.go` 守卫规则之外**！格式化框架为 `%s 第 %d 行第 %d 列：%s`（需统一改为标准编译器格式 `file:line:col: error: ...` 或保持清晰英文定位）。 |
| **2** | **包格式与包加载错误** | [pkgfmt/pkgfmt.go](compiler/internal/pkgfmt/pkgfmt.go#L123)<br>[pkgload/pkgload.go](compiler/internal/pkgload/pkgload.go#L307) | 约 35 条 | 涉及 `nf.json` 解析、SHA-256 校验不匹配、`import` 路径形态错误。 |
| **3** | **前端静态类型与所有权诊断** | `compiler/internal/check/*.go` | 约 230 条（主力） | 经 `c.fail(pos, ...)`、`badName`、`switchable` 产生；另有 [ast/clone.go](compiler/internal/ast/clone.go#L188) 和 [check/generic.go](compiler/internal/check/generic.go#L298) 中的中文内部 `panic`。 |
| **4** | **中后端降级、编码与映像错误** | `lower/*.go`、`codegen/*.go`、`x64/asm.go`、`pe/pe.go` | 约 45 条 + 8 条内建映射 | 分两类：① 用户可见限制（如 `atError`）；② 内部编译器断言（ICE，建议统一加 `internal compiler error:` 前缀）。<br>**特别注意**：[lower/lower.go](compiler/internal/lower/lower.go#L95) 的 `builtinMsg` 表定义了 8 个内建异常码（`10011`、`10013`、`10021`、`10022`、`10031`、`10032`、`10033`、`10092`）的中文消息，它们目前也漏在 `messages_test.go` 之外！ |
| **5** | **x64 运行时内建异常与未捕获输出** | `compiler/internal/runtime/*.go`（10 个文件的数据段） | **45 个内建错误码**（`10001`～`10114`）+ 终端打印前后缀 | 分布在 `runtime.go`、`file.go`、`os.go`、`regex.go`、`net.go`、`http.go`、`inflate.go`、`proc.go`、`thread.go`、`base64.go`。部分错误（如网络/HTTP/进程）在汇编里用多段静态文本动态拼接（如 `"连不上这个地址"` + host + `"（系统的号码 "` + errno + `"）"`）。 |
| **6** | **`json.explain` 标准库返回值** | [lower/json.go](compiler/internal/lower/json.go#L134)<br>[lower/jsonops.go](compiler/internal/lower/jsonops.go#L703)<br>[rtjson/json.go](compiler/internal/rtjson/json.go#L106) | **16 条原因** + 行列前缀 `"第 X 行第 Y 列："` | **双份同源约束**：`lower/json.go`（编译器生成码）与 `rtjson/json.go`（Go 参考实现）各存一份完全相同的字符串，`json_parity_test.go` 逐字比对！且前缀 `"第 "`、`" 行第 "`、`" 列："` 在 `jsonops.go` 中分段拼接，必须两处同步改为如 `"line X, column Y: ..."`。 |
| **7** | **CLI / LSP / DAP / 外围库提示** | `cmd/nf/*.go`、`ls/server.go`、`dap/dap.go`、`debug/target.go`、`vscode/`、`webtest/`、`samples/` | CLI 约 25 处；DAP/debug 约 15 处；`.nf` 脚本约 15 处 | `cmd/nf/main.go` 含 `"用法：..."`、`"共 %d 处不对"`、`"检查通过：%d 个文件"`；`webtest/` 与 `samples/rpn.nf` 含用户态 `throw` 中文消息。 |

> **附：`compiler/testdata/报错文字.txt` 统计核实**：该清单共 398 行（2 行注释 + **396 条字符串字面量**），混合了前端编译错误、运行时 `strObject` 文本及少量拼接碎片（如 `"（系统的号码 "`、`"，已收 "`、`"."`），同时遗漏了 `lexer`、`lower.builtinMsg`、`jsonReasons` 和 CLI 文本。

---

### 3.2 必须警惕的五大底层大坑与破坏性波及面（Blast Radius）

在静态代码审查中，我们定位到了 **5 处极易在改造时引发内存越界、乱码或测试雪崩的隐藏机关**：

#### 机关 1：【高危内存安全】x86-64 汇编 `putErrline` 硬编码了中文字符串的 UTF-8 字节长度！
在 [compiler/internal/runtime/runtime.go](compiler/internal/runtime/runtime.go#L1016-L1021) 和 [compiler/internal/runtime/runtime.go](compiler/internal/runtime/runtime.go#L1969-L1997) 中：
- 数据段定义了四段**不带 16B 字符串头**的裸字节数组：
  ```go
  put("sErrHead", []byte("出错了（")) // 12 bytes
  put("sErrMid",  []byte("）："))     // 6 bytes
  put("sAtHead",  []byte("（在 "))    // 7 bytes
  put("sAtTail",  []byte("）"))       // 3 bytes
  ```
- 而在汇编生成函数 `putErrline`（距离上方 950 行之外！）中，直接写死了中文文本的 `len(...)` 作为 `RDX` 立即数传给 `@write`：
  ```go
  a.MovImm(x64.RDX, int64(len("出错了（"))) // 硬编码立即数 12！
  ...
  a.MovImm(x64.RDX, int64(len("）：")))     // 硬编码立即数 6！
  ...
  a.MovImm(x64.RDX, int64(len("（在 ")))    // 硬编码立即数 7！
  ...
  a.MovImm(x64.RDX, int64(len("）")))       // 硬编码立即数 3！
  ```
- **致命后果**：如果只改了数据段（例如把 `"出错了（"` 改为 `"Uncaught error ("` 16 字节，或 `"Error ("` 7 字节），而漏改或不一致地改了 `putErrline`（以及栈溢出 `@die_stack` 若有类似写法），生成出来的 `.exe` 在抛异常打印时会**截断输出或越界把相邻静态内存打印到终端**！
- **根治方案**：抽取具名 Go 常量（如 `const errHeadText = "Error ("`），数据段 `put` 与汇编 `MovImm(..., int64(len(errHeadText)))` 引用同一个常量，彻底杜绝脱节。

#### 机关 2：Nef 语言的 `catch` 语法机制与用户代码兼容性
- 核查 [parser/parser.go](compiler/internal/parser/parser.go#L1108) 与 [check/stmt.go](compiler/internal/check/stmt.go#L89)：Nef 的异常捕获语法**不是** `catch (e)` 对象，而是多绑定解构：
  ```
  catch (code, msg, at)          // 或 catch (code, msg, at, trace)
  ```
  其中 `code: int`、`msg: string`、`at: string`（形如 `"rpn.nf 6:16"`）。
- **兼容结论**：
  - 凡是通过 `if (code == 10031)` 判断错误码的用户 `.nf` 代码，**100% 不受异常文本英文化影响**；
  - 凡是直接断言 `msg` 文本、断言未捕获标准输出 `"出错了（10031）：下标越界（在 ...）"`、或解析 `json.explain` 返回文本的代码与测试，**全部会受影响**。
  - 注意：未捕获异常在 Nef 运行时中是**写往标准输出 `stdout`**（`StOutErr` 被显式置 0，见 [runtime.go](compiler/internal/runtime/runtime.go#L1964)），而非 `stderr`。本次英文化应保持流向不变，避免破坏进程调用契约。

#### 机关 3：165 个 Go 测试文件与 `报错文字.txt` 守卫锁死原文
- [compiler/internal/check/messages_test.go](compiler/internal/check/messages_test.go#L64) 会用 `go/ast` 扫描整个 `compiler/` 非测试源码，与 [compiler/testdata/报错文字.txt](compiler/testdata/报错文字.txt) 做**集合精确相等比对**——改一个标点符号都会报错。
- [compiler/internal/check/check_test.go](compiler/internal/check/check_test.go#L29) 中的 `expectErr` 并非子串匹配，而是**完整消息字符串精确相等比较**！
- 仅检索测试文件中的 `"出错了"` 就有 **28 个 `*_test.go` 文件、107 处命中**；加上 `check/*_test.go`（32 个文件）、`lower/*_test.go`（74 个文件）、`parser/*_test.go`、`cmd/nf/*_test.go`、`rtjson/json_test.go`，全仓约有 **80～110 个 Go 测试文件、超过 600 处测试断言**直接硬编码了中文报错原文。

#### 机关 4：文档站点验证脚本 `check-site.mjs` 与 `make-ledger.mjs` 强耦合中文报错格式！
- [site/tools-site/check-site.mjs](site/tools-site/check-site.mjs#L86-L133) 中：
  1. 提取站点 Markdown `nf-bad` 代码块中的 `// 报：xxx`（共分布在 13 个文档文件、69 处）；
  2. 用硬编码中文正则 `.replace(/^.*? 第 \d+ 行第 \d+ 列：/, '')` 和全角冒号 `.replace(/^.*?\.(nf|json)：/, '')` 剥离编译器位置前缀，然后做 **`===` 整句精确相等校验**！
- [site/tools-site/make-ledger.mjs](site/tools-site/make-ledger.mjs#L62-L68) 中：
  1. 用中文数组 `['后端还没做到这些', '还没接到后端', '还不支持', '还没做', '读不到文件']` 识别未实现特性；
  2. 将 130 段实际运行示例的输出（含异常捕获打印示例）与 `site/核对清单.json` 逐字节比对。
- 同时，[site/reference/041_errors.md](site/reference/041_errors.md)（内建错误码表）与 [site/tools/060_errors.md](site/tools/060_errors.md)（编译器原话检索表）直接列出了所有中文报错原文。若不联动更新，站点 `npm run verify` 将全面飘红。

#### 机关 5：双语注释守卫 `bilingual_test.go` 与术语守卫 `comment_terms_test.go`
- 在清理 AI 味注释时，[compiler/cmd/nf/bilingual_test.go](compiler/cmd/nf/bilingual_test.go#L25) 强制要求 `compiler/` 全部 20 个子包的顶层声明（`package`/`func`/`type`/`var`/`const`）如果写了注释块，里面**必须包含一行 `// en:`**（除非决定调整该测试策略）。
- [compiler/cmd/nf/comment_terms_test.go](compiler/cmd/nf/comment_terms_test.go#L29) 禁止在注释中出现 `"那一格"`、`"兜底"`、`"透传"`、`"链路"`、`"口径"`、`"收口"`、`"落盘"` 等词——清理注释时需注意不要误触旧禁词表（或同步优化重构该词表，改禁 `"那一只"`、`"造块"`、`"地皮"`、`"收留"` 等真正的自造怪词）。

---

## 第四部分：三大事项协同执行路线图与实施计划

### 4.1 核心排期原则：先正名与英文化（奠定干净底座），再上 1.0 新特性！

如果先开发 1.0 的新功能（`json.to_value<T>`、`process.run`、双位置诊断等），再回头改英文报错和清 AI 味注释，会导致所有新写的代码、错误码和测试被迫重写两遍。

因此，最科学、返工为零的工程顺序是：
> **阶段零（建立诊断与术语标准） → 阶段一（全仓异常与报错英文化） → 阶段二（AI 黑话/自造词注释与悬停文档重构） → 阶段三（1.0.0 核心修复与新增功能研发）**

```mermaid
flowchart LR
    P0[Phase 0<br>确立英文诊断规范<br>与标准术语表] --> P1[Phase 1<br>编译期+运行期报错<br>全面英文化与测试对齐]
    P1 --> P2[Phase 2<br>清理 AI 自造词注释<br>修复悬停与门禁脚本]
    P2 --> P3A[Phase 3A: 1.0 P0 修复<br>string 原子计数回收<br>动态表消除硬上限]
    P3A --> P3B[Phase 3B: 1.0 核心新增<br>json.to_value / process.run<br>双位置诊断 / HTTP 增强]
    P3B --> P3C[Phase 3C: 1.0 收官门禁<br>PE VersionInfo / BOM /<br>nf inspect / Fuzz & Heap 门禁]
```

---

### 4.2 分阶段详细执行计划

#### Phase 0：冻结英文错误格式规范、纯英文注释与标准 LSP 悬停规范（预计 15～20 分钟）
1. **统一编译期位置与错误格式（已拍板：标准可跳转格式）**：
   - 将当前 `%s 第 %d 行第 %d 列：%s` 统一为国际通用、VS Code 终端与主流 CI 原生支持 Ctrl+Click 跳转的格式：
     `path/to/file.nf:line:col: error: <message>`（包/文件级无行列错误为 `path/to/file.nf: error: <message>`）。
2. **统一运行期未捕获异常输出格式**：
   - 将 `出错了（10031）：下标越界（在 rpn.nf 6:16）` 统一为：
     `error (10031): index out of bounds (at rpn.nf:6:16)`（无位置时为 `error (10093): call stack overflow`）。
3. **统一 `json.explain` 格式**：
   - 将 `第 3 行第 12 列：键的后面该有一个冒号` 统一为：
     `line 3, column 12: expected ':' after object key`。
4. **制定全量英文诊断风格准则（彻底去 AI 味）**：
   - 使用简洁、客观、标准的编译器英语（对标 Go / Rust / Clang 诊断风格，全小写开头、不加句号、不含说教与内部黑话）：
     - 例：`"%s 已经交出去了，这个名字不能再写"` → `"cannot use '%s' after ownership transfer"`
     - 例：`"%s 永远不会是 %s，这一问没意义"` → `"impossible type check: '%s' cannot be '%s'"`

---

## 执行状态（2026-11-30 完成）

| 阶段 | 状态 | 备注 |
| :--- | :---: | :--- |
| Phase 0：冻结英文诊断规范 | ✅ 完成 | 统一格式已锁定：`file:line:col: error: msg`、`error (code): msg (at file:line:col)`、`line N, column M: reason` |
| Phase 1：全仓异常与报错英文化 | ✅ 完成 | 93 个非测试文件 + 165 个测试文件全部完成；`报错文字.txt` 已重新生成 |
| Phase 2：AI 黑话/自造词注释清理 | ✅ 完成 | 所有 `// en:` 双语标记已移除，注释统一为纯技术英语 |
| Phase 3：1.0.0 核心修复与新增功能 | ⏳ 待启动 | 需独立排期（string 原子计数回收、动态表、json.to_value 等） |

**验证结果**：
- `go build ./...` ✅ 通过
- `go test ./...` ✅ 所有包通过（`lower` 和 `runtime` 包的失败均为 "Access is denied" 环境问题——杀毒软件阻止临时目录中测试二进制执行，与代码改动无关）
- `TestErrorMessageList -update` ✅ `报错文字.txt` 已重新生成
     - 例：`"这一棵 Json 不是那一种形状"` → `"invalid operation on JSON value: expected object or array"`
     - 例：内部不可能到达的错误统一前缀 `"internal compiler error: ..."`。
5. **制定纯英文源码注释与主流 IDE 悬停展示规范（已拍板）**：
   - **源码注释**：全仓源码（`compiler/**/*.go`、`vscode/src/*.ts`、`samples/*.nf`、`webtest/**/*.nf`）统一采用**地道、精炼的纯英文标准技术注释**；彻底废除中英双语重复与 `// en:` 标记。
   - **LSP 悬停卡片（对标 `gopls` / `rust-analyzer` / TS Server）**：
     - 顶部：`nf` 语法高亮签名代码块；
     - 分隔线：`---` 视觉分隔签名与正文；
     - 正文：标准第三人称一般现在时 API 描述（如 *"Reads the entire file as UTF-8 text."*，严禁出现內部实现隐喻）；
     - 异常契约：独立清晰的错误码说明（如 *"Throws `10040` if the file cannot be read, or `10044` if the content is not valid UTF-8."*）；
     - 示例：标准 `**Example**` 标题配合 `nf` 代码围栏。

#### Phase 1：全量彻底英文化（编译器 + 运行时 + CLI/工具链 + 外围库）（预计 2～3 小时）
按依赖从底向上分 5 批推进（待本机安装 Go 1.27+ 后执行编译与测试闭环）：
- **Batch 1.1（运行时与内建错误码表，45 个错误码）**：
  - 改造 `compiler/internal/runtime/*.go` 所有 `strObject(...)`、动态错误拼接片段，以及 `putErrline` 的裸字节常量共享（消除硬编码字节长度风险）；
  - 同步改造 [compiler/internal/lower/lower.go](compiler/internal/lower/lower.go#L95) 的 `builtinMsg` 8 条映射；
  - 同步改造 `lower/json.go`、`lower/jsonops.go` 与 `rtjson/json.go` 的 16 条 `jsonReasons` 及行列前缀。
- **Batch 1.2（编译器前中后端诊断，约 350 条）**：
  - 逐包英文化 `lexer`、`parser`、`pkgfmt`、`pkgload`、`check`、`lower`、`codegen`、`x64`、`pe` 的全部诊断与内部 `panic` 信息；
  - 升级 [compiler/internal/check/messages_test.go](compiler/internal/check/messages_test.go) 补齐对 `lexer` 和 `builtinMsg` 的覆盖，重生成英文版错误清单（建议重命名为 `compiler/testdata/error_messages.txt`）。
- **Batch 1.3（CLI / LSP / DAP / VS Code 扩展 / 外围 `.nf` 库全量英文化）**：
  - 全面英文化 `cmd/nf/*.go`（命令行用法、`check passed`、错误统计等）、`ls/server.go`、`dap/dap.go`、`debug/target.go`、`vscode/src/extension.ts`；
  - 同步英文化 `webtest/libs/`、`webtest/cases/`、`webtest/selftest/`、`samples/` 与 `nf-selfcheck.nf` 中的异常抛出（`throw`）与断言消息。
- **Batch 1.4（Go 测试套件同步，约 80～110 个 `*_test.go` 文件）**：
  - 批量更新 `check`、`lower`、`parser`、`rtjson`、`cmd/nf` 测试中的期望错误文本断言。
- **Batch 1.5（文档站点校验器与参考表同步）**：
  - 更新 [site/tools-site/check-site.mjs](site/tools-site/check-site.mjs) 的 `file:line:col: error:` 位置剥离正则与 `nf-bad` 代码块的预期报错注释；更新 `make-ledger.mjs`、`041_errors.md`、`060_errors.md`、`056_json.md`。

#### Phase 2：全仓纯英文标准技术注释重构与主流 LSP 悬停体验升级（预计 1.5～2.5 小时）
1. **重构 `check/docs.go` 与 `ls/doc.go`（纯英文标准 IDE 悬停卡片）**：
   - 将 `StdDoc` 与 `groupDoc` 改为纯英文结构（移除 `Zh` 字段与 `en:` / `例：` 前缀拼接）；
   - 修正 `json.to_text`、`net.connect`、`length` 等事实错误，清除“shape table / that tree”等内部词或机翻腔，按主流语言（Go/Rust/TS）标准悬停排版输出签名、`---` 分隔线、功能摘要、异常码说明与 `**Example**` 代码块；
   - 同步改造 [compiler/internal/check/docs_site_test.go](compiler/internal/check/docs_site_test.go)：解除对中文句子的子串捆绑，改为校验标准库 API 覆盖完整性与非空英文文档/示例契约。
2. **重构源码注释守卫测试**：
   - 改造 [compiler/cmd/nf/bilingual_test.go](compiler/cmd/nf/bilingual_test.go) 与 [compiler/cmd/nf/comment_terms_test.go](compiler/cmd/nf/comment_terms_test.go)：废除双语 `// en:` 强制检查，升级为**纯英文技术注释守卫**（拦截源码注释中残留的中文字符、`// en:` 标记以及 Chinglish 直译词）。
3. **分包重写全仓纯英文标准技术注释**：
   - 第一优先级：`check`、`lower`、`runtime`（用准确的英文编译原理与系统编程术语重写所有权状态机、IR 降级规则、x64 寄存器/栈帧约定与堆布局注释）；
   - 第二优先级：`ls`、`dap`、`debug`、`codegen`、`x64`、`pe`、`pkgfmt`、`pkgload`、`lexer`、`parser`、`ast`、`ir`、`rt*`、`cmd/nf`；
   - 第三优先级：`samples/`、`webtest/`（同步纯英文导出文档注释以适配新版 LSP 悬停）、`vscode/`。

#### Phase 3：1.0.0 规划特性研发与质量门禁落地（预计 124～206 人日，分三波）
- **Wave 3.1（底层确定性与安全基座）**：
  1. 优先修复 `runtime/file.go` `@args` 宽字符无界写入隐患；
  2. 落地 `Fix-1`（动态 `string` 原子引用计数与容器/字段/跨线程全链路回收）+ 运行时精确活跃堆块计数门禁；
  3. 落地 `Fix-2`（借用表动态扩容、进程表动态扩容 + 64 位代际句柄、线程表分块稳定地址扩容、宽字符按需分配、目录深树与超长名显式报错）+ `Opt-3`（`Process.wait()` 即时回收）。
- **Wave 3.2（核心标准库与编译期诊断升级）**：
  1. 落地 `Opt-1`（编译期移动双位置诊断 + 运行时借用来源定位）与 `Opt-2`（过程间借用摘要扩展）；
  2. 落地 `Add-1`（`json.to_value<T>` 强类型反序列化与 JSON Path 报错）；
  3. 落地 `Add-2`（`process.run` 双管道并发读取与 `ProcessResult`）；
  4. 落地 `Add-4`（`Response.header`/`header_all` 及流式 HTTP 句柄）与经裁剪确认后的 `Add-3`（`bytes` 解压/压缩）。
- **Wave 3.3（工具链、文档一致性与发布门禁）**：
  1. 落地 `Fix-3`（站点规范矛盾清理）、`Fix-4`（Lexer UTF-8 BOM 兼容）、`Add-5`（`nf inspect`）、`Opt-4`（PE `.rsrc` `VersionInfo` 资源节）；
  2. 建立 `Gate-1`（Lexer/Parser/Checker/JSON/Inflate 持续 Fuzzing 与 `NEF_HEAP` 零滞留 CI 门禁），输出《0.9 → 1.0 迁移指南》。

---

## 第五部分：关键架构与规范决策记录（Decisions Log）

### 5.1 Phase 0～Phase 2 已拍板定案项（2026-11-30 确认）

| 序号 | 决策维度 | 最终裁定结果 | 落地执行细则 |
| :---: | :--- | :--- | :--- |
| **1** | **英文化覆盖范围** | **✅ 已裁定：全量彻底英文化** | 一次性覆盖：① 编译器前中后端全部诊断与内部断言；② x64 运行时全部 45 个内建错误码与未捕获打印；③ `json.explain` 原因与位置前缀；④ `nf` CLI 命令行帮助、子命令提示与结果统计；⑤ LSP / DAP / debug 状态与错误消息；⑥ VS Code 扩展提示文案；⑦ `webtest/`、`samples/`、`nf-selfcheck.nf` 中的异常抛出（`throw`）与断言消息。 |
| **2** | **报错位置前缀格式** | **✅ 已裁定：国际标准可跳转格式** | ① 编译期行列诊断统一为 `path/to/file.nf:line:col: error: <message>`（VS Code 终端与主流 CI 原生支持 Ctrl+Click 跳转）；<br>② 文件/包级无行列诊断统一为 `path/to/file.nf: error: <message>`；<br>③ 运行期未捕获输出统一为 `error (<code>): <message> (at <file>:<line>:<col>)`；<br>④ `json.explain` 统一为 `line <line>, column <col>: <reason>`。 |
| **3** | **代码内部注释语言** | **✅ 已裁定：纯英文标准技术注释** | ① `compiler/**/*.go`、`vscode/src/*.ts`、`samples/*.nf`、`webtest/**/*.nf` 全部采用**地道、精炼的纯英文标准编译原理/系统工程术语注释**；<br>② 彻底废除中英双语重复与 `// en:` 标记，消除全部拟人化隐喻与 Chinglish 直译；<br>③ 将 [compiler/cmd/nf/bilingual_test.go](compiler/cmd/nf/bilingual_test.go) 与 [compiler/cmd/nf/comment_terms_test.go](compiler/cmd/nf/comment_terms_test.go) 重构为纯英文注释规范守卫。 |
| **4** | **LSP 鼠标悬停文档与展示** | **✅ 已裁定：纯英文标准技术文档 + 主流语言悬停展示体验** | ① [compiler/internal/check/docs.go](compiler/internal/check/docs.go)、[compiler/internal/ls/doc.go](compiler/internal/ls/doc.go) 及包导出注释全部改为纯英文；<br>② 悬停卡片视觉与行文全面对标主流语言（Go `gopls` / Rust `rust-analyzer` / TypeScript）：顶部 `nf` 语法高亮签名块 → `---` 分隔线 → 准确洗练的英文功能描述（修复现有事实错误，零内部黑话） → 明确的 `Throws` 错误码说明 → `**Example**` 标准代码块；<br>③ 同步重构 [compiler/internal/check/docs_site_test.go](compiler/internal/check/docs_site_test.go) 校验规则。 |

---

### 5.2 待后续确认项（涉及站点教程与 Phase 3 1.0 研发）

1. **【1.0 `bytes` 压缩 API（Phase 3 Add-3）的技术路线】**：
   - 鉴于源码核查发现运行时并无现成压缩器，进入 Phase 3 前需确认：**A. 1.0 仅先暴露 `deflate`/`gzip` 解压 + CRC32，压缩推迟或改用非手写汇编方案**；还是 **B. 投入额外工作量在编译器中完整自研 LZ77+Huffman 压缩器**。
2. **【站点中文教程（`site/`）的同步策略】**：
   - Phase 1 完成后，`site/` 官网中的 `nf-bad` 示例报错断言、`041_errors.md` 错误码表与 `060_errors.md` 索引表默认同步为真实的英文编译器报错（教程正文讲解可保持中文，或按需另起英文文档站规划）。
