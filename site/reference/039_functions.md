# 函数与调用

`method` 关键字同时用于声明顶层函数和 `class` 方法。

## 声明

```nf
method line(x:int, y:int = 0):int {
    return x + y
}

method show(m:string) {
    console.print(m)
}

console.print(line(3), line(3, 4))
```

```text
3 7
```

`console.print` 会将单次调用的所有实参以空格连接并输出到同一行，末尾附带换行符；如需换行输出，请多次调用。

| 项目 | 规则 |
| --- | --- |
| 参数 | 每个参数都必须显式标注类型 |
| 返回类型 | 省略返回类型表示不返回值（语言无 `void` 关键字）。无返回值的调用不得出现在需要值的位置（例如 `console.print(show())`、`console.print(l.sort())`）；单独成句的 `l.sort()` 合法，返回值在语句结束时释放 |
| 默认值 | 紧跟在类型之后，例如 `y:int = 0`。调用时仅支持从右向左连续省略。默认值仅限**字面量、顶层 `const` 常量及其算术组合**（如 `wide:int = STEP * 4`）；函数调用、`console.read()` 或非 `const` 变量会在声明处报错：`default parameter value must be a literal, const, or arithmetic expression` |
| 命名实参 | 支持按参数名传参（例如 `connect("example.com", timeout: 10000, secure: true)`）：位置实参须在前，命名实参在后；实参严格按源码书写顺序求值。未知参数名、重复传参及漏传必填参数均在编译期报错。函数值（`fn`）与变长函数（如 `console.print`）不支持命名实参 |
| 重载 | 不支持函数或方法重载，同一作用域或 `class` 内不得重名 |
| 实参中的 `null` | 已标注类型的参数位置均接受 `null`（如 `f(null)`）。仅未标注类型的少数位置不接受单独的 `null`：变长 `console.print`，以及 `length`、`number.to_string`、`math.absolute_value`、`math.smaller`、`math.larger`。若需向这些位置传入空引用，请先绑定到带类型标注的变量（如 `let none:Bag = null`，再调用 `console.print(none)`） |
| 标识符冲突 | 在同一个 `class` 内，字段与方法共用同一命名空间，名称必须唯一 |

```nf-bad
method show(m:string) {
    console.print(m)
}

console.print(show("甲"))   // 报：show does not return a value, so there is no value at that position
```

## 传参

参数传递统一遵循单一的 `take` 二分法：未标 `take` 表示借用，显式标 `take` 表示移交所有权。

| 参数写法 | 传参语义 |
| --- | --- |
| 不写 `take`（默认，如 `method f(xs:list<int>)`） | 借用（值类型整份拷贝、`string` 共用不可变内存、独占对象与系统句柄为只读借用）。调用方变量不失效；被调方可读取、调用方法或就地修改，但不能 `return`、写入字段/容器或再移交给 `take` 参数 |
| 写 `take`（如 `method enqueue(take job:Job)`、`list.add`、`dict.set`、`thread.start`） | 移交所有权。无论参数是 `int`、`string`、`struct`、`class`、容器、`Bytes` 还是系统句柄，调用处传入**具名变量**均须显式写 `take x`（命名实参写 `job: take j`），原变量移交后立即失效；字面量与临时表达式免写 `take` |
| 签名与接口匹配 | `take` 属于接口方法与 `fn(take T):R` 函数值签名的一部分，必须严格匹配。泛型参数支持 `take item:T`。同一次调用中不得对同一对象路径及其祖先或子路径同时借用与 `take` |

```nf
struct Point {
    x:int
    y:int
}

method grow(p:Point) {
    p.x = p.x + 1        // 改的是拷贝
}

let orig:Point = Point { x: 1, y: 2 }
grow(orig)
console.print(orig.x)    // 1
```

默认参数为只读借用，因此仅需读取数据时无需添加额外关键字：

```nf
method word_count(words:list<string>):int {
    let total:int = 0
    for (word:string in words) {
        total = total + length(word)
    }
    return total
}

let items:list<string> = ["书包", "笔记本"]
console.print(word_count(items))       // 5
console.print(length(items))         // 2
```

标准库的十六个内建组同样只读借用首个参数（或方法点号左侧的接收者），显式写 `take` 的参数除外。只读借用共出现在四处：标准库入参、方法接收者、`for ... in` 遍历变量以及自定义函数的借用参数。其共同原则是借入方不取得所有权，因此不会导致调用方变量失效或被释放（详见[值与存放](/reference/038_memory)）。

## 返回

- 声明了返回类型的函数必须在每条控制流路径上显式 `return`，否则触发编译错误，编译器不会自动补齐默认值。
- 通过 `return` 返回引用类型同样表示移交所有权，函数内创建的对象由此交给调用方接收。
- 无返回值的函数可使用不带表达式的 `return` 提前返回，也可自然执行至函数末尾。
- 无返回值的调用不产生值，因此不能出现在需要值的位置。例如 `console.print(show())`、`console.print(length(xs.slice(0, 1).sort()))` 均会在类型检查阶段被拒绝；在期望具体类型的位置则会报 `expected int, got void; types do not convert automatically`。
- 每个函数仅支持返回一个值；如需返回多个值，请封装为 `struct`。

```nf-bad
method pick(x:int):int {
    if (x > 0) {
        return x
    }
}                     // 报：missing return in 'pick' (expected int)
```

在控制流分析中，若分支内任一路径移交了某个变量，离开该分支后该变量即被视为不再可用；循环体则会检查两遍。

## 顶层定义的顺序

同一文件内的顶层定义不区分声明先后。编译器会先收集全部顶层标识符，再进行类型检查与调用解析，因此函数可以调用在后方声明的函数或引用后方的顶层变量。但求值仍严格遵循源码顺序：顶层的 `let` 与 `const` 在程序实际执行到对应语句时才会求值与初始化。

## 函数值

具名顶层函数可以作为值传递，类型写作 `fn(参数类型):返回类型`，内部保存函数的入口地址。调用函数值与普通函数调用语法一致（例如 `cmp(a, b)`）。

```nf
method by_length(a:string, b:string):int {
    return length(a) - length(b)
}

method gap(first:string, second:string, by:fn(string, string):int):int {
    return by(first, second)
}

let cmp:fn(string, string):int = by_length
console.print(cmp("甲乙丙", "丁"), gap("甲", "乙丙丁", by_length))
```

```text
2 -2
```

函数值遵循以下限制：

| 限制 | 原因 |
| --- | --- |
| 仅支持顶层函数，不支持方法 | 方法依赖接收者 `this`，函数类型无法表达接收者的归属 |
| 无匿名函数与闭包 | 变量捕获会破坏单一持有者所有权模型 |
| 签名必须严格匹配 | 参数个数、各参数类型、`take` 标记及返回类型须完全一致；`fn(Job):int` 与 `fn(take Job):int` 为不同类型，不支持隐式转换 |
| 返回类型受限 | 参数类型不受限（支持 `take` 参数），但返回类型仅限 `boolean`、`int`、`float`、`byte`、`unicode`、纯整数 `enum` 或无返回值。因为编译期无法确定函数值指向哪个具体函数，无法静态证明返回内存的所有权归属 |
| 容器与装箱限制 | 函数值可存入三种容器（占 8 字节入口地址），但不能装箱为 `object`、不能作为 `dict` 键，也不能被 `console.print` 输出（含包含函数值的容器） |
| 判等语义 | 比较入口地址：同一函数的两份值相等，不同函数不相等 |

如需按枚举值分派一组操作，除了传递函数值，也可以直接使用 `switch`：

```nf
enum Kind { add, sub, mul }

method apply(k:Kind, a:int, b:int):int {
    switch (k) {
        Kind.add { return a + b }
        Kind.sub { return a - b }
        Kind.mul { return a * b }
    }
}

console.print(apply(Kind.mul, 3, 4))   // 12
```

## 未提供的写法

语言不提供构造函数（如 `init`）、`throws` 异常标注、函数重载以及自定义变长参数函数（仅 `console.print` 为变长）。
