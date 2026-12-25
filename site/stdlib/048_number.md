# 数值与数学

本页包含两组函数：`number` 用于将值格式化为字符串，`math` 用于常见数学运算与随机数生成。

`number.to_string(value)` 接受除 `string` 以外的所有类型（字符串无需再转换，传入只会多做一次拷贝）。

基础类型按各自规则格式化；`struct`、`class`、容器和 `object` 的格式规则与 `console.print` 完全一致，浮点数采用最短往返表示且始终带小数点。如果只是直接输出到控制台，使用 `console.print` 即可。

## number

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `number.to_string_in_base(value, base)` | `string` | 不抛 | 按指定进制格式化整数（如 `number.to_string_in_base(255, 16)` 返回 `"ff"`）。与 `text.to_int_in_base` 相同，`base` 必须是字面量 `2`、`8`、`10` 或 `16`。字母为小写；负数前导 `-`；`0` 返回 `"0"` |
| `number.to_string(value)` | `string` | 不抛 | 基础类型中，`int`、`byte`、`enum` 输出十进制，`boolean` 输出 `true`/`false`，`unicode` 输出对应字符，`float` 输出最短往返且必带小数点的表示。`struct` 与 `class` 返回 `类型名 { 字段: 值, … }`（字段按声明顺序排列，字符串字段带引号，空句柄字段输出 `null`）。容器与 `object` 的格式与 `console.print` 完全一致（见[屏幕输出与输入](/stdlib/045_console)）。不接受 `string` |

```nf
let n:int = 42
let x:float = 3.0

console.print(number.to_string(n) + "，" + number.to_string(x))   // 42，3.0
```

浮点数始终带小数点，确保输出文本重新读回时仍能还原为同一数值。`struct` 与 `class` 的输出格式与字面量语法一致：

```nf
struct Point {
    x:int
    y:float
    tag:string
}

let p:Point = Point { x: 3, y: 1.5, tag: "起点" }
console.print(number.to_string(p))
```

```text
Point { x: 3, y: 1.5, tag: "起点" }
```

嵌套值会按相同规则递归展开：`class` 字段按声明顺序排列，未赋值的空句柄字段输出 `null`；容器和 `object` 同样与 `console.print` 共用同一套格式化逻辑。如果存在循环引用，被重复访问的对象会输出 `...`，避免无限递归。

```nf
struct Point {
    x:int
    y:int
}

let pts:list<Point> = [Point { x: 1, y: 2 }, Point { x: 3, y: 4 }]
let ages:dict<string, int> = {"阿明": 31}
let one:object = 42 as object

console.print(number.to_string(pts))
console.print(number.to_string(ages))
console.print(number.to_string(one))
console.print(number.to_string(3.0) + " 与 " + number.to_string(true))
```

```text
[Point { x: 1, y: 2 }, Point { x: 3, y: 4 }]
{"阿明": 31}
42
3.0 与 true
```

`number.to_string` 返回普通字符串，可用于比较、切分或继续拼接。反方向的文本解析函数位于 `text` 组：整数使用 `text.to_int(s)`，浮点数使用 `text.to_float(s)`；这两个函数在解析失败时会抛出 10012，因此不放在 `number` 组中。

## math

`math` 组共包含 21 个函数，函数名均为完整英文单词。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `math.absolute_value(number)` | 与传入时同一类型 | 10021 | 传入 `int` 返回 `int`，传入 `float` 返回 `float`，传入 `byte` 返回 `int`。对 `int` 最小值取绝对值会溢出并抛 10021（`integer overflow`） |
| `math.floor(x)` | `int` | 10013 | 向下取整，返回不超过 `x` 的最大整数 |
| `math.ceiling(x)` | `int` | 10013 | 向上取整，返回不小于 `x` 的最小整数 |
| `math.round(x)` | `int` | 10013 | 就近取整，`.5` 向数轴正方向进位 |
| `math.smaller(a, b)`、`math.larger(a, b)` | 与传入时同一类型 | 不抛 | 返回较小值或较大值。两个参数必须类型相同，不做隐式转换 |
| `math.power(base, exponent)` | `float` | 不抛 | 计算浮点幂 `base ^ exponent`。底数为负时返回 `NaN` 且不抛错；内部按 `e^(指数·ln 底数)` 分两步计算，末位可能与精确值相差几个 ulp |
| `math.power_int(base, exponent)` | `int` | 10012、10021 | 计算整数幂。指数为负时抛 10012（`the exponent cannot be negative`）；结果超出 `int` 范围时抛 10021 |
| `math.square_root(x)` | `float` | 不抛 | 计算平方根。输入为负数时返回 `NaN` 且不抛错；输入 `0.0` 返回 `0.0` |
| `math.pi()` | `float` | 不抛 | 返回圆周率 `3.141592653589793`。组名成员统一为函数形式，因此需带括号调用 |
| `math.sine(x)`、`math.cosine(x)` | `float` | 不抛 | 正弦与余弦，参数单位为弧度（角度需先计算 `角度 * math.pi() / 180.0`）。`±Inf` 与 `NaN` 返回 `NaN` |
| `math.natural_log(x)` | `float` | 不抛 | 自然对数。`0.0` 返回 `-Inf`，负数返回 `NaN`。内部先调用 `log₂` 再乘 `ln(2)`，两步各舍入一次，末位可能存在细微误差 |
| `math.tangent(x)` | `float` | 不抛 | 正切，参数单位为弧度。在余弦为 `0` 的位置返回 `±Inf`；`±Inf` 与 `NaN` 返回 `NaN` |
| `math.arctangent(x)` | `float` | 不抛 | 反正切，返回弧度值，范围为 `[-π/2, π/2]`；`±Inf` 返回 `±π/2` |
| `math.log_base_10(x)` | `float` | 不抛 | 以 10 为底的对数。`0.0` 返回 `-Inf`，负数返回 `NaN`。换底计算会引入一次额外舍入，末位可能存在细微误差 |
| `math.exponential(x)` | `float` | 不抛 | 计算 e 的 `x` 次方。大于 `709.782712893384` 返回 `+Inf`，小于 `-745.1332191019411` 返回 `0.0`，`NaN` 返回 `NaN`，均符合 IEEE 规则且不抛错 |
| `math.sign(x)` | `int` | 不抛 | 返回符号：`1`（正）、`-1`（负）或 `0`（零）。同时接受 `int` 与 `float`，统一返回 `int`；`-0.0` 与 `NaN` 均返回 `0`（判断 `NaN` 可用 `x != x`） |
| `math.set_seed(seed)` | 没有 | 不抛 | 设置随机数种子（见下文“随机数”） |
| `math.random_float()` | `float` | 不抛 | 返回 `[0, 1)` 范围内的随机浮点数，与 `math.random` 共用同一随机数种子 |
| `math.random(low, high)` | `int` | 10020 | 返回 `[low, high)` 范围内的随机整数（左闭右开，与 `until` 一致）。未调用 `set_seed` 时以系统高精度计数器为种子；设置种子后序列可复现。当范围为空（`low >= high`）时抛 10020，可 `catch` |

由于 `math.floor`、`math.ceiling` 和 `math.round` 的返回类型是 `int`，当输入超出 `int` 范围（`[-2^63, 2^63 - 1]`），或者为 `±Inf`、`NaN` 时，都会抛出 10013。注意 `-9223372036854775808.0`（`-2^63`）在 `int` 范围内，因此 `math.floor` 可正常返回它；但其绝对值 `+2^63` 超出 `int` 上界。

```nf
console.print(math.absolute_value(-7), math.absolute_value(-7.5))
console.print(math.floor(2.9), math.ceiling(2.1), math.round(2.5))
console.print(math.smaller(3, 7), math.larger(3.5, 1.25))
console.print(math.power_int(2, 10))
console.print(math.pi(), math.sine(0.0), math.cosine(0.0), math.natural_log(1.0))
console.print(math.sine(3.141592653589793 / 2.0) > 0.99, math.natural_log(math.pi()) > 1.14)
console.print(math.random_float() >= 0.0, math.random_float() < 1.0)
```

```text
7 7.5
2 3 3
3 3.5
1024
3.141592653589793 0.0 1.0 0.0
true true
true true
```

## 随机数

`math.random(low, high)` 采用左闭右开区间（包含 `low`、不包含 `high`）。默认情况下，种子取自系统高精度计数器，因此每次运行产生的序列不同。

在测试或需要可复现结果的场景下，可先调用 `math.set_seed(seed)`，此后 `math.random` 与 `math.random_float` 都会基于该种子推进；如果传入 `0`，内部会自动替换为非零常数，避免生成恒定值。

```nf
let dice:int = math.random(1, 7)
console.print(dice >= 1, dice < 7)
console.print(math.random(9, 10))
```

```text
true true
9
```

如果区间为空（包括 `low == high`），`math.random` 会立即抛出 10020，可用 `catch` 捕获。重复设置相同的种子会得到相同的输出序列：

```nf
math.set_seed(20261011)
console.print(math.random(1, 7), math.random(1, 7))
math.set_seed(20261011)
console.print(math.random(1, 7), math.random(1, 7))
```

```text
3 3
3 3
```

以下示例演示了 `sign`、`log_base_10`、`arctangent`、`exponential` 和 `tangent` 的用法：

```nf
console.print(math.sign(-12), math.sign(0.0 - 2.5), math.sign(7))
console.print(math.floor(math.log_base_10(1000.0)), math.arctangent(1.0) * 4.0 > 3.14)
console.print(math.exponential(0.0), math.tangent(0.0))
```

```text
-1 -1 1
3 true
1.0 0.0
```

## 三个容易出错的地方

- **参数类型必须一致**：`math.smaller(3, 3.5)` 会触发编译错误，因为不做隐式转换；两个参数必须同为 `int` 或同为 `float`。
- **区分 `power` 与 `power_int`**：`math.power` 接收 `float` 并返回浮点幂（负底数返回 `NaN`）；`math.power_int` 接收 `int` 并返回整数幂，负指数抛 10012、溢出抛 10021，不会返回近似值。
- **`math.floor` 返回 `int`**：如果需要向零截断浮点数，请使用 `x as int`。例如 `3.9 as int` 为 `3`，`-3.9 as int` 为 `-3`，而 `math.floor(-3.9)` 为 `-4`。

## `.5` 往哪边进

`math.round` 始终向数轴正方向进位，等价于 `floor(x + 0.5)`。因此 `math.round(2.5)` 返回 `3`，`math.round(-2.5)` 返回 `-2`，`math.round(-2.6)` 返回 `-3`。请留意负数侧并不是“远离零”舍入。

## 哪一步先报错

执行 `console.print(math.absolute_value(-9223372036854775807 - 1))` 会输出数值还是抛出错误？建议先推测结果，再用 `try`/`catch` 捕获并打印对应的错误码进行验证。

## 参见

- [文本处理](/stdlib/046_text)：`text.to_int`、`text.to_float` 与 `text.to_int_in_base`，反方向的解析
- [字节块](/stdlib/047_bytes)：`bytes.allocate(size)`，一段连续内存
- [错误信息索引](/tools/060_errors)：10012、10021 两句报错的原文
