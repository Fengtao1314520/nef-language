# 值的所有权

把一份 `list` 交给另一个名字，下一行继续使用原来的名字时，编译器拒绝：`items has already been handed out, this name cannot be written again`。

只是多了一个名字，为什么值就不属于原来的名字了？这一课说明这条规则；后面的字段、装箱、传参都建立在这条规则之上。

## 一个值只有一个持有者

如果同一个值有两个持有者，会出现两类错误：一个持有者先释放，另一个随后读写已经失效的对象（悬垂引用）；或者同一块内存被释放两次（双重释放）。两者都发生在运行期，排查代价高。

这门语言不带垃圾回收器，所以所有权必须在编译期确定清楚。规则只有一条：**任何一个值，同一时刻只有一个持有者**（下文称“持有者”）。持有者负责在作用域结束时释放该值，运行期不需要跟踪还有多少引用。

其余内容都是这条规则的推论。

## 核心概念：交出、只读借用、共用、装箱

**交出**：把值的所有权交给另一个名称，原名称立即失效。转移之后仍然只有一个持有者，不存在两个名称各持一份的情况。

**只读借用**：读取或者使用该值，不接管所有权。操作结束后持有者不变。

**共用**：几个名称拿着同一个不可变的值，也就是同一块内存，走到作用域尽头谁都不归还。这一档今天只有文本。

**装箱**：把一个值放入 `object`，以便和不同类型的值放在一起；需要时再取回。

## 值类型与引用类型

值类型包括 `boolean`、`int`、`float`、`byte`、`unicode`、`struct`、`enum`。赋值时整份拷贝，两份互不影响。

引用类型包括 `class`、`object`、三种容器、`Json` 与 `bytes`，另外 `string` 单独算一档。可变的那一种赋值即交出，原名称失效；文本是共用，几个名称拿着的是同一块，谁都不负责释放。

```nf
class Bag {
    n:int
}

let a:Bag = new Bag(n: 1)
let b:Bag = a

console.print(b.n)             // 1
```

执行到第二行，`a` 已不再是持有者。

此时再写 `console.print(a.n)`，编译器的原文是 `a has already been handed out, this name cannot be written again`。

```nf-bad
class Bag {
    n:int
}

let a:Bag = new Bag(n: 1)
let b:Bag = a

console.print(a.n)             // 报：a has already been handed out, this name cannot be written again
```

文本走的是另一条：`let other:string = txt` 之后 `txt` 照旧能写，两处读到的还是同一块。

```nf
let txt:string = "喂"
let other:string = txt

console.print(txt, other)      // 喂 喂
```

一个可变的值只有一个持有者，但**能书写它的名称**不一定只有一个：后面讲到的四种只读借用就是这种情况，文本那几处共用的名称也算这种情况。

读取字段另算：`class` 的字段装着可变的那一种时，把它交给一个名字就是交出，之后读那个字段得到的是 `null`；字段里装的是文本时，那一读不动那个位置（见下文关于字段交出的说明）。

## 函数参数是只读借用

自定义函数与 `class` 方法接收引用类型参数时，收的是只读借用，参数前面不写任何记号：

```nf
method shout(t:string) {
    console.print(t)         // 喂
}

let word:string = "喂"
shout(word)
console.print(length(word))    // 1
```

`shout` 跑完这一次调用，`word` 还在调用方手上，同一个名字可以连着交几次。

标准库的十五个内建组（语言自带的成组函数）同一条：`console.print(word)`、`length(word)`、`word.split(" ")` 执行完毕后 `word` 仍然可用。

界线只有一条：**参数与被操作的对象都是只读借用；接手的是那五处写进位置的动作**（赋给一个名字、写进字段、写进容器的一个位置、装箱、`return`）。

另外两处调用也接手：`Socket`、`Listener`、`Process`、`Thread`、`HttpStream`、`FileReader` 这六类句柄的参数，以及 `thread.start` 的第二个入参。

如果每次调用都接管参数，容器将无法使用：向 `list` 添加一个元素就要把整份容器交出去。

句柄那两处按接手算，理由和别的值不一样：句柄身上带着“关掉之后那个号码就归别人”这件事。

在借来的句柄上关一次，调用方的名称就成了空句柄，下一次用它就是运行期的 10092。

所以交进去的是一个句柄，调用方那个名字立即失效，关闭由接收它的那一侧做。

只读借用不是“禁止写入”：那一个位置拿不到所有权，但读它、调用它的方法、就地修改它都可以（`words.add("雨伞")` 改的就是调用方持有的那个值）。

不许的是把可变的值带走：`return` 它、把它写进字段、装进容器的一个位置、交进一个会接手的位置、把读出来的值收进一个名字，这五处都是编译错误，报错原文里带着出问题的那个参数的名字。

参数是文本时走共用那一路：赋给一个名字、写进字段或容器的位置都不作废调用方的名字。

值类型的参数没有借与不借这一说：`int`、`float`、`byte`、`unicode`、`struct`、`enum` 传进去本来就是整份拷贝。

## 存进容器也是交出

```nf-bad
class Bag {
    n:int
}

let a:Bag = new Bag(n: 1)
let cs:list<Bag> = [a]
console.print(a)      // 报：a has already been handed out, this name cannot be written again
```

字面量中的 `[a]` 与 `cs.add(a)` 遵循同一条规则：容器里的这个位置成为该值的新持有者。因此 `[a, a]` 也是编译错误：一个值不能有两个持有者，一个位置只保存一份值。

存入值类型本来就是整份拷贝，`[p, p]` 可以照常书写，`p` 仍然可用。

`new` 括号中的字段初值同样按交出处理：

```nf-bad
class Bag {
    n:int
}
class Box {
    inner:Bag
}

let b:Bag = new Bag(n: 1)
let x:Box = new Box(inner: b)
console.print(b)      // 报：b has already been handed out, this name cannot be written again
```

`new Box(inner: b)` 之后 `b` 失效，`x.inner` 成为这个值的新持有者。

字段也遵循同一条规则：`class` 的字段装着可变的那一种（`class`、容器、`Json`、`bytes`、句柄）时，读出来交给一个名字就是交出，之后读这个字段得到的是 `null`。

字段里装的是文本时不走这一条：那一读是共用同一块，`o.i` 照旧读得出来。

所以不存在“让同一个对象被两处持有”的写法：`let a:Inner = o.i` 之后 `o.i` 已经为空，再读一次得到的是 `null`。

只是继续读取成员不算交出：`console.print(o.i.v)`、`o.list.add(x)` 这样的读取不产生新持有者，字段仍然持有它的值。完整的规则见[值与存放](/reference/038_memory)。

## 条件分支的合并规则

编译器不判断程序实际走哪条分支，它只看是否存在一条路径把值交出去：

```nf-bad
class Bag {
    n:int
}

method pick(take:int) {
    let one:Bag = new Bag(n: 1)
    let other:Bag = new Bag(n: 2)
    let cs:list<Bag> = []
    if (take == 1) {
        cs.add(one)
    } else {
        cs.add(other)
    }
    console.print(one.n)      // 报：one has already been handed out, this name cannot be written again
}
```

离开 `if` 时，两条分支的状态要合并：只要任意一条分支里 `one` 已不再是持有者，合并之后就不能再使用它。

即使实际执行走的是 `else` 分支，合并之后的结论仍然相同。

最初会觉得这条规则保守：实际执行走的是 `else`，却判定 `one` 已经交出。但编译器一旦放行，就等于承诺“此处 `one` 一定有值”，它无法为没有走过的路径作出保证。

需要在分支里继续使用一个值时，就把交出那一步移到分支之前，两条分支只做只读借用的调用：

```nf
class Bag {
    n:int
}

method show(b:Bag) {
    console.print(b.n)
}

method pick(items:list<Bag>, take:int):int {
    let one:Bag = items.remove_at(take)    // 取出后赋给名字：交出发生在分支之前
    if (take == 1) {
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

```nf-bad
class Bag {
    n:int
}

method shout_all(items:list<Bag>, cs:list<Bag>) {
    for (one:Bag in items) {
        cs.add(one)        // 报：one is a read-only borrow from iteration and cannot be passed as an argument
    }
    console.print(one.n)   // 报：undefined name 'one'
}
```

上面这段代码同时涉及两条规则。

遍历给出的 `one` 是只读借用：可以读取它，也可以调用它的方法，但不能交出去，出了这一轮就失效。

循环体要检查两遍。只检查一遍时，“第一轮把 `one` 交出去、第二轮开头这个名称已经为空”要到第二轮才能发现；检查两遍，就能在编译期报出来。

需要逐个取出元素时，使用下标：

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

这个循环结束后，`items` 每个位置上的文本都还在，长度也不变：读一个位置不取走那个值，`shout` 的参数是只读借用，两处都不作废调用方的名字。

要把那个值留在一个名字上，文本直接赋值就行（`let one:string = items[0]`），共用的是同一块；可变的那一种要从容器里取出（`items.remove_at(0)`）。

## 接收者与 `this`

调用 `c.bump()` 时，左侧的 `c` 是被操作的对象：方法在整个调用期间借用它，结束时归还，调用之后 `c` 照常可用。

方法体内的 `this` 是同一个句柄，规则相同：可以读取字段，可以就地修改这个对象，可以连续调用方法，但不能交出去。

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

`return this`、把 `this` 作为参数传出、`this as object`，这三条路径都会在编译期报错：一旦放行，`c` 与接收它的名称就同时成为持有者。需要返回一个对象时，另外 `new` 一个。

## 释放时机

一个作用域结束时，该作用域内声明的值按声明的**反序**释放，后声明的先释放。函数体、块、文件顶层都遵循同一套规则。

顶层只有一处不同：顶层声明的值要到**整个程序运行结束**才释放。

被 `import` 的文件先执行完，但它顶层声明的容器之后还要供本文件的函数使用，因为本文件的函数可能在其他文件的顶层中被调用。因此各文件的顶层依次执行完毕，再从入口文件的最后一行声明向前释放。

```nf
method build():list<string> {
    let parts:list<string> = ["甲", "乙"]
    return parts            // parts 随函数结束失效，容器交给接收它的名称
}

let all:list<string> = build()
console.print(length(all))  // 2
```

抛出异常与正常执行完毕采用同一套清理流程：`throw` 让当前函数立即结束，该函数作用域内的值仍然按反序释放。语言另外提供 `finally`，让清理在抛出与正常返回两条路上都执行，规则见[出错的时候](/reference/041_errors)。

`exit (code, message)` 也不会跳过释放，它只终止尚未执行的代码。

唯一例外是 `export shared` 标注的名称，它存活到进程结束。

这套规则的好处与限制都从这里来。

好处是：任何地方都不需要书写“用完记得关闭”，也就不存在“忘记关闭”这类错误；每个值的释放点就写在它所属的作用域里，读代码时不必推测。

限制是：同一个值不能同时交给两个名称使用。需要把一份容器传给三个函数时，三种写法各自解决不同的问题：

| 需求 | 写法 | 调用结束后 |
| --- | --- | --- |
| 只读取，不修改 | 参数直接写类型（`method total(xs:list<string>):int`）：自定义函数、方法与标准库那十五组的入参一律是只读借用 | 名字不作废，容器本身也不丢失；被调方要把那个值留住，就得自己写进一个位置 |
| 每个函数都要一份独立副本 | 拷贝之后再传出 | 各自修改，互不影响 |
| 多个文件确实共用一份可变值 | `export shared`，写在顶层 | 任何一处都不独占它，因此它既交不出去，也借不出去：连只读借用的参数也收不下它 |

第三种写法留给确实需要跨文件共用的场合。不需要共享时就不要标注 `shared`：读代码的人会把它当成一处真正的共享状态来对待。

## 装箱与拆箱

```nf
class Note {
    body:string
}

let n:Note = new Note(body: "便条")
let box:list<object> = []

box.add(n as object)        // n 交出去了
console.print(length(box))  // 1
```

装箱同样是一次交出：`n` 交出后不再是持有者。

值类型装箱（`42 as object`）本身就是一次拷贝，不涉及交出。

拆箱 `as` 接手那个值时才算交出：拆完之后这个装箱值已经为空，原来的位置再读取得到 `null`。

只是顺着读一下不算，`(box[i] as Note).body` 这样写，盒子与容器那个位置都不改动。完整说明见[自定义类型](/learn/029_types)。

## 跨文件共享：`export shared`

顶层的 `let` 属于本文件，不能导出。

确实需要在多个文件之间共用一份可变容器时，写 `export shared`。这个标注相当于在代码中声明：这份数据有多处使用。

共用只在这几个文件之间成立。把这些文件打包给别人使用时，包外面读不到 `shared` 的名字，也写不进去；要把这份状态提供出去，就在包里写一个函数，由函数交出内容。

```nf
// registry.nf
export shared log:list<string> = []

export method note(entry:string) {
    log.add(entry)
}
```

`export` 与 `shared` 必须成对书写，且只能出现在顶层。

带有这个标注的名称存活到进程结束，不参与作用域释放。

**不能交出**：`eat(log)`、`let x = log`、`return log` 都是编译错误，只能就地读写。

其中每个元素仍按普通规则处理：`log[0]` 读一下不取走那个值；元素是文本时直接赋给一个名字就行，那块内存是共用的。

日常代码很少需要这种共享标注。确实需要使用时，这个关键字会提醒后来读代码的人：这里存在共享状态。

## 练习

把“条件分支的合并规则”一节里的例子改成：在 `if` 之前先写 `let one:string = items[0]`，两条分支都调用 `shout(one)`。

先判断这样改能否通过检查，再动手修改。判断依据只有一条：两条路径都会把同一个名称交出去。

再比较三种写法：`shout(word)`、`console.print(word)`、`let one:string = word`。三处都不作废 `word`：前两处是只读借用，第三处是文本共用。

要找出会作废的那一处，看的是这个值有没有落进一个位置——`let one:Bag = bag`、`box.add(bag)`、`bag as object` 那三种才会。

## 本节要点

交出的只有五处：赋给一个名字、写进字段、写进容器的一个位置、装箱、`return`；交出之后原名称失效。

传参不在这一列——自己写的函数、方法与标准库的入参、方法接收者、`for` 给出的循环变量都是只读借用，借用结束后持有者不变。

文本单独一档：落进第二个位置是共用同一块，几处都不作废、都不负责释放。释放点写在作用域里，抛出异常与正常执行完毕采用同样的清理流程。

下一节讲条件分支与循环。
