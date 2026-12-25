# 时间

`time` 组包含 6 个函数，用于获取当前时间戳、测量程序运行时长、休眠、拆分 UTC 日历字段、按模式格式化 UTC 时间以及查询本机时区相对 UTC 的偏移分钟数。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `time.now()` | `int` | 不抛 | 返回自 1970-01-01 零点（UTC）起的秒数 |
| `time.elapsed()` | `float` | 不抛 | 返回程序从启动到此刻经过的秒数（含小数） |
| `time.sleep(milliseconds)` | 没有 | 不抛 | 暂停执行指定毫秒数。负数按 `0` 处理，`0` 表示让出当前时间片 |
| `time.calendar(seconds)` | `Calendar` | 不抛 | 将自 1970-01-01 零点（UTC）起的秒数拆分为 7 个整数字段：`year`、`month`、`day`、`hour`、`minute`、`second`、`weekday`（`0` 表示星期一）。固定按 UTC 计算，忽略本机时区；支持负秒数 |
| `time.format_utc(seconds, pattern)` | `string` | 不抛 | 将秒数按 UTC 格式化为文本。`pattern` 支持 6 个占位符：`yyyy` 四位年、`MM` 两位月、`dd` 两位日、`HH` 两位时、`mm` 两位分、`ss` 两位秒；其余字符原样保留，两位字段不足补 `0`，负数或超过四位的年份如实输出 |
| `time.utc_offset()` | `int` | 不抛 | 返回本机当前时区比 UTC 快的分钟数（如东八区为 `480`，西五区为 `-300`）。夏令时期间返回值会随季节变化；无法读取时区信息时返回 `0` 且不抛错 |

```nf
let start:float = time.elapsed()
let total:int = 0

for (i:int from 0 until 100) {
    total = total + i
}

console.print(total)
console.print(time.elapsed() >= start)
```

```text
4950
true
```

`time.now()` 精确到秒；如需计算两个时刻之间相隔的天数，可将差值除以 `86400`。调用 `time.calendar(seconds)` 可将时间戳拆分为年月日等字段：

```nf
let c:Calendar = time.calendar(1762867925)
console.print(c.year, c.month, c.day, c.hour, c.minute, c.second)
console.print(c.weekday)
```

```text
2025 11 11 13 32 5
1
```

由于 `time.calendar` 固定按 UTC 拆分，如需获取本机时区的日历字段，请先将 `time.utc_offset()` 换算为秒并加上：`time.calendar(time.now() + time.utc_offset() * 60)`。如果需要测量代码执行耗时，应连续调用两次 `time.elapsed()` 并相减，因为其返回值包含小数部分，不会像 `time.now()` 那样丢失亚秒级精度。

如需输出形如 `2025-11-11 13:32:05` 的 UTC 日期时间字符串，可直接使用 `time.format_utc`：

```nf
console.print(time.format_utc(1762867925, "yyyy-MM-dd HH:mm:ss"))
```

```text
2025-11-11 13:32:05
```

注意，`pattern` 必须是字符串字面量（编译期展开），不支持运行时变量。`time.format_utc` 仅按 UTC 输出；如需按本机时区格式化，请先加上 `time.utc_offset() * 60`。此外，`time.utc_offset()` 仅返回当前偏移分钟数，不提供时区名称或系统时区数据库查询。

## 参见

- [文本处理](/stdlib/046_text)：`pad_start` 与 `+`，把七个字段拼成日期写法
- [读写文件](/stdlib/050_file)：`file.modified` 与 `time.now()` 用同一个基准，两个数值可以直接比较
- [数值与数学](/stdlib/048_number)：`number.to_string`，把秒数写成文本
