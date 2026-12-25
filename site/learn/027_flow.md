# 判断与循环

假设我们要给程序加上两个常见功能：金额超过 100 时单独输出一句“大额”，以及把所有条目从头到尾累加出总数。前者靠条件分支，后者靠循环。

这一课我们会带你掌握 `if`、`for`、`while` 和 `switch`，同时说说为什么 Nef 的条件位置只接受布尔值。

## 条件表达式必须是 boolean

你可能在其他语言里写过 `if (list)`、`if (0)` 或 `if (name)`，然后还得去记空字符串算不算假、空容器算不算假。在 Nef 里不用记这些：`if` 和 `while` 的括号里必须是 `boolean` 类型。数字、文本和容器直接写进去都会编译报错，你需要显式写出返回布尔值的比较表达式：

```nf
let count:int = 0

if (count != 0) {
    console.print("有货")
} else {
    console.print("卖完了")
}
```

```text
卖完了
```

这里 `count` 是 `int`，不能直接当作条件；`count != 0` 的结果是 `boolean`，所以可以通过检查。

逻辑运算符 `&&` 和 `||` 也只接受 `boolean`，并且都是短路运算：`&&` 左边为假时不再计算右边，`||` 左边为真时不再计算右边；`!` 用于取反。此外 Nef 没有三元运算符，像 `n > 0 ? "正" : "负"` 这样的写法不被接受，你可以改用完整的 `if` / `else`，或者把判断抽成一个小函数。

## 多分支条件

需要区分多个区间时，用 `else if` 依次往后写就行：

```nf
let n:int = 9

if (n > 9) {
    console.print("大了")
} else if (n == 9) {
    console.print("正好")
} else {
    console.print("还差")
}
```

```text
正好
```

`else if` 可以连续写任意多条，末尾的 `else` 则可根据需要省略。

## 计数循环

Nef 的计数循环只有 `until` 这一种形式，并且不包含右端的值：

```nf
let total:int = 0

for (i:int from 0 until 5) {
    total = total + i
}

console.print(total)          // 10
```

这里 `0 until 5` 依次取 `0、1、2、3、4`，共五次。如果你想把 `5` 也算进来，写成 `0 until 6` 即可。因为没有包含右端的形式，也没有 `..` 运算符，上界取不取永远只有一个答案。

循环变量 `i` 同样必须标注类型，并且只在循环体内有效，出了循环再访问就会报错。计数循环产生的是 `int`，标注成其他类型会因为不做隐式类型转换而报错。

## 遍历容器

容器和文本都可以直接用 `for ... in` 遍历：

```nf
let names:list<string> = ["阿明", "小云", "老张三点"]
let short:int = 0

for (name:string in names) {
    if (length(name) <= 3) {
        short = short + 1
    }
}

console.print(short, length(names))   // 2 3
```

`length(name)` 按码点计数，一个汉字算一个，因此三个名字里只有 `阿明` 和 `小云` 满足 `<= 3`，输出 `2 3`。

循环变量标注的类型必须与被遍历对象产生的元素一致：`list<T>` 产生 `T`，`dict<K,V>` 只产生键 `K`，文本产生 `unicode`。写错类型时，编译器会提示 `types do not convert automatically`。

另外，遍历得到的 `name` 是**只读借用**：你可以读它或调用它的方法，但不能移交给其他变量或函数，本轮结束即失效。关于为什么这样设计，我们在[值的所有权](/learn/026_ownership)的“循环体的两轮检查”一节已经详细说明过了。

## while、break、continue

当循环次数事先不确定时，可以使用 `while`：

```nf
let n:int = 0
let kept:int = 0

while (n < 6) {
    n++
    if (n == 3) {
        continue
    }
    if (n == 5) {
        break
    }
    kept = kept + 1
}

console.print(n, kept)        // 5 3
```

当 `n` 加到 `3` 时，`continue` 会跳过这一轮剩余的代码，直接回到条件判断，所以 `kept` 没有加 1；加到 `5` 时，`break` 直接跳出循环，因此最终 `n` 停在 `5`，`kept` 为 `3`。

要注意的是，`break` 和 `continue` 都只作用于最内层循环，Nef 没有带标签的跳出语法。如果想一次性退出两层循环，可以把外层逻辑放进函数，然后用 `return` 返回。

## switch 表达式

`switch` 会把一个值和若干标签依次比较，命中哪条分支就执行哪条。每个分支执行完后不会继续往下贯穿，所以你不用手写 `break`：

```nf
let score:int = 87

switch (score / 10) {
    9, 10 { console.print("甲") }
    8 { console.print("乙") }
    default { console.print("还要练") }
}
```

```text
乙
```

`87 / 10` 是整数除法，向零截断后得到 `8`，因此命中了 `8` 所在的分支。你也可以像 `9, 10` 这样在同一个分支里并列多个标签。

目前支持作为 `switch` 判定对象的类型有六种：`enum`、`int`、`byte`、`unicode`、`boolean`、`string`。标签必须是编译期能确定的值，例如数字、负数、`enum` 成员、`true`、`false` 或 `const` 常量。变量、`null` 以及区间都不支持；需要判断区间时，用 `if` / `else if` 就好。

## 枚举的完整匹配

用 `enum` 作为 `switch` 的判定对象时，你必须把所有成员都列全；如果漏掉成员又没写 `default`，编译器会直接报错：

```nf
enum Door { open, closed, broken }

method describe(d:Door):string {
    switch (d) {
        Door.open { return "开着" }
        Door.closed { return "关着" }
        Door.broken { return "坏了" }
    }
}

console.print(describe(Door.closed))    // 关着
```

这里三个成员都覆盖到了，所以不写 `default` 也能通过检查，而且每条分支都返回了值，函数末尾也不用再补 `return`。这条检查在维护代码时很有用：以后一旦给 `Door` 新增第四个成员，编译器就会把所有漏掉它的 `switch` 一次性找出来。关于 `enum` 的更多用法，我们会在[第 9 课：接口与枚举](/learn/030_contracts)里专门讲。

## 块与作用域

一对花括号 `{ }` 构成一个作用域，块里声明的变量在块外不可见。而且 Nef 不允许变量遮蔽（内层同名变量覆盖外层变量）：

```nf
let x:int = 1

if (x > 0) {
    let y:int = 2
    console.print(x + y)      // 3
}
```

> 注意：如果外层已经声明了 `x`，块内再写 `let x:int = 2` 会编译报错。禁用遮蔽可以避免“改了内层的 `x`，外层值却没变”的困惑，写长函数时只要给中间变量起各自清楚的名字就行。

## 练习

试着把前面 `while` 一节的例子改写成 `for (i:int from 1 until 7)`，保持 `continue` 和 `break` 的条件不变。动手之前先推算一下最后输出的两个数字会不会变。

改完再想想：如果把 `break` 的条件从 `n == 5` 改成 `n == 7`，最终 `kept` 会是多少？

## 本节要点

在 Nef 中，条件位置只接受 `boolean`；计数循环统一使用左闭右开的 `from ... until ...`；`break` 和 `continue` 只作用于最内层循环，想跨层退出就改用函数和 `return`。

下一节我们来认识三种容器：有序列表、键值映射和哈希集合。
