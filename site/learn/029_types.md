# 自定义类型

假设你要记录一笔支出，包含日期、金额和备注三个字段。它们总是一起传递、一起修改，如果拆成三个变量，每次调用函数都要传三个参数，改起来很麻烦。这时候，把它们组合成一个自定义类型就顺手多了。

Nef 提供了两种组合方式：`struct` 用来定义值类型，`class` 用来定义引用类型。这一课我们先掌握它们的用法，然后把第 5 课学过的所有权差异再对照一遍。

## `struct` 与 `class` 的区别

`struct` 是值类型：宽度在编译期确定，赋值时整份拷贝，判等逐字段比较。底层上变量保存的是 8 字节句柄，字段数据在堆上，整份拷贝会复制堆上的整块数据，因此两份副本互不影响。

`class` 则是引用类型：值存放在堆上，变量持有的是指向它的句柄。赋值和 `return` 都会移交所有权，传参是只读借用，判等比较的是是否为同一个对象。

此外，文件顶层还可以定义 `interface`（约束方法集合）、`enum`（给一组整数命名），或者用 `type Names = list<string>` 给已有类型起别名（它不是新类型，用起来和 `list<string>` 完全等价）。这四种定义都不能嵌套在 `struct` 或 `class` 里面，更多细节可以参考[定义](/reference/040_definitions)。

## struct

`struct` 只能声明字段，不能声明方法：

```nf
struct Point {
    x:int
    y:int
}

let a:Point = Point { x: 1, y: 2 }
let b:Point = a

b.x = 9
console.print(a.x, b.x)       // 1 9
```

因为 `b` 是 `a` 的整份拷贝，所以修改 `b.x` 不会影响 `a`。用 `==` 比较两个 `struct` 时，也会逐字段比较，所有字段都相等才返回 `true`。

### 字段的限制

`struct` 的字段只能放值类型、`string` 或另一个 `struct`。如果把 `class`、`object`、`list`、`dict`、`hashset` 放进字段里，编译器会直接拒绝，提示 `struct field must be a value type, string, or struct, got Note`。

因为这些类型的值只是一个句柄，按字节拷贝后会让两个 `struct` 指向同一个可变对象，违背了“两份互不影响”的语义。想组合这类对象时，改用 `class` 就行。`string` 因为不可变，所以是个例外。

构造 `struct` 使用字面量，而且**字段必须全部列全**：

```nf-bad
struct Point {
    x:int
    y:int
}

let p:Point = Point { x: 1 }    // 报：Point's field y was not given a value: a literal must list all fields
```

字段顺序可以调整，但不能漏写或写错字段名。此外，你也可以定义没有任何字段的空 `struct`，它占 0 字节。

## class

在 `class` 里，字段和方法都是可选的，只声明字段不写方法完全合法：

```nf
class Counter {
    n:int

    method bump():int {
        n = n + 1
        return n
    }
}

let c:Counter = new Counter()
console.print(c.bump(), c.bump())   // 1 2
```

`new Counter()` 会在堆上创建对象，并把所有字段初始化为对应类型的默认值（`0`、`0.0`、`false`、`null`），不会出现未定义状态。你也可以按字段名直接传初值，比如 `new Counter(n: 10)`；但只要用了这种写法，就必须把所有字段都给全，漏掉的不会自动补默认值。

Nef 的 `class` 没有构造函数（没有 `init` 之类的方法）。在方法体内访问自身字段时，直接写字段名就行，`this` 可以省略。

另外，同一个 `class` 里的方法名必须唯一，不支持重载；字段名和方法名也共用同一命名空间，所以 `x:int` 和 `method x()` 不能同时存在。判等 `==` 比较的是对象身份，不看字段内容。

## 赋值的所有权语义

`struct` 和 `class` 最大的区别就在赋值时。`class` 赋值会移交所有权，原来的变量立即失效：

```nf-bad
class Box {
    n:int
}

let p:Box = new Box(n: 1)
let q:Box = take p
console.print(p.n)    // 报：p has already been handed out, this name cannot be written again
```

而 `struct` 赋值得到的是独立拷贝，两个变量都能继续用。所以选择用哪个时，只需要问自己一个问题：赋值之后，原来的变量还要不要继续用？要就用 `struct`，不需要（或者本来就该只由一处持有）就用 `class`。

> 注意：Nef 的字段没有公私之分，不支持 `public`、`private` 修饰符。跨文件的可见性统一由 `export` 控制，详见[多个文件](/reference/042_modules)。

另外，字段也不能直接引用自己所在的类型（例如 `struct Node { next:Node }` 会因为宽度无法确定而报错），需要连接多个值时请使用容器。

## object：混合存放

`struct` 和 `class` 不能混放在同一个容器里，`interface` 的名字也不能直接当类型用。如果你确实需要在同一个容器里存放不同类型的值，可以把它们装箱成 `object`：

```nf
struct Size {
    w:int
    h:int
}

class Note {
    body:string
}

let box:list<object> = []

let s:Size = Size { w: 3, h: 4 }
let n:Note = new Note(body: "便条")

box.add(s as object)
box.add(take n as object)

console.print(length(box))    // 2
```

这里的 `x as object` 就是**装箱**。因为值类型装箱需要一次堆分配，所以 Nef 不做自动装箱，必须由你显式写出来。同时装箱也是一次所有权转移：独占对象必须写 `take`（比如 `take n as object`），之后 `n` 就不能再用了；而值类型装进去的是拷贝，所以 `s` 依然可以正常访问。

想把值从 `object` 里取出来，唯一的方式是 `as` 拆箱。如果里面装的不是你请求的类型，运行时会抛出 10011 号错误（`type mismatch on unbox`），可以用 `catch` 捕获。Nef 没有“拆箱失败返回 `null`”的写法，这样错误不会悄悄传到后面，而是在拆箱这一行立刻暴露。

```nf
struct Size {
    w:int
    h:int
}

let s:Size = Size { w: 3, h: 4 }
let o:object = s as object

let back:Size = take o as Size
console.print(back.w * back.h)   // 12
```

这里 `take o as Size` 会按 `(take o) as Size` 解析：先移交 `o` 的所有权，再拆箱成 `Size`，执行后 `o` 就不能再用了。

## 类型检查：`is` 操作符

在拆箱之前，你可以先用 `x is T` 判断类型，它不会取出值，而是直接返回 `boolean`：

```nf
class Note {
    body:string
}

class Marker {
    tag:int
}

let box:list<object> = []
box.add(new Note(body: "甲") as object)
box.add(new Marker(tag: 7) as object)

for (i:int from 0 until length(box)) {
    if (box[i] is Note) {
        console.print((box[i] as Note).body)
    } else {
        console.print("不是便条")
    }
}
console.print(length(box))
```

```text
甲
不是便条
2
```

因为读取元素不会取走值，所以遍历完 `box` 长度仍然是 `2`。如果你在 `if (o is C)` 中检查的是一个变量名，编译器还会在这个分支内自动把 `o` 收窄成 `C`，分支里可以直接访问 `o.field`，不用再写 `as C`。

不过这种收窄不会延续到 `else` 或 `||` 右侧（`&&` 右侧会继承），而且对 `box[i] is Note` 这类非变量表达式也不生效，仍需写 `as`。

如果想把对象真正从容器里取出来持有，可以先 `let one:object = box.remove_at(i)`，然后再用 `one as Note` 拆箱。

> 注意：直接写 `let one:Note = box[i] as Note` 会编译报错，提示 `cannot transfer ownership of read-only borrow; extract it with remove_at, take, or take_at`，因为读取容器元素得到的是只读借用，不能移交给新持有者。`for (o:object in box)` 里写 `let one:Note = o as Note` 也是同样错误。不过只读成员不受影响，`(box[i] as Note).body` 和 `(o as Note).body` 都能正常通过检查。

最后注意，`is` 的右侧必须是具名类型（`class`、`struct` 或基础类型），不能写 `interface` 的名字。

## 练习

试着把 `Point` 改成 `class Point`，保留字段 `x`、`y`，并加一个 `method move(dx:int, dy:int)`。

然后把赋值改成 `let b:Point = take a`，同时保留打印 `a.x` 的语句，看看编译器会报什么（如果不写 `take`，`let b:Point = a` 本身就会报缺 `take`）。

接着再试一步：把几个对象装进 `list<object>`，用 `is` 区分哪些是 `Point`、哪些是 `Counter`，分别打印一项信息。

## 本节要点

`struct` 是值类型，赋值整份拷贝、逐字段判等，字段只能是值类型、`string` 或 `struct`。`class` 是引用类型，赋值会移交所有权、判等看对象身份，字段类型没有限制。方法参数仍然是只读借用，调用后原变量还能用。

想在同一容器里混放不同类型时，使用 `object`：装箱与拆箱都用 `as`，判断类型用 `is`。

下一节我们来看看如何让编译器帮你检查“必须实现哪些方法”：`interface` 与 `enum`。
