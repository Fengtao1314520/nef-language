# 开始之前

**Nef** 是一门静态类型的系统编程语言。它的核心特点是所有权规则：同一时刻，一个值只有一个持有者，所有权移交后原来的变量就不能再用了。这条规则由编译器直接检查，如果违反，`nf check` 会按文件、行号和列号报出具体位置，并且不会生成可执行文件。

在这一系列教程里，我们会带你从第一个程序开始，一步步掌握 Nef 的核心语法。文末还附带了十份完整程序，涵盖文本处理、文件读写、网络服务、线程与泛型，每份都给出了写法和运行命令。

## 名字怎么读

**Nef** 读作 /nɛf/，近似“内夫”。

## 长什么样

我们先来看一段完整的 Nef 程序：

```nf
// 第一个程序
console.print("你好，nef")
console.print("1 + 1 =", 1 + 1)
```

把这段代码保存成 `hello.nf`，然后在终端里运行：

```text
nf hello.nf
```

你会看到以下输出：

```text
你好，nef
1 + 1 = 2
```

这里 `console.print` 会把内容输出到屏幕上。多个参数之间会自动用空格分隔，传入的表达式会先求值再输出。

如果还没有安装 `nf` 也不用担心，[第 1 课：应用与入口](/learn/022_start)会先带你完成安装，再运行上面的代码。平时改完代码想先快速检查一遍时，可以运行 `nf check hello.nf`，它只做检查并按文件、行号、列号报出问题。

## 几个会反复出现的词

在接下来的课程里，你会经常看到这四个词：**类型标注**、**所有权**、**字段**和**装箱**。

> 第一次读到时不用急着记住它们，后面每次用到的时候我们都会再解释一遍。

**类型标注**会在[第 2 课：变量与类型标注](/learn/023_values)里介绍，**所有权**（一个值只有一个持有者）会在[第 5 课：值的所有权](/learn/026_ownership)里专门讲解。**字段**与**装箱**的完整说明在[第 8 课：自定义类型](/learn/029_types)，其中“装箱”在第 5 课会先露一次面，先混个眼熟就行。

如果你想提前一次看全它们的定义，也可以随时翻阅[术语表](/reference/043_glossary)。

## 随时能查的地方

- **[语法速查](/reference/034_syntax)** — 快速查看某个写法的形式
- **[语法参考](/reference/033_index)** — 某个规则的完整说明
- **[错误信息索引](/tools/060_errors)** — 查询编译器报错信息的含义
- **[标准库](/stdlib/044_index)** — 内置类型和函数的说明

## 十份完整程序

`samples/` 目录里准备了十份能直接运行的完整程序。它们都只用了 Nef 本身和标准库，你每学完一课都可以挑一份跑起来看看：

| 程序 | 讲什么 | 怎么跑 |
| --- | --- | --- |
| `shopping.nf` | 一份购物列表，把每一项的字数加起来：顶层就是一层作用域、参数是只读借用、遍历给出的也是只读借用 | `nf samples/shopping.nf` |
| `linecount.nf` | 读一个文件，统计每个长度上有几行：命令行参数、`file.read`、`dict`、`try` 与 `catch` | `nf samples/linecount.nf 文件名` |
| `shapes.nf` | 形状与周长：`interface`、装箱与拆箱、`is` 判类型 | `nf samples/shapes.nf` |
| `rpn.nf` | 逆波兰式子求值：`class` 的字段与方法、`switch` 的分支不贯穿、除 0 抛出的错误被 `catch` 捕获 | `nf samples/rpn.nf` |
| `wordfreq.nf` | 一段文本数词频，按第一次出现的顺序报出来：`split`、`slice`、`dict` 的按键读写 | `nf samples/wordfreq.nf` |
| `stock.nf` | 一张库存表，每一项存一个 `struct`：字面量要把字段列全，读出来是整份拷贝 | `nf samples/stock.nf` |
| `echo.nf` | 回显服务器：`net.listen`、`accept`、`recv_into`、`send`。这一份不起线程，所以一次只服务一个连接 | `nf samples/echo.nf 9000`，再从另一个窗口连过去 |
| `trace.nf` | 三层调用里抛出，把整条调用链打出来：`throw`、`catch` 的第四个名字 `trace`、没人捕获时跟在 `error (…)` 下方的调用链 | `nf samples/trace.nf`，最后一次抛出未被捕获，进程以退出码 `1` 结束 |
| `thread.nf` | 五件事分给五条线程各算一件：`thread.start` 的三种实参、`Thread<T>` 的 `T` 跟着被起的那个函数走、`wait()` 取回返回值、`class` 句柄移交后原名称作废、一条线程里再起一条 | `nf samples/thread.nf` |
| `generic.nf` | 一份声明按用到的类型各生成一份：泛型 `class`、泛型 `struct`、泛型顶层函数、两个泛型实例属于不同的类型 | `nf samples/generic.nf` |

其中最短的是 `shopping.nf`，去掉注释之后大概长这样：

```nf
let items:list<string> = ["书包", "笔记本", "雨伞"]
const want:int = 3

method count_chars(xs:list<string>):int {
    let total:int = 0
    for (s:string in xs) {
        total = total + length(s)
    }
    return total
}

const n:int = length(items)
console.print("共", n, "件，字符数合计:", count_chars(items))
console.print("算完了")
```

```text
共 3 件，字符数合计: 7
算完了
```

这里 `count_chars` 的参数是只读借用，传入的列表借进去看一遍，调用结束后仍然在原来的变量手里。`length(items)` 是标准库函数，同样按只读借用处理。我们先有个印象就行，这两条规则会在[第 5 课：值的所有权](/learn/026_ownership)里详细展开。

## 接下来去哪

- **[第 1 课：应用与入口](/learn/022_start)** — 完成环境安装，运行上面的代码
- **[语法速查](/reference/034_syntax)** — 不按顺序阅读，直接查某个写法
- **[错误信息索引](/tools/060_errors)** — 编译器已经报错时直接查阅
