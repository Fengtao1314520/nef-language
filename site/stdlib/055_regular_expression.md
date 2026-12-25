# 正则表达式

`regular_expression` 组包含 4 个函数，用于在字符串中执行正则匹配、查找、替换和切分。支持的模式语法均列于下文表格中；超出该范围的语法会在运行期抛出 10071。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `regular_expression.matches(text, pattern)` | `boolean` | 10071 | 判断 `pattern` 是否能在 `text` 中匹配成功 |
| `regular_expression.find(text, pattern)` | `list<string>` | 10071 | 按出现顺序返回所有匹配到的子串 |
| `regular_expression.replace(text, pattern, replacement)` | `string` | 10071 | 将 `text` 中所有非空匹配替换为 `replacement`，返回新字符串 |
| `regular_expression.split(text, pattern)` | `list<string>` | 10071 | 按匹配到的分隔符切分字符串 |

四个函数都在**运行期**抛出 10071（因为模式参数支持运行时变量或拼接，无法在编译期静态校验）。语法出错时，错误消息会包含具体位置与原因，例如 `regular_expression 的字符组没有收尾的 ]`，可通过 `try`/`catch` 捕获。

```nf
let code:string = "let total:int = 0"

console.print(regular_expression.matches(code, "let\\s+\\w+"))
console.print(regular_expression.replace(code, "total", "count"))
console.print(regular_expression.split(code, " ")[0])
```

```text
true
let count:int = 0
let
```

因为模式是普通字符串字面量，其中的反斜杠需要按字符串规则转义，例如正则中的 `\s` 必须写成 `"\\s"`。`regular_expression.find` 返回 `list<string>`，可以直接打印或按索引读取：

```nf
let code:string = "let total:int = 0"

let found:list<string> = regular_expression.find(code, "\\w+")
console.print(found)
console.print(length(found), found[0], found[3])
```

```text
["let", "total", "int", "0"]
4 let 0
```

## 表达式里能写什么

| 类别 | 写法 |
| --- | --- |
| 字符本身 | 多数字符匹配自身。`\` 后跟非字符类符号时表示字面字符，如 `\\`、`\.`、`\*`、`\[` |
| 字符类 | `\d` 数字、`\w` 字母/数字/下划线、`\s` 空白；大写 `\D`、`\W`、`\S` 为对应取反 |
| 字符组 | `[abc]`、`[a-z]`、`[^a-z]`。`-` 位于开头或末尾时匹配自身；`]` 位于第一位时匹配自身 |
| 任意字符 | `.` 匹配任意单个字符（包括换行符） |
| 量词 | `*`（0 次或多次）、`+`（1 次或多次）、`?`（0 次或 1 次），均为贪婪匹配 |
| 分组与选择 | `( ... )` 仅用于分组，不产生捕获组；`a\|b` 返回最先匹配的分支 |
| 锚点 | `^` 匹配文本开头，`$` 匹配文本末尾；不支持多行模式 |

目前不支持量词范围 `{2,5}`、非贪婪匹配 `*?`、反向引用 `\1`、扩展分组 `(?...)`（命名捕获、忽略大小写、先行断言等）以及词边界 `\b`。使用非法或不支持的语法会抛出 10071。

`.` 与字符组均按**单个码点**匹配，汉字会被视为一个字符。但 `\d`、`\w`、`\s` 仅识别 ASCII 字符；如需匹配汉字，请直接写入字符组中（例如 `[中甲]`）。

## 空匹配的处理

对于 `"x?"` 这类可能产生空匹配的模式，`regular_expression.find`、`regular_expression.replace` 和 `regular_expression.split` 会跳过空匹配并将查找位置向前推进一个字符，避免在每个字符之间插入空结果：

```nf
console.print(regular_expression.replace("abc", "x?", "-"))
console.print(length(regular_expression.find("abc", "x?")))
console.print(regular_expression.matches("abc", "x?"))
for (seg:string in regular_expression.split("abc", "b|c")) {
    console.print("[" + seg + "]")
}
```

```text
abc
0
true
[a]
[]
[]
```

`regular_expression.matches` 不受此规则影响：空匹配同样视为匹配成功，因此第三行输出 `true`。最后三行是 `"b|c"` 切分 `"abc"` 得到的三个元素（`a`、`""`、`""`），分隔符本身会被丢弃，但切出的空段都会保留。

## 只有组函数写法

由于这四个函数涉及模式解析并可能返回非字符串类型，因此统一采用组函数形式调用，不提供 `string.match(...)` 等点号方法。例如，`regular_expression.matches("123", "^\\d+$")` 返回 `true`，而 `regular_expression.matches("123abc", "^\\d+$")` 返回 `false`（`$` 要求匹配到达文本末尾）。

## 参见

- [文本处理](/stdlib/046_text)：不带模式的切分、替换与查找
- [错误信息索引](/tools/060_errors)：10071 号的报错原文
- [命令行工具](/tools/059_cli)：`nf check` 检查到哪一步为止
