// Live check of the layer above web_test (locators, actions, assertions, waits): start a browser, open two local pages,
// and exercise nearly every exported member (`page_at` and `current_browser` are covered by TestWebTestRunCheck).
//
// Run from the repository root with three arguments: browser path, an empty profile directory and the fixtures directory:
//
//	./nf.exe webtest/selftest/element_check.nf "C:/Program Files/Google/Chrome/Application/chrome.exe" /tmp/profile <repo>/webtest/fixtures
//
// The two pages in webtest/fixtures have the shape this check needs: the form page has a login, a notice that
// disappears after half a second, and a block that appears after 400 ms; the list page has three rows, two links,
// a hidden block, a disabled button, a 120x40 box and a block far below the fold.
//
// Each check prints one PASS line; all passed prints a final "all passed" with exit code 0; a failure prints the details and
// exits with code 1.

import wt from "libs/web_test"

method check_text(name:string, got:string, want:string):boolean {
    // A text read from the library may be a null handle (missing attribute or element), while text comparison needs content;
    // comparing a null handle would trigger runtime 10092, so check for null first.
    if (got == null) {
        console.print("失败  " + name, "读到的是空句柄，要的是「" + want + "」")
        return false
    }
    if (got != want) {
        console.print("失败  " + name, "给", got, "要", want)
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

method check_true(name:string, got:boolean):boolean {
    if (!got) {
        console.print("失败  " + name, "要真，给的是假")
        return false
    }
    console.print("通过  " + name)
    return true
}

let bad:int = 0
let exe:string = args[0]
let profile:string = args[1]
let fixdir:string = args[2]

let browser:wt.Browser = wt.start(exe, profile, 8000, 5000)
let shot:string = profile + "/element.png"

// -- form page --
let form:wt.Page = browser.open_page("file:///" + fixdir + "/form.html")

let ok1:boolean = check_text("一、read_title 读出表单页的标题", form.read_title(), "登录")
if (!ok1) {
    bad = bad + 1
}
let ok2:boolean = check_true("二、read_url 里带着那一份页面的名字", form.read_url().contains("form.html"))
if (!ok2) {
    bad = bad + 1
}
let ok3:boolean = check_true("三、read_body_text 里有页面上的字", form.read_body_text().contains("登录"))
if (!ok3) {
    bad = bad + 1
}

// 4-6: a locator returns an element; the element writes and reads its own text
let name_el:wt.Element = form.find_element_by_css("#name")
let ok4:boolean = check_true("四、find_element_by_css 返回一个元素", name_el != null)
if (!ok4) {
    bad = bad + 1
}
name_el.write_text("nef")
let ok5:boolean = check_text("五、元素上 write_text 之后 read_text 读得回", name_el.read_text(), "nef")
if (!ok5) {
    bad = bad + 1
}
let ok6:boolean = check_text("六、Page 上那份同名快捷读到的与元素一样", form.read_text_css("#name"), "nef")
if (!ok6) {
    bad = bad + 1
}

// 7: a miss returns a null handle, not an error
let ok7:boolean = check_true("七、找不到的那一个返回空句柄", form.find_element_by_css("#没有这一个") == null)
if (!ok7) {
    bad = bad + 1
}

// 8-10: password shortcut on Page, click through the element, assertion on the element with a wait
form.write_text_css("#pass", "1234")
form.find_element_by_css("#submit").click()
let tip_el:wt.Element = form.find_element_by_css("#tip")
let ok8:boolean = check_text("八、点元素真的触发了页面里的监听", tip_el.read_text(), "欢迎, nef")
if (!ok8) {
    bad = bad + 1
}
tip_el.expect_text("欢迎, nef")
let ok9:boolean = check_true("九、expect_text 读到对的字就过（它自带一段短等待）", true)
if (!ok9) {
    bad = bad + 1
}

// 10: an attribute is readable (#tip carries data-mark="tip" on this page)
let ok10:boolean = check_text("十、read_attribute 读出 data-mark", tip_el.read_attribute("data-mark"), "tip")
if (!ok10) {
    bad = bad + 1
}

// 11: wait for a notice that removes itself after 500 ms
let banner_el:wt.Element = form.find_element_by_css(".banner")
if (banner_el != null) {
    banner_el.expect_gone(3000)
}
let ok11:boolean = check_true("十一、expect_gone 等到那条提示自己消失", form.find_element_by_css(".banner") == null)
if (!ok11) {
    bad = bad + 1
}

// 12: the code for a failed assertion
let code_206:int = -1
try {
    form.expect_text_css("#name", "不是这两个字", 300)
} catch (c1, m1, at1) {
    code_206 = c1
}
let ok12:boolean = check_int("十二、断言不通过报 206", code_206, 206)
if (!ok12) {
    bad = bad + 1
}

// 13: wait for an element that never arrives; the limit reports 205
let code_205:int = -1
try {
    form.wait_for_element_by_css("#没有这一个", 400)
} catch (c2, m2, at2) {
    code_205 = c2
}
let ok13:boolean = check_int("十三、等不到元素报 205", code_205, 205)
if (!ok13) {
    bad = bad + 1
}

// 14-15: the block that appears after 400 ms; wait for it, then verify visibility
let late_el:wt.Element = form.wait_for_element_by_css("#arrived", 3000)
let ok14:boolean = check_text("十四、wait_for_element_by_css 等到后出来的那一块", late_el.read_text(), "后出来的那块")
if (!ok14) {
    bad = bad + 1
}
late_el.expect_visible(1000)
let ok15:boolean = check_true("十五、expect_visible 验它看得见", true)
if (!ok15) {
    bad = bad + 1
}

// -- list page --
let rows_page:wt.Page = browser.open_page("file:///" + fixdir + "/list.html")

let ok16:boolean = check_int("十六、count_css 数得出三行", rows_page.count_css(".row"), 3)
if (!ok16) {
    bad = bad + 1
}
let ok17:boolean = check_int("十七、count_xpath 数得出两个链接", rows_page.count_xpath("//a"), 2)
if (!ok17) {
    bad = bad + 1
}
let ok18:boolean = check_int("十八、count_text 数得出那一行", rows_page.count_text("第二行"), 1)
if (!ok18) {
    bad = bad + 1
}

// 19-21: plural locators return a list of elements. Two language rules are exercised here:
// indexed reads give a read-only borrow (`rows[1].read_text()`, `rows[1].click()` both work and the position stays),
// text bound to a name shares one block with no copy; mutable values must be removed; for iteration is also a read-only borrow and the list stays full.
let rows:list<wt.Element> = rows_page.find_elements_by_css(".row")
let seen:int = 0
for (el:wt.Element in rows) {
    if (el != null) {
        seen = seen + 1
    }
}
let ok19:boolean = check_int("十九、find_elements_by_css 返回三个元素，for 走完列表还是满的", seen + length(rows), 6)
if (!ok19) {
    bad = bad + 1
}
let ok20:boolean = check_text("二十、列表里第二个元素读得出自己的字", rows[1].read_text(), "第二行")
if (!ok20) {
    bad = bad + 1
}
rows[1].click()
let ok21:boolean = check_text("二十一、点列表里那一个，页面记下的是第二行", rows_page.read_text_css("#tip"), "点到第二行")
if (!ok21) {
    bad = bad + 1
}

// 22-23: locate by visible text, read an attribute by XPath
let ok22:boolean = check_text("二十二、按可见文字定位到的那一个读出来就是那段字", rows_page.find_element_by_text("第三行").read_text(), "第三行")
if (!ok22) {
    bad = bad + 1
}
let ok23:boolean = check_text("二十三、XPath 取第二个链接的 href", rows_page.find_element_by_xpath("//a[2]").read_attribute("href"), "/b")
if (!ok23) {
    bad = bad + 1
}

// 24: double-click
rows_page.find_element_by_css("#box").double_click()
let ok24:boolean = check_text("二十四、double_click 触发页面的 dblclick", rows_page.read_text_css("#tip"), "双击过了")
if (!ok24) {
    bad = bad + 1
}

// 25-26: visible and enabled
let ok25:boolean = check_true("二十五、is_visible：画出来的看得见、display:none 的看不见", rows_page.find_element_by_css("#box").is_visible() && !rows_page.find_element_by_css("#hidden").is_visible())
if (!ok25) {
    bad = bad + 1
}
let ok26:boolean = check_true("二十六、is_enabled：disabled 的那个不能用、输入框能用", !rows_page.find_element_by_css("#dis").is_enabled() && rows_page.find_element_by_css("#search").is_enabled())
if (!ok26) {
    bad = bad + 1
}

// 27: the box's four numbers (hard-coded 120x40 on the page)
let box:list<float> = rows_page.find_element_by_css("#box").read_box()
let ok27:boolean = check_true("二十七、read_box 报得出宽 120、高 40", length(box) == 4 && box[2] >= 119.0 && box[2] <= 121.0 && box[3] >= 39.0 && box[3] <= 41.0)
if (!ok27) {
    bad = bad + 1
}

// 28: hover (the page changes the class only on mouseenter)
let off_el:wt.Element = rows_page.find_element_by_css("#off")
off_el.hover()
let ok28:boolean = check_text("二十八、hover 真的让页面收到 mouseenter", off_el.read_attribute("class"), "on")
if (!ok28) {
    bad = bad + 1
}

// 29: press a key (click the input first so it has keyboard focus)
rows_page.find_element_by_css("#search").click()
rows_page.press_key("Enter")
let ok29:boolean = check_text("二十九、press_key 落到聚焦的那个输入框", rows_page.read_text_css("#keylog"), "键:Enter")
if (!ok29) {
    bad = bad + 1
}

// 30: click by coordinates (computed from the box)
let zone_box:list<float> = rows_page.find_element_by_css("#zone").read_box()
rows_page.click_at((zone_box[0] + zone_box[2] / 2.0) as int, (zone_box[1] + zone_box[3] / 2.0) as int)
let ok30:boolean = check_text("三十、click_at 用坐标点到那一个块", rows_page.read_text_css("#tip"), "点过坐标")
if (!ok30) {
    bad = bad + 1
}

// 31: scroll into view (the block is a thousand pixels below). This runs after all clicks and keys:
// after scrolling, earlier blocks leave the viewport, so coordinate clicks would miss (verified).
let tail_el:wt.Element = rows_page.find_element_by_css("#tail")
let before_y:float = tail_el.read_box()[1]
tail_el.scroll_into_view()
let after_y:float = tail_el.read_box()[1]
let ok31:boolean = check_true("三十一、scroll_into_view 把最下面那块滚上来", after_y < before_y)
if (!ok31) {
    bad = bad + 1
}

// 32: URL and title assertions
rows_page.expect_url_contains("list.html")
rows_page.expect_title("列表")
let ok32:boolean = check_true("三十二、expect_url_contains 与 expect_title 都过", true)
if (!ok32) {
    bad = bad + 1
}

// 33: two handles, one connection
let ok33:boolean = check_int("三十三、page.get_browser() 那一只与 start 那一只同一条连接", rows_page.get_browser().port(), browser.port())
if (!ok33) {
    bad = bad + 1
}

// 34: both pages are still connected
let ok34:boolean = check_true("三十四、list_pages 数得出两页以上", length(browser.list_pages()) >= 2)
if (!ok34) {
    bad = bad + 1
}

// 35: screenshot
rows_page.screenshot(shot)
let head:Bytes = file.read_bytes(shot)
let ok35:boolean = check_int("三十五、screenshot 落成 png", head[0] as int, 137)
if (!ok35) {
    bad = bad + 1
}

// 36: the page is still there after reload (same index, same connection)
rows_page.reload()
rows_page.wait_until_ready(3000)
let ok36:boolean = check_text("三十六、reload 之后标题还在", rows_page.read_title(), "列表")
if (!ok36) {
    bad = bad + 1
}

// 37: wait for a browser notification. Attaching enabled the Page domain for this page;
// the reload above must have sent Page.loadEventFired -- frames without an id are skipped while matching replies,
// and stored in package state for the upper layer.
let beat:string = rows_page.wait_event("Page.loadEventFired", 3000)
let ok37:boolean = check_true("三十七、wait_event 等得到那条通知", beat != null && beat.contains("Page.loadEventFired"))
if (!ok37) {
    bad = bad + 1
}

// 38-39: close one tab. Opening a page adds one; closing removes one. The count is of browser targets,
// not package page indices (indices are not reused; that rule is checked here).
let before:int = length(browser.list_pages())
let extra:wt.Page = browser.open_page("file:///" + fixdir + "/list.html")
let ok38:boolean = check_int("三十八、开一页之后多一个标签页", length(browser.list_pages()), before + 1)
if (!ok38) {
    bad = bad + 1
}
extra.close()
time.sleep(300)
let ok39:boolean = check_int("三十九、close 之后回到原来那一个数", length(browser.list_pages()), before)
if (!ok39) {
    bad = bad + 1
}

browser.close()
console.print("—— 自测跑完，失败", bad, "处")
if (bad > 0) {
    exit (1, "定位、动作、断言那一面有 " + number.to_string(bad) + " 处不对")
}
console.print("all passed")
