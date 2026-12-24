# NEF 阶段 2 技术规格卡（`#7` 单一 `take` 所有权 / `#8` 带数据枚举与扩展 `switch`）

- **文档日期**：2026-12-24
- **对应评审文档**：[Nef_Analysis_1122_Neon.md](./Nef_Analysis_1122_Neon.md) 第 5.2 节 `#7`、`#8`
- **发布定位**：
  - `#7` 为**受控破坏性语言核心升级**（已拍板接受不兼容，用于统一所有权模型、消除双标与隐式置空）。
  - `#8` 为**增量语言特性**（复用 `enum`/`switch`/`case`，0 新关键字，兼容既有纯整数枚举与 JSON 行为）。
- **通用约束**：
  1. 硬关键字规模维持 35 个不变；`take` 仅作为**上下文关键字**（与既有 `from`/`case` 同级），不全局占用标识符，不引入 `revive`、`readonly`、`drop`、`move` 等修饰词。
  2. 不引入新的第三方 Go 依赖；Go 代码注释与错误文案保持全英文。
  3. 不将 `Option` / `Result` 塞进 `Reserved` 保留名，也不强推标准库替换现有 `null` + `throw` 错误模型。
  4. `nf check --format json`（见 [v1.1_specs.md](./v1.1_specs.md)）协议 Schema 保持冻结不变；`#7` / `#8` 新增编译错误一律通过既有 `stage: "check"` / `stage: "parse"` 输出。
- **验证环境约束（重要）**：
  - 当前开发机为**公司电脑，无法生成或运行临时 NEF `.exe` 做端到端测试**。
  - 本机验证聚焦于**不产出/不执行 `.exe` 的包级单测与 IR 结构断言**（例如 `go test ./internal/lexer ./internal/parser ./internal/ast ./internal/check ./internal/ls ./internal/ir`，以及针对 `lower` 输出 IR 的非执行单测——只检查移交置空、临时槽位、按 `tag` 销毁分支等 IR 指令结构，不链接、不运行 `.exe`）。
  - 涉及 `lower` 端到端 `.exe` 执行、`NEF_HEAP=1` 堆泄漏验证、多线程真实运行、JSON 往返及异常展开运行期验证的用例，统一收口到下方的 **独立任务卡 `#V`（CI / 非受限开发机集中验收）** 执行。

---

## 规格卡 `#7`：单一 `take` 所有权模型

### 1. 核心原则（已冻结）

- **唯一二分法**：
  - **不写 `take` = 借用**（临时使用，可读、可就地修改内部状态；不能存进字段/容器、不能返回、不能移交给线程；绝不使原变量失效或把原字段置空）。
  - **写了 `take` = 移交**（连释放责任一起交出；调用处与声明处均显式写 `take`；移交后**原变量编译期立刻失效**，**原字段运行期置 `null`**）。
- **形式全统一（决策 `1A` / `2A` / `3A`）**：
  - **1A（具名变量传给 `take` 参数一律失效）**：只要参数位声明了 `take`，无论 `x` 是 `int`、`string`、`struct`、`class`、容器、`Bytes` 还是系统句柄，调用处具名变量均须写 `take x`，且移交后再次读取 `x` **一律编译报错**。底层表示对用户透明（值类型高效拷贝、`string` 原子引用计数、独占对象零拷贝指针移交）。
  - **2A（构造函数具名字段保存必写 `take`）**：`new Holder(job: take j)` 必写 `take`；兼容阶段 1 `#5` 的部分按名初始化规则（未传字段仍取默认值）。
  - **3A（独占对象 `let` 赋值必写 `take`）**：独占类型变量赋值统一写 `let b:Job = take a`（与字段移出 `let c = take o.child` 一致）；**值类型与 `string`** 的 `let` 赋值和字段读取保持拷贝/共享语义（`let y = x`、`let n = o.count` 合法且不置空，因值类型字段无 `null` 状态）。
- **字面量与临时表达式免写 `take`**：`42`、`"hello"`、`new Job()`、`make_job()`、`a + b` 等无名右值本身没有“原变量/原字段”，无需写 `take`。
- **无“复活”关键字**：
  - 换新值直接重新赋值：`a = new Job()`（使 `a` 恢复有效）。
  - 拿回旧值直接用 `take`：`a = take b`（`b` 失效，`a` 恢复有效）。
  - 需要两份独立可变对象时，显式使用拷贝/克隆函数。

### 2. 语法与上下文关键字规则

`take` 仅在以下语法位置识别为语义标记，不阻止 `let take = 1` 等既有标识符：

1. **参数声明**：
   - `fn enqueue(take job:Job)`
   - `method push(take item:T)`
   - `interface Sink { method put(take x:Job) }`
   - 函数类型：`fn(take Job) -> int`
2. **调用实参（含命名实参组合）**：
   - 位置实参：`enqueue(take job)`、`thread.start(worker, take job)`
   - 命名实参（阶段 1 `#3` 兼容）：`enqueue(job: take j)`、`new Holder(job: take j)`（固定顺序为 `name: take expr`）
3. **独占对象移出表达式**：
   - `let b:Job = take a`
   - `let c:Job = take o.child`（支持多级路径 `take o.a.b`）
   - `return take o.child`（局部变量 `return x` 函数即将退出，免写 `take`）
4. **控制流解构移出（与 `#8` 对接）**：
   - `case Ok(take d):`

### 3. 五个核心边界与安全规则（已冻结）

| 编号 | 边界场景 | 冻结规则 |
| :---: | :--- | :--- |
| **B1** | 同一对象借用与接管冲突 | 同一调用内（按源码顺序检查），若对象路径及其祖先/子路径同时出现借用与 `take`（如 `f(x, take x)`、`f(x.a, take x)`、`f(take x, x.a)`、`q.push(take q)`），**编译期一律报错**。 |
| **B2** | 后续实参求值抛错时的释放归属 | 如 `f(take a, boom())`：`take a` 求值完成后 `a` 立即从源变量/字段移出（源变量失效、源字段置 `null`）并暂存于调用方临时托管槽位；若 `boom()` 抛错，由**调用方异常展开**释放该临时槽位（恰好释放 1 次）。 |
| **B3** | 被调方保存前抛错的释放归属 | 如 `fn store(take a:Job) { boom(); this.x = take a }`：调用点完成传参后所有权即归被调方帧；若 `boom()` 抛错，由**被调方帧退出**释放 `a`（调用方不再负责）。 |
| **B4** | 存入容器后抛错防重复释放 | 如 `items.add(take a)`：任何时刻不得存在“容器槽位与源槽位同时持有同一独占指针”。实现必须遵循“先扩容确保成功再写入并清源槽位”或“先置空源槽位移入临时再扩容”。 |
| **B5** | 接口 / 泛型 / `fn` 函数值 / 线程签名 | `take` 是函数/方法签名的一部分，**严格匹配**（不允许隐式互转）；泛型参数 `T` 支持 `take item:T`；**删除** [thread.go](../../compiler/internal/check/thread.go) 中的 `noteThreadEntries` 全程序预扫描，线程入口必须显式声明 `fn worker(take x:T) -> R` 并以 `thread.start(worker, take x)` 调用。 |

### 4. 控制流数据流与标准库划界

- **控制流合流检查**：
  - `if cond { consume(take x) }; use(x)` → 编译报错（某分支已移交）。
  - `while cond { consume(take x) }` → 编译报错（循环内重复移交外部变量）。
  - `try { consume(take x) } finally { use(x) }` → 编译报错（`finally` 中 `x` 可能已移交）。
  - 重新赋值可恢复有效性：`consume(take x); x = new Job(); use(x)` → 合法。
- **标准库划界原则**：
  - **标 `take`**：会长期持有或转交参数所有权的入口，如 `list.add`、`list.insert`、`dict.set`、`thread.start` 等。
  - **不标 `take`**：仅借用读取或原地修改的入口，如 `console.print`、`length`、`string.*`、`json.to_string`、`dict.get(k)`、排序/遍历回调等。

### 5. 文件白名单（按模块划分）

- **前端语法与 AST**：
  - `compiler/internal/ast/ast.go`、`compiler/internal/ast/clone.go`
  - `compiler/internal/parser/parser.go`
- **语义检查与所有权分析（依托阶段 1 `#6` 的 `OwnershipPlan`）**：
  - `compiler/internal/check/check.go`（扩展 `OwnershipPlan`，移除第 686 行 `c.noteThreadEntries(order)` 调用）
  - `compiler/internal/check/expr.go`、`compiler/internal/check/stmt.go`、`compiler/internal/check/def.go`、`compiler/internal/check/generic.go`、`compiler/internal/check/writes.go`（同步 `ParamBorrow` 剪枝规则，排除 `take` 参数）
  - `compiler/internal/check/thread.go`（删除 `noteThreadEntries`）
- **Lower / 运行时**：
  - `compiler/internal/lower/lower.go`
  - `compiler/internal/ir/ir.go`（仅在需要表达移交/临时槽位语义时最小扩展）
- **语言服务与文档**：
  - `compiler/internal/ls/`（`signature.go`、`complete.go`、`formatting.go`、`decl.go`、`diagnostic.go`）
  - `site/reference/` 与受影响标准库文档

### 6. 验收测试矩阵

| 用例 | 类别 | 预期结果 | 本机可测 |
| :--- | :---: | :--- | :---: |
| `let take = 1`（上下文关键字不冲突） | 正例 | 编译通过 | 是（`parser`/`check`） |
| `fn f(take j:Job)`，调用 `f(take x)` 后再读 `x` | 反例 | 编译错误（use after move） | 是（`check`） |
| 调用 `f(x)`（漏写 `take`） / 借用函数写 `f(take x)`（多写 `take`） | 反例 | 编译错误 | 是（`check`） |
| `let n:int = 10; nums.add(take n); console.print(n)` | 反例 | 编译错误（`1A`） | 是（`check`） |
| `nums.add(10); names.add("hi"); jobs.add(new Job())` | 正例 | 编译通过（临时值免写 `take`） | 是（`check`） |
| `f(x, take x)` / `f(x.a, take x)` / `q.push(take q)` | 反例 | 编译错误（`B1`） | 是（`check`） |
| `let y = o.child`（独占字段未写 `take`） | 反例 | 编译错误 | 是（`check`） |
| `let y = take o.child` | 正例 | 编译通过，`o.child` 置 `null` | 语法/检查本机；运行需 CI |
| `let b:Job = take a` / `let h = new Holder(job: take j)` | 正例 | 编译通过（`2A`/`3A`） | 是（`check`） |
| `let n = o.count; o.count = n + 1` | 正例 | 编译通过（值类型字段读不置空） | 是（`check`） |
| `f(job: take j)`（命名实参 + `take`） | 正例 | 编译通过，LSP 签名显示 `take` | 是（`parser`/`check`/`ls`） |
| `if c { f(take x) }; use(x)` / `while c { f(take x) }` | 反例 | 编译错误（数据流合流） | 是（`check`） |
| `f(take x); x = new Job(); use(x)` | 正例 | 编译通过（重赋值恢复） | 是（`check`） |
| `thread.start(worker, take job)`，`worker` 漏写 `take` | 反例 | 编译错误（无预扫描） | 是（`check`） |
| 接口方法 / `fn` 函数值 `take` 位不一致 | 反例 | 编译错误（`B5`） | 是（`check`） |
| `f(take a, boom())` | 异常 | 抛错，`NEF_HEAP=1` 释放恰好 1 次（`B2`） | 需 CI / 非受限机 |
| `fn store(take a:Job) { boom(); this.x = take a }` | 异常 | 抛错，`NEF_HEAP=1` 释放恰好 1 次（`B3`） | 需 CI / 非受限机 |
| 容器写入扩容失败抛错 | 异常 | 无双释放、无泄漏（`B4`） | 需 CI / 非受限机 |

---

## 规格卡 `#8`：带数据枚举与扩展 `switch`

### 1. 语法与兼容规则（0 新关键字）

复用既有 `enum`、`switch`、`case`：

```nf
enum TaskState {
    Pending
    Running(progress:int)
    Success(output:string)
    Failed(code:int, message:string)
}

enum Option<T> {
    None
    Some(value:T)
}
```

- **与旧纯整数枚举兼容**：
  - 若所有分支均无载荷（允许 `= 整数`），保持既有纯整数 `enum` 语义与 JSON 编解码行为不变。
  - 带载荷枚举（至少有一个分支带字段列表）**不允许**给分支写 `= 整数`。
- **禁止保留字段名 `tag`**：因为采用扁平 JSON 格式，带载荷枚举的任意分支字段名均不能为 `tag`（编译期报错）。
- **直接递归值包含**：首版禁止枚举直接按值包含自身（间接通过容器/引用按既有 `layout.go` 规则处理）。

### 2. 核心语义规则（已冻结）

| 领域 | 冻结规则 |
| :--- | :--- |
| **构造表达式** | 无载荷分支 `TaskState.Pending`；带载荷分支 `TaskState.Failed(code: 500, message: "timeout")`（支持按名/位置参数，若传具名变量遵循 `#7` `take` 规则）。 |
| **`switch` 解构与 `#7` 对接** | `case Failed(code, msg):` 默认借用，不破坏原枚举变量；**支持 `case Success(take out):` 显式取走分支载荷资源**（移出后按 `#7` 规则处理源变量/槽位）。 |
| **穷尽性与死分支** | 1. 未覆盖所有分支且无 `default` → **编译报错**（指出缺失分支名）；<br>2. 重复匹配同一分支 → **编译报错**；<br>3. 已覆盖全部分支后仍有 `default`，或 `default` 后仍有 `case` → **编译报错**。 |
| **销毁与异常展开** | 在 [desc.go](../../compiler/internal/lower/desc.go) 与 [destroy.go](../../compiler/internal/lower/destroy.go) 中按当前判别标签（`tag`）精确释放活跃分支持有的资源；覆盖赋值、提前返回和异常展开时必须先销毁旧分支再写入新分支。 |
| **JSON 扁平格式** | - 无载荷：`{"tag": "Pending"}`<br>- 带载荷：`{"tag": "Failed", "code": 500, "message": "timeout"}`<br>- `json.to_value<T>` 严格校验：遇到未知 `tag`、缺失必填字段、字段类型不匹配、非对象根值或未声明多余字段时**一律报错拒绝**。<br>- 旧纯整数 `enum` 在 [jsonread.go](../../compiler/internal/lower/jsonread.go) 既有行为保持不变。 |

### 3. 文件白名单

- **前端语法与 AST**：
  - `compiler/internal/ast/ast.go`、`compiler/internal/ast/clone.go`
  - `compiler/internal/parser/parser.go`
- **语义检查与布局**：
  - `compiler/internal/check/def.go`、`compiler/internal/check/layout.go`、`compiler/internal/check/generic.go`、`compiler/internal/check/expr.go`、`compiler/internal/check/stmt.go`
- **Lower / 销毁 / 描述符 / JSON**：
  - `compiler/internal/lower/lower.go`
  - `compiler/internal/lower/desc.go`、`compiler/internal/lower/destroy.go`
  - `compiler/internal/lower/jsonread.go`、`compiler/internal/lower/jsonwrite.go`
- **语言服务与文档**：
  - `compiler/internal/ls/`（补全、诊断、定义跳转、格式化）
  - `site/reference/` 与 `site/stdlib/056_json.md`

### 4. 验收测试矩阵

| 用例 | 类别 | 预期结果 | 本机可测 |
| :--- | :---: | :--- | :---: |
| 带数据枚举分支字段名为 `tag` | 反例 | 编译错误 | 是（`check`） |
| 混合带载荷分支与 `= 整数` | 反例 | 编译错误 | 是（`parser`/`check`） |
| `switch` 漏写分支且无 `default` | 反例 | 编译错误（列出缺失分支） | 是（`check`） |
| `switch` 重复 `case` 或全覆盖后冗余 `default` | 反例 | 编译错误 | 是（`check`） |
| `case Failed(code, msg):` 作用域隔离 | 正例 | 分支内可读，分支外编译报错 | 是（`check`） |
| `case Ok(take d):` 解构移出资源 | 正例 | 编译通过，与 `#7` 规则一致 | 语法/检查本机；运行需 CI |
| 泛型枚举 `Option<T>` / `Result<T, E>` 实例化与解构 | 正例 | 编译与运行通过 | 语法/检查本机；运行需 CI |
| 覆盖赋值持资源的带数据枚举变量 | 内存 | 旧分支立即释放，`NEF_HEAP=1` 零泄漏 | 需 CI / 非受限机 |
| `json.to_string` ↔ `json.to_value` 往返一致 | JSON | 扁平格式完全一致 | 需 CI / 非受限机 |
| `json.to_value` 传入未知 `tag` / 缺字段 / 类型错 / 多余字段 | JSON | 抛错拒绝 | 需 CI / 非受限机 |
| 旧纯整数 `enum` 既有单测与 JSON 行为 | 回归 | 全部通过，零变化 | 视测试类型而定 |

---

## 规格卡 `#V`：CI / 非受限开发机 E2E 与 `NEF_HEAP=1` 集中验收

> **定位**：本卡为 `#7` 与 `#8` 代码及前端/IR 单测全部在本机通过后，在**允许编译并运行临时 `.exe` 的非受限开发机或 CI** 上执行的独立收尾任务卡。

### 1. 准入条件
- `#7` 切片 1–5 与 `#8` 切片 1–4 均已合入同一工作分支。
- 本机无 `.exe` 单测全部通过：`go test ./internal/lexer ./internal/parser ./internal/ast ./internal/check ./internal/ls ./internal/ir`。
- `#7` / `#8` 对应的 e2e 用例与 IR 结构断言用例均已随实现提交。

### 2. 集中验收清单（按排查优先级顺序）

#### 2.1 `#7` 单一 `take` 运行期验收
1. **字段移出置 `null`**：`let y = take o.child` 后 `o.child == null` 为 `true`；`let y = take o.child` 后再次访问 `o.child.v` 触发预期运行期错误。
2. **`B2` 后续实参抛错释放**：`f(take a, boom())` 在 `boom()` 抛错时，`NEF_HEAP=1` 统计确认 `a` 恰好释放 1 次，零泄漏、零双释放。
3. **`B3` 被调方保存前抛错释放**：`fn store(take a:Job) { boom(); this.x = take a }` 抛错退出时，`NEF_HEAP=1` 统计确认 `a` 恰好释放 1 次。
4. **`B4` 容器写入抛错防双释放**：`items.add(take a)`、`dict.set(take k, take v)` 扩容/失败路径下无双释放、无泄漏。
5. **`thread.start(worker, take job)`**：跨线程移交后工作线程正常持有与释放，`NEF_HEAP=1` 归零。
6. **存量 `lower` e2e 迁移与回归**：迁移既有字段移出（`fieldmove_e2e_test.go`）、借用（`paramborrow_e2e_test.go`）、线程（`thread_e2e_test.go`）、容器写入相关 e2e 用例并全量跑通。

#### 2.2 `#8` 带数据枚举与 `switch` 运行期验收
1. **按 `tag` 精确销毁**：覆盖赋值持资源的带数据枚举变量时，旧分支资源立即释放，新分支正常持有；`NEF_HEAP=1` 零泄漏。
2. **提前返回与异常展开**：函数内持有带数据枚举时，正常 `return` 与中途 `throw` 均恰好释放活跃分支资源 1 次。
3. **`case Ok(take d):` 解构移出**：移出后新变量正常持有、原枚举对应槽位不发生双释放。
4. **泛型枚举**：`Option<T>` / `Result<T, E>` 分别用值类型、`string`、`class` 实例化并完成 `switch` 解构。
5. **扁平 JSON 严格校验**：
   - `json.to_string` ↔ `json.to_value<T>` 往返完全一致；
   - 非法输入（未知 `tag`、缺必填字段、字段类型不匹配、非对象根值、多余未声明字段）均抛错拒绝；
   - 旧纯整数 `enum` 既有 JSON 用例全部零回归通过。

### 3. 执行命令参考（非受限开发机 / CI）
```powershell
# 1. 先跑新增与强相关 e2e 用例
go test ./compiler/internal/lower -run "TestFieldMove|TestParamBorrow|TestThread|TestTake|TestTaggedEnum|TestJson" -count=1

# 2. 全量 lower + 堆压力回归
go test ./compiler/internal/lower -count=1
go test ./compiler/internal/runtime -run TestHeap -count=1

# 3. 如有 NEF_HEAP=1 独立脚本/示例，核对退出时分配计数归零
```

### 4. 完成标准
- 以上 `#7`、`#8` 清单全部通过；
- `lower` 全量 e2e 测试通过，存量迁移用例无遗留跳过；
- 所有涉及 `NEF_HEAP=1` 的用例在正常退出与异常展开路径下均无泄漏、无双释放。

---

## 推荐实施切片顺序（适配全 AI 开发与公司机约束）

按 **`#7` → `#8` → `#V`** 串行推进；本机完成 `#7`/`#8` 每个切片后仅跑不生成 `.exe` 的 Go 单测（含 `lower` 输出的 IR 结构断言单测），真 `.exe` 运行期与堆泄漏测试全部归入 `#V` 验收：

1. **`#7` 切片 1**：`ast` + `parser` 支持 `take` 上下文关键字（参数、调用、`name: take expr`、`take o.i`、`let b = take a`）→ 跑 `go test ./internal/lexer ./internal/parser ./internal/ast`。
2. **`#7` 切片 2**：`check` 扩展 `OwnershipPlan`，实现 `1A`/`2A`/`3A`、`B1`/`B5`、控制流合流检查，更新 `writes.go` 的 `ParamBorrow` 剪枝 → 跑 `go test ./internal/check`。
3. **`#7` 切片 3**：删除 [thread.go](../../compiler/internal/check/thread.go) 中的 `noteThreadEntries` 并统一 `thread.start` 与标准库 `take` 签名；批量迁移 `check`/`ls` 存量测试。
4. **`#7` 切片 4**：`lower` / `ir` 落实 `B2`/`B3`/`B4` 异常释放语义与字段移出置 `null`；**同步补齐不产出 `.exe` 的 IR 结构断言单测**（校验移交置空、临时槽位与异常释放路径）并写好 e2e 用例供 `#V` 执行。
5. **`#7` 切片 5**：同步 `compiler/internal/ls/`（签名提示/补全/格式化）与相关规范文档 → 跑 `go test ./internal/ls`。
6. **`#8` 切片 1**：`ast` + `parser` 支持带载荷 `enum` 与 `case Variant(take x, y):` 解构 → 跑 `go test ./internal/parser ./internal/ast`。
7. **`#8` 切片 2**：`check` 实现布局、泛型枚举、禁 `tag` 字段名、`switch` 穷尽与死分支检查、与 `#7` 对接的 `take` 解构 → 跑 `go test ./internal/check`。
8. **`#8` 切片 3**：`lower`（`desc.go`、`destroy.go`、`jsonread.go`、`jsonwrite.go`）支持按 `tag` 精确销毁与扁平 JSON 严格校验；**同步补齐不产出 `.exe` 的 IR 结构断言单测**（校验按 `tag` 分支销毁指令与 JSON 校验分支）并写好 e2e 用例供 `#V` 执行。
9. **`#8` 切片 4**：同步 `compiler/internal/ls/` 与规范文档 → 跑 `go test ./internal/ls`。
10. **`#V`（独立任务卡）**：切换至 CI / 非受限开发机，按规格卡 `#V` 跑完 e2e、`NEF_HEAP=1` 堆泄漏与存量迁移回归并收敛缺陷。
