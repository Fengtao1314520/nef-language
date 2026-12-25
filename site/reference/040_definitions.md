# 定义

`struct`、`class`、`interface` 和 `enum` 四种类型定义均须写在文件顶层，不能嵌套在 `struct` 或 `class` 体内。此外，顶层还支持使用 `type Name = T` 为已有类型定义别名，详见[类型别名](#类型别名)。

## 对比一览

| | `struct` | `class` | `interface` | `enum` |
| --- | --- | --- | --- | --- |
| 类别 | 值类型 | 引用类型 | 编译期约束 | 值类型 |
| 定义体 | 仅字段 | 字段与方法 | 字段与方法声明 | 成员或变体 |
| 构造方式 | `Point { x: 1, y: 2 }` | `new C()`、`new C(n: 1)` | 不可直接构造 | `D.a` |
| 判等 | 逐字段比较 | 比较对象身份 | — | 比较整数值（纯整数枚举） |
| 继承 | 仅可 `base` 一个无方法声明的接口 | 仅可 `base` 一个接口 | 可 `base` 另一个接口 | 无 |
| 方法 | 不支持 | 支持 | 仅声明，无实现体 | 不支持 |
| 类型位置 | 可用 | 可用 | 不可用 | 可用 |

## struct

`struct` 用于定义由一组字段组成的值类型：

- 赋值时执行整份拷贝，`==` 执行逐字段比较。关于句柄与堆上数据块的存储细节见[值与存放](/reference/038_memory)。
- 字段类型仅限值类型、`string` 以及其他 `struct`。若声明 `class`、`object`、`list`、`dict` 或 `hashset` 字段，编译器会直接报错：`struct 的字段只能放值类型、string 或另一个 struct，这里是 Note`，以免破坏值语义。
- 支持嵌套 `struct` 字段，拷贝时会逐层深拷贝，修改副本不会影响原值。
- 允许定义空 `struct`（占 0 字节）。
- `struct` 字面量必须列全所有字段（顺序可任意）；缺少字段或字段名不匹配会触发编译错误。
- 不支持定义方法，因此无法实现包含方法声明的接口。

## class

`class` 用于定义包含字段与方法的引用类型（允许不含任何方法）：

- 赋值时转移所有权，须显式写 `take`（例如 `let c2:C = take c1`），之后 `c1` 失效。
- `==` 比较对象身份，不比较字段内容。
- 方法不支持重载，同一 `class` 内方法名必须唯一。
- 方法体内可直接通过字段名访问成员，与使用 `this.字段名` 等价。
- 字段名、方法名及从接口继承的成员名共用同一命名空间，不得重名（例如 `x:int` 与 `method x()` 并存会触发编译错误）。

## interface

`interface` 用于在编译期约束字段与方法签名：

- 接口体内的字段与方法声明均须完整写出；方法声明与 `class` 保持一致，必须使用 `method` 关键字（例如 `method add(v:float):float`），且不包含函数体。省略 `method` 会触发编译错误。
- `base` 后仅允许跟一个 `interface`；接口本身也可通过 `base` 继承另一个接口的字段与方法声明。
- 实现类或结构体自动拥有接口中声明的字段，无需在体内重复声明。
- 接口声明的所有方法都必须实现，且参数名、参数类型、参数个数及返回类型四项须完全一致。即使仅参数名不同（例如声明 `add(v:float):float` 而实现 `add(value:float):float`），也会触发编译错误。
- `interface` 名称不可用作变量、参数、返回值或容器元素的类型标注。由于接口仅在编译期生效，堆对象无需携带额外的接口类型标记。如需混存同一接口的不同实现，请使用 `list<object>` 并在读取时配合 `is` 与 `as`。

## enum

`enum` 支持**纯整数枚举**与**带数据枚举（支持泛型）**两种形式：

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

- **纯整数枚举**：所有分支均无载荷时，保留整数枚举语义（支持 `= 整数`、8 字节定宽、单向 `as int`，可用作 `dict` 键与 `hashset` 成员）。
- **带数据枚举**：至少一个分支带有载荷字段或声明了泛型类型参数。禁止写 `= 整数` 与保留字段名 `tag`，首版也不支持直接按值自递归。
- **构造表达式**：无载荷变体写作 `TaskState.Pending` 或 `Option<int>.None`；带载荷变体写作 `TaskState.Failed(code: 500, message: "timeout")`，支持位置参数与命名参数，独占类型载荷遵循 `take` 规则。
- **扩展 `switch`**：`case Failed(code, msg):` 默认借用载荷；`case Some(take v):` 显式移出载荷资源。编译器会强制检查穷尽性（列出缺失变体名）、重复分支、全覆盖后的冗余 `default` 及 `default` 后的死分支。
- **扁平 JSON 序列化**：`json.from_value` 输出 `{"tag":"Pending"}` 或 `{"tag":"Failed","code":500,"message":"timeout"}`；`json.to_value<T>` 遇到未知 `tag`、缺少必填字段、字段类型错误、非对象根值或多余未声明字段时，一律抛出 10115 号错误。

## 类型别名

```nf
type Names = list<string>

let xs:Names = ["甲"]
xs.add("乙")
console.print(xs[1], length(xs))   // 乙 2
```

类型别名仅在类型检查阶段展开为右侧类型，不创建新类型，因此 `let ys:list<string> = xs` 与直接使用 `list<string>` 完全等价。

- **适用位置**：可用于变量、参数、返回值、默认值、字段、容器类型参数、`as`/`is` 右侧、`base` 后方、值构造（`Row2 { x: 1 }`、`new Box2()`）以及枚举成员访问（`Choice.b`）。
- **参数与值限制**：别名不接受泛型参数（`Names<int>` 为编译错误），也不能作为值使用（`console.print(Names)` 报 `Names is a type name, not a value (list)`）。
- **唯一性与循环检测**：别名不得与已有类型或另一条别名重名（否则报 `'P' is already defined`）。直接或间接的循环定义（如 `type A = A`，或 `type A = B` 配 `type B = A`）会在定义处报 `类型别名 A 绕回了自己`。
- **接口与导出**：不能创建指向 `interface` 的别名。通过 `export type` 导出的别名可供其他文件引入；仅在别名右侧引用过的导入符号也视为已使用。别名支持链式展开（如 `type K = string` 配 `type Names = list<K>` 等价于 `list<string>`）。

## 字段与初值

| 项目 | 规则 |
| --- | --- |
| 可见性 | 不设 `public` / `private` 修饰符，字段在同一可见范围内可直接读写；跨文件可见性由 `export` 控制 |
| 自引用 | 字段不得直接引用自身所在类型（如 `struct Node { next:Node }`），否则无法确定内存宽度 |
| 构造函数 | 无构造函数。`new C()` 将所有字段初始化为默认值（`0`、`0.0`、`false`、`null`）；`new C(r: 2.0)` 支持按字段名部分初始化，未指定字段取默认值。**传入独占引用类型时须写 `take` 移交所有权**，`string` 共用内存，值类型整份拷贝 |
| 构造写法 | `class` 使用 `new Circle(r: 2.0, name: "大圆")`，`struct` 使用字面量 |
| 空值检查 | 字段默认值为 `null` 时，访问其成员前应先判空 |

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

`class`、`struct`、函数及 `class` 方法均支持泛型类型参数，写法是在标识符后以尖括号列出参数名（多个参数用逗号分隔）：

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

泛型采用单态化编译：程序实际使用到哪些类型实参，编译器就为之生成对应的独立实现（如 `Basket<int>` 与 `Basket<string>`），字段布局、打印与释放互不干扰。类型参数在运行期不存在，不会带来额外的动态派发开销。

| 项目 | 规则 |
| --- | --- |
| 类型标注 | 必须写明类型实参，例如 `let x:Basket<int> = ...`；单独使用 `Basket` 会报 `'Basket' expects 1 type argument(s), got 0` |
| 构造实例 | `class` 写 `new Basket<int>(v: 3, count: 1)`，`struct` 写 `Pair<int, string>{left: 1, right: "乙"}`（字段仍须列全） |
| 类型推导 | 调用泛型函数时若可从实参推出类型参数，尖括号可省略（如 `twice(21)`）；未出现在参数类型中的类型参数须显式指定 |
| 类型隔离 | `Basket<int>` 与 `Basket<string>` 是相互独立的类型，不支持隐式转换；`is` 与 `as` 也只识别完整实例化名称 |
| 类型实参限制 | 与容器规则一致：允许 `Json`，禁止 `Socket`、`Listener`、`Process` 及函数值（例如报 `Socket 进不了 Basket：它是操作系统给的句柄，只待在名字、实参与返回值里`）。无约束泛型在声明处不检查类型参数支持的操作，实例化后才校验 |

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

类型参数后可紧跟 `:接口名` 声明单个接口约束（例如 `<T:Printable>`）。凡实现该接口或其子接口的 `class` 与 `struct` 均可作为类型实参。当所有类型参数都带有接口约束时，编译器会在声明处提前检查受约束接口的字段与方法访问，编辑器也可据此提供补全。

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

语言不支持嵌套类型定义（四种定义与 `type` 别名均须置于顶层），接口方法声明不带函数体或参数默认值，也没有 `static` 类成员、枚举方法或 `get`/`set` 属性访问器。

泛型方面存在四条边界：`interface` 方法声明与 `type` 别名不支持类型参数；`new` 后只接受单个类型名，不支持 `new 包.类型(...)`（包内实例需通过导出的函数创建）；仅支持单接口约束 `<T:Interface>`，不支持多接口组合、`where` 子句或关联类型；无约束泛型模板在声明处仅检查参数名合法性与唯一性，具体字段与方法体在实例化时检查，而带单接口约束的泛型体会在声明处按接口契约提前校验成员访问。
