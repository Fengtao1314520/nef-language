# 变量与类型标注

在 Nef 中，你可以使用 `let` 声明变量，使用 `const` 声明常量。无论是哪一种，声明时都必须显式标注类型。

这一课我们会介绍 `let` 与 `const` 的区别、为什么不能省略类型标注，以及 `null` 检查和布尔条件的基本写法。

## 变量与常量

```nf
let name:string = "雨伞"
let count:int = 0
const limit:int = 3

count = count + 1
console.print(name, count, limit)
```

```text
雨伞 1 3
```

`let` 声明的变量可以重新赋值，而 `const` 声明的常量不行。在上面的例子中，第四行把 `count` 加 1，因此输出结果为 `1`；`limit` 保持不变。如果你尝试写 `limit = 4`，编译器会在编译期直接报错，不用等到运行时才发现。

## 为什么要写类型标注

类型写在变量名后面，用冒号分隔，例如 `let count:int = 0`。如果省略类型标注，编译会失败，报错原文为：

`declaration of count requires an explicit type annotation`

Nef 的编译器不会从右侧的初始值推断类型。刚开始写的时候，你可能会觉得每个声明都要写类型有点重复；但在阅读别人的函数或排查问题时，变量、参数、返回值和字段的类型都直接写在当前行上，你不需要跳转到定义处就能看懂它们的含义。

## `const` 的使用范围

`const` 只能用于值类型和 `string`：

```nf
const limit:int = 100
const greeting:string = "你好"     // 可以：文本不可变，没有第二个持有者能改它
```

```nf-bad
const items:list<string> = ["书包"]   // 报：'const' requires a value type or string, got list<string>
```

原因在于 `list` 属于可变引用类型。即使禁止重新给 `items` 赋值，你依然可以修改它内部的元素，或者把它的所有权移交给其他变量，让原来的 `items` 失效。所有权移交的细节先不用担心，我们在[值的所有权](/learn/026_ownership)一课会专门讲。

`string` 则是个例外：字符串本身不可变，不存在内容被其他持有者修改的风险，因此可以安全地搭配 `const` 使用。需要保存可变容器时，用 `let` 就行。

## 赋值与自增

赋值时，值类型会整份拷贝，可变引用类型会转移所有权，而 `string` 会共享同一块内存。

如果只是想把数字加 1 或减 1，直接写 `x++` 或 `x--` 就可以。它们只能作为独立语句使用，并且只支持 `int`、`float` 和 `byte`：

```nf
let total:int = 0
total = total + 1
total++
console.print(total)     // 2
```

注意，Nef 不支持 `+=`、`-=`、`*=` 这类复合赋值运算符，需要写成完整的 `total = total + 1`。

## 默认值

在 Nef 中，对象创建后所有字段都会被初始化，不会出现内容未定义的情况。使用 `new` 创建对象时，字段会获得对应类型的默认值：

| 类型 | 默认值 |
| --- | --- |
| `int`、`float`、`byte`、`unicode` | `0`、`0.0`、`0`、码点 0 |
| `boolean` | `false` |
| `string`、`list`、`dict`、`hashset`、`object` | `null` |

这张表只适用于对象字段。对于 `let` 声明的局部变量，你仍然必须提供初始值；如果暂时还没有值，可以显式写成 `let s:string = null`。

## `null` 检查

`null` 表示一个引用目前没有指向任何值。数值类型永远不可能是 `null`：`0` 只是一个普通的数字，并不代表“没有值”。

```nf
let maybe:string = null

if (maybe != null) {
    console.print("拿到了:", maybe)
} else {
    console.print("什么也没拿到")
}
```

```text
什么也没拿到
```

判空检查不仅是为了让代码更清晰，也是避免运行时抛出 `10092` 号错误的唯一手段，因为编译器目前不跟踪变量是否为空。如果你在 `let m:string = null` 之后直接调用 `length(m)`，编译检查仍会通过，直到运行到这一行时才会抛出 `10092` 号错误（`accessing a member or calling a method on an empty handle`）。而且，就算你先判过空，之后又把 `null` 赋回去再继续访问，编译器也不会拦截。

> 注意：判空是运行时保护机制，不是编译期保证。编译器只检查类型，不检查某个时刻句柄里是否真的存着值。

## 没有隐式类型转换

无论是赋值还是传参，Nef 都不会做隐式类型转换。只要类型不匹配，即使看起来非常接近，编译也会报错：

```nf-bad
let total:float = 3       // 报：expected float, got int; types do not convert automatically
let ok:boolean = 1        // 报：expected boolean, got int; types do not convert automatically
```

如果你确实需要转换类型，请使用 `as` 显式写出，例如 `3 as float`、`3.9 as int`。关于数值类型转换的具体规则，我们会在[数字与小数](/learn/024_numbers)中详细介绍。

## 条件表达式必须是 `boolean`

在一些其他语言中，你可以写 `if (items)` 来判断容器是否非空。但在 Nef 里，`if` 等条件位置只接受 `boolean` 类型：

```nf
let items:list<string> = ["书包"]

if (length(items) > 0) {
    console.print("有东西")
}
```

```text
有东西
```

这里 `length(items) > 0` 的结果是 `boolean`，所以可以通过检查。如果你直接写 `if (items)`，编译器会报错：`expected boolean, got list<string>; types do not convert automatically`。

> 注意：Nef 没有“真值”（truthy/falsy）语义。`0`、空字符串和空容器都不会自动当作 `false`，它们只是各自类型下的普通值。

## 练习

试着把本课开头示例里的 `count = count + 1` 移动到 `const limit:int = 3` 之前，运行 `nf check` 看看编译器会报什么。

接着，把 `limit` 的 `const` 改成 `let`，再判断程序能否通过检查，以及输出的第三个值会不会变化。

## 本课小结

声明变量或常量时，类型标注写在变量名后面，变量、参数、返回值和字段这四个位置都不能省略。`let` 可以重新赋值，而 `const` 不行，并且 `const` 只能搭配值类型和 `string`。

下一课我们来看数值运算：整数除法与取余的符号规则，以及运算溢出时会发生什么。
