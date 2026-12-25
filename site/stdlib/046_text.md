# 文本处理

`text` 组的 API 分为两类：作用于字符串本身的成员采用点号调用，涉及类型转换或批量操作的函数则挂载在 `text` 组名下。

在全部 26 个成员中，18 个属于 `string` 类型：

- **查找与判断**：`contains`、`index_of`、`last_index_of`、`starts_with`、`ends_with`
- **变换与裁剪**：`to_upper`、`to_lower`、`trim`、`trim_start`、`trim_end`、`pad_start`、`pad_end`、`repeat`、`replace`
- **拆分与转换**：`split`、`slice`、`to_list`、`to_bytes`

其余 8 个为组函数：`text.join`、`text.to_int`、`text.to_float`、`text.to_int_in_base`、`text.from_bytes`、`text.to_base64`、`text.from_base64` 与 `text.escape_json`。

此外，语言本身还提供了 `+` 拼接、比较运算符、全局函数 `length`、码点索引 `s[i]` 以及 `for (ch:unicode in s)`。

注意两点：大小写转换与空白裁剪仅处理 ASCII 字符，且 `text.join` 只接受 `list<string>`。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `s.to_upper()`、`s.to_lower()` | `string` | 不抛 | 将字母转为大写或小写，仅处理 ASCII 字符 |
| `s.trim()` | `string` | 不抛 | 移除字符串两端的 ASCII 空白字符 |
| `s.split(separator)` | `list<string>` | 不抛 | 按指定分隔符切分字符串 |
| `text.join(parts, separator)` | `string` | 不抛 | `split` 的逆操作：用分隔符拼接字符串列表。参数必须是 `list<string>`，编译期会进行类型检查 |
| `s.contains(needle)` | `boolean` | 不抛 | 判断字符串是否包含指定子串 |
| `s.index_of(needle)` | `int` | 不抛 | 返回子串首次出现的码点索引；未找到时返回 `-1`，空子串返回 `0` |
| `s.starts_with(prefix)`、`s.ends_with(suffix)` | `boolean` | 不抛 | 判断字符串是否以指定子串开头或结尾；指定子串为空时均返回 `true` |
| `s.pad_start(width, padding)`、`s.pad_end(width, padding)` | `string` | 不抛 | 在开头或末尾填充至指定宽度（按码点计数，与 `length` 一致）。原串已达宽度时返回副本；填充串不足时会重复，末次按剩余宽度截断 |
| `s.replace(from, to)` | `string` | 不抛 | 替换匹配到的子串，返回新字符串 |
| `s.slice(start, end)` | `string` | 10031 | 按码点截取 `[start, end)` 范围的子串。索引为负、`start > end` 或 `end` 越界时均抛出 10031（`index out of bounds`） |
| `s.to_list()` | `list<unicode>` | 不抛 | 将字符串拆分为码点列表 |
| `text.to_int(text)` | `int` | 10012、10013 | 将文本解析为整数。格式非法时抛 10012（`text does not parse as a number`），超出 `int` 范围时抛 10013 |
| `s.last_index_of(needle)` | `int` | 不抛 | 从末尾向前查找子串最后一次出现的码点索引；未找到时返回 `-1`。空子串返回 `length(s)`，与 `index_of` 返回 `0` 对应 |
| `s.trim_start()`、`s.trim_end()` | `string` | 不抛 | 仅移除开头或末尾的空白。空白字符定义与 `trim` 相同，即空格、`\t`、`\n`、`\v`、`\f`、`\r`；全为空白时返回 `""` |
| `s.repeat(count)` | `string` | 10013 | 将字符串重复 `count` 次。`count <= 0` 时返回 `""` 且不抛错；结果长度溢出时抛 10013 |
| `s.to_bytes()` | `Bytes` | 不抛 | 返回字符串的 UTF-8 字节块（见[字节块](/stdlib/047_bytes)），不含 BOM；空字符串返回空字节块 |
| `text.from_bytes(data)` | `string` | 10044 | `to_bytes` 的逆操作。如果输入不是合法的 UTF-8，则抛 10044（`file is not valid UTF-8`），与 `file.read` 共用同一错误码 |
| `text.to_base64(text)` | `string` | 不抛 | 对字符串的 UTF-8 字节按 Base64 编码：每 3 字节输出 4 字符，末尾不足时用 `=` 补齐 |
| `text.from_base64(encoded)` | `string` | 10014、10044 | 将 Base64 解码为字符串。长度非 4 的倍数、`=` 出现在中间或含非法字符时抛 10014（`text does not parse as base64`）；解码字节非合法 UTF-8 时抛 10044 |
| `text.escape_json(text)` | `string` | 不抛 | 将字符串转义为 JSON 引号内部内容：`"` 与 `\` 前加 `\`，`\b`、`\t`、`\n`、`\f`、`\r` 转为短转义，其余小于 `0x20` 的控制字符转为小写 `\u00xx`，其他字符（含汉字）原样保留。返回值不含外层引号 |
| `text.to_int_in_base(text, base)` | `int` | 10012、10013 | 按指定进制解析整数（如 `ff` 按 16 进制解析为 `255`）。`base` 必须是编译期字面量 `2`、`8`、`10` 或 `16`。支持 `0`-`9`、`a`-`z`、`A`-`Z`，不允许空白、`0x` 前缀或小数点 |
| `text.to_float(text)` | `float` | 10012 | 解析浮点数：支持可选正负号、小数点（如 `.5`、`5.`）及 `e`/`E` 指数。不跳过前后空白（需先 `trim`）；最多取 17 位有效数字，溢出时返回正负无穷而不抛错 |
| `length(value)` | `int` | 不抛 | 返回字符串的码点个数 |

索引访问 `s[i]` 属于语言内建语法，越界时同样抛出 10031；由于字符串不可变，试图修改字符（如 `s[0] = 'X'`）会导致编译错误。完整的错误码说明见[错误信息索引](/tools/060_errors)。

```nf
let line:string = "  甲,乙,丙  "
let clean:string = line.trim()
let parts:list<string> = clean.split(",")

console.print(length(parts), text.join(parts, "|"))
console.print(clean.contains("乙"), parts[0].to_upper())
```

```text
3 甲|乙|丙
true 甲
```

处理一行以空格分隔的数字时，通常先用 `trim` 去除两端空白，再调用 `split` 切分，逐项通过 `text.to_int` 解析为整数，最后按需用 `text.join` 拼接：

```nf
let line:string = "  12 30 7  "
let parts:list<string> = line.trim().split(" ")
let sum:int = 0
for (p:string in parts) {
    sum = sum + text.to_int(p)
}

console.print(text.join(parts, "+"), sum)
```

```text
12+30+7 49
```

如果分隔符连续出现，中间会切出空字符串（例如 `"a,,b"` 会得到三个元素，中间元素为 `""`），而 `text.to_int("")` 会抛出 10012。

上例中分隔符均为单个空格，且两端经过了 `trim`，因此不会出现空串。解析小数时步骤相同，只需将 `text.to_int` 替换为 `text.to_float`：

```nf
let line:string = "  1.5 20 0.25  "
let parts:list<string> = line.trim().split(" ")
let sum:float = 0.0
for (p:string in parts) {
    sum = sum + text.to_float(p)
}

console.print(sum)
console.print("7".pad_start(3, "0"), "|", "月".pad_end(3, "·"), "|")
```

```text
21.75
007 | 月·· |
```

因为 `pad_start` 和 `pad_end` 按码点计数，所以上例将 `"月"` 补齐到 3 个码点，并在右侧追加了两个 `·` 字符。

## 文本与字节、base64 与进制

字符串在内存中按 UTF-8 编码存储。`s.to_bytes()` 会将其字节原样拷贝到 `Bytes` 对象中，`text.from_bytes` 则负责转回字符串，并在转换前校验 UTF-8 合法性；如果字节序列非法，会抛出 10044（与 `file.read` 共用同一错误码）。

`text.to_base64` 与 `text.from_base64` 同样基于 UTF-8 字节工作。

解码时若长度非 4 的倍数、`=` 出现在中间或含非法字符，抛 10014（`text does not parse as base64`）；若解码字节非合法 UTF-8，抛 10044。

```nf
let s:string = "甲a"
let bs:Bytes = s.to_bytes()
console.print(length(bs), bs[0], text.from_bytes(bs) == s)
console.print(text.to_base64(s), text.from_base64("YWJj"))
console.print(text.to_int_in_base("ff", 16), text.to_int_in_base("1010", 2))
```

```text
4 231 true
55SyYQ== abc
255 10
```

`text.to_int_in_base(text, base)` 与 [数值与数学](/stdlib/048_number) 中的 `number.to_string_in_base(value, base)` 互为逆操作。

它的进制参数必须是字面量，且只能是 `2`、`8`、`10` 或 `16`；传入表达式或其他值时，编译期会报错：`text.to_int_in_base radix must be written as a number literal, not a computed expression`。

`text.escape_json(text)` 用于将字符串转义为 JSON 字符串字面量内部的内容：它会转义 `"`、`\`、五个控制字符短写法（`\b`、`\t`、`\n`、`\f`、`\r`），并将其他小于 `0x20` 的控制字符转为 `\u00xx`。

非 ASCII 字符（包括汉字）直接保留，因为 `"甲"` 本身就是合法的 JSON；返回值不含两端引号，需由调用方自行添加。

```nf
console.print(text.escape_json("他说\"甲\"\t完了"))
console.print(text.escape_json("反斜杠 \\ 摆在这儿"))
```

```text
他说\"甲\"\t完了
反斜杠 \\ 摆在这儿
```

## 每次都生成新文本

字符串是不可变类型，每个方法都会返回新字符串，不会修改原对象；试图修改单个字符（如 `s[0] = 'X'`）会在编译期报错。

因此在循环中频繁使用 `s = s + x` 拼接长文本时，每轮都会分配新内存。批量拼接建议先存入 `list`，再用 `text.join` 合并。

## 按码点算

`length(s)`、`s[i]` 与 `s.slice(start, end)` 都以 Unicode 码点为单位，而不是字节。例如 `"中文abc"` 的长度为 5，`s[0]` 为 `'中'`。

由于字符串头部缓存了码点数量，`length(s)` 可以直接读取该值；但底层仍按 UTF-8 存储，因此 `s[i]` 需要从头扫描到目标码点。如果需要频繁按索引随机访问字符，建议先转为码点列表：

```nf
let chars:list<unicode> = "中文".to_list()

console.print(length(chars), chars[1])   // 2 文
```

在 `s.slice(start, end)` 中，如果 `start > end`（如 `s.slice(3, 1)`），同样会抛出 10031 而不会静默返回空串。`end` 允许等于字符串长度，表示一直截取到末尾。

## 大小写与空白只处理 ASCII

`to_upper` 与 `to_lower` 仅转换 ASCII 字母（`a`～`z` 和 `A`～`Z`），其余字符保持不变；`trim` 仅移除空格、`\t`、`\n`、`\v`、`\f` 和 `\r` 这六个字节。

这对中文没有影响，但带重音的拉丁字母不会被转换，例如 `"é".to_upper()` 仍返回 `"é"`，`"Ünïcode".to_upper()` 会得到 `"ÜNïCODE"`。

如果需要完整的 Unicode 大小写映射，请自行维护映射表。由于 UTF-8 续字节均大于 `0x80`，不会与 ASCII 字符冲突，因此逐字节扫描不会破坏多字节字符。

## 解析不成数字时抛出错误

`text.to_int` 属于文本解析而非类型转换，因此不使用 `as`。当字符串无法解析为整数时会抛出 10012，可通过 `catch` 捕获：

```nf
try {
    console.print(text.to_int("30"))
} catch (code, msg, at) {
    console.print("这不是数字:", code)
}

try {
    console.print(text.to_int("三十"))
} catch (code, msg, at) {
    console.print("这不是数字:", code)
}
```

```text
30
这不是数字: 10012
```

解析小数时直接调用 `text.to_float("3.14")` 即可，无需手动按 `.` 拆分计算。

## 切分与拼接

`s.split(separator)` 返回字符串列表（支持多字符分隔符），`text.join(parts, separator)` 则将其重新拼接。如果字符串以分隔符结尾，或存在连续分隔符，`split` 会保留对应的空字符串。

`text.join` 的第一个参数必须是 `list<string>`，传入 `list<int>` 会在编译期报错：`这里要的是 list<string>，给的是 list<int>；类型之间不自动转换`。

如果需要拼接数值，请先用 `number.to_string` 逐个转换后再放入列表。在 API 设计上，`s.split` 操作字符串自身，因此使用点号调用；`text.join` 将列表转换为字符串，因此使用组函数调用。

## 换行与空白

按行处理文件时，行尾可能带有回车符 `\r`。调用 `trim()` 会一并去除两端的空白与回车符，通常已足够使用。如果需要显式匹配回车符，由于转义表不包含 `\r`，请写成 `"\u000D"`。

## 练习

用 `split(",")` 切分 `"a,b,,c"` 后，返回列表中有几个元素？其中的空字符串分别对应原串中的哪一段？

## 参见

- [字节块](/stdlib/047_bytes)：`Bytes` 类型的创建、按下标读写、截取、Base64 编码与拼接
