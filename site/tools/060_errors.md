---
title: 错误信息索引
---

# 错误信息索引

Nef 程序中的错误分为两类：编译期错误和运行期错误。前者发生时程序根本不会启动，后者则可以通过 `try` / `catch` 捕获。

本页按编译器输出原文整理。当你遇到一条报错时，只需截取其中辨识度最高的几个词在本页搜索即可；“编译期错误速查”中的每一行，都能在后面的主题小节里找到对应的错误示例。

## 报错消息的构成

每条报错占一行，格式固定：

```text
hello.nf:7:10: error: bag is an 'export shared' name and can only be used in place, not passed as an argument
```

各部分依次为文件名、行号、列号和错误说明。

报错发生的阶段决定了输出多少条错误：词法或语法阶段只报告最先出现的一条，你需要修正它后再继续检查后续代码；静态检查阶段则会一次性列出所有错误，每行一条，并在末尾追加一行 `found N error(s)`。两条输出流的分工与顺序参见[命令行工具](/tools/059_cli)。

## 编译期错误速查

下表中的标识符（例如 `x`、`one`、`Shape`、`Bag.add`）在实际报错中会替换为你代码里的真实名称。

| 编译器原文 | 常见原因 | 修正方式 |
| --- | --- | --- |
| `declaration of x requires an explicit type annotation` | 省了类型标注 | 写成 `let x:int = 1` |
| `expected float, got int; types do not convert automatically` | 跨类型赋值 | 显式转换：`1 as float` |
| `expected object, got Note; types do not convert automatically` | 忘了装箱 | `box.add(n as object)` |
| `null cannot be boxed: boxing stores a value, and a null handle has none` | 写 `null as object` | 需要空的盒子时直接声明：`let p:object = null` |
| `cannot box list<int>: a box holds class, struct, or value types; store each value separately` | 整个容器、`Json` 或 `bytes` 装箱（只有开头的类型名随写法变化） | 一个一个装进去；要放一段文本或一棵 JSON 树，先包进一个 `class` |
| `a box cannot contain list<int>: it cannot be boxed or unboxed` | 从盒子里往回拆容器、`Json` 或 `bytes`（`as dict<string, int>`、`as Json`、`as bytes` 也报这一句） | 盒子里只能拆 `class`、`struct` 与值类型 |
| `the right operand of is must be a type that can be stored in a box` | 写 `x is list<int>`、`j is Json`、`b is bytes` 来询问 | 容器、`Json` 与 `bytes` 不会进入盒子，无法这样询问；只能询问 `class` 与 `struct` |
| `operands of % must have the same type: float and int` | 混合类型运算 | 两侧写成同一类型 |
| `length cannot count int: only list, dict, hashset, string, and bytes have a length` | 对别的类型使用 `length` | 只用于 `list`、`dict`、`hashset`、`string`、`bytes` 这五种类型；其他类型的长度需要自行统计 |
| `byte can only hold 0-255, got 300` | 字面量超出 `byte` 的取值范围，`let b:byte = 300` 与 `300 as byte` 都会报这一句 | 改用 `int`，或把值改到 0 到 255 之内 |
| `invalid identifier suffix on numeric literal 1e` | 写了科学计数法 | 写全：`1_000_000_000` |
| `leading zero in integer literal 0644 is not allowed (octal literals are not supported)` | 写了八进制字面量 | 写十进制，或用 `0x` |
| `shift count must be between 0 and 63, got 70` | 移位量写成了越界的常量 | `int` 用 0 到 63，`byte` 用 0 到 7；算出来的移位量无法在编译期判断，运行期抛出错误号 10021 |
| `shift count must be a byte or an integer from 0 to 255, got int` | 移位量用了 `int` 的名字 | 换成 `byte` 的名字，或者直接写常量 |
| `text.to_int_in_base radix must be written as a number literal, not a computed expression` | 进制参数给了变量或算式 | 直接写 `2`、`8`、`10`、`16` 中的一个数（`number.to_string_in_base` 规则相同） |
| `number.to_string_in_base radix must be 2, 8, 10, or 16, got 12` | 进制写了这四个之外的数 | 换成 2、8、10、16，可用的进制只有这四个 |
| `cannot assign to index of immutable string` | 想原地改字符 | 拼接出新文本 |
| `cannot mutate nested reference through borrowed container element; extract it first` | 连续下标往下写或自增：`xs[0][0] = 7`、`a[0].v = 7`、`xs[0][0]++` | 先用 `remove_at` 把中间那一条取出，改完再放回去 |
| `'x' is already declared in this scope` | 同层重名 | 换个名字 |
| `'x' shadows an outer declaration` | 块内遮蔽外层名称 | 改用一个含义明确的新名字 |
| `duplicate member 'x' (previously declared at line 2)` | 字段与方法重名 | 二者改一个 |
| `undefined name 's'` | 用了循环变量的作用域之外 | 在循环内使用，或另存一份 |
| `imported 'h' is unused` | 引入了没用上的名字 | 删除这条引入 |
| `'./util.nf' does not export 'hidden'` | 对方没写 `export` | 请对方 `export`，或本文件自己实现 |
| `'./libs/greet/greet.nf' belongs to a package; use 'import <alias> from "..."' instead of named imports` | 用花括号去引 `libs/` 里的包 | 改走整块引入：`import greet from "libs/greet"`，再写 `greet.Pair` |
| `package file cannot import '../../util.nf' from outside its own package` | 包里的文件引入了工程里的文件 | 把这个文件移进包里；要用的数据由工程一侧作为参数传入 |
| `package entry file cannot export type 'Pair' from another package` | 门面把依赖里的类型写进了参数、返回值、字段或别名 | 换成这个包自己定义的类型 |
| `package 'greet' member 'priv' is not exported` | `greet.priv` 取的是包里没写 `export` 的那个 `const` | 请包作者补上 `export`；包没导出的数在包外面用不了 |
| `greet member counter is 'export shared': it is shared only inside the package and cannot be read outside` | `greet.counter` 取的是一个 `export shared` 的名字 | 读不到，也写不进去：`shared` 是同一个包里几个文件共用的一个变量。要给外面用，由包里写一个函数把内容取出来 |
| `LIMIT is a package-exported number and cannot be called` | 把包导出的 `const` 当函数调用：`greet.LIMIT()` | 去掉括号，它就是一个数：`console.print(greet.LIMIT)` |
| `cannot assign to const 'greet.LIMIT'` | 往包导出的数里写：`greet.LIMIT = 3` | 只能读。要一份外面能改的值，得由包里导出一个函数来改它自己的 `let` |
| `cannot increment or decrement const 'greet.LIMIT'` | `greet.LIMIT++`、`greet.LIMIT--` | 同上：这一句改的仍然是一个 `const` |
| `relative import "./util.nf" requires braces (use 'import { name } from ...')` | 不带花括号去引入本地文件 | 工程里的文件用花括号列出名字 |
| `named import path 'libs/greet' must start with './' or '../'; use 'import <alias> from "..."' to import a package` | 花括号后面写了不带前缀的裸路径 | 引入本地文件时补上 `./`；引入包时改用整块引入的写法 |
| `a has already been handed out, this name cannot be written again` | 引用类型的值已移交又用原名（`class`、容器、句柄） | 这类没有现成拷贝：重新读取，或在移交前把要留的内容抄进别的字段或变量 |
| `s is a read-only borrow from iteration and cannot be passed as an argument` | 把遍历产生的那一个元素交给五种系统句柄的参数，或 `thread.start` 的第二个入参 | 遍历给的名字只在这一轮里借用一次；要移交就 `items.remove_at(位置)` 取出再交，或者自己写一个函数去处理这一轮 |
| `o handed out by iteration is a read-only borrow; its contents cannot be handed out` | 把遍历产生的那个对象里的可变字段读出来带走（`cs2.add(o.item)`、`return o.item`） | 逐层读取可以（`o.item.n`）；要带走那个值，由字段所属的那个类型自己的方法摘，或者在调用处把整个对象移交 |
| `o handed out by iteration is a read-only borrow and cannot be handed out` | `return o`、`let x:Bag = o` | 遍历给的名字只借这一轮那一个元素；要留就 `cs.remove_at(位置)` 取出 |
| `'this' is a read-only borrow of the method receiver and cannot be handed out` | `return this` | 在方法里 `new` 一个新对象返回 |
| `'this' is a read-only borrow of the method receiver and cannot be passed as an argument` | 把 `this` 当实参传出 | 移交需要的字段即可 |
| `bag is an 'export shared' name and can only be used in place, not passed as an argument` | 移交了共享名称 | 就地读写，或写一个函数去操作它 |
| `parameter s is a read-only borrow and cannot be handed out` | 把参数 `return` 给调用方，或者把它赋给另一个名称 | 实参一律是只读借用，该参数位置不转移所有权；要留一份就立即造一个新的，或者由调用方自己把它写进一个位置 |
| `parameter s is a read-only borrow and cannot be passed to a parameter that takes ownership` | 把借来的值交进一个会接手的位置：五种系统句柄的参数、`thread.start` 的第二个入参、标准库那个收值的成员 | 被调方只读一遍的话不用改写法；真要转移所有权，由原来那个持有者在调用处写 |
| `parameter s is a read-only borrow; its contents cannot be handed out` | 把借来的对象里那个可变字段读出来带走（`return s.item`） | 逐层读取可以（`s.item.n`）；要带走那个值，由字段所属的那个类型自己的方法写 `return item`，或者在调用处把整个对象移交 |
| `cannot transfer ownership of read-only borrow; extract it with remove_at, take, or take_at` | 把 `let one:Bag = xs[0]`、`return d[键]` 这一类写出来：读容器的一个位置读到的是借来的那个值 | 从容器里取出（`xs.remove_at(0)`、`d.take(键)`、`doc.take("a")`）；元素是文本时直接赋给一个名字就行，那块内存是共用的 |
| `cannot pass read-only borrow to another thread; extract ownership with remove_at, take, or take_at` | 把 `xs[0]`、`d[键]` 这一类读出来的值当 `thread.start` 的第二个入参移交 | 先取出（`xs.remove_at(0)`、`d.take(键)`）再交，或者由持有它的那一个名字直接移交 |
| `cannot store read-only borrow into container; extract ownership with remove_at, take, or take_at` | `dst.add(xs[0])`、`d[ks[0]] = 7`、`new C(f: xs[0])` 这一类把一个从容器里读出来的可变值交进另一个位置 | 从原来的容器里取出再放（`dst.add(xs.remove_at(0))`）；元素是文本时照旧直接放 |
| `cannot pass a read-only borrow to a parameter that takes ownership; extract it with remove_at, d.take, or j.take` | 把 `xs[0]` 交给五种系统句柄的参数、`thread.start` 的第二个入参，或标准库那个收值的成员 | 转移所有权的是那一个位置，就先用取出的写法（`xs.remove_at(0)`）把它取到手 |
| `missing return in 'g' (expected int)` | 存在未返回值的路径 | 补齐分支，或加结尾 `return` |
| `a bare null cannot be passed as an argument: null has no type and the parameter has no declared type. test for null with x == null; to print a null handle, give it a type first (let none: Bag = null)` | `console.print(null)` | 先声明一个带类型的空句柄再传 |
| `null can only be compared with a reference type, got int` | 拿 `null` 比数值 | 与引用类型比较 |
| `P's field y was not given a value: a literal must list all fields` | `struct` 字面量漏字段 | 把字段写全 |
| `struct field must be a value type, string, or struct, got Note` | `struct` 存了引用类型 | 这段数据改用 `class` |
| `circular field dependency in struct 'A'` | 两个 `struct` 的字段互相指：`A` 里有 `B`，`B` 里又有 `A` | 拆开其中一处；`class` 的字段互相指是合法的，字段里存的是句柄 |
| `type 'Circle' does not implement interface 'Shape': missing method 'area'` | 接口方法没实现 | 补上实现 |
| `method 'Bag.add' parameter 1 must be named 'v'` | 实现里改了参数名 | 参数名照声明写 |
| `interface method declaration must begin with 'method'` | 接口方法声明漏了 `method` | 在签名前面加上 `method` |
| `struct 'P' cannot implement interface 'Shape' because structs cannot have methods` | `struct` 继承带方法的接口 | 换成 `class` |
| `enum member 'b' has the same value as 'a' (5)` | 两个成员同一个数 | 改成不同的数值 |
| `non-exhaustive switch on enum 'D'; add missing cases or 'default'` | 枚举没列全 | 补分支，或写 `default` |
| `interface 'Shape' cannot be used as a concrete value or variable type` | 用接口名声明变量或参数 | 用 `class` 或 `struct`，要混装就用 `object` |
| `cannot convert int to D with as` | 想把整数转成枚举 | 反过来：成员 `as int` 取出数值 |
| `type float cannot be used as dict key: float keys are not allowed because NaN != NaN` | 浮点当键 | 改用 `int`、`string` 等 |
| `throw codes must be between 0 and 9999, 20000 is in the language-reserved range (10000 and above)` | 使用了属于语言的错误码区段 | 自己的码写在 `0` 到 `9999` |
| `throw is a statement and cannot appear in an expression position` | 把 `throw` 当表达式 | 写成独立的一条语句 |
| `expected "]", found newline` | 括号或引号没闭合 | 补上对应的闭合符号 |

## 类型与标注

```nf-bad
let f:float = 1    // 报：expected float, got int; types do not convert automatically
```

```nf-bad
let x = 1    // 报：declaration of x requires an explicit type annotation
```

```nf-bad
console.print(7.5 % 2)    // 报：operands of % must have the same type: float and int
```

```nf-bad
console.print(length(5))    // 报：length cannot count int: only list, dict, hashset, string, and bytes have a length
```

```nf-bad
let b:byte = 300    // 报：byte can only hold 0-255, got 300
```

```nf-bad
let x:int = 123abc    // 报：invalid identifier suffix on numeric literal 123a
```

```nf-bad
let n:int = 0644    // 报：leading zero in integer literal 0644 is not allowed (octal literals are not supported)
```

```nf-bad
console.print(null as object)    // 报：null cannot be boxed: boxing stores a value, and a null handle has none
```

如果需要空的盒子，不必进行装箱：直接声明 `let p:object = null` 即可，因为 `object` 本身允许空值。

需要注意，盒子只能存储 `class`、`struct` 和值类型，整个容器与 `Json` 无法装箱，也无法拆箱。这两类问题都在静态检查阶段直接拦截，不会拖到运行期才抛出 `10011`。

```nf-bad
let j:Json = json.parse("1")
let o:object = j as object    // 报：cannot box Json: a box holds class, struct, or value types; store each value separately
console.print(o)
```

```nf-bad
let o:object = 5 as object
let xs:list<int> = o as list<int>    // 报：a box cannot contain list<int>: it cannot be boxed or unboxed
console.print(xs)
```

```nf-bad
let j:Json = json.parse("1")
console.print(j is Json)    // 报：the right operand of is must be a type that can be stored in a box
```

类型转换 `as` 的方向同样受到检查：`enum` 只能向 `int` 转换以取出底层数值，不能把整数反向转成枚举。例如 `100 as Err` 会报 `cannot convert int to Err with as`。

## 名字与作用域

```nf-bad
let x:int = 1
let x:int = 2    // 报：'x' is already declared in this scope
```

如果外层作用域已经声明了 `x`，在内部代码块中再次声明 `x` 同样会被拒绝，报错为 `'x' shadows an outer declaration`。在同一个 `class` 中，字段和方法共用同一命名空间：

```nf-bad
class C {
    x:int

    method x(v:int):int { return v }    // 报：duplicate member 'x' (previously declared at line 2)
}
```

通过 `import` 引入的标识符必须实际使用：

```nf-bad
// util.nf
export method h(i:int):int { return i }
```

```nf-bad
// main.nf
import { h } from "./util.nf"    // 报：imported 'h' is unused

console.print(1)
```

如果引用的标识符在源文件中未标记 `export`，编译器会报错 `'./util.nf' does not export 'hidden'`。

## 包

`libs/` 目录下的包必须使用整块引入语法，例如 `import greet from "libs/greet"`，然后通过 `greet.Pair` 访问成员；花括号引入仅用于本地工程文件之间。如果混淆了这两种写法，编译器会给出以下报错。

在包外部使用花括号引入包内文件时：

```json libs/greet/nf.json
{
  "name": "greet",
  "version": "1.0"
}
```

```nf-bad
// libs/greet/greet.nf
export struct Pair {
    left:int
}

export method make():Pair {
    return Pair { left: 1 }
}
```

```nf-bad
import greet from "libs/greet"
import { Pair } from "./libs/greet/greet.nf"    // 报：'./libs/greet/greet.nf' belongs to a package; use 'import <alias> from "..."' instead of named imports

let p:greet.Pair = greet.make()
console.print(p.left)
```

反过来，包内文件也不能引入宿主工程的文件，因为同一个包复制到其他工程后仍需要能够独立编译：

```json libs/greet/nf.json
{
  "name": "greet",
  "version": "1.0"
}
```

```nf-bad
// util.nf
export method far():int { return 1 }
```

```nf-bad
// libs/greet/greet.nf
import { far } from "../../util.nf"

export method value():int {
    return far()
}    // 报：package file cannot import '../../util.nf' from outside its own package
```

```nf-bad
import greet from "libs/greet"

console.print(greet.value())
```

包门面导出的类型只能由当前包自身定义。在下面的例子中，包把依赖里的 `Pair` 直接写进了自己的返回值类型，调用方拿到了返回值却无法写出它的类型名：

```json libs/cart/nf.json
{
  "name": "cart",
  "version": "1.0",
  "deps": { "item": "2.0" }
}
```

```nf-bad
// libs/cart/cart.nf
import item from "libs/item"

export method one():item.Pair {    // 报：package entry file cannot export type 'Pair' from another package
    return item.make()
}
```

```json libs/item/nf.json
{
  "name": "item",
  "version": "2.0"
}
```

```nf-bad
// libs/item/item.nf
export struct Pair {
    left:int
}

export method make():Pair {
    return Pair { left: 1 }
}
```

```nf-bad
import cart from "libs/cart"

console.print(cart.one().left)
```

打包时，`libs/item` 会被合并进 `cart.nfpack` 内的 `pkg/item/2.0/` 目录。由于调用方看不到间接依赖的包名，因此无法表达 `one()` 的返回类型。正确的做法是在门面中自行包装一层：定义 `cart` 自己的 `Row` 类型并返回它。

下面两句则把两种引入语法用反了：第一句缺少花括号却指向本地文件，第二句带花括号却指向包：

```nf-bad
import util from "./util.nf"    // 报：relative import "./util.nf" requires braces (use 'import { name } from ...')

console.print(1)
```

```nf-bad
import { twice } from "libs/greet"    // 报：named import path 'libs/greet' must start with './' or '../'; use 'import <alias> from "..."' to import a package

console.print(1)
```

打包阶段同样执行这条规则：`nf pack` 只接受整块引入形式作为包依赖。如果在包内用花括号引入 `libs/`，会立即报错 `package dependency requires import <name> from "libs/<name>"; brace-form imports refer to local project files only`，以免打包出调用方无法编译的容器。

## 所有权与借用

```nf-bad
class Note {
    body:string
}

let items:list<Note> = [new Note(body: "甲")]
let one:Note = items[0]    // 报：cannot transfer ownership of read-only borrow; extract it with remove_at, take, or take_at
```

如果元素是字符串，`let one:string = items[0]` 可以直接通过，因为两端共享同一块只读内存，容器槽位保持不变；但如果元素是可变引用类型，则必须先取出所有权，例如 `let one:Note = items.remove_at(0)`。

对于独占对象的字段，显式写出 `let a:Inner = take o.i` 会将字段所有权移出，并把运行期的 `o.i` 置为 `null`。类似地，`return take o.item`、`[take o.item]` 和 `new Box(inner: take o.item)` 都会显式转移字段所有权并清空源字段。

```nf-bad
class Bag {
    n:int
}
class Hold {
    item:Bag
}
method hand(h:Hold):Bag {
    return take h.item    // 报：parameter h is a read-only borrow; its contents cannot be handed out
}
let box:Hold = new Hold(item: new Bag(n: 1))
console.print(box.item.n)    // 顺着字段读一次，那个位置不动
```

将 `box.item` 传给未标注 `take` 的普通借用参数时，不会清空该字段；只有显式使用 `take` 移出字段时才会将源字段置为 `null`。如果字段类型是值类型或 `string`，则保持拷贝或共享语义，无需使用 `take`。想要移出他人对象里的字段，可以由接收 `take` 参数的函数或方法执行移出，或者在调用处直接移交整个对象。

遍历产生的值是只读借用，同样不能转移所有权：

```nf-bad
class Bag {
    n:int
}

method shout_all(items:list<Bag>, cs:list<Bag>) {
    for (one:Bag in items) {
        cs.add(take one)    // 报：one handed out by iteration is a read-only borrow and cannot be handed out
    }
}
```

未标注 `take` 的参数同样不持有所有权，将其传递给 `take` 位置会触发编译错误：

```nf-bad
method relay(xs:list<list<int>>, one:list<int>) {
    xs.add(take one)    // 报：parameter one is a read-only borrow and cannot be handed out
}

relay([], [1])
```

值类型在传参时直接按值拷贝，不涉及借用限制：

```nf
method total(n:int) {
    console.print(n)
}

total(7)
```

借来的值支持只读访问（包括装箱与拆箱）：例如在 `for (o:object in box)` 中写 `(o as Note).body` 可以通过检查，且不会修改盒子和容器。但如果试图将它存入变量、写入字段、`return` 返回或放入其他容器，则会报错 `cannot transfer ownership of read-only borrow; extract it with remove_at, take, or take_at`。

如需接管所有权，请先从容器中取出（例如 `let one:object = box.remove_at(i)`），再对其使用 `as`。如果只是读取字符串，直接赋值即可（如 `let name:string = box[i]`），因为字符串共享同一块只读内存。从借来的对象中移出引用类型字段同样属于非法移交（参见[值与存放](/reference/038_memory)中的“从字段里读出来的值”）：

```nf-bad
class Inner {
    v:int
}
class Outer {
    inner:Inner
}
let items:list<Outer> = [new Outer(inner: new Inner(v: 1))]
for (o:Outer in items) {
    let a:Inner = take o.inner    // 报：o handed out by iteration is a read-only borrow; its contents cannot be handed out
    console.print(a.v)
}
```

如果只是逐层读取字段，则无需转移所有权：在同一个循环中写 `console.print(o.inner.v)` 可以通过检查并正常输出 `1`。方法接收者 `this` 同样是只读借用：

```nf-bad
class Bag {
    n:int

    method out():Bag {
        return this    // 报：'this' is a read-only borrow of the method receiver and cannot be handed out
    }
}
```

你可以只读地使用 `this as object`（例如 `return (this as object) is Bag` 是合法的），但如果把装箱结果存入变量或直接返回，会报错 `cannot transfer ownership of read-only borrow; extract it with remove_at, take, or take_at`。

把 `this` 作为实参传递则报 `'this' is a read-only borrow of the method receiver and cannot be passed as an argument`。如需返回对象，请使用 `new` 创建一个新实例。

此外，`export shared` 声明的变量只能在原处读写，即使传给普通借用参数也会报错 `bag is an 'export shared' name and can only be used in place, not passed as an argument`。

## 函数与返回值

如果函数 `g` 声明了返回类型，那么所有执行路径都必须返回对应类型的值：

```nf-bad
method g():int {
    console.print(1)
}    // 报：missing return in 'g' (expected int)
```

同样地，你不能把裸 `null` 直接作为实参传入：因为 `null` 本身没有类型，而参数位置也没有提供目标类型：

```nf-bad
console.print(null)    // 报：a bare null cannot be passed as an argument: null has no type and the parameter has no declared type. test for null with x == null; to print a null handle, give it a type first (let none: Bag = null)
```

要判空请写 `if (x == null)`；如果想打印空句柄，请先声明带类型的变量（例如 `let none:Bag = null`，再调用 `console.print(none)`）。

## 定义与接口

`struct` 字面量必须列出所有字段：

```nf-bad
struct P {
    x:int
    y:int
}

let p:P = P { x: 1 }    // 报：P's field y was not given a value: a literal must list all fields
```

`struct` 的字段只允许值类型、`string` 与另一个 `struct`：

```nf-bad
class Note {
    body:string
}

struct Holder {
    n:Note
}    // 报：struct field must be a value type, string, or struct, got Note
```

如果允许引用句柄进入 `struct` 字段，拷贝结构体时就会只复制句柄，导致两个变量意外共享同一个对象。

实现接口时，每个声明的方法都必须完整实现，且参数名必须完全一致：

```nf-bad
interface Shape {
    method area():float
}

class Circle base Shape {
    r:float

    method name():string { return "圆" }
}    // 报：type 'Circle' does not implement interface 'Shape': missing method 'area'
```

如果接口中声明为 `method add(v:int):int`，而实现写成 `method add(w:int):int`，会报错 `method 'Bag.add' parameter 1 must be named 'v'`。此外，接口内的方法声明必须以 `method` 开头：

```nf-bad
interface Adder {
    add(v:int):int    // 报：interface method declaration must begin with 'method'
}
```

`struct` 不能实现包含方法声明的接口，否则报错 `struct 'P' cannot implement interface 'Shape' because structs cannot have methods`。

```nf-bad
struct A {
    b:B
}

struct B {
    a:A
}

console.print(1)    // 报：circular field dependency in struct 'A'
```

循环引用会报在构成循环的那个字段上，每个环只报告一次，并选用环上名称最短的类型。因此当 `A` 与 `B` 互相引用时，报错为 `circular field dependency in struct 'A'`。同样地，`enum` 成员不允许重复取值，例如 `enum D { a = 5, b = 5 }` 会报 `enum member 'b' has the same value as 'a' (5)`。

## 语句与表达式

```nf-bad
enum D { a, b, c }

method f(d:D) {
    switch (d) {
        D.a { console.print(1) }
        D.b { console.print(2) }
    }
}    // 报：non-exhaustive switch on enum 'D'; add missing cases or 'default'
```

```nf-bad
throw (20000, "x")    // 报：throw codes must be between 0 and 9999, 20000 is in the language-reserved range (10000 and above)
```

```nf-bad
let x:int = throw (100, "a")    // 报：throw is a statement and cannot appear in an expression position
```

`exit` 的退出码遵循相同规则：`exit (10000, "不对")` 会报错 `exit codes must be between 0 and 9999, 10000 is in the language-reserved range (10000 and above)`。该错误同样在编译期触发，程序不会运行。而 `exit (0, "跑完了")` 则是合法写法，会先打印说明再正常结束。

```nf-bad
console.print(1 << 70)    // 报：shift count must be between 0 and 63, got 70
```

```nf-bad
let s:int = 8
console.print(1 << s)    // 报：shift count must be a byte or an integer from 0 to 255, got int
```

```nf-bad
let d:dict<float, int> = {}    // 报：type float cannot be used as dict key: float keys are not allowed because NaN != NaN
```

```nf-bad
if (null == 1) {
    console.print(1)
}    // 报：null can only be compared with a reference type, got int
```

```nf-bad
enum D { a, b }
method pick():D {
    return 1 as D
}    // 报：cannot convert int to D with as
```

```nf-bad
let s:string = "abc"
s[0] = 'X'    // 报：cannot assign to index of immutable string
```

```nf-bad
let xs:list<list<int>> = [[1, 2]]
xs[0][0] = 7    // 报：cannot mutate nested reference through borrowed container element; extract it first
```

接口名称不能直接用作变量、参数、返回值或容器元素的具体类型，否则报错 `interface 'Shape' cannot be used as a concrete value or variable type`。装箱也必须显式写出：如果 `n` 是 `Note` 而你直接调用 `box.add(n)`，会报 `expected object, got Note; types do not convert automatically`，应改为 `box.add(n as object)`。

如果缺少右括号，属于语法错误，例如 `let a:list<string> = ["x"` 会报 `expected "]", found newline`，补上对应的闭合符号即可。

## 运行期抛出的错误

运行期错误总是由一个整数错误码和一条消息组成；语言内置错误码同样遵循这一形式，且大多可以通过 `catch` 捕获。

```nf
method load(name:string):string {
    if (name == "") {
        throw (100, "路径不能是空的")
    }
    return file.read(name)
}

try {
    let content:string = load("")
    console.print(length(content))
} catch (code, msg, at) {
    console.print("捕获到:", code, msg)
}
```

```text
捕获到: 100 路径不能是空的
```

### 内置错误码

`10000` 及以上的错误码保留给语言运行时，用户代码可以使用 `0` 到 `9999`。将两段分开后，你可以直接通过数值判断某条错误是业务自定义还是语言内置。

内置错误共分为十一个号段，每段的起始号（`10010`、`10020` 直至 `10110`）作为该类的默认码；`json`、`deflate` 和 `HttpStream` 三组则复用已有号段。

| 错误号 | 触发情况 | 能否 `catch` |
| --- | --- | --- |
| 10010 | 转换类的默认码，代码里不抛出 | — |
| 10011 | `as` 拆箱，盒中装的不是所请求的类型 | 能 |
| 10012 | 文本解析不成数字；`math.power` 给出负指数 | 能 |
| 10013 | 换算出来的值超出目标类型的取值范围（`as byte`、`byte` 的 `++` 与 `--`；`text.to_int`、`text.to_int_in_base` 超出 `int`） | 能 |
| 10014 | 文本读不成 base64：长度不是 4 的整倍数、`=` 出现在中间、出现字母表以外的字符。`text.from_base64` 与 `bytes.from_base64` 两个函数的三项检查相同，报错也是同一句 | 能 |
| 10020 | 数值类的默认码；`math.random` 的空范围 | 能 |
| 10021 | 整数运算的结果超出 `int` 范围；算出来的移位量超出左式能移的范围 | 能 |
| 10022 | 整数除以 `0` | 能 |
| 10030 | 容器、文本与字节块的默认码；`bytes.allocate` 传入了负的字节数（`the number of bytes requested by bytes.allocate cannot be negative`） | 能 |
| 10031 | 下标越界（容器、文本与字节块同样处理） | 能 |
| 10032 | `dict` 查询不存在的键 | 能 |
| 10033 | 遍历容器的同时对它增删 | 能 |
| 10040 | 文件类的默认码，代码里不抛出 | — |
| 10041 | 文件读不到、删不掉；`file.remove_tree` 内层与外层删不掉时也是同一个错误号，消息分文件与目录两句 | 能 |
| 10042 | 文件写不进去 | 能 |
| 10043 | 目录打不开，或拿目录去问文件的属性 | 能 |
| 10044 | 不是合法的 UTF-8：文件内容、传入 `text.from_bytes` 的字节块、`text.from_base64` 解码得到的字节，三种来源共用同一个错误号。`bytes.from_base64` 没有这一项检查：它接受的就是字节本身 | 能 |
| 10045 | 拿不到文件的属性（路径不存在） | 能 |
| 10046 | 建不出这个目录（上一级目录不存在，或者创建被拒绝） | 能 |
| 10047 | 重命名或移动失败（旧名字不存在、新名字被占用、跨卷无法移动） | 能 |
| 10050 | 路径类的默认码，代码里不抛出 | — |
| 10051 | 路径本身不合法 | 能 |
| 10060 | 环境变量类的默认码；`environment` 向系统的请求一次都没成功时抛出 | 能 |
| 10061 | 要读取的环境变量不存在 | 能 |
| 10070 | 正则类的默认码，代码里不抛出 | — |
| 10071 | 正则式子写错 | 能 |
| 10080 | 时间类的默认码，代码里不抛出 | — |
| 10090 | 其余情况的默认码，代码里不抛出 | — |
| 10091 | 向操作系统申请内存失败 | 能 |
| 10092 | 用 `null` 句柄访问成员；已关闭的套接字、已回收的进程句柄再拿来访问成员，也是同一个错误号 | 能 |
| 10093 | 调用套得太深，栈用完了 | 不能：打印一行后程序结束 |
| 10094 | 等一条线程时读到它是出错结束的：它里面的抛出没人捕获。那一条线程自己那一句 `error (…)` 与它的调用链已经由它自己先打印过 | 能 |
| 10095 | 线程太多，线程表扩容失败（内存不够；还没等过的句柄都算挂着） | 能 |
| 10096 | 起不出那条线程：`CreateThread` 不接受，消息里带上系统返回的原始号码 | 能 |
| 10097 | 要收回的内存正被借用：覆盖一个容器位置、覆盖一个字段、`clear`、`remove` 都会立即析构换下来的旧值，而那部分内存正被某个还在跑的帧借着（它的实参、方法接收者或遍历元素）。等那一次调用回来再改这一处。`f(a, a[0])` 直接写法，以及 `probe(box, box.xs[0])` 这种同文件字段写法，都在检查阶段就拒绝；这一号留给静态分析无法跨包或跨别名追踪的写法 | 能 |
| 10098 | 旧消息兼容号：借用表按需扩容，无固定位置上限，当前不会抛出 | — |
| 10100 | 网络类的默认码：折算表里没有对应的系统号码（`internal/runtime/net.go` 的 `netCodeOf`） | 能 |
| 10101 | 连不上这个地址：连接被拒绝、没有路由、主机或网络不可达、TLS 与证书校验失败 | 能 |
| 10102 | 等待超时：`net.connect` 的毫秒数用于连接与收发，`http.get` 的毫秒数覆盖四个阶段 | 能 |
| 10103 | 无法解析这个名字：消息里带上地址部分（`net`）或整个网址（`http`） | 能 |
| 10104 | 地址或端口不合法：端口越界、端口已被占用、`bind` 失败、网址里解析不出主机 | 能 |
| 10105 | 这条连接已不可用：对方关闭了连接，或者发送、接收时连接已断 | 能 |
| 10106 | 应答正文超过给出的上限：消息里带上限与实际收到的字节数，这一次拿不到 `Response` | 能 |
| 10107 | 给出的应答上限是负数 | 能 |
| 10108 | 方法不在 `GET`、`POST`、`PUT`、`DELETE`、`PATCH`、`HEAD`、`OPTIONS` 这七个词里：消息里带上写进去的那一个 | 能 |
| 10109 | 请求头里有一行不是 `名字: 值`：消息里带上是第几行 | 能 |
| 10110 | 进程类的默认码：等不到子进程结束、读取不到它的退出码 | 能 |
| 10111 | 程序启动失败：路径不存在、目标不是可执行的文件、没有访问权限，也包括命令行是空的或者超过内部缓冲区的长度 | 能 |
| 10112 | 同时运行的子进程太多，进程表扩容失败（内存不够；还有结束后没有回收句柄的子进程） | 能 |
| 10113 | 应答的压缩正文解不开：`Content-Encoding` 说是 `deflate`，正文却不是合法的 deflate 流 | 能 |
| 10114 | 这一棵 `Json` 不是那一种形状：数组的动作（`add`、`insert_at`、`remove_at`）打在对象上，或者对象的动作（`set`、`remove`）打在数组上 | 能 |
| 10115 | `json.to_value` 取到的树不是所请求的类型：缺字段，或者那个字段里是另一种值。消息里带 JSON Path，例如 `$.items[2].name` | 能 |
| 10116 | `process.run` 建输出管道失败：`CreatePipe` 或 `SetHandleInformation` 不成功，消息同 10111 | 能 |
| 10117 | `process.run` 的输出读取线程起不来：`CreateThread` 不成功，消息同 10096 | 能 |
| 10118 | `process.run` 的输出捕获缓冲申请不到内存，消息同 10091 | 能 |
| 10119 | 自研 deflate 或 gzip 流损坏，或校验和不符：消息是 `invalid or corrupted compressed data` | 能 |
| 10120 | `HttpStream` 句柄是空的、过期的或已经关闭，消息是 `this HTTP stream is closed or no longer valid` | 能 |
| 10121 | `HttpStream` 读取响应正文时 `WinHttpReadData` 失败，消息是 `cannot read the HTTP response body` | 能 |
| 10122 | `HttpStream` 句柄表扩容失败，消息是 `too many open HTTP streams` | 能 |
| 10123 | `process.exec` 超过 `timeout_ms` 未结束（先终止子进程并关闭全部管道），消息是 `process timed out` | 能 |
| 10124 | `FileReader` 句柄是空的、过期的或已经关闭，消息是 `this file reader is closed or no longer valid` | 能 |
| 10125 | `FileReader` 句柄表扩容失败，消息是 `too many open file readers` | 能 |

在 `10100` 号段的前十个错误码中，`10100` 到 `10105` 的消息都会附带系统返回的原始错误号，例如 `error (10101): cannot connect to this address (system code 10061)`。因为 Winsock 和 WinHTTP 各有上千个错误码，既不宜逐个映射新号，也不宜完全隐去系统码，因此这里采用折中方案保留原始编号。

`10106` 到 `10109` 由 `http.request` 生成，消息中包含该层计算出的具体信息（上限、行号或非法方法名）；`10113` 同样属于 HTTP 层，消息不带数值。`10114` 属于 `Json` 错误，消息固定；`10115` 来自 `json.to_value` 并附带 JSON Path；`10119` 来自压缩流；`10120` 到 `10122` 来自 `HttpStream`。这三族都不占用独立的十位号段。

进程相关的 `10110` 和 `10111` 同样会附带系统错误号（例如 `error (10111): failed to start process (system code 2)`），线程相关的 `10096` 也遵循同一格式（`cannot start this thread (system code N)`）；而 `10095` 和 `10112` 由运行时自行统计，不含系统码。

另外，`10116`、`10117` 和 `10118` 分别复用 `10111`、`10096` 和 `10091` 的消息文本：`failed to start process`、`cannot start this thread` 和 `cannot get memory from the operating system`。

表中只有 `10093` 无法被 `catch` 捕获。因为栈空间耗尽后，释放局部变量和跳转到 `catch` 块本身都需要使用栈，此时运行时只能直接打印 `error (10093): call nesting too deep, stack exhausted` 并以退出码 `1` 终止进程。

默认栈大小为 8 MiB，编译产物与直接运行模式申请相同的栈空间，因此同一段递归代码在两条路径下的溢出深度一致（实测递归 5 千层可正常结束，递归 20 万层会耗尽栈）。`throw` 与 `try` / `catch` 的完整用法见[错误处理](/learn/031_errors)，各组错误码见[标准库](/stdlib/044_index)下的对应页面，移位量的编译期与运行期规则见[数字与小数](/learn/024_numbers)。

### 未捕获时

如果错误未被任何 `catch` 捕获，程序会终止并向屏幕打印错误消息及完整调用链，同时返回退出码 `1`：

```text
error (10031): index out of bounds (at main.nf 8:12)
    main.nf 8:12 read_age
    main.nf 14:12 to_float
    main.nf 16:5 main.nf
```

首行包含错误号、消息文本以及抛出位置（文件名与行列号）；下方每行代表一层调用栈，依次缩进四个空格后列出位置与函数名，最外层为入口文件自身。关于栈轨迹与在 `catch` 中读取位置信息的方法，见[错误处理](/learn/031_errors)。需要注意，栈耗尽（`10093`）只会打印首行消息，不包含位置和调用链。消息走标准输出还是标准错误、以及如何在脚本中将其与编译器诊断分离，见[命令行工具](/tools/059_cli)。

## 编译期错误无法捕获

前面“编译期错误速查”中的每一项都发生在编译阶段：程序尚未启动，因此不存在可供捕获的执行上下文。只有运行期抛出的错误才能被 `catch` 捕获。
