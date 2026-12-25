# 字节块

`Bytes` 表示一段连续内存中的字节序列，在调用 `bytes.allocate(size)` 时确定总长度；创建后只能修改内容，不能改变长度。它是语言内建的引用类型，遵循[值与存放](/reference/038_memory)中的所有权规则。

虽然也可以用 `list<byte>` 存放字节，但列表中的每个元素占用 8 字节（例如 5,607,424 字节的数据会占用 98,205,840 字节）；而 `Bytes` 没有这项开销，实际占用的内存与字节数一致。

`Bytes` 本身不校验字符编码，只保存原始字节。编码校验仅在转为字符串时执行：调用 `text.from_bytes` 时如果遇到非法 UTF-8 序列会抛出 10044；而 `bytes.from_base64` 直接处理二进制数据，不会校验 UTF-8。

因此，进行二进制计算、文件读写或网络传输时使用 `Bytes`；需要按文本处理时，再通过 `text.from_bytes` 转换为 `string`。`text.to_bytes`、`text.from_bytes`（[文本处理](/stdlib/046_text)）以及 `file.read_bytes`、`file.write_bytes`（[读写文件](/stdlib/050_file)）均使用 `Bytes`。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `bytes.allocate(size)` | `Bytes` | 10030 | 分配指定长度的字节块并将内容初始化为 0。长度为负数时抛 10030（`the number of bytes requested by bytes.allocate cannot be negative`） |
| `length(value)` | `int` | 不抛 | 返回字节数。与容器和字符串一样使用全局函数，不是点号方法 |
| `b[i]` | `byte` | 10031 | 读取第 `i` 个字节（取值 `0`～`255`）。越界时抛 10031（`index out of bounds`） |
| `b[i] = 字节` | 没有 | 10031 | 写入第 `i` 个字节。超出 `0`～`255` 的字面量会在编译期报错；整数变量须先通过 `as byte` 转换 |
| `b.slice(start, end)` | `Bytes` | 10031 | 截取 `[start, end)` 范围并返回新字节块。起点为负、`end` 越界或 `start > end` 时抛 10031；`start == end` 时返回空字节块 |
| `b.to_base64()` | `string` | 不抛 | 按 RFC 4648 标准表编码为 Base64 字符串（含 `=` 填充）；空字节块返回空字符串 |
| `bytes.from_base64(encoded)` | `Bytes` | 10014 | 按 RFC 4648 标准表解码为字节块。长度非 4 的倍数、`=` 位置错误或含非法字符时抛 10014；不校验 UTF-8，也不抛 10044 |
| `bytes.join(parts)` | `Bytes` | 10092 | 按顺序拼接列表中的多个字节块并返回新字节块；任一元素为空句柄时抛 10092，空列表返回空字节块 |
| `bytes.deflate_compress(data)` | `Bytes` | 不抛 | 编码为 RFC 1951 deflate 流（静态 Huffman、32 KiB LZ77 窗口）。只读输入，返回新字节块 |
| `bytes.deflate_decompress(data)` | `Bytes` | 10119 | 解码 RFC 1951 deflate 或 RFC 1950 zlib 流。流格式非法或带预置字典时抛 10119；不校验 zlib 的 Adler-32 |
| `bytes.gzip_compress(data)` | `Bytes` | 不抛 | 编码为 RFC 1952 gzip 容器（10 字节头、deflate 流、CRC32 与原始长度）；时间戳与文件名留空，只读输入 |
| `bytes.gzip_decompress(data)` | `Bytes` | 10119 | 解码 RFC 1952 gzip 容器，跳过可选头并校验 CRC32 与长度；出错时抛 10119，只读输入 |

打印 `Bytes` 时会输出形如 `[65, 255, 0]` 的十进制字节列表，空字节块输出 `[]`。对 `null` 句柄调用方法会抛出 10092，直接打印空句柄会输出 `null`，这与容器的规则一致。

## 所有权与相等比较

将 `Bytes` 赋值给新变量、存入列表或写入类字段时，都会发生所有权转移；离开作用域后其内存会自动释放。相等比较检查的是“是否为同一块内存”，而不是逐字节比较内容，这与容器相同；如需比较内容，请自行遍历比较。

由于哈希值需要随内容保持稳定，而 `Bytes` 的内容可变且按引用身份比较，因此 `Bytes` 不能装箱为 `object`（`b as object` 会导致编译错误），也不能作为字典的键或集合的元素。

## 创建、写入与截取

```nf
let head:Bytes = bytes.allocate(4)
head[0] = 72
head[1] = 105
console.print(length(head), head)
let cut:Bytes = head.slice(0, 2)
console.print(cut)
console.print(text.from_bytes(cut))
```

```text
4 [72, 105, 0, 0]
[72, 105]
Hi
```

## Base64 编码与拼接

调用 `to_base64()` 可将字节块编码为适合嵌入 JSON 的 Base64 字符串；调用 `bytes.from_base64` 可将其解码回字节块。使用 `bytes.join` 可将多段字节块（例如分片接收的网络数据）合并为一块连续内存。

```nf
let b:Bytes = "甲a".to_bytes()
console.print(b.to_base64(), bytes.from_base64("/w=="))
let first:Bytes = b.slice(0, 3)
let rest:Bytes = b.slice(3, 4)
console.print(bytes.join([take first, take rest]))
console.print(bytes.join([]))
```

```text
55SyYQ== [255]
[231, 148, 178, 97]
[]
```

`bytes.from_base64` 不会校验 UTF-8 编码，因此 `"/w=="` 会被直接解码为 `[255]`。如果使用 `text.from_base64` 解码相同的字符串，则会因为 UTF-8 校验失败而抛出 10044。处理二进制数据时应选择 `bytes.from_base64`，需要文本时再选择 `text.from_base64`。

## 按位置遍历

遍历字节块需要通过索引循环实现：`for (i:int from 0 until length(b))`。目前不支持 `for (x:byte in b)` 写法（可迭代类型仅限三种容器与字符串）。

## 参见

- [文本处理](/stdlib/046_text)：`text.to_bytes`、`text.from_bytes` 与 `text` 一侧的 Base64 编码函数
- [读写文件](/stdlib/050_file)：`file.read_bytes`、`file.write_bytes` 收发同一种字节块
- [错误信息索引](/tools/060_errors)：10030、10031、10014、10092、10044 各条的报错原文
