# 字节块

`Bytes` 是一段连续内存的字节块：每个位置存一个字节，总长度在 `bytes.allocate(size)` 这一步确定，创建之后只修改内容，不修改长度。

`Bytes` 是语言自带的内建引用类型，遵循[值与存放](/reference/038_memory)里的所有权约定。

同样的内容放进 `list<byte>` 也放得下，只是容器的这种存法每个位置要占 8 个字节：5,607,424 个字节的数据要占 98,205,840 个字节。

`Bytes` 没有这笔额外开销，占多少内存就用多少内存。

`Bytes` 不校验编码：字节块里放着的只是字节，这串字节是不是合法的 UTF-8，类型本身不过问。

校验发生在把字节转换成文本的时刻：`text.from_bytes` 转换前要过一次 UTF-8 校验，不合法时抛 10044 号；`bytes.from_base64` 解出的字节不做校验，因为该函数接收的就是二进制本身。

与 `string` 的分工按用途划分：要做计算、存进文件、通过网络发送出去，用 `Bytes`；要把内容当作文本继续读取，先用 `text.from_bytes` 转换成 `string`。

`text.to_bytes`、`text.from_bytes`（[文本处理](/stdlib/046_text)）与 `file.read_bytes`、`file.write_bytes`（[读写文件](/stdlib/050_file)）返回和接收的都是 `Bytes`。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `bytes.allocate(size)` | `Bytes` | 10030 | 创建一块指定长度的字节块，内容先全部置零。长度为负数时抛 10030 号（`the number of bytes requested by bytes.allocate cannot be negative`） |
| `length(value)` | `int` | 不抛 | 返回字节的个数。与三种容器、文本的写法相同，不是点号成员 |
| `b[i]` | `byte` | 10031 | 读取第 i 个字节，取值 0 到 255。越界抛 10031 号（`index out of bounds`） |
| `b[i] = 字节` | 没有 | 10031 | 把一个字节写入指定位置。超出 0 到 255 的字面量在编译期拒绝；整数变量须先 `as byte` |
| `b.slice(start, end)` | `Bytes` | 10031 | 截取 `[start, end)` 并返回新的字节块。起点为负、`end` 超出长度或 `start > end` 抛 10031 号；`start == end` 返回空字节块 |
| `b.to_base64()` | `string` | 不抛 | 按 RFC 4648 标准表编码为 Base64 文本（含 `=` 补齐）。空字节块返回空文本 |
| `bytes.from_base64(encoded)` | `Bytes` | 10014 | 按 RFC 4648 标准表解码为字节块。长度非 4 的倍数、`=` 位置错误或含非法字符抛 10014 号；不校验 UTF-8，不抛 10044 |
| `bytes.join(parts)` | `Bytes` | 10092 | 按顺序将列表中的多块字节拼接为一块新字节块；任一元素为空句柄抛 10092，空列表返回空字节块 |
| `bytes.deflate_compress(data)` | `Bytes` | 不抛 | 编码为 RFC 1951 deflate 流（静态 Huffman、32 KiB LZ77 窗口）。输入只读，返回新字节块 |
| `bytes.deflate_decompress(data)` | `Bytes` | 10119 | 解码 RFC 1951 deflate 或 RFC 1950 zlib 流。非法流或带预置字典抛 10119；不校验 zlib 的 Adler-32 |
| `bytes.gzip_compress(data)` | `Bytes` | 不抛 | 编码为 RFC 1952 gzip 容器（十字节头、deflate 流、CRC32 与原始长度）；时间戳与文件名留空，输入只读 |
| `bytes.gzip_decompress(data)` | `Bytes` | 10119 | 解码 RFC 1952 gzip 容器，跳过可选头并校验 CRC32 与长度；有错抛 10119，输入只读 |

输出形如 `[65, 255, 0]`：每个位置输出一个十进制数，空的字节块输出 `[]`。

在 `null` 句柄上调用方法抛 10092 号，直接输出一个空句柄得到 `null`，这两条与三种容器的规则相同。

## 所有权与相等比较

把一个字节块赋给新变量、存入列表或写入类字段，都会发生所有权转移；离开作用域时内存自动释放。

判断相等比较的是“是不是同一块字节”，不比较内容：要比较内容得自己写一段循环，这一点与三种容器相同。

`Bytes` 句柄不能装箱为 `object`（`b as object` 是编译错误），也不能作为字典的键与集合的成员。

句柄比较的是身份，不是内容。

散列值要随内容保持稳定，而字节块的内容还能修改，所以 `Bytes` 句柄既不能装箱为 `object`，也不能当字典的键。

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

要把一块字节写成能放进 JSON 的 Base64 编码字符，调用 `to_base64()`；反过来把编码好的文本读取回一块字节，用 `bytes.from_base64`。

把两块合并成一块用 `bytes.join`：网络上一段一段接收的数据要连续存放，靠的就是这个函数。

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

`bytes.from_base64` 解出来的字节不校验编码：`/w==` 解出的 `255` 在这里是一块字节序列里的内容。

同样的文本用 `text.from_base64` 解码，就要过一次 UTF-8 校验，校验不过抛出 10044 号错误。

选择哪一种由编写者决定：要做计算、存进文件、发送出去，选 `Bytes`；要当作文本继续读取，选 `text.from_base64`。

## 按位置遍历

要依次访问每一个位置，用带下标的计数循环：`for (i:int from 0 until length(b))`。

`for (x:byte in b)` 这种写法不支持：能按位置遍历的四种类型是三种容器与文本。

## 参见

- [文本处理](/stdlib/046_text)：`text.to_bytes`、`text.from_bytes` 与 `text` 一侧的 Base64 编码函数
- [读写文件](/stdlib/050_file)：`file.read_bytes`、`file.write_bytes` 收发同一种字节块
- [错误信息索引](/tools/060_errors)：10030、10031、10014、10092、10044 各条的报错原文
