// Live check of the web_test layer: start a browser, connect, send two browser-level commands,
// then open one page and attach, read the title, and save a screenshot.
//
// Run from the repository root with a browser path, an empty profile directory and the page URL:
//
//	./nf.exe webtest/selftest/live_check.nf "C:/Program Files/Google/Chrome/Application/chrome.exe" /tmp/profile file:///<repo>/webtest/fixtures/form.html
//
// Clean shutdown returns exit code 0. This check starts a real browser, so it is not grouped with
// socket_check.nf and page_check.nf: those do not start a browser and use no network.
//
// The shape of reply fields (sessionId under result, one message split into fragments) was captured once
// in the four texts under selftest/data; checks that do not start a browser use that data.
//
// The names exe, profile and start_url are used several times in a row: library parameters are read-only
// borrows, so the caller keeps its names after passing them in.

import wt from "libs/web_test"

let exe:string = args[0]
let profile:string = args[1]
let start_url:string = args[2]
let shot:string = profile + "/live.png"
console.print("起这个浏览器:", exe)

let browser:wt.Browser = wt.start(exe, profile, 8000, 5000)
console.print("调试端口:", browser.port())

// 1. a browser-level command: the field under result in its reply can be read
let first:string = browser.call("Browser.getVersion", "{}")
let product:string = wt.reply_field(first, "product")
if (product == null) {
    console.print("第一条答复里没有 product:", wt.first_chars(first, 120))
    exit (1, "Browser.getVersion 交不回 product")
}
console.print(" Browser.getVersion 返回:", product)

// 2. command ids advance and replies are matched by id
let second:string = browser.call("Target.getTargets", "{}")
if (!second.contains("\"id\":2")) {
    console.print("第二条答复认不出自己的号:", wt.first_chars(second, 120))
    exit (1, "第二条答复的号对不上")
}
if (!second.contains("targetInfos")) {
    console.print("第二条答复里没有 targetInfos:", wt.first_chars(second, 120))
    exit (1, "Target.getTargets 没返回那份列表")
}
console.print("过  两条命令都按号认出来了")

// 3. open one page and attach: a Page is returned, its index is recorded in the library, and commands still use this connection
let page:wt.Page = browser.open_page(start_url)
let session:string = page.session_id()
if (length(session) != 32) {
    console.print("sessionId 看着不对:", session)
    exit (1, "开一页那一步取不到 sessionId")
}
console.print("通过  打开一页并附加到它，sessionId 是 32 个字符")

// 4. a page-level command reached the page: the title came from it
let title:string = page.read_title()
if (title != "登录") {
    console.print("标题读成:", wt.first_chars(title + "|", 60))
    exit (1, "Page 那一层的 Runtime.evaluate 没读到标题")
}
console.print("过  页面层的命令走到了（读得出那一页的标题）")

// 5. save a screenshot to a file
// The navigation reply only says navigation started; an immediate screenshot reports
// {"error":{"code":-32000,"message":"Not attached to an active page"}} (verified), so open_page waits for complete before returning.
page.screenshot(shot)
let head:Bytes = file.read_bytes(shot)
if (head[0] as int != 137) {
    console.print("png 的头一格不对:", head[0])
    exit (1, "截图落出来的不是 png")
}
console.print("过  截图落成 png，", length(head), "个字节")

browser.close()
console.print("过  起浏览器、连上、两条命令、开一页、截一张图，全收干净")
