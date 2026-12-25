# 值的所有权

你可能会遇到这样一个报错：把一份 `list` 交给另一个变量，下一行继续使用原来的变量时，编译器拒绝了：`items has already been handed out, this name cannot be written again`。

只是多了一个变量，为什么原来的值就不属于它了？这一课我们就把这条规则梳理透彻；后面的字段、装箱和传参都会建立在它之上。

## 一个值只有一个持有者

如果同一个值同时有两个持有者，运行时就容易出现两类严重错误：一个持有者先释放内存，另一个随后去读写已经失效的对象（悬垂引用）；或者同一块内存被释放两次（双重释放）。这两类问题都发生在运行期，排查起来非常麻烦。

Nef 没有垃圾回收器，因此必须在编译期把所有权确定好。规则其实只有一条：**任何一个值，同一时刻只有一个持有者**。持有者负责在作用域结束时释放这个值，运行时不需要再去统计还有多少引用。其余所有规则，都是这条核心规则的推论。

## 核心概念：移交、只读借用、共用、装箱

在往下读之前，我们先统一四个高频词的含义：

- **移交**：把值的所有权转移给另一个变量，原来的变量立即失效，转移后仍然只有一个持有者。
- **只读借用**：读取或使用该值，但不接管所有权，操作结束后持有者不变。
- **共用**：几个变量共享同一个不可变的值（同一块内存），作用域结束时不执行释放。目前只有 `string` 属于共享类型。
- **装箱**：把一个值放进 `object`，方便和不同类型的值放在一起，需要时再取回。

## 值类型与引用类型

Nef 的值类型包括 `boolean`、`int`、`float`、`byte`、`unicode`、`struct`、`enum`。它们在赋值时会整份拷贝，两份之间互不影响。

引用类型包括 `class`、`object`、三种容器、`Json` 与 `Bytes`，而 `string` 单独属于共享类型。可变引用类型在赋值时会移交所有权，原变量随即失效；`string` 则是多个变量共用同一块不可变内存，不负责释放。

```nf
class Bag {
    n:int
}

let a:Bag = new Bag(n: 1)
let b:Bag = take a

console.print(b.n)             // 1
```

执行到第二行时，`a` 通过 `take a` 移交了所有权，不再是持有者。如果你接着写 `console.print(a.n)`，编译器就会直接拦截，报错原文是 `a has already been handed out, this name cannot be written again`：

```nf-bad
class Bag {
    n:int
}

let a:Bag = new Bag(n: 1)
let b:Bag = take a

console.print(a.n)             // 报：a has already been handed out, this name cannot be written again
```

文本走的则是另一条路：执行 `let other:string = txt` 之后，`txt` 照样可以正常使用，两个变量读到的是同一块内存：

```nf
let txt:string = "喂"
let other:string = txt

console.print(txt, other)      // 喂 喂
```

所以严格来说，一个可变的值虽然只有一个持有者，但**能引用它的标识符**不一定只有一个：后面会讲到的只读借用，以及 `string` 的多处共用，都属于这种情况。

另外，读取对象字段的规则也一样：如果 `class` 的字段保存的是可变引用类型，通过 `take` 把它赋给变量时会移交所有权，原字段变成 `null`；如果保存的是 `string`，读取则不会置空字段。

## 函数参数是只读借用

我们自己写的函数和 `class` 方法在接收引用类型参数时，默认都是只读借用，参数前面不用写任何修饰符：

```nf
method shout(t:string) {
    console.print(t)         // 喂
}

let word:string = "喂"
shout(word)
console.print(length(word))    // 1
```

`shout` 调用结束后，`word` 依然在调用方手里，你可以继续用它调用其他函数。标准库的十五个内建组也是同样规则：`console.print(word)`、`length(word)`、`word.split(" ")` 执行完后，`word` 都仍然可用。

这里的界线非常清晰：**不写 `take` 就是借用，写了 `take` 就是移交**。函数或方法参数不标 `take` 即只读借用。

当被调方确实需要接管所有权时（包括自定义 `method enqueue(take job:Job)`、容器写入 `list.add`/`dict.set`、`thread.start` 工作函数、以及系统句柄移交），声明处和调用处都要显式写上 `take`。

## 存进容器与构造对象必写 `take`

把独占对象放进容器时，也必须显式写上 `take`，容器里的那个位置会成为新的持有者：

```nf-bad
class Bag {
    n:int
}

let a:Bag = new Bag(n: 1)
let cs:list<Bag> = [take a]
console.print(a)      // 报：a has already been handed out, this name cannot be written again
```

字面量里的 `[take a]` 和 `cs.add(take a)` 遵循同一条规则，因此 `[take a, take a]` 也是编译错误——一个值不能同时有两个持有者，容器的每个位置只能存一份值。

至于值类型字面量，存入本来就是整份拷贝，所以 `[p, p]` 可以照常写；但通过 `take` 参数（如 `nums.add(take n)`）传入具名变量时，按统一规则移交后 `n` 也会失效（字面量 `nums.add(10)` 可以省略 `take`）。

用 `new` 构造对象时，独占字段的初值同样必须写 `take`：

```nf-bad
class Bag {
    n:int
}
class Box {
    inner:Bag
}

let b:Bag = new Bag(n: 1)
let x:Box = new Box(inner: take b)
console.print(b)      // 报：b has already been handed out, this name cannot be written again
```

`new Box(inner: take b)` 之后 `b` 就失效了，`x.inner` 成为这个值的新持有者。

从 `class` 字段里往外移出独占对象（`class`、容器、`Json`、`Bytes`、带数据 `enum`、句柄）时，也要写 `take`（例如 `let a:Inner = take o.i`），之后再读这个字段得到的是 `null`。

如果字段里装的是值类型或 `string`，则保持拷贝或共享语义，`let n:int = o.count` 和 `let s:string = o.name` 都不用写 `take`，也不会置空字段。

当然，单纯读取成员不算移交：像 `console.print(o.i.v)` 或 `o.list.add(1)` 都不会产生新的持有者，原字段仍然持有它的值。完整的存放规则可以参考[值与存放](/reference/038_memory)。

## 条件分支的合并规则

编译器在检查 `if` 语句时，不会推测程序运行时到底会走哪条分支，而是保守地假设每一条路径都可能被执行：

```nf-bad
class Bag {
    n:int
}

method pick(choice:int) {
    let one:Bag = new Bag(n: 1)
    let other:Bag = new Bag(n: 2)
    let cs:list<Bag> = []
    if (choice == 1) {
        cs.add(take one)
    } else {
        cs.add(take other)
    }
    console.print(one.n)      // 报：one has already been handed out, this name cannot be written again
}
```

离开 `if` 时，编译器会合并两条分支的所有权状态：只要任意一条分支里 `one` 已经移交了，合并之后它就不可再用。哪怕实际运行时走的是 `else` 分支，编译结论也一样。

刚开始接触时，你可能会觉得这条规则有点保守。不过如果编译器放行，就等于承诺“这里 `one` 一定有值”，而它无法为没走过的分支做保证。如果你想在分支之后继续使用这个值，可以把移交操作提到分支之前，让分支里只做只读借用：

```nf
class Bag {
    n:int
}

method show(b:Bag) {
    console.print(b.n)
}

method pick(items:list<Bag>, idx:int):int {
    let one:Bag = items.remove_at(idx)     // 取出后赋给名字：移交发生在分支之前
    if (idx == 1) {
        show(one)                          // 参数是只读借用，one 此后照旧能写
    } else {
        show(one)
    }
    console.print(one.n)
    return length(items)
}

let boxes:list<Bag> = [new Bag(n: 7), new Bag(n: 8)]
console.print(pick(boxes, 1), length(boxes))
```

```text
8
8
1 1
```

## 循环体的两轮检查

在 `for` 循环里，我们再看一个常见报错：

```nf-bad
class Bag {
    n:int
}

method shout_all(items:list<Bag>, cs:list<Bag>) {
    for (one:Bag in items) {
        cs.add(take one)        // 报：one handed out by iteration is a read-only borrow and cannot be handed out
    }
    console.print(one.n)        // 报：undefined name 'one'
}
```

这段代码其实触发了两条规则。首先，遍历出来的 `one` 是只读借用：你可以读它或调用它的方法，但不能移交，而且离开本轮循环就失效。其次，编译器会对循环体做两轮所有权状态检查，这样就能在编译期拦截“第一轮移交之后，第二轮开头变量已经失效”的问题。

如果你只想按顺序读取元素，用下标循环就可以：

```nf
method shout(t:string) {
    console.print(t)
}

method shout_all(items:list<string>) {
    for (i:int from 0 until length(items)) {
        shout(items[i])          // 读一个位置不取走值，shout 的参数也是只读借用
    }
}
```

这个循环结束后，`items` 里的文本全都还在，长度也没变，因为按索引读取和只读借用传参都不会让变量失效。如果你想把元素存到一个变量里，文本可以直接赋值（`let one:string = items[0]`），底层共用同一块内存；可变引用类型则需要用 `items.remove_at(0)` 从容器里取出。

## 接收者与 `this`

当你调用 `c.bump()` 时，方法在整个调用期间借用 `c`，调用结束后 `c` 照常可用。方法体内的 `this` 指向同一个句柄，规则也完全一样：你可以读取字段、就地修改对象或继续调用方法，但不能把它移交出去。

```nf-bad
class Bag {
    n:int

    method bump():int {
        n = n + 1          // 就地修改自身：允许
        return n
    }

    method copyOut():Bag {
        return this        // 报：'this' is a read-only borrow of the method receiver and cannot be handed out
    }
}
```

`return this`、把 `this` 当作参数传出，或者写 `this as object`，都会在编译期报错。因为一旦放行，`c` 和接收它的变量就会同时成为持有者。如果确实需要返回一个对象，直接另外 `new` 一个就行。

## 释放时机

当一个作用域结束时，里面声明的值会按声明的**反序**释放（后声明的先释放）。函数体、代码块和文件顶层都遵循这套规则。不过文件顶层有一点特别：顶层声明的值要等到**整个程序运行结束**才释放。

这是因为被 `import` 的文件虽然先执行完，但它顶层的容器可能还要供本文件的函数使用，而这些函数可能在其他文件的顶层被调用。因此所有文件的顶层会依次执行完，最后再从入口文件的最后一行声明向前释放。

```nf
method build():list<string> {
    let parts:list<string> = ["甲", "乙"]
    return parts            // parts 随函数结束失效，容器交给接收它的名称
}

let all:list<string> = build()
console.print(length(all))  // 2
```

抛出异常和正常返回走的是同一套清理流程：`throw` 会让当前函数立即结束，但作用域里的值依然会按反序释放。此外，Nef 还提供了 `finally`，让清理逻辑在正常返回和抛出两条路上都能执行，细节见[出错的时候](/reference/041_errors)。

`exit (code, message)` 同样不会跳过释放，它只是终止还没执行的代码。唯一的例外是 `export shared` 声明的变量，它会一直存活到进程结束。

这套设计的好处很明显：你不需要在各处手动写“用完记得关闭”，也不会出现忘记释放的问题，读代码时一眼就能看到每个值的释放位置。相应的限制是，同一个可变值不能同时交给两个变量。如果你想把一份容器传给多个函数，可以按需求选择三种写法：

| 需求 | 写法 | 调用结束后 |
| --- | --- | --- |
| 只读取，不修改 | 参数直接写类型（`method total(xs:list<string>):int`）：自定义函数、方法与标准库那十五组的入参一律是只读借用 | 名字不作废，容器本身也不丢失；被调方要把那个值留住，就得自己写进一个位置 |
| 每个函数都要一份独立副本 | 拷贝之后再传出 | 各自修改，互不影响 |
| 多个文件确实共用一份可变值 | `export shared`，写在顶层 | 任何一处都不独占它，因此它既交不出去，也借不出去：连只读借用的参数也收不下它 |

第三种写法留给确实需要跨文件共享状态的场景；如果不需要共享，就别加 `shared`，以免让阅读代码的人误以为这里有全局可变状态。

## 装箱与拆箱

把可变引用类型装箱进 `object` 时，同样需要显式写 `take`：

```nf
class Note {
    body:string
}

let n:Note = new Note(body: "便条")
let box:list<object> = []

box.add(take n as object)   // n 显式 take 装箱移交
console.print(length(box))  // 1
```

装箱也是一次所有权移交，所以 `n` 之后不再是持有者。值类型装箱（例如 `42 as object`）本身就是拷贝，不涉及移交。

拆箱时，如果你用 `as` 接管那个值，原装箱值会被置空，再读就是 `null`；如果只是像 `(box[i] as Note).body` 这样顺手读取成员，盒子和容器位置都不会被改动。完整的装箱与拆箱规则会在[自定义类型](/learn/029_types)里展开讲解。

## 跨文件共享：`export shared`

文件顶层的 `let` 只属于本文件，不能直接导出。如果你确实需要在多个文件之间共用一份可变容器，可以写成 `export shared`，明确告诉读代码的人：这份数据有多处共同使用。不过这种共享只在工程内的文件间生效；打包对外使用时，包外无法直接读写 `shared` 变量，需要通过包内函数提供访问。

```nf
// registry.nf
export shared log:list<string> = []

export method note(take entry:string) {
    log.add(take entry)
}
```

`export` 和 `shared` 必须成对出现，并且只能写在文件顶层。带有这个标注的变量会存活到进程结束，不参与作用域释放，而且**不能移交**：你不能把它赋给其他变量，也不能当作参数传递，只能在原地读写。

至于里面的元素，依然按普通规则处理：读 `log[0]` 不会取走值，元素如果是文本还可以直接赋给变量共用。日常写代码其实很少用到 `export shared`，只有在确实需要跨文件共享状态时再考虑它。

## 练习

试着把“条件分支的合并规则”一节的例子改成：在 `if` 之前先写 `let one:string = items[0]`，然后两条分支都调用 `shout(one)`。先判断一下能不能通过检查，再动手改。

接着对比一下三种写法：`shout(word)`、`console.print(word)` 和 `let one:string = word`。它们都不会让 `word` 失效，因为前两处是只读借用，第三处是文本共用。

真正会让变量失效的，是把可变值移交给某个新位置——比如 `let one:Bag = take bag`、`box.add(take bag)` 或 `take bag as object`。

## 本节要点

触发所有权移交的地方一共有六处：赋给变量、写入字段、存入容器元素、装箱、`return` 以及 `take` 参数传递。移交后原变量就会失效，并且独占对象必须显式写 `take`（返回本地变量例外）。

不在这个列表里的都是只读借用：普通函数与方法的参数、方法接收者 `this`、以及 `for` 循环的迭代变量。借用结束后，持有者保持不变。

`string` 则是独立的共享类型，赋值或存入其他位置时共用同一块内存，原变量不失效，也不负责释放。所有值的释放点都由作用域决定，异常和正常返回走同一套清理流程。

下一节我们来看看条件分支与循环。
