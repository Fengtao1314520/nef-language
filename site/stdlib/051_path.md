# 路径

`path` 组包含 6 个函数，用于拼接路径、提取文件名/扩展名/父目录、判断是否为绝对路径以及检查路径是否存在。其中只有 `path.exists` 会访问文件系统，其余 5 个函数仅处理路径字符串本身。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `path.join(dir, name)` | `string` | 不抛 | 按本机习惯的分隔符拼接两个路径段；仅做字符串处理，不访问文件系统 |
| `path.file_name(path)` | `string` | 不抛 | 提取最后一段（包含扩展名）；整条路径全为分隔符时返回 `""` |
| `path.extension(path)` | `string` | 不抛 | 提取最后一段中最后一个点之后的扩展名；没有点时返回 `""` |
| `path.directory_name(path)` | `string` | 不抛 | 提取父目录路径（不含末尾分隔符）：`C:/work/demo.nf` 返回 `C:/work`，`a\b\c.nf` 返回 `a\b`。不含分隔符时返回 `""`；末尾带分隔符时（如 `C:/work/`）返回其上一级 `C:` |
| `path.is_absolute(path)` | `boolean` | 不抛 | 按字符串格式判断是否为绝对路径：以 `/` 或 `\` 开头，或以盘符加冒号开头（如 `F:/a`、`F:`、`F:a`）均返回 `true`。不检查磁盘是否真实存在（请用 `path.exists` 或 `file.exists`） |
| `path.exists(path)` | `boolean` | 10051 | 判断文件或目录是否存在；仅在路径本身非法（如空串）无法提交给系统时抛 10051 |

```nf
let full:string = path.join("docs", "notes.md")

console.print(path.file_name(full), path.extension(full))   // notes.md md
```

`path.join` 每次只接受 2 个参数，拼接多段路径时需要嵌套或连续调用。如果传入 4 个参数，会在编译期报错：`join takes 2 argument(s), got 4`。

```nf
let a:string = path.join("docs", "notes.md")
let b:string = path.join(a, "报告.txt")
let full:string = path.join("C:/work", "demo.nf")

console.print(a, path.file_name(b), path.extension(b))
console.print(path.directory_name(b), path.directory_name(full))
console.print(path.is_absolute(full), path.is_absolute(a))
```

```text
docs\notes.md 报告.txt txt
docs\notes.md C:/work
true false
```

在 Windows 上，`path.join` 会补入反斜杠 `\`。`path.is_absolute` 仅检查路径格式：带盘符与冒号的 `C:/work` 返回 `true`，而相对路径 `docs\notes.md` 返回 `false`。

## 分隔符怎么补

`path.join` 仅在两段之间缺少分隔符时才会补入一个，因此 `path.join("docs\\", "notes.md")` 与 `path.join("docs", "\\notes.md")` 都会返回 `docs\notes.md`，不会产生连续分隔符。如果任一参数为空字符串，则直接返回另一端的拷贝。

`path.file_name` 会先忽略末尾的分隔符，因此 `path.file_name("docs\\")` 返回 `docs`；只有整条路径全由分隔符组成时才返回 `""`。`path.extension` 只检查最后一段中位于中间的点号：`"n.tar.gz"` 返回 `"gz"`，而 `".nf"` 返回 `""`（开头的点属于文件名本身）。

## 两处容易出错

首先，`path.join` 在 Windows 上返回包含 `\` 的路径，不要将这种路径直接写入 `import` 语句（`import` 路径仅接受 `/`，且 `\` 在字符串字面量中是转义前缀）。

其次，`path.exists` 在路径合法但目标不存在时返回 `false`；只有路径本身无法提交给系统（空串、超出系统长度限制或包含非法字符）时才会抛出 10051，这与 `file.read` 的路径校验行为一致。

## 参见

- [读写文件](/stdlib/050_file)：`file.exists` 与 `path.exists` 的询问内容和返回值完全相同，`file.read` 对无效路径抛同一个 10051 号
- [环境变量与当前目录](/stdlib/052_environment)：`environment.current_directory()` 返回的也是本机习惯的写法
- [错误信息索引](/tools/060_errors)：10051 号那句报错的原文
