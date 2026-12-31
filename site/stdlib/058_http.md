# HTTP 客户端

`http` 组提供 HTTP/HTTPS 客户端功能，基于 Windows WinHTTP 实现（无第三方动态库依赖）。

`http.request` 发送自定义请求，`http.get` 与 `http.post` 是其便捷封装，三者均等待完整响应接收完毕后返回 `Response`。如果需要先读取响应头再分块读取响应体，请使用 `http.stream`。自定义非 HTTP 协议请参见 [TCP 套接字](/stdlib/057_net)。

## 成员

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `http.request(method, url, body = null, headers = [], timeout_ms = 30000, ignore_cert_error = false, max_body_bytes = 0)` | `Response` | 10100～10109、10113 | 发送 HTTP/HTTPS 请求并等待完整响应返回（包含状态码、响应头和响应体）；`body` 规则与 `http.post` 相同 |
| `http.get(url, headers = [], timeout_ms = 30000)` | `Response` | 10100～10105、10109、10113 | 发送 GET 请求并等待完整响应；省略 `headers` 时不附加额外请求头 |
| `http.post(url, body, headers = [], timeout_ms = 30000)` | `Response` | 10100～10105、10109、10113 | 发送 POST 请求。`body` 接受 `Bytes` 或 `Json`（自动序列化为文本发送）；省略 `headers` 时不附加额外请求头 |
| `http.stream(url, headers = [], timeout_ms = 30000)` | `HttpStream` | 10100～10105、10109、10120～10122 | 发送 GET 请求并在收到响应头后立即返回 `HttpStream` 句柄，响应体通过 `HttpStream.read(max_bytes)` 分块读取；句柄在作用域结束时自动关闭 |

`http.get` 与 `http.post` 分别等价于固定方法为 `GET` 或 `POST`、其余可选开关保持默认的 `http.request`。

各函数的参数顺序保持一致（`get` 与 `stream` 无 `body` 参数）：依次为 `url`、`body`、`headers`（默认空表）和 `timeout_ms`（默认 `30000` 毫秒）。如需发送认证头，将 `"Header-Name: value"` 加入 `headers` 即可。

当请求体是 JSON 时，可以直接向 `body` 传入 `Json` 对象（原树不会被修改，可重复发送）；字符串需先调用 `.to_bytes()` 转为 `Bytes`，二进制数据则直接传入 `Bytes`。具体构造方式见[读写 JSON](/stdlib/056_json)。

```nf
let page:Response = http.get("http://example.com/")
if (page.status == 200) {
    console.print(length(page.body), text.from_bytes(page.body.slice(0, 40)))
}
```

## 方法

`method` 参数支持 7 个 HTTP 方法：`GET`、`POST`、`PUT`、`DELETE`、`PATCH`、`HEAD`、`OPTIONS`。输入不区分大小写，发送时统一转为大写；传入其他方法名会立即抛出 10108，并在消息中附带该方法名。

```nf
let a:Response = http.request("get", "http://example.com/")
let b:Response = http.request("DELETE", "http://example.com/item/7")
console.print(a.status, b.status)
```

使用 `HEAD` 方法时，响应仅包含状态码与响应头，`body` 为空，适合在下载前先检查资源大小。

## 请求头

`headers` 为 `list<string>`，每项表示一行请求头，格式为 `"名字: 值"`（与 `Response.headers` 一致）；传入空列表或 `null` 表示不附加自定义请求头。

内部按第一个冒号拆分头部名称与值，并去除名称两端及值左端的空白。以下情况会抛出 10109（消息会指明出错行号）：缺少冒号、冒号前为空、包含回车或换行符（防止请求头注入），或单行长度超过 4096 字符。此外，请仅在请求头名称和值中使用 ASCII 字符：实测在 Windows 10 上，非 ASCII 字符会被系统按本地代码页转换，导致发送字节与 UTF-8 不一致。

```nf
let hs:list<string> = [
    "Authorization: Bearer abc123",
    "Accept: application/json",
    "X-Test-Round: 7"
]
let body:Bytes = "{\"name\":\"dev-7\"}".to_bytes()
let r:Response = http.request("POST", "http://127.0.0.1:8080/api", body, hs)
console.print(r.status, length(r.headers))
```

`Content-Length` 与 `Host` 由系统自动补全，无需手动添加。

## 应答的大小

`max_body_bytes` 用于限制允许接收的最大响应体字节数。超过上限时会抛出 10106（消息包含上限值与实际接收字节数），整个请求中止而不返回不完整的响应体。传 `0` 或省略表示不限制；传负数会抛出 10107。

```nf
let r:Response = http.request("GET", "http://127.0.0.1:8080/big", null, [], 60000, false, 1048576)
console.print(length(r.body))
```

压缩响应会在解压后写入 `Response.body`，而 `Response.headers` 中的 `Content-Encoding` 会原样保留。

`gzip` 由系统 WinHTTP 解压（需 Windows 8.1 及以上版本，旧系统跳过发送 `Accept-Encoding: gzip`）；`deflate` 由标准库自行解压（同时支持 zlib 包裹流与 raw deflate 流，不校验 zlib 的 Adler-32）。

`max_body_bytes` 按**解压后**的大小计算，超限同样抛 10106；若 `deflate` 正文解压失败则抛 10113。

## 证书

HTTPS 的加密、证书校验和重定向均由系统 WinHTTP 处理；证书校验失败时抛出 10101，并附带系统原始错误码。

将 `ignore_cert_error` 设为 `true` 会跳过五类证书错误：未知签发者、域名不匹配、证书过期或未生效、用途不符以及弱签名算法。该参数默认为 `false`，且仅对当前这一次请求生效（适合测试环境中的自签证书设备），不影响超时与响应体大小限制。

```nf
let r:Response = http.request("GET", "https://192.168.1.10/api/status", null, [], 5000, true)
console.print(r.status)
```

## 重定向与凭据

由于自动跟随重定向可能将敏感请求头转发至另一台主机，因此当 `headers` 中包含 `Authorization`、`Cookie` 或 `Proxy-Authorization` 之一时，该次请求不会自动跟随重定向，而是直接返回 `30x` 响应（可从 `Response.headers` 中读取 `Location`），由调用方决定后续行为。不含上述三个请求头的请求则照常自动跟随重定向。

```nf
let hs:list<string> = ["Authorization: Bearer abc123"]
let first:Response = http.request("GET", "http://127.0.0.1:8080/start", null, hs)
console.print(first.status)
for (line:string in first.headers) {
    if (line.starts_with("Location:")) {
        console.print(line)
    }
}
```

## Cookie

标准库不内置 Cookie 持久化管理。如需在连续请求间维持会话，可从上一个响应头中提取 `Set-Cookie`，并手动拼接为后续请求的 `Cookie` 头：

```nf
let jar:list<string> = []

method collect(r:Response) {
    for (line:string in r.headers) {
        if (line.starts_with("Set-Cookie:")) {
            let cut:int = line.index_of(";")
            let last:int = length(line)
            if (cut < 0) {
                jar.add(line.slice(11, last).trim())
            } else {
                jar.add(line.slice(11, cut).trim())
            }
        }
    }
}
```

可以将 `collect` 这类辅助函数封装到包中，方便在多个工程里复用。

## 超时

HTTP 请求会阻塞当前线程，因此四个函数均支持 `timeout_ms` 参数。该超时值覆盖域名解析、建立连接、发送请求与接收响应四个阶段（与 `net.connect` 不同，`http` 组的超时包含域名解析阶段，见 [TCP 套接字](/stdlib/057_net)）。

如果需要边等待响应边定期发送心跳，可启动单独的线程执行心跳逻辑（见[线程](/stdlib/067_thread)）。各线程维护独立的内部临时缓冲，并发请求互不干扰：

```nf
method beat(take url:string):int {
    let n:int = 0
    while (n < 20) {
        let r:Response = http.request("POST", url, null, [], 3000)
        console.print(r.status)
        time.sleep(5000)
        n = n + 1
    }
    return n
}

let t:Thread<int> = thread.start(beat, "http://127.0.0.1:8080/heartbeat")
let data:Response = http.request("GET", "http://127.0.0.1:8080/export", null, [], 60000)
let sent:int = t.wait()
console.print(data.status, sent)
```

由于当前版本不支持从外部向线程发送取消信号，心跳次数需要由工作函数自行控制。

## 网址

`url` 参数仅接受 `http://` 和 `https://` 协议前缀，其他协议会被拒绝。查询参数按常规 URL 格式书写即可：

```nf
let q:Response = http.get("http://example.com/search?word=甲")
console.print(q.status)
```

## 流式接收

`http.stream` 仅发送 GET 请求并在收到响应头后立即返回 `HttpStream` 句柄，响应体保留在网络流中，由调用方按需分块读取。该句柄独占本次请求的会话、连接和请求三个系统句柄。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `HttpStream.read(max_bytes)` | `Bytes` | 10120、10121 | 最多读取 `max_bytes` 字节并返回新字节块；返回空块表示正文已读完。`max_bytes` 会被钳制到 `1～4096`（不抛错） |
| `HttpStream.header(name)` | `string` | 10120 | 不区分大小写地获取第一个匹配的响应头值；不存在时返回 `null` |
| `HttpStream.header_all(name)` | `list<string>` | 10120 | 不区分大小写地按响应顺序返回所有同名响应头的值列表；不存在时返回空列表 |
| `HttpStream.close()` | 没有 | 10120 | 立即释放流式请求持有的三个系统句柄。**与其他系统句柄的幂等 `close()` 不同，重复调用会抛 `10120`**；未显式关闭时将在作用域结束自动关闭 |

`HttpStream` 属于独占句柄，不可复制，也不能存入容器。关闭后句柄变为空值，继续读取或查询响应头都会抛出 10120。每次 `read(max_bytes)` 仅执行一轮底层读取，返回当前可用的数据（不超过上限）；如需读完全部正文，请在循环中持续读取直至返回空字节块：

```nf
let s:HttpStream = http.stream("http://example.com/big")
console.print(s.header("Content-Type"))
let total:int = 0
while (true) {
    let chunk:Bytes = s.read(4096)
    if (length(chunk) == 0) {
        break
    }
    total = total + length(chunk)
}
console.print(total)
```

## Response

`Response` 是一个包含 3 个字段的 `struct`，并提供了 2 个查询响应头的方法：

| 字段 | 类型 | 说明 |
| --- | --- | --- |
| `status` | `int` | HTTP 状态码（如 `200`、`404`）。`4xx` 和 `5xx` 状态码不会抛出错误，需自行判断 |
| `headers` | `list<string>` | 响应头行列表，每行格式为 `"名字: 值"` |
| `body` | `Bytes` | 完整的响应体字节数据；编码解析由调用方负责 |

| 写法 | 返回 | 说明 |
| --- | --- | --- |
| `Response.header(name)` | `string` | 不区分大小写地查询第一个匹配的响应头值，并去除两端空白；不存在时返回 `null` |
| `Response.header_all(name)` | `list<string>` | 不区分大小写地按原顺序返回所有同名响应头的值列表；不存在时返回空列表 |

这两个方法仅读取 `Response.headers` 字段且不会修改原列表，返回的值为新分配的数据，销毁 `Response` 后仍可安全使用。

```nf
let r:Response = http.get("http://example.com/")
console.print(r.header("Content-Type"))
console.print(length(r.header_all("Set-Cookie")))
```

`body` 的类型是 `Bytes`，相关操作和错误码请参见[字节块](/stdlib/047_bytes)。

## 出错的时候

`net` 与 `http` 共用网络错误码表（共 14 个，完整列表见[错误信息索引](/tools/060_errors)）。底层系统错误码按类别归入对应错误码，同时在错误消息中保留系统原始错误码：

```text
error (10101): cannot connect to this address (system code 10061)
error (10103): cannot resolve http://nef-没有这个域名.invalid/ (system code 12007)
```

其中 `10100` ~ `10105` 为 `net` 与 `http` 共用，`10106` ~ `10109` 与 `10113` 由 `http.request` 产生，`10120` ~ `10122` 仅由 `http.stream` 及其成员抛出：

| 错误码 | 说的是 |
| --- | --- |
| 10100 | 默认网络错误：系统错误码未映射到具体分类时使用，消息仍附带系统原始错误码 |
| 10101 | 无法连接目标地址：包括连接被拒绝、无路由、主机/网络不可达及 TLS/证书校验失败 |
| 10102 | 等待超时：任一阶段耗时超过指定的 `timeout_ms` |
| 10103 | 域名解析失败，消息中附带完整网址 |
| 10104 | 地址或端口非法：端口越界或无法解析主机名 |
| 10105 | 连接不可用：对端已关闭连接，或收发途中连接断开 |
| 10106 | 响应体超过 `max_body_bytes`，消息中包含上限与实际接收字节数 |
| 10107 | `max_body_bytes` 为负数 |
| 10108 | `method` 不在允许的 7 个方法名之中，消息附带传入的方法名 |
| 10109 | `headers` 中某一行格式不合法，消息指明出错行号 |
| 10113 | `Content-Encoding: deflate` 的响应体不是合法的 deflate 流，无法解压 |
| 10120 | 流式句柄已关闭、为空或已失效（读取、查头、重复关闭均可能抛出） |
| 10121 | 读取流式响应体失败，消息附带系统原始错误码 |
| 10122 | 打开的流式句柄数量过多，句柄表无法继续扩容 |

这 14 个错误码均可通过 `catch` 捕获（参见[错误处理](/learn/031_errors)）：

```nf
try {
    let page:Response = http.request("GET", "http://127.0.0.1:9/", null, [], 1000)
    console.print(page.status)
} catch (code, msg, at, trace) {
    console.print("没取到:", code)
}
```

## 未提供的能力

- **不支持分块读取（`request`/`get`/`post`）**：这三者会接收完整响应体到 `Response.body`（可用 `max_body_bytes` 限制大小）。如需流式读取请使用 `http.stream`，仅查询响应头请使用 `HEAD`。
- **不支持自定义根证书文件**：如需信任自签证书设备，可将证书导入系统受信任根证书存储（`certutil -addstore`，需管理员权限），或为单次请求设置 `ignore_cert_error = true`。
- **不支持异步 API 或定时器**：请求会阻塞当前线程，如需并行请使用[线程](/stdlib/067_thread)。

## 参见

- [TCP 套接字](/stdlib/057_net)：对方使用的不是 HTTP 协议时用它自己定义协议
- [字节块](/stdlib/047_bytes)：`http.request` 的正文与 `Response.body` 的类型
- [文本处理](/stdlib/046_text)：`text.from_bytes` 把响应体转换成文本
- [读写 JSON](/stdlib/056_json)：把应答正文拆成值，也把要发出去的那一棵写成文本
- [线程](/stdlib/067_thread)：一边等应答、一边做别的
- [错误信息索引](/tools/060_errors)：10100 段错误码与对应的报错原文
