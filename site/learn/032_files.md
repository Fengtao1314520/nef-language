# 多文件组织

当一个文件的代码越写越长时，我们自然会想到拆分。不过拆分的最好理由只有一个：**别的地方也需要复用这段代码**。如果只是觉得“看起来长了点”就硬拆，反而容易在修 bug 时改了一处、漏了另一处。

这一课我们会把三个文件组成一个小项目，然后把 `import`、`export` 和 `shared` 的用法一次理顺。

## 文件与命名空间

有些语言会把文件或目录当作命名空间，让你按模块名整块引入。Nef 不是这样：一个 `.nf` 文件本身就是一段程序，不是命名空间。你想用另一个文件里的内容时，需要在文件顶部**按标识符引入**，而对方也必须先用 `export` 把它导出来。至于给整个文件加统一前缀的写法，只在引入 `libs/` 里的包时才会用到。

这样做的好处很实在：读代码时看到任何一个外部标识符，都能直接在本文件开头的 `import` 语句里找到它的来源。

## 示例：多文件项目

我们把三个文件放在同一个目录里。首先是 `registry.nf`，它维护一份全局日志，供其他文件写入和查询：

```nf
// registry.nf
export shared log:list<string> = []

export method note(take entry:string) {
    log.add(take entry)
}

export method size():int {
    return length(log)
}
```

接着是 `louder.nf`，它引入了 `note`，并对外导出一个 `shout` 函数：

```nf
// louder.nf
import { note } from "./registry.nf"

export method shout(entry:string) {
    note(take entry)
}
```

这里 `entry` 是 `string`（共享类型），所以传入 `note(take entry)` 不会触发所有权移交，`shout` 的形参也不用标 `take`。

最后是入口文件 `main.nf`：

```nf
// main.nf
import { note, size } from "./registry.nf"
import { shout } from "./louder.nf"

note("开始")
shout("中间")
note("结束")
console.print("一共", size(), "条")
```

```text
一共 3 条
```

这三条记录都会写进同一份 `log`：`note` 直接记了两条，`shout` 把收到的文本转交给 `note` 记了一条。直接运行就行，不用先编译：

```text
nf main.nf
```

如果你用 `nf build main.nf -o tally.exe` 编译成可执行文件，运行结果也是一样的。

## import 语法

| 事项 | 规矩 |
| --- | --- |
| 形式 | `import { 名字, 名字 } from "./相对路径.nf"`，没有 `import * as`，也没有只写一句 `import "./x.nf"`；引入 `libs/` 中的包是另一种写法，见[多个文件](/reference/042_modules)的“包”一节 |
| 路径 | 结尾要有 `.nf`，分隔符只接受 `/`（Windows 上亦然）。按本文件所在目录解析的前提是**以 `./` 或 `../` 开头**；不带前缀时按运行命令时所在的目录解析，不应这样写 |
| 以谁为基准 | 以 `./` 或 `../` 开头时，按**书写该语句的文件**所在目录解析，与执行命令时所在的目录无关 |
| 大小写 | 编译器不核对：当前 Windows 上写 `./UTIL.nf` 也能引入 `util.nf`，换到大小写敏感的系统上就是另一个文件。解析的规则见[多个文件](/reference/042_modules) |
| 改名 | `import { helper as h } from "./util.nf"`，之后本文件内只使用 `h` |
| 未 export 的名称 | 无法引入：`'./util.nf' does not export 'hidden'` |
| 引入但未使用 | 花括号里列出的名称在本文件中一个都没有使用，这个名称的引入就是编译错误 |
| 文件不存在 | 编译报错，指出是哪条路径无法读取 |

需要注意的是，`import` 只能写在文件顶部，不能放进函数体里。

```nf-bad
// util.nf
method hidden(i:int):int { return i }

export method helper(i:int):int { return i }
```

```nf-bad
// main.nf
import { hidden } from "./util.nf"      // 报：'./util.nf' does not export 'hidden'

console.print(hidden(1))
```

## 文件执行顺序

每个文件的顶层代码都会执行一次，顺序规则很简单：**被引入的文件先执行，入口文件最后执行**。即使同一个文件被多条路径重复引入，也只会执行一次。

```nf
// dep.nf
console.print("dep 的顶层先跑")

export const limit:int = 3
```

```nf
// main.nf
import { limit } from "./dep.nf"

console.print("入口的顶层后跑", limit)
```

```text
dep 的顶层先跑
入口的顶层后跑 3
```

所以每个文件在入口运行之前就已经把自己准备好了。比如在前面的例子里，`registry.nf` 顶层的 `export shared log:list<string> = []` 会在 `main.nf` 第一行之前执行完毕，你不用担心日志还没初始化。

## `export` 与 `shared` 修饰符

不加 `export` 的标识符只在当前文件内可见，加上 `export` 才会对外导出。而 `export shared` 专门用来跨文件共享一份**可变的**容器，两者必须成对出现，不能单独写 `shared`。

| 声明形式 | 含义 | 谁能使用 |
| --- | --- | --- |
| `export const limit:int = 3` | 一个不再改变的值 | 其他文件引入后各自持有一份拷贝 |
| `export shared log:list<string> = []` | 一份可变的容器，全程序只有这一个 | 其他文件引入后修改的是同一份 |
| `export method note(...)` | 一个函数 | 任何文件都可引入 |

关于 `shared` 有两条编译期检查规则：第一，它**只能就地使用**，不能当作参数传出或赋给别的变量，否则会报错 `log is an 'export shared' name and can only be used in place, not handed out`（错误信息开头是对应的变量名）。第二，只有 `list`、`dict`、`hashset` 三种容器能标注 `shared`，因为值类型本来就各自拷贝，`string` 又不可变，都不需要共享标注。

## 循环依赖

两个文件不能互相 `import`。遇到循环依赖时，编译器会直接拒绝，你需要把公共部分抽到第三个文件里：

```nf-bad
// one.nf
import { two } from "./two.nf"    // 报：circular import between 'one.nf' and './two.nf'

export method one():int { return two() }
```

```nf-bad
// two.nf
import { one } from "./one.nf"    // 报：circular import between 'two.nf' and './one.nf'

export method two():int { return one() }
```

```nf-bad
// main.nf
import { one } from "./one.nf"

console.print(one())
```

编译器之所以两边都报错，是因为这种情况下根本没法决定谁的顶层应该先执行。只要把 `one` 和 `two` 共同依赖的代码挪进 `base.nf`，让两边各自引入，循环依赖就解开了。

## 文件拆分策略

决定一段代码要不要拆成独立文件时，可以问自己两个问题：第一，**它有没有第二处使用**？如果只有一处用到，就先留在原地，避免为了“以后可能复用”而徒增跳转成本。第二，**它需不需要知道调用方是谁**？比如计算税额的函数不关心调用方是命令行还是网页，就非常适合拆出来。

另外，标准库的十五个内置组（如 `console.print`、`length`、`file.read`）**不需要 `import`**，在任何文件里都能直接调用，也不会触发“引入未使用”的检查。

## 练习

试着把上面的三个文件真正写出来跑一遍，然后在 `main.nf` 里加一句 `import { size } from "./louder.nf"`。因为 `louder.nf` 并没有导出 `size`，先猜一下编译器会报什么，再运行核对。

接着再给 `registry.nf` 加一个 `export method clear()` 用来清空 `log`，并在 `main.nf` 打印之前调用一次，看看 `size()` 会返回多少。

## 本节要点

在 Nef 中，文件不是命名空间：`export` 决定哪些标识符对外可见，`import` 按标识符引入，相对路径以当前文件所在目录为基准，被引入文件的顶层先于入口文件执行。循环依赖会在编译期被直接拦截。

到这里，第 11 课就全部结束了。之后写代码时，你可以随时查阅[语法速查](/reference/034_syntax)、[标准库总览](/stdlib/044_index)和[错误信息索引](/tools/060_errors)。
