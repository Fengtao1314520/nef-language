# 通道

`channel` 组提供**有界通道 `Channel<T>`**，用于在线程之间按值移交数据。通道自身是带引用计数的运行期句柄：`clone()` 增加一次引用，可以把副本交进另一条线程；每个句柄离开作用域时归还一次引用，归零时按元素类型销毁缓冲里尚未取走的元素并释放环形缓冲。

元素类型 `T` 必须满足跨线程移交的白名单（与 `thread.start` 一致）：值类型、`string`、`list`、`dict`、`hashset`、带数据枚举、`Json`、`Bytes` 与 `Channel<U>`；`object`、函数值及系统句柄不能作为元素。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `channel.new<T>(cap)` | `Channel<T>` | 10030、10127、10129 | 建立一个容量为 `cap` 的通道；`cap <= 0` 抛 10030，句柄表满抛 10127，环形缓冲分配失败抛 10129。初始引用数为 1 |
| `Channel.clone()` | `Channel<T>` | 10128 | 返回指向同一通道的新句柄并把引用数加一；交给线程前用 `clone()`，两个句柄各自归还一次 |
| `Channel.send(take val)` | 没有 | 10126、10128 | 把 `val` 的所有权交进通道；缓冲满时阻塞等待。通道已关闭时抛 10126，由调用方释放 `val` |
| `Channel.recv()` | `T` | 10126、10128 | 从通道取走下一个元素；缓冲空且未关闭时阻塞等待。通道已关闭且为空时抛 10126 |
| `Channel.close()` | 没有 | 10128 | 关闭通道并唤醒所有等待的收发方；可重复调用。句柄仍需在作用域结束时归还引用 |

```nf
let ch:Channel<int> = channel.new<int>(2)
let v:int = 7
ch.send(take v)
let got:int = ch.recv()
console.print(got)
```

```text
7
```

## 与线程配合

`clone()` 让生产者和消费者各自持有通道句柄。下面这段里工作线程产出三个数后关闭自己那份句柄，主线程读到 10126 后结束循环：

```nf
method producer(take out:Channel<int>):int {
    for (i:int from 0 until 3) {
        let n:int = i + 1
        out.send(take n)
    }
    out.close()
    return 3
}
let ch:Channel<int> = channel.new<int>(2)
let worker:Thread<int> = thread.start(producer, ch.clone())
let total:int = 0
while (true) {
    try {
        let v:int = ch.recv()
        total = total + v
    } catch (code, msg, at) {
        if (code == 10126) {
            break
        }
        throw (code, msg)
    }
}
console.print(total, worker.wait())
```

```text
6 3
```

## 资源核对

`NEF_LEAK_REPORT=1` 的报告中 `channels=` 一列显示仍在活动的通道句柄数；`nf test --leak-check` 的 T1-T0 差分与 T2 退出检查也会核对这一项，确保通道、残留元素与阻塞线程都已释放。
