# 错误处理

从文件里读一个金额时，文件可能不存在，内容也可能写成了“三十”而不是 `30`。这时候函数该返回什么呢？返回 `0` 会弄错统计结果；返回可能为空的值，又很容易在调用后漏掉判空。

Nef 的做法是**用异常来传递失败**：出错方用 `throw` 抛出，调用方用 `try` / `catch` 捕获。抛出的内容由一个整数错误码和一条消息组成，捕获时还能拿到抛出位置和调用链。

## 异常的格式

先来看一个基本例子：

```nf
method check_age(n:int):int {
    if (n < 0) {
        throw (100, "年龄不能是负的")
    }
    return n
}

try {
    console.print(check_age(30))
} catch (code, msg, at) {
    console.print("捕获到:", code, msg)
}
```

```text
30
```

如果把 `check_age(30)` 换成 `check_age(-1)`，程序就会进入 `catch` 分支，输出 `捕获到: 100 年龄不能是负的`。

`throw` 后面必须紧跟一对括号，里面恰好放两个值：错误码在前，消息在后。而且 `throw` 是语句，没有返回值，所以不能写在 `let x:int = throw (100, "a")` 这样的表达式位置。

`catch` 只有一种形式：`(code, msg, at)` 这三个参数必写，第四个参数 `trace` 可以省略。前三个分别是错误码、消息和抛出位置，第四个是整条调用链的文本。它们都是 `catch` 块里的局部变量，离开这个块就失效。其中 `at` 是格式为 `文件名 行:列` 的字符串（比如 `login.nf 37:12`），记录的是抛出位置而不是捕获位置。

`trace` 则是一段多行文本，每行对应一层调用，格式为四个空格加上调用位置和函数名：

```nf
method pick(words:list<string>):string {
    return words[9]
}

method first_of():string {
    return pick(["书包", "笔记本"])
}

try {
    console.print(first_of())
} catch (code, msg, at, trace) {
    console.print(trace)
}
```

运行后 `trace` 会打印三行：最里面是 `pick`，往外一层是 `first_of`，最外层是当前文件名。因为调用链在抛出那一刻就已经快照保存好了，所以后续再抛出新异常也不会影响之前拿到的 `trace`。

另外，`catch` 不会按错误码过滤，任何异常都会进同一个 `catch` 块；如果你想分别处理不同错误码，在块里写 `if` 或 `switch` 就行。关于错误码分段，Nef 有个硬性规定：**`10000` 以上留给语言内置错误，你自己的错误码请写在 `0` 到 `9999`**。直接写字面量越界时编译器会报错：`throw codes must be between 0 and 9999, 10000 is in the language-reserved range (10000 and above)`。不过编译器只检查字面量，如果错误码来自变量就无法在编译期拦截，平时最好不要把变量直接用作错误码。

## 函数签名上不标注异常

Nef 没有 `throws` 这样的关键字。一个函数会不会抛出异常，不需要写在签名上，编译器也不强制调用方必须捕获；你需要处理时写 `try`，不处理就让它自然向外传播。

```nf
method read_age(one:string):int {
    return text.to_int(one)
}

try {
    console.print(read_age("30"))
} catch (code, msg, at) {
    console.print(code, msg)
}
```

```text
30
```

`read_age` 没有标注任何异常信息，但 `text.to_int` 遇到 `"三十"` 时依然会抛出 10012 号错误。相比要求整条调用链都补写 `throws` 的语言，这种方式要省事得多：中间函数不必为了把错误往外传而改签名，谁想处理就在谁那一层写 `try`。

## 内置错误码

就算你不手写 `throw`，运行期也会遇到不少内置异常：比如拆箱类型不匹配、文本无法解析为数字、下标越界、键不存在、遍历时修改容器、内存申请失败，以及访问空引用成员。它们和手写 `throw` 的格式完全一样，都可以被 `catch` 捕获：

```nf
let a:list<int> = [1, 2, 3]

try {
    console.print(a[9])
} catch (code, msg, at) {
    console.print("捕获到:", code, msg)
}
```

```text
捕获到: 10031 index out of bounds
```

这里只要记住前面说的分段就行（`0` ~ `9999` 归业务，`10000` 以上归内置）。每个内置错误码对应的具体原因，可以查阅[出错的时候](/reference/041_errors)。

## 异常传播与资源清理

抛出异常时，当前函数会立即结束，但作用域里已经创建的值仍然会按声明的反序自动释放——这和正常返回走的是同一套清理流程。接着控制流沿调用栈逐帧向外找第一个 `catch`，途中每一帧退出时都会清理好自己的局部值。

```nf
method one() {
    let a:list<int> = [1, 2, 3]
    let x:int = a[9]              // 在这里抛出：下标越界
    console.print(x)              // 这一行不会执行
}

try {
    one()
} catch (code, msg, at) {
    console.print("捕获到:", msg)
}
```

```text
捕获到: index out of bounds
```

如果有一段逻辑无论成功还是失败都必须执行（比如关闭连接或打印进度），可以把它放进 `finally` 块：

```nf
method pick(one:string):int {
    try {
        return text.to_int(one)
    } catch (code, msg, at) {
        console.print("读不成数字")
        return 0
    } finally {
        console.print("这一句两条路都跑到")
    }
}

console.print(pick("三十"))
```

```text
读不成数字
这一句两条路都跑到
0
```

你也可以省略 `catch` 只写 `finally`，这样异常会在继续向外传播之前先跑完 `finally`。无论是 `try` 正常走完、`return`、抛出、`break` 还是 `continue`，`finally` 都会且只会执行一次。

有三个边界细节值得留意：`finally` 里禁止写 `return`、`break` 或 `continue`（以免覆盖正在传播的异常或返回值）；`catch` 块的局部变量在 `finally` 里不可见，需要共享就提前存到外层变量；如果在 `finally` 或 `catch` 里又抛出了新异常，新异常会覆盖原来的异常。

如果你想把捕获到的错误继续往上抛，没有专门的重抛语法，直接再 `throw` 一次即可：

```nf
method read_age(one:string):int {
    try {
        return text.to_int(one)
    } catch (code, msg, at) {
        if (code != 10012) {
            throw (code, "这一层处理不了")
        }
        return 0
    }
}

console.print(read_age("三十"))   // 0
```

## 没人捕获的抛出

如果异常一路传到最外层还是没人捕获，程序就会终止：先在屏幕上打印错误信息和完整调用链，再以退出码 `1` 结束。

```text
error (10031): index out of bounds (at main.nf:8:12)
    main.nf 8:12 read_age
    main.nf 14:12 to_float
    main.nf 16:5 main.nf
```

括号里是错误码，冒号后面是消息，再往后是抛出位置（与 `at` 相同）。下面三行就是调用链（与 `trace` 相同），从最里层的抛出函数一直记录到入口文件本身。只有栈溢出错误（10093 号）例外：因为此时栈已经耗尽，所以只打印一行错误信息，不附带调用链和位置。

如果你想自己控制退出码和结束消息，可以调用 `exit (code, message)`。它的参数顺序和 `throw` 一样，但调用方无法捕获它。需要注意，捕获异常后程序会继续往下走，默认退出码依然是 `0`；如果失败意味着整个程序没有成功（比如 `samples/rpn.nf` 里的校验逻辑），记得显式调用 `exit` 返回非零退出码。

## 编译期错误接不住

`try` / `catch` 能捕获的只有运行期抛出的异常。像类型不匹配、缺少类型标注、使用已移交的变量、函数漏了返回值路径，或者 `switch` 漏了枚举成员，这些都发生在编译期，程序根本还没启动，自然也没有地方去捕获。它们的原文和排查方法都收录在[错误信息索引](/tools/060_errors)里。

## 练习

试着把 `read_age("30")` 改成 `read_age("三十")`，先猜一下会触发哪个错误码，再运行验证。

接着在最外层再套一个 `try`，判断内层的 `catch` 还会不会执行——想清楚哪一层会先拿到这个异常，再动手改代码。

## 本节要点

Nef 用 `(错误码, 消息)` 来表示运行期失败，语言内置错误和手写 `throw` 格式完全一样，都能被 `catch` 捕获。不处理异常时它会沿调用栈向外传播，最外层仍无人捕获就终止程序并返回退出码 `1`。

最后一节我们来看看怎么把代码拆成多个文件：`import`、`export` 和 `shared` 各自怎么用。
