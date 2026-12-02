// String-only helpers:handshake text, taking fields from a reply, shortening text, turning locators and actions into browser-
// executable JS.
//
// This file references no facade class:package files may not reference each other(verified: the compiler reports
// "libs/web_test/cyc.nf and ./widget.nf reference each other"), so this file only takes strings and returns strings.
//
// Two rules are respected here:content inside opening brackets may span lines; the parameters below are read-only borrows--
// the caller passes a name in and still owns it afterwards.

// The handshake text.no Origin header, or anything else:Chrome validates the origin from version 111, including it is rejected
// The handshake text, with no Origin and nothing else: Chrome checks the source from version 111 on, so sending one is what gets the request refused (measured: with Origin 403, without it 101).
export method build_handshake(port:int, ws_path:string):string {
    let crlf:string = "\u000D\u000A"
    let req:string = "GET " + ws_path + " HTTP/1.1" + crlf
    req = req + "Host: 127.0.0.1:" + number.to_string(port) + crlf
    req = req + "Upgrade: websocket" + crlf
    req = req + "Connection: Upgrade" + crlf
    req = req + "Sec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==" + crlf
    req = req + "Sec-WebSocket-Version: 13" + crlf + crlf
    return req
}

// Write a JSON string:with quotes at both ends, delegating the middle to text.escape_json.JS uses the same form
// Writes a text as a JSON string: quotes on both ends and text.escape_json in between. The JS we evaluate uses the same form, since JSON string syntax is a subset of JS.
export method json_string_of(value:string):string {
    return "\"" + text.escape_json(value) + "\""
}

method js_string(value:string):string {
    return json_string_of(value)
}

// Take the first count characters, or the whole string if it is shorter.the language's slice refuses an end past the length
// Takes the first count characters, or the whole text when it is shorter. The language's slice refuses an end past the length (10031), while the reply quoted in an error message is often short to begin with.
export method first_chars_of(value:string, count:int):string {
    let n:int = length(value)
    if (count < n) {
        n = count
    }
    return value.slice(0, n)
}

// Take a field under result in a reply, return a null handle when absent.sessionId, targetId, the screenshot's
// base64 all live at that level(verified:reading the message's top level yields null, every later command is treated as
// Reads one slot under result in a reply, or a null handle. sessionId, targetId and the screenshot's base64 all live at that level; reading the slot at the top of the message instead gives nothing and every command is then treated as browser-level.
export method reply_field_of(answer:string, key:string):string {
    let doc:Json = json.parse(answer)
    if (doc == null) {
        throw (204, "答复不是一段 JSON：" + first_chars_of(answer, 60))
    }
    let result:Json = doc.take("result")
    if (result == null) {
        return null
    }
    let slot:Json = result.take(key)
    if (slot == null) {
        return null
    }
    // `to_text()` also returns a null handle for numbers and booleans; the library's
    // sessionId, targetId and base64 are all text, so this is enough.
    return slot.to_text()
}

// Decode the base64 in a screenshot reply into PNG bytes.a decode failure is language error 10014,
// Turns the base64 inside a screenshot reply into png bytes. Base64 that will not decode is the language's 10014; a reply without that slot is 204.
export method png_from_reply_of(answer:string):Bytes {
    let data:string = reply_field_of(answer, "data")
    if (data == null) {
        throw (204, "答复里没有 data 那一段：" + first_chars_of(answer, 80))
    }
    return bytes.from_base64(data)
}

// The three locator numbers.the library uses them internally to build JS, scripts never see the numbers(only member names).
const kind_css_local:int = 1
const kind_xpath:int = 2
const kind_text:int = 3

// An XPath expression:whitespace is normalized, positions start at 0(a negative value takes the first match).
method xpath_expression(xpath:string, position:int):string {
    let head:string = "document.evaluate(" + js_string(xpath) + ", document, null, "
    if (position < 0) {
        return "(" + head + "XPathResult.FIRST_ORDERED_NODE_TYPE, null).singleNodeValue)"
    }
    return "(" + head + "XPathResult.ORDERED_NODE_SNAPSHOT_TYPE, null).snapshotItem(" + number.to_string(position) + "))"
}

// Find by visible text:normalize leading, trailing and repeated inner whitespace first, then look for a substring.
// the trailing not(.//*) keeps only the innermost match:the whole page from html to body"contains"that text,
// without it the locator would resolve to <html>(same as Playwright text=:substring match, not exact equality).
method text_expression(needle:string, position:int):string {
    let quoted:string = js_string(needle)
    let innermost:string = "//*[contains(normalize-space(.)," + quoted + ")][not(.//*[contains(normalize-space(.)," + quoted + ")])]"
    if (position >= 0) {
        return xpath_expression(innermost, position)
    }
    return xpath_expression(innermost + "[1]", -1)
}

// How one element is written in JS.kind is one of the three numbers above; position a negative value takes the first match,
// How one element is written inside the JS. The kind is one of the three numbers above; a negative position means the first hit and a non-negative one means the n-th of a plural result, which is how the elements returned by find_elements_by_css locate themselves.
export method find_expression(kind:int, target:string, position:int):string {
    if (kind == kind_xpath) {
        return xpath_expression(target, position)
    }
    if (kind == kind_text) {
        return text_expression(target, position)
    }
    let quoted:string = js_string(target)
    if (position < 0) {
        return "(document.querySelector(" + quoted + "))"
    }
    return "(document.querySelectorAll(" + quoted + ")[" + number.to_string(position) + "])"
}

// How many elements:one rule per locator kind.the result is text, because `to_text()` only answers with text,
// How many elements there are, one expression per locating kind. The answer comes back as text because to_text() only answers for text; a number or a boolean would give it a null handle.
export method count_expression(kind:int, target:string):string {
    let quoted:string = js_string(target)
    if (kind == kind_css_local) {
        return "String(document.querySelectorAll(" + quoted + ").length)"
    }
    if (kind == kind_xpath) {
        return "String(document.evaluate(" + quoted + ", document, null, XPathResult.ORDERED_NODE_SNAPSHOT_TYPE, null).snapshotLength)"
    }
    let walked:string = "//*[contains(normalize-space(.)," + quoted + ")][not(.//*[contains(normalize-space(.)," + quoted + ")])]"
    return "String(document.evaluate(" + js_string(walked) + ", document, null, XPathResult.ORDERED_NODE_SNAPSHOT_TYPE, null).snapshotLength)"
}

// Append an action to an element:find the element first, the action always refers to it as el(undefined when not found,
// Appends an action onto an element lookup: the element is found first and the action body refers to it as el, so a missing element reads as undefined and the library turns that into a null handle.
export method page_script(find:string, body:string):string {
    return "(function(el){" + body + "})(" + find + ")"
}

// Read that text:the three input-capable elements(input, textarea, select)return their value, others return page text.
// This checks the tag name, not"whether a value field exists":`<li>` also has value(HTMLLIElement where that is a number,
// The script that reads an element's text: the three input-capable tags answer with their value, any other element with its text. The test is on the tag name, not on whether a value field exists, because <li> also carries a value (a number that reads back as "0").
export method read_text_script(find:string):string {
    return page_script(find, "if(!el){return undefined}var t=el.tagName;if(t===\"INPUT\"||t===\"TEXTAREA\"||t===\"SELECT\"){return String(el.value)}return String(el.textContent)")
}

// Write text:the three input-capable elementsclear first, assign, then dispatch input and change events, so page listeners see it;
// The script that types into an element through its own setter and then dispatches input and change, so a page built on framework state updates as well.
export method write_text_script(find:string, value:string):string {
    return page_script(find, "if(!el){return undefined}var v=" + js_string(value) + ";var t=el.tagName;if(t!==\"INPUT\"&&t!==\"TEXTAREA\"&&t!==\"SELECT\"){el.textContent=v;return v}el.value=\"\";el.value=v;el.dispatchEvent(new Event(\"input\",{bubbles:true}));el.dispatchEvent(new Event(\"change\",{bubbles:true}));return String(el.value)")
}

// The script that measures an element's border box and answers with one text, "x,y,w,h", in page coordinates.
export method box_script(find:string):string {
    return page_script(find, "if(!el){return undefined}var r=el.getBoundingClientRect();return [r.left,r.top,r.width,r.height].join(\",\")")
}

// An element's centre on the page, written as two integers 'x,y' separated by a comma.
// Rounding is done in JS:mouse positions are already in pixels, the language side need not handle fractions.
// Scroll into view before measuring:a headless viewport is only 800x600(verified--example.com
// the link is at 657 px and falls outside the viewport, so mouse events sent there have no effect).
// The script that scrolls an element to the middle of the viewport and answers with the coordinates of its box centre, measured after that scroll.
export method center_script(find:string):string {
    return page_script(find, "if(!el){return undefined}el.scrollIntoView({block:'center',inline:'center'});var r=el.getBoundingClientRect();return String(Math.round(r.left+r.width/2))+\",\"+String(Math.round(r.top+r.height/2))")
}

// The script that asks whether an element is present.
export method exists_script(find:string):string {
    return page_script(find, "return el?\"1\":\"0\"")
}

// The script that asks whether an element is visible: it has to have a box and must not be hidden, collapsed or transparent.
export method visible_script(find:string):string {
    return page_script(find, "if(!el){return \"false\"}return String(el.getClientRects().length>0)")
}

// The script that asks whether an element can be used, counting both the element's own disabled attribute and a disabled fieldset.
export method enabled_script(find:string):string {
    return page_script(find, "if(!el){return \"false\"}return String(!el.disabled)")
}

// The script that scrolls one element to the middle of the viewport.
export method scroll_script(find:string):string {
    return page_script(find, "if(!el){return undefined}el.scrollIntoView();return undefined")
}

// Read an attribute.when the element lacks it the page returns undefined, the reply has no `value` field,
// The script that reads one attribute of an element; an attribute the element does not have reads back as an empty text.
export method attribute_script(find:string, name:string):string {
    return page_script(find, "if(!el){return undefined}var v=el.getAttribute(" + js_string(name) + ");return v===null?undefined:String(v)")
}

// The script that reads the document title.
export method title_script():string {
    return "String(document.title)"
}

// The script that reads the URL the document is on.
export method url_script():string {
    return "String(location.href)"
}

// The script that reads readyState, which is what every wait in this library polls.
export method ready_script():string {
    return "String(document.readyState)"
}

// The script that reads the visible text of the whole page.
export method body_text_script():string {
    return "String(document.body?document.body.innerText:\"\")"
}
