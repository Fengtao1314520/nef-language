# 标准库总览

标准库分为 16 个模块组，在任意文件中均可直接调用，无需 `import`，也不能通过 `export` 导出。

大多数 API 采用 `组名.函数名` 的形式调用，另外还提供了一个全局函数 `length`。容器与文本的成员，以及字节块、套接字、监听器、进程、线程、流式 HTTP 句柄、逐行文件读取句柄 `FileReader` 与有界通道 `Channel<T>` 的方法采用点号调用，具体写法见各页的成员表。

| 组 | 作用 | 详细页 |
| --- | --- | --- |
| `console` | 向标准输出/标准错误输出文本，从标准输入读取一行 | [屏幕输出与输入](/stdlib/045_console) |
| `text` | 文本切分、截取、比较、查找，以及字节与 Base64 转换 | [文本处理](/stdlib/046_text) |
| `bytes` | 连续内存的字节块：分配、按索引读写、截取、Base64 与拼接 | [字节块](/stdlib/047_bytes) |
| `number` | 数值转文本、按进制格式化 | [数值与数学](/stdlib/048_number) |
| `math` | 绝对值、取整、幂、三角函数、对数与随机数 | [数值与数学](/stdlib/048_number) |
| `file` | 文件读写、追加、存在性检查、删除以及目录树遍历 | [读写文件](/stdlib/050_file) |
| `path` | 路径拼接、获取文件名与父目录、判断存在性与绝对路径 | [路径](/stdlib/051_path) |
| `environment` | 环境变量的读取、设置与删除，以及当前工作目录的获取与切换 | [环境变量与当前目录](/stdlib/052_environment) |
| `process` | 启动子进程并等待退出码，或直接关闭对应句柄 | [进程](/stdlib/053_process) |
| `time` | 当前时间戳、程序运行时长、UTC 格式化与本机时区偏移 | [时间](/stdlib/054_time) |
| `regular_expression` | 正则匹配、查找、替换与切分 | [正则表达式](/stdlib/055_regular_expression) |
| `json` | 解析 JSON、构建与修改 JSON 树、序列化及错误定位 | [读写 JSON](/stdlib/056_json) |
| `net` | TCP 连接、端口监听、收发字节与关闭 | [TCP 套接字](/stdlib/057_net) |
| `http` | HTTP/HTTPS 客户端请求（GET、POST 等）与流式响应读取 | [HTTP 客户端](/stdlib/058_http) |
| `thread` | 创建工作线程并等待返回值，离开作用域时自动 join | [线程](/stdlib/067_thread) |
| `channel` | 有界通道：在线程之间移交值的 `send`、`recv`、`close` | [通道](/stdlib/069_channel) |

每个模块组独立成页，列出对应的成员表、使用示例和常见注意事项。`number` 与 `math` 分别负责数值转文本和数学运算，因此合并在同一页中方便查阅。

除标准库外，还有两个用 Nef 编写的库，需要放入工程的 `libs/` 目录后使用：[浏览器驱动库 web_test](/libs/062_web_test) 和[用例运行层 test_run](/libs/063_test_run)。三种内建容器的成员方法不属于上述 16 个组，请参见[列表·字典·集合](/stdlib/049_containers)。

## 点号还是组函数

区分方式取决于第一个参数是否为被操作的对象本身。例如，`s.split(",")` 中的 `s` 是被切分的字符串，因此使用点号方法；而 `text.to_int(s)` 接收字符串并返回 `int`，属于类型转换，因此使用组函数写法。`items.add(9)`、`d.remove("k")`、`file.read(p)` 和 `math.absolute_value(n)` 都遵循这一规则。

| 情形 | 写法 |
| --- | --- |
| 操作对象本身 | `items.add(9)`、`d.remove("k")`、`s.split(",")`、`s.trim()`、`s.slice(0, 3)` |
| 转换成另一种类型 | `text.to_int(s)`、`number.to_string(42)` |
| 查询整个容器的长度 | `length(items)` |
| 与外部环境交互 | `file.read(p)`、`path.join(a, b)`、`environment.get("PATH")`、`time.now()`、`console.print(...)` |
| 计算并返回一个值 | `math.absolute_value(n)`、`math.power_int(2, 10)`、`regular_expression.matches(text, pattern)`、`json.parse(text)` |

## 所有权分两种情况

**被操作的对象一律按只读借用处理。** 调用 `items.add(9)`、`length(items)` 或 `console.print(txt)` 后，`items` 与 `txt` 的所有权保持不变，调用方可以继续使用。

**传入的值参数按常规规则处理**：值类型会拷贝，引用类型会转移所有权。因此执行 `box.add(c)` 后，`c` 不再持有该对象，继续访问 `c.field` 会触发编译错误。

这条边界按照“调用完成后调用方是否还能继续使用该变量”来划分。如果每次操作都要接管容器本身，向 `list` 添加一个元素后调用方就会失去该容器的访问权；相反，存入容器的元素由容器接管所有权，这样才能避免调用方与容器同时释放同一块内存而导致双重释放。

## 命名

十六个组名均为完整单词，例如 `console`、`text`、`number`、`environment`、`regular_expression` 和 `json`。这些组名都是保留字，不能用作变量名、字段名、函数名或类型名。包括类型名以及 `length`、`exit`、`args` 在内的完整保留字列表见[语法速查](/reference/034_syntax)。

## 错误如何表现

标准库统一抛出内建错误码，均可通过 `catch` 捕获。完整的错误码及报错原文请参见[错误信息索引](/tools/060_errors)。

常见错误码按类别分布如下：

- **文件与路径**：10041 表示读取失败，10042 表示写入失败，10044 表示内容不是合法的 UTF-8，10051 表示路径不合法。
- **文本解析**：10012 表示无法解析为数字，10014 表示无法解析为 Base64。
- **正则与环境**：10071 表示正则模式语法有误，10061 表示环境变量不存在。
- **容器与引用**：10092 表示对 `null` 访问成员。

`file.exists` 和 `path.exists` 仅在路径本身非法时抛出 10051，其余情况都只返回 `true` 或 `false`。因此，如果需要“文件存在时再读取”，直接写 `if (path.exists(p))`（`file.exists` 同理）即可，无需使用 `try`。
