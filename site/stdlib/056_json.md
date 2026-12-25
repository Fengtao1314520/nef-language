# 读写 JSON

`json` 组提供了 7 个组函数：

- **解析与诊断**：`json.parse` 将字符串解析为 JSON 树，`json.explain` 定位解析错误的行列与原因
- **转换与创建**：`json.to_value<T>` 按显式类型反序列化，`json.from_value` 将程序值转换为 JSON 树，`json.empty_object` 和 `json.empty_array` 创建空树
- **Schema 导出**：`json.schema<T>` 在编译期生成类型 `T` 的 JSON Schema 并折叠为常量字符串

对 JSON 节点的读写方法均挂载在 `Json` 类型上，与容器一致。

使用 `tree["键"]`、`tree[索引]` 读取，用 `length(tree)` 获取元素或成员数量，用 `tree.to_json()` 序列化为字符串，用 `tree.set(key, value)` 和 `tree.add(value)` 修改内容。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `json.parse(text)` | `Json` | 不抛 | 解析成功返回根节点，失败返回 `null`。如需错误信息，请使用同一文本调用 `json.explain` |
| `json.explain(text)` | `string` | 不抛 | 返回包含行列号的错误说明，如 `line 1, column 15: expected a value here`；文本合法时返回 `""` |
| `j.kind()` | `string` | 10092 | 返回节点类型：`null`、`boolean`、`number`、`string`、`array` 或 `object` |
| `length(value)` | `int` | 不抛 | 返回数组元素数或对象成员数；其他类型返回 `0` |
| `j.keys()` | `list<string>` | 10092 | 按原文顺序返回对象的全部键（拷贝）；非对象类型返回空列表 |
| `j.contains(key)` | `boolean` | 10092 | 判断对象是否包含指定键，不修改原树 |
| `tree[key]` | `Json` | 不抛 | 读取对象中指定键对应的借用节点，不取出原值，可重复读取 |
| `j.take(key)` | `Json` | 10092 | 取出对象中指定键的值并转移所有权：原位置变为 `null`，键保留。需赋值给变量时使用 |
| `tree[index]` | `Json` | 不抛 | 读取数组中指定索引的借用节点，不取出原值；索引越界时返回 `null` |
| `j.take_at(index)` | `Json` | 10092 | 取出数组中指定索引的元素并转移所有权：原位置变为 `null`，数组长度不变。需赋值给变量时使用 |
| `j.to_text()` | `string` | 10092 | 返回字符串节点的文本拷贝；非字符串节点返回 `null` |
| `j.to_int(fallback)` | `int` | 10092 | 仅整数形态的数值（如 `3`、`-12`）返回对应整数，否则返回默认值 |
| `j.to_float(fallback)` | `float` | 10092 | 整数或浮点数形态均返回 `float`（`3` 返回 `3.0`），否则返回默认值 |
| `j.to_boolean(fallback)` | `boolean` | 10092 | 仅 `true` 与 `false` 返回对应布尔值，否则返回默认值 |
| `j.to_json()` | `string` | 10092 | 将整棵树序列化为紧凑 JSON 字符串（与 `console.print` 输出一致）；已被 `take` 取走的位置输出为 `null` |
| `json.to_value<T>(doc)` | `T` | 10115 | 按类型参数 `T` 反序列化 `doc`。支持 `int`、`byte`、`float`、`boolean`、`string`、纯整数/带数据 `enum`、`list`、以 `string` 为键的 `dict`、`struct` 和 `class`，严格校验类型不做隐式转换。支持 `@json("wire_name")`、`@json(skip)`、`@json(allow_extra)`；`Option<T>` 与 `string` 等可空/可选字段缺失或为 `null` 时分别解码为 `Option.None` / `null`，必填字段缺失抛 10115；纯整数枚举严格校验成员值集合；带数据枚举按扁平对象 `{"tag":"Variant", ...}` 严格校验；未知 `tag`、类型不匹配、非对象根值或未声明多余字段均抛 10115，且已构造部分立即释放 |
| `json.schema<T>()` | `string` | 不抛 | 编译期生成类型 `T` 的 JSON Schema（Draft 2020-12）并折叠为常量字符串，零运行期反射；与 `nf schema <入口.nf> [类型名]` 共用同一套编译期生成器 |
| `json.empty_object()` | `Json` | 不抛 | 创建一个空 JSON 对象，可通过 `set(key, value)` 或 `tree[key] = value` 添加成员 |
| `json.empty_array()` | `Json` | 不抛 | 创建一个空 JSON 数组，可通过 `add(value)` 或 `insert_at(index, value)` 添加元素 |
| `json.from_value(value)` | `Json` | 不抛 | 只读转换程序值为新 JSON 树：基本类型与纯整数枚举成标量节点，带数据枚举成 `{"tag":"Variant", ...}`，`list` 成数组，`dict`/`struct`/`class` 成对象，并遵循 `@json("wire_name")` 与 `@json(skip)`。`Bytes`、句柄和 `hashset` 无法直接序列化，编译期会报错 |
| `j.set(key, value)` | 没有 | 10092、10114 | 设置对象键值对：键已存在时覆盖并释放旧子树，不存在时新增。键与字符串值会拷贝，原变量仍可用；传入 `Json` 时转移所有权，原变量失效 |
| `j.add(value)` | 没有 | 10092、10114 | 向数组末尾追加元素；对非数组调用时抛 10114 |
| `j.insert_at(index, value)` | 没有 | 10092、10114 | 在数组指定索引前插入元素（索引等于长度时追加到末尾）；越界时抛 10031 |
| `j.remove(key)` | `boolean` | 10092、10114 | 删除指定键并释放对应值；键存在返回 `true`，不存在返回 `false` |
| `j.remove_at(index)` | `Json` | 10092、10114 | 取出数组指定索引的元素并转移所有权，后续元素前移；越界时抛 10031 |
| `j.clear()` | 没有 | 10092、10114 | 释放对象或数组下的全部成员并保留容器本身；清空后长度为 0，先前借出的引用会触发 10097 |
| `tree[key] = value` | — | 10114 | 写入对象键对应的值，等价于 `j.set(key, value)` |
| `tree[index] = value` | — | 10031、10114 | 覆盖数组指定索引的元素，被替换的子树立即释放 |

表中错误码列的 `10092` 均表示对 `null` 句柄访问成员。

与 `list` 不同，`tree[key]` 与 `tree[index]` 在键不存在或索引越界时返回 `null` 而不会抛错。由于 `json.parse` 在解析失败时也返回 `null`，调用 `tree.kind()` 等方法前应先检查 `if (doc == null)`。

## 逐层取值

`tree["键"]` 与 `tree[索引]` 返回借用的 `Json` 节点，适合直接链式判断类型或继续向下访问；如需保存到变量中，必须使用 `tree.take(key)` 或 `tree.take_at(index)` 转移所有权。

提取标量值时请使用 `to_text()`、`to_int(fallback)`、`to_float(fallback)` 或 `to_boolean(fallback)`：

```nf
let doc:Json = json.parse("{\"name\": \"nef\", \"port\": 8080, \"tags\": [\"语言\", \"编译器\"]}")
console.print(doc.kind(), length(doc))
console.print(doc["name"].to_text())
console.print(doc["port"].to_int(0))
let tags:Json = doc.take("tags")
console.print(length(tags), tags[0].to_text())
```

```text
object 3
nef
8080
2 语言
```

由于 `int`、`float` 和 `boolean` 不能为 `null`，当键缺失或类型不匹配时，`to_int`、`to_float` 与 `to_boolean` 会返回传入的默认值（与[列表·字典·集合](/stdlib/049_containers)中的 `d.get(key, fallback)` 一致）。

`string` 可以为 `null`，因此 `to_text()` 无需默认值。

## 解析失败时报告行与列

`json.explain` 会重新解析传入文本而不依赖先前的解析状态，适合用于向用户展示错误详情，但不建议放在性能敏感路径中：

```nf
let bad:string = "{\"a\": 1, \"b\": }"
let tree:Json = json.parse(bad)
console.print(tree == null)
console.print(json.explain(bad))
console.print(json.explain("[1, 2]"))
```

```text
true
line 1, column 15: expected a value here

```

最后一次调用返回空字符串，表示 JSON 合法。行列号均从 1 开始，且列号按 Unicode 码点计数（汉字计为 1 列）。

错误说明涵盖 17 种具体解析问题，如 `input is truncated: the value is not finished`、`expected a colon after the key` 和 `trailing garbage after the value`。

## 键的顺序、重复的键与整棵树的输出

JSON 对象保留键在原文中的出现顺序；如果同一键出现多次，后值会覆盖前值，但键的位置保持不变。直接打印 `Json` 或调用 `tree.to_json()` 都会输出紧凑格式的 JSON 文本：

```nf
let dup:Json = json.parse("{\"乙\": 1, \"甲\": 2, \"乙\": 3}")
console.print(dup.keys())
console.print(dup)
console.print(dup.contains("甲"), dup.contains("丙"))
console.print(dup.to_json())
```

```text
["乙", "甲"]
{"乙":3,"甲":2}
true false
{"乙":3,"甲":2}
```

## 这棵树由谁持有

`Json` 是引用类型，遵循[值的所有权](/learn/026_ownership)规则。

`tree["键"]` 和 `tree[索引]` 仅返回只读借用，不改变原树；`tree.take(key)` 和 `tree.take_at(index)` 则会将所有权移交给接收变量，并将原位置置为 `null`。当持有根节点的变量离开作用域时，整棵树及其内部键和字符串会被递归释放。

```nf
let one:Json = json.parse("{ \"a\": 1 }")
console.print(one["a"].to_int(-1))
console.print(one)
let a:Json = one.take("a")
console.print(a.to_int(-1))
console.print(one)
```

```text
1
{"a":1}
1
{"a":null}
```

`Json` 可以存入容器（`list<Json>`、`dict<string, Json>`、`hashset<Json>`）或作为 `class` 字段：写入时转移所有权，读取时不取走，析构时自动递归释放。

作为 `hashset` 元素或 `dict` 键时按引用身份比较（内容相同的两棵树视为不同值）。如需持久化保存树，请存储 JSON 文本并在需要时重新解析，或直接转换为程序中的值类型。

## 往树里写

使用 `json.empty_object()` 和 `json.empty_array()` 创建空树后，可通过 `set(key, value)`、`add(value)` 或 `insert_at(index, value)` 填充内容，再用 `to_json()` 输出文本：

```nf
let body:Json = json.empty_object()
body.set("name", "nef")
body.set("tags", ["语言", "编译器"])
body.set("count", 2)
console.print(body.to_json())
```

```text
{"name":"nef","tags":["语言","编译器"],"count":2}
```

值参数支持 `int`、`float`、`boolean`、`string`、`list`、`dict`、`struct`、`class` 以及另一棵 `Json`。键和字符串参数会拷贝一份，调用方变量仍可使用；但如果传入另一棵 `Json`，其所有权会转移给目标节点，原变量随即失效：

```nf
let body:Json = json.empty_object()
body.set("name", "nef")
let tags:Json = json.from_value(["语言", "编译器"])
body.set("tags", take tags)
console.print(body.to_json())
```

```text
{"name":"nef","tags":["语言","编译器"]}
```

重复写入同一键会覆盖旧值并释放旧子树，且保留原键顺序。数组方面，`insert_at(index, value)` 在指定索引前插入元素，`remove_at(index)` 取出元素并移交所有权，`clear()` 会释放所有成员并保留容器本身。

```nf
let row:Json = json.empty_array()
row.add(1)
row.add(3)
row.insert_at(1, 2)
console.print(row.to_json(), length(row))
let last:Json = row.remove_at(2)
console.print(row.to_json(), last.to_int(0))
```

```text
[1,2,3] 3
[1,2] 3
```

对对象调用数组方法或对数组调用对象方法会抛出 10114（`invalid operation on JSON value: expected object or array`），索引越界会抛出 10031。下标赋值语法 `tree[key] = value` 和 `tree[index] = value` 的规则与[列表·字典·集合](/stdlib/049_containers)一致。

## 程序里的值写成 JSON

`json.from_value(value)` 会按运行期类型信息将程序值转换为新的 JSON 树（`list` 转为数组，`dict`、`struct`、`class` 转为对象），原值保持只读，后续修改原容器不会影响生成的树。字典键在 JSON 中统一转为字符串（如 `dict<int, string>` 的键 `7` 会写作 `"7"`）。

```nf
struct Stock {
    name:string
    qty:int
}
let rows:list<Stock> = [Stock{name: "苹果", qty: 3}, Stock{name: "梨", qty: 7}]
console.print(json.from_value(rows).to_json())
```

```text
[{"name":"苹果","qty":3},{"name":"梨","qty":7}]
```

无法直接映射为 JSON 的类型会在编译期报错并指出问题层级：`Bytes` 需先调用 `b.to_base64()` 转为字符串，`hashset` 需先转为 `list`。此外，`http.post` 与 `http.request` 的正文参数也直接接受 `Json` 对象。

```nf
let body:Json = json.empty_object()
body.set("name", "nef")
body.set("tags", ["语言", "编译器"])
let r:Response = http.post("http://127.0.0.1:8080/api", body)
console.print(r.status)
```

## 字段映射、可选字段、严格枚举与 Schema 导出

NEF 提供纯编译期 `@json` 注解，零运行期反射，用于控制 `json.from_value`、`json.to_value<T>` 与 JSON Schema 的键名、跳过策略与多余字段开关：

| 作用域 | 写法 | 说明 |
| --- | --- | --- |
| 字段 | `@json("wire_name")` | 序列化、反序列化与 Schema 均使用 `"wire_name"` 作为 JSON 键名，代码内仍用原字段名 |
| 字段 | `@json(skip)` | 序列化、反序列化与 Schema 均跳过该字段；仅允许用在 `Option<T>`、`string` 等有空/可选语义的字段上 |
| 类型 | `@json(allow_extra)` | 该 `struct` / `class` 在 `json.to_value<T>` 时忽略 JSON 中未声明的多余键（默认严格校验，多余键抛 10115） |

```nf
enum Option<T> {
    None
    Some(value:T)
}

@json(allow_extra)
class User {
    @json("user_id")
    id:int

    @json("display_name")
    name:string

    age:Option<int>

    @json(skip)
    temp_cache:string
}

let s:string = json.schema<User>()
console.print(length(s) > 0)
```

```text
true
```

反序列化规则：

- **缺字段与 `null`**：`Option<T>` 字段缺失或值为 `null` 时解码为 `Option.None`；`string`、`list`、`dict`、`class` 等引用类型字段缺失或值为 `null` 时解码为 `null`；`int`、`byte`、`float`、`boolean`、纯整数 `enum`、`struct` 等必填值类型缺失时抛 `10115`。
- **多余字段**：默认严格 1 对 1 校验，未声明的多余键抛 `10115`；在类型上声明 `@json(allow_extra)` 后忽略多余键。
- **纯整数枚举**：保持默认整数表示以确保来回无损，反序列化时严格校验整数值是否属于该枚举已声明的成员值，未知整数抛 `10115`。
- **Schema 双入口**：除代码内编译期折叠的 `json.schema<T>()` 外，也可在命令行运行 `nf schema <入口.nf> [类型名]` 导出 Draft 2020-12 JSON Schema（省略类型名时输出包含入口文件所有具体类型的 `$defs` 集合）。

## 接受哪些写法

解析器仅接受严格的 JSON 语法：不支持注释（`//`、`/* */`）、尾随逗号、单引号字符串、`NaN` 或 `Infinity`。整数形态若超出 `int` 范围会自动转为浮点数形态；非法数字（如 `1.`、`1e`、`01`）会导致解析失败。

字符串支持 `\uXXXX` 转义，合法的代理对（如 `"\uD83D\uDE00"`）会合并为一个码点，而孤立的半个代理码点会视为解析失败（比 JavaScript 更严格）。解析深度不设固定上限，遵循[出错的时候](/reference/041_errors)中的栈耗尽规则（抛出 10093）。

## 参见

- [读写文件](/stdlib/050_file)：`file.read` 读取一段文本，`json.parse` 接着解析
- [列表·字典·集合](/stdlib/049_containers)：`tree.keys()` 返回的就是 `list<string>`
- [值的所有权](/learn/026_ownership)：所有权转移与取走的完整规则
- [错误信息索引](/tools/060_errors)：10092 与 10093 两句报错的原文
