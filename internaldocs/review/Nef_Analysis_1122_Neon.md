# NEF 语言演进评审：语言核心、编译器优化与工程底座

- **评审日期**：2026-12-22（阶段 1 落地更新：2026-12-23；阶段 2 与阶段 3 离线闭环项落地更新：2026-12-24；`#14` 与 `#16` 增量编译落地与 CI/E2E 全绿验收更新：2026-12-25）
- **文档状态**：演进评审稿（按当前 `main` 源码核对：**阶段 1 全部 8 项已完成；阶段 2 `#7`/`#8` 与 `#V` 已通过 GitHub Actions `windows-latest` 全量 CI/E2E 验收；阶段 3 `#11`、`#12`、`#13`、`#14`、`#16`（模块/文件级增量编译，不含 FFI）已完成并全绿通过，其中 `#11` 的三点采样、CLI 差分与 18 组对照矩阵已按 [资源泄漏规格卡](./resource_leak_spec.md) 落地；阶段 4 `#15` 已按 [阶段 4 规格卡](./phase4_specs.md) 完成——复合类型跨线程移交、`thread.wait_timeout` 与有界通道 `Channel<T>` 已落地，小块空闲链经并发基准判定保持现有全局分档；任务组与协作取消不在本轮规格卡施工范围**）
- **核对依据**：[项目概览](../../README.zh-CN.md)、[设计取舍](../../site/about/064_design.md)、[已知限制](../../site/about/068_limits.md)、[版本与兼容](../../site/about/066_versions.md)、语言与标准库规范、[编译器核心实现](../../compiler/internal/)、历次评审（[12 月 8 日](./Nef_Analysis_1208.md)、[12 月 14 日](./Nef_Analysis_1214.md)、[12 月 18 日](./Nef_Analysis_1218.md)、[v1.1 规格卡](./v1.1_specs.md)、[阶段 2 规格卡](./phase2_specs.md)、[资源泄漏检查规格卡](./resource_leak_spec.md)、[阶段 3 `#14`/`#16` 规格卡](./phase3_14_16_specs.md)）及第三方库样例 [WebTest](../../webtest/README.md)。
- **阅读说明**：文中代码块为用法示例；标明“语法草案”或“命令草案”的片段保留评审期措辞，各项实际落地状态以第 5.2 节状态表为准。

---

## 总纲

NEF 的定位是**一门小而美、低心智负担、显式语义且自带确定性资源管理的通用原生编译语言**。仓库里的 [WebTest](../../webtest/README.md) 只是用它写出的一个第三方自动化测试库样例，NEF 绝不局限于自动化测试。

下一阶段演进守住三条底线：

1. **以减轻用户心智为第一准绳**。宁可接受适度的破坏性变更来统一规则、消除隐式特例，也不为了兼容或追热门特性，把语言叠成多套风格并存的重型工具。
2. **功能可以增，但严控语法与关键字膨胀**。不机械卡死关键字数量，但只有能极大缓解心智、显著提升书写效率的核心概念才配新词；换取利益不大的特性果断舍弃。
3. **短期不做 Linux 迁移，但当前设计必须预留跨平台余地**。先把语言核心、运行时与工具链在 Windows 上打磨定型，所有新增标准库接口与底层分层均不绑死 Windows 专有假设。

全篇按“**定盘星 → 语言核心 → 编译器源码优化 → 工程底座与跨平台预留 → 排期与速查**”五章展开。

---

## 一、定盘星：现状、底色与设计红线

### 1.1 定位与最值得守住的五项底色

NEF 最具吸引力的使用路径是连贯的：从一个可直接运行的单文件起步，随着项目增长自然拆出模块与源码包、跑通测试、核对资源不泄漏，最后编出一个不依赖外部运行库的独立原生程序，拷走即跑——全程不用换语言，也不用重写。

真正构成竞争力的不是某一项孤立语法，而是五项取舍的组合：

1. **编译期单一所有权、无 GC、无生命周期标注**：看赋值、传参与作用域即可判断大部分内存与系统句柄的释放位置；跨包与深层别名冲突由运行期借用表兜底（报错 `10097`）。
2. **强制显式类型标注、不做隐式转换**：读局部代码就能确认类型与接口，利于人工审查与自动化工具分析。
3. **直接生成机器码、单文件直跑、零外部运行库**：源码既能直接运行，也能打成独立可执行文件。
4. **源码包分发、精确版本、离线编译**：`.nfpack` 透明可审计，适合内网交付与长期归档。
5. **值传递线程模型**：无锁、无共享可变内存，从根上避开数据竞争。

对照常见选型：比 Python 多了静态检查与独立部署；比 Go 多了无 GC 的确定性资源释放；比 Rust 省去了生命周期标注的长期心智负担；比 C/C++ 开箱即用得多。

### 1.2 已经落地的能力（不再重复立项）

v1.0.0 交付及[12 月 18 日收尾](./Nef_Analysis_1218.md)已经完成了大量基础建设，下一阶段直接在其上做增量：

- **检查与诊断**：`nf check --format json` 协议已在[v1.1 规格卡](./v1.1_specs.md)中冻结，支持 `related` 关联位置；`--lint` 已支持重复数值 `const` 非阻断警告。
- **IDE 与调试**：`nf lsp` 已补齐跨文件反向依赖刷新与工作区全量索引；`nf dap` 已支持多线程断点与栈帧隔离。
- **标准库现状**：[JSON 库](../../site/stdlib/056_json.md)已有 `json.from_value` 与 `json.to_value<T>`；[时间库](../../site/stdlib/054_time.md)已有 `time.elapsed()` 与 `time.format_utc()`；[控制台](../../site/stdlib/045_console.md)已有 `console.print_error()`；[进程库](../../site/stdlib/053_process.md)的 `process.run` 已支持指定工作目录，并并发排空 stdout/stderr 防管道阻塞。
- **运行时与堆报告**：`NEF_HEAP=1` 已有 8 列堆统计，`stock.nf`/`shapes.nf` 残留已清零；`list.sort_by` 已升级为 $O(N \log N)$ 稳定归并排序。
- **阶段 1 工程基础与无痛提效（2026-12-23 已完成；对应精简表 `#1`–`#6`、`#9`–`#10`）**：
  - 前端语法与规范：`narrow.go` 扩展至 `else`/`||`/卫语句与判空收窄（`#4`）；命名实参 `f(name: val)` 及 LSP 签名/补全（`#3`）；`const string`、`export shared` 废弃警告、`\r` 与科学计数法、`new C(...)` 部分按名初始化、`interface method` 统一、`dict`/`hashset.clear()` 与 `list.contains()`、未捕获异常输出至 `stderr` 及文档对齐（`#5`）；
  - 编译器核心优化：`Facts` 9 个所有权 map 收拢为结构化 `OwnershipPlan`，`Writes` 摘要支持静态纯读叶子函数 `ParamBorrow` 剪枝及 LSP 悬停修改摘要（`#6`）；
   - 工具链与系统 I/O：统一公共 CLI 参数解析与显式 `nf run ... -- ...`（`#1`）；文件级原生 `nf test` 运行器（`#2`，进程隔离、超时强杀、`--filter` 路径/用例名筛选、`--offline`/`--external-only` 分组与文本/JSON 报告）；`nf.json` 工程入口（`entry`/`test_dir`/`compiler`）与 `nf lock` / `nf.lock.json` 轻量校验（`#10`）；跨平台友好的 `process.exec(path, args, timeout_ms)` 与 `file.open_lines` / `FileReader` 逐行流式读取（`#9`）。
- **阶段 2 所有权统一与状态建模（2026-12-24 已实现，对应精简表 `#7`、`#8`，运行期 E2E / `NEF_HEAP=1` 已通过 `windows-latest` CI 验收）**：
  - 单一 `take` 所有权模型（`#7`）：上下文关键字 `take`（0 新增硬关键字）、`1A`/`2A`/`3A` 统一移交规则、`B1`–`B5` 边界与异常安全单次释放、`OwnershipPlan` 扩展与控制流合流/重赋值恢复、删除 `noteThreadEntries` 全程序预扫描、统一 `thread.start` 与标准库容器写入 `take` 签名，并同步 `ls` 签名/补全/格式化/引用与全站 `site/` 文档；
   - 带数据枚举与扩展 `switch`（`#8`）：兼容既有纯整数 `enum`、支持带载荷与泛型枚举（`Option<T>`/`Result<T, E>`）、禁 `tag` 字段名与直接按值自递归、`switch` 穷尽/死分支检查与 `case Ok(take d):` 解构移出、IR `KindTaggedEnum` 按 `tag` 精确销毁与扁平 JSON 严格校验，并补齐无 `.exe` IR 结构断言单测与 `#V` E2E 用例（已通过 CI）。
- **阶段 3 离线闭环工具链、泛型约束、运行时裁剪、JSON 映射与增量编译（2026-12-24～2026-12-25 落地；对应精简表 `#11`、`#12`、`#13`、`#14`、`#16` 增量部分）**：
  - 公共 API 导出与对比（`#11`）：新增 `nf api [--format text|json]` 与 `nf api diff`，完整导出 `take` 参数、默认参数、泛型单接口约束、纯整数/带数据/泛型枚举、类/结构体/接口/类型别名/常量，支持 JSON 快照或 `.nf` 入口间破坏性变更检测（`take` 翻转、参数改名、带数据枚举新增/修改变体、接口加方法等返回退出码 `1`）；
   - 所有权解释与文档静态检查（`#11`）：新增 `nf explain [--symbol] [--line] [--format text|json]`，基于 `check.Facts`/`OwnershipPlan` 生命周期事件输出对象创建、移交、重赋值恢复、借用表剪枝与失效原因；新增 `nf doc [--format text|json]`，用 `lexer`/`parser`/`check` 静态检查 Markdown 文档中的 `nf` / `nf-bad` / `nf-frag` 示例；并沉淀 [resource_leak_spec.md](./resource_leak_spec.md)（三点采样、五类系统句柄三组对照与已知有意保留项清单）。运行期 `NEF_LEAK_REPORT=1` 五类句柄计数、`@leak_sample` T1 采样、`nf test --leak-check` 双进程差分与 JSON `leak` 字段、`tests/leak/` 的 18 组 H0–H5 对照矩阵均已落地并本机实测通过；
  - 单接口泛型约束 `<T:Printable>`（`#13`）：0 新增硬关键字，补齐 AST/Parser/Check 约束接口校验、实例化满足检查（含接口 `base` 继承链）、受约束泛型体声明期提前报错，以及 LSP 成员补全与诊断；
   - `runtime` 按需裁剪（`#12`）：在 `internal/runtime` 记录跨例程 `RefRoutine` 引用，在 `codegen.Emit` 按入口可达性裁剪未用 IR 函数、在 `lower/destroy.go` 按程序实际 `DescKind` 生成句柄/JSON 销毁分支，并在 `codegen/link.go` 按 `@routine` 可达闭包裁剪例程与重映射 PE 导入表；经 `debug/pe` + `internal/pe` 离线解析验证，最小 `hello-world` 程序 `.text` 从 `107,990 B` 缩至 `12,597 B`（保留 `33/245` 个例程）、完整 PE 缩至 `25,600 B`，未用 `winhttp.dll` 与未用系统符号被完全裁剪（文中体积为当时离线实测值，运行期 E2E 已随 `windows-latest` CI 验收）；
   - JSON 字段映射、可选字段、严格枚举与 Schema 导出（`#14`）：词法新增 `@`、AST/Parser 解析通用 `Attr` 节点，首期开放编译期 `@json("wire_name")` / `@json(skip)` / `@json(allow_extra)` 及全量 `check` 校验；`lower` 实现 `jsonDescOf` 隔离序列化与打印/销毁、可空/可选字段（`Option<T>` / `string` 等）缺键或 `null` 解码为 `Option.None` / `null`、纯整数 `enum` 严格成员值校验与 `json.schema<T>()` 编译期折叠；新增 `nf schema <入口.nf> [类型名]` 共用 Draft 2020-12 生成器，并同步更新 [056_json.md](../../site/stdlib/056_json.md)（真 `.exe` 往返 E2E 已通过 CI 验收）；
   - 模块 / 文件级增量编译（`#16`，FFI 本期明确剔除）：新增 `internal/cache` 在工程根目录落盘 `.nf-cache/`（单文件模式默认不落盘，已加入 `.gitignore`），基于规范化内容哈希、直接/传递依赖指纹与编译器版本指纹实现模块级命中与精准失效，缓存损坏自动安全回退全量重编；新增 `--no-cache`（`check`/`build`；`run` 接受该参数但不读缓存）与 `nf clean [dir]`，并通过离线单测、全量编译产物/诊断一致性校验及 CI 冷热耗时基准。

### 1.3 关键字家底与明确不做的红线

对照 [lexer.go](../../compiler/internal/lexer/lexer.go)，NEF 当前的词法规模非常克制：
- **硬关键字 `Keywords`（35 个）**：`let const method struct class interface enum type fn`、`import export shared base this new return`、`as is throw try catch finally`、`if else while for in until switch default break continue`、`true false null`（`from`、`case`、`take` 均采用上下文关键字）。
- **保留内建名 `Reserved`（41 个）**：基础与容器类型、标准库类型（含 `FileReader`、`Channel`）、16 个标准库组名（含 `channel`）及 `length`/`exit`/`args`。

为守住“小而美”与低心智负担，以下特性明确**不做或主动砍掉**：

- **破坏核心定位或已确认不引入**：GC、全局类型推断、隐式类型转换；多重继承、任意宏系统、运算符重载；复合赋值（`+=`、`-=` 等，保持完整显式赋值）。
- **会引发修饰词膨胀或心智割裂，主动砍掉**：
  - `readonly` / `let readonly`（会引发 C++ `const` 式的病毒式传染，让传参规则膨胀成五套组合；文档上把“只读借用”正名为“借用”即可，是否修改参数可由编译器已有分析在编辑器悬停展示）；
  - `requires`/`ensures` 契约语法、`capabilities` 权限声明语法、`move` 移动捕获闭包、专用 `test` 关键字、`drop` 关键字；
  - 不将 `Option`/`Result` 塞进 `Reserved` 保留名，也不在标准库中强推，避免语言分裂成 `null` + `Option` + `Result` + `throw` 四套错误处理混战。
- **先暂缓，等真实需求证明**：Rust 式完整生命周期标注、完整运行期反射、中央包仓库、完整 `async/await` 调度器。
- **留在语言核心之外**：GUI 框架、大模型调用语法、GPU 张量计算。

---

## 二、语言核心演进：三件最解渴的事 + 轻量增强

语言层面只押真正能大幅减轻心智、补齐表达闭环的改动。全量演进仅围绕所有权引入 `take` 这 **1 个核心概念词**，其余全部复用已有语法符号。

### 2.1 用单一 `take` 概念统一编译期所有权模型（P0 规格）

把现实中把对象 `x` 传给函数 `f(x)` 的全部情况摊开，无非五种：给了回不来（移交）、给了能回来且能改（可变借用）、给了能回来但不能改（只读借用）、给了加工完再还回来（移交再归还）、以及值拷贝/不可变共享（`int`/`struct` 自动拷贝，`string` 自动原子引用计数）。

对前四种做彻底减法后，**NEF 最清爽的解法是只引入 1 个词 `take`，建立一条“二分法”铁律**：

> **不写 `take`**：借来用（用完还在原处，能读也能就地改，绝不会把原变量或原字段掏空）。
> **写了 `take`**：交出去（给了回不来，原变量立刻失效或原字段置空）。

为什么只需要这 1 个词？
- **“给了能回来”和“给了能修改”本来就是默认行为**：95% 的日常函数什么都不用写；想“交进去加工再拿回新值”，直接写 `x = transform(take x)` 自然成立，不需要额外的 `inout` 或“移交再归还”关键字。
- **调用处也显式写 `take`，反而极大降低阅读心智**：看到 `queue.push(take job)`，不用跳去查函数签名，一眼就知道 `job` 在这行交出去了、下面不能再用——与 NEF 强制显式类型、强制 `as` 转换的哲学一脉相承。

```nf
// 用法示例（已实现，`#7`）：参数位与调用处统一使用 take
method enqueue(take job:Job) {
    this.items.add(take job)
}

enqueue(take job)
```

这 1 个统一概念，能一次性治好评审时所有权里的三处割裂（**已实现：全部采用显式 `take`，`#7`**）：
1. **解除内建与用户库的“双标”**：调用处与参数签名均显式写 `take`，用户自定义 `Queue<T>`、`Cache<K, V>`、`TaskPool` 获得与内建容器同等的所有权表达力。
2. **统一 `thread.start`**：线程入口函数参数显式声明 `take`，彻底删掉 [thread.go](../../compiler/internal/check/thread.go) 里脆弱的全程序语法预扫描 `noteThreadEntries`。
3. **治好字段读出“悄悄置空”的暗坑**：字段移出统一改为显式 `let a = take o.i`（不写 `take` 则字段只能借用、不能移出），彻底消除字段静默置 `null` 导致运行期 `10092` 的隐蔽陷阱。

实现时定死并已按五个边界落地：同一对象既被借用又被接管时的检查规则；后续实参求值抛错时已交出对象的释放归属；被调方保存前抛错的释放归属；对象存入容器后抛错如何防重复释放；以及 `take` 作为签名一部分在接口、泛型与 `fn` 函数值中的约束规则。首个原型用普通函数加自定义 `Queue` 验证，对应 `check/take_test.go`、`lower/take_ir_test.go`、`lower/take_e2e_test.go`。

### 2.2 带数据的枚举与扩展 `switch`（P0 规格，0 新关键字）

`take` 管“对象归谁”，带数据枚举管“哪些状态允许存在”。用 `class` 把状态码、进度、输出和错误消息全堆在一起，很容易造出“状态为成功却挂着报错信息”的非法对象；带数据枚举让每个分支只携带该状态下合法的数据：

```nf
// 用法示例（已实现，`#8`）：直接复用 enum 与 switch
enum TaskState {
    Pending
    Running(progress:int)
    Success(output:string)
    Failed(code:int, message:string)
}
```

当业务演进新增 `Cancelled(reason:string)` 分支时，所有穷尽列举分支的 `switch` 都会在编译期立刻报错，提醒补齐每一处处理逻辑。设计上直接扩展现有 `switch`，不另造 `match`；分支绑定、穷尽检查与不可达分支报错均已落地（`#8`）。

核心难点不在语法，而在两件事：**一是分支携带值的生命周期**（普通 `case` 绑定默认借用，取走需显式转移所有权；覆盖赋值、返回和异常展开时精准释放当前生效分支持有的资源）；**二是反序列化标签校验**（已落地：带数据枚举在解码阶段严格拦截非法标签，纯整数枚举同步启用严格成员值校验，`#8`/`#14`）。有了带数据枚举，库作者可按需自行定义 `Option<T>` 或 `Result<T, E>`，核心标准库继续保持现有异常与错误码的一致性。

### 2.3 命名实参（P0，0 新关键字）

评审时默认参数只能从右往左连续省略，且一连串同类型参数极易传错顺序。已在 `#3` 复用已有的 `:` 符号（与 `new Count(n: 41)` 风格一致）落地命名实参，大幅提升网络、进程、文件和业务库接口的可读性，且无需引入函数重载：

```nf
// 用法示例（已实现，`#3`）：参数顺序为 host, port, timeout, retry, secure
connect("example.com", timeout:10000, secure:true)
```

规则保持极简：位置实参在前、命名实参在后；未知参数名、重复传参、漏传必填参数在编译期报错；实参严格按源码顺序求值，不因重排改变副作用与所有权转移顺序。导出函数的参数名已纳入 `nf api diff` 公共接口兼容性管理（`#3`/`#11`；未实现显式外部标签）。

### 2.4 现有语法与规范深度体检（开发早期遗留的摩擦点）

通读全套 `site/reference/` 规范，除了上面的核心大特性，评审时还有一批**零新关键字（或可减关键字）、改动小但极其影响日常写代码手感**的边角摩擦点，已在 `#5` 逐条落地：

1. **`const` 支持 `string`（已落地，[036_statements.md](../../site/reference/036_statements.md)）**：`string` 本身不可变、字面量不在堆上，评审时却拒绝 `const HOST:string = "127.0.0.1"` 或 `export const VERSION:string = "1.0"`。现已放开 `const string` 常量。
2. **`export shared` 废弃警告（已落地，[042_modules.md](../../site/reference/042_modules.md)、[038_memory.md](../../site/reference/038_memory.md)）**：`shared` 独自占了 1 个硬关键字却只能写成 `export shared`、不能被包外读取、连借用参数都不能传，且跳出顶层释放体系。当前保留兼容，编译器给出废弃提示（后续版本将不再支持），配合 `const string` 引导迁移后移除。
3. **`\r` 转义符与浮点科学计数法（已落地，[035_types.md](../../site/reference/035_types.md)）**：评审时 Windows 下处理 CRLF 被迫写 `"\u000D\n"`、浮点常数不能写 `1e-6` / `1e9`。现已补齐 `"\r\n"` 与 `e`/`E` 指数记法。
4. **容器方法拉齐（已落地，[037_containers.md](../../site/reference/037_containers.md)）**：评审时 `clear` 只有 `list` 有、`contains` 只有 `dict`/`hashset` 有。现 `List`/`Set`/`Dict` 统一开放 `clear` 与 `contains`。
5. **`new C(...)` 部分按名初始化（已落地，[040_definitions.md](../../site/reference/040_definitions.md)）**：评审时要么 `new C()` 全取默认值、要么把全部字段列齐。现已支持只填部分字段，其余取默认值。
6. **`interface` 语法统一（已落地，[040_definitions.md](../../site/reference/040_definitions.md)）**：`interface` 内的方法声明统一写 `method`（与 `class` 保持一致），消除语法割裂；接口不能作类型标注的痛点由单接口泛型约束（`<T:Shape>`，`#13`）缓解。
7. **未捕获异常输出至 `stderr`（已落地，[041_errors.md](../../site/reference/041_errors.md)、[045_console.md](../../site/stdlib/045_console.md)）**：程序未捕获的 `error (...)` 已从 `stdout` 改为 `stderr`（避免管道重定向时污染输出文件）；`catch` 强制写齐前三变量仍保留，重抛 `at`/`trace` 体验优化待评估。
8. **既有边界与文档口径**：`struct` 虽是值语义，底层实现为“8 字节堆句柄 + 整份堆拷贝”，高频小对象传递需留意分配开销；[037_containers.md](../../site/reference/037_containers.md) 与 [040_definitions.md](../../site/reference/040_definitions.md) 已对齐为“容器不能作为 `struct` 字段”。

### 2.5 轻量增强（P1，均 0 新关键字；`#13` 已落地前两项）

- **字符串插值（已落地，`#13`）**：在词法层 `$"name={name}, count={count}"` 生效，编译期检查插值类型（基础类型与纯整数 `enum`），`{...}` 支持一般表达式与 `{{` 转义；普通表达式的 `+` 依然不做隐式转换，也不隐式调用任意用户方法。
- **单接口泛型约束（已落地，`#13`）**：复用 `:` 写法（`<T:Printable>`），把泛型方法体的部分错误从实例化提前到声明处并改善 LSP 补全与诊断；不引入关联类型、高阶类型与复杂约束推导。
- **独立类型（待评估）**：若工程需要隔离同为 `int` 的物理单位或业务编号，可复用已有关键字写成 `type Milliseconds = new int`，零额外存储开销且必须显式换算。
- **无捕获匿名函数（待评估）**：简化排序比较器等短回调，降级为编译器生成的具名函数；先与“具名函数 + 显式上下文”对照评估，不引入引用捕获或 `move` 闭包。

---

## 三、编译器内部优化：从评审时源码长出来的 7 项改进

通读 `compiler/internal/` 源码，NEF 的前后端架构很干净：`check.Facts` 单表交接、`ir` 平台无关、`nef.destroy` 通过 `DestroyingTag` 覆写块头做到零额外分配防环。以下 7 项均不增加用户学习成本；第 1–4 项（`#6`）、第 5–6 项（`#12`）与第 7 项（`#15`）均已按规格卡落地：

### 3.1 前端与所有权分析（`internal/check`）

1. **收拢 `Facts` 中分散的 9 个所有权字段（已落地，`#6`，[check.go](../../compiler/internal/check/check.go)）**：评审时所有权结论散落在 `Moved`、`Outs`、`Handoff`、`Consumed`、`HandBack`、`ValueReturns`、`Back`、`Taken`、`ParamBorrow` 这 9 个 `map` 里；现已收拢为结构化的 `OwnershipPlan`（按声明或表达式记录释放责任、是否置空、是否登记借用表），避免 `lower.go` 与 `destroy.go` 的分支组合失控。
2. **用 `Writes` 过程间摘要为借用表减负（已落地，`#6`，[writes.go](../../compiler/internal/check/writes.go)）**：对静态可证“纯读、不修改参数、无未知动态分发”的叶子函数剪枝 `Facts.ParamBorrow`，省掉运行期线程借用表的登记与退栈开销；LSP 悬停对含可变引用参数的函数提示是否修改参数。
3. **把 76 行的类型收窄扩展到卫语句与判空（已落地，`#4`，[narrow.go](../../compiler/internal/check/narrow.go)）**：评审时 `narrow.go` 只处理 `if (o is C)` 与 `&&` 的正分支；现已补齐 `else`、`||` 以及高频卫语句 `if (!(o is C)) { return }`、`if (x == null) { return }`。
4. **移除 `thread.start` 隐式预扫描（已落地，`#7`，[thread.go](../../compiler/internal/check/thread.go)）**：配合第 2.1 节的 `take` 参数，已删掉全程序语法预扫描 `noteThreadEntries`，并统一通过 `fn` 变量间接传给 `thread.start` 的行为。

### 3.2 后端与运行时（`internal/ir`、`lower`、`codegen`、`runtime`）

5. **按需裁剪 `runtime` 例程，缩小产物体积与 DLL 依赖（已落地，`#12`，[link.go](../../compiler/internal/codegen/link.go)）**：评审时 `NewLinker()` 每次都将完整的 `runtime.Build()`（含 HTTP、WinSock、deflate/gzip、regex 等全部手写汇编）整块编入产物，导致不足 1 KB 的源码也编出约 160 KB 的 exe；现按 `@routine` 可达闭包裁剪例程、按实际 `DescKind` 生成销毁分支并重映射 PE 导入表，显著瘦身并省去无用的系统 DLL 导入。
6. **增加 `ir` / `codegen` 轻量局部优化（已落地，`#12`，[emit.go](../../compiler/internal/codegen/emit.go)、[ir/opt.go](../../compiler/internal/ir/opt.go)）**：评审时 `ir.Prog` 直通代码生成；现已由 `ir.Optimize` 做自赋值删除、安全整数常量折叠、常量分支与冗余跳转消除（基本块内局部寄存器缓存未实施），不影响断点调试。
7. **复用 `nef.destroy` 骨架放开容器限制，并解除多线程底层制约（已按规格卡落地，`#15`，[destroy.go](../../compiler/internal/lower/destroy.go)、[generic.go](../../compiler/internal/check/generic.go)、[068_limits.md](../../site/about/068_limits.md)）**：`buildDestroy` 已接好 `KindHandle`、`KindProc`、`KindHttpStream`、`KindThread`、`KindChannel` 的统一销毁分发；复合类型跨线程移交已放开 `List`/`Set`/`Dict`/`TaggedEnum`/`Json`/`Bytes`，补上 `thread.wait_timeout` 与有界通道 `Channel<T>`。系统句柄入容器仍拦截；每线程小块空闲链经 4 线程 × 50,000 次基准（108–117 ms）判定暂不引入锁分片复杂度，保持全局分档实现。

---

## 四、工程工具链、基础 I/O 与跨平台预留

### 4.1 统一 `nf` 命令行规范与公共参数解析（P0）

在陆续新增 `nf test`、`nf api`、`nf doc`、`nf run` 之前，先趁命令数少把 CLI 收拢到同一套规矩上（`#1` 已落地）。评审时存在三处不统一：缺少 `--help`/`-h`、`--version`/`-v` 和显式 `nf run`（仅靠 `.nf` 后缀路由）；动作做子命令与挂 `--flag`（如 `check --lint`、`dap --debuggee`）口径不一；各 `cmd*` 各自手写循环解析（如 `cmdCheck` 静默吞掉 `-o` 的 `dropFlag`）。

已抽出公共 CLI 参数解析层 `parseCLI`：补齐 `--help`/`--version`、各子命令独立帮助和显式 `nf run`（用 `--` 分隔 `nf` 选项与脚本参数，保留 `nf file.nf` 快捷写法），确立“动作做子命令、格式与开关做通用 `--flag`”的统一风格。遗留：`nf run` 接受 `--no-cache` 但未消费。

### 4.2 原生测试 `nf test` 与资源泄漏检查（P0 / P1）

- **`nf test`（`#2`，已实现）**：通用测试执行层覆盖用例发现、独立进程隔离、超时强杀、退出状态判定、文本摘要与 JSON 报告，不加 `test` 关键字；`--filter` 同时匹配路径与 `// @case` 用例名，`--offline`/`--external-only` 按 `// @external` 分组。上层业务测试库（如 WebTest）只管自身领域逻辑；可控失败样本覆盖编译失败与超时，用例 stdout 不污染 JSON 报告。
- **资源泄漏检查（`#11`，已实现）**：把 NEF 的无 GC 与单一所有权转化为可验证能力。不能一刀切要求“退出时堆字节为 0”（[12 月 18 日评审](./Nef_Analysis_1218.md)已证实 `rpn.nf` 退出保留的 `2 576` 字节为有意保留的线程调用栈缓冲 512 B 与 `catch` 消息 64 B）。已落地 `NEF_LEAK_REPORT=1` 五类句柄计数与 `@leak_report`、`@leak_sample` 退出前采样、`nf test --leak-check` 的 T0/T1 双进程差分与 JSON `leak` 字段，以及 [resource_leak_spec.md](./resource_leak_spec.md) 的 18 组 H0–H5 对照矩阵（`tests/leak/`，`scripts/run-leak-matrix.ps1` 一键验收）。

### 4.3 基础 I/O、工程管理与标准库分层

- **跨平台友好的基础 I/O（P0）**：
  - 进程接口保留原 `process.start`/`run`，新增把程序路径与参数列表拆开的 `process.exec(path, args, timeout_ms)`（天然同时贴合 Windows 拼接约定与 Linux `execve` 语义），沿用 `process.run` 双管并发排空机制；`@proc_quote_cmd` 按 `CommandLineToArgvW` 规则处理空格、引号、空串和尾部反斜杠，并区分启动失败（`10111`）、超时终止（`10123`）与退出码非零（真 `.exe` 回显 E2E 待补，`#9`）。
  - 文件接口补齐逐行/流式读取器（覆盖空行、`\r\n` 与 `\n`、跨缓冲区 UTF-8 字符及末行无换行符，明确中途退出与抛错时的句柄关闭时机）。
- **工程入口、依赖锁与增量编译（`#10`、`#16` 已落地）**：保留单文件直跑与离线 `.nfpack`，在 `nf.json` 上补齐工程入口、测试目录与编译器版本约束，让 `nf check .`/`build .`/`test .`/`run .` 面向整个工程；轻量依赖锁 `nf.lock.json` 记录本地 `libs/` 内容哈希，防止同版本号源码篡改；模块/文件级增量编译缓存（`.nf-cache/`）已落地，后续按更大规模基准调整缓存层级。
- **标准库三层分工**：核心标准库只放依赖系统支持或需统一语义的能力（已落地：进程参数与超时、流式文件；后续：临时文件与原子替换、时长与日期解析、路径规范化、二进制字节序、HTTP 取消与流式上传）；JSON 字段映射已落地（`#14`），`StringBuilder`、Unicode、正则捕获仍作原型评估；CSV/TOML/XML/YAML、CLI 参数、日志、归档、SQLite、串口、WebSocket 一律作为独立源码包按需引入。

### 4.4 并发演进与跨平台预留

- **并发（先结构化并发，暂缓 `async/await`；`#15` 已按规格卡完成）**：基于现有作用域自动等待线程，按“批量等待与超时（已落地 `thread.wait_timeout`，作用域自动等待不抛 `10094` 的缺口待补）→ 任务组、协作取消与有界任务池（不在本轮规格卡范围）→ 有界消息通道（已落地 `Channel<T>`，发送即 `take` 移交所有权，比加锁更契合 NEF）→ 真实 I/O 瓶颈出现后再评估 `async/await`”四步走；复合类型跨线程移交已落地。
- **跨平台预留（Linux x64 排在 P2）**：短期不做 Linux 后端迁移，避免语言与运行时快速演进期陷入双汇编后端维护泥潭。当前落地新能力守住四条预留原则即可：① 新标准库接口语义平台无关；② 守住 `check.Facts` 与 `ir` 的平台无关边界；③ 运行时系统调用按平台文件（如 `*_windows.go`）清晰隔离；④ 用 `nf test` 持续沉淀语言级行为测试集，作为未来双端一致性验收基准。
- **外部函数接口（FFI，P1 原型；`#16` 本期剔除）**：本期不做；后续按需选一个真实目标（如 SQLite 或原生 SDK）做原型，摸透 C ABI 内存归属与生命周期，作为显式启用扩展，不破坏默认零外部依赖特性。

### 4.5 形成辨识度的两项工具能力

- **编译器结构化事实与所有权解释（已落地，`#11`）**：在冻结的 `nf check --format json` 基础上，已补齐 `nf api --format json`、`nf api diff`、`nf doc`（文档示例直接由编译器检查）与 `nf explain`（回答对象在哪创建、在哪交出、为何失效），让编辑器、CI 和编码助手共用同一套权威输出。
- **类型驱动的数据序列化与 Schema 导出（已落地，`#14`）**：复用已有 `json.from_value`/`to_value<T>`，已补充字段映射、可选字段、严格枚举校验和编译期类型描述（`json.schema<T>()` / `nf schema`，Draft 2020-12）导出，不引入运行期反射。

---

## 五、演进路线、精简优先级表与检验标准

### 5.1 四个推进阶段

- **阶段 1（工程基础与无痛提效）——【已完成】**：统一 `nf` CLI 与公共参数解析（`#1`）、命名实参（`#3`）、`narrow.go` 卫语句与判空收窄（`#4`）、现有语法与规范细节打磨（`const string`、`\r`/科学计数法、`new C(...)` 部分初始化、容器方法拉齐、未捕获异常走 `stderr` 及文档对齐，`#5`）、文件级 `nf test`（`#2`，含 `--filter` 路径/用例名筛选与 `--offline`/`--external-only` 分组）、`process.exec` 与逐行读文件（`#9`）、工程入口与轻量依赖锁（`#10`）；同步完成 `Facts` 所有权收拢与 `Writes` 借用表剪枝（`#6`）。
- **阶段 2（所有权统一与状态建模）——【已完成（CI/E2E 全绿通过）】**：已落地单一 `take` 所有权移交模型（`#7`，统一用户函数、字段移出与 `thread.start`，移除 `noteThreadEntries` 预扫描）与带数据/泛型枚举及扩展 `switch` 解构、按 `tag` 精确销毁和扁平 JSON 严格校验（`#8`），并同步全量 `samples/`、`webtest/`、`cmd/nf` DAP/JSON 与 `internal/lower` 测试；已通过 GitHub Actions `windows-latest`（`.github/workflows/ci.yml`）全量 E2E 与堆平衡验收（过程中顺带修复 `flowsHandle` 漏 `check.Json` 与 `buildTaggedEnum` 的 `tagPath` 泄漏；系统句柄入容器按后续排期评估）。
- **阶段 3（库生态与编译性能）——【已完成（FFI 本期剔除）】**：已交付并通过 `windows-latest` CI 全绿验收：`nf api`/`nf api diff`、`nf explain`、`nf doc`、`NEF_LEAK_REPORT=1` 五类原子句柄计数、`@leak_sample` T1 采样、`nf test --leak-check` 双进程差分与 JSON `leak` 字段、18 组 H0–H5 对照矩阵（`#11`，同步修复 `reclaimable` 漏 `FileReader`/`HttpStream` 泄漏与 `@proc_wait` 后 `activeProcs` 重复递减），`runtime` 按需裁剪与 IR 窥孔优化（`#12`），单接口泛型约束 `<T:Printable>` 与 `$"..."` 字符串插值（`#13`），JSON 字段映射/可选字段/严格枚举/Schema 导出（`#14`），以及模块/文件级增量编译（`#16` 增量部分，`.nf-cache/`、`--no-cache`、`nf clean`；FFI 明确剔除）。
- **阶段 4（并发深化与资源验证）——【已按规格卡完成】**：已落地复合类型跨线程移交（`List`/`Set`/`Dict`/`TaggedEnum`/`Json`/`Bytes`）、`thread.wait_timeout` 与有界通道 `Channel<T>`（`channel.new<T>`、`clone`、`send`、`recv`、`close`，含 `channels` 泄漏计数与 6 组 E2E/SPSC/MPMC 矩阵）；小块空闲链经 4 线程 × 50,000 次基准判定保持全局分档。全句柄资源泄漏检查与 18 组对照矩阵已随 `#11` 完成；任务组与协作取消留待后续评估。

### 5.2 精简优先级速查表（16 项核心任务 + 1 项跨平台预留，全量仅引入 `take` 1 个新概念词）

| 排名 | 候选项 | 优先级 | 相对成本 | 关键字影响 | 状态 | 核心理由 |
| ---: | --- | --- | --- | --- | --- | --- |
| 1 | `nf` 命令行规范统一与公共参数解析 | P0 | 低 | +0 | **已完成** | 新增子命令前立住统一风格；遗留 `nf run --no-cache` 为空壳开关 |
| 2 | 原生测试运行器 `nf test`（文件级） | P0 | 中 | +0 | **已完成** | 用例发现、进程隔离、超时强杀、文本/JSON 报告、按路径或 `// @case` 筛选、`--offline`/`--external-only` 分组均已落地，是所有语言特性与第三方库的公共验证底座 |
| 3 | 命名实参 | P0 | 低至中 | +0（复用 `:`） | **已完成** | 改动集中，直接提升常用接口可读性 |
| 4 | `narrow.go` 卫语句与判空收窄 | P0 | 低 | +0 | **已完成** | 极小改动，立刻减少深层嵌套和多余 `as` |
| 5 | 现有语法与规范细节打磨（第 2.4 节） | P0 | 低 | +0（可降级 `shared`） | **已完成** | 一次性消除 `const string`、`\r`、部分 `new`、容器对称、`stderr` 等高频小硌手 |
| 6 | `Facts` 所有权收拢与 `Writes` 借用表剪枝 | P0 | 中 | +0 | **已完成** | 为后续所有权演进扫清内部复杂度并给运行期减负 |
| 7 | 单一 `take` 所有权模型（统一函数/字段/线程） | P0 规格 | 高 | +1 概念词（上下文关键字） | **已完成** | 打通用户库封装硬伤，消灭隐式转移与预扫描；全量 `samples/`/`webtest/`/`lower` 与堆平衡已通过 `windows-latest` CI |
| 8 | 带数据枚举与 `switch` 穷尽匹配 | P0 规格 | 高 | +0（复用 `enum`/`switch`） | **已完成** | 状态建模与类型化数据的核心底座；`TestTaggedEnumE2E*` 已通过 CI（含修复 `tagPath` 泄漏） |
| 9 | 进程参数列表、超时与逐行读文件 | P0 | 中 | +0 | **已完成** | 补齐基础系统 I/O 并按跨平台语义预留接口；`process.exec` 真 `.exe` 回显/超时 E2E 待补 |
| 10 | 工程入口与依赖复现 | P0 | 中 | +0 | **已完成** | 支撑多人协作与离线可重复构建 |
| 11 | 公共 API 导出、所有权解释与资源检查 | P0 设计 | 中至高 | +0 | **已完成** | `nf api`/`api diff`/`nf explain`/`nf doc`、`NEF_LEAK_REPORT=1` 五类句柄计数与 `@leak_sample` T1 采样、`nf test --leak-check` 三点采样双进程差分、JSON `leak` 字段及 `tests/leak/` 18 组 H0–H5 矩阵均已落地并本机 50 轮实测通过（同步修复 `activeProcs` 重复递减） |
| 12 | `runtime` 按需裁剪与 IR 局部优化 | P1 | 中至高 | +0 | **已完成** | 按 `@routine` 裁剪（`hello` PE 缩至 25.6 KB）与 `ir.Optimize` 局部窥孔优化（自赋值/安全常量折叠/常量分支/冗余跳转）均已通过 `windows-latest` CI 全绿验收 |
| 13 | 字符串插值与单接口泛型约束 | P1 | 中至高 | +0 | **已完成** | `<T:Interface>` 语法/检查/LSP 与 `$"..."` 字符串插值（词法/语法/检查/降级/零泄漏 E2E）均已通过 `windows-latest` CI 全绿验收 |
| 14 | JSON 字段映射与结构描述导出 | P1 | 中 | +0 | **已完成** | 通用 `@` 注解、`@json("wire_name")`/`skip`/`allow_extra`、可选字段、纯整数枚举严格校验、`json.schema<T>()` 与 `nf schema` 已落地并通过真 `.exe` 往返 E2E（CI 全绿） |
| 15 | 并发深化（跨线程移交、任务组、有界通道、线程本地空闲链） | P1 | 高 | +0 | **已按规格卡完成** | 复合类型跨线程移交、`thread.wait_timeout` 与有界通道 `Channel<T>` 已落地（SPSC/MPMC/阻塞唤醒/残留元素零泄漏 E2E）；小块空闲链经 4 线程 × 50,000 次基准（108–117 ms）判定保持全局分档；任务组与协作取消留待后续评估 |
| 16 | 增量编译与 FFI 原型 | P1 | 高 | +0 | **增量编译已完成（FFI 本期剔除）** | `.nf-cache/` 模块/文件级缓存、传递依赖失效、损坏安全回退、`--no-cache`（`check`/`build`）、`nf clean` 及冷热耗时对比已通过 CI 全绿验证；`run` 的 `--no-cache` 为空壳开关 |
| 17 | Linux x64 后端与标准库 | P2（长期预留） | 极高 | +0 | 预留 | 短期不做迁移，当前守好跨平台预留，待语言定型后启动 |

### 5.3 外部参考与半年期检验标准

| 语言 | 重点借鉴的机制 | 不照搬的部分 | 参考资料 |
| --- | --- | --- | --- |
| **MoonBit / Gleam** | 小语言下带数据枚举、穷尽检查与包接口的紧凑配合 | 不废弃现有异常与错误码 | [MoonBit 测试](https://docs.moonbitlang.com/en/stable/language/tests.html) · [Gleam 自定义类型](https://tour.gleam.run/data-types/custom-types/) |
| **Zig / Swift / Rust** | 测试期资源检查（Zig）、参数所有权修饰（Swift）、命令与参数分离（Rust） | 不要求普遍手写分配器、生命周期标注或 `readonly` 传染 | [Zig 语言参考](https://ziglang.org/documentation/master/#Zig-Test) · [Swift SE-0377](https://github.com/swiftlang/swift-evolution/blob/main/proposals/0377-parameter-ownership-modifiers.md) · [Rust Command](https://doc.rust-lang.org/std/process/struct.Command.html#method.arg) |
| **Go / Python** | 简洁一致的 CLI 工具链（Go）、`TaskGroup` 任务作用域与失败汇总（Python） | 不引入 GC 或预设异步事件循环 | [Python TaskGroup](https://docs.python.org/3/library/asyncio-task.html#task-groups) |

**半年后的检验标准**：NEF 依然是一门**一周就能读懂全部规则、所有权只需记住“无 `take` 借用 / 有 `take` 交出”一句铁律**的小而美语言；同时用它写一个中等规模的真实项目或通用库时，能顺畅分包、安全接管并释放资源、靠类型挡住非法状态、用 `nf test --leak-check` 一键验证逻辑与资源不泄漏，编出轻量独立的原生程序——并且整套接口干干净净，将来迁到 Linux 时无需推倒重写。
