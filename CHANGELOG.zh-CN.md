# 更新记录

本文件记录 Nef 语言、编译器、标准库及工具链各版本的主要变更。

English： [CHANGELOG.md](CHANGELOG.md)。 版本号规则与 `1.x` 兼容承诺见[版本与兼容](site/about/066_versions.md)。

## [v1.1.0] - 2026-12-31

`1.x` 的第二个 `MINOR` 版本，完成路线图 `#1` – `#15` 与 `#16` 的增量编译部分（FFI 仍不纳入）。`v1.0.0` 下合法的继续合法，可观察行为不变。

### 新增

- **有界通道 `Channel<T>`**：`channel.new<T>(cap)`、`clone`、`send(take val)`、`recv` 与 `close`。每个通道有独立锁与两个条件变量，句柄表按代际与原子引用数管理，最后一个句柄释放时按元素描述符销毁残留元素；新增错误码 `10126` – `10129`，`NEF_LEAK_REPORT=1` 报告 `channels=`。
- **`nf test` 筛选与分组**：`--filter` 同时匹配文件路径和 `// @case` 用例名，`--offline` 与 `--external-only` 按 `// @external` 分组，JSON 报告追加 `case` 与 `group`。
- **三点资源泄漏检查**：`nf test --leak-check [--leak-rounds N]` 用基线进程与工作负载进程采集 `@leak_sample`（T1）和 `@leak_report`（T2），JSON 报告追加 `leak` 字段；`tests/leak/` 提供 18 组 H0–H5 对照矩阵与 `scripts/run-leak-matrix.ps1`。
- **阶段 1 至阶段 3 的其余能力**：统一 CLI 与显式 `nf run ... -- ...`、命名实参、卫语句收窄、`const string`、`\r` 与科学计数法、接口方法统一写法、对称容器方法、未捕获异常走标准错误、`process.exec`、`file.open_lines`、`nf.json` 工程入口与 `nf.lock.json`、`OwnershipPlan` 与 `Writes` 剪枝、单 `take` 所有权、带数据枚举与穷尽 `switch`、`nf api`、`api diff`、`explain`、`doc`、运行期按需裁剪与 `ir.Optimize`、字符串插值与 `<T:Interface>` 约束、`@json` 字段映射、`json.schema<T>()` 与 `nf schema`、`.nf-cache/` 增量编译与 `nf clean`。
- **VS Code 扩展 v1.1.0**：TextMate 语法补入 `Channel`、`FileReader`、`channel`、`\r`、`@json` 注解与插值字符串，语法对账脚本改为按当前源码构建编译器。

### 变更

- `check-site.mjs`、`make-ledger.mjs` 与 `check-grammar.mjs` 在根目录 `nf.exe` 过期时自动从当前源码构建，文档校验随源码变化。
- 4 线程 × 50,000 次小对象分配基准最快 117 毫秒，未见需要分片空闲链的锁争用，保持全局 `freeHeads` 实现。

### 修复

- `@env_get` 释放临时宽字符块。
- `handsBackOne` 把静态字符串字面量认作唯一拥有，消除 `try` 与 `catch` 返回字符串每轮 64 字节的残留。
- `@proc_wait` 回收的进程槽不再被 `@proc_close` 重复递减，修正 `activeProcs` 变负的问题。
- 修掉通道开发中的运行期问题：`VirtualAlloc` 参数次序、首参寄存器约定、跨 Win32 调用与 `nef.destroy` 的易失寄存器保护、关闭通道发送时的双重析构，以及 `@chan_release` 对空句柄的容错。

## [v1.0.0] - 2026-12-05

首个稳定版本，冻结语言规则、标准库接口与运行时行为。

### 新增

- **`json.to_value<T>`**：强类型 JSON 反序列化，支持递归构造 `struct`、`class`、`list`、`dict` 与标量，不进行隐式类型转换；字段缺失或类型不符时抛出 `10115` 并附带完整 JSON 路径。
- **`process.run`**：同步执行子进程并返回 `ProcessResult { exit_code, stdout, stderr }`，支持指定工作目录，并发排空标准输出与标准错误管道（新增错误码 `10116`、`10117`）。
- **字节流压缩**：新增 `bytes.deflate_compress`、`bytes.deflate_decompress`、`bytes.gzip_compress` 与 `bytes.gzip_decompress`，支持 raw deflate 与 zlib 格式（无效压缩数据抛出 `10119`）。
- **HTTP 响应头查询与流式读取**：`Response` 新增 `header(name)` 与 `header_all(name)`；新增单所有权句柄 `HttpStream` 与 `http.stream`，支持通过 `read(max_bytes)` 分块读取响应正文（新增错误码 `10120` – `10122`）。
- **`nf inspect <pkg.nfpack>`**：只读审计包文件的清单元数据、嵌套依赖树与逐条 SHA-256 校验状态，不解压也不写盘。
- **PE 版本资源与图标**：`nf build` 产物新增 `.rsrc` 节写入标准 `VS_VERSIONINFO` 资源；发布版 `nf.exe` 附带应用图标与文件版本元数据。
- **双位置所有权诊断**：编译期移动后复用报错同时标出初次移出位置（并支持 LSP `relatedInformation`）；运行期借用冲突报错（`10097`）附带借用来源位置。
- **模糊测试与堆统计**：新增词法、语法、检查器、JSON、inflate 五个 Fuzz 目标及 `.github/workflows/fuzz.yml` 工作流；扩展 `NEF_HEAP=1` 堆统计输出。

### 变更

- **堆字符串引用计数**：堆字符串改用原子引用计数回收，不再保留至进程退出；超过 512 KiB 的大块通过独立空闲链复用。
- **解除运行期固定上限**：借用表、进程表、线程表、宽字符/行缓冲及命令行参数缓冲改为按需扩容；目录遍历超过 64 层或路径达到 32767 个宽字符时明确报错（`10051`）。
- **代际句柄**：`Process` 与 `Thread` 句柄引入代际号，避免槽位复用后旧句柄误等或误关新对象；`Process.wait()` 成功后立即回收槽位。
- **过程间借用检查**：写入摘要分析扩展到类方法、接口实现、命名导入与跨包调用，在编译期拦截更多别名冲突。
- **UTF-8 BOM 支持**：`.nf` 源文件与 `nf.json` 清单开头允许 UTF-8 BOM。
- **保留名与泛型深度**：将 `ProcessResult`、`HttpStream` 加入保留内建名；递归泛型实例化增加 32 层上限并给出编译报错，不再 panic。
- **英文提示统一**：清理 CLI 剩余中文 stderr 提示与 LSP 补全详情中的中文标签。

### 修复

- 修复 `http.request` 省略可选尾部参数时编译器 panic 的问题；`http.get`、`http.post`、`http.request`、`http.stream` 省略 `timeout_ms` 时统一默认 `30000` 毫秒。
- 修复 `string.repeat`、`json.render` 与容器 `console.print` 中的平方级内存分配，以及 `console.read` 逐字节读取导致的性能退化。
- 修复多项内存与句柄安全缺陷：`list<string>` 块头误标为引用计数字符串、gzip 解压失败释放未初始化槽位、正则编译失败残留悬空块、工作线程退出泄漏正则与 `procDir` 缓冲、`file.read`/`file.read_bytes` 超大文件泄漏句柄、`thread.wait()` 读目录未加锁、静态运行期报错文本被误判为堆块，以及带预设字典的 zlib 流未拒绝（`10119`）。
- 修复 DAP 调用栈在 `nef.top.*` 之上多出一帧、`readMemory` 偏移地址与越界校验、VS Code 在 `]` 后多余缩进，以及标准库悬停卡片末尾多余代码围栏。

## [v0.9.2] - 2026-12-02

### 变更

- **统一诊断格式**：编译期统一为 `file:line:col: error: msg`，运行期统一为 `error (code): msg (at file:line:col)`，JSON 解析错误统一为 `line N, column M: reason`。
- **工具链报错与注释英文化**：编译器、运行期、CLI、LSP、DAP 的全部报错文本改为英文，全仓库源码注释统一为英文。
- **LSP 悬停卡片**：改为展示 `nf` 签名代码块、英文说明、`Throws` 错误契约与示例。

## [v0.9.1] - 2026-11-24

### 新增

- **降级阶段位置诊断**：中端降级报错附带文件、行、列信息，并在 CLI 与 LSP（`nf-lower`）中同步展示。
- **LSP 增强**：支持 `workspace/symbol` 符号搜索，并在 `initialize` 中上报编译器版本。
- **DAP 变量展开**：调试器变量面板支持展开 `list`、`dict`、`hashset`、`struct`、`class` 与 `Json` 复合值。

### 变更

- `console.print` 打印容器或字段中的字符串时自动转义引号、反斜杠与控制字符。
- `dict` 增加墓碑计数并在后续插入时压缩重建哈希表。
- 包加载器启动时探测文件系统大小写敏感性并规范化包缓存键。

### 修复

- 修复多项内存与并发安全缺陷：base64 非法长度解码释放未初始化槽位、宽字符转 UTF-8 越界写入、`Socket.recv_into` 负偏移/越界未报 `10031`、多线程共享 JSON 解析状态互相覆盖、`time.elapsed()` 在工作线程中频率未按线程初始化、`file.*` 失败路径泄漏文件句柄，以及进程表满时 `process.start` 遗留孤儿进程（`10112`）。
- 修复正则重编译泄漏旧缓冲、`net.connect` 超时泄漏 `GetAddrInfoW` 结果、HTTP 端口解析溢出、`string.repeat` 线性扩容、非有限浮点数渲染为非法 JSON（改为 `null`）、`time.format_utc` 负数年份补零、HTTP JSON 正文失败路径泄漏，以及 `webtest/run_all.nf` 路径拼接缺少分隔符。

## [v0.9.0] - 2026-11-22

### 新增

- **`nf fmt <文件.nf> [-w]`**：新增命令行代码格式化子命令，复用编辑器格式化规则。
- **标准库扩展**：新增 `math.power(float, float)`、`math.power_int(int, int)`、`time.format_utc(seconds, pattern)`、`environment.names()`、`net.listen(port, address)`、`socket.peer_address()`、`socket.send_all(data)` 与 `socket.recv_into(buffer, offset)`。

### 变更

- 编译期借用冲突检查扩展至字段路径（如 `f(box, box.xs[0])`）。
- `path.directory_name` 返回值不再保留尾部路径分隔符（破坏性变更）。
- `nf version` 输出包含目标平台标识（如 `nf v0.9.0 windows-x64`）。

## [v0.8.7] - 2026-11-19

### 修复

- 修复 `try` 块存在多处提前退出（`return`、`break`、`continue`）时漏发 `PopHandler`，导致异常处理链损坏并在方法退出时崩溃的问题。
- 修复 `catch` 块中再次 `throw` 时误清外层作用域变量，导致 `finally` 无法读取外层变量的问题。
- 修复字符串拼接表达式中临时操作数每轮泄漏内存的问题。

## [v0.8.6] - 2026-11-17

### 修复

- 修复 `struct` 块大小与拷贝长度未计入窄字段（`boolean`、`byte`、`unicode`）对齐填充字节的问题，解决由此引发的 `json.from_value`、`console.print` 及结构体拷贝崩溃。

## [v0.8.5] - 2026-11-16

### 新增

- `list.remove`、`dict.remove` 与 `hashset.remove` 返回 `boolean`，表示是否实际删除了元素。
- `list.sort_by(by)`：支持传入 `fn(T, T):int` 比较器进行就地稳定排序。
- `Json` 支持作为 `list`、`dict`、`hashset` 元素及 `class` 字段。
- `if (o is C)` 分支（含 `&&` 右侧）内自动收窄变量类型，无需重复写 `as C`。
- 编译期拦截 `f(a, a[0])` 类别名调用（当被调函数会修改参数 `a` 时）。

### 变更

- 统一 `http.request`、`http.get`、`http.post` 的参数顺序（URL、正文、请求头、超时）并提供默认值（`headers = []`、`timeout_ms = 30000`）。
- 字节缓冲类型名规范化为 `Bytes`（继续兼容小写 `bytes`）。

### 修复

- `console.read()` 读到 EOF 时返回 `null` 而非空字符串，区分空行与输入结束。
- 修复栈溢出（`@die_stack`）退出码偶发不为 `1` 的问题。
- 修复降级阶段未同步 `json.to_int` 与 `json.to_float` 成员名的问题。

## [v0.8.3] - 2026-11-14

### 新增

- `Json` 构造与修改能力：新增 `json.new_object()`、`json.new_array()`、`json.from_value(value)`、`tree.to_json()`，以及 `set`、`add`、`insert_at`、`remove`、`remove_at`、`clear` 与下标赋值（`tree[k] = v`、`tree[i] = v`）。
- 新增错误码 `10114`（对 JSON 对象执行数组操作或反之）。
- `http.post` 与 `http.request` 的正文参数支持直接传入 `Json`。

### 变更

- `json.*` 读取动作迁移为 `Json` 成员与下标操作（`tree[key]`、`tree[index]`、`tree.contains`、`length(tree)`、`tree.take_at`、`tree.kind`、`tree.keys`、`tree.take`、`tree.to_*`）；缺失键或越界下标返回 `null`。

### 修复

- 修复渲染 JSON 对象时的每轮内存泄漏。

## [v0.8.2] - 2026-11-13

### 新增

- 每线程运行期借用表与释放前检查：释放正被借用的块抛出 `10097`，超出同时借用上限抛出 `10098`。

### 变更

- 简化所有权规则：用户函数与方法的所有参数默认按只读借用传递；`string` 改为不可变共享句柄，赋值与传参不再使源变量失效。

### 移除

- 移除 `ref` 参数关键字。

### 修复

- 编译期拒绝在声明之前读取顶层 `let` 变量。

## [v0.8.0] - 2026-11-12

### 新增

- 内置 RFC 1951 deflate 解压支持 `Content-Encoding: deflate` 响应（兼容 zlib 包裹与 raw deflate；无效正文抛出 `10113`）。
- `http.get` 与 `http.post` 新增可选的 `headers` 参数。
- 允许在 `=` 右值、`new C(` 参数列表与具名 `struct`/容器 `{` 字面量前换行。

### 变更

- `max_body_bytes` 同时约束压缩响应解压后的字节大小。

### 修复

- 为 VS Code 扩展补全 `.nf` 语言断点声明（`contributes.breakpoints`），支持在编辑器中设置断点。

## [v0.7.0] - 2026-11-11

### 新增

- 新增底层 `http.request`，支持 `GET`/`POST`/`PUT`/`DELETE`/`PATCH`/`HEAD`/`OPTIONS` 七种方法、自定义请求头、`max_body_bytes` 上限（`10106`、`10107`）、逐次请求的 `ignore_cert_error` 开关与自动 gzip 解压。
- 新增错误码 `10108`（未知 HTTP 方法）与 `10109`（非法请求头）；标准库签名与悬停提示展示参数默认值。

### 变更

- 包含 `Authorization`、`Cookie` 或 `Proxy-Authorization` 凭据头的 HTTP 请求不再自动跟随 30x 重定向。

### 修复

- 修复 URL 含端口但无路径（如 `http://127.0.0.1:8080`）时的解析崩溃。
- 修复在只读借用实参或接收者位置直接构造临时值导致的内存泄漏。

## [v0.6.0] - 2026-11-09

### 新增

- **单态化泛型**：`class`、`struct`、顶层函数与方法支持类型参数（如 `class Basket<Item>`、`method twice<T>(v:T):T`），支持类型实参推导与跨包实例化。
- **值传递线程**：新增 `thread.start(fn, value)` 与 `Thread<T>`/`wait()`（错误码 `10094` – `10096`），每线程独立维护运行期状态与栈溢出隔离。
- **编辑器与调试**：LSP 新增查找引用（`Shift+F12`）、重命名（`F2`）、格式化文档（`Shift+Alt+F`）以及泛型实例感知的补全/悬停/参数提示；DAP 支持读取泛型实例字段。

### 修复

- 修复超过 512 KiB 的大块释放时写坏异常处理链头的问题；超过 4 GiB 块头上限的分配改为抛出 `10091`。
- 修复将未实例化的泛型函数直接作为 `fn` 值传递时的报错信息。

## [v0.5.5] - 2026-11-05

### 新增

- 容器位置读取（`xs[0]`、`d[k]`、`xs.first()` 等）改为返回只读借用而不移出元素；新增 `json.take` 与 `json.take_item`。
- `try` 语句新增 `finally` 块。
- 未捕获抛出输出完整调用链，`catch` 支持可选的第四个绑定 `catch (code, msg, at, trace)`。
- `.nfpack` 包归档新增逐文件 SHA-256 校验。
- LSP 新增文档大纲、代码折叠、语义着色与参数提示；DAP 新增 `breakOnThrow` 开关与 `examples/launch.json` 示例配置。

### 变更

- VS Code 扩展不再内置 `nf.exe`，改为通过 `nf.path` 设置或 `PATH` 查找编译器。
- 统一导出（`export`）、导入（`import`）与装箱/拆箱用语。

### 修复

- 修复读取 `struct` 与 `class` 中枚举字段失败的问题。
- 优化抛出位置记录指令，降低可抛出操作的运行期开销。
- 修复 DAP 调用栈上一层行号定位错误，以及 `samples/linecount.nf`、`samples/rpn.nf` 异常退出码问题。

## [v0.5.0] - 2026-10-30

### 新增

- 函数值类型 `fn(参数类型):返回类型`（支持无捕获顶层函数）。
- 抛出附带源码文件与行列位置（`catch (code, msg, at)`）。
- 容器、`struct`、`new` 与参数列表支持跨行书写。
- LSP 支持跳转到定义（`F12`）。

### 变更

- `nf build -o` 未指定扩展名时自动补全 `.exe`。

### 修复

- 修复通过 `dict[k] = v` 写入局部字符串键时所有权未转移导致的内存错误。

## [v0.4.1] - 2026-10-28

### 变更

- 拆分许可文件为 Apache-2.0（`LICENSE`）与输出例外条款（`LICENSE-EXCEPTION`），为 `compiler/` 全部 Go 源文件补充许可头，并在文档站发布第三方许可清单。
- 规范全仓库代码注释，移除内部文档引用。

## [v0.4.0] - 2026-10-27

### 新增

- 新增只读借用参数标记 `ref`（后于 `v0.8.2` 由默认参数借用规则取代）。

## [v0.3.1] - 2026-10-26

### 新增

- `for` 循环变量的类型标注纳入编译期检查。
- 新增 `process` 标准库组与 `Process` 句柄，以及 `text.escape_json`、`bytes.to_base64`、`bytes.from_base64`、`bytes.join`。
- 支持读取包导出的 `export const` 常量，以及使用顶层 `const` 作为参数默认值。

### 修复

- 修复 5 个及以上实参的函数调用写坏清理元数据的问题。

## [v0.2.0] - 2026-10-11

### 新增

- 新增二进制文件读写（`file.read_bytes`、`file.write_bytes`）及 13 项标准库操作（排序、查找、字典键值列表、文本修剪、开平方、休眠、目录操作等）。

### 变更

- 将 6 个缩写标准库成员改名为全称：`math.absolute_value`、`math.ceiling`、`math.minimum`、`math.maximum`、`math.power`、`environment.current_directory`。

## [v0.1.0] - 2026-10-10

### 新增

- 首个带版本号的编译器 `nf.exe`（单 Go 模块、零第三方依赖），直接生成独立 x86-64 Windows PE 可执行文件。
- 静态类型检查、无垃圾回收单所有权管理、`try`/`catch`、容器、`struct`/`class`/`interface`/`enum`、标准库、CLI 子命令及 `samples/` 端到端示例程序。
