// The second web_test example: walk a table's rows with a list of elements, then hold one element for use.
//
// Run from the repository root with the same three arguments as the first example:
//
//	./nf.exe webtest/examples/list_rows.nf "C:/Program Files/Google/Chrome/Application/chrome.exe" /tmp/profile <repo>/webtest/fixtures
//
// This example shows what an element list does:
// 1. for iteration hands over read-only borrows; the list stays full afterwards;
// 2. an indexed read also gives a read-only borrow: `rows[1].read_text()` works and the position stays;
//    text bound to a name shares one block with no copy; only mutable values must be removed (`remove_at`).

import wt from "libs/web_test"

let exe:string = args[0]
let profile:string = args[1]
let fixdir:string = args[2]

let browser:wt.Browser = wt.start(exe, profile, 8000, 5000)
let page:wt.Page = browser.open_page("file:///" + fixdir + "/list.html")
console.print("this page: ", page.read_title(), ", ", page.count_css(".row"), " rows, ", page.count_xpath("//a"), " links")

// 1. Walk the whole list: read each row's text and click it
let rows:list<wt.Element> = page.find_elements_by_css(".row")
for (row:wt.Element in rows) {
    if (row != null) {
        let line:string = row.read_text()
        console.print("  row '", line, "' is at y=", row.read_box()[1])
        row.click()
        console.print("    notice after click: ", page.read_text_css("#tip"))
    }
}
console.print("after walking, the list still has ", length(rows), " elements")

// 2. Only read one element: reading a position does not take it, so the list stays full
console.print("second row reads as '", rows[1].read_text(), "'")

// Call all three locator kinds once
console.print("row by visible text: ", page.find_element_by_text("第三行").read_text())
console.print("second link by XPath: ", page.find_element_by_xpath("//a[2]").read_attribute("href"))

// Hover and double-click: the page changes the class only on mouseenter and writes the notice only on dblclick
page.find_element_by_css("#off").hover()
console.print("class after hover: ", page.find_element_by_css("#off").read_attribute("class"))
let box:wt.Element = page.find_element_by_css("#box")
box.double_click()
console.print("notice after double-click: ", page.read_text_css("#tip"))

// Visible, enabled and writable
console.print("is display:none visible: ", page.find_element_by_css("#hidden").is_visible())
console.print("is the disabled button enabled: ", page.find_element_by_css("#dis").is_enabled())
let search:wt.Element = page.find_element_by_css("#search")
search.write_text("搜点啥")
search.click()
page.press_key("Enter")
console.print("after writing and Enter, the page recorded '", search.read_text(), "' and '", page.read_text_css("#keylog"), "'")

// Scroll into view: that block was a thousand pixels below
let tail:wt.Element = page.find_element_by_css("#tail")
let before_y:float = tail.read_box()[1]
tail.scroll_into_view()
console.print("y before ", before_y, ", y after ", tail.read_box()[1])

// One browser can open several pages; each page has its own locators and actions
let form:wt.Page = browser.open_page("file:///" + fixdir + "/form.html")
console.print("second page opened: ", form.read_title(), "; this browser now has ", length(browser.list_pages()), " targets")
console.print("the second page reaches the same browser: ", page.get_browser().port() == form.get_browser().port())

browser.close()
console.print("例子跑完")
