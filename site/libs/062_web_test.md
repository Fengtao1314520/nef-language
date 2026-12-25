# 浏览器驱动库 web_test

`web_test` 是用 Nef 编写的外部库，不随语言工具链默认发布。它让你能够在 Nef 程序中驱动真实浏览器：启动浏览器进程、连接调试端口、收发 Chrome DevTools Protocol（CDP）协议帧，从而打开页面、点击元素、输入文本、读取内容并执行断言。

浏览器支持以无头模式启动，运行期间不显示窗口。该库已在 Chrome 与 Edge 上完成验证，暂未在其他浏览器上测试。

## 安装方式

你需要将 `web_test` 放入工程的 `libs/` 目录，有两种方式：直接复制源码目录，或者先运行以下命令打包成 `.nfpack`，再将产物放入工程的 `libs/`。

```text
nf pack webtest/libs/web_test/web_test.nf -o 你的工程/libs/web_test.nfpack
```

无论采用哪种方式，代码中的引入写法都是 `import wt from "libs/web_test"`。此外，由于 `libs/test_run` 在它的 `nf.json` 中声明依赖 `web_test`，使用测试运行层时需要将两个包一并放入工程。

该包导出三个核心类型：`Browser` 表示已启动的浏览器，`Page` 表示页面，`Element` 表示页面元素。下面是节选用法，完整可运行示例位于仓库的 `webtest/examples/` 目录。

```nef
import wt from "libs/web_test"

let browser:wt.Browser = wt.start("C:/Program Files/Google/Chrome/Application/chrome.exe", "一处空的目录")
let page:wt.Page = browser.open_page("https://example.com")
page.find_element_by_css("#search").write_text("nef")
page.find_element_by_css("#go").click()
page.expect_text_css("#tip", "找到 3 条")
page.screenshot("一处目录/shot.png")
browser.close()
```

下面三张表中的“抛出的错误码”列只列出各成员自身会抛出的错误号。除此之外，任何一次命令往返都可能抛出 `202`（连接中断）、`203`（帧格式错误）、`204`（答复不是合法 JSON 或缺少目标字段）以及 `208`（浏览器返回错误或页面脚本执行报错）。

## `Browser`：一个已经启动的浏览器

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `port()` | `int` | 不抛 | 本次连接使用的调试端口号 |
| `product()` | `string` | 不抛 | 所连接的浏览器版本（例如 `Chrome/155.0.8059.85`、`Edg/155.0.4283.62`） |
| `open_page(url, wait_ms = 3000)` | `Page` | 207 | 打开页面并附加到当前会话，等到页面开始加载且状态变为 `complete` 后返回 |
| `attach_page(targetId)` | `Page` | 不抛 | 附加到已打开的页面（`targetId` 来自 `list_pages()`） |
| `list_pages()` | `list<string>` | 不抛 | 返回当前打开的各页面 `targetId`（仅包含 `type` 为 `page` 的项） |
| `call(method_name, params)` | `string` | 不抛 | 发送本库未封装的 DevTools 命令，返回原始答复文本 |
| `next_message()` | `string` | 不抛 | 读取一条消息正文（包括命令应答与浏览器主动推送的通知） |
| `send_all_bytes(body)` | 没有 | 不抛 | 分块发送字节数据，直至全部发出 |
| `close()` | 没有 | 不抛 | 断开连接并终止由本库启动的浏览器进程；即使忘记调用，程序退出时的清理逻辑也会关闭保存于包状态中的连接与进程句柄 |

## `Page`：一个页面

`Page` 提供了元素定位、交互动作、断言与等待方法。三种定位方式（CSS、XPath 和可见文字）各自提供单数与复数版本：单数版本在未找到时返回空句柄，复数版本返回元素列表，而以 `wait_for_` 开头的方法在超时后会抛出 `205`。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `find_element_by_css` / `_by_xpath` / `_by_text` | `Element` | 不抛 | 查找单个元素；找不到时返回空句柄 |
| `find_elements_by_css` / `_by_xpath` / `_by_text` | `list<Element>` | 不抛 | 返回匹配到的元素列表 |
| `count_css` / `count_xpath` / `count_text` | `int` | 不抛 | 返回匹配到的元素数量 |
| `wait_for_element_by_css` / `_by_xpath` / `_by_text`（超时 = 3000） | `Element` | 205 | 等待元素出现；超时仍未出现时抛出 `205` |
| `click_css` / `click_xpath` / `click_text`、`write_text_*`、`read_text_*`、`expect_text_*` | `read_text_*` 返回 `string`，其余无返回 | `expect_text_*` 报 206，其余无 | 对应 `Element` 上的同名操作，一步完成但不返回 `Element` |
| `navigate(url)`、`reload()`、`wait_until_ready(timeout_ms = 3000)` | 没有 | `wait_until_ready` 超时报 207 | 页面导航、刷新以及等待页面进入可用状态 |
| `read_title()`、`read_url()`、`read_body_text()` | `string` | 不抛 | 分别读取页面标题、当前网址与整页文本 |
| `expect_title` / `expect_url`（整串相等）、`expect_url_contains`（子串匹配） | 没有 | 206 | 带短暂等待的断言；不成立时抛出 `206` |
| `press_key(key_name)`、`click_at(x, y)` | 没有 | 不抛 | 键盘输入与坐标点击；键名支持 Enter、Tab、Escape、Backspace 及单个字母或数字 |
| `screenshot(file_path)` | 没有 | 不抛 | 将当前页面以 PNG 格式保存到指定路径 |
| `close()` | 没有 | 关闭后再读取该 `Page` 报 208 | 关闭当前标签页；页号不回收，关闭后再次读取会抛出 `208` |
| `wait_event(name, timeout_ms = 3000)` | `string` | 209 | 等待浏览器主动推送的通知（例如 `Page.loadEventFired`）；附加页面时库会自动启用 `Page` 域并缓存通知，读取后移除 |
| `session_id()`、`get_browser()` | `string`、`Browser` | 不抛 | 返回当前页面的会话 ID 与所属浏览器 |

## `Element`：页面上的一个元素

`Element` 保存了所属页面、定位方式、查询条件和索引位置，每次操作时都会重新执行查找。因为页面 DOM 可能随时变化，这种设计可以避免持有已失效的旧节点引用。

| 写法 | 返回 | 抛出的错误码 | 说明 |
| --- | --- | --- | --- |
| `click()`、`double_click()`、`hover()` | 没有 | 不抛 | 先将元素滚动到视口中央再计算坐标并派发鼠标事件（避免 800×600 无头视口下事件落空）；`hover` 会先移至左上角一次以触发 `mouseenter` |
| `scroll_into_view()` | 没有 | 不抛 | 将元素滚动至可见区域 |
| `write_text(value)`、`read_text()` | `read_text()` 返回 `string` | 不抛 | 对 `input`、`textarea`、`select` 按值读写，其余元素按文本读写；写入后自动派发 `input` 与 `change` 事件 |
| `read_attribute(name)` | `string` | 不抛 | 读取指定属性值；属性不存在时返回空句柄 |
| `is_visible()`、`is_enabled()` | `boolean` | 不抛 | 检查元素是否可见，以及是否未设置 `disabled` |
| `read_box()` | `list<float>` | 不抛 | 返回元素边界框（左、上、宽、高）；找不到时返回空列表 |
| `expect_text(want, timeout_ms = 3000)`、`expect_visible(timeout_ms = 3000)`、`expect_gone(timeout_ms = 3000)` | 没有 | 206 | 断言方法；超时仍不成立时抛出 `206` |

## 自由函数

除了上述三个类型，`web_test` 还导出一组自由函数和常量：

- `start(exe, profile, port_wait = 8000, io_wait = 5000)`：启动浏览器进程并连接调试端口，返回 `Browser` 实例。
- `wrap_socket(sock)`：将已建立的套接字包装为 `Browser`，主要用于该库的自测场景。
- `page_at(index)`：按页号获取 `Page` 句柄，`libs/test_run` 通过它向测试脚本传递页面。
- `current_browser()`：直接获取当前的浏览器句柄，避免在各处传递 `start` 的返回值。
- 底层辅助函数：`build_frame` 与 `read_frame` 用于协议帧编解码；`handshake_text`、`reply_field`、`png_from_reply`、`first_chars` 分别用于拼接握手文本、提取 JSON 答复字段、解码截图字节和截取文本前缀。
- 本库还导出了 10 个错误码常量（`200` 至 `209`），方便你在 `catch` 分支中按名判断错误类型。

## 本库定义的错误号

语言内置错误码从 `10000` 开始，用户代码与外部库可使用 `0` 到 `9999`。`web_test` 从 `200` 开始顺序分配了以下错误号：

| 错误号 | 触发原因 |
| --- | --- |
| 200 | 浏览器已启动，但超时仍未写出端口文件 |
| 201 | WebSocket 握手返回的状态码不是 101 |
| 202 | 连接中断，或对方提前关闭了连接 |
| 203 | 协议帧格式不正确 |
| 204 | 答复不是合法 JSON，或缺少目标字段 |
| 205 | 等待元素出现超时 |
| 206 | 断言未通过 |
| 207 | 页面未能进入可用状态（`readyState` 超时仍非 `complete`） |
| 208 | 浏览器对命令回复了 `error`，或页面脚本执行报错 |
| 209 | 等待浏览器主动推送的通知超时 |

## 限制：一个进程只能连一个浏览器

当前实现把连接句柄与进程句柄保存在 `web_test.nf` 顶层的 `Link` 中，三个类型的成员都通过它收发命令。因为在 Nef 中，`this` 是方法接收者的只读借用，不能转移所有权（编译器原文：`'this' is a read-only borrow of the method receiver and cannot be handed out`），所以 `Page` 无法持有 `Browser` 的引用，`Element` 也无法持有 `Page` 的引用。

同时，由于包门面只能导出本包定义的类型，`Browser` 句柄不能存入 `libs/test_run` 的字段，运行层只能按页号调用 `page_at` 取回页面句柄。因此，如果同一进程内再次启动第二个浏览器，会直接覆盖第一个浏览器的连接状态。

## 参见

- [用例运行层 test_run](/libs/063_test_run)：构建在 `web_test` 之上的用例组织框架
- [TCP 套接字](/stdlib/057_net)：WebSocket 握手与协议帧收发基于 `net.connect` 返回的套接字
- [HTTP 客户端](/stdlib/058_http)：不涉及浏览器时的 HTTP 请求写法
- [多个文件](/reference/042_modules)：`libs/` 目录与 `.nfpack` 容器规则
