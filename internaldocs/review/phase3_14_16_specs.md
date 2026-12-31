# NEF `#14` 与 `#16`（不含 FFI）设计规格卡

- **文档日期**：2026-12-25
- **对应评审文档**：[Nef_Analysis_1122_Neon.md](./Nef_Analysis_1122_Neon.md) 第 4.3 节、第 4.5 节、第 5.2 节 `#14` 与 `#16`
- **范围说明**：本文档冻结 `#14`（JSON 字段映射、可选字段、严格枚举、Schema 导出）与 `#16` 的**增量编译**部分。**FFI 原型明确剔除，不在本期范围内。**
- **落地环境定位（2026-12-25 当时基线）**：当时本机受限于无法运行临时编译的 `nef.exe`，本期开发与验证以**离线闭环 + Go 包级单测 / IR 结构断言**为主；真 `.exe` 往返 E2E 回归与大工程耗时基准并入非受限机 / CI 任务。这两项现已完成，见 `release/v1.1.0/RELEASE.md`。
- **当前状态（2026-12-25）**：**`#14` 与 `#16`（增量编译部分）均已实现并通过 GitHub Actions `windows-latest`（`.github/workflows/ci.yml`）全绿验收**（含 `#14` 4 条真 `.exe` JSON 往返/严格枚举/Schema E2E 与 `#16` 21 模块冷热对比与产物一致性校验）；[056_json.md](../../site/stdlib/056_json.md) 与 [Nef_Analysis_1122_Neon.md](./Nef_Analysis_1122_Neon.md) 已同步更新。

---

## 一、`#14` JSON 字段映射与结构描述导出

### 1.1 设计原则

1. **纯编译期，零运行期反射**：所有 `@json` 元数据在编译期解析与校验，不新增运行期反射机制。
2. **语法留口子，首期能力克制**：词法与语法层解析通用注解形态（`@name` / `@name(args...)`，类似 C# Attribute 的编译期子集），但首期**仅开放 `@json` 一种注解**；未识别注解在编译期直接报错，防止拼写错误静默失效。
3. **默认严格 1 对 1 映射**：缺字段与多余字段本质都是“JSON 键集合与类型字段集合对不上”——默认严格校验，只有可空/可选字段允许缺失，只有显式 `@json(allow_extra)` 允许忽略多余键。
4. **向后兼容现有 JSON 行为**：不影响已有 [056_json.md](../../site/stdlib/056_json.md) 接口与纯整数枚举默认整数表示。

### 1.2 通用注解语法（`@` 当前未被 lexer/parser 占用）

允许在**类型声明**（`struct` / `class`）或**字段声明**（含带数据 `enum` 变体的载荷字段）前挂零个或多个注解：

```text
@ident
@ident(arg1, arg2, ...)
```

参数首期支持两种形式：
- 位置参数：字符串字面量（如 `@json("user_id")`）
- 标志/键值参数：标识符或 `key = value`（如 `@json(allow_extra)`、`@json(skip)`）

AST 统一存为通用的 `Attr { Name, Args }` 切片，便于后续扩展其他编译期注解（如 `@deprecated(...)`）而无需再改 parser。

### 1.3 首期 `@json` 选项

```nf
@json(allow_extra)
struct User {
    @json("user_id")
    id: int

    @json("display_name")
    name: string

    age: Option<int>

    @json(skip)
    temp_cache: string
}
```

| 作用域 | 写法 | 语义 |
| --- | --- | --- |
| 字段 | `@json("wire_name")` | `json.from_value` / `json.to_value<T>` 与 Schema 生成均使用 `"wire_name"` 作为 JSON 键名，代码内仍用原字段名 |
| 字段 | `@json(skip)` | `from_value` / `to_value<T>` 与 Schema 均跳过该字段；**仅允许用在有空/默认语义的字段上**（如 `Option<T>`、`string` 等引用类型） |
| 类型 | `@json(allow_extra)` | 该 `struct` / `class` 在 `json.to_value<T>` 时允许 JSON 包含未声明的多余键（默认不加时严格抛 `10115`） |

### 1.4 缺失字段、多余字段与枚举规则

1. **JSON 缺字段**：
   - 字段类型为 `Option<T>` 或 `string` 等允许空/可选语义 → 缺失或值为 `null` 时分别解码为 `Option.None` / `null`；
   - 其他必填字段（如 `int`、`float`、`boolean` 等）缺失 → 抛 `10115`。
2. **JSON 多字段**：
   - 未挂 `@json(allow_extra)`（默认）→ 抛 `10115`；
   - 挂了 `@json(allow_extra)` → 忽略未知多余键。
3. **纯整数 `enum`**：
   - **保持默认用整数表示**（确保向后兼容以及 `from_value` ↔ `to_value<T>` 无损来回转）；
   - **补齐严格值校验**：反序列化时检查整数值是否属于该枚举声明过的成员值，未知整数抛 `10115`。
4. **带数据 `enum`**：
   - 保持既有扁平对象 `{"tag": "Variant", ...}` 与严格校验规则。

### 1.5 编译期校验清单（全部在 `internal/check` 报错）

- 未知注解名（如 `@jso("a")`）→ 编译期报错
- 未知 `@json` 选项或用错位置（如类型上写 `@json("abc")`，字段上写 `@json(allow_extra)`）→ 编译期报错
- 同一声明重复挂 `@json` 或互斥组合（如 `@json("x", skip)`）→ 编译期报错
- 空键名（`@json("")`）→ 编译期报错
- 键名冲突（两个字段映射到相同 JSON 键，或改名后撞上未改名字段）→ 编译期报错
- 带数据枚举的字段映射到 `"tag"` → 编译期报错（保护 discriminant）
- `@json(skip)` 用在无空值的必填字段（如 `int`、`boolean`、`float`）→ 编译期报错

### 1.6 JSON Schema 导出（双入口，共用同一套编译期生成器）

1. **CLI**：`nf schema <入口.nf> [类型名]` — 纯编译期导出，零运行时开销，供 CI / 前端 / 文档工具复用。
2. **内建函数**：`json.schema<T>()` — 编译期生成并折叠为常量 `string`，返回对应类型的 JSON Schema。

Schema 与运行期行为保持同源（同一份 `check.Facts` 中的 `JsonMeta`）：
- 使用映射后的键名；
- 跳过 `@json(skip)` 字段；
- `required` 排除 `Option<T>`、`string` 等可选/可空字段；
- `allow_extra` 对应 `additionalProperties: true`，默认严格模式对应 `additionalProperties: false`；
- 纯整数枚举输出合法整数集合约束（`enum` 数组）。

### 1.7 涉及模块与离线验收点

- `compiler/internal/lexer`：新增 `@` token
- `compiler/internal/parser` / `ast`：解析并挂载通用 `Attr` 节点到类型与字段声明
- `compiler/internal/check`：校验注解、`JsonMeta` 存入 `Facts`、识别 `json.schema<T>()`
- `compiler/internal/lower/json.go`、`jsonread.go`、`jsonwrite.go`：按 `JsonMeta` 读写、可选字段缺失放行、纯整数枚举严格校验、多余字段开关、`json.schema<T>()` 编译期折叠
- CLI / Schema 导出：新增 `nf schema` 子命令与复用生成器
- 文档：`site/stdlib/056_json.md` 同步更新
- 离线验证：lexer/parser/check 单测（含全部报错用例）、`json.schema<T>()` 与 `nf schema` 快照测试、IR 结构断言测试（覆盖映射键名、skip、allow_extra、可选字段、纯整数枚举值校验）

---

## 二、`#16` 增量编译（不含 FFI）

### 2.1 设计原则

1. **务实先行**：首版仅做**模块 / 文件级缓存**（不提前做细粒度函数级 IR 缓存），优先保证缓存失效正确、绝不漏重编。
2. **零侵入默认体验**：单文件直跑模式默认不落盘；工程模式自动启用增量缓存，且不影响既有输出与诊断。
3. **可观测、可绕过**：提供显式关闭缓存与清理缓存手段，便于排查。

### 2.2 已确认设计决策

1. **缓存目录**：
   - 工程模式：工程根目录 `.nf-cache/`（应加入 `.gitignore`）；
   - 单文件模式：默认不落盘。
2. **首版缓存层级**：
   - **模块 / 文件级**：缓存 key 包含：
     - 当前文件规范化内容哈希；
     - 直接/传递导入模块的接口或内容哈希；
     - 编译器版本 / 构建指纹（含影响语义的关键选项）。
   - 命中时复用解析与检查结果，未命中或任一依赖变更时重新编译对应单元。
3. **CLI 开关**：
   - 默认开启增量缓存；
   - 新增 `--no-cache` 强制全量重编；
   - 新增 `nf clean` 清理 `.nf-cache/`。

### 2.3 离线验收点

- 内容未变更二次运行命中缓存；
- 单文件修改仅失效受影响模块及其依赖方；
- 导入模块接口变更 / 删除 / 编译器版本变更时正确失效；
- 缓存文件损坏时安全回退到全量重编（不崩溃、不误报）；
- `--no-cache` 始终跳过缓存，`nf clean` 正确清除 `.nf-cache/`；
- 与全量编译产物/诊断结果一致（离线 Go 单测校验）。

---

## 三、建议执行顺序

1. **先做 `#14`**：lexer `@` token → parser/ast `Attr` → check 校验与 `JsonMeta` → lower `jsonread`/`jsonwrite` + 纯整数枚举校验 → Schema 生成器（`json.schema<T>()` + `nf schema`）→ 单测与文档。
2. **再做 `#16`（增量编译）**：缓存 key/读写/失效判定 → 接入工程编译入口 → `--no-cache` 与 `nf clean` → 离线命中/失效/损坏回退单测。
3. **真机验收（已完成）**：当前 `main` 与 `windows-latest` CI 全绿，`#14` 真 `.exe` JSON 往返 E2E 与 `#16` 冷热对比均通过；本机 50 轮资源泄漏矩阵与通道矩阵通过，详见 `release/v1.1.0/RELEASE.md`。
