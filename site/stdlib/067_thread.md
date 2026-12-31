# 线程

`thread` 组用于**启动工作线程执行函数并等待返回值**。语言不向用户暴露锁、条件变量或共享可变内存；工作函数仅接收一个 `take` 参数并返回一个值，单次数据交换发生在参数移交与结果返回两个边界，需要多次收发时使用[通道](/stdlib/069_channel)的 `Channel<T>`。

调用 `thread.start` 返回 `Thread<T>` 句柄（`T` 为工作函数的返回类型），其上提供 `wait()` 与 `number()` 两个方法。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `thread.start(worker, argument)` | `Thread<T>` | 10095、10096 | 启动新线程执行工作函数并返回 `Thread<T>` 句柄（参数限制与移交规则见下文）。线程表扩容失败抛 10095，创建线程失败抛 10096 |
| `Thread.wait()` | `T` | 10094、10092 | 等待线程结束并返回其返回值。若线程抛出未捕获错误则抛 10094；对已等待过的句柄重复调用抛 10092。作用域结束时自动等待一次（不抛 10094）并释放运行期状态 |
| `Thread.wait_timeout(timeout_ms)` | `boolean` | 10092 | 最多等待 `timeout_ms` 毫秒，线程结束返回 `true`，超时返回 `false`（负值按 `0` 处理）。不消费句柄，结束后仍需调用 `wait()` 取回结果并释放槽位；对空或已等待的句柄调用抛 10092 |
| `Thread.number()` | `int` | 不抛 | 返回线程表中的内部编号（仅用于排查与打印），不能用于等待线程 |

```nf
method double(take n:int):int {
    return n * 2
}
let t:Thread<int> = thread.start(double, 21)
console.print(t.wait())
```

```text
42
```

## 工作函数的要求

工作函数必须定义在文件顶层，显式声明唯一的 `take` 参数，且具有返回值。这两项约束均在编译期检查，因为线程表仅为单个参数预留槽位，而 `Thread<T>` 的类型参数直接来自工作函数的返回类型。第一个参数既可以直接传入函数名，也可以传入 `fn(take Arg):Ret` 类型的函数值：

```nf
method work(take n:int):int {
    return n + 1
}
method use(job:fn(take int):int, take v:int):Thread<int> {
    return thread.start(job, take v)
}
let f:fn(take int):int = work
let t:Thread<int> = use(f, 41)
console.print(t.wait())
```

```text
42
```

泛型顶层函数不能直接传给 `thread.start`，因为其类型参数需要从实参推导，而该位置无法提供实参。可以先编写一个非泛型包装函数固定类型后再传入：

```nf
method twice<Element>(v:Element):Element {
    return v
}
method step(take n:int):int {
    return twice(n) + 1
}
let t:Thread<int> = thread.start(step, 41)
console.print(t.wait())
```

```text
42
```

同时，也不能写成 `thread.start(twice<int>, 41)`：语法上尖括号仅在紧跟左括号或左花括号时才被解析为类型实参，此处会触发编译错误 `unexpected "," in expression`。

## 交进去的值按 `take` 移交

`thread.start` 的第二个参数为 `take` 参数：传入具名变量（无论值类型、`string` 还是 `class` 句柄）时必须显式写 `take c`，移交后原变量立即失效；字面量或临时表达式（如 `21`、`new Count(n: 41)`）则无需写 `take`。通过强制所有权移交，同一块内存同一时刻仅有一个持有者，从而在无锁设计下避免数据竞争。

```nf
class Count {
    n:int
}
method build(take box:Count):int {
    box.n = box.n + 1
    return box.n
}
let c:Count = new Count(n: 41)
let t:Thread<int> = thread.start(build, take c)
console.print(t.wait())
```

```text
42
```

可以移入线程的值包括值类型、`string`、带数据枚举、`Bytes`、`Json`，以及元素满足同一规则的 `list`、`dict`、`hashset` 与 `Channel<U>`。`object` 装箱值、函数值、七类系统句柄以及元素不合格的容器在编译期拒绝，因为它们的内部状态或释放路径涉及共享状态。

## 没有 `close()`：离开作用域时自动等待

`Thread` 仅提供 `wait()` 和 `number()`，不提供取消或提前关闭的方法。当变量离开作用域时，运行期会自动等待线程执行完毕，再释放其状态内存与系统句柄。

这一点与[进程](/stdlib/053_process)的行为相反：子进程在作用域结束时会被直接终止，而线程一定会等待其正常结束（因为返回值在其线程栈上计算，提前销毁无法安全回收内存）。因此，即使不显式调用 `t.wait()`，下面的输出顺序也是确定的：

```nf
method greet(take part:string):int {
    console.print("甲" + part)
    return 0
}
method leave() {
    let t:Thread<int> = thread.start(greet, "号")
}
leave()
console.print("这一行一定排在上面那一行后面")
```

```text
甲号
这一行一定排在上面那一行后面
```

## 那一条线程自己出错

如果工作线程内部发生未捕获的错误，仅该线程会中止运行；错误信息 `error (…)` 与调用链会输出到标准错误，主程序和其他线程不受影响。主线程调用 `t.wait()` 时会收到对应的错误码 `10094`，可通过 `catch` 捕获：

```nf
method inner(n:int):int {
    return text.to_int("不是数字")
}
method outer(take n:int):int {
    return inner(n) + 1
}
let t:Thread<int> = thread.start(outer, 1)
try {
    console.print(t.wait())
} catch (code, msg, at) {
    console.print("捕获到，错误号", code)
}
```

输出中会先打印工作线程自身的错误消息与调用链（到达线程入口边界后停止；若仅在入口函数内直接抛出，则不输出调用链），随后主线程捕获到 10094：

```text
error (10012): text does not parse as a number (at worker.nf:2:17)
    worker.nf 2:17 inner
    worker.nf 5:12 outer
捕获到，错误号 10094
```

## 线程表按块扩容

与[进程](/stdlib/053_process)类似，线程句柄内部存储的是运行期索引而非原始系统句柄。线程表按每块 128 项动态扩容，没有固定上限；仅在内存不足导致扩容失败时抛出 10095（`too many concurrent threads for this process`）。

每条线程拥有独立的调用栈与运行期状态（异常处理链、调用链捕获以及文件与网络等临时缓冲）；堆内存全局共享并由运行期内部加锁保护。当多个线程同时调用 `console.print` 时，只要单行缓冲未溢出，整行输出就不会交错。

## 调试只跟着程序自己那一条线程

使用 F5 调试时，断点、单步、调用栈和变量检查仅作用于主线程。工作线程执行到断点行时不会暂停，尽管该行仍会标记为已验证。如需排查工作线程的执行状态，可在工作函数中加入 `console.print`，或在 `wait()` 返回后检查结果。

## 参见

- [进程](/stdlib/053_process)：`Process` 与 `Thread` 同样是操作系统给出的资源，差别在走到尽头时等不等
- [值与存放](/reference/038_memory)：句柄归名字的规则与它管的释放动作
- [出错的时候](/reference/041_errors)：`try`、`catch` 与错误码
- [错误信息索引](/tools/060_errors)：10092、10094、10095、10096 四句报错的原文
- [编辑器与调试](/tools/061_editors)：调试面板上能做的事与那几项限制
