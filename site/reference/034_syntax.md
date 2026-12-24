---
title: 语法速查
---

# 语法速查

全部词法单元、关键字、保留名和运算顺序，用一页列出。写代码时可以随时查阅这一页，各项规则的完整边界在[语法参考总览](/reference/033_index)里。

## 声明

从变量声明到跨文件共享，写法列在下面：

| 写法 | 意思 |
| --- | --- |
| `let x:int = 1` | 可以再次赋值的变量 |
| `const limit:int = 100` | 不可修改的值，可用于值类型与 `string` |
| `let items:list<string> = []` | `list`。为空时由左侧的类型标注确定元素类型 |
| `let d:dict<string, int> = {}` | 键到值的映射 |
| `let s:hashset<int> = {}` | 去重集合 |
| `method add(a:int, b:int):int { return a + b }` | 函数；写在 `class` 里就是方法 |
| `method show(m:string) { }` | 不写返回类型表示不返回值 |
| `struct Point { x:int  y:int }` | 一组值，赋值时整份拷贝 |
| `class Circle { r:float  method area():float { return 3.14159 * r * r } }` | 字段与方法组合，用 `new` 创建 |
| `class Basket<Item> { v:Item }` | 带类型参数的定义；`struct`、函数与方法同样可以带，见[定义](/reference/040_definitions) |
| `interface Shape { method perim():float }` | 方法声明；接口体内的声明同样写 `method` |
| `enum Day { mon, tue, wed }` | 纯整数枚举，默认从 0 开始递增 |
| `enum Option<T> { None; Some(value:T) }` | 带数据枚举（支持泛型），禁止声明 `tag` 字段名与 `= 整数` |
| `type Names = list<string>` | 给一个已有的类型另起一个名字，不是一种新类型 |
| `import { helper } from "./util.nf"` | 引用其他文件导出的名称 |
| `import greet from "libs/greet"` | 引入一个包：整个包绑定一个名称，访问其中的成员写 `greet.make()` |
| `export method helper(n:int):int { }` | 把紧随其后的名称对外导出 |
| `export shared log:list<string> = []` | 跨文件共用一份可变的容器（已废弃，后续版本将移除） |
| `method total(xs:list<string>):int { }` | 不写 `take` = 借用：调用方的名称不失效 |
| `method enqueue(take job:Job) { }` | 写 `take` = 移交：声明处与调用处（`enqueue(take j)` / `enqueue(job: take j)`）均显式标 `take`；`take` 仅作上下文关键字，不占用标识符 |

容易忽略的两处：`interface` 里的方法声明与 `class` 一致，需要写 `method`；`export shared` 必须成对（且已标记废弃，编译器会输出废弃警告）。

## 运算符

运算符共十类、23 个词法单元。`as`、`is` 是关键字，`-` 在词法表里只登记一次（减法与取负是同一个词法单元）。

词法表一共 33 条，包含这 23 个运算符和 10 个标点：`(`、`)`、`{`、`}`、`[`、`]`、`:`、`,`、`;`、`.`。

| 类别 | 运算符 | 适用范围 |
| --- | --- | --- |
| 算术 | `+ - * / %` | `int`、`float`、`byte`，两侧必须是同一类型；两个 `byte` 的运算结果是 `int`；`+` 还可以拼接 `string` |
| 取负 | `-x` | `int`、`float`；`byte` 没有负数范围，取负是编译错误，需要负数就先 `as int` |
| 判等 | `== !=` | 两侧必须是同一类型；`==`、`!=` 还用于判空。文本逐码点比较，`struct` 逐字段比较，`class`、装箱值与容器比较的是对象身份：两个内容相同的容器不相等 |
| 比大小 | `< <= > >=` | 只用于 `int`、`float`、`byte`、`unicode`、`string`，两侧必须是同一类型。`class`、装箱值、容器、`enum`、`boolean` 都不支持：引用类型只能比较内存地址，地址的先后随分配次序变化；`enum` 与 `boolean` 无法定义先后顺序 |
| 逻辑 | `! && \|\|` | 只用于 `boolean`，`&&`、`\|\|` 短路 |
| 位 | `& \| ^ ~ << >>` | 只用于 `int`、`byte`；`byte` 的运算结果是 `int`；移位量只接受 `byte`（写成常量时可以省略）。越界时，写成常量的移位量在编译期报错，计算得到的移位量抛出 10021 号错误 |
| 类型转换 | `as` | 数字互转、装箱与拆箱；`enum` 只能 `as int` 取出对应的整数，方向单向 |
| 类型检查 | `is` | 查询装箱值中装的是不是某个类型，返回 `boolean` |
| 自增自减 | `++ --` | 只能自成一条语句，用于 `int`、`float`、`byte`；`const` 的名称不允许；`int` 到顶再加一抛出 10021 号错误，`byte` 越出 0 到 255 抛出 10013 号错误 |
| 赋值 | `=` | 只能出现在语句里，不是一种值 |

没有复合赋值：`+=`、`-=`、`*=` 都不支持，要写完整的 `total = total + 1`。`=` 也不是表达式，`while ((n = f()) != 0)` 无法通过语法检查。

## 语句

| 写法 | 意思 |
| --- | --- |
| `if (x > 0) { } else if (x == 0) { } else { }` | 分支，条件位置只接受 `boolean` |
| `while (n > 0) { }` | 条件循环 |
| `for (i:int from 0 until 10) { }` | 计数：从 0 到 9，一共十次，右端不包含 |
| `for (name:string in items) { }` | 遍历：`list` 产生元素、`dict` 产生键、`string` 产生码点 |
| `switch (d) { Day.mon { } Day.tue, Day.wed { } default { } }` | 按值分派；对带数据枚举支持 `case Variant(x, y):` 借用解构与 `case Ok(take d):` 移出解构 |
| `break`、`continue` | 只能出现在循环里 |
| `try { } catch (code, msg, at) { } finally { }` | 接收抛出的错误；`catch` 的第四个名字 `trace`（整条调用链的一份文本）可以省；`catch` 与 `finally` 各可以省掉，但至少要写其中之一 |
| `throw (100, "路径不能是空的")` | 抛出错误，永远是一个错误码加一条消息 |
| `exit (100, "要给我一个路径")` | 立即结束整个程序 |
| `return`、`return 值` | 返回结果；声明了返回类型的函数，每条路径都要返回 |

`switch` 的分支不会贯穿到下一个，不需要另外写跳出语句。用 `enum` 判定时成员必须列全，漏掉一个又没写 `default` 是编译错误：给枚举添加了新成员却没有改到的分支，编译器会逐处报出。

一条语句到行尾结束，不要求写分号；同一行写两条语句时用 `;` 分开。**括号没有闭合时行尾按空白处理**：容器字面量、`struct` 字面量的字段、`new` 的字段初值与实参表都可以一行写不下就分几行写。括号一闭合，行尾立即恢复成语句的结束。

**开符号之前也能换行，只限语法明确要求后面必须还有内容的那几处**：`=` 之后的右值、`new C` 之后的 `(`、以及一个具名类型后面确为 `名字: 值` 或空的 `{`。`let a:int = 1` 换行再写 `+ 2` 仍算两条语句，二元运算符之后不强制续行。

```nf
struct Point {
    x:int
    y:int
}

let names:list<string> = [
    "甲",
    "乙"
]
let p:Point = Point {
    x: 1,
    y: 2
}
console.print(
    length(names), p.x
)
```

## 字面量

| 写法 | 含义 |
| --- | --- |
| `42` `-7` `1_000_000` `0xFF` | `int` |
| `3.14` `-0.5` `1_000.25` | `float` |
| `200` `0x1F` | 出现在需要 `byte` 的位置上时按 `byte` 识别，超出 0 到 255 报错；`300 as byte` 同样在编译期报错 |
| `"文本"` `""` | `string`，`""` 是空文本 |
| `'中'` `'\u4e2d'` | 一个码点 |
| `true` `false` `null` | 真、假；第三种表示引用没有指向任何值 |
| `["甲", "乙"]` `[]` | `list` |
| `{"a": 1}` | `dict` |
| `{1, 2, 3}` | `hashset` |
| `Point { x: 1, y: 2 }` | `struct` 的值，字段必须列全 |
| `new Circle(r: 2.0)` | `class` 的对象；不写初值时全部取默认值 |

`int` 的字面量只写正数的形式，最大值是 `9223372036854775807`。

字面量的最小值无法直接写出：`-9223372036854775808` 中词法先读取到的是 `9223372036854775808`，立即报 `integer literal 9223372036854775808 overflows int64`，报错发生在减号参与之前。

要得到这个数，就从零开始减：`0 - 9223372036854775807 - 1`。

`float` 字面量支持科学计数法（例如 `1e-6`、`1e9`、`1.5E3`）；`int` 仍只写十进制或十六进制，不带指数部分。

也没有八进制。`0644` 立即报错，编译器不会把它按十进制的 `644` 悄悄收下。在这类写法差异里，字面量的值被悄悄改动是后果最严重的一种。

## 运算顺序

优先级从高到低一共十二级，同一级优先级相同，全部从左向右结合：

| 级别 | 运算符 |
| --- | --- |
| 后缀 | `a(...)`、`a[...]`、`a.b`、`as` |
| 一元 | `-a`、`!a`、`~a` |
| 乘除 | `*`、`/`、`%` |
| 加减 | `+`、`-` |
| 移位 | `<<`、`>>` |
| 按位与 | `&` |
| 按位异或 | `^` |
| 按位或 | `\|` |
| 比较 | `<`、`<=`、`>`、`>=` |
| 判等与类型检查 | `==`、`!=`、`is` |
| 逻辑与 | `&&` |
| 逻辑或 | `\|\|` |

`&`、`^`、`|` 各成一级，`&` 的优先级最高：`4 | 2 & 1` 读作 `4 | (2 & 1)`，得 `4`。这三级的优先级又都高于判等：`3 & 1 == 1` 读作 `(3 & 1) == 1`，得 `true`。

`as` 与访问成员、取下标、调用同在一级里，从左向右依次结合，但 `as` 右边要跟一个类型名：写成 `o as C.x` 时，编译器把 `C.x` 读成“包 `C` 里的 `x`”，报 `unknown package 'C'; add 'import C from "..."' first`。

所以转型之后取成员必须加括号：`(o as C).x`。

赋值不在这一张表里：它是语句，不是表达式，`while ((n = f()) != 0)` 这类写法通不过语法检查。

`as` 的优先级也高于乘除：`2 * 3 as float` 读作 `2 * (3 as float)`，两侧成了 `int` 与 `float`，检查不通过。需要转换乘积就写 `(2 * 3) as float`。

不确定优先级时加括号，括号不影响运行速度。

## 注释

```nf-frag
// 到行尾

/* 中间这些都不算代码，可以跨行；
   块注释不能套在块注释里 */
```

字符串中的 `//` 不算注释，`"http://a"` 里的两条斜杠就是两个字符。

## 名字的写法

名称只能用 ASCII：开头是 `_`、`$` 或者大小写英文字母，其余位置还可以使用数字，以及开头允许的这三种字符。`$total`、`_tmp`、`a1_b$c` 都是合法的名称。

中文不能用作名称，一个字符都不行。`let 中:int = 1` 在词法阶段就被拒绝，报 `non-ASCII character in identifier: "中"`。

汉字出现在英文名中间同样不行：`let ab中:int = 1` 报 `non-ASCII character in identifier: ab中`。

其余非 ASCII 字符（希腊字母、货币符号这类）报的是 `unexpected character "α"`。这两类错误都到不了语法分析阶段。

中文只出现在文本和注释里，不用于名称。

`.nf` 文件开头允许一个 UTF-8 BOM（Windows 上的编辑器常写）。词法器跳过这三个字节，列号仍按字节算：首行第一个字符的列号是 4。BOM 出现在第一行之后按非法字符报错。

## 保留名字

35 个关键字，加上 39 个内建名称，一共 74 个词不能用作变量名、字段名、函数名和类型名：

| 类别 | 名单 |
| --- | --- |
| 关键字 | `let` `const` `method` `struct` `class` `interface` `enum` `type` `fn` `import` `export` `shared` `base` `this` `new` `return` `as` `is` `throw` `try` `catch` `finally` `if` `else` `while` `for` `in` `until` `switch` `default` `break` `continue` `true` `false` `null` |
| 内建类型 | `boolean` `int` `float` `byte` `unicode` `string` `object` |
| 容器 | `list` `dict` `hashset` |
| 内建 `struct` | `Calendar` `Response` `ProcessResult` |
| 内建引用类型 | `Json` `Bytes` `Socket` `Listener` `Process` `Thread` `HttpStream` `FileReader` |
| 内建函数 | `length` `exit` |
| 标准库组名 | `console` `text` `number` `math` `time` `file` `path` `environment` `regular_expression` `json` `bytes` `net` `http` `process` `thread` |
| 入口预置 | `args` |

`from`、`case`、`take` 是上下文关键字：只在 `import ... from`、`for (... from ...)`、`switch` 分支解构以及所有权参数/表达式等特定语法位置具有特殊含义，不占用保留字表，仍可作为普通标识符使用。

`Bytes` 是类型名、`bytes` 是组名：`let b:Bytes = bytes.allocate(4)` 里两个都出现，名单上各登记一次。`process` 与 `Process`、`thread` 与 `Thread` 也是两对不同的名称，前者是组名、后者是类型名（[进程](/stdlib/053_process)）。

`add`、`remove`、`contains` 不在上面的保留名字表里：它们只是容器的方法，自定义的 `class` 中可以照常使用这三个名称。

## 未提供的写法

从其他语言转过来的开发者容易写成下面这些形式。表中左列是其他语言里的写法，右列是 Nef 要求的写法：

| 其他语言里的写法 | Nef 中的写法 |
| --- | --- |
| `T?` 可选类型 | 只有引用类型能为 `null`，判空写 `x != null` |
| `void` | 不写返回类型就是不返回值 |
| `main` 函数 | 文件顶层就是入口 |
| `+=`、`-=` 等复合赋值 | 写完整的 `x = x + 1` |
| 三元 `? :` | 写完整的 `if` 与 `else`，或者把判断放进一个函数 |
| 区间 `0..10` | `for (i:int from 0 until 10)` |
| 八进制 `0644` | 不支持，立即报错。需要这个数值就写 `644`，需要十六进制就写 `0x284` |
| `list<int> as object` 把容器装箱 | 装箱只接受 `class`、`struct` 和值类型，整个容器无法装入，在检查阶段就会报错；需要混合存放就逐个装入 |
| 插值 `"共 {n} 件"` | 花括号连同里面的名称原样输出，不会被替换；需要拼接就写 `"共 " + number.to_string(n) + " 件"` |
| `as?` 安全拆箱 | 只有 `as`，拆错时抛出 10011 号错误，可以 `catch` |
| `throws` 标注 | 签名上不写任何标注，需要接收错误时写 `try` |
| `import * as u` 给工程里的文件绑定一整块 | 工程里的文件使用具名导入，需要改名用 `as`；整块绑定名称只有在引入 `libs/` 里的包时才有：`import greet from "libs/greet"` |
| `export default` | 只有具名 `export` |
| `x in xs` 查询容器中是否存在某个值 | `hashset` 用 `s.contains(x)`，`list` 也提供 `xs.contains(x)`；`in` 只出现在容器与 `string` 的 `for ... in` 遍历语法中，计数循环使用 `from ... until` |
| `let (a, b) = p` 解构赋值 | 一次绑定一个名称：`let a:int = p.x`、`let b:int = p.y` |
| `f(param_name = value)` 命名实参 | 命名实参使用冒号：`f(param_name: value)`，位置实参在前、命名实参在后 |
| `xs[0][0] = 7` 这种连着两级下标写入 | 先把内层容器取出，改完再放回去：`let row:list<int> = xs.remove_at(0)`，`row[0] = 7`，`xs.add(take row)` |
| 匿名函数、闭包 | 具名的顶层函数可以当值传递（`fn(参数类型):返回类型`，见[函数与调用](/reference/039_functions)）；没有匿名函数，函数值也不捕获外层名称 |
| 构造函数 `init` | `new C(field: value)` 就是给出初值的写法；`init` 这个名字没有特殊含义，写了也不会在 `new` 之后自动执行 |
| `->`、`::`、`@`、`#`、`...`、三引号字符串、模式匹配 | 都不是这门语言的词法单元 |
