// The first web_test example: a Nef program starts a browser, fills a form,
// clicks submit, reads the page notice and takes a screenshot.
//
// Run from the repository root with three arguments: browser path, an empty profile directory and the local page directory:
//
//	./nf.exe webtest/examples/form_login.nf "C:/Program Files/Google/Chrome/Application/chrome.exe" /tmp/profile <repo>/webtest/fixtures
//
// This example uses 'a locator returns an element, and actions happen on that element'; the same
// shortcuts on Page (read_text_css, click_css and friends) are used once at the end, both forms mean the same thing.

import wt from "libs/web_test"

let exe:string = args[0]
let profile:string = args[1]
let fixdir:string = args[2]
let shot:string = profile + "/login.png"

// Start a headless browser, connect, open one page. It returns only after that page really starts loading and reports complete.
let browser:wt.Browser = wt.start(exe, profile, 8000, 5000)
console.print("connected browser: ", browser.product())

let page:wt.Page = browser.open_page("file:///" + fixdir + "/form.html")
console.print("opened page: ", page.read_title(), "(", page.read_url(), ")")

// A locator returns elements: both written and read text belong to them
let name_box:wt.Element = page.find_element_by_css("#name")
let pass_box:wt.Element = page.find_element_by_css("#pass")
name_box.write_text("nef")
pass_box.write_text("1234")
console.print("written values: ", name_box.read_text(), " / ", pass_box.read_text())

// Click it. The library computes the element's centre on the page and does one press and release; page listeners see it.
page.find_element_by_css("#submit").click()

// expect_ methods carry a short wait: they read repeatedly and report 206 if the value still differs at the limit.
let tip:wt.Element = page.find_element_by_css("#tip")
tip.expect_text("欢迎, nef")
console.print("page notice: ", tip.read_text(), "(data-mark = ", tip.read_attribute("data-mark"), ")")

// The notice disappears after half a second: wait for it if present, pass directly if already gone.
let banner:wt.Element = page.find_element_by_css(".banner")
if (banner != null) {
    banner.expect_gone(3000)
}
console.print("the notice is gone from the page")

// The same shortcut on Page: use it when a one-step action leaves no handle
page.expect_text_css("#heading", "登录")
console.print("the Page shortcut also read the title")

// Take a screenshot and save the PNG to a file
page.screenshot(shot)
console.print("screenshot saved at: ", shot, ", ", length(file.read_bytes(shot)), " bytes")

// Clean up: disconnect and take the browser process this program started with it
browser.close()
console.print("例子跑完")
