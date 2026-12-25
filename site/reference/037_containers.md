# 容器

Nef 提供三种内建的可变长容器：`list`、`dict` 和 `hashset`。三者均为引用类型。

## 字面量

| 容器 | 非空字面量 | 空字面量 |
| --- | --- | --- |
| `list<T>` | `[1, 2, 2]` | `let a:list<int> = []` |
| `dict<K, V>` | `{"a": 1, "b": 2}` | `let d:dict<string, int> = {}` |
| `hashset<T>` | `{1, 2, 3}` | `let s:hashset<int> = {}` |

容器的元素类型写在尖括号内。空的 `{}` 是 `dict` 还是 `hashset`，由左侧变量或参数的类型标注决定。

`list` 与 `dict` 支持方括号下标读写（例如 `a[0]`、`d["k"] = 5`）；`hashset` 不支持下标操作，判断成员是否存在需调用 `s.contains(v)`。

`hashset` 提供 `add`、`remove`、`contains` 以及 `union`、`intersect`、`difference` 三个返回新容器的集合运算方法。

容器可作为 `class` 字段、函数参数与返回值，也可相互嵌套（如 `let rows:list<dict<string, int>> = []`），但不能作为 `struct` 字段（`struct` 要求值语义，仅允许值类型、`string` 及其他 `struct`，见[定义](/reference/040_definitions)）。

在类型位置上连续书写的 `>>` 会被解析为两个闭合的尖括号，无需加空格。

元素类型只能是具名类型（值类型、`struct`、`class`、基础类型或其他容器），不能使用 `interface`。如需混合存放不同类型，请使用 `list<object>` 并在读取后通过 `as` 拆箱。

向容器字面量写入独占引用类型时，**该容器位置即成为其新持有者**。例如 `let cs:list<C> = [take c]` 后 `c` 立即失效，因此 `[take c, take c]` 会报错；这与 `cs.add(take c)` 遵循同一套 `take` 规则（见[值与存放](/reference/038_memory)）。

值类型元素在写入时整份拷贝（`[p, p]` 合法），`string` 则共用同一块不可变内存（`[s, s]` 合法）。

此外，类型检查阶段禁止跨越多层容器的直接下标写入（例如 `xs[0][0] = 7`、`a[0].v = 7`）。如需修改内层容器，应先通过 `remove_at` 取出内层容器，修改后再使用 `take` 放回（见[语句与块](/reference/036_statements)）。

## 操作方法

三种容器的完整方法签名见[列表·字典·集合](/stdlib/049_containers)，涵盖添加、删除、长度查询、包含判断、排序、查找位置、获取全部键/值、按位置插入与移除、反转、追加、切片和去重。以下规则需要特别注意：

| 条目 | 规则 |
| --- | --- |
| 按键取值 | 仅 `dict` 支持 `d[k]`；`list` 与 `hashset` 不支持 |
| 存在性查询 | `list`、`dict` 与 `hashset` 均提供 `contains` |
| 排序 | `sort` 仅由 `list` 提供，且元素类型限于可比较大小的五种：`int`、`float`、`byte`、`unicode`、`string` |
| 首尾元素 | `first`、`last` 仅由 `list` 提供，读取语义与 `xs[0]` 相同；容器为空时抛出 10031 号错误 |
| 清空 | `list`、`dict` 与 `hashset` 均提供 `clear` |
| 带默认值取值 | `get` 仅由 `dict` 提供：`d.get(k, fallback)`。键存在时返回对应值，不存在时返回默认值而不抛出 10032 号错误 |
| 集合运算 | `union`、`intersect`、`difference` 仅由 `hashset` 提供，均返回新容器而不修改原容器 |
| 按位置插入与移除 | `insert_at(index, take value)` 与 `remove_at(index)` 仅由 `list` 提供。`insert_at` 插入到指定位置之前（等于长度时追加到末尾），`remove_at` 移除并返回该元素（后续元素前移）；索引越界均抛出 10031 号错误 |
| 反转、追加、切片与去重 | `reverse()` 就地反转元素顺序；`add_all(b)` 追加另一个 `list` 的全部元素（不修改 `b`）；`slice(start, end)` 返回 `[start, end)` 区间的新容器；`to_set()` 去重后返回 `hashset`。后三项要求元素类型支持拷贝（即值类型与 `string`），`class` 等独占类型在编译期被拒绝 |

`length` 设计为独立函数而非容器属性，目的是保持点号语义单一（`a.x` 仅表示字段访问）。同时注意区分按值删除与按位置删除：`a.remove(9)` 删除的是**值等于 9 的元素**（`string` 按内容比较），若需按索引删除应使用 `a.remove_at(9)`。

从容器中删除的值会立即释放，例如 `d.remove("k")` 会同时释放对应值；`a.remove_at(9)` 返回的元素归接收变量持有，未接收则在语句结束时释放。

`add`、`remove` 和 `contains` 仅是容器方法，不占用全局保留标识符，因此自定义 `class` 中仍可定义同名方法。

`dict` 的方括号区分读写语义：读取不存在的键会抛出 10032 号错误，而写入不存在的键会新增记录（键已存在时则更新对应值）。因此在做计数累加时，应先调用 `contains` 检查键是否存在。

## 越界与缺键

| 情况 | 错误码 | 行为 |
| --- | --- | --- |
| 下标越界（容器与 `string` 通用） | 10031 | 运行期抛出，可用 `catch` 捕获 |
| `dict` 读取不存在的键 | 10032 | 运行期抛出，可用 `catch` 捕获 |
| 遍历期间修改被遍历的容器 | 10033 | 运行期抛出，可用 `catch` 捕获 |

上述异常情形均不会静默返回零值或 `null`。

## 元素的进出

| 元素类型 | 存入容器 | 读取位置 |
| --- | --- | --- |
| 值类型（`int`、`float`、`boolean`、`byte`、`unicode`、`struct`、`enum`） | 拷贝一份存入 | 返回一份拷贝，容器保持不变 |
| 独占引用类型（`class`、`object`、`Json`、`Bytes`、其他容器） | 显式写 `take` 移交所有权，由容器位置唯一持有 | 返回只读借用，容器位置不变且可重复读取；如需转移所有权应先调用 `remove_at` |
| `string` | 共用同一块不可变内存，两侧均保持有效 | 返回同一块内存；赋给新变量时同样共用，无需复制 |

如需将读取到的元素交由新变量长期持有：`string` 可直接赋值（`let first:string = names[0]`），两处共用同一块内存且不影响容器；独占引用类型则必须通过 `remove_at` 取出（`let second:Bag = bags.remove_at(1)`），后续元素依次前移。

将某个位置设为 `null` 可显式写 `xs[0] = null`；从容器读取或遍历得到的引用借用可能为 `null`，使用前应先判空。

每个独占引用槽位只保存一份值。从容器中取出 `object` 并拆箱时，通常分为两步：

```nf
struct Size {
    w:int
    h:int
}

let box:list<object> = []
box.add(Size { w: 2, h: 3 } as object)

let own:object = box.remove_at(0)  // 先把那个位置取出，容器少一个元素
let one:Size = take own as Size    // 再显式 take 拆箱：own 交给 one
console.print(one.w * one.h)       // 6
```

如果仅在同一条语句内读取字段，可直接连写 `console.print((box[0] as Size).w)`；只有当需要把拆箱后的对象赋给新变量保留时，才必须先 `remove_at` 再 `take ... as`。

## 遍历

| 容器 | 迭代产出 |
| --- | --- |
| `list` | 按顺序产出元素 |
| `hashset` | 产生成员 |
| `dict` | 仅产出键；如需对应值，在循环体内通过 `d[k]` 读取 |
| `string` | 产出 Unicode 码点 |

遍历产出的引用元素均为只读借用：可读取字段或调用方法，但不可转移所有权；每轮迭代结束后借用即失效，遍历结束后容器仍保持完整。值类型元素则直接返回拷贝。

循环变量的类型标注必须与产出的元素类型严格一致（`list<T>` 与 `hashset<T>` 为 `T`，`dict<K, V>` 为 `K`，`string` 为 `unicode`），写成其他类型会因不自动转换而触发编译错误。计数循环 `for (i:int from 0 until n)` 同样遵循此规则。

`dict` 与 `hashset` 的遍历不保证顺序；若需要稳定顺序，应额外使用 `list` 维护键列表。

```nf
let scores:dict<string, int> = {"甲": 90}
scores.set("乙", 71)

for (k:string in scores) {
    console.print(k, scores[k])
}
```

遍历期间若对被遍历的容器执行 `add`、`remove` 或 `sort`，运行期会抛出 10033 号错误。如需边遍历边修改，可先将键拷贝到独立列表中，待遍历结束后再按该列表执行修改。

## 键类型约束

| 允许作为键 | 不允许作为键 |
| --- | --- |
| `boolean`、`int`、`byte`、`unicode`、`string`、`enum`、`class`、`object` | `float`、`struct`、一切容器 |

`float` 被排除是因为 `NaN` 不等于自身，会导致键无法检索；`struct` 与容器被排除是因为逐字段比较成本高且内容可变，无法维持稳定的散列值。`hashset` 的成员类型与 `dict` 的键类型遵循完全相同的约束，使用非法类型会触发编译错误。

`class` 与 `object` 作为键时按对象身份判等，只有同一对象才被视为同一个键；分别装入 `42` 的两个装箱值不相等。

## 标准库接收容器的语义

| 位置 | 语义 |
| --- | --- |
| 被操作对象（方法点号左侧的容器，或内建函数的第一个参数） | 只读借用，调用结束后持有者不变 |
| 传入值（例如 `box.add(take c)` 中的 `c`） | 具名变量须统一显式写 `take` 转移所有权（值类型拷贝/移交、独占引用类型移交，`string` 共用同一块内存） |
