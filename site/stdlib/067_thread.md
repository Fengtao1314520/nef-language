# 线程

这一组叫 `thread`，负责两件事：**起一条线程跑一个函数**、**等它跑完取回结果**。

语言里没有锁、没有条件变量、没有共享的可变内存。工作函数接收一个值、返回一个值，线程间的通信仅限于此次参数移交与结果返回。

`thread.start` 创建一个 `Thread` 句柄，尖括号里写的是工作函数的返回类型。`wait()` 与 `number()` 这两个方法在这个句柄上调用。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `thread.start(worker, argument)` | `Thread<T>` | 10095、10096 | 启动一条线程执行工作函数，返回 `Thread<T>` 句柄；参数限制与移交规则见下文。表扩容失败抛 10095，线程创建失败抛 10096 |
| `Thread.wait()` | `T` | 10094、10092 | 等待线程结束并返回其返回值。若线程抛出未捕获错误则抛 10094；句柄已等待过再调用抛 10092。作用域结束时自动等待一次（不抛 10094）并释放运行期状态 |
| `Thread.number()` | `int` | 不抛 | 返回线程表中的编号（用于排查与打印），不能用于等待线程 |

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

工作函数写在文件顶层，显式声明唯一一个 `take` 参数，并返回一个值。

两个限制都在编译期检查：线程表只留一个位置放实参；句柄上的类型参数来自工作函数的返回类型。

第一个入参写函数名，也写 `fn(take Arg):Ret` 类型的名字：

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

泛型的顶层函数不能直接传入，报错信息提示“`twice` 是泛型，先填尖括号里的类型再传入”。

原因是实例化的类型参数从实参推导，而 `thread.start` 的第一个参数位置拿不到实参。可以先写一个非泛型函数固定类型后再传入：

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

写 `thread.start(twice<int>, 41)` 不行：尖括号只在后面紧跟左括号或左花括号时才当成类型实参收，这一处过不去，编译器在那里报的是 `unexpected "," in expression`。

## 交进去的值按 `take` 移交

`thread.start` 的第二个入参是 `take` 参数：传入具名变量（无论值类型、`string` 还是 `class` 句柄）均须显式写 `take c`，移交后原变量立即失效；传入字面量或临时表达式（如 `21`、`new Count(n: 41)`）免写 `take`。

这样定是因为两条线程同时读同一块内存需要锁，而语言不提供锁。把 `take` 移交明确写在起线程与工作函数签名上，一块内存同一时刻就只有一个持有者。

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

这几类在编译期拒绝传入：`list`、`dict`、`hashset`、`Bytes`、JSON 的值、装箱值（`object`）、六种系统句柄与函数值（第一个入参位置除外）。

理由是它们的释放点仍属于全局共享状态，两条线程同时访问同一块内存会产生竞争。

## 没有 `close()`：离开作用域时自动等待

`Thread` 只有 `wait()` 与 `number()`，没有取消或提前关闭的方法。

变量离开作用域时，语言自动等待线程结束，再释放其运行期状态内存与系统句柄。

这一条与[进程](/stdlib/053_process)相反：子进程离开作用域时不等待、直接结束，线程离开作用域时一定等到它跑完。

因为线程的返回值在它自己的栈帧上计算，不等待既无法取得返回值，也无法释放对应内存。

不写 `wait()` 的程序也是对的：变量离开作用域时语言会自动等待一次，所以下面这两行的先后每次相同。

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

被起的那个函数里的抛出没人捕获时，只结束那一条线程。

标准错误会输出那一条线程的 `error (…)` 那一句与它的调用链。整个程序继续跑，起它的那一条不受影响。

等到它跑完时读到的那个错误号，变成主线程这一次的抛出（10094 号），所以这一句可以按现成的 `catch` 捕获：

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

屏幕上先出现线程自身输出的错误消息与调用链，一行一层；到达运行期线程入口边界后停止。

被起的那个函数里只有一层抛出时链上是空的：一项也没捕获到就一个字节也不发，屏幕上只有那一句 `error (…)`。

```text
error (10012): text does not parse as a number (at worker.nf:2:17)
    worker.nf 2:17 inner
    worker.nf 5:12 outer
捕获到，错误号 10094
```

## 线程表按块扩容

线程句柄里存的是运行期内部索引，不是原始系统句柄，与[进程](/stdlib/053_process)做法相同。

表按每块 128 项动态扩容，无固定上限；只有扩容失败（内存不足）才抛 10095 号（`too many concurrent threads for this process`）。

每条线程有独立的运行期状态（异常处理链、调用链捕获以及文件与网络等临时缓冲）与调用栈。

堆只有一份，由运行期内部加锁保护。

两条线程同时往屏幕上打印时，在单行缓冲未溢出的前提下整行输出不交错。

## 调试只跟着程序自己那一条线程

按 F5 调试时，断点、单步、调用栈与变量都仅作用于主线程。`thread.start` 起的那一条线程走到同一行上不会停。那一行仍然标成已验证，因为可停的位置确实在。

要看那一条线程在做什么，把 `console.print` 写进它跑的那个函数；或者在它返回之后调用 `wait()` 取得返回值后检查。

## 参见

- [进程](/stdlib/053_process)：`Process` 与 `Thread` 同样是操作系统给出的资源，差别在走到尽头时等不等
- [值与存放](/reference/038_memory)：句柄归名字的规则与它管的释放动作
- [出错的时候](/reference/041_errors)：`try`、`catch` 与错误码
- [错误信息索引](/tools/060_errors)：10092、10094、10095、10096 四句报错的原文
- [编辑器与调试](/tools/061_editors)：调试面板上能做的事与那几项限制
