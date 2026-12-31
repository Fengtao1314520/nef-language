# 进程

`process` 组用于**启动、等待和终止子进程**，并提供 `process.run` 与 `process.exec` 用于同步执行并捕获输出。通过 `process.start` 启动子进程会返回 `Process` 句柄，在其上可调用 `wait()` 与 `close()`。

使用 `process.start` 启动时，子进程的输出直接写入当前终端；如果需要将子进程的标准输出和标准错误读回程序，请使用 `process.run` 或 `process.exec`，它们会同步等待进程结束并返回包含退出码与两条 `Bytes` 输出流的 `ProcessResult`。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `process.start(command_line)` | `Process` | 10111 | 启动子进程。命令行原样交给系统，不自动拆分参数或添加引号（路径含空格时需自行写 `"C:/Program Files/…/chrome.exe"`）。命令行空串、超长或启动失败时抛 10111（`failed to start process`），消息含系统原始错误码 |
| `p.wait()` | `int` | 10110、10092 | 阻塞等待子进程结束并返回其退出码（不会将非零退出码视为错误）。等待或读取退出码失败抛 10110（`failed to wait for process`、`failed to read process exit code`），含系统原始错误码；句柄已失效抛 10092 |
| `p.close()` | 没有 | 不抛 | 若子进程仍在运行则终止它，随后关闭句柄并将该变量置为空句柄。对已结束的进程重复调用无副作用（不检查系统返回值） |
| `process.run(command_line, working_dir)` | `ProcessResult` | 10111、10116、10117、10118、10110 | 同步启动子进程并收集结果（字段：`exit_code`、`stdout`、`stderr`）。`working_dir` 省略或为空时沿用当前目录。两条管道并行读取，避免单管写满死锁。启动失败抛 10111，建管失败 10116，起读线程失败 10117，缓冲内存不足 10118，等待失败 10110 |
| `process.exec(path, args = [], timeout_ms = 0)` | `ProcessResult` | 10111、10116、10117、10118、10110、10123 | 以分离的可执行文件路径与参数列表启动子进程（按平台规则自动转义，不经过 shell）；`timeout_ms > 0` 时启用超时等待，超时先终止进程并排空关闭全部管道，再抛 10123；非零退出码正常写入 `exit_code` 返回 |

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

`p.wait()` 原样返回子进程的退出码，不会把非零值当作异常抛出；如果需要判断命令是否成功，请自行检查 `if (p.wait() != 0)`。当等待失败或无法获取退出码时抛出 10110（消息中附带系统原始错误码），句柄已失效时抛出 10092。

## 句柄的三处特别之处

`Process` 与 [TCP 套接字](/stdlib/057_net)中的 `Socket`、`Listener`，以及 `Thread`、`HttpStream`、`FileReader` 同属系统资源句柄。这类类型持有的是操作系统资源而非普通堆对象，具有以下三个特点：

1. **单一所有权**：每个 `Process` 仅有一个持有者，不能放入列表，也不能装箱为 `object`。
2. **打印格式**：直接打印 `Process` 时仅输出类型名 `Process`，因为系统进程 ID 每次运行都不同。
3. **自动回收**：离开作用域时，**尚未等待过的子进程会被直接终止并释放句柄**。调用 `close()` 可以提前终止并置空句柄；对已结束的进程再次调用 `close()` 不会报错。

## 进程表按块扩容

句柄内部保存的是运行期索引而非原始系统句柄。进程表按每块 128 项动态扩容，没有固定上限；仅在内存不足导致扩容失败时抛出 10112（`too many running child processes`）。

`process.start` 不会接管标准输入、输出或错误流，子进程默认沿用父进程的工作目录与环境变量。如需指定工作目录或读取输出，请使用 `process.run`：其第二个参数为工作目录（空字符串表示沿用当前目录），返回的 `stdout` 与 `stderr` 均为 `Bytes`，如需转为字符串可调用 `text.from_bytes`。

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
