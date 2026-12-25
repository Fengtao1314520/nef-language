# 值与存放

本页定义 Nef 中值的所有权归属、借用检查规则与内存释放时机。

## 基础规则

| 项目 | 规则 |
| --- | --- |
| 两类类型 | 值类型定宽、赋值时整份拷贝且不可为 `null`（`struct` 虽属值类型，变量中保存的是 8 字节句柄，拷贝时会连同堆上数据块一并复制）。引用类型指向对象或资源：独占引用类型赋值时须显式 `take` 移交，原变量失效；`string` 赋值则共用同一块不可变内存 |
| 存储与释放 | 局部值随作用域结束按声明反序自动释放。堆上的独占对象有且仅有一个持有者，随持有者所在作用域结束而释放。`string` 不可变，头部维护原子引用计数：共享时加一、持有者退出时减一，归零后释放；静态字面量不在堆上，不参与计数 |
| 引用计数范围 | 仅 `string` 头部使用原子引用计数，其余类型均不使用引用计数或垃圾回收（见[语法参考总览](/reference/033_index)） |
| 默认值 | 值类型取零值，引用类型取 `null`，不存在未初始化内存 |
| 类型转换 | 仅支持通过 `as` 显式转换，无隐式转换或隐式装箱 |

上述规则由编译器全程静态检查，违规代码会在编译期报错。

## 所有权移交

Nef 统一通过上下文关键字 `take` 区分所有权语义：未写 `take` 表示借用，显式写 `take` 表示移交。

| 操作场景 | 写法 | 结果 |
| --- | --- | --- |
| 变量赋值 | `let b:Json = take a` | 独占类型必须写 `take`（原变量 `a` 失效）；值类型与 `string` 保持拷贝或共享（`let y:int = x`、`let n:int = o.count` 无需写 `take`） |
| 字段写入与构造 | `box.item = take a`、`new Holder(job: take j)` | `a`/`j` 失效，字段成为唯一持有者；从独占字段移出时写 `let c:Job = take o.child`（源字段在运行期置为 `null`） |
| 返回 | `return x` / `return take o.child` | 返回局部变量免写 `take`；返回独占类字段必须写 `take` |
| 传参 | `f(a)` vs `f(take a)` / `f(job: take j)` | 未标 `take` 的参数为借用；声明了 `take` 的参数（含 `list.add`、`dict.set`、`thread.start` 与 `fn(take T):R`）对具名变量统一要求 `take x` 并在移交后失效，字面量与临时表达式免写 `take` |
| 容器操作 | `box.add(take c)`、`let cs:list<C> = [take c]` | 独占对象存入容器必须写 `take`；下标读取（`box[0]`）返回只读借用，不移走元素 |
| 装箱与拆箱 | `let o:object = take c as object`、`let c2:C = take o as C` | 独占对象装箱与拆箱必须写 `take`；`is` 类型检查不移交所有权 |

同一次调用中不得对同一对象路径及其祖先或子路径同时借用与 `take`（例如 `f(x, take x)`、`q.push(take q)`）。已移交的变量可通过重新赋值（如 `a = new Job()` 或 `a = take b`）恢复有效。

值类型在普通赋值时整份拷贝，但传入 `take` 参数的具名变量仍须显式写 `take x` 并在移交后失效。

```nf
method shout(t:string) {
    console.print(t)
}

method make_line(word:string):string {
    shout(word)             // 只读借用：word 此后照旧能写
    console.print(word)     // 文本两处共用同一块内存
    return "好了"
}

console.print(make_line("喂"))
```

```text
喂
喂
好了
```

`shout(word)` 执行完毕后 `word` 依然有效，因为参数默认为只读借用，且 `string` 赋值采用内存共享语义，不会使原变量失效。

## 只读借用

只读借用出现在以下四处，共同特征是**借入方不取得所有权**：

- **遍历产出的元素**：`for (c:C in cs)` 中的 `c` 是只读别名，可读取字段、调用方法或用于读取式拆箱（例如 `(one as Circle).perim()`）。但不可转移所有权：`let d:C = c`、`return c`、`cs2.add(c)` 及 `let o:object = c as object` 均触发编译错误（即使加上 `take` 也不允许）。本轮迭代结束后借用失效；如需真正取出元素，请使用 `cs.remove_at(0)`。
- **标准库方法的被操作对象**：`items.add(9)`、`length(items)`、`console.print(txt)`、`s.split(",")` 执行后，`items`、`txt` 和 `s` 的持有者均不改变。
- **自定义函数与方法的借用参数**：未标 `take` 的参数（如 `method total(xs:list<string>):int`）仅借用实参，函数体内可读取、调用方法、就地修改或读取式拆箱，但不能 `return`、写入字段、存入容器、传给 `take` 参数或将 `xs as object` 赋给新变量。如需接管所有权，请在声明处与调用处统一显式写 `take`（例如 `method enqueue(take job:Job)` 与 `enqueue(take j)`，或 `thread.start(worker, take x)`）。六类系统句柄同样遵循这一规则。
- **方法接收者 `this`**：方法体内可读取字段、就地修改对象或继续调用方法（`c.bump()` 不影响 `c` 的所有权），但不能移交 `this`（`return this`、`give(take this)`、`box.add(take this as object)` 均触发编译错误）。

上述设计保证读取或操作对象时不会意外使调用方变量失效，也不可能因移交 `this` 而产生两个持有者。凡需转移所有权之处，均由上下文关键字 `take` 显式标明；若方法需要返回新对象，可使用 `new` 创建。

## 借用表与运行期冲突检查

编译器不会在静态阶段追踪借出引用的完整生命周期，而是由运行期的**借用表**在释放内存时进行检查。每个线程维护独立的借用表：调用函数时将借出的句柄压入表中登记，函数返回或异常展开时按数量弹出撤销（声明了 `take` 的参数归被调方所有，不登记入借用表）。

覆盖元素或字段、`clear`、`remove`、容器与 `class` 析构以及变量重新赋值等释放操作，都会先查询借用表。若待释放内存正处于借用状态，运行期会抛出 10097 号错误（`the block to reclaim is currently borrowed`），可用 `catch` 捕获。

借用表支持按需扩容，早期的 10098 号错误（`too many outstanding borrows`）仅作为兼容编号保留，当前不会触发。

直接的别名冲突已在编译期拦截，例如 `f(a, a[0])`、`f(x, take x)`、`f(x.a, take x)` 和 `q.push(take q)`；经由对象字段绕过变量名的间接冲突，则由运行期借用表捕获。`string` 共享无需借用表检查，因为其内容不可变，引用计数未归零前不会释放内存。

## 从字段移出值

当 `class` 的字段持有独占对象（`class`、容器、`Json`、`Bytes`、`object`、带数据 `enum` 或系统句柄）时，**将字段值移出必须显式写 `take`**，例如 `let a:Inner = take o.i`、`let c:Leaf = take o.a.b`。

移出后原字段在运行期被置为 `null`；若漏写 `take`（例如 `let a:Inner = o.i`），编译期直接报错。

对已被置空的字段访问成员会在运行期抛出 10092 号错误（`accessing a member or calling a method on an empty handle`）。

值类型字段和 `string` 字段保持拷贝或共享语义：`let n:int = o.count` 与 `let s:string = o.name` 无需写 `take`，读取后原字段内容保持不变。判断字段读取是否构成移交，取决于是否产生新的所有权持有者：

| 读取写法 | 是否移交 |
| --- | --- |
| `let a:Inner = take o.i` | 是：显式写 `take`，所有权转移给 `a`，`o.i` 置为 `null` |
| `bag.add(take o.i)`、`return take o.i`、`take o.i as object` | 是：写入容器、返回或装箱均须显式写 `take`，`o.i` 置为 `null` |
| `feed(o.i)` | 否：`feed` 参数未标 `take`（只读借用），原字段不变 |
| `console.print(o.i.v)`、`length(o.name)`、`o.list.add(1)`、`o.i.v = 5` | 否：仅访问成员或就地修改，不产生新持有者 |

如需将对象放回字段，显式写 `o.i = take a` 即可，此时 `a` 失效而 `o.i` 重新成为持有者。`struct` 属于值类型，读取其字段总是整份拷贝，不适用置空规则。

## 释放时机

作用域结束时，其中声明的值按声明的反序释放；函数、代码块与文件顶层遵循同一原则。区别在于，文件顶层声明的值**在程序整体执行结束时释放**，而非在当前文件末尾释放，因为被 `import` 文件中的顶层变量仍可能被入口文件或其他文件中的函数引用。

程序释放顺序为：先按依赖顺序执行完各文件顶层语句，最后从入口文件的最后一个顶层声明开始逆序释放，直至最先执行文件的第一个声明，然后返回退出码。顶层循环体与 `if` 块内的局部变量仍属于栈帧，在每轮迭代或代码块结束时即刻释放。

```nf
method build():list<string> {
    let parts:list<string> = ["甲", "乙"]
    return parts            // parts 随函数结束失效，容器交给接收它的人
}

let all:list<string> = build()
console.print(length(all))  // 2
```

| 场景 | 释放行为 |
| --- | --- |
| 函数内 `throw` | 当前函数局部值按声明反序释放，异常跨过的每一帧及对应 `try` 块中的值同样逐帧释放；从 `try` 体内 `return` 或 `break` 也会先执行释放。`finally` 的清理规则见[出错的时候](/reference/041_errors) |
| `exit (错误码, 说明)` | 跳过后续未执行代码，当前函数与顶层已创建的值照常释放；不执行异常展开的逐帧释放 |
| 函数传参 | 未标 `take` 的参数为只读借用，仍由调用方释放；声明了 `take` 的参数（含六类系统句柄与 `thread.start`）须在调用处写 `take`，由被调方负责释放或关闭 |
| 未接收的临时值 | 在当前语句结束时立即释放，例如单独成句的 `xs.remove_at(0);`、`"甲" + "乙";`、`xs.slice(0, 1);` 以及 `d.remove("k")` 被删的值。位置读取（如 `xs[0];`、`xs.first();`、`d["甲"];`）只是借用，不触发释放；复合表达式的中间临时值在语句结束时按产生反序释放 |
| 变量重新赋值 | 旧值立即释放（`r = r` 自赋值会先比对句柄以避免误释放）；遍历变量与 `export shared` 变量不参与释放 |
| `export shared` 变量 | 不参与释放，存活至进程结束 |
| 内存分配失败 | 抛出 10091 号错误（可 `catch`，未捕获则以退出码 `1` 终止）；单个值（`string`、`Bytes`、容器）上限为 4294967295 字节，超出同样抛出 10091 |
| 对 `null` 访问成员 | 抛出 10092 号错误，可用 `catch` 捕获，不会导致未定义行为或直接崩溃 |
| 调用栈耗尽 | 输出 `error (10093): call nesting too deep, stack exhausted (at 文件:行:列)` 并以退出码 `1` 终止；此时不释放已创建的值，也无法 `catch`。栈大小为 8 MiB，解释运行与编译产物一致 |

## 分支与循环中的移交检查

控制流分析采用保守策略：若 `if` 语句的任一分支移交了变量 `x`，则在离开 `if` 后访问 `x` 会触发编译错误；循环体则会检查两遍，因此若在 `for` 循环体内移交了 `x` 且下一轮开头再次使用 `x`，编译器会立即报错。

## null 与判空

`null` 是特殊值而非类型，仅引用类型可以取 `null`。判空必须显式写 `if (x != null)`，语言不存在隐式真值语义。

| 项目 | 规则 |
| --- | --- |
| 判空收窄 | 在 `if (x != null)` 成立的分支内，`x` 被视为非空；该收窄仅对局部变量生效，且要求判断与使用之间未重新赋值 |
| 字段与顶层变量 | 不直接参与判空收窄。`string` 字段可直接赋给局部变量后判空；独占引用字段须先通过 `take` 移出到局部变量再判空（原字段随之置为 `null`） |
| 容器空位置 | 显式写入 `null` 或 `remove_at` 后位置可能为空；读取位置本身不会置空（见[容器](/reference/037_containers)） |
| 变量初值 | 允许 `let s:string = null`，但不可省略初值 |
| 作为实参 | 传入已标注类型的参数位置合法；未标注类型的参数位置不接受单独的 `null`（见[函数与调用](/reference/039_functions)） |
| 未判空访问成员 | 运行期抛出 10092 号错误，可用 `catch` 捕获 |

## export shared（已废弃）

> **废弃提示**：`export shared` 当前仅作兼容保留，编译器会输出废弃警告，后续版本将不再支持。常量请改用 `export const`，可变状态建议通过参数或对象显式传递。

文件顶层的 `let` 仅在本文件内可见；旧代码中若需跨文件共享可变值，曾使用 `export shared`：

```nf-frag
export shared log:list<string> = []
```

从所有权角度看，`export shared` 有两项特殊之处：一是**不参与释放**，随所属文件顶层初始化一次并存活至进程结束。

二是**禁止移交**，`let x = log`、`return log`、`box.add(take log)`、`log as object` 及借用传参 `eat(log)` 均触发编译错误（即使加上 `take` 仍被拒绝），只能就地读写。

容器元素仍遵循单一持有者规则：`string` 元素可直接赋值共享，独占引用元素须通过 `remove_at` 取出。详见[多个文件](/reference/042_modules)。
