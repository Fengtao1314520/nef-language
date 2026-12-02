// Live site check: start a real browser, open a real site, read it, click a link and take a screenshot.
//
// Run from the repository root with two arguments: browser path and an empty profile directory:
//
//	./nf.exe webtest/selftest/site_check.nf "C:/Program Files/Google/Chrome/Application/chrome.exe" /tmp/profile
//
// The difference from element_check.nf: that check opens two local pages in webtest/fixtures with shapes we control;
// this one opens a third-party site whose shape we do not control. Only four stable facts are checked:
// the URL opens, title and full-page text can be read, the page has links, and clicking one navigates.
// Specific text is not checked: example.com returns different languages on different machines (verified: one machine
// returned Spanish with no `<h1>`, so finding by `h1` returned a null handle).
// The three link steps (4-6) use iana.org: on 2026-11-01 example.com's HTML contained no `<a>`,
// and the old link to iana.org was gone. Instead, navigate to iana.org's help page on the same connection
// (`/domains/example` now redirects to `/help/example-domains`, so the final URL is written directly),
// count links there, read the href and click to verify navigation.
//
// No network or an unresponsive site: this check **fails** and says "no network or the site is down; this check was not verified".
// It is never silently skipped: a skipped check is no check.

import wt from "libs/web_test"

method check_true(name:string, got:boolean):boolean {
    if (!got) {
        console.print("失败  " + name, "要真，给的是假")
        return false
    }
    console.print("通过  " + name)
    return true
}

method check_int(name:string, got:int, want:int):boolean {
    if (got != want) {
        console.print("失败  " + name, "给", got, "要", want)
        return false
    }
    console.print("通过  " + name)
    return true
}

let bad:int = 0
let exe:string = args[0]
let profile:string = args[1]
let shot:string = profile + "/site.png"

let browser:wt.Browser = wt.start(exe, profile, 8000, 15000)
console.print("这一趟连的是:", browser.product())

// 1. Open a page. A network or DNS failure throws; report it clearly before exiting.
let page:wt.Page = null
try {
    page = browser.open_page("https://example.com/", 15000)
} catch (code, msg, at) {
    console.print("没网或那一家没开门，这一条没验到：", msg)
    browser.close()
    exit (1, "开 https://example.com/ 没成：" + msg)
}
let here:string = page.read_url()
if (!here.contains("example.com")) {
    console.print("开的网址不对：", here)
    browser.close()
    exit (1, "没网或那一家没开门，这一条没验到（网址是 " + here + "）")
}
let ok1:boolean = check_true("一、那一家开起来了，网址对得上", true)
if (!ok1) {
    bad = bad + 1
}

// 2. the title is readable (that piece of text is the same everywhere, so it is stable)
let title:string = page.read_title()
let ok2:boolean = check_true("二、读得出页面标题", title != null && title.contains("Example Domain"))
if (!ok2) {
    bad = bad + 1
}

// 3. full-page text is readable (content is not checked, only that something was read)
let body:string = page.read_body_text()
let ok3:boolean = check_true("三、读得出整页文字", body != null && length(body) > 20)
if (!ok3) {
    bad = bad + 1
}

// 4-5: today that site has no link to click (verified on 2026-11-01: its HTML had no `<a>` and the old iana.org link was gone),
// so the three link steps move to the iana page:
// first navigate there on the same connection, then count links and read the href.
page.navigate("https://www.iana.org/help/example-domains")
page.expect_url_contains("iana.org/help/example-domains", 15000)
page.wait_until_ready(15000)
let ok4:boolean = check_true("四、按 CSS 数得出页面里的链接", page.count_css("a") >= 1)
if (!ok4) {
    bad = bad + 1
}
let link:wt.Element = page.find_element_by_css("a[href='/domains/reserved']")
let href:string = ""
if (link != null) {
    href = link.read_attribute("href")
}
let ok5:boolean = check_true("五、那个链接的 href 读得出来", href == "/domains/reserved")
if (!ok5) {
    bad = bad + 1
}

// 6. click it and navigate to another page (this checks a real navigation: the page changed on the same connection).
// It uses the library's waiting assertion: after the click the old document may still report readyState complete;
// reading the URL immediately would show the old page.
let jumped:boolean = true
if (link == null) {
    jumped = false
    console.print("    这一页上没找到那条链接")
} else {
    link.click()
    try {
        page.expect_url_contains("/domains/reserved", 15000)
    } catch (c1, m1, at1) {
        jumped = false
        console.print("    停在：", page.read_url())
    }
}
let ok6:boolean = check_true("六、点那个链接真的跳出去了", jumped)
if (!ok6) {
    bad = bad + 1
}
console.print("    到了：", page.read_url())

// 6b. wait for the page to report complete. Third-party scripts may be slow (that is the site's behavior);
// a miss only records a line, it does not fail the screenshot step.
if (page.read_url().contains("/domains/reserved")) {
    try {
        page.wait_until_ready(8000)
    } catch (c2, m2, at2) {
        console.print("    那一家没报成 complete，只说一句：", m2)
    }
}

// 7. take a screenshot on the destination page and save the PNG
page.screenshot(shot)
let head:Bytes = file.read_bytes(shot)
let ok7:boolean = check_int("七、截图落成 png（头一个字节是 137）", head[0] as int, 137)
if (!ok7) {
    bad = bad + 1
}

// 8. the image is not empty: the destination has more content than example.com, so the byte count should be in the thousands
let ok8:boolean = check_true("八、截出来的 png 有内容", length(head) > 1000)
if (!ok8) {
    bad = bad + 1
}

browser.close()
console.print("—— 自测跑完，失败", bad, "处")
if (bad > 0) {
    exit (1, "真网站那一条有 " + number.to_string(bad) + " 处不对")
}
console.print("all passed")
