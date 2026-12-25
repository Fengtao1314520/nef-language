# 环境变量与当前目录

`environment` 组包含 6 个函数，用于管理当前进程的环境变量（读取、设置、删除、列出全部变量名）以及获取和切换当前工作目录。`environment.set` 与 `environment.unset` 的修改仅作用于当前进程，不会影响启动该程序的终端环境。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `environment.get(name)` | `string` | 10061 | 读取指定环境变量。变量不存在时抛 10061（`no such environment variable`），不会返回 `""` 或 `null` |
| `environment.set(name, value)` | 没有 | 10060 | 设置当前进程的环境变量。变量名过长或包含 `=` 时抛 10060 |
| `environment.unset(name)` | 没有 | 10060 | 删除当前进程的环境变量。变量本不存在时无副作用且不抛错；仅在变量名非法（如包含 `=`）时抛 10060 |
| `environment.names()` | `list<string>` | 不抛 | 列出当前进程所有环境变量的名称（不含值），顺序依系统返回而定，不保证按字母排序 |
| `environment.current_directory()` | `string` | 10060 | 返回当前工作目录（Windows 上使用反斜杠）；获取失败时抛 10060 |
| `environment.change_directory(path)` | `boolean` | 10051 | 切换当前工作目录。成功返回 `true`，路径不存在或非目录返回 `false`；路径本身非法时抛 10051。接受 `/` 与 `\` 两种分隔符（`C:/Temp/a` 与 `C:\\Temp\\a` 等价） |

## 没有设置过与设置成空值是两件事

`environment.get` 在变量不存在时抛出 10061，是为了明确区分“未设置”和“已设置为空字符串”：将变量设为空字符串后，读取它会返回 `""` 而非抛出错误。

```nf
environment.set("DEMO", "")
console.print(environment.get("DEMO") + "|", length(environment.get("DEMO")))   // | 0
```

调用 `environment.unset(name)` 可删除环境变量。删除后再次读取会抛出 10061；如果删除一个本来就不存在的变量，则直接跳过而不报错。

```nf
environment.set("DEMO", "1")
environment.unset("DEMO")
try {
    console.print(environment.get("DEMO"))
} catch (code, msg, at) {
    console.print(code)      // 10061
}
environment.unset("DEMO")
console.print("还在跑")          // 还在跑
```

如果需要带默认值的读取，可以自行封装一个辅助函数：

```nf
method or_default(key:string, fallback:string):string {
    try {
        return environment.get(key)
    } catch (code, msg, at) {
        return fallback
    }
}

console.print(or_default("一定没有的变量名", "用默认值"))   // 用默认值
```

## 当前目录

`environment.current_directory()` 返回程序当前的工作目录（Windows 上采用反斜杠格式）。`environment.change_directory(path)` 通过返回值指示结果：`true` 表示切换成功，`false` 表示路径不存在或不是目录，路径本身非法时则抛出 10051。路径中的 `/` 与 `\` 两种分隔符均可接受，例如 `C:/Temp/a` 与 `C:\\Temp\\a` 指向同一目录。

## 两处容易出错

`environment.get` 在变量不存在时抛出 10061（`no such environment variable`），不会返回 `""` 或 `null`；如需默认值，请使用 `try`/`catch` 捕获（参考上例中的 `or_default`）。`environment.unset` 对不存在的变量没有副作用，仅在变量名非法（例如含 `=`）时抛出 10060。

读取环境变量值时，内部会先按所需的 UTF-16 宽字符数分配缓冲，再按 UTF-8 字节数动态扩容转换缓冲，不再有固定 64 KiB 截断。传入的变量名和值经 UTF-16 转换后上限为 32766 个宽字符（含终止符共 32767），超出时抛出 10060。

## 参见

- [路径](/stdlib/051_path)：`path.join` 拼出的分隔符与 `environment.current_directory()` 的返回值都是本机写法
- [读写文件](/stdlib/050_file)：`file.list_names(environment.current_directory())` 列出当前目录里的名字
- [进程](/stdlib/053_process)：`process.start` 启动的子进程跟随调用时的环境变量块
- [错误信息索引](/tools/060_errors)：10060 与 10061 两句报错的原文
