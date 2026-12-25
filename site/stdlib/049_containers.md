# 列表·字典·集合

`list`、`dict`、`hashset` 三种容器的成员方法不属于前述 15 个标准库组，也无需 `import`，而是直接挂载在对应的容器类型上。

## 容器上的动作

| 作用 | `list` | `dict` | `hashset` |
| --- | --- | --- | --- |
| 添加一个元素 | `a.add(9)` | `d.set("k", 1)` | `s.add(9)` |
| 删除一个元素，返回是否删掉 | `a.remove(9)` | `d.remove("k")` | `s.remove(9)` |
| 统计元素个数 | `length(a)` | `length(d)` | `length(s)` |
| 是否存在 | `xs.contains(9)` | `d.contains("k")` | `s.contains(9)` |
| 排序 | `xs.sort()`，原地排序 | 没有 | 没有 |
| 按比较器排序 | `xs.sort_by(by)`，`by` 为 `fn(T,T):int` | 没有 | 没有 |
| 查找索引 | `xs.index_of(9)`，未找到时返回 `-1` | 没有 | 没有 |
| 获取全部键 | 没有 | `d.keys()`，返回 `list<K>` | 没有 |
| 获取全部值 | 没有 | `d.values()`，返回 `list<V>` | 没有 |
| 获取首尾元素 | `xs.first()`、`xs.last()` | 没有 | 没有 |
| 清空容器 | `xs.clear()` | `d.clear()` | `s.clear()` |
| 按键读取（带默认值） | 没有 | `d.get(key, fallback)` | 没有 |
| 并集、交集、差集 | 没有 | 没有 | `s.union(t)`、`s.intersect(t)`、`s.difference(t)`，各返回新集合 |
| 反转顺序 | `xs.reverse()`，原地反转 | 没有 | 没有 |
| 批量追加到末尾 | `a.add_all(b)`，不修改 `b` | 没有 | 没有 |
| 去重 | `xs.to_set()`，返回 `hashset<T>` | 没有 | 本身已去重 |
| 截取切片 | `xs.slice(start, end)`，左闭右开 | 没有 | 没有 |
| 在指定索引插入 | `xs.insert_at(index, value)` | 没有 | 没有 |
| 移除指定索引元素 | `xs.remove_at(index)`，返回被移除的元素 | 没有 | 没有 |
| 取出并移交键对应的值 | 没有 | `d.take(key)`，取出后原位置读回为 `null` | 没有 |

`sort`、`index_of`、`get`、`clear`、`reverse`、`add_all` 以及集合的并、交、差运算都不会抛出错误。其中，`index_of` 在未找到时返回 `-1`，`get` 在键不存在时返回传入的默认值而不抛 10032。

涉及索引参数的方法会执行越界检查：`insert_at` 允许索引等于长度（表示追加到末尾），其余情况为负数或大于长度时抛 10031；`remove_at` 与 `slice` 的规则与方括号及 `s.slice` 一致，索引为负、`start > end` 或终点越界（包括在空列表上调用 `remove_at`）都会抛 10031。

三种容器的 `remove` 均返回 `boolean`：删除成功返回 `true` 并立即释放被删除元素；未找到目标时返回 `false` 且容器不变。`dict.set` 在键已存在时会覆盖原值，并立即释放被替换的旧值。常见的错误码如下：

| 位置 | 抛 | 消息 |
| --- | --- | --- |
| `a[i]` 读写越界，空表调用 `first()`/`last()`，或 `insert_at`/`remove_at`/`slice` 索引非法 | 10031 | `index out of bounds`（下标越界） |
| `d[k]` 读取不存在的键 | 10032 | `key not found`（键不存在） |
| 遍历期间对同一容器增删或排序 | 10033 | `collection modified during iteration`（遍历途中修改了容器） |

使用 `d[k] = v` 写入不存在的键会新增项而不抛错；如需先判断键是否存在，请使用 `d.contains(k)`。报错原文可在[错误信息索引](/tools/060_errors)中查阅。

```nf
let items:list<string> = ["书包", "笔记本"]
items.add("雨伞")
items.remove("笔记本")

let seen:hashset<int> = {1, 2}
seen.add(2)

let ages:dict<string, int> = {}
ages.set("阿明", 31)

console.print(length(items), items[0], length(seen), ages.contains("阿明"))
```

```text
2 书包 2 true
```

```nf
let xs:list<int> = [3, 1, 2]
xs.reverse()
console.print(xs)
let head:list<int> = [0]
head.add_all(xs)
console.print(head)
xs.insert_at(0, 9)
console.print(xs, xs.remove_at(0))
let uniq:list<string> = ["甲", "乙", "甲"]
console.print(length(uniq.to_set()))
console.print(xs.slice(1, 3))
```

```text
[2, 1, 3]
[0, 2, 1, 3]
[9, 2, 1, 3] 9
2
[1, 3]
```

上例中 `remove_at(0)` 返回被移除的元素 `9`，并将其后的元素依次前移；该语句执行完毕后 `xs` 变为 `[2, 1, 3]`。另请注意，`length` 是全局函数，不能写成 `items.length`。

`sort`、`sort_by` 和 `index_of` 仅在 `list` 上提供：`xs.sort()` 原地排序；`xs.sort_by(by)` 使用比较器 `by(a, b)` 进行稳定排序（返回负数表示 `a` 在前，正数表示 `b` 在前，`0` 保持原顺序），支持任意元素类型。`list` 同样提供 `contains(value)` 用于直接判断是否包含某个元素。

```nf
let xs:list<int> = [5, 3, 9, 1]
xs.sort()

let ws:list<string> = ["水", "风", "秋"]
ws.sort()

console.print(xs, ws[0], xs.index_of(9), xs.index_of(7))
```

```text
[1, 3, 5, 9] 水 3 -1
```

`sort` 对字符串按 UTF-8 字节序排列，因此 `"水"` 排在 `"秋"` 与 `"风"` 之前。如需按自定义字段、倒序或其他规则排序，请将比较函数 `fn(T,T):int` 传入 `sort_by`。

以下示例展示了 `first`、`last`、`clear`、`dict.get` 以及集合的并、交、差运算：

```nf
let xs:list<int> = [3, 5, 9]
console.print(xs.first(), xs.last())
xs.clear()
console.print(length(xs))

let scores:dict<string, int> = {}
scores.set("语文", 92)
console.print(scores.get("语文", 0), scores.get("数学", 0))

let a:hashset<int> = {1, 2, 3}
let b:hashset<int> = {3, 4}
console.print(length(a.union(b)), length(a.intersect(b)), length(a.difference(b)))
console.print(a.union(b).contains(4), a.intersect(b).contains(1))
```

```text
3 9
0
92 0
4 1 2
true false
```

`first()` 与 `last()` 等价于读取 `xs[0]` 与 `xs[length(xs) - 1]`，不会取出元素，可重复读取；`clear()` 会原地清空容器并立即释放全部元素。

`d.get(key, fallback)` 对键与默认值均只做只读借用，返回值同样为借用，调用后原变量仍可继续使用；`union`、`intersect` 和 `difference` 均返回新集合，不修改原集合。

`add`（`dict` 上为 `set`）、`remove` 和 `contains` 仅作为容器成员名存在，不占用全局命名空间，因此自定义 `class` 中仍可定义同名方法。下面的词频统计示例演示了 `dict` 的基本用法（遍历产生的字符串是只读借用，赋值给新变量后会共享同一份不可变内存）：

```nf
let words:list<string> = "秋 风 秋 水 秋".split(" ")
let n:dict<string, int> = {}
for (w:string in words) {
    let key:string = w
    if (n.contains(key)) {
        n[key] = n[key] + 1
    } else {
        n.set(take key, 1)
    }
}

console.print(length(n), n["秋"], n["风"], n["水"])
```

```text
3 3 1 1
```

## 所有权

| 位置 | 语义 |
| --- | --- |
| 被操作的容器（如 `items.add(...)`、`length(items)` 中的 `items`） | 只读借用，调用后原变量所有权不变 |
| 存入容器的参数（`list.add(take v)`、`list.insert_at(i, take v)`、`dict.set(take k, take v)`、`hashset.add(take v)`） | `take` 参数：传入具名变量须显式写 `take` 且移交后失效；字面量与临时表达式免写 `take` |
| 读取元素（`box[0]`、`xs.first()`、`d.get(键, 默认)`） | 只读借用，不取出元素，同一位置可重复读取 |
| 取出元素（`box.remove_at(0)`、`doc.take(键)`） | 转移所有权；取出后原位置变为 `null`，`remove_at` 还会将后续元素前移 |

容器遵循“读取不取走，取走须显式调用”的原则；三个 `remove` 方法只执行删除并返回 `boolean`，不返回被删元素。

如需保留取出的值：对于不可变字符串，直接赋值给新变量即可共享内存；对于可变引用类型，需使用 `xs.remove_at(位置)` 或 `doc.take(键)` 移交所有权。存放值类型的容器（如 `list<int>`、`hashset<byte>`）始终按值拷贝。

## dict 的方括号

| 写法 | 结果 |
| --- | --- |
| `d["有的键"]` | 返回对应的值 |
| `d["没有的键"]` | 抛出 10032，可用 `catch` 捕获 |
| `d["没有的键"] = 1` | 新增一项 |
| `d["已有的键"] = 1` | 覆盖原有值 |

因为读取不存在的键会抛出错误，而写入不存在的键会新增一项，所以在执行计数或累加前通常应先用 `contains` 检查键是否存在。

## 遍历

使用 `for (v in c)` 遍历时，`list` 产出元素，`hashset` 产出成员，`dict` 仅产出键。循环变量均为只读借用，可以读取或调用方法，但不能转移所有权；字符串元素赋值给新变量时会共享同一份不可变内存。

`dict` 与 `hashset` 不保证遍历顺序，且在遍历过程中对同一容器进行增删或排序会抛出 10033。更多细节见[容器](/reference/037_containers)。

```nf
let scores:dict<string, int> = {"甲": 90}
scores.set("乙", 71)

for (k:string in scores) {
    console.print(k, scores[k])
}
```

## 整体打印

容器可以直接传递给 `console.print`：`list` 使用方括号，`dict` 与 `hashset` 使用花括号，嵌套容器会递归展开。容器内的字符串会加上双引号（以便区分空字符串），空句柄输出为 `null`。

```nf
struct Point {
    x:int
    y:int
}

let pts:list<Point> = [Point { x: 1, y: 2 }]
let nested:list<list<int>> = [[1, 2], [3]]
let ages:dict<string, int> = {"阿明": 31}

console.print(pts)
console.print(nested, ages)
```

```text
[Point { x: 1, y: 2 }]
[[1, 2], [3]] {"阿明": 31}
```

`list` 按索引顺序输出，而哈希表不记录插入顺序，因此 `dict` 与 `hashset` 的输出顺序不保证与插入顺序一致。完整格式化规则（包括 `object` 拆箱）见[屏幕输出与输入](/stdlib/045_console)。

## 这一行过不过

`items.add(items[0])` 能否通过编译检查？提示：请分析 `items` 的借用方式，以及 `items[0]` 返回值的所有权归属。

## 参见

- [值的所有权](/learn/026_ownership)：所有权转移与只读借用两条规则
- [容器](/reference/037_containers)：三种容器的类型写法与越界规则
- [字节块](/stdlib/047_bytes)：同样按位置读写，但每个位置只占一个字节的类型
