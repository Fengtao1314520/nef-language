# 进程

这一组叫 `process`，负责**启动、等待、不再等待时结束子进程**，另有 `process.run` 一次跑完并取回输出。这些都是语言之外的事：运行另一个程序、查看另一个程序返回的退出码，或者启动一个带调试端口的浏览器并等待连接。

`process.start` 创建一个 `Process` 句柄，`wait()` 与 `close()` 这两个方法在这个句柄上调用。

子进程写到屏幕上的内容不经过语言，直接输出到屏幕上；要把子进程的输出读回程序里，用 `process.run`：它同步等到结束，把退出码与两条输出流（`Bytes`）一起返回。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `process.start(command_line)` | `Process` | 10111 | 启动一个程序。这条命令行**原样**交给系统：语言不负责拆分参数，也不负责添加引号，所以路径里带空格时自己写成 `"C:/Program Files/…/chrome.exe"`，参数之间用一个空格隔开。命令行是空字符串、长度超过内部缓冲区，或者系统拒绝启动时，都抛 10111 号（`failed to start process`），消息里带上系统给出的原始错误码 |
| `p.wait()` | `int` | 10110、10092 | 一直等到子进程运行结束，返回子进程的退出码。语言不代替使用者判断“0 才算成功”，要判断就自己写 `if (p.wait() != 0)`。等待失败、或者读取不到退出码时抛 10110 号（`failed to wait for process`、`failed to read process exit code`），消息里也带上系统给出的原始错误码。句柄已经失效时是 10092 号 |
| `p.close()` | 没有 | 不抛 | 不再等待：子进程还在运行就把它结束，关闭句柄，这个名字立即变成空句柄。对已经运行结束的进程再调用一次也没有影响：系统只返回“这个进程已经结束了”这句话，这个函数不检查系统的返回值 |
| `process.run(command_line, working_dir)` | `ProcessResult` | 10111、10116、10117、10118、10110 | 启动一个程序，等它结束，把退出码与它写到标准输出、标准错误上的内容一起交回来（字段是 `exit_code`、`stdout`、`stderr`）。命令行原样交给系统；`working_dir` 省略或写空文本时沿用调用方当前目录。两条输出流同时读，子进程把一条管写满而另一条不动也不会卡住。启动失败仍抛 10111；管道建不起来抛 10116，读取线程起不来抛 10117，收集输出的缓冲区申请不到内存抛 10118；等不到子进程或读不到退出码抛 10110 |
| `process.exec(path, args = [], timeout_ms = 0)` | `ProcessResult` | 10111、10116、10117、10118、10110、10123 | 路径与参数列表分离地启动子进程（按平台规则自动转义空格、引号、空串与尾反斜杠，不经过外壳解释）；`timeout_ms > 0` 时启用超时等待，超时先终止子进程并排空关闭全部管道，再抛出 10123；非零退出码正常写入 `exit_code` 返回 |

```nf
let p:Process = process.start("cmd.exe /c exit 3")
console.print(p)
console.print(p.wait())
let q:Process = process.start("cmd.exe /c ping -n 30 127.0.0.1")
q.close()
```

```text
Process
3
```

## 退出码要自己判断

`p.wait()` 返回子进程自己的退出码，语言不代替使用者判断“0 才算成功”：要判断成功与否，就自己写 `if (p.wait() != 0)`。

等待失败、或者读取不到退出码时抛 10110 号，消息里带上系统给出的原始错误码。句柄已经失效时抛 10092 号。

## 句柄的三处特别之处

`Process` 与 [TCP 套接字](/stdlib/057_net)里的 `Socket`、`Listener`、线程的 `Thread`、HTTP 流的 `HttpStream`、逐行文件读取的 `FileReader` 属于同一类。

这六个类型对应的都是操作系统给出的资源，不是堆上的一块内存。一个 `Process` 同样只有一个持有者，离开作用域时由语言自动回收一次。

直接输出一个 `Process` 句柄时，打印出来的是类型名 `Process`：进程编号由系统分配，每次运行都不同，输出编号没有意义。

`Process` 既不能放进列表，也不能装箱。

第三处是名字执行到尽头时语言做的回收：**没有等待过的子进程直接结束**。

`close()` 只用来提前回收，回收之后这个名字就是空句柄。

对已经运行结束的进程再调用一次 `close()` 也没有影响：系统只返回一句“这个进程已经结束了”，`close()` 不检查系统的返回值。

## 进程表按块扩容

句柄里存的是运行期内部索引，不是原始系统句柄。进程表按每块 128 项动态扩容，同时运行的子进程数没有固定上限；只有扩容失败（内存不足）才抛 10112 号（`too many running child processes`）。

`process.start` 不接管三个标准流（输入、输出、错误）；子进程沿用调用方当前的工作目录与环境变量。

要换一个目录、或者把子进程的输出读回程序，用 `process.run`：第二个参数是工作目录，空文本表示沿用当前目录；返回值的 `stdout` 与 `stderr` 是 `Bytes`，要当作文本使用就交给 `text.from_bytes`。

```nf
let r:ProcessResult = process.run("cmd.exe /c echo hello", "")
console.print(r.exit_code, " ", text.from_bytes(r.stdout))
```


## 参见

- [环境变量与当前目录](/stdlib/052_environment)：`process.start` 起的子进程沿用这里读到的工作目录与环境变量
- [路径](/stdlib/051_path)：`process.start` 的命令行里路径带空格时要自己写引号
- [TCP 套接字](/stdlib/057_net)：`Socket` 与 `Listener` 同样是操作系统给出的资源
- [值与存放](/reference/038_memory)：句柄归名字的规则与它管的释放动作
- [错误信息索引](/tools/060_errors)：10110、10111、10112 三句报错的原文
