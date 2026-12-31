# NEF 阶段 4 并发深化规格卡（`#15`）

- **文档日期**：2026-12-25
- **对应评审文档**：[Nef_Analysis_1122_Neon.md](./Nef_Analysis_1122_Neon.md) 第 5.2 节 `#15`
- **已完成部分（已按本规格卡完成并本机实测）**：
  1. **复合类型跨线程移交**：`crossThreadOK` 开放 `list<T>`、`dict<K,V>`、`hashset<T>`（递归元素检查）、`TaggedEnum`、`Json`、`Bytes`；继续拦截 `fn`、`object` 及系统句柄。
  2. **非破坏性超时等待 `t.wait_timeout(timeout_ms: int): boolean`**：负超时按 `0` 处理，不消费/不置空句柄，配合 `t.wait()` 回收结果与槽位。
  3. **有界通道 `Channel<T>`**：`channel.new<T>(cap)`、`clone`、`send(take val)`、`recv`、`close` 与 `@chan_*` 六个 x64 运行期例程已落地；`NEF_LEAK_REPORT=1` 与 `nf test --leak-check` 报告新增 `channels=` 计数；站点新增 `069_channel.md` 与导航；`internal/check/channel_test.go`、`internal/lower/channel_e2e_test.go`、`scripts/run-channel-matrix.ps1` 与 `tests/channel/` 均已通过（SPSC、MPMC、阻塞唤醒、close 异常与残留元素零泄漏）。
  4. **线程本地小块空闲链（按 2.1 基准判定保持现状）**：4 线程 × 50,000 次小对象分配释放实测 122 / 90 / 89 ms（脚本复测 best 108 ms），单次分配释放已足够快，按 2.1 决策保持现有全局 `freeHeads` + `heapLock` 实现，不引入锁分片或跨线程回流复杂度；方案 A/B 留作后续性能需要时的参考。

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

### 1.2 表项字节布局（每槽 104 字节，按 8 字节对齐）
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
| `+88` | `elemDesc` | uintptr，元素运行时描述符地址（供销毁残留元素）；值类型/无销毁需求填 `0` |
| `+96` | `destroyFn` | uintptr，回调函数地址（如 `nef.destroy` 入口，签名 `(val, desc)`）；无销毁需求填 `0` |

### 1.2.1 严格锁序与 Win32 调用契约（防死锁铁律）
- **锁序（绝不允许违反）**：
  1. `channelLock` **仅**用于查目录、校验 `gen`、分配新槽位或释放空槽位。
  2. **任何情况下，必须先 `ReleaseSRWLockExclusive(&channelLock)`，之后才能获取 `entry.srw` 或调用 `SleepConditionVariableSRW`！**（绝不允许拿着 `channelLock` 睡眠。）
  3. 槽位在 `refCount > 0` 期间绝不会被其他线程回收，因此释放 `channelLock` 后只要持有合法 `handle`（`refCount >= 1`），`entry` 指针在本次调用期间恒定有效。
- **Win32 `CONDITION_VARIABLE` 精确 ABI（x64）**：
  - `InitializeConditionVariable(RCX = &entry.cv)`
  - `InitializeSRWLock(RCX = &entry.srw)`（`SRWLOCK` 全零即已初始化，`InitializeSRWLock` 亦可调用）
  - `SleepConditionVariableSRW(RCX = &entry.cv, RDX = &entry.srw, R8 = 0xFFFFFFFF (INFINITE), R9 = 0)`
    - `R9 = 0` 表示以**独占锁模式**重获取 `srw`（因为我们用 `AcquireSRWLockExclusive`）。
    - **返回后必须用 `for`/`while` 重新检查 `count` 与 `closed`**（防止虚假唤醒与其他线程抢占）。
  - `WakeConditionVariable(RCX = &entry.cv)`（`send` 后唤醒 1 个读、`recv` 后唤醒 1 个写）
  - `WakeAllConditionVariable(RCX = &entry.cv)`（`close` 后分别对 `cvNotFull` 和 `cvNotEmpty` 各调一次）
- **核心伪代码（`channelSend` / `channelRecv` / `channelRelease`）**：
  ```text
  channelSend(handle, val):
      entry = lookupUnderChannelLock(handle)  // 校验 gen 与 refCount > 0，立即释放 channelLock
      AcquireSRWLockExclusive(&entry.srw)
      while entry.count == entry.cap && entry.closed == 0:
          SleepConditionVariableSRW(&entry.cvNotFull, &entry.srw, INFINITE, 0)
      if entry.closed != 0:
          ReleaseSRWLockExclusive(&entry.srw)
          // 注意：此处 val 归调用方/通道决定，若为堆对象必须先调 destroyFn(val, elemDesc) 防泄漏！
          throw(10126, "cannot send on closed channel")
      entry.buf[entry.tail] = val
      entry.tail = (entry.tail + 1) % entry.cap
      entry.count++
      WakeConditionVariable(&entry.cvNotEmpty)
      ReleaseSRWLockExclusive(&entry.srw)

  channelRecv(handle) -> val:
      entry = lookupUnderChannelLock(handle)
      AcquireSRWLockExclusive(&entry.srw)
      while entry.count == 0 && entry.closed == 0:
          SleepConditionVariableSRW(&entry.cvNotEmpty, &entry.srw, INFINITE, 0)
      if entry.count == 0 && entry.closed != 0:
          ReleaseSRWLockExclusive(&entry.srw)
          throw(10126, "channel closed and empty")
      val = entry.buf[entry.head]
      entry.head = (entry.head + 1) % entry.cap
      entry.count--
      WakeConditionVariable(&entry.cvNotFull)
      ReleaseSRWLockExclusive(&entry.srw)
      return val

  channelRelease(handle):
      if handle <= 0: return
      entry = lookupUnderChannelLock(handle)  // 若已失效直接 return（幂等）
      if LockXadd(&entry.refCount, -1) != 1:  // 注意：LockXadd 返回减前的旧值
          return
      // 现在你是唯一持有者，无其他线程可见该槽位：
      if entry.destroyFn != 0 && entry.elemDesc != 0:
          while entry.count > 0:
              v = entry.buf[entry.head]
              entry.head = (entry.head + 1) % entry.cap
              entry.count--
              if v != 0: call entry.destroyFn(v, entry.elemDesc)
      VirtualFree(entry.buf, 0, MEM_RELEASE)
      AcquireSRWLockExclusive(&channelLock)
      zero(entry) // gen=0 标记空闲
      ReleaseSRWLockExclusive(&channelLock)
      LockXadd(&activeChannels, -1)
  ```
- **元素类型处理细节（极易踩坑）**：
  - `T` 为 `int`/`float`/`boolean`/`byte`/`unicode`/纯整数 `enum`：`elemDesc = 0, destroyFn = 0`（`float` 传位模式 `bitsOf`）。
  - `T` 为 `string`：`send` 前须 `shareText`，残留元素回收直接调 `@free(v)`（不能漏 RC）。
  - `T` 为 `class`/`struct`/`list`/`dict`/`hashset`/`TaggedEnum`/`Json`/`Bytes`：`elemDesc = descOf(T)`，`destroyFn = nef.destroy`（与 `thread.go` / `destroy.go` 同路）。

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
   - 严格遵循第 `1.2.1` 节锁序与 `while` 重检规则。
4. **`compiler/internal/lexer/lexer.go`**：
   - 在 `Reserved` 中加入 `Channel`（与 `Thread` 同级）；`channel` 作为标准库组名加入 `check/expr.go` 的 `stdGroups`（`docs.go` 同步补 `groupDocs["channel"]`）。
5. **`compiler/internal/check/`**：
   - `check.go`：`Kind` 新增 `Channel`（带 1 个类型参数 `Channel<T>`），同步 `String()`、`Key()`、`IsSystemHandle`。
   - `thread.go`：`crossThreadOK` 中允许 `Channel<T>`（仅当 `crossThreadOK(T)` 为真）。
   - `expr.go`：注册 `channel.new<T>(cap)`（复用 `json.schema<T>()` / `json.to_value<T>()` 的显式 `Call.TypeArgs` 机制）与 `Channel` 成员方法 `clone`、`send`（参数 `take val: T`）、`recv`（返回 `T`）、`close`。
   - `params.go`、`docs.go`、`complete.go`：同步参数名、Hover 文档、补全项。
6. **`compiler/internal/ir/ir.go` & `compiler/internal/lower/`**：
   - `ir.go`：`DescKind` 新增 `KindChannel`（携带 `Elem`）。
   - `lower.go`：
     - **必改** `reclaimable(t)` 加入 `check.Channel`（否则退出不自动释放，必漏！）；
     - **必改** `flowsHandle(t)` 加入 `check.Channel`（否则 `return ch` 会被提前销毁变 `null`！）；
     - **必改** `isContainerAction` 加入 `"channel.clone"`、`"channel.send"`、`"channel.recv"`、`"channel.close"`；
     - `closerOf(t)` 返回 `"@chan_release"`。
   - `desc.go` & `destroy.go`：增加 `KindChannel` 分支（调用 `@chan_release`）。
   - `container.go`：降级 `channel.*` 调用；`channel.new<T>` 在 `lower.go` 的 `stdAction` 中传入 `elemDesc` 与 `nef.destroy` 函数地址。
7. **文档与校验**：
   - 在 `site/stdlib/` 新增 `channel` 页面并在 `compiler/internal/check/params_site_test.go` 注册前缀 `"channel"`（否则 `docs_site_test.go` 与 `params_site_test.go` 必红）。
   - 运行 `go test ./internal/check -run TestErrorMessageList -update` 更新 `compiler/testdata/报错文字.txt`。
8. **测试矩阵**：
   - 单测：`internal/check/channel_test.go`（类型检查、禁止 `Channel<object>`、参数 `take` 校验）。
   - E2E：`internal/lower/channel_e2e_test.go`：
     - SPSC 顺序与 `NEF_LEAK_REPORT=1`（`live_blocks=0`, `threads=0`, `channels=0`）；
     - MPMC（4 生产者 × 4 消费者）高并发压测；
     - 满/空阻塞唤醒与 `close()` 解除阻塞抛 `10126`；
     - **带未读残留堆对象的通道关闭并释放**（验证 `destroyFn` 逐个销毁残留元素，零泄漏）。

---

## 二、线程本地小块空闲链（详细施工手册）

### 2.1 前提条件（先测再改）
- **不要盲改 `@alloc`/`@free`！** 先写一个基准测试（如 4 线程 × 50,000 次小对象分配释放）在 `windows-latest` CI 实测耗时与 `heapLock` 争用；若单次已很快则**保持现有简单全局分档实现**。
- **本机实测结论**：`scripts/run-channel-matrix.ps1` 的 4 线程 × 50,000 次 `new Cell(n:int)` 分配释放 3 次实测 122 / 90 / 89 ms（脚本复测 best 108 ms，预算 3000 ms），`heapLock` 争用未构成瓶颈，按上述前提保持现有全局 `freeHeads` 实现。

### 2.2 最小风险方案对照

| 方案 | 改动规模 | 跨线程释放复杂度 | 推荐度 |
| :--- | :--- | :--- | :---: |
| **A. 分片 `freeHeads`（4 或 8 分片，按大小或线程 ID 哈希）** | 低（仅 `runtime.go`） | 低（每分片一把 `SRWLOCK`，不改块头） | **首推** |
| **B. 真线程本地缓存 + `remoteFree` CAS 回流链** | 高（改 `stateBlock`、`@alloc`、`@free`、`@thread_exit`） | 高（必须在块头或前导 8B 记录归属线程） | 仅在 A 不够快时上 |

### 2.3 方案 B 关键不变量（若强上真 TLC）
1. **线程本地缓存槽**：在 `stateBlock` 末尾追加 `StTLFree`（15 个精确分档头指针，覆盖 `16..128B`，共 `120B`）与 `StTLRemote`（待回流链表头，8B）。
2. **账本不变量**：当前 `liveBlocks` / `liveBytes` 在 `heapLock` 下用普通 `add/sub` 维护；一旦允许无锁 TLC 分配，**必须**改用 `LockXadd` 维护全局 `liveBlocks` / `liveBytes`（或维护 per-thread 计数并在 `@heap_report` / `@leak_report` 汇总），否则并发下账本必错！
3. **退出回收**：`@thread_exit` 必须将本线程本地 `StTLFree` 与 `StTLRemote` 全部回流至全局 `freeHeads`，防止退出后小块丢失。
4. **CI 验收标准**：现有全部 `internal/runtime`、`internal/lower`、`NEF_HEAP=1`、`NEF_LEAK_REPORT=1` 零回归；4 线程分配压测相比基线有可观测加速（无死锁、无 3221225477 崩溃）。

---

## 三、给其他 AI 的本仓必读防坑清单（直接复制粘贴即可）

1. **新增 Win32 导入** → 必须同步修改 `compiler/internal/runtime/runtime_test.go` 的 `namesBefore` / `kernel32Names`（`TestImportTableIsGroupedByModule`）。
2. **新增或修改任何报错文案** → 必须运行 `go test ./internal/check -run TestErrorMessageList -update` 更新 `compiler/testdata/报错文字.txt`。
3. **新增标准库方法/函数** → 必须同步更新 `check/docs.go`、`check/params.go`、`check/complete.go`、`lower/lower.go`（`isContainerAction`）、`lower/container.go` 以及 **`site/stdlib/*.md`**（否则 `docs_site_test.go` 和 `params_site_test.go` 必红）。
4. **新增任何堆/句柄类型** → 必须同时检查 `lower/lower.go` 的 **`reclaimable(t)`** 与 **`flowsHandle(t)`**（本项目曾因漏加 `check.Json` / `FileReader` / `HttpStream` 导致真实 `null` 返回和句柄泄漏！）。
5. **手写 x64 汇编** → 任何 `b.srwTake` / `b.srwGive` / `b.impCall` 都会破坏 caller-saved 寄存器（`RAX`/`RCX`/`RDX`/`R8`–`R11`），**跨调用存活的值必须先 `b.put(slot, reg)` 再 `b.get(reg, slot)`**。
6. **本地无法运行临时 `.exe` 时** → 推送 CI 前必须本地跑完：`gofmt -l .`、`go vet ./...`、`go build ./...`、`go test ./internal/check ./internal/ls ./internal/ir ./internal/parser ./internal/lexer ./internal/ast ./internal/cache`、`go test -c ./internal/lower ./internal/runtime`，以及用临时编译的 `nf.exe` 对新 E2E 的 `.nf` 代码跑 `nf check` 和 `nf ir`。
