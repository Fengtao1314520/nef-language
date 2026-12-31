---
title: 语法速查
---

# 语法速查

本页集中列出 Nef 的词法单元、关键字、保留标识符和运算符优先级，便于编码时速查。各项规则的完整边界见[语法参考总览](/reference/033_index)。

## 声明

从变量声明到跨文件共享的常见写法如下：

| 写法 | 说明 |
| --- | --- |
| `let x:int = 1` | 可重新赋值的变量 |
| `const limit:int = 100` | 不可修改的常量，仅用于值类型与 `string` |
| `let items:list<string> = []` | `list`；为空时由左侧类型标注确定元素类型 |
| `let d:dict<string, int> = {}` | 键到值的映射 |
| `let s:hashset<int> = {}` | 去重集合 |
| `method add(a:int, b:int):int { return a + b }` | 函数；写在 `class` 内时即为方法 |
| `method show(m:string) { }` | 省略返回类型表示不返回值 |
| `struct Point { x:int  y:int }` | 值类型结构体，赋值时整份拷贝 |
| `class Circle { r:float  method area():float { return 3.14159 * r * r } }` | 字段与方法的组合，通过 `new` 创建实例 |
| `class Basket<Item> { v:Item }` | 带类型参数的定义；`struct`、函数与方法同样支持，见[定义](/reference/040_definitions) |
| `interface Shape { method perim():float }` | 方法声明；接口体内的声明同样使用 `method` |
| `enum Day { mon, tue, wed }` | 纯整数枚举，默认从 0 开始递增 |
| `enum Option<T> { None; Some(value:T) }` | 带数据枚举（支持泛型），禁止声明 `tag` 字段名与 `= 整数` |
| `type Names = list<string>` | 为已有类型创建别名，不构成新类型 |
| `import { helper } from "./util.nf"` | 引入其他文件导出的标识符 |
| `import greet from "libs/greet"` | 引入包：将整个包绑定到一个标识符，通过 `greet.make()` 访问成员 |
| `export method helper(n:int):int { }` | 将紧随其后的定义对外导出 |
| `export shared log:list<string> = []` | 跨文件共用可变容器（已废弃，后续版本将移除） |
| `method total(xs:list<string>):int { }` | 不写 `take` 表示借用，调用方的变量不失效 |
| `method enqueue(take job:Job) { }` | 写 `take` 表示移交：声明处与调用处（`enqueue(take j)` / `enqueue(job: take j)`）均显式标 `take`；`take` 仅作上下文关键字，不占用标识符 |

需要特别留意两处：`interface` 中的方法声明与 `class` 保持一致，必须写 `method`；`export shared` 必须成对出现（且已标记废弃，编译器会输出废弃警告）。

## 运算符

运算符共分十类、包含 23 个词法单元。其中 `as` 和 `is` 是关键字，`-` 在词法表中只登记一次（减法与取负共用同一个词法单元）。词法表总计 33 条，由这 23 个运算符和 10 个标点组成：`(`、`)`、`{`、`}`、`[`、`]`、`:`、`,`、`;`、`.`。

| 类别 | 运算符 | 适用范围 |
| --- | --- | --- |
| 算术 | `+ - * / %` | `int`、`float`、`byte`，两侧类型必须一致；两个 `byte` 运算的结果为 `int`；`+` 也可用于拼接 `string` |
| 取负 | `-x` | `int`、`float`；`byte` 无负数范围，取负为编译错误，需先 `as int` |
| 判等 | `== !=` | 两侧类型必须一致；`==`、`!=` 也用于判空。`string` 逐码点比较，`struct` 逐字段比较，`class`、装箱值与容器比较对象身份（两个内容相同的容器不相等） |
| 比较 | `< <= > >=` | 仅用于 `int`、`float`、`byte`、`unicode`、`string`，两侧类型必须一致。`class`、装箱值、容器、`enum`、`boolean` 均不支持：引用类型只能比较内存地址（其先后随分配次序变化），而 `enum` 与 `boolean` 不定义先后顺序 |
| 逻辑 | `! && \|\|` | 仅用于 `boolean`；`&&` 与 `\|\|` 短路求值 |
| 位运算 | `& \| ^ ~ << >>` | 仅用于 `int`、`byte`；`byte` 运算结果为 `int`；移位量仅接受 `byte`（字面量常量可省略标注）。越界时，常量移位量在编译期报错，运行期计算值抛出 10021 号错误 |
| 类型转换 | `as` | 数值互转、装箱与拆箱；纯整数 `enum` 仅支持单向 `as int` |
| 类型检查 | `is` | 检查装箱值中保存的是否为指定类型，返回 `boolean` |
| 自增自减 | `++ --` | 仅可独立成句，用于 `int`、`float`、`byte`；不可用于 `const` 常量；`int` 溢出抛出 10021 号错误，`byte` 越出 0～255 抛出 10013 号错误 |
| 赋值 | `=` | 仅作为语句出现，不产生值 |

语言不提供 `+=`、`-=`、`*=` 等复合赋值运算符，需写成完整的 `total = total + 1`。此外，`=` 不是表达式，因此 `while ((n = f()) != 0)` 无法通过语法检查。

## 语句

| 写法 | 说明 |
| --- | --- |
| `if (x > 0) { } else if (x == 0) { } else { }` | 分支语句，条件表达式只接受 `boolean` |
| `while (n > 0) { }` | 条件循环 |
| `for (i:int from 0 until 10) { }` | 计数循环：从 0 到 9 共十次，不包含右端边界 |
| `for (name:string in items) { }` | 遍历循环：`list` 产生元素、`dict` 产生键、`string` 产生码点 |
| `switch (d) { Day.mon { } Day.tue, Day.wed { } default { } }` | 分支分派；对带数据枚举支持 `case Variant(x, y):` 借用解构与 `case Ok(take d):` 移出解构 |
| `break`、`continue` | 仅可用于循环体内 |
| `try { } catch (code, msg, at) { } finally { }` | 捕获抛出的错误；`catch` 的第四个参数 `trace`（整条调用链文本）可省略；`catch` 与 `finally` 可择一省略，但至少保留其一 |
| `throw (100, "路径不能是空的")` | 抛出错误，固定为错误码加消息 |
| `exit (100, "要给我一个路径")` | 立即终止整个程序 |
| `return`、`return 值` | 返回结果；声明了返回类型的函数必须在所有路径上返回 |

`switch` 分支不会贯穿到下一个分支，因此不需要额外写跳出语句。以 `enum` 作为判定值时必须列全所有成员，若遗漏成员且未提供 `default` 会触发编译错误，便于编译器在枚举新增成员后逐处指出未更新的分支。

一条语句默认在行尾结束，分号可省略；同一行内书写多条语句时以 `;` 分隔。**括号尚未闭合时，行尾按空白处理**，因此容器字面量、`struct` 字面量、`new` 的字段初值及实参列表均可跨多行书写；括号一旦闭合，行尾立即恢复为语句结束符。

**左开符号之前也允许换行，但仅限于语法要求其后必须紧跟内容的位置**：`=` 之后的右值、`new C` 之后的 `(`，以及具名类型后面确为 `字段: 值` 或空 `{` 的位置。而 `let a:int = 1` 换行后再写 `+ 2` 仍被视为两条语句，二元运算符之后不会强制续行。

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
| `200` `0x1F` | 在需要 `byte` 的位置按 `byte` 解析，超出 0～255 时报错；`300 as byte` 同样在编译期报错 |
| `"文本"` `""` | `string`，`""` 表示空字符串 |
| `'中'` `'\u4e2d'` | 单个 Unicode 码点 |
| `true` `false` `null` | 布尔真、假，以及表示引用不指向任何对象的空引用 |
| `["甲", "乙"]` `[]` | `list` |
| `{"a": 1}` | `dict` |
| `{1, 2, 3}` | `hashset` |
| `Point { x: 1, y: 2 }` | `struct` 字面量，必须列全字段 |
| `new Circle(r: 2.0)` | `class` 实例；未显式指定的字段取默认值 |

`int` 字面量只表示非负形式，最大值为 `9223372036854775807`。最小值无法直接写成字面量：词法分析器在处理 `-9223372036854775808` 时会先读取 `9223372036854775808`，在负号参与运算前就报 `integer literal 9223372036854775808 overflows int64`。

如需表示该最小值，应写成 `0 - 9223372036854775807 - 1`。

`float` 字面量支持科学计数法（例如 `1e-6`、`1e9`、`1.5E3`），而 `int` 仅支持十进制与十六进制，不支持指数形式。语言也不支持八进制字面量，`0644` 会直接报错而不会被静默解析为十进制的 `644`。

## 运算顺序

运算符优先级从高到低共十二级；同一优先级内一律从左向右结合：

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

按位运算符 `&`、`^`、`|` 各占一级，且 `&` 优先级最高，因此 `4 | 2 & 1` 等价于 `4 | (2 & 1)`，结果为 `4`。这三级的优先级又都高于判等运算符，因此 `3 & 1 == 1` 等价于 `(3 & 1) == 1`，结果为 `true`。

`as` 与成员访问、下标和函数调用同处后缀级并从左向右结合，但 `as` 右侧需要紧跟类型名。若写成 `o as C.x`，编译器会将 `C.x` 解析为“包 `C` 中的 `x`”并报 `unknown package 'C'; add 'import C from "..."' first`，因此类型转换后访问成员必须加括号：`(o as C).x`。

此外，`as` 的优先级也高于乘除，`2 * 3 as float` 会被解析为 `2 * (3 as float)` 并因类型不匹配报错；若要转换乘积，应写成 `(2 * 3) as float`。

赋值运算符 `=` 不在上表中，因为它属于语句而非表达式，`while ((n = f()) != 0)` 无法通过语法检查。不确定优先级时建议显式加括号，括号不会影响运行性能。

## 注释

```nf-frag
// 到行尾

/* 中间这些都不算代码，可以跨行；
   块注释不能套在块注释里 */
```

字符串字面量内的 `//` 不视为注释，例如 `"http://a"` 中的两条斜杠是普通字符。

## 标识符写法

标识符仅允许使用 ASCII 字符：首字符须为 `_`、`$` 或英文字母，后续字符还可包含数字。`$total`、`_tmp`、`a1_b$c` 都是合法标识符。

汉字不能作为标识符或其中的一部分。`let 中:int = 1` 会在词法阶段被拒绝并报 `non-ASCII character in identifier: "中"`；`let ab中:int = 1` 会报 `non-ASCII character in identifier: ab中`。

其他非 ASCII 字符（例如希腊字母或货币符号）则会报 `unexpected character "α"`。上述错误都发生在词法分析阶段，中文仅用于字符串与注释中。

`.nf` 文件开头允许包含一个 UTF-8 BOM（常见于 Windows 编辑器）。词法器会跳过这三个字节，但列号仍按字节计算，因此首行第一个有效字符的列号为 4；若 BOM 出现在第一行之后，则按非法字符报错。

## 保留标识符

共有 35 个关键字和 41 个内建标识符（合计 76 个），不得用作变量名、字段名、函数名或类型名：

| 类别 | 名单 |
| --- | --- |
| 关键字 | `let` `const` `method` `struct` `class` `interface` `enum` `type` `fn` `import` `export` `shared` `base` `this` `new` `return` `as` `is` `throw` `try` `catch` `finally` `if` `else` `while` `for` `in` `until` `switch` `default` `break` `continue` `true` `false` `null` |
| 内建类型 | `boolean` `int` `float` `byte` `unicode` `string` `object` |
| 容器 | `list` `dict` `hashset` |
| 内建 `struct` | `Calendar` `Response` `ProcessResult` |
| 内建引用类型 | `Json` `Bytes` `Socket` `Listener` `Process` `Thread` `HttpStream` `FileReader` `Channel` |
| 内建函数 | `length` `exit` |
| 标准库组名 | `console` `text` `number` `math` `time` `file` `path` `environment` `regular_expression` `json` `bytes` `net` `http` `process` `thread` `channel` |
| 入口预置 | `args` |

`from`、`case` 和 `take` 属于上下文关键字，仅在 `import ... from`、`for (... from ...)`、`switch` 分支解构以及所有权参数与表达式等特定语法位置具有特殊含义，不占用保留标识符表，仍可作为普通标识符使用。

注意区分大小写：`Bytes` 是类型名，`bytes` 是标准库组名（例如 `let b:Bytes = bytes.allocate(4)`）；`process` 与 `Process`、`thread` 与 `Thread`、`channel` 与 `Channel` 同样如此（见[进程](/stdlib/053_process)、[通道](/stdlib/069_channel)）。

`add`、`remove`、`contains` 不在保留标识符表中，它们仅是容器方法，自定义 `class` 仍可正常定义同名方法。

## 未提供的写法

下表对比了其他常见语言中的写法与 Nef 中的对应写法：

| 其他语言里的写法 | Nef 中的写法 |
| --- | --- |
| `T?` 可选类型 | 只有引用类型可为 `null`，判空写 `x != null` |
| `void` | 省略返回类型即表示不返回值 |
| `main` 函数 | 文件顶层直接作为程序入口 |
| `+=`、`-=` 等复合赋值 | 写完整的 `x = x + 1` |
| 三元 `? :` | 使用完整的 `if` 与 `else`，或封装为函数 |
| 区间 `0..10` | `for (i:int from 0 until 10)` |
| 八进制 `0644` | 不支持，编译期报错。十进制写 `644`，十六进制写 `0x284` |
| `list<int> as object` 容器装箱 | 装箱仅接受 `class`、`struct` 和值类型，容器无法整体装箱，需逐个元素装入 |
| 普通字符串 `"共 {n} 件"` 插值 | 普通字符串里的花括号按字面量输出；插值需在引号前加 `$`：`$"共 {n} 件"`（输出字面 `{`/`}` 时双写为 <code v-pre>{{</code>/<code v-pre>}}</code>） |
| `as?` 安全拆箱 | 仅提供 `as`，类型不符时抛出 10011 号错误，可用 `catch` 捕获 |
| `throws` 标注 | 函数签名不标注异常；需处理错误时使用 `try` |
| `import * as u` 整模块导入工程文件 | 工程文件使用具名导入（重命名用 `as`）；整包绑定仅适用于 `libs/` 下的包：`import greet from "libs/greet"` |
| `export default` | 仅支持具名 `export` |
| `x in xs` 成员判断 | `hashset` 与 `list` 均使用 `.contains(x)`；`in` 仅用于 `for ... in` 遍历，计数循环使用 `from ... until` |
| `let (a, b) = p` 解构赋值 | 逐个声明：`let a:int = p.x`、`let b:int = p.y` |
| `f(param_name = value)` 命名实参 | 命名实参使用冒号：`f(param_name: value)`，位置实参在前、命名实参在后 |
| `xs[0][0] = 7` 多级下标写入 | 先取出内层容器，修改后再放回：`let row:list<int> = xs.remove_at(0)`，`row[0] = 7`，`xs.add(take row)` |
| 匿名函数、闭包 | 具名顶层函数可作为值传递（`fn(参数类型):返回类型`，见[函数与调用](/reference/039_functions)）；不支持匿名函数与变量捕获 |
| 构造函数 `init` | 通过 `new C(field: value)` 指定初值；`init` 无特殊含义，不会在 `new` 后自动执行 |
| `->`、`::`、`#`、`...`、三引号字符串、模式匹配 | 均不是 Nef 的词法单元（`@` 用于编译期注解，如 `@json("wire_name")`、`@json(skip)`、`@json(allow_extra)`） |
