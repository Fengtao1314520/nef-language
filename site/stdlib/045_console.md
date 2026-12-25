# 屏幕输出与输入

`console` 组提供控制台输出和单行输入功能。输出分为两个流：`console.print` 写入标准输出，`console.print_error` 写入标准错误，两者的格式化规则完全相同。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `console.print(...values)` | 没有 | 不抛 | 接收任意多个参数，参数之间以单个空格分隔，末尾换行。由于变长参数未声明具体类型，不能直接传入无类型的 `null`，否则会在编译期报错。约定见[函数与调用](/reference/039_functions) |
| `console.print_error(...values)` | 没有 | 不抛 | 格式化规则与 `console.print` 完全一致，但输出到标准错误。重定向标准输出到文件时，提示或进度信息不会混入文件 |
| `console.read()` | `string` | 不抛 | 读取一行输入，返回值不含末尾换行符；空行返回 `""`，到达输入末尾（EOF）时返回 `null`。内部按 4 KiB 分块读取，换行符后的字节保留供下次调用使用；行缓冲按需倍增扩容，无 64 KiB 单行上限 |

```nf
console.print("这一行进文件")
console.print_error("这一行只是给人看")
console.print_error(3, 1.5, "甲")
```

如果将标准输出重定向到文件，只有第一行会写入文件，后两行仍输出到控制台的标准错误流。程序未捕获的运行期错误（报错原文 `error (10031): index out of bounds`，后面附带 `(at 文件:行:列)` 与调用链）同样写入**标准错误**，以免污染重定向后的标准输出文件。

```nf
let name:string = "阿明"
let age:int = 31

console.print(name, age, 1.5, true)
console.print()
console.print("下一行")
```

```text
阿明 31 1.5 true

下一行
```

## 每个值打印成什么样

| 类型 | 打印方式 |
| --- | --- |
| `int` | `42`、`-7` |
| `byte` | 该数值的十进制表示 |
| `boolean` | `true`、`false` |
| `unicode` | 字符本身 |
| `float` | 最短往返表示，始终包含小数点 |
| `string` | 字符串内容，不带引号 |
| `list` | 方括号包裹，元素之间以逗号加空格分隔，如 `[3, 1, 2]`；空列表输出 `[]` |
| `dict` | 花括号包裹，每项格式为 `键: 值`，如 `{"阿明": 31}`；空字典输出 `{}`；**不保证键的顺序** |
| `hashset` | 花括号包裹，仅输出元素，如 `{1, 2}`；空集合输出 `{}`；同样不保证顺序 |
| `struct` | 与字面量语法一致：`Point { x: 1, y: 2 }` |
| `class` | 与字面量格式一致，字段按声明顺序排列：`Bag { name: "甲", count: 3 }` |
| `object` | 拆箱后输出内部值的格式，不额外标注 `object` 类型 |
| 空句柄 | `null`。传入时必须使用带类型的空句柄变量（如 `let none:Bag = null`），因为变长参数未声明具体类型 |

没有任何字段的 `struct` 与 `class` 输出为 `Point { }`。当字符串位于容器元素或结构体/类字段中时会加上双引号，以便区分空字符串；而直接输出字符串时不会带引号。单个 `unicode` 字符无论在容器内还是在字段中都不带引号。

```nf
struct Point {
    x:int
    y:int
}

let nums:list<int> = [3, 1, 2]
let nested:list<list<int>> = [[1, 2], [3]]
let names:list<string> = ["阿明", "小满"]
let ages:dict<string, int> = {"阿明": 31}
let tags:hashset<int> = {7}
let empty:list<string> = []
let p:Point = Point { x: 1, y: 2 }
let box:object = p as object

console.print(nums, nested)
console.print(names, ages)
console.print(tags, empty)
console.print(p, box)
```

```text
[3, 1, 2] [[1, 2], [3]]
["阿明", "小满"] {"阿明": 31}
{7} []
Point { x: 1, y: 2 } Point { x: 1, y: 2 }
```

如果数据结构中存在循环引用（例如两个对象互相引用），被重复访问的对象会输出为 `...`（形如 `Node { name: "起点", peers: [...] }`），以避免无限递归。判重依据是“本次输出过程中是否已经访问过同一对象”，而不是内容是否相等；因此当两个并列位置引用同一对象时，两处都会完整输出。

此外，展开深度上限为 32 层；超过 32 层的更深内容同样输出为 `...`，以防止合法但嵌套过深的数据生成超长输出。

“最短往返”是指将输出文本重新解析回 `float` 时能得到完全相同的数值，不会隐藏浮点误差。因此 `3.0` 会输出为 `3.0` 而非 `3`，`0.1 + 0.2` 会输出为 `0.30000000000000004`。

如果需要整齐的输出，可以先用 `math.round`、`math.floor` 或 `math.ceiling` 取整为 `int`，或者使用 `x as int` 向零截断小数位。

> **注意：** 哈希表不记录插入顺序，因此 `dict` 与 `hashset` 的输出顺序与插入顺序无关。如果需要固定顺序输出，请先按目标顺序拼接内容（例如使用 `text.join`）。

## 读一行

```nf
console.print("叫什么名字？")
let who:string = console.read()

console.print("你好，", who)
```

执行后，终端会先打印提示，然后阻塞等待用户输入并按回车。

`console.read()` 返回的字符串不包含末尾换行符。到达输入末尾时返回 `null`，遇到空行时返回空字符串 `""`。因此，判断是否读完应使用 `a == null`；判断空行时应先确保 `a != null`，再比较 `a == ""`（对空句柄按内容比较会抛出 10092）。

不要用空字符串判断是否读完，否则遇到第一个空行就会提前终止循环：

```nf
let a:string = console.read()
let n:int = 0
while (a != null) { n = n + 1; a = console.read() }
console.print("行数", n)
```

## 写到别处

`console` 组仅写入标准输出和标准错误。如需写入文件，请使用 `file.write`（见[读写文件](/stdlib/050_file)）；如需将值转为字符串保存，请使用 `number.to_string`。标准库不提供内存字符串流对象，拼接大段文本时可直接使用 `+` 或 `text.join`。

## 练习

`console.print(1, 1.0, 'a', "a")` 会输出几个值？第三个和第四个值在输出上看起来相同，它们的类型有什么区别？

## 参见

- [文本处理](/stdlib/046_text)：`text.join`，批量拼接一段文本
- [数值与数学](/stdlib/048_number)：`number.to_string`，把一个值转成文本自己留着
- [读写文件](/stdlib/050_file)：`file.write` 与 `file.append`，内容写进文件而不是屏幕
