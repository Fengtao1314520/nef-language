Search tools
Completed with input: {
  "query": "semantic_search workspace"
}

我会先看 NEF 的定位、规范和实现进度，再对照新兴语言的官方资料，区分哪些值得新增、哪些已有设计但更需要落地。

读取 
Completed with input: {
  "path": "C:\\01Nate\\101_Private\\nef-language\\nef-language"
}

semantic_search
Completed with input: {
  "query": "NEF 语言设计目标 非目标 当前支持特性 未来路线图"
}

读取 ，行 1 到 95
Completed with input: {
  "path": "C:\\01Nate\\101_Private\\nef-language\\nef-language\\README.zh-CN.md",
  "view_range": [
    1,
    95
  ]
}

读取 ，行 1 到 32
Completed with input: {
  "path": "C:\\01Nate\\101_Private\\nef-language\\nef-language\\CHANGELOG.zh-CN.md",
  "view_range": [
    1,
    32
  ]
}

Ran terminal command: Get-ChildItem internaldocs,compiler,site,samples -Directory | Format-Table Parent,Name; Get-ChildItem internaldocs -File -Name

读取 ，行 1 到 52
Completed with input: {
  "path": "C:\\01Nate\\101_Private\\nef-language\\nef-language\\site\\about\\066_versions.md",
  "view_range": [
    1,
    52
  ]
}

已在 Web 上搜索 `MoonBit 官方文档 枚举 模式匹配 错误类型 raises moon test snapshot test moon info 包接口`
Completed with input: {
  "query": "MoonBit 官方文档 枚举 模式匹配 错误类型 raises moon test snapshot test moon info 包接口"
}

已在 Web 上搜索 `official Zig language reference errdefer test allocator leak detection and Sw...`
Completed with input: {
  "query": "official Zig language reference errdefer test allocator leak detection and Swift noncopyable types borrowing consuming SE-0390 official sources"
}

Ran terminal command: Get-ChildItem site\reference,site\about,site\tools,site\stdlib,internaldocs\review,webtest -Name | Select-Object -First 120

读取 ，行 1 到 42
Completed with input: {
  "path": "C:\\01Nate\\101_Private\\nef-language\\nef-language\\site\\about\\064_design.md",
  "view_range": [
    1,
    42
  ]
}

读取 ，行 1 到 45
Completed with input: {
  "path": "C:\\01Nate\\101_Private\\nef-language\\nef-language\\site\\about\\068_limits.md",
  "view_range": [
    1,
    45
  ]
}

读取 ，行 1 到 40
Completed with input: {
  "path": "C:\\01Nate\\101_Private\\nef-language\\nef-language\\webtest\\README.md",
  "view_range": [
    1,
    40
  ]
}

搜索 `^## `

已提取 [https://docs.moonbitlang.com/en/latest/toolchain/moon/package.html](https://docs.moonbitlang.com/en/latest/toolchain/moon/package.html)
Completed with input: {
  "url": "https://docs.moonbitlang.com/en/latest/toolchain/moon/package.html",
  "max_length": 550
}

已提取 [https://tour.gleam.run/data-types/custom-types/](https://tour.gleam.run/data-types/custom-types/)
Completed with input: {
  "url": "https://tour.gleam.run/data-types/custom-types/",
  "max_length": 900
}

搜索 `^### |1\.2|优先级`

搜索 `format|"test"|"check"|"api"`

搜索 ``^### |^\| (P|`P)``

搜索 `^## |^### `

已提取 [https://docs.python.org/3/library/asyncio-task.html#task-groups](https://docs.python.org/3/library/asyncio-task.html#task-groups)
Completed with input: {
  "url": "https://docs.python.org/3/library/asyncio-task.html#task-groups",
  "max_length": 450
}

正在提取 [https://raw.githubusercontent.com/swiftlang/swift-evolution/main/proposals/03...](https://raw.githubusercontent.com/swiftlang/swift-evolution/main/proposals/0377-parameter-ownership-modifiers.md)
Completed with input: {
  "url": "https://raw.githubusercontent.com/swiftlang/swift-evolution/main/proposals/0377-parameter-ownership-modifiers.md",
  "max_length": 1300
}
工具执行失败: web_fetch could not retrieve this URL: a transport-level failure (DNS, connection, or TLS handshake).

正在提取 [https://tour.gleam.run/flow-control/result/](https://tour.gleam.run/flow-control/result/)
Completed with input: {
  "url": "https://tour.gleam.run/flow-control/result/",
  "max_length": 800
}
工具执行失败: Error: Failed to fetch https://tour.gleam.run/flow-control/result/ - status code 404

搜索 `^### (暴露|短期|中期|明确)`

搜索 `process\.|wait\(|split|read_|timeout|catch`

搜索 `穷尽|覆盖|^## enum|转移|移入|default`

搜索 `^# |^#### |暂缓|不在本`

已提取 [https://github.com/swiftlang/swift-evolution/blob/main/proposals/0377-paramet...](https://github.com/swiftlang/swift-evolution/blob/main/proposals/0377-parameter-ownership-modifiers.md)
Completed with input: {
  "url": "https://github.com/swiftlang/swift-evolution/blob/main/proposals/0377-parameter-ownership-modifiers.md",
  "max_length": 1250
}

已提取 [https://tour.gleam.run/data-types/results/](https://tour.gleam.run/data-types/results/)
Completed with input: {
  "url": "https://tour.gleam.run/data-types/results/",
  "max_length": 620
}

搜索 `case |lint`

搜索 `null|to_value|缺失`

查找与 `compiler/internal/**/*linux*.go` 匹配的文件

搜索 `参数|超时`

搜索 `借|函数值|接管`

搜索 ``合法|JSON 的 `null`|区分|空值``

搜索 `等待|抛出`

正在提取 [https://docs.moonbitlang.com/en/latest/language/async.html](https://docs.moonbitlang.com/en/latest/language/async.html)
Completed with input: {
  "url": "https://docs.moonbitlang.com/en/latest/language/async.html",
  "max_length": 1850
}
工具执行失败: Error: Failed to fetch https://docs.moonbitlang.com/en/latest/language/async.html - status code 404

已提取 [https://doc.rust-lang.org/std/process/struct.Command.html#method.arg](https://doc.rust-lang.org/std/process/struct.Command.html#method.arg)
Completed with input: {
  "url": "https://doc.rust-lang.org/std/process/struct.Command.html#method.arg",
  "max_length": 1250
}

# NEF 语言下一阶段演进建议

我审阅了当前项目的语言设计、语法规范、标准库、编译器部分实现、历史审查报告，以及 WebTest 实际应用代码，同时对照了 MoonBit、Gleam、Zig、Swift、Rust 等语言的设计与官方资料。

我的核心判断是：

**NEF 目前并不缺少成为一门编程语言的基本能力，真正缺少的是支撑中大型工程开发的表达能力、工程化能力，以及能够形成自身竞争优势的特色能力。**

下一阶段不应该单纯追求语法数量，而应该思考：**为什么开发者愿意选择 NEF，而不是 Go、Python、Rust 或其他新兴语言？**

---

# 一、当前 NEF 的定位与竞争优势

## 1.1 本次审查依据

重点参考了以下项目资料：

| 文档 | 审查重点 |
|---|---|
| `README.zh-CN.md` | 语言定位与现有能力 |
| `064_design.md` | 核心设计取舍 |
| `068_limits.md` | 已知限制与主动放弃的能力 |
| `066_versions.md` | 1.x 兼容性承诺 |
| `reference` | 类型、所有权、函数、错误处理 |
| `stdlib` | 标准库覆盖范围 |
| `Nef_Analysis_1208.md` | 早期工程评估 |
| `Nef_Analysis_1214.md` | 实际项目反馈与语言短板 |
| `Nef_Analysis_1218.md` | Windows 阶段收尾情况 |
| `v1.1_specs.md` | 后续工具链规格 |
| `webtest` | NEF 自身开发实际工程的能力 |
| `compiler` | 部分功能实现与测试现状 |

本次属于设计与工程能力审查，不是完整的编译器源码审计或性能测试。

尤其需要注意，部分历史报告已经过时。例如 JSON 诊断、重复常量检查、LSP 跨文件刷新、多线程调试等，已经在后续工作中得到实现或完善，不应再作为全新的待开发功能。

## 1.2 NEF 当前最值得保留的特征

| 特征 | 竞争价值 |
|---|---|
| 编译期所有权管理 | 无 GC，同时避免传统手动内存管理 |
| 无生命周期标注 | 降低所有权语言的学习成本 |
| 强制显式类型 | 便于阅读、审查和自动生成代码 |
| 无隐式类型转换 | 减少隐藏行为 |
| 直接生成机器码 | 部署简单，不依赖虚拟机 |
| 单文件即可执行 | 具备脚本语言的使用便利性 |
| 标准工具链一体化 | 减少环境配置 |
| 源码包分发 | 易于审查和离线部署 |
| 值传递线程模型 | 避免复杂的共享内存并发 |
| 极少的外部依赖 | 有利于受限环境和长期维护 |

这些能力单独来看并不都是独创的，但组合在一起具有一定的差异化。

我建议将 NEF 的长期定位明确为：

> **一门面向自动化、工程工具、原生应用和 AI 辅助开发的静态类型编译语言，强调显式语义、确定性资源管理、低部署成本和可验证性。**

它应该争取做到：

- 比 Python 更容易获得静态正确性保障。
- 比 Rust 更容易理解所有权。
- 比 Go 更容易确定资源释放行为。
- 比 C/C++ 更容易构建和部署。
- 比复杂的多范式语言更适合自动化代码生成与审查。

这些是建议的设计目标，不是已经经过对比测试证明的结论。

---

# 二、新兴编程语言有哪些值得借鉴的趋势？

## 2.1 主流与新兴语言对比

| 语言 | 值得关注的设计 | NEF 借鉴价值 |
|---|---|---|
| **MoonBit** | 内建测试、模式匹配、类型化错误、工程工具链 | ★★★★★ |
| **Gleam** | 精简语法、代数数据类型、Result、穷尽检查 | ★★★★★ |
| **Zig** | 显式错误处理、资源管理、内建测试、编译期计算 | ★★★★★ |
| **Swift** | 所有权参数、不可复制类型、参数标签 | ★★★★★ |
| **Rust** | Option、Result、Trait、所有权、Cargo | ★★★★★ |
| **Go** | 工具链、接口、工程一致性、并发 | ★★★★★ |
| **Odin** | 数据导向设计、显式内存与上下文 | ★★★★ |
| **Roc** | 函数式数据处理、平台与业务逻辑分离 | ★★★ |
| **Kotlin** | 空值安全、扩展函数、数据类 | ★★★★ |
| **Mojo** | 编译期特化、所有权、高性能计算 | ★★★ |
| **Carbon** | 现代系统语言设计、互操作性 | ★★★ |
| **Vale** | 内存安全、引用管理设计探索 | ★★★ |

以上星级表示我对 **NEF 适配程度** 的判断，并不是语言本身的排名。

## 2.2 最值得关注的技术方向

综合这些语言，我认为目前值得 NEF 关注的是以下八个方向：

1. **代数数据类型（ADT）与穷尽检查**
2. **类型化错误处理**
3. **显式所有权与资源管理**
4. **结构化并发**
5. **编译期验证**
6. **语言原生测试体系**
7. **可重复构建与依赖管理**
8. **面向 AI 与自动化工具的机器可读接口**

其中，前四项影响语言本身，后四项决定语言能否真正进入工程实践。

---

# 三、最应该补充的语言核心特性

以下代码均为**建议语法草案**，并非当前 NEF 已经支持的写法。

## 3.1 命名实参（Named Arguments）

**优先级：P0｜实现成本：低至中**

这是我认为目前投入产出比最高的语法扩展之一，也与此前内部评审意见一致。

当前 NEF 已经支持默认参数，但只能从右向左连续省略。

例如：

```nf
method connect(
    host:string,
    port:int = 80,
    timeout:int = 5000,
    retry:int = 3,
    secure:boolean = false
):Connection {
    ...
}
```

目前调用：

```nf
connect("example.com", 80, 10000, 3, true)
```

建议支持：

```nf
connect(
    "example.com",
    timeout:10000,
    secure:true
)
```

优势：

- 避免多个相同类型参数传错顺序。
- 不需要为默认参数反复填充占位值。
- 降低 AI 生成代码时参数对应错误的概率。
- 显著提高 HTTP、文件、进程、自动化 API 的可读性。

建议规则：

- 位置实参必须位于命名实参之前。
- 同一参数不能重复提供。
- 实参按源码出现顺序求值。
- 不引入函数重载。
- 导出函数的可命名参数名称纳入 API 兼容性管理。

**建议优先实现，不需要等待跨平台后端完成。**

---

## 3.2 带数据的枚举（Tagged Union / ADT）

**优先级：P0｜实现成本：高**

这是我认为 NEF 最值得投资的长期语言能力。

目前已有普通枚举及 `switch` 穷尽检查，这是非常好的基础。

下一步应该让枚举成员能够携带不同的数据。

例如：

```nf
enum TaskState {
    Pending
    Running(progress:int)
    Success(output:string)
    Failed(code:int, message:string)
}
```

使用：

```nf
switch (state) {
    case Pending:
        console.print("等待执行")

    case Running(progress):
        console.print(progress)

    case Success(output):
        console.print(output)

    case Failed(code, message):
        console.print(message)
}
```

这将解决当前大量需要通过以下方式表达的问题：

```nf
class TaskState {
    status:int
    progress:int
    output:string
    error_code:int
    error_message:string
}
```

后一种结构能够表示大量不合理的组合，例如任务成功却同时带有失败信息。

带数据的枚举可以让这些非法状态无法构造。

### 为什么特别适合 NEF？

因为 NEF 已经具备：

- 静态类型。
- 枚举。
- 泛型。
- `switch` 穷尽检查。
- 确定性资源释放。

真正需要补充的是：

- 不同分支的数据布局。
- 分支数据绑定。
- 分支对应的释放逻辑。
- 模式绑定时的借用与所有权转移。

这不是简单的语法糖，但它可以成为后续大量能力的基础。

参考：[Gleam Custom Types](https://tour.gleam.run/data-types/custom-types/)

---

## 3.3 Option\<T\> 与 Result\<T,E\>

**优先级：P0｜实现成本：中至高**

建议建立在带数据的枚举之上，而不是分别增加两个特殊的编译器内建类型。

### Option

```nf
enum Option<T> {
    Some(value:T)
    None
}
```

例如：

```nf
method find_user(id:int):Option<User> {
    ...
}
```

### Result

```nf
enum Result<T,E> {
    Ok(value:T)
    Err(error:E)
}
```

例如：

```nf
method read_config(path:string):Result<Config,ConfigError> {
    ...
}
```

调用：

```nf
switch (read_config("app.json")) {
    case Ok(config):
        console.print(config.name)

    case Err(error):
        console.print(error.message)
}
```

### 不建议直接废弃现有异常机制

NEF 已经拥有完整的 `throw / try / catch / finally` 和稳定的错误码体系，没有必要重新推翻。

建议明确三种不同含义：

| 场景 | 推荐机制 |
|---|---|
| 正常情况下可能不存在 | `Option<T>` |
| 可预期、调用方需要处理的失败 | `Result<T,E>` |
| 非正常执行中断、跨层传播的错误 | `throw` |

例如：

- 字典中可能没有某个键：Option。
- 用户输入格式错误：Result。
- 配置文件解析失败：Result。
- 内部资源分配失败：异常。

现有标准库保持兼容，逐步增加新的类型化接口。

参考：[Gleam Results](https://tour.gleam.run/data-types/results/)

---

## 3.4 显式所有权参数（Consuming Parameters）

**优先级：P0｜实现成本：高**

这是我认为以往 NEF 演进建议中，相对容易被低估的能力。

根据当前 `039_functions.md`，用户定义的引用类型参数采用借用方式，不能直接接管后存入字段、容器或作为返回值。

例如，一个用户定义的队列：

```nf
class Queue<T> {
    items:list<T>

    method push(value:T) {
        ...
    }
}
```

当 `T` 是拥有独立资源的对象时，普通参数的借用规则会限制该容器接管对象。

建议增加显式接管参数：

```nf
method push(take value:T) {
    this.items.add(value)
}
```

调用：

```nf
queue.push(take task)
```

调用之后：

```nf
console.print(task)
```

编译器应报告该对象已经被移交。

### 推荐区分三种参数语义

| 写法示意 | 含义 |
|---|---|
| `value:T` | 保持现有借用语义 |
| `take value:T` | 接管所有权 |
| `readonly value:T` | 可选扩展，严格禁止通过参数修改对象 |

这里还有一个当前文档值得改进的问题：

**NEF 所称的“只读借用”，并不完全等于对象不可修改。**

现有参数可以调用方法、就地修改某些内容，但不能取得所有权。因此从长期设计来看，应该明确区分：

- 是否拥有对象。
- 是否允许修改对象。

这是两个独立的维度。

Swift 已经引入了类似的所有权参数机制：

[Swift SE-0377：borrowing and consuming](https://github.com/swiftlang/swift-evolution/blob/main/proposals/0377-parameter-ownership-modifiers.md)

我认为 NEF 不需要照搬 Rust 的复杂生命周期系统，但应该让用户定义的库也能拥有类似内建容器的所有权表达能力。

---

## 3.5 轻量级模式匹配

**优先级：P1｜实现成本：中**

不建议再独立引入一套复杂的 `match` 语法。

NEF 已经有 `switch`，完全可以继续扩展。

建议逐步支持：

```nf
switch (value) {
    case Some(x):
        console.print(x)

    case None:
        console.print("empty")
}
```

以及有限的条件保护：

```nf
switch (result) {
    case Ok(value) if value > 0:
        ...

    case Ok(value):
        ...

    case Err(error):
        ...
}
```

第一阶段仅支持：

- 枚举成员匹配。
- 数据绑定。
- 穷尽检查。
- 不可达分支检查。

暂时不需要复杂的嵌套解构和任意表达式模式。

这样既增加表达能力，又不破坏 NEF 的简洁性。

---

## 3.6 类型安全的字符串插值

**优先级：P1｜实现成本：中**

当前 NEF 的显式转换原则值得保留，但是文本构造存在较多样板代码。

例如：

```nf
console.print(
    "name=" + name +
    ", count=" + number.to_string(count)
)
```

建议支持：

```nf
console.print($"name={name}, count={count}")
```

或者：

```nf
console.print($"elapsed={elapsed:.2}ms")
```

建议约束：

- 仅在字符串插值上下文进行格式化。
- 不改变普通表达式的类型转换规则。
- 格式说明符在编译期检查。
- 初期只支持基础类型与枚举。
- 不允许隐式调用任意用户代码。

这不是普遍引入隐式类型转换，而是一种受限的格式化语法。

对于日志、测试报告、CLI 程序、自动化脚本都非常实用。

---

## 3.7 泛型约束（Generic Constraints）

**优先级：P1｜实现成本：高**

当前 NEF 有一个值得关注的限制：泛型方法体中的部分问题要等到具体实例化时才暴露。

建议支持基于现有接口的最小泛型约束。

例如：

```nf
interface Printable {
    method display():string
}

method print_all<T:Printable>(items:list<T>) {
    for (item:T in items) {
        console.print(item.display())
    }
}
```

优势：

- 提升泛型库错误诊断质量。
- 明确类型参数必须提供什么能力。
- 改善 IDE 补全。
- 使 AI 更容易正确实例化泛型。
- 减少深层实例化后才出现的错误。

不建议一开始引入：

- Rust 式复杂 Trait 系统。
- 高阶类型。
- 关联类型。
- 隐式约束推导。
- 多层条件特化。

先解决最基本的接口约束即可。

这项会改变当前主动不提供泛型约束的设计决定，应当经过单独的语言设计评审。

---

## 3.8 受限闭包与匿名函数

**优先级：P1｜实现成本：中至高**

历史审查已经指出，在实际自动化工程中，缺乏闭包导致了重复代码。

但我不建议 NEF 直接支持完整的捕获型闭包。

可以分三步实现。

### 第一阶段：无捕获匿名函数

```nf
users.sort_by(
    method(a:User, b:User):int {
        return a.id - b.id
    }
)
```

本质上可以降级为编译器生成的具名函数。

### 第二阶段：显式上下文参数

```nf
run_case(context, execute_case)
```

允许统一的回调接口携带上下文，避免隐式捕获。

### 第三阶段：显式移动捕获

```nf
let task:Task = move [config] method() {
    ...
}
```

第三阶段需要先解决所有权、释放时机、函数值布局等问题。

**优先实现无捕获匿名函数，不建议现在支持任意引用捕获。**

---

## 3.9 不可变绑定与只读视图

**优先级：P1｜实现成本：中**

当前示例中的 `let` 可以重新赋值，`const` 则承担常量声明功能。

建议增加运行期不可变绑定：

```nf
let readonly config:Config = load_config()
```

同时考虑不可变视图：

```nf
method analyze(readonly data:list<int>):int {
    ...
}
```

需要区分：

- 变量不能重新绑定。
- 对象内部不能修改。
- 对象不能转移所有权。

对于多线程处理、共享配置、自动化测试上下文，这项能力具有实际价值。

---

## 3.10 新类型与单位安全（Newtype）

**优先级：P1｜实现成本：中**

这是我特别建议 NEF 考虑的一项特色能力。

普通类型别名与独立类型不是一回事。

例如：

```nf
type UserId = int
type OrderId = int
```

如果只是别名，二者仍可能混用。

建议增加独立的零额外存储成本类型：

```nf
newtype UserId = int
newtype OrderId = int

newtype Milliseconds = int
newtype Seconds = int
```

使用：

```nf
method wait(timeout:Milliseconds) {
    ...
}
```

编译器拒绝：

```nf
wait(Seconds(10))
```

必须显式转换。

这对于以下领域尤其有价值：

- 工业自动化。
- 测试仪器。
- 时间与超时。
- 重量、长度、温度。
- 设备编号。
- 协议字段。
- 业务 ID。

NEF 本身强调显式类型，这项功能与其设计哲学非常匹配。

---

# 四、NEF 最应该加强的工程化能力

相比继续增加更多语法，我认为以下能力甚至更加紧迫。

## 4.1 原生测试框架 nf test

**优先级：P0**

这是我建议近期直接立项的功能。

参考 MoonBit、Zig、Go 和 Rust。

建议提供：

```nf
test "sum should return total" {
    let values:list<int> = [1, 2, 3]

    assert.equal(sum(values), 6)
}
```

支持：

```powershell
nf test
nf test tests\math_test.nf
nf test --filter sum
nf test --format json
nf test --fail-fast
```

后续增加：

```powershell
nf test --coverage
nf test --heap-check
nf test --repeat 100
nf test --seed 12345
```

建议覆盖：

| 能力 | 用途 |
|---|---|
| 单元测试 | 函数与类型验证 |
| 参数化测试 | 多组输入 |
| 异常断言 | 检查错误码 |
| 快照测试 | 验证输出结果 |
| 属性测试 | 自动生成输入，验证不变量 |
| 内存检查 | 验证资源释放 |
| JSON 报告 | CI 与 AI 消费 |
| 超时控制 | 防止测试永久阻塞 |
| 测试筛选 | 快速回归 |

### NEF 可以做出自己的特色

目前 NEF 已有堆统计能力。

可以进一步实现：

```nf
test "container releases resources" {
    ...
}
```

测试框架在用例隔离环境中检查资源变化，报告：

```text
PASS container releases resources

Heap retained: 0 bytes
Open handles: 0
Unjoined threads: 0
```

需要区分运行期缓存与真实泄漏，不能简单要求所有程序退出时的堆统计绝对为零。

这能够将 NEF 的所有权优势转化为用户直接能够感知的工程能力。

现有 `test_run` 可以继续承担浏览器测试、步骤记录、截图和业务报告，不必全部内置到编译器中。

参考：

- [MoonBit Testing](https://docs.moonbitlang.com/en/stable/language/tests.html)
- [Zig Language Reference](https://ziglang.org/documentation/master/)

---

## 4.2 项目管理与可重复构建

**优先级：P0**

目前 NEF 的源码包设计有其合理性，不建议直接照搬 npm 或 Cargo 的中央仓库。

但是应该补充项目级能力。

建议：

```powershell
nf init
nf check .
nf build .
nf test .
nf run
nf clean
nf deps
nf tree
nf lock
```

在现有项目清单基础上逐步支持：

```json
{
    "name": "automation",
    "version": "1.0.0",
    "entry": "src/main.nf",
    "compiler": "1.2",
    "dependencies": {
        "web_test": "1.0.0"
    }
}
```

这里是建议结构，不代表现有清单格式。

关键能力包括：

- 工程入口。
- 测试目录。
- 构建配置。
- 编译器版本要求。
- 依赖版本锁定。
- 依赖内容校验。
- 离线构建。
- 工作区多项目管理。

建议遵守：

> 中央包仓库可以没有，但依赖必须能够复现。

---

## 4.3 增量编译与构建缓存

**优先级：P1**

当前源码包在使用时重新参与编译，随着项目规模扩大，完整重编译成本必然成为需要测量的问题。

建议分层考虑：

1. 文件解析缓存。
2. 模块符号表缓存。
3. 类型检查结果缓存。
4. 泛型实例化缓存。
5. 后端代码生成缓存。

尤其应关注：

- 修改一个函数体是否需要重查整个工程。
- 修改私有实现是否影响所有依赖者。
- 公共接口变化是否能准确传播。
- 缓存构建与完整构建的行为是否一致。

已有 LSP 依赖图可以作为设计参考，但编辑器缓存与正式构建缓存应保持独立的正确性边界。

建议先建立 1 万、10 万行规模的工程基准，再决定需要实施到哪一层。

---

## 4.4 原生文档工具与 API 兼容性检查

**优先级：P0/P1**

建议增加：

```powershell
nf doc
nf api
nf api --format json
nf api diff
```

自动提取：

- 导出函数。
- 参数名称与类型。
- 默认参数。
- 返回类型。
- 所有权语义。
- 类型定义。
- 错误信息。
- 文档注释。
- 示例代码。

进一步支持：

```powershell
nf api diff old.nfpack new.nfpack
```

输出：

```text
BREAKING: method send parameter type changed
BREAKING: exported field removed
ADDED: method connect_timeout
```

这对于 NEF 已经做出的 1.x 兼容性承诺非常重要。

同时，官网文档也可以更多地从编译器及标准库定义生成，减少文档与实现不一致的问题。

---

## 4.5 更强的静态分析与所有权可视化

**优先级：P0**

当前已经有 `nf check`、JSON 诊断和部分 lint 能力，下一步应继续增强。

建议增加可选检查：

- 未使用变量。
- 未使用导入。
- 重复条件。
- 不可达代码。
- 忽略重要返回值。
- 无效的错误处理。
- 可疑的对象移动。
- 可能触发运行期借用冲突的位置。
- 高频循环内重复分配。
- 不必要的对象构造。

尤其建议增加所有权解释功能：

```powershell
nf explain 10097
nf check main.nf --ownership
```

在编辑器中展示：

```text
task created here
    ↓
ownership transferred to queue
    ↓
previous binding is no longer valid
```

NEF 的所有权模型是重要卖点，那么就应该让开发者**看得见所有权如何变化**，而不仅仅是在违反规则后得到错误提示。

---

# 五、并发与异步能力应该如何演进？

## 5.1 优先选择结构化并发，而不是直接引入 async/await

当前 NEF 的线程模型非常简洁：

- 移入一个值。
- 执行一个函数。
- 等待并取回一个值。
- 作用域结束时自动等待线程。

这是结构化并发非常好的起点。

建议继续增强：

| 功能 | 优先级 |
|---|---|
| `thread.wait_all` | P0 |
| `thread.wait_any` | P1 |
| 带超时的等待 | P0 |
| 协作式取消 | P1 |
| 线程组 | P1 |
| 有界任务池 | P1 |
| 有界消息通道 | P1 |
| 异步 I/O | P2 |
| `async/await` | P2 |

建议语法示意：

```nf
let group:TaskGroup<Result> = thread.group<Result>()

group.start(run_case, case1)
group.start(run_case, case2)
group.start(run_case, case3)

let results:list<Result> = group.wait_all()
```

配套明确：

- 一个任务失败，其他任务是否取消。
- 取消后资源如何回收。
- 超时之后线程归谁管理。
- 多个错误如何汇总。
- 结果按提交顺序还是完成顺序返回。

不要急于引入复杂的调度器。

参考：[Python TaskGroup](https://docs.python.org/3/library/asyncio-task.html#task-groups)

## 5.2 基于所有权转移的 Channel

我认为这比加入互斥锁更适合 NEF。

```nf
let channel:Channel<Job> = thread.channel<Job>(32)

channel.send(take job)

let item:Job = channel.receive()
```

核心规则：

- 发送即转移所有权。
- 发送后原变量失效。
- 接收方取得唯一所有权。
- 通道关闭时释放尚未取走的数据。
- 默认使用有界缓冲，避免无上限积压。

这样可以继续保留不共享可变业务对象的设计理念。

---

# 六、标准库还应该补充什么？

从现有十五组标准库来看，基础覆盖已经不错，但距离通用工程开发仍存在明显缺口。

## 6.1 第一优先级：直接解决真实工程问题

| 模块 | 建议新增能力 | 优先级 |
|---|---|---|
| `process` | 可执行文件与参数列表分离、超时、环境变量、流式输出 | P0 |
| `file` | 按行读取、流式读取与写入、临时文件、原子替换 | P0 |
| `json` | 强类型序列化、可选字段、字段映射、详细解析结果 | P0 |
| `time` | Duration、单调时钟、日期解析、格式化 | P0 |
| `text` | StringBuilder、格式化、更多 Unicode 支持 | P0 |
| `path` | 规范化、相对路径、扩展名替换 | P1，先核对现有覆盖 |
| `http` | 请求构造器、取消、流式上传 | P1 |
| `regex` | 捕获组、限定次数、替换引用 | P1 |
| `bytes` | 二进制读写器、大小端转换 | P1 |
| `console` | 标准错误输出、终端交互增强 | P1 |

### 特别建议：进程参数列表

当前 `053_process.md` 明确说明调用方需要自行处理完整命令行与引号。

建议增加：

```nf
let result:ProcessResult = process.exec(
    "nf.exe",
    ["check", "my project/main.nf"],
    timeout:30000
)
```

这种接口对于自动化程序比手工拼接命令行可靠得多，也有利于未来 Linux 后端。

参考：[Rust std::process::Command](https://doc.rust-lang.org/std/process/struct.Command.html)

### 特别建议：流式文件处理

在 `run_all.nf` 中，当前报告处理需要先读取整个文件再分割。

未来应该能够写成：

```nf
for (line:string in file.lines(path)) {
    ...
}
```

由运行期逐行读取，避免大文件整体进入内存。

这类功能带来的实际工程收益，很可能高于某些高级语法。

## 6.2 第二优先级：扩展应用领域

建议增加以下标准库或官方维护库：

| 模块 | 用途 |
|---|---|
| `csv` | 数据交换、测试数据 |
| `toml` | 配置文件 |
| `xml` | 工业系统、旧式接口 |
| `yaml` | 工程配置，优先作为外部库 |
| `uuid` | 唯一标识 |
| `random` | 随机数据与可复现测试 |
| `logging` | 结构化日志 |
| `args` | CLI 参数解析 |
| `archive` | ZIP、TAR 文件 |
| `sqlite` | 本地持久化 |
| `serial` | 串口设备通信 |
| `websocket` | 双向通信 |
| `watch` | 文件变化监听 |
| `sched` | 定时任务 |

建议采取两层结构：

- **核心标准库**：稳定、通用、需要运行期或系统支持。
- **官方扩展库**：独立版本、源码分发、按需使用。

不要把所有业务功能都编入编译器。

其中，SQLite、XML、串口通信、日志、CSV 和 WebSocket，对于自动化与工程工具方向尤其值得投资。

---

# 七、NEF 可以形成差异化竞争力的功能

这部分是我认为最值得深入思考的。

如果只是不断补充其他语言已有的功能，NEF 最终可能只是另一门功能相似的小众语言。

应该至少形成两到三个有辨识度的能力。

## 7.1 面向 AI 编程的原生工具协议

**推荐程度：★★★★★**

目前很多语言是在已有生态上增加 AI 工具。NEF 有机会从语言和编译器设计阶段就提供更适合程序自动生成、分析与修复的接口。

但不应该将大模型直接嵌入语言运行期。

建议：

```powershell
nf check main.nf --format json
nf api --format json
nf symbols --format json
nf explain 10097 --format json
nf test --format json
nf lint --format json
```

其中第一项已经具备基础。

未来的诊断协议可以扩展为：

```json
{
    "code": "OWN001",
    "severity": "error",
    "category": "ownership",
    "message": "value has been moved",
    "location": {
        "line": 20,
        "column": 12
    },
    "related": [
        {
            "line": 15,
            "reason": "ownership transferred"
        }
    ],
    "suggestions": [
        {
            "kind": "use_before_move"
        }
    ]
}
```

重点不是输出 JSON，而是提供：

- 稳定的诊断标识。
- 参数和类型信息。
- 所有权变化。
- 关联源代码位置。
- 可验证的修复建议。
- 完整的公共接口描述。
- 可自动执行的测试结果。

最终使工具能够完成：

```text
读取 API
    ↓
生成 NEF 代码
    ↓
静态检查
    ↓
结构化修复
    ↓
执行测试
    ↓
验证资源释放
    ↓
构建独立程序
```

这是 NEF 很有潜力形成差异化的方向。

---

## 7.2 编译期契约（Design by Contract）

**推荐程度：★★★★★**

建议研究受限的函数契约。

例如：

```nf
method divide(a:int, b:int):int
    requires b != 0
{
    return a / b
}
```

或者：

```nf
method get_port():int
    ensures result >= 1 && result <= 65535
{
    ...
}
```

应用场景：

- 输入范围。
- 数组有效索引。
- 设备量程。
- 协议字段长度。
- 超时时间。
- 配置有效性。

建议第一阶段不做通用形式化证明，而是：

1. 编译期可以确定的直接检查。
2. 无法静态确定的按明确契约策略在运行期检查。
3. 测试工具根据契约生成边界输入。
4. 文档工具自动输出前置条件和后置条件。

这能同时服务于人工开发和 AI 生成代码。

---

## 7.3 内建资源泄漏验证

**推荐程度：★★★★★**

NEF 的所有权模型不应只管理堆对象，还应该逐步覆盖系统资源。

例如：

- 文件句柄。
- 网络连接。
- HTTP 流。
- 子进程。
- 线程。
- 临时目录。
- 用户定义资源。

建议：

```powershell
nf run app.nf --resource-check
```

输出：

```text
Resource summary
----------------
Heap objects:       0
Files:              0
Sockets:            0
HTTP streams:       0
Processes:          0
Threads:            0
```

更进一步，可以研究用户定义的确定性资源清理机制。

例如：

```nf
class Connection {
    ...

    drop {
        ...
    }
}
```

但必须明确：

- 清理只执行一次。
- 移动后原位置不执行清理。
- 异常展开时依然执行。
- 清理期间不能再次移交正在销毁的对象。
- 清理失败的处理方式有明确规定。

这项功能的价值在于，将 NEF 从“无 GC 的语言”进一步发展为“资源生命周期明确的语言”。

---

## 7.4 可验证的程序能力声明

**推荐程度：★★★★**

未来如果 NEF 重点面向 AI 生成代码和自动化执行，可以考虑能力声明：

```nf
capabilities {
    file.read
    file.write
    process.start
    network.http
}
```

编译器能够报告程序需要哪些系统能力：

```powershell
nf capabilities app.nf
```

例如：

```text
Filesystem read:  required
Filesystem write: required
Network:          not required
Process creation: required
```

可以逐步分为：

1. 静态能力分析。
2. 工程策略检查。
3. 运行期权限约束。
4. 操作系统级隔离。

必须注意，**静态能力声明不是安全沙箱**，真正执行不可信代码仍然需要操作系统提供隔离。

这项能力可以成为未来受控自动化执行的重要基础。

---

## 7.5 类型驱动的数据序列化

**推荐程度：★★★★★**

目前已有强类型 JSON 反序列化能力，可以继续扩大。

例如：

```nf
struct Config {
    host:string
    port:int
    timeout:int
}
```

建议支持：

```nf
let config:Config = json.decode<Config>(text)

let output:string = json.encode<Config>(config)
```

进一步支持：

```nf
let schema:string = json.schema<Config>()
```

自动生成对应的数据结构描述。

这可以直接服务于：

- API 输入输出。
- 配置文件。
- 测试数据。
- AI 结构化输出。
- 自动生成接口文档。
- 数据合法性检查。

建议优先采用编译器根据已知类型生成专用代码，而不是引入完整的运行期反射系统。

---

# 八、跨平台与生态发展

## 8.1 Linux x64 仍然是战略级优先事项

我赞同此前内部审查中对 Linux 后端重要性的判断。

如果 NEF 长期仅支持 Windows，将明显限制：

- Linux 服务器部署。
- Docker 容器。
- CI/CD。
- 云端自动化。
- 大量开源开发者的使用。
- AI Agent 的执行环境。

建议平台顺序：

| 平台 | 建议优先级 |
|---|---|
| Windows x64 | 持续维护 |
| Linux x64 | P0 |
| Windows ARM64 | P2 |
| Linux ARM64 | P2 |
| WebAssembly / WASI | P2 |
| macOS ARM64 | P3 |

但 Linux 不应只是增加 ELF 文件输出。

必须同步覆盖：

- 系统 ABI。
- 文件路径。
- 进程执行。
- 时间。
- 线程。
- 网络。
- HTTP。
- 错误码映射。
- 调试能力。
- 标准库行为一致性。

建议首先建立跨平台行为测试集，以相同 NEF 源程序在不同平台获得符合规范的结果为目标。

## 8.2 外部库互操作（FFI）

**优先级：P1/P2**

如果完全依靠 NEF 自身重新实现所有库，生态成长速度会受到限制。

建议支持受控的 C ABI 互操作。

优先考虑：

- 调用已有本机库。
- 导出标准调用约定的函数。
- 明确内存由谁申请、由谁释放。
- 明确字符串和字节数据的生命周期。
- 不让普通 NEF 程序默认暴露裸指针操作。

原生互操作可以解锁数据库、设备 SDK、工业通信和已有工程库。

但它会改变默认独立部署的性质，因此应设计为显式启用的扩展能力，而不是默认依赖。

---

# 九、哪些热门特性暂时不建议加入？

不是所有热门特性都适合 NEF。

| 特性 | 建议 | 原因 |
|---|---|---|
| GC | 不引入 | 破坏核心定位 |
| 全局类型推断 | 不引入 | 与显式类型原则冲突 |
| 隐式类型转换 | 不引入 | 增加隐藏行为 |
| 运算符重载 | 暂不引入 | 增加阅读和分析成本 |
| 多重继承 | 不引入 | 类型和资源生命周期复杂 |
| 任意宏系统 | 不引入 | 增加语法与工具链复杂性 |
| 完整运行期反射 | 暂缓 | 影响产物体积与静态可分析性 |
| Rust 式完整生命周期系统 | 不引入 | 会改变 NEF 的易用性定位 |
| 任意捕获闭包 | 暂缓 | 所有权与生命周期复杂 |
| 完整 async/await | 暂缓 | 应先建立结构化并发 |
| 内建 GUI 框架 | 外部库 | 不属于语言核心 |
| 内建 AI 模型调用语法 | 不引入 | 模型和供应商变化过快 |
| GPU 张量计算 | 暂缓 | 偏离当前应用方向 |
| 中央包管理平台 | 暂缓 | 维护成本高，可先完善离线生态 |

**NEF 应该学习其他语言解决问题的方法，而不是复制其他语言的全部语法。**

---

# 十、建议的功能优先级总表

综合必要性、收益、现有基础和实现成本，我建议按照以下顺序安排。

| 排名 | 功能 | 优先级 | 实现成本 | 主要收益 |
|---:|---|---|---|---|
| 1 | Linux x64 | P0 | 极高 | 扩大应用范围 |
| 2 | nf test | P0 | 中 | 工程质量 |
| 3 | 命名实参 | P0 | 低至中 | 可读性 |
| 4 | 显式所有权接管参数 | P0 | 高 | 用户库表达能力 |
| 5 | 项目级构建与依赖锁定 | P0 | 中 | 工程管理 |
| 6 | 带数据枚举与穷尽匹配 | P0 | 高 | 类型表达能力 |
| 7 | Option / Result | P0 | 中至高 | 错误与空值安全 |
| 8 | 进程参数、超时、流式 I/O | P0 | 中 | 自动化能力 |
| 9 | API 描述与结构化诊断 | P0 | 中 | AI 与工程工具 |
| 10 | 所有权可视化及资源检查 | P0 | 中至高 | 核心差异化 |
| 11 | 字符串插值 | P1 | 中 | 开发效率 |
| 12 | JSON 双向强类型转换 | P1 | 中 | 数据工程 |
| 13 | 泛型接口约束 | P1 | 高 | 库开发 |
| 14 | 结构化并发 | P1 | 高 | 并发可靠性 |
| 15 | 无捕获匿名函数 | P1 | 中 | 减少重复代码 |
| 16 | Newtype | P1 | 中 | 领域类型安全 |
| 17 | 增量编译 | P1 | 高 | 大型工程 |
| 18 | 编译期契约 | P1 | 高 | 正确性验证 |
| 19 | 用户定义资源清理 | P1 | 高 | 资源管理 |
| 20 | FFI | P1/P2 | 高 | 生态扩展 |
| 21 | Channel | P1/P2 | 高 | 并发通信 |
| 22 | 能力声明与受控执行 | P2 | 高 | 自动化执行 |
| 23 | WASI | P2 | 极高 | 可移植执行 |

P0 表示战略上应优先解决，不代表全部功能必须在同一个版本完成。

---

# 十一、建议的版本演进路线

以下是我的建议，不是当前项目已确定的发版计划。

## v1.1 —— 平台与工程基础

**目标：让 NEF 能够进入更多实际开发环境。**

- Linux x64 后端及必要运行期。
- Windows 与 Linux 行为一致性测试。
- 已有 JSON 诊断、LSP、DAP 能力稳定化。
- `nf test` 基础版本。
- 工程级检查与构建。
- 进程参数列表与超时。
- 文件流式读取。
- 命名实参。

Linux 后端可以独立作为主线推进，不必让所有语言小改进等待它完成。

## v1.2 —— 类型表达与错误处理

**目标：减少不合理状态与重复代码。**

- 显式所有权接管参数。
- 带数据枚举。
- 扩展 `switch`。
- Option。
- Result。
- 字符串插值。
- JSON 双向类型转换。
- 标准库可选的新错误处理接口。

## v1.3 —— 库开发与工程规模

**目标：让用户能够开发高质量的第三方库。**

- 泛型约束。
- 无捕获匿名函数。
- Newtype。
- 不可变绑定。
- API 自动文档。
- API 兼容性检查。
- 依赖锁定。
- 增量编译。
- 测试覆盖率与资源检查。

## v1.4 —— 并发与资源管理

**目标：可靠地运行复杂自动化任务。**

- 结构化并发。
- 等待多个任务。
- 协作式取消。
- 有界任务池。
- Channel。
- 用户定义资源清理。
- 运行期资源统计。

## v2.0 —— 需要重新审视兼容性的能力

- 更严格的空值安全。
- 所有权语义调整。
- 更完整的错误类型体系。
- 编译期契约。
- 能力与权限模型。
- 必要的语法一致性调整。

并不是所有新功能都需要等到 2.0。根据现有兼容承诺，增加关键字、保留类型名和改变检查规则时，需要特别注意旧程序是否会因此失效。能通过上下文关键字、新接口和显式启用解决的，仍然可以在 1.x 中交付。

---

# 十二、最终建议

如果只能选择 **五项语言特性**，我会选择：

1. **显式所有权接管参数。**
2. **带数据枚举与模式匹配。**
3. **Option 与 Result。**
4. **命名实参。**
5. **Newtype 独立类型。**

如果只能选择 **五项工程能力**，我会选择：

1. **Linux 原生支持。**
2. **nf test 原生测试体系。**
3. **项目管理与可重复构建。**
4. **结构化 API、诊断与所有权解释。**
5. **资源生命周期验证。**

如果要选择 **三个能够成为 NEF 独特卖点的发展方向**，我会选择：

- **简单、明确、可视化的无 GC 所有权系统。**
- **面向 AI 生成、静态审查和自动验证的编译工具链。**
- **面向自动化与工程应用的原生、低依赖、确定性执行环境。**

我认为 NEF 最值得努力的方向，不是成为缩小版的 Rust，也不是成为能够生成 EXE 的 Python。

而是：

> **让开发者能够像编写自动化脚本一样快速地编写具有静态类型、明确所有权、可验证资源生命周期的原生程序。**

这比单纯增加几十种新语法，更有机会形成 NEF 自己的技术定位。

本次仅进行了审查、调研和设计建议，未修改项目文件。