# 定义

`struct`、`class`、`interface`、`enum` 四种定义都写在文件顶层，不能嵌在 `struct` 与 `class` 的体内。

顶层还有第五种写法：`type Name = T`。它不定义新类型，只是给一个已有的类型另起一个名字，见[类型别名](#类型别名)一节。

## 对照

| | `struct` | `class` | `interface` | `enum` |
| --- | --- | --- | --- | --- |
| 类别 | 值类型 | 引用类型 | 编译期的约束 | 值类型 |
| 体内 | 只写字段 | 字段和方法 | 字段和方法声明 | 成员 |
| 构造值 | `Point { x: 1, y: 2 }` | `new C()`、`new C(n: 1)` | 不能直接构造 | `D.a` |
| 判等 | 逐字段比较 | 比较是不是同一个对象 | — | 比较整数 |
| 继承 | 只能 `base` 一个不带方法声明的接口 | 只能 `base` 一个接口 | 可以 `base` 另一个接口 | 无 |
| 能否有方法 | 不能 | 能 | 只有声明，没有体 | 不能 |
| 能否用作类型标注 | 能 | 能 | 不能 | 能 |

## struct

定义一个类型有哪些字段。

- 值类型：宽度固定、赋值整份拷贝、判等逐字段比较。存放形状的完整说明（名称中是 8 字节的句柄、字段数据在堆上）见[值与存放](/reference/038_memory)。
- `==` 逐字段比较，每个字段都相等才算相等。
- 字段只能放值类型、`string` 与另一个 `struct`。`class` 名、`object`、`list`、`dict`、`hashset` 写在字段位置上，编译期就拒绝：`struct 的字段只能放值类型、string 或另一个 struct，这里是 Note`。`struct` 的赋值是整份拷贝，而这些类型在内存里就是一个句柄：拷贝完成后两个名称指向同一个对象，这个类型就不再是值类型了。
- 嵌套一个 `struct` 字段可以，拷贝时逐层展开：外层复制一份，内嵌的字段也另建一份，修改外层影响不到内层。
- 允许一个字段都没有，空的 `struct` 占 0 字节。
- 字面量必须把字段列全，顺序可以打乱；漏一个或者名称对不上是编译错误。
- 不能写方法，因此无法实现带方法声明的接口。

## class

定义一个类型有哪些字段和方法。体内字段和方法都能写，一个方法都不写也合法。

- 引用类型：`let c2:C = take c1` 是移交，`c1` 此后失效。
- `==` 比较对象身份，不看字段内容。
- 方法名在一个 `class` 里唯一，不按参数类型或个数重载。
- 方法体内直接写字段名就能访问自己的字段，`this` 可写可不写，两种写法等价。
- 字段名、方法名和接口带入的名称必须互不相同：`x:int` 和 `method x()` 并存是编译错误。

## interface

- 接口体内字段和方法声明都能写。方法声明统一写 `method`（与 `class` 保持一致），只写签名不写函数体：`method add(v:float):float`。省略 `method` 是编译错误。
- `base` 后面只跟一个 `interface`。`interface` 自身可以再 `base` 另一个接口，字段与方法声明一并继承过来。
- 继承下来的字段自动拥有，实现者体内不再重写。
- 声明的每个方法都必须写出实现，漏一个是编译错误；参数名、参数类型、参数个数与返回类型这四项都要与声明完全一致。接口声明 `add(v:float):float`，实现写成 `add(value:float):float`，参数名与声明不一致，同样是编译错误。这样只看接口声明就能确定调用怎么写，不必查看实现。
- 接口名不能当类型写：变量、参数、返回值、容器元素的位置上只能出现 `struct`、`class` 和基础类型的名称。接口只在定义处起作用，运行期不需要判断对象属于哪个接口，因此每个堆上的对象不必额外携带类型标识。需要把一组实现同一接口的对象放在一起时，用 `list<object>` 存入，用 `is` 判断，用 `as` 取出。

## enum

`enum` 同时支持**纯整数枚举**与**带数据枚举（支持泛型）**：

```nf
enum D { a = 0, b, c }

enum TaskState {
    Pending
    Running(progress:int)
    Failed(code:int, message:string)
}

enum Option<T> {
    None
    Some(value:T)
}
```

- **纯整数枚举**：所有分支均无载荷时，保持原有整数语义（可写 `= 整数`、8 字节定宽、`as int`、可作 `dict` 键与 `hashset` 成员）。
- **带数据枚举**：至少一个分支带载荷字段或声明泛型类型参数；不允许写 `= 整数`，禁止使用保留字段名 `tag`，首版禁止直接按值自递归。
- 构造表达式：无载荷分支写 `TaskState.Pending` / `Option<int>.None`，带载荷分支写 `TaskState.Failed(code: 500, message: "timeout")`（支持按名/位置参数，独占类型遵循 `take` 规则）。
- 扩展 `switch`：`case Failed(code, msg):` 默认借用分支载荷；`case Some(take v):` 显式移出分支载荷资源。编译期强制检查穷尽性（列出缺失分支名）、重复分支、全覆盖后的冗余 `default` 及 `default` 后的死分支。
- 扁平 JSON 序列化：`json.from_value` 输出 `{"tag":"Pending"}` 或 `{"tag":"Failed","code":500,"message":"timeout"}`；`json.to_value<T>` 对未知 `tag`、缺必填字段、字段类型错、非对象根值与多余未声明字段一律抛 10115 拒绝。

## 类型别名

```nf
type Names = list<string>

let xs:Names = ["甲"]
xs.add("乙")
console.print(xs[1], length(xs))   // 乙 2
```

代码里写的是 `Names`，检查器处理类型标注时把它替换成右边的类型。

之后的判等、移交、装箱和形状表都按替换后的类型处理。所以 `let ys:list<string> = xs` 与一开始就写 `list<string>` 完全等价。

- 别名能写的位置与完整类型名相同：变量、参数、返回值的标注，参数的默认值，字段，容器尖括号里，`as` 与 `is` 的右边，`base` 后面，构造值（`Row2 { x: 1 }`、`new Box2()`），取枚举成员（`Choice.b`）。
- 别名不带类型参数：`Names<int>` 是编译错误，`Names` 本身已经是一个完整的类型。需要更换元素类型时，再写一条别名。
- 别名是一个类型名，不是值：`console.print(Names)` 报 `Names is a type name, not a value (list)`。
- 同一个名称在类型定义里只允许出现一次。与 `struct`、`class`、`interface`、`enum` 或另一条别名重名，报 `'P' is already defined`。
- 相互引用成环时在定义处就报错：`type A = A`、`type A = B` 配 `type B = A` 都返回 `类型别名 A 绕回了自己`，与有没有代码用到它无关。
- `interface` 本来就不能当类型使用（见 interface 一节），指向接口的别名在定义处就被拒绝。
- `export type` 声明的别名可以让别的文件引入使用。引入的名称即使在别名右侧只用上一次，也算使用过，不会报“import 了却没用到”。
- 别名可以指向另一个别名，一路替换到底：`type K = string` 配 `type Names = list<K>` 就是 `list<string>`。

## 字段与初值

| 事项 | 规则 |
| --- | --- |
| 可见性 | 字段没有内外之分，定义了就能读能改，不设 `public` 与 `private`。跨文件的可见性靠 `export` 决定 |
| 自引用 | 字段不能引用自己所在的类型：`struct Node { next:Node }` 是编译错误，这样的定义无法确定宽度 |
| 构造函数 | 没有。`new C()` 之后所有字段一律取该类型的默认值（`0`、`0.0`、`false`、`null`）。`new C(r: 2.0)` 这种按名称给出初值的写法支持部分字段按名初始化，未填写字段取默认值：**传入独占引用类型时须写 `take` 移交所有权**，原来的名称随之失效；传入文本是共用同一块内存，传入值类型是整份拷贝，原来的名称照常可以使用 |
| 初值写法 | 在括号里按名称给出：`new Circle(r: 2.0, name: "大圆")` 或只写部分字段 `new Circle(r: 2.0)` |
| 构造值写法 | `new` 只用在 `class` 上，`struct` 用字面量 |
| 判空 | 字段读出的默认值是 `null` 时，使用之前要先判断 |

```nf
class Circle {
    r:float
    name:string

    method area():float { return 3.14159 * r * r }
}

let a:Circle = new Circle()                       // r 是 0.0，name 是 null
let b:Circle = new Circle(r: 2.0, name: "大圆")

console.print(b.name, b.area())                   // 大圆 12.56636
```

## 带类型参数的定义

`class`、`struct`、函数与 `class` 里的方法都能带类型参数：写法是名称后面一对尖括号，多个参数用逗号分开。名称随便起，`Item`、`Element`、`T` 都可以。

```nf
class Basket<Item> {
    v:Item
    count:int

    method get_value():Item { return v }
}

struct Pair<First, Second> {
    left:First
    right:Second
}

method twice<Element>(v:Element):Element { return v }

let numbers:Basket<int> = new Basket<int>(v: 3, count: 1)
let words:Basket<string> = new Basket<string>(v: "甲", count: 1)
console.print(numbers, words, numbers.get_value(), words.get_value())    // Basket<int> { v: 3, count: 1 } Basket<string> { v: "甲", count: 1 } 3 甲

let p:Pair<int, string> = Pair<int, string>{left: 1, right: "乙"}
console.print(p.left, p.right, twice(21), twice<string>("丙"))    // 1 乙 21 丙
```

程序用到哪一种类型，编译器就为那一种生成一份代码：`Basket<int>` 与 `Basket<string>` 是两份互不相干的实现，字段、打印与释放各走各的。类型参数在运行期不存在，也不参与任何判断，所以这样的定义不会让程序多一次运行期的查找。

| 事项 | 规则 |
| --- | --- |
| 类型标注 | 写全名称：`let x:Basket<int> = ...`。`Basket` 自己不是一种类型，写在类型的位置上报 `'Basket' expects 1 type argument(s), got 0` |
| 造值 | `class` 写 `new Basket<int>(v: 3, count: 1)`，`struct` 写 `Pair<int, string>{left: 1, right: "乙"}`；字段仍然必须列全 |
| 调用 | 尖括号可以省：`twice(21)` 由实参推出 `Element` 是 `int`。未出现在参数类型中的类型参数才必须显式写出 |
| 判等与转换 | `Basket<int>` 与 `Basket<string>` 是两个类型，之间不自动转换；`is` 与 `as` 认的也是写全的名称 |
| 能填什么 | 判据与容器相同：`Json` 可以填；`Socket`、`Listener`、`Process` 与函数值填不进去，报的句子与容器同一份，例如 `Socket 进不了 Basket：它是操作系统给的句柄，只待在名字、实参与返回值里`。声明处不检查类型参数支持的操作，实例化后执行不受支持的操作时才报错 |

```nf-bad
class Box<Content> {
    v:Content
}

let b:Box = new Box(v: 3)    // 报：Box requires 1 type argument(s), got 0
```

```nf-bad
method noneOf<Element>(k:int):int { return k }

console.print(noneOf(1))    // 报：cannot infer type parameter 'Element' for 'noneOf'
```

```nf-bad
interface Display {
    method show<Item>(v:Item):Item    // 报：interface method declaration cannot have type parameters
}
```

### 单接口泛型约束（`<T:Interface>`）

类型参数后可跟 `:接口名` 声明单个接口约束（如 `<T:Printable>`）。

凡实现该接口（或其子接口）的 `class`/`struct` 均可作为类型实参。当全部类型参数都带有接口约束时，编译器会在声明处提前检查受约束接口的字段与方法访问，编辑器也能在泛型体内补全接口成员。

```nf
interface Printable {
    label:string
    method format():string
}

class Note base Printable {
    method format():string {
        return this.label
    }
}

method render<T:Printable>(item:T):string {
    return item.format()
}

let n:Note = new Note(label: "ok")
console.print(render(n))
```

```nf-bad
interface Printable {
    method format():string
}

class Plain {
    id:int
}

method render<T:Printable>(item:T):string {
    return item.format()
}

let p:Plain = new Plain(id: 1)
console.print(render(p))    // 报：type Plain does not implement interface 'Printable' required by type parameter 'T'
```

## 未提供的写法

定义不能嵌在定义里，四种定义与 `type` 别名都写在文件顶层。接口里的方法声明不带函数体，也不带默认值。

字段与方法都属于 `class` 的实例，没有 `static` 一类的类级成员。枚举成员只写名称与一个可选的整数（或带数据枚举的载荷字段列表），枚举不能定义方法。字段就是字段，没有 `get` 与 `set` 这类属性访问器，读写都直接写字段名。

泛型这一族有四处边界：

- `interface` 里的方法声明不带类型参数，`type` 别名不带尖括号。
- `new` 后面只写一个名称，`new 包.类型(...)` 不支持。包里的实例要拿值，得走包导出的函数。
- 类型参数仅支持单个接口约束 `<T:Interface>`，不提供多接口组合约束、`where` 子句或关联类型。
- 无约束泛型模板在声明处只查参数名是否合法、是否重名，字段类型与方法体等实例生成时才查；带单接口约束的泛型体会在声明处按接口契约提前检查成员访问。
