# 容器类型

想保存一组值时，Nef 提供了三种常用容器：`list`（有序列表）、`dict`（键值映射）和 `hashset`（哈希集合）。它们都是引用类型，而且长度都可以动态变化。其中 `list` 和 `dict` 用方括号读写；`hashset` 不支持方括号，而是通过 `add`、`remove`、`contains` 三个方法来操作。

这一课我们会带你熟悉它们的常见用法，并重点说说最容易踩坑的地方：方括号在 `dict` 上读取和写入的行为并不一样。

## `list`：有序列表

`list` 按插入顺序保存元素，允许重复，下标从 `0` 开始，元素类型写在尖括号里：

```nf
let items:list<string> = ["书包", "笔记本"]
items.add("雨伞")

console.print(items[0])       // 书包
console.print(length(items))  // 3
```

前两行先创建了一个包含两个元素的列表，再追加一个元素；接着 `items[0]` 取出第一个元素，`length(items)` 获取元素个数。

注意，获取长度要用函数 `length(items)`，而不能写成 `items.length`——否则编译器会报 `list<string> has no member length`。因为在 Nef 中，点号只用来访问字段或调用方法，而长度并不属于某个元素本身。

## `dict`：键值映射

`dict` 用来保存键到值的映射：

```nf
let ages:dict<string, int> = {"阿明": 31}
ages["小云"] = 27

console.print(ages["阿明"], ages.contains("小云"))   // 31 true
```

这里有一个很容易混淆的细节：**读取**不存在的键会抛出错误，而**写入**不存在的键会新增一条记录（键已存在时则是覆写）。因此做计数时，我们需要先用 `contains` 判断：

```nf
let by_length:dict<int, int> = {}

for (word:string in ["天", "地", "东西", "南北"]) {
    let n:int = length(word)
    if (by_length.contains(n)) {
        by_length[n] = by_length[n] + 1
    } else {
        by_length.set(take n, 1)
    }
}

console.print(by_length[1], by_length[2])   // 2 2
```

虽然比 `dict[n] = dict[n] + 1` 多了三行，但这样能保证键名拼错时不会悄悄插入一条脏记录，问题会在出现的第一时间暴露出来。新增或覆写键值也可以直接调用 `dict.set(take key: K, take value: V)`（因为参数带 `take`，传入具名变量时要写 `take`，字面量则可以省略）。

如果把这段计数逻辑抽成函数，写起来是这样：

```nf
method bump(d:dict<int, int>, k:int) {
    if (d.contains(k)) {
        d[k] = d[k] + 1
    } else {
        d.set(take k, 1)
    }
}
```

这里的参数 `d` 是只读借用，不会移交那份 `dict` 的所有权，调用后原变量照样能用；但因为修改的是同一个对象，计数结果会直接反映到调用方。`int` 是值类型、`string` 是共享类型，都不触发独占限制；如果换成独占对象，形参就需要标注 `take`。所有权规则可以参考[值的所有权](/learn/026_ownership)。

## `hashset`：哈希集合

`hashset` 只关心某个成员是否出现过，不保存对应的值，也不保证顺序：

```nf
let seen:hashset<int> = {1, 2}
seen.add(2)

console.print(length(seen), seen.contains(7))   // 2 false
```

重复 `add(2)` 不会让长度增加，所以结果仍然是 `2`。另外你会发现 `list` 并没有 `contains` 方法；如果想在列表里查某个值，需要自己遍历，而查找频繁时则建议改用 `hashset`。因为 `list` 要维护顺序，查重必须从头到尾比较，而 `hashset` 和 `dict` 先做散列定位，开销低得多，方法名本身就在提醒你它们的时间复杂度不同。

## 空容器的初始化

写空的 `{}` 时，编译器会根据左侧的类型标注来决定它是 `dict` 还是 `hashset`。因为声明变量本来就要求写类型，所以不需要额外的区分符号：

```nf
let d:dict<string, int> = {}
let s:hashset<int> = {}
```

## 越界访问与缺失键

下标越界或读取不存在的键时，运行时会抛出错误（10031 号、10032 号），而不是悄悄返回 `0` 或 `null`。这些错误和手写 `throw` 一样，可以用 `catch` 捕获（异常处理细节我们会在[错误处理](/learn/031_errors)里专门讲）：

```nf
let ages:dict<string, int> = {"阿明": 31}

if (ages.contains("老赵")) {
    console.print(ages["老赵"])
} else {
    console.print("没这个人")
}
```

```text
没这个人
```

## 遍历容器

三种容器都支持 `for (v in c)`，不过每轮拿到的内容不一样：`list` 产生元素，`hashset` 产生成员，`dict` **只产生键**（需要值时再在循环体里用 `d[k]` 读取），文本则产生码点：

```nf
let scores:dict<string, int> = {"甲": 90}
scores.set("乙", 71)

for (k:string in scores) {
    console.print(k, scores[k])
}
```

循环变量是只读借用，不能移交，本轮结束就失效。另外 `dict` 和 `hashset` 都不保证遍历顺序；如果你需要固定顺序，可以另用一个 `list` 把键存起来。

> 注意：在遍历过程中对同一个容器执行 `add` 或 `remove`，会立即抛出 10033 号错误。如果确实需要边遍历边修改，可以先将键复制到另一个 `list`，等遍历结束后再逐个修改。

## 可作为键的类型

可以作为 `dict` 的键或 `hashset` 成员的类型包括：`boolean`、`int`、`byte`、`unicode`、`string`、`enum`，以及 `class` 和 `object`（后两者按对象身份判等）。

`float` 不能作为键，因为 `NaN` 不等于自身，存进去就永远查不到。`struct` 和各类容器也不能作为键，因为它们的字段或元素可变，散列值无法保持稳定。如果你用了不支持的类型，编译器会在编译期直接报错。

## 容器元素的所有权语义

向容器存入可变引用类型时会移交所有权，存入 `string` 则是共享内存；而按索引读取元素从来不会取走值：

```nf
let names:list<string> = ["第一", "第二"]

console.print(names[0])
console.print(names[0] == null)

let first:string = names[0]
let second:string = names.remove_at(1)
console.print(first, second, length(names))
```

```text
第一
false
第一 第二 1
```

这里 `names[0]` 赋给 `first` 并不会作废容器里的文本，因为字符串是共享的；而 `names.remove_at(1)` 会把该位置的值移交给 `second`，后面的元素依次前移，`length(names)` 减一。

> 注意：单纯读取容器位置既不拷贝也不转移所有权，因为 `class` 对象可能很大且持有其他资源，隐式深拷贝的代价难以估计。如果要真正取出可变引用类型，用 `remove_at`；而 `list.remove`、`dict.remove`、`hashset.remove` 只负责删除，不返回值，试图接收它们的返回值会被编译器拒绝。

如果容器里存的是值类型（`int`、`float`、`struct`），进出都是拷贝，每个位置始终有值，就不存在移交问题。

## 嵌套容器

容器可以自由嵌套：

```nf
let rows:list<dict<string, int>> = [{"甲": 1}, {"乙": 2}]

console.print(length(rows), rows[1]["乙"])   // 2 2
```

在类型标注里，连写的 `>>` 会被识别成两个尖括号闭合，不用刻意加空格（只有在表达式里它才表示右移运算符）。如果想在同一容器里混放不同类型的值，可以使用 `list<object>`，取出时再拆箱，这会在[自定义类型](/learn/029_types)里详细讲。

## 练习

试着用 `dict` 统计这两句诗里每个字出现的次数：`["床前明月光", "疑是地上光"]`，先把两行拼起来再逐字遍历。动手前可以先确认两件事：`length("床前明月光")` 为什么是 `5` 而不是 `15`？以及“光”第二次出现时，应该用 `set` 还是直接赋值更新？

## 本节要点

`list` 管顺序、`dict` 管按键存取、`hashset` 管去重和成员判断。读取不存在的键会抛出错误，而不是返回空值；读取容器位置不会取走值，真正取出元素请用 `remove_at`。

下一节我们会把多个字段打包起来，创建自己的自定义类型。
