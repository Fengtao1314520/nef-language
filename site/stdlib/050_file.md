# 读写文件

`file` 组负责文件系统操作，包括整个文件的读写与删除、属性查询、按字节偏移读写、目录创建/重命名/复制以及目录树遍历。

本页涵盖 `file` 组的 23 个函数以及 `FileReader` 句柄的 2 个方法。由于这些函数的首个参数通常是路径字符串而不是被操作对象，因此均采用组函数形式调用。

路径字符串处理、环境变量与子进程分别见[路径](/stdlib/051_path)、[环境变量与当前目录](/stdlib/052_environment)和[进程](/stdlib/053_process)。默认情况下，`file.read` 按 UTF-8 解码文本并丢弃开头的 BOM；写入时始终输出不带 BOM 的 UTF-8 字节。如需处理原始二进制数据，请使用字节读写函数。

## file

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `file.read(path)` | `string` | 10041、10044、10051、10091 | 读取整个文本文件。读取失败抛 10041（`cannot read this file`），路径非法抛 10051（`this path is not usable on this machine`），非合法 UTF-8 抛 10044，超过运行期块大小上限或内存不足抛 10091（`cannot get memory from the operating system`） |
| `file.open_lines(path)` | `FileReader` | 10041、10051、10091、10125 | 打开文本文件用于逐行流式读取，返回独占的 `FileReader` 句柄；作用域结束时自动释放文件句柄与读缓冲 |
| `file.write(path, text)` | 没有 | 10042、10051 | 覆盖写入整个文件；写入失败抛 10042 |
| `file.append(path, text)` | 没有 | 10042、10051 | 在文件末尾追加内容，文件不存在时新建；失败抛 10042 |
| `file.exists(path)` | `boolean` | 10051 | 检查路径是否存在。仅在路径无法提交给系统（空串、超过 32767 个宽字符或含非法字符）时抛 10051（`this path is not usable on this machine`） |
| `file.remove(path)` | 没有 | 10041、10051 | 删除文件；失败时抛 10041 |
| `file.size(path)` | `int` | 10043、10045、10051 | 返回文件字节数。路径不存在抛 10045，传入目录抛 10043 |
| `file.modified(path)` | `int` | 10043、10045、10051 | 返回最后修改时间（自 1970-01-01 起的秒数，与 `time.now()` 基准相同） |
| `file.is_readonly(path)` | `boolean` | 10043、10045、10051 | 查询文件系统的只读属性标记 |
| `file.list_names(dir)` | `list<string>` | 10043、10051 | 列出目录下的条目名（不含 `.` 与 `..`，不保证顺序）；超长无法转换的条目会被跳过且不报错 |
| `file.list_names_paths(dir)` | `list<string>` | 10043、10051 | 与 `list_names` 相同，但返回值已拼接目录前缀，可直接用于打开文件；超长条目同样会被跳过 |
| `file.read_bytes_from(path, at, count)` | `string` | 10041、10051 | 从第 `at` 字节开始读取，最多 `count` 字节；偏移超出文件末尾时返回空字符串 |
| `file.write_at(path, at, text)` | 没有 | 10042、10051 | 从第 `at` 字节开始覆盖写入，不改变其后内容；文件不存在时不会创建 |
| `file.read_bytes(path)` | `Bytes` | 10041、10051、10091 | 读取整个文件的原始字节，不校验 UTF-8 也不丢弃 BOM；传入目录抛 10041，超出块大小上限或内存不足抛 10091 |
| `file.write_bytes(path, data)` | 没有 | 10042、10051 | 将整块 `Bytes` 覆盖写入文件，文件不存在时新建 |
| `file.make_directory(path)` | `boolean` | 10046、10051 | 创建单个目录。本次新建返回 `true`，路径已存在（包括同名文件）返回 `false`；父目录不存在时抛 10046，不会递归创建 |
| `file.ensure_directories(path)` | `boolean` | 10051 | 递归创建缺失的各级目录。目录齐全（含原本已存在）返回 `true`，无法创建（如中间层级为同名文件或无写入权限）返回 `false`；以 `\\` 开头的网络路径返回 `false` |
| `file.is_directory(path)` | `boolean` | 10051 | 判断路径是否为目录；路径不存在时返回 `false`，不抛错 |
| `file.rename(source, target)` | 没有 | 10047、10051 | 重命名或在同卷内移动路径；目标已存在或源不存在均抛 10047 |
| `file.remove_directory(path)` | 没有 | 10041、10051 | 删除空目录；目录非空时抛 10041（`cannot delete this directory`） |
| `file.copy(source, target)` | 没有 | 10041、10042、10051 | 复制文件，目标已存在时覆盖。源文件无法打开抛 10041，目标写入失败（含目标为目录）抛 10042 |
| `file.list_names_tree(root)` | `list<string>` | 10043、10051 | 递归列出目录下所有文件与子目录的可直接打开路径（不含 `.`、`..` 和 `root` 本身），顺序依系统返回而定。为防符号链接或挂载点成环，深度限制为 64 层，超限抛 10051（`directory nesting is deeper than 64 levels`） |
| `file.remove_tree(root)` | 没有 | 10041、10043、10051 | 递归删除目录树（先删文件，再逆序删空目录，最后删 `root`）。删除失败抛 10041，根不存在或非目录抛 10043；超过 64 层抛 10051（已删除部分不会回滚） |

## FileReader

`file.open_lines(path)` 返回 `FileReader` 句柄，适合逐行处理大文件。

每次调用 `read_line()` 仅将当前行加载到语言堆中，并自动剥离首行 UTF-8 BOM；它兼容 `\n` 与 `\r\n` 行尾、空行、跨 4 KiB 缓冲的多字节 UTF-8 字符以及末尾无换行的情况。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `FileReader.read_line()` | `string` | 10041、10044、10124 | 读取下一行并去掉行尾 `\n` 或 `\r\n`；空行返回 `""`，到达文件末尾返回 `null`。非合法 UTF-8 抛 10044；已关闭或无效句柄抛 10124 |
| `FileReader.close()` | 没有 | 不抛 | 立即关闭底层文件句柄并释放读缓冲；重复调用无副作用，后续再调用 `read_line()` 会抛 10124。未显式关闭时也会在作用域结束或异常展开时自动关闭 |

上述 23 个函数按用途分为几组：前 6 个负责整文件读写、逐行打开与删除；中间 7 个负责属性查询、目录列出与按偏移读写；接着 2 个负责原始字节读写；最后 8 个负责目录操作、文件复制与目录树遍历/删除。

写入文件时不会自动创建父目录；如果父目录不存在，`file.write` 会抛出 10042。如需先创建缺失的目录层级，请调用 `file.ensure_directories`（递归创建）或 `file.make_directory`（仅创建最后一级）。

```nf
let dir:string = "报告/一月"
console.print(file.ensure_directories(dir))

let deep:string = dir + "/汇总.txt"
file.write(deep, "一月汇总")
console.print(file.is_directory(dir))

let copy:string = dir + "/副本.txt"
file.copy(deep, copy)
console.print(file.read(copy), file.exists(deep))
```

```text
true
true
一月汇总 true
```

注意区分两个目录创建函数的返回值：`file.ensure_directories` 返回 `true` 表示目标路径的目录现已齐全（原本已存在也返回 `true`）；而 `file.make_directory` 返回 `true` 仅表示本次调用新建了目录（已存在则返回 `false`）。

`file.exists` 与 `path.exists` 语义完全一致，除路径本身非法时抛 10051 外仅返回 `true` 或 `false`。

```nf
let name:string = "笔记.txt"

if (file.exists(name)) {
    let body:string = file.read(name)
    console.print("已经有过，长度:", length(body))
} else {
    file.write(name, "第一行\n")
    console.print("写了")
}

file.append(name, "第二行\n")
```

`file.write` 会覆盖原文件，而 `file.append` 则以追加模式在文件末尾写入，不会覆盖已有内容。`file.remove` 仅用于删除文件；如果传入目录，系统调用会失败并抛出 10041，删除空目录请使用 `file.remove_directory`。

## 属性、目录、分块

`file.size`、`file.modified` 和 `file.is_readonly` 仅适用于文件：传入目录抛 10043，路径不存在抛 10045。由于 `file.modified` 与 `time.now()` 使用同一秒级基准，两者可以直接比较；如需换算为天数，除以 `86400` 即可。

```nf
let p:string = "分块.txt"

file.write(p, "一二三四五六七八九十")
console.print(file.size(p))                       // 30
console.print(file.is_readonly(p))                   // false
console.print(file.modified(p) <= time.now())     // true
```

`file.list_names` 返回目录下的条目名，`file.list_names_paths` 返回带目录前缀的路径；两者都只查看当前目录而不递归子目录，结果不含 `.` 与 `..` 且不保证顺序。

```nf
for (n:string in file.list_names(environment.current_directory())) {
    console.print(n)
}
```

分块读写函数的偏移和长度均按**字节**而非码点计算。例如 `file.read_bytes_from(p, 0, 9)` 读取前 9 个字节；如果末尾截断了多字节 UTF-8 字符，该不完整字节会被舍弃，因此返回长度可能略小于请求值。

```nf
let p:string = "分块.txt"

file.write(p, "一二三四五六七八九十")
let head:string = file.read_bytes_from(p, 0, 9)
console.print(head, length(head))                 // 一二三 3
file.write_at(p, 0, "甲")
console.print(file.read_bytes_from(p, 0, 6))            // 甲二
console.print(file.size(p))                       // 30
```

`file.write_at` 仅覆盖指定偏移处的字节，不会截断文件；如需整体替换请用 `file.write`，末尾追加请用 `file.append`。相比会一次性载入整个文件的 `file.read`，分块读取更适合逐段处理大文件。

## 字节读写

`file.read` 会校验 UTF-8 合法性，因此遇到 `FF FE`（UTF-16 LE BOM）等非 UTF-8 字节时会抛出 10044。读取图片、构建产物等二进制文件时，请使用 `file.read_bytes`；它返回 `Bytes`，既不校验编码也不丢弃 BOM。

```nf
let p:string = "字节.bin"

let buf:Bytes = bytes.allocate(4)

for (i:int from 0 until 4) {
    buf[i] = i as byte
}
file.write_bytes(p, buf)
let back:Bytes = file.read_bytes(p)
console.print(length(back), back[0], back[3])      // 4 0 3
```

`Bytes` 的成员与越界规则见[字节块](/stdlib/047_bytes)。由于不做隐式类型转换，写入 `buf[i]` 时需使用 `i as byte`。

`file.write_bytes` 与 `file.write` 行为一致：文件存在则覆盖，不存在则新建，写入失败抛 10042。由于 `Bytes` 每元素仅占 1 字节，内存占用与文件大小基本一致；如需分批处理超大文件，可改用 `file.read_bytes_from`。

## 编码与换行

| 事项 | 规则 |
| --- | --- |
| 读取 | 按 UTF-8 解析，丢弃开头的 BOM（`U+FEFF`） |
| 不是合法 UTF-8 | 抛 10044 |
| 写出 | 统一输出不带 BOM 的 UTF-8 |
| 行尾 | 原样保留 `\r\n`，不自动转换为 `\n`；按行处理时需用 `split("\n")` 并去除行尾回车符 |
| 按字节的两个函数 | `file.read_bytes`、`file.write_bytes` 不校验 UTF-8、不丢弃 BOM、不修改行尾，按原始字节读写 |

```nf
method lines_of(body:string):list<string> {
    let out:list<string> = []

    for (one:string in body.split("\n")) {
        out.add(one.trim())
    }
    return out
}

console.print(length(lines_of("甲\u000D\n乙")))   // 2
```

由于 `trim()` 会将行尾的回车符作为空白移除，大多数场景无需单独处理 `\r`；另需注意，如果文本以换行符结尾，`split("\n")` 会在末尾多出一个空字符串。

## 未提供的写法

`file.list_names` 与 `file.list_names_paths` 仅列出当前目录。如需递归遍历或删除整个目录树，请使用 `file.list_names_tree` 与 `file.remove_tree`；两者在嵌套深度超过 64 层时都会抛出 10051 而不会静默跳过。

此外，标准库不提供 POSIX 文件权限位或八进制模式操作；本页属性说明以 Windows 为准，`file.is_readonly` 查询的是 Windows 的只读标记。

## 练习

将[应用与入口](/learn/022_start)一课中的 `hello.nf` 改写为读取命令行传入的路径，并输出其文件名、扩展名和行数；如果路径不存在，请输出提示信息而非抛出未捕获错误。

## 参见

- [路径](/stdlib/051_path)：`path` 组六个函数处理路径的写法
- [环境变量与当前目录](/stdlib/052_environment)：`environment` 组六个函数读取环境变量与当前目录
- [进程](/stdlib/053_process)：`process` 组启动另一个程序、等待它的退出码
