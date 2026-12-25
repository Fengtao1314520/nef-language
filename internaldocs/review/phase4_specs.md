# NEF 阶段 4 并发深化规格卡（`#15`）

- **文档日期**：2026-12-25
- **对应评审文档**：[Nef_Analysis_1122_Neon.md](./Nef_Analysis_1122_Neon.md) 第 5.2 节 `#15`
- **已完成部分**：
  1. **复合类型跨线程移交**（已实现并本地静态/IR 验证）：`crossThreadOK` 开放 `list<T>`、`dict<K,V>`、`hashset<T>`（递归元素检查）、`TaggedEnum`、`Json`、`Bytes`；继续拦截 `fn`、`object` 及系统句柄。
  2. **非破坏性超时等待 `t.wait_timeout(timeout_ms: int): boolean`**（已实现并本地静态验证）：负超时按 `0` 处理，不消费/不置空句柄，配合 `t.wait()` 回收结果与槽位。
- **待实施部分（需独立 x64 汇编开发与 CI 并发压力回归）**：
  1. **有界通道 `Channel<T>`**
  2. **线程本地小块空闲链（Thread-local Free List）**

---

## 一、有界通道 `Channel<T>`（详细施工手册）

### 1.1 所有权与生命周期（必须遵守）
- 采用**生成号 + 原子引用计数表项**（`channelTable`，布局对齐 `compiler/internal/runtime/linereader.go` 与 `httpstream.go`）：
  - `channel.new<T>(cap: int): Channel<T>`：`cap <= 0` 抛 `10030`；初始 `refCount = 1`。
  - `ch.clone(): Channel<T>`：`refCount` 原子 `+1`，返回相同生成号+槽位的新句柄（供 `thread.start(worker, take ch2)` 使用）。
  - `ch.send(take val: T)`：满时循环阻塞于 `SleepConditionVariableSRW`；通道已关闭抛 `10126`。
  - `ch.recv(): T`：空且未关闭时循环阻塞；关闭且为空时抛 `10126`。
  - `ch.close()`：幂等置 `closed = 1` 并调用 `WakeAllConditionVariable` 唤醒全部读写等待者。
  - 作用域退出 `nef.destroy` 调用 `@chan_release(handle)`：原子 `refCount - 1`，**仅当归零时**按 `elemDesc` 销毁环形缓冲内残留元素、释放环形缓冲、清零槽位并 `activeChannels - 1`。

### 1.2 表项字节布局（每槽 96 字节，按 8 字节对齐）
| 偏移 | 字段 | 说明 |
| ---: | --- | --- |
| `+0` | `gen` | uint64，生成号（`0` 表示空闲，从 `1` 起递增） |
| `+8` | `refCount` | int64，原子引用计数（`clone` +1，`release` -1） |
| `+16` | `cap` | int64，环形缓冲槽位数（`> 0`） |
| `+24` | `head` | int64，下一个读下标（`0..cap-1`） |
| `+32` | `tail` | int64，下一个写下标（`0..cap-1`） |
| `+40` | `count` | int64，当前元素个数（`0..cap`） |
| `+48` | `closed` | int64，`0` 开启 / `1` 已关闭 |
| `+56` | `buf` | uintptr，`VirtualAlloc` 分配的 `cap * 8` 字节环形缓冲 |
| `+64` | `srw` | 8 字节 `SRWLOCK`（每通道独立锁） |
| `+72` | `cvNotFull` | 8 字节 `CONDITION_VARIABLE` |
| `+80` | `cvNotEmpty` | 8 字节 `CONDITION_VARIABLE` |
| `+88` | `reserved` | 8 字节对齐占位 |

### 1.3 分步文件修改清单（严格按顺序）
1. **`compiler/internal/runtime/runtime.go`**：
   - 在 `kernel32` 导入列表新增：`InitializeConditionVariable`、`SleepConditionVariableSRW`、`WakeConditionVariable`、`WakeAllConditionVariable`（共 +4）。
   - 在 `.data` 新增：`activeChannels`（8B）、`channelLock`（8B）、`channelTable`（8B）、`sChanClosed`（`10126` 错误文案）。
   - 在 `Build()` 中注册：`@chan_new`、`@chan_clone`、`@chan_send`、`@chan_recv`、`@chan_close`、`@chan_release`。
   - 在 `leakReport` 中追加输出 ` channels=<n>`。
2. **`compiler/internal/runtime/runtime_test.go`**：
   - **必改** `TestImportTableIsGroupedByModule` 中 `namesBefore` 与 `kernel32Names` 各 **+4**（当前 79 / 49 → 83 / 53）。
3. **新建 `compiler/internal/runtime/channel.go`**：
   - 实现 `channelNew`、`channelClone`、`channelSend`、`channelRecv`、`channelClose`、`channelRelease`。
   - **关键并发规则**：`SleepConditionVariableSRW` 返回后**必须用 `while` 循环重新检查 `count`/`closed`**（防止虚假唤醒与多生产者竞态）；所有寄存器值跨 `srwTake` / `srwGive` / `SleepConditionVariableSRW` **必须先存入帧槽**。
4. **`compiler/internal/check/`**：
   - `check.go`：`Kind` 新增 `Channel`（带 1 个类型参数 `Channel<T>`），同步 `String()`、`Key()`、`IsSystemHandle`。
   - `thread.go`：`crossThreadOK` 中允许 `Channel<T>`（仅当 `crossThreadOK(T)` 为真）。
   - `expr.go`：注册 `channel.new<T>(cap)` 与 `Channel` 成员方法 `clone`、`send`、`recv`、`close`。
   - `params.go`、`docs.go`、`complete.go`：同步参数名、Hover 文档、补全项。
5. **`compiler/internal/ir/ir.go` & `compiler/internal/lower/`**：
   - `ir.go`：`DescKind` 新增 `KindChannel`（携带 `Elem`）。
   - `lower.go`：
     - **必改** `reclaimable(t)` 加入 `check.Channel`（否则退出不自动释放，必漏！）；
     - **必改** `flowsHandle(t)` 加入 `check.Channel`（否则 `return ch` 会被提前销毁变 `null`！）；
     - **必改** `isContainerAction` 加入 `"channel.clone"`、`"channel.send"`、`"channel.recv"`、`"channel.close"`；
     - `closerOf(t)` 返回 `"@chan_release"`。
   - `desc.go` & `destroy.go`：增加 `KindChannel` 分支（调用 `@chan_release`）。
   - `container.go`：降级 `channel.*` 调用。
6. **文档与校验**：
   - 在 `site/stdlib/` 新增 `channel` 章节（满足 `TestStdDocsCoverDocumentedActions` 与 `TestSiteSignaturesUseTheParamNames`）。
   - 运行 `go test ./internal/check -run TestErrorMessageList -update` 更新 `compiler/testdata/报错文字.txt`。
7. **测试矩阵**：
   - 单测：`internal/check/channel_test.go`（类型检查、禁止 `Channel<object>`、参数 `take` 校验）。
   - E2E：`internal/lower/channel_e2e_test.go`：
     - SPSC 顺序与 `NEF_LEAK_REPORT=1`（`live_blocks=0`, `threads=0`, `channels=0`）；
     - MPMC（4 生产者 × 4 消费者）高并发压测；
     - 满/空阻塞唤醒与 `close()` 解除阻塞抛 `10126`。

---

## 二、线程本地小块空闲链（详细施工手册）

### 2.1 前提条件（先测再改）
- **不要盲改 `@alloc`/`@free`！** 先写一个基准测试（如 4 线程 × 50,000 次小对象分配释放）在 `windows-latest` CI 实测耗时与 `heapLock` 争用；若单次已很快则**保持现有简单全局分档实现**。

### 2.2 最小风险方案设计（Remote-Free List）
若确认需要优化，采用**只动 16–128 B 小块、保留现有全局账本**的保守方案：
1. **线程本地缓存槽**：在 `stateBlock` 末尾追加 `StTLFree`（15 个精确分档头指针，覆盖 `16..128B`，共 `120B`）与 `StTLRemote`（待回流链表头，8B）。
2. **块头标记**：小块分配时在现有 8B header 外不改用户偏移，仅利用空闲链或单独 `ownerStatePtr` 管理；若不想改块头，改用**低争用 4/8 分片 `freeHeads`（striped allocator）**——改动小一个数量级、**零跨线程归属风险**。
3. **账本不变量**：`liveBlocks` / `liveBytes` 必须维持与 `NEF_HEAP=1` 和 `NEF_LEAK_REPORT=1` 100% 一致。
4. **退出回收**：`@thread_exit` 必须将本线程本地 `freeHeads` 全部回流至全局 `freeHeads`，防止退出后小块丢失。

### 2.3 CI 验收标准
- 现有全部 `internal/runtime`、`internal/lower`、`NEF_HEAP=1`、`NEF_LEAK_REPORT=1` 零回归；
- 4 线程分配压测相比基线有可观测加速（无死锁、无 3221225477 崩溃）。

---

## 三、给其他 AI 的本仓必读防坑清单（直接复制粘贴即可）

1. **新增 Win32 导入** → 必须同步修改 `compiler/internal/runtime/runtime_test.go` 的 `namesBefore` / `kernel32Names`（`TestImportTableIsGroupedByModule`）。
2. **新增或修改任何报错文案** → 必须运行 `go test ./internal/check -run TestErrorMessageList -update` 更新 `compiler/testdata/报错文字.txt`。
3. **新增标准库方法/函数** → 必须同步更新 `check/docs.go`、`check/params.go`、`check/complete.go`、`lower/lower.go`（`isContainerAction`）、`lower/container.go` 以及 **`site/stdlib/*.md`**（否则 `docs_site_test.go` 和 `params_site_test.go` 必红）。
4. **新增任何堆/句柄类型** → 必须同时检查 `lower/lower.go` 的 **`reclaimable(t)`** 与 **`flowsHandle(t)`**（本项目曾因漏加 `check.Json` / `FileReader` / `HttpStream` 导致真实 `null` 返回和句柄泄漏！）。
5. **手写 x64 汇编** → 任何 `b.srwTake` / `b.srwGive` / `b.impCall` 都会破坏 caller-saved 寄存器（`RAX`/`RCX`/`RDX`/`R8`–`R11`），**跨调用存活的值必须先 `b.put(slot, reg)` 再 `b.get(reg, slot)`**。
6. **本地无法运行临时 `.exe` 时** → 推送 CI 前必须本地跑完：`gofmt -l .`、`go vet ./...`、`go build ./...`、`go test ./internal/check ./internal/ls ./internal/ir ./internal/parser ./internal/lexer ./internal/ast ./internal/cache`、`go test -c ./internal/lower ./internal/runtime`，以及用临时编译的 `nf.exe` 对新 E2E 的 `.nf` 代码跑 `nf check` 和 `nf ir`。
