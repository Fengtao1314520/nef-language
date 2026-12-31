# NEF 资源泄漏检查技术规格卡（`#11`）

- **文档日期**：2026-12-24
- **对应评审文档**：[Nef_Analysis_1122_Neon.md](./Nef_Analysis_1122_Neon.md) 第 4.2 节、第 5.2 节 `#11`
- **落地环境定位**：本规格卡已按 `#11` 落地并本机 50 轮实测通过：运行期 `NEF_LEAK_REPORT=1` 五类原子句柄计数与 `channels` 通道计数、`@leak_sample` T1 采样、`nf test --leak-check` 双进程差分、JSON `leak` 字段及 `tests/leak/` 的 18 组 H0–H5 对照矩阵均已实现；仅 `stderr` / `NEF_LEAK_FILE` 定向输出未实施（当前统一写标准输出，由 `nf test` 独立捕获）。
- **核心目标**：把 NEF“无 GC + 编译期单一 `take` 所有权 + 确定性作用域销毁”的语言承诺，转化为**可重复、无误报、可证伪**的自动化测试门禁。

---

## 一、设计原则与核心约束

1. **禁止“退出堆字节一刀切归零”**：已验证（见 [Nef_Analysis_1218.md](./Nef_Analysis_1218.md) 第 3.1 节 `PRE-1`），部分运行期线程级复用缓冲与 `catch` 消息存在有意保留（如 `samples/rpn.nf` 退出保留 `2` 块 / `576` 字节）。泄漏判定必须区分**一次性固定保留**与**随执行轮次增长的真实泄漏**。
2. **向后兼容现有 `NEF_HEAP=1` 契约**：`compiler/internal/runtime/runtime.go` 中 `@heap_report` 既有的 8 列输出格式保持不变：
   ```text
   heap <bump> <freelist_payload> <live_blocks> <live_bytes> <scratch_blocks> <scratch_bytes> <oversize_blocks> <oversize_bytes>
   ```
   任何新增句柄计数与采样机制须采用独立开关（如 `NEF_LEAK_REPORT=1` / `nf test --leak-check`）或独立报告通道，避免污染既有测试与标准输出。
3. **进程隔离与反证必测**：所有泄漏检查用例必须在独立隔离进程中运行；每一类资源都必须包含“**故意泄漏反例**”，以证明检测器能准确抓出真实泄漏而不是静默放行。
4. **跨平台预留**：采样点、资源分类与 JSON 报告结构不绑死 Windows API；Windows 端用 `GetProcessHandleCount` + 运行时句柄表计数器实现，未来 Linux 端可平滑映射到 `/proc/self/fd` + 同套运行时计数器。

---

## 二、三点采样口径（Three-Point Sampling Protocol）

所有资源泄漏用例在隔离进程中统一采用 **“初始化后 → 重复执行 $N$ 轮后 → 退出前”** 三点采样模型：

| 采样点 | 标识 | 触发时机 | 采集指标 | 核心判定门禁 |
| :---: | :--- | :--- | :--- | :--- |
| **点 1** | `T0`（`after_init`） | 进程启动、顶层一次性初始化完成、并执行 **1 轮预热（warm-up）** 之后 | 堆 8 列指标 + 5 类运行时活动句柄计数与 `channels` + OS 进程总句柄数（`GetProcessHandleCount`） | 建立稳态基线；允许一次性线程缓冲/全局表完成首次惰性初始化 |
| **点 2** | `T1`（`after_N_rounds`） | 在独立循环作用域内连续执行被测场景 **$N$ 轮**（默认 $N = 50$，压力用例 $N = 200$）之后、主流程退出之前 | 同 `T0` | **主泄漏门禁（增量归零）**：<br>1. `Δlive_blocks = T1.live_blocks - T0.live_blocks == 0`<br>2. `Δlive_bytes = T1.live_bytes - T0.live_bytes == 0`<br>3. `Δoversize_blocks == 0` 且 `Δoversize_bytes == 0`<br>4. 5 类运行时活动句柄计数与 `channels` 的增量 `Δactive[k] == 0`、`Δchannels == 0`<br>5. OS 进程句柄增量 `Δos_handles <= 0`（对涉及 WinHTTP/WinSock 内部连接池缓存的用例，允许显式声明池上限白名单，但运行时活动句柄计数 `Δactive` 必须严格为 `0`） |
| **点 3** | `T2`（`before_exit`） | `nef.release_top` 完成顶层所有权释放之后、`@exit` 调用 `ExitProcess` 之前（复用 `@heap_report` 时机） | 同 `T0`（含 8 列堆统计 + 5 类运行时句柄表剩余活动项与 `channels`） | **退出收口门禁（扣除白名单归零）**：<br>1. `T2.live_blocks - allowed_blocks == 0` 且 `T2.live_bytes - allowed_bytes == 0`<br>2. `T2.oversize_blocks == 0` 且 `T2.oversize_bytes == 0`<br>3. 5 类运行时活动句柄表剩余项严格为 `0`（`file_readers == 0, sockets == 0, procs == 0, threads == 0, http_streams == 0`），且 `channels == 0` |

### 采样点判定补充规则
- **预热轮次的必要性**：首次 `@throw` 会触发 `@trace_build` 分配 512 B 线程调用栈缓冲；首次宽字符转换或借用表使用会惰性申请动态暂存块。将预热纳入 `T0` 之前，能确保 `T1 - T0` 严格衡量纯业务轮次净泄漏量。
- **跨轮次单调递增识别**：在压力模式下可额外记录 `N/2` 中间点；若 `(live_bytes(N) - live_bytes(N/2)) > 0` 且与 `N` 呈正比，即判定为确定性泄漏，直接输出每轮泄漏速率（bytes/round 或 handles/round）。

---

## 三、覆盖范围：堆内存 + 五类系统句柄与三组对照矩阵

### 3.1 资源分类与运行时落点

| 编号 | 资源类别 | NEF 类型 / 入口 | 底层系统资源（Windows） | 确定性释放入口 | 运行期活动计数器（`#11` 已落地，原子 `int64`） |
| :---: | :--- | :--- | :--- | :--- | :--- |
| **H0** | **托管堆对象** | `class`、`struct`、`list`/`dict`/`hashset`、`string`（原子 RC）、`Bytes`、`Json`、带数据 `enum` | `VirtualAlloc` Arena + FreeList + Oversize 链表 | `nef.destroy` / `@free_guarded` / `@free` | 已有 `liveBlocks` / `liveBytes` / `oversizeBlocks` / `oversizeBytes` |
| **H1** | **文件与流式读取句柄** | `FileReader`（`file.open_lines`）及一次性文件 I/O（`file.read`/`write` 等） | Win32 文件 `HANDLE`（`CreateFileW` / `CloseHandle`） | `@file_reader_close` / `@file_reader_close_quiet` | `activeFileReaders`（`@file_open_lines` +1，`@file_reader_close*` -1） |
| **H2** | **网络套接字与监听句柄** | `Socket`、`Listener`（`net.connect`/`listen`/`accept`） | WinSock `SOCKET`（`socket`/`accept`/`closesocket`） | `@net_close`（`ir.KindHandle`） | `activeSockets`（`@net_connect`/`@net_listen`/`@net_accept` +1，`@net_close` -1） |
| **H3** | **子进程与管道句柄** | `Process`（`process.start`）、同步捕获（`process.run`/`process.exec`） | Win32 `PROCESS_INFORMATION` 进程/主线程 `HANDLE` 与匿名管道 `HANDLE`（`CreateProcessW`/`CreatePipe`/`CloseHandle`） | `@proc_close` / `@proc_wait`（`ir.KindProc`） | `activeProcs`（`@proc_start` +1，`@proc_close` 回收槽位时 -1） |
| **H4** | **线程句柄与线程状态块** | `Thread<T>`（`thread.start`） | Win32 线程 `HANDLE`（`CreateThread`/`CloseHandle`）+ 线程表槽位 + 线程状态块 + `emergStack` | `@thread_join` / `@thread_wait` / `@thread_exit`（`ir.KindThread`） | `activeThreads`（`@thread_start` +1，`@thread_join` 回收槽位时 -1） |
| **H5** | **HTTP 流式请求句柄** | `HttpStream`（`http.get_stream` 等）及常规 `http.*` 请求 | WinHTTP 三联 `HINTERNET`（session / connection / request，`WinHttpOpen`/`Connect`/`OpenRequest`/`WinHttpCloseHandle`） | `@http_stream_close` / `@http_stream_close_quiet`（`ir.KindHttpStream`） | `activeHttpStreams`（`@http_stream_begin` +1，`@http_stream_close*` -1） |

> **说明**：`H1`–`H5` 与 `compiler/internal/check/check.go` 中的 `IsSystemHandle`（`FileReader`、`Socket`、`Listener`、`Process`、`Thread`、`HttpStream`）及 `compiler/internal/lower/destroy.go` 中的 `KindFileReader`、`KindHandle`、`KindProc`、`KindThread`、`KindHttpStream` 一一对应。

### 3.2 每类资源的“三组必测对照矩阵”

每类资源（`H0`–`H5`）在落地测试集时，必须配齐以下**三组对照**：

| 资源 | ① 正常释放（Normal） | ② 抛错释放（Throw / Unwind） | ③ 故意泄漏（Intentional Leak 反证） |
| :--- | :--- | :--- | :--- |
| **H0 堆内存** | 循环创建/修改/覆盖 `class`、`list`/`dict`/`hashset`、`string` 拼接、带数据 `enum` 覆盖赋值、`take` 移交与容器写入 | 覆盖 `#7` `B2`（`f(take a, boom())`）、`B3`（被调方保存前抛错）、`B4`（容器写入抛错）及 `#8` 带数据枚举异常展开，外层 `catch` 后继续下一轮 | 将每轮创建的堆对象存入顶层全局 `list` 永不清空，验证检测器报告 `Δlive_blocks == N` 且返回失败 |
| **H1 文件句柄** | 循环 `file.open_lines` 读若干行后显式 `.close()` 及不显式关闭依赖作用域退出自动释放 | 打开 `FileReader` 后在读取循环中途 `throw`，外层 `catch` 后验证 `ΔactiveFileReaders == 0` 且临时文件可被立即 `file.remove`（Windows 独占句柄未残留） | 底层运行期测试跳过 `@file_reader_close`（或在顶层保留 `FileReader` 至 `T1` 采样点），验证 `ΔactiveFileReaders > 0` 与 `Δos_handles > 0` 被检出 |
| **H2 网络句柄** | 本地回环 `127.0.0.1:0` 上循环 `net.listen` + `net.connect` + `net.accept` + 收发 + 作用域退出自动关闭 | 连接建立后在收发分支内 `throw` 或触发超时错误，验证双端 `Socket` 与 `Listener` 均释放，`ΔactiveSockets == 0` | 故意保留已接受 `Socket` 跨越 `N` 轮至 `T1`，验证 `ΔactiveSockets == N` 被准确拦截 |
| **H3 进程句柄** | 循环执行 `process.exec`（短命回显程序）及 `process.start` + `wait()` / 作用域自动终止关闭 | `process.exec` 触发超时强杀或 `process.start` 后逻辑抛错进入 `@push_abandon`，验证子进程终止且 `ΔactiveProcs == 0`、`Δos_handles == 0` | 底层驱动跳过 `@proc_close` 或顶层持久持有未关闭 `Process` 至 `T1`，验证 `ΔactiveProcs > 0` 被检出 |
| **H4 线程句柄** | 循环 `thread.start(worker, take job)` 后显式 `wait()` 及依赖作用域自动 `@thread_join`（含返回值销毁） | 线程函数内抛错（`10094`）及主线程启动子线程后在 `wait()` 前抛错，验证线程槽位、句柄与返回值均回收，`ΔactiveThreads == 0` | 顶层持有未回收线程句柄至 `T1` 或底层测试跳过 `@thread_join`，验证 `ΔactiveThreads > 0` 被检出 |
| **H5 HTTP 句柄** | 本地回环桩 HTTP 服务上循环 `http.get` 与 `http.get_stream` 读部分数据后退出作用域 | 流式读取中途 `throw` 或遇到畸形响应/超时，验证三联 `HINTERNET` 均由 `@http_stream_close_quiet` 关闭，`ΔactiveHttpStreams == 0` | 顶层持久持有未关闭 `HttpStream` 至 `T1` 或跳过 close，验证 `ΔactiveHttpStreams > 0` 被检出 |

---

## 四、已知有意保留项清单（Known Retained Allowances）

以下项目在 `T2`（进程退出前）可能保持非零状态，属于编译器与运行时的**有意设计**而非泄漏；泄漏检查器必须显式建档白名单，且每条白名单均受上限约束（**绝不允许随循环轮次 $N$ 增长**）：

| 编号 | 保留项 | 源码位置 | 所在统计列 | 预期上界 | 设计原因与退出行为 |
| :---: | :--- | :--- | :--- | :--- | :--- |
| **R1** | 线程调用栈追踪复用缓冲 | `compiler/internal/runtime/runtime.go`（`@trace_build`） | `live_blocks` / `live_bytes` | 每发生过 `@throw` 的线程 `1` 块 / `512 B`（主线程退出前复用，不随抛出次数增长） | 首次 `@throw` 惰性分配，在线程生命期内跨多次抛出复用；主线程退出直接交由 OS 回收（如 `samples/rpn.nf` 中的 `512 B`）。派生线程退出时由 `@thread_exit` 归还 |
| **R2** | `catch` 捕获的动态拼接错误消息 | `compiler/internal/lower/` + `runtime`（`@throw`） | `live_blocks` / `live_bytes` | 仅当顶层或活动 `catch` 块保留最近一次异常消息时至多 `1` 块（如 `samples/rpn.nf` 中 `64 B`） | 防止 `catch` 内读取 `msg` 或重抛时出现悬垂指针；若程序未进入顶层 `catch` 保留则应为 `0` |
| **R3** | 动态线程暂存缓冲（8 个 `dynamicStateBuffers`） | `compiler/internal/runtime/runtime.go`（`wPath`, `rdBuf`, `aWide`, `aBuf`, `enumPat`, `cvBuf`, `borrowTable`, `procDir`） | `scratch_blocks` / `scratch_bytes`（第 5–6 列，**不计入** `live`） | 每活动线程最多 8 个暂存块，单块按需扩容并复用 | 与主堆隔离统计（原子计数无堆锁）；派生线程退出时由 `@buf_release` 回收，主线程退出交由 OS 回收 |
| **R4** | 栈溢出紧急栈（`emergStack`） | `compiler/internal/runtime/runtime.go`（`@state_init`） | 堆外独立 `VirtualAlloc`（不计入堆 8 列） | 每线程 1 块固定页 | 供 `@die_stack` 在栈碰触保护页时安全打印错误，故意不走堆账本 |
| **R5** | 废弃中的 `export shared` 顶层共享对象 | `compiler/internal/runtime/runtime.go`（`SharedTag`） | 标记 `SharedTag`，`@free` 视为 no-op | 仅限使用已废弃 `export shared` 语法的遗留程序 | 阶段 1 `#5` 已加废弃警告；新测试集禁止使用 `export shared`，该白名单仅面向历史回归样例 |
| **R6** | 静态字符串字面量与 WinSock 静态区 | `compiler/internal/codegen/data.go`、`runtime/winsock.go`（`wsadata`） | `.data` 静态段（零堆分配） | `0` 堆块 / `0` 堆字节 | 静态字符串带 8 字节全零头哨兵，`@free` 直接跳过；`WSACleanup` 在 `@exit` 统一清理 |

> **白名单严控铁律**：任何不在 `R1`–`R6` 列表内的 `T2` 残留，或任何在 `T1 - T0` 期间发生增长的指标（即便是 `R1`/`R2` 在稳态循环中增长），**一律判定为真实泄漏并阻断 CI**。

---

## 五、工具链集成与落地清单（`#11` 已实现）

### 5.1 运行时与 CLI 接口设计（已落地）
1. **运行时轻量计数（`compiler/internal/runtime/`，已落地）**：
   - 已在 `.data` 落地 5 个 8 字节原子计数器（`activeFileReaders`, `activeSockets`, `activeProcs`, `activeThreads`, `activeHttpStreams`），由 `addActive` 等路径以原子增减维护，零堆分配、热路径开销极低。
   - 已新增环境变量触发的 `@leak_report`（由 `NEF_LEAK_REPORT=1` 开启，在 `@exit` 中紧接 `@heap_report` 后向标准输出输出 T2 单行结构化数据；`stderr` / `NEF_LEAK_FILE` 定向输出未实施）：
      ```text
      leak live_blocks=<n> live_bytes=<n> oversize_blocks=<n> oversize_bytes=<n> file_readers=<n> sockets=<n> procs=<n> threads=<n> http_streams=<n> os_handles=<n> channels=<n>
      ```
    - 已在 `nef.main` 的 `nef.release_top` 之前插入 `@leak_sample`（由 `NEF_LEAK_SAMPLE=1` 开启），输出 `leak_pre <同样 11 字段，含 channels=>`，使顶层有意保留的对象在退出清理前仍可见：
     ```text
     leak_pre live_blocks=<n> live_bytes=<n> oversize_blocks=<n> oversize_bytes=<n> file_readers=<n> sockets=<n> procs=<n> threads=<n> http_streams=<n> os_handles=<n> channels=<n>
     ```
   - 保持 `NEF_HEAP=1` 既有 8 列输出**完全不变**。
2. **采样钩子（已落地，用于测试脚本的 `T0`/`T1` 采样）**：
   - 不新增语言级关键字；`nf test --leak-check` 自动对同一文件执行“1 轮基准子进程 vs $N$ 轮工作负载子进程”（默认 $N = 50$，可用 `--leak-rounds` 调整），取得 `T0`、`T1`（`leak_pre`）与 `T2`（`leak`）三点数据。
   - 轮次与夹具路径通过脚本参数传入（`args[0]` 为轮次，`args[1..3]` 依次为文件路径、网络端口、HTTP URL，`-` 表示缺省），而非在 NEF 侧读 `environment.get`：后者每次调用会留下 2 块固定残留，影响采样纯净度。差分门禁要求 `T1 - T0 == 0`（堆 live/oversize 与五类句柄），T2 收口要求五类句柄与 oversize 归零、堆 live 扣除 `R1`/`R2` 白名单归零。
3. **`nf test --leak-check` 报告扩展（已落地）**：
   - 在 `nf test --format json` 的单条用例对象中追加可选字段 `leak`:
      ```json
      {
        "checked": true,
        "t0": {},
        "t1": {},
        "t2": {},
        "delta_live_blocks": 0,
        "delta_live_bytes": 0,
        "delta_oversize_blocks": 0,
        "delta_oversize_bytes": 0,
        "delta_handles": {
          "file_readers": 0,
          "sockets": 0,
          "procs": 0,
          "threads": 0,
          "http_streams": 0,
          "os_handles": 0,
          "channels": 0
        },
        "retained_allowances": ["R1:trace_buf"],
        "passed": true
      }
      ```

### 5.2 落地与验收步骤（已完成，本机 50 轮实测）
1. 已完成：5 个原子句柄计数器、`GetProcessHandleCount` 导入、`NEF_LEAK_REPORT=1` 与 `NEF_LEAK_SAMPLE=1` 双输出；顺带修复 `@proc_wait` 后已回收槽仍被 `@proc_close` 重复递减 `activeProcs` 的问题。待补：`stderr` / `NEF_LEAK_FILE` 定向通道。
2. 已完成：`compiler/cmd/nf/test.go` 的 `--leak-check` / `--leak-rounds` 与双进程三点差分判定，以及 `compiler/cmd/nf/leak.go` 的 T1-T0 差分与 T2 白名单判定。
3. 已完成：`tests/leak/` 下 `H0`–`H5` 共 **18 组 E2E 用例**（6 类资源 × 正常 / 抛错 / 故意泄漏），`// @case` 命名、`// @external` 标记 H5；`scripts/run-leak-matrix.ps1` 启动本地 HTTP 桩并断言 12 组干净用例通过、6 组故意泄漏被检出。实测 50 轮：`12 clean passed, 6 intentional leaks caught, 0 unexpected`。
4. 后续可选：在 `samples/` 全量样例上运行 `nf test --leak-check` 复核 `R1`/`R2` 白名单；将 `scripts/run-leak-matrix.ps1` 接入 `#V` CI 流水线作为合并门禁（本次未改 CI 配置）。
