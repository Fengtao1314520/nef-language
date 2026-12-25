# 接口与枚举

写第 8 课的 `class` 时，你可能已经注意到了字段和方法都要逐个声明。这一课我们来看两件相关的事：如何用 `interface` 约束一个类型**必须**提供哪些方法，以及如何用 `enum` 给一组固定的整数起名字。

它们的共同目标是减少读代码时的猜测：方法有没有漏写，由编译器帮你核对；散落在各处的错误码 `100`、`101`，也可以换成一看就懂的枚举成员。

## interface

`interface` 用来在编译期约束实现类型的方法签名与字段。只要一个类型通过 `base` 关联了某个接口，一旦漏写任一成员或签名对不上，编译器就会直接报错。

```nf
interface Shape {
    method area():float
    method name():string
}

class Circle base Shape {
    r:float

    method area():float { return 3.14159 * r * r }
    method name():string { return "圆" }
}

let c:Circle = new Circle(r: 2.0)
console.print(c.name(), c.area())
```

```text
圆 12.56636
```

接口的前两行只有方法签名、没有实现体。`Circle base Shape` 把 `Circle` 绑定到了 `Shape` 上，因此它必须把这两个方法都实现出来。注意接口里的方法声明和 `class` 一致，都要以 `method` 开头（字段直接写 `x:int` 就行），漏写 `method` 会报错。

`base` 后面只能跟一个 `interface`，因为 Nef 不支持类继承类或结构体继承结构体。不过 `interface` 自己可以 `base` 另一个 `interface`，把父接口的字段和方法声明一并带过来。

实现接口时，每个方法的参数名、参数类型、参数个数和返回类型都要与声明完全一致。哪怕只是改了参数名（比如声明是 `add(v:float):float`，实现写成了 `add(count:float):float`），编译器也会拒绝，提示 `method 'C.add' parameter 1 must be named 'v'`。这样读接口就能确定调用形式，不用再点进实现里确认。

## 接口中的字段

你也可以在接口里声明字段，实现类型会自动拥有这些字段，不用在体内重复写：

```nf
interface AB {
    a:int
    b:float
}

class C base AB {
    method show():int { return a + 1 }
}

let one:C = new C(a: 1, b: 2.5)
console.print(one.show())     // 2
```

这里 `a` 和 `b` 是从接口继承下来的，`C` 的体内没有重写，但构造 `new C(a: 1, b: 2.5)` 时依然要给它们传初值。另外，`struct` 只能 `base` 不包含方法的接口，因为 `struct` 本身不能声明方法。

## 接口名称不能当类型用

写到这里你可能会想：既然多个类型实现了同一个接口，能不能写一个 `list<Shape>` 把它们放在一起？在 Nef 里不行，编译器会报 `interface 'Shape' cannot be used as a concrete value or variable type`：

```nf-bad
interface Shape {
    method area():float
}

method total(s:Shape):float {    // 报：interface 'Shape' cannot be used as a concrete value or variable type
    return s.area()
}
```

变量、参数、返回值和容器元素的位置上，只能填 `struct`、`class` 和基础类型。因为 `interface` 只在编译期核对定义是否完整，运行时对象不会额外携带“它实现了哪些接口”的类型信息。好处是每个堆对象更轻量，代价就是不能直接声明 `list<Shape>`。如果你确实想把不同实现放进同一个容器，可以改用 `object`：装箱存入，用 `is` 判断，再用 `as` 取出，具体写法见[自定义类型](/learn/029_types)。

## enum

`enum` 用来给一组整数命名：

```nf
enum Door { open, closed, broken }

console.print(Door.open == Door.closed)   // false
```

成员值只能是整数。如果省略具体数值，就默认从 `0` 开始，每个成员等于上一个加一，因此上面的三个成员分别是 `0`、`1`、`2`。

枚举在底层占 8 字节（和 `int` 宽度相同），但它只支持访问成员、判等、`switch` 标签以及作为 `dict` 的键，不能参与算术运算（比如 `Door.open + 1` 会报错）。从枚举转整数只能显式单向转换：用 `as int` 取出数值，反过来 `int as Door` 则不被允许。

```nf
enum Err { bad_path = 100, empty = 101 }

let first:int = Err.bad_path as int

console.print(first, Err.empty as int)   // 100 101
```

最典型的用法就是错误码：`throw (Err.bad_path as int, "路径不能是空的")`。因为 `throw` 的第一个参数要求 `int`，所以需要显式写 `as int`。

访问成员时必须带上类型名（比如 `Door.open`），成员名不会污染外层作用域，因此不同的 `enum` 可以有同名成员。

> 注意：同一个 `enum` 里不允许两个成员取相同的整数值。像 `enum D { a = 5, b = 5 }` 会编译报错，因为这会让 `switch` 分支和 `D.a == D.b` 产生歧义。

## 枚举与 switch

我们在[第 6 课：判断与循环](/learn/027_flow)里已经看过枚举搭配 `switch` 的完整匹配规则：所有成员必须列全，漏掉又没写 `default` 就会编译报错。以后给 `enum` 新增成员时，编译器会帮我们把所有漏处理的 `switch` 全部找出来，不用在项目里挨个搜。

## 练习

试着给 `Shape` 增加一个方法 `perim():float`，然后先故意不让 `Circle` 实现它，看看编译器会报什么。接着补上 `method perim():float { return 6.28318 * r }`，确认报错消失。

再做个小实验：先让第 6 课 `Door` 的 `switch` 通过检查，然后给 `Door` 加第四个成员，其他代码不动，直接运行 `nf check`。动手前先猜一下会报几处错。

## 本节要点

`interface` 帮我们在编译期核对方法签名和参数名是否齐全一致，但它本身不能当作值或变量的类型。`enum` 用来给整数起名字，不能参与算术，需要整数值时显式写 `as int`。

下一节我们来处理运行期失败：`throw` 抛出、`try` / `catch` 捕获，以及为什么语言内置错误也能用同样的方式处理。
