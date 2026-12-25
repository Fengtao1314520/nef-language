// web_test:drives a browser with code written in Nef.
//
// Three files in the package:frame.nf handles the shape of one frame, wire.nf handles string-related processing(handshake text, from a reply
// taking fields, turning locators into browser-executable JS), this file is the facade, exporting Browser, Page and Element.
// The three classes live together because the compiler forbids package files from referencing each other(the compiler reports
// "libs/web_test/cyc.nf and ./widget.nf reference each other").
//
// The connection is held by the package-internal state object below, members of all three types send commands through it.
// This lets Page and Element can coexist, elements can also go into a list:the language gives one value one owner,
// `this` cannot be handed out (the compiler reports "this is a read-only borrow of the method receiver and cannot be handed out"),
// mutual references between objects cannot be written.the constraint is recorded in the README:one process connects to one browser.

import { encode_text, encode_frame, take_wire, Wire } from "./frame.nf"
import { build_handshake, json_string_of, first_chars_of, reply_field_of, png_from_reply_of, find_expression, count_expression, read_text_script, write_text_script, box_script, center_script, visible_script, enabled_script, exists_script, scroll_script, attribute_script, title_script, url_script, ready_script, body_text_script } from "./wire.nf"

// The library's own error codes. The language takes 10000 and up, leaving 0-9999 to libraries and user scripts.

// The browser started but never wrote its port file in time.
// Example:
// try { wt.start("msedge.exe", "profile") } catch (bad_code, bad_msg, bad_at) { console.print(bad_code == wt.code_port_timeout, bad_msg) }
export const code_port_timeout:int = 200

// The handshake came back with something other than 101.
// Example:
// try { wt.start("msedge.exe", "profile") } catch (bad_code, bad_msg, bad_at) { console.print(bad_code == wt.code_handshake_failed, bad_msg) }
export const code_handshake_failed:int = 201

// The connection broke, or the other end closed first.
// Example:
// throw (wt.code_socket_closed, "cannot reach that page")
export const code_socket_closed:int = 202

// The frame itself is malformed (frame.nf reports the same number).
// Example:
// throw (wt.code_bad_frame, "read a malformed frame")
export const code_bad_frame:int = 203

// The reply is not a piece of JSON, or lacks the slot being asked for.
// Example:
// throw (wt.code_reply_not_json, wt.first_chars(answer, 60))
export const code_reply_not_json:int = 204

// The element was still missing when the waiting limit ran out.
// Example:
// throw (wt.code_element_missing, "login button not found")
export const code_element_missing:int = 205

// An assertion did not hold.
// Example:
// throw (wt.code_assert_failed, "title mismatch")
export const code_assert_failed:int = 206

// The page never reached the state being waited for.
// Example:
// throw (wt.code_page_not_ready, "page still not ready after waiting")
export const code_page_not_ready:int = 207

// The browser answered that command with something in the error slot.
// Example:
// throw (wt.code_browser_error, "Page.navigate was rejected")
export const code_browser_error:int = 208

// The notification the browser was expected to send never came within the waiting limit.
// Example:
// throw (wt.code_event_timeout, "Page.loadEventFired was not received")
export const code_event_timeout:int = 209

// The shape of one frame, handed out under the name it carries inside the package.
// Example:
// let got: wt.Frame = wt.read_frame(block)
export type Frame = Wire

const recv_size:int = 8192
const wait_step_ms:int = 100
const expect_ms:int = 3000
const port_ms:int = 8000
const io_ms:int = 5000
const kind_css:int = 1
const kind_xpath:int = 2
const kind_text:int = 3

// The package-internal state.a field rather than a file-level name, because once a name is handed out it cannot be written again, becausea name cannot be written after being handed out
// (verified"a has already been handed out, this name cannot be written again"), and accumulating bytes requires passing the previous block into bytes.join on every fragment
// into bytes.join once; a field position can be written back and forth.
class Link {
    sock:Socket
    proc:Process
    pending:Bytes
    held:Bytes
    next_id:int
    port:int
    ws_path:string
    sessions:list<string>
    events:dict<string,string>
}

let link:Link = new Link()

// -- one command in, one reply out --

method send_all(body:Bytes) {
    let sent:int = 0
    let n:int = length(body)
    while (sent < n) {
        let part:int = link.sock.send(body.slice(sent, n))
        if (part <= 0) {
            throw (code_socket_closed, "送不出去：这一条连接不能用了")
        }
        sent = sent + part
    }
}

method send_text_line(body:string) {
    let key:Bytes = random_key()
    send_all(encode_text(body.to_bytes(), key))
}

method random_key():Bytes {
    let k:Bytes = bytes.allocate(4)
    for (i:int from 0 until 4) {
        k[i] = math.random(0, 256) as byte
    }
    return k
}

method pull_into() {
    let block:Bytes = bytes.allocate(recv_size)
    let got:int = link.sock.recv_into(block)
    if (got <= 0) {
        throw (code_socket_closed, "浏览器那边关了这条连接")
    }
    link.pending = bytes.join([take link.pending, block.slice(0, got)])
}

method reply_pong(body:Bytes) {
    let key:Bytes = random_key()
    send_all(encode_frame(10, body, key))
}

// Read a message body:if one frame is not enough, receive another fragment, when a message is split, join fragments by the FIN bit,
// reply to a ping with a pong.
method read_message():string {
    link.held = bytes.allocate(0)
    while (true) {
        let buf:Bytes = take link.pending
        let one:Frame = take_wire(buf)
        link.pending = take one.rest
        if (one.ready) {
            if (one.opcode == 8) {
                throw (code_socket_closed, "浏览器把这一条连接关了")
            }
            if (one.opcode == 9) {
                // passing a field's value directly as an argument moves it, the position is empty after the move, so bind it to a name first
                let beat:Bytes = take one.payload
                reply_pong(beat)
            } else if (one.opcode == 0 || one.opcode == 1 || one.opcode == 2) {
                link.held = bytes.join([take link.held, take one.payload])
                if (one.fin) {
                    return text.from_bytes(link.held)
                }
            }
        } else {
            pull_into()
        }
    }
    return ""
}

// Send a command, and read until the reply with the matching id arrives.messages without an id are browser notifications,
// stored in link.events for the upper layer.
// check that the `id` field exists first:`to_int(0)` on a null handle throws 10092.
method ask(page_index:int, method_name:string, params:string):string {
    link.next_id = link.next_id + 1
    let id:int = link.next_id
    let body:string = "{\"id\":" + number.to_string(id) + ",\"method\":" + json_string_of(method_name)
    if (page_index >= 0) {
        body = body + ",\"sessionId\":" + json_string_of(session_of(page_index))
    }
    body = body + ",\"params\":" + params + "}"
    send_text_line(body)
    while (true) {
        let one:string = read_message()
        let doc:Json = json.parse(one)
        if (doc == null) {
            throw (code_reply_not_json, "浏览器返回的不是一段 JSON：" + first_chars_of(one, 60))
        }
        let id_slot:Json = doc.take("id")
        if (id_slot == null) {
            store_event(one)
        } else {
            if (id_slot.to_int(0) == id) {
                // an error field means the browser rejected the command, carry the original text out.without this report,
                // "command sent but not applied"this class of problem cannot be located.
                if (doc["error"] != null) {
                    throw (code_browser_error, "浏览器拒了这条命令（" + method_name + "）：" + first_chars_of(one, 160))
                }
                return one
            }
        }
    }
    return ""
}

// -- one sent proactively by the browser(notification)--
//
// It stores"which page sent it, which event"a key made of two parts, the value is the original text.no linear list comparison is needed:
// scanning a list reads every position to compare keys, the comparison is on text content, the whole queue can be taken at once and kept(text shares one block);
// queries use read-only borrows; `contains` and `get` do not touch other slots.
// repeated events from one page keep only the last one:what is awaited here is"that it happened", a miss reports 209.

method store_event(body:string) {
    let doc:Json = json.parse(body)
    if (doc == null) {
        return
    }
    let which:Json = doc.take("method")
    if (which == null) {
        return
    }
    let name:string = which.to_text()
    if (name == null) {
        return
    }
    // without a sessionId it is a browser-level notification, the key starts with "*" as a placeholder:concatenating a null handle with `+` triggers runtime 10092.
    let here:Json = doc.take("sessionId")
    let session:string = "*"
    if (here != null) {
        let got:string = here.to_text()
        if (got != null) {
            session = got
        }
    }
    link.events[session + "|" + name] = body
}

// Find the entry in the table, and remove it when found(waiting for the same event twice, will not reuse the previous entry).
// Check this page's own entry first, then the browser-level entry (keys starting with "*").
method take_event(name:string, session:string):string {
    let mine:string = session + "|" + name
    if (link.events.contains(mine)) {
        let first:string = link.events.get(mine, "")
        link.events.remove(mine)
        return first
    }
    let broad:string = "*|" + name
    if (link.events.contains(broad)) {
        let second:string = link.events.get(broad, "")
        link.events.remove(broad)
        return second
    }
    return null
}

// Wait for a notification.recv reports 10102 when the connection's deadline expires, this is not an error here:
// it means no browser data arrived during the interval, keep checking the queue, keep waiting; other error codes are thrown as usual.
method wait_event_in(page_index:int, name:string, timeout_ms:int):string {
    let session:string = "*"
    if (page_index >= 0) {
        session = session_of(page_index)
    }
    let begun:float = time.elapsed()
    let limit:float = timeout_ms as float
    while (true) {
        let hit:string = take_event(name, session)
        if (hit != null) {
            return hit
        }
        if ((time.elapsed() - begun) * 1000.0 >= limit) {
            throw (code_event_timeout, "等不到那条通知：" + first_chars_of(name, 60) + " 等了 " + number.to_string(timeout_ms) + " 毫秒")
        }
        try {
            let one:string = read_message()
            store_event(one)
        } catch (code, msg, at) {
            if (code != 10102) {
                throw (code, msg)
            }
        }
    }
    return null
}

method session_of(page_index:int):string {
    if (page_index < 0 || page_index >= length(link.sessions)) {
        throw (code_reply_not_json, "没有第 " + number.to_string(page_index) + " 页")
    }
    // reading that position shares the same block:the handle stays in the list, it is read again later(the second command on the same page).
    let got:string = link.sessions[page_index]
    return got
}

// Send JS to that page for execution, return the text it computes.return a null handle when nothing is computed.
// all library reads and writes go through this path, so all JS writes its result as text:
// numbers and booleans yield a null handle via `to_text()`.
method run_js_in(page_index:int, expression:string):string {
    let answer:string = ask(page_index, "Runtime.evaluate", "{\"expression\":" + json_string_of(expression) + ",\"returnByValue\":true}")
    let doc:Json = json.parse(answer)
    if (doc == null) {
        throw (code_reply_not_json, "这段 JS 的答复不是 JSON：" + first_chars_of(answer, 60))
    }
    if (doc["error"] != null) {
        throw (code_browser_error, "这段 JS 被浏览器拒了：" + first_chars_of(answer, 120))
    }
    let result:Json = doc.take("result")
    if (result == null) {
        return null
    }
    // an error thrown by page JS arrives via exceptionDetails, not the top-level error field(they differ:
    // the former means the command was not recognized, the latter means the command was recognized, and failed while running on the page).
    if (result["exceptionDetails"] != null) {
        throw (code_browser_error, "这段 JS 在页面上出了错：" + first_chars_of(expression + " || ", 120) + first_chars_of(answer, 200))
    }
    let inner:Json = result.take("result")
    if (inner == null) {
        return null
    }
    let slot:Json = inner.take("value")
    if (slot == null) {
        return null
    }
    return slot.to_text()
}

method count_in(page_index:int, kind:int, selector:string):int {
    let got:string = run_js_in(page_index, count_expression(kind, selector))
    if (got == null) {
        return 0
    }
    return text.to_int(got)
}

method present(page_index:int, kind:int, selector:string, position:int):boolean {
    return run_js_in(page_index, exists_script(find_expression(kind, selector, position))) == "1"
}

method describe_kind(kind:int):string {
    if (kind == kind_xpath) {
        return "XPath "
    }
    if (kind == kind_text) {
        return "可见文字 "
    }
    return "CSS "
}

// an element centre on the page:"x,y"two integers separated by a comma; a missing element returns a null handle.
method center_of(page_index:int, kind:int, selector:string, position:int):string {
    return run_js_in(page_index, center_script(find_expression(kind, selector, position)))
}

// Move the pointer to that point on the page.hover goes through this path; the reason for moving away first is documented at hover.
method mouse_move(page_index:int, x:int, y:int) {
    let params:string = "{\"type\":\"mouseMoved\",\"x\":" + number.to_string(x) + ",\"y\":" + number.to_string(y) + ",\"modifiers\":0}"
    ask(page_index, "Input.dispatchMouseEvent", params)
}

// press and release at that point(clicks is the click count, pass 2 for a double-click).
method mouse_at(page_index:int, event_type:string, x:int, y:int, clicks:int) {
    let params:string = "{\"type\":" + json_string_of(event_type) + ",\"x\":" + number.to_string(x) + ",\"y\":" + number.to_string(y)
    params = params + ",\"button\":\"left\",\"clickCount\":" + number.to_string(clicks) + "}"
    ask(page_index, "Input.dispatchMouseEvent", params)
}

// one or two clicks on an element:compute the centre, one press and one release each(two pairs for a double-click).
method click_element(page_index:int, kind:int, selector:string, position:int, clicks:int) {
    let where:string = center_of(page_index, kind, selector, position)
    if (where == null) {
        throw (code_element_missing, "点不动：按" + describe_kind(kind) + "「" + selector + "」找不到元素")
    }
    let parts:list<string> = where.split(",")
    let x:int = text.to_int(parts[0])
    let y:int = text.to_int(parts[1])
    mouse_at(page_index, "mousePressed", x, y, 1)
    mouse_at(page_index, "mouseReleased", x, y, 1)
    if (clicks > 1) {
        mouse_at(page_index, "mousePressed", x, y, 2)
        mouse_at(page_index, "mouseReleased", x, y, 2)
    }
}

method key_event(page_index:int, event_type:string, key:string, code:string, virtual:int) {
    let params:string = "{\"type\":" + json_string_of(event_type) + ",\"key\":" + json_string_of(key) + ",\"code\":" + json_string_of(code)
    params = params + ",\"windowsVirtualKeyCode\":" + number.to_string(virtual) + ",\"nativeVirtualKeyCode\":" + number.to_string(virtual) + ",\"modifiers\":0}"
    ask(page_index, "Input.dispatchKeyEvent", params)
}

// Press then release.Enter, Tab, Escape, Backspace and single letters and digits are recognized(case-insensitively);
// other function keys must be added one by one, add a check with each one.
// key and code differ:key is the visible key name on the page("Enter", "a"),
// code is the physical keyboard key("Enter", "KeyA", "Digit1")--e.key in the page reads the former.
method key_by_name(page_index:int, name:string) {
    let lowered:string = name.to_lower()
    let label:string = ""
    let code:string = ""
    let virtual:int = 0
    // key and code names are written as literals:that text is not on the heap(each static data entry carries an all-zero placeholder header),
    // The key name and the physical name are plain literals: that text does not sit on the
    // heap (each entry of the static data section carries an all-zero placeholder header), so the
    // frame tail's release is already a no-op, and the borrow guard knows the difference.
    if (lowered == "enter") {
        label = "Enter"
        code = "Enter"
        virtual = 13
    } else if (lowered == "tab") {
        label = "Tab"
        code = "Tab"
        virtual = 9
    } else if (lowered == "escape") {
        label = "Escape"
        code = "Escape"
        virtual = 27
    } else if (lowered == "backspace") {
        label = "Backspace"
        code = "Backspace"
        virtual = 8
    } else if (length(lowered) == 1) {
        let one:int = lowered[0] as int
        if (one >= 97 && one <= 122) {
            // A text landing in a new position shares that block, so lowered stays readable
            // for the two uses below.
            label = lowered
            code = "Key" + lowered.to_upper()
            virtual = one - 32
        } else if (one >= 48 && one <= 57) {
            label = lowered
            code = "Digit" + lowered
            virtual = one
        }
    }
    if (code == "") {
        throw (code_reply_not_json, "这一个键名还不认：" + lowered)
    }
    key_event(page_index, "keyDown", label, code, virtual)
    key_event(page_index, "keyUp", label, code, virtual)
}

method wait_present(page_index:int, kind:int, selector:string, timeout_ms:int):boolean {
    let waited:int = 0
    while (true) {
        if (present(page_index, kind, selector, -1)) {
            return true
        }
        if (waited >= timeout_ms) {
            return false
        }
        time.sleep(wait_step_ms)
        waited = waited + wait_step_ms
    }
    return false
}

// One assertion to the end:read the text repeatedly, until it matches or the limit runs out.
method expect_reading(page_index:int, script:string, want:string, what:string, timeout_ms:int) {
    let waited:int = 0
    while (true) {
        let now:string = run_js_in(page_index, script)
        if (now == want) {
            return
        }
        if (waited >= timeout_ms) {
            throw (code_assert_failed, "断言不通过：" + what + "是「" + first_chars_of(now + "|", 60) + "」，要的是「" + first_chars_of(want + "|", 60) + "」")
        }
        time.sleep(wait_step_ms)
        waited = waited + wait_step_ms
    }
}

// -- three exported types --

// An open browser.It is only a handle for"the browser layer" handle:the connection is in package state, so page.get_browser()
// One open browser. It is only the handle to the browser layer: the connection lives in the package's state, so the one page.get_browser() gives back and the one start returned are the same browser and both may be held at once.
// Example:
// let held: wt.Browser = wt.current_browser()
export class Browser {
    // The local port this browser's DevTools endpoint is listening on.
    // Example:
    // console.print(browser.port())
    method port():int {
        return link.port
    }

    // Which browser this run is connected to: the name and version, straight off the DevTools endpoint.
    // Example:
    // console.print(browser.product())
    method product():string {
        return reply_field_of(ask(-1, "Browser.getVersion", "{}"), "product")
    }

    // The escape hatch for commands the library does not wrap: the method name and the parameters are sent verbatim, and the reply text comes back.
    // Example:
    // let history: string = browser.call("Page.getNavigationHistory", "{}")
    method call(method_name:string, params:string):string {
        return ask(-1, method_name, params)
    }

    // Read a message body.besides replies there are browser notifications, this returns both,
    // Reads the payload of one message. Besides replies, the browser also sends notifications on its own; this hands back both, and the layer above uses it for its self-tests.
    // Example:
    // console.print(browser.next_message())
    method next_message():string {
        return read_message()
    }

    // Sends the whole block, piece by piece until it is all out.
    // Example:
    // browser.send_all_bytes(bytes.allocate(64))
    method send_all_bytes(body:Bytes) {
        send_all(body)
    }

    // the targetIds of currently open pages.that string sits one level under result in the reply(at the same level as sessionId).
    // The targetIds of the pages that are open right now. Targets of other kinds (service workers and the like) are filtered out by type.
    // Example:
    // console.print(length(browser.list_pages()))
    method list_pages():list<string> {
        let out:list<string> = []
        let doc:Json = json.parse(ask(-1, "Target.getTargets", "{}"))
        let result:Json = null
        if (doc != null) {
            result = doc.take("result")
        }
        if (result != null) {
            let items:Json = result.take("targetInfos")
            if (items != null) {
                for (i:int from 0 until length(items)) {
                    let one_info:Json = items.take_at(i)
                    if (one_info != null) {
                        let kind_slot:Json = one_info.take("type")
                        let id_slot:Json = one_info.take("targetId")
                        if (kind_slot != null && id_slot != null && kind_slot.to_text() == "page") {
                            let id:string = id_slot.to_text()
                            if (id != null) {
                                out.add(take id)
                            }
                        }
                    }
                }
            }
        }
        return out
    }

    // Opens a tab, attaches to it, and waits until the document reports complete; 207 if that never happens.
    // Example:
    // let opened: Page = browser.open_page("https://example.com/")
    method open_page(url:string, wait_ms:int = expect_ms):Page {
        let created:string = ask(-1, "Target.createTarget", "{\"url\":" + json_string_of(url) + "}")
        let target:string = reply_field_of(created, "targetId")
        if (target == null) {
            throw (code_reply_not_json, "打开一页那一步的答复里没有 targetId 这个字段")
        }
        let made:Page = this.attach_page(target)
        made.settle_on(url, wait_ms)
        return made
    }

    // Attaches to a tab that is already open; the targetId comes from list_pages.
    // Example:
    // let opened: Page = browser.attach_page(browser.list_pages()[0])
    method attach_page(target_id:string):Page {
        let attached:string = ask(-1, "Target.attachToTarget", "{\"targetId\":" + json_string_of(target_id) + ",\"flatten\":true}")
        let session:string = reply_field_of(attached, "sessionId")
        if (session == null) {
            throw (code_reply_not_json, "附加那一步的答复里没有 sessionId 这个字段")
        }
        link.sessions.add(take session)
        let made:int = length(link.sessions) - 1
        // Enable this page's event stream:notification (`Page.loadEventFired`  family)this must be called first,
        // before the browser sends on the connection.the page index must first enter sessions, only commands carrying the index can find the page
        // (session_of looked up by position), so this line precedes new Page.
        ask(made, "Page.enable", "{}")
        return new Page(index: made)
    }

    // Clean up:disconnect, end the browser process.omitting it still leaves no extra window:those two handles are in package state
    // Tears the connection down and ends the browser process. Leaving this out still does not leave windows around: the handles are registered, and the end-of-program accounting releases them.
    // Example:
    // browser.close()
    method close() {
        if (link.sock != null) {
            link.sock.close()
            link.sock = null
        }
        if (link.proc != null) {
            link.proc.close()
            link.proc = null
        }
        link.pending = null
        link.held = null
        link.sessions = []
        link.events = {}
    }
}

// One page. All it holds is the page number.
// Example:
// let opened: wt.Page = browser.open_page("https://example.com/")
export class Page {
    index:int

    // Gives back the browser handle this page belongs to.
    // Example:
    // let back: Browser = page.get_browser()
    method get_browser():Browser {
        return new Browser()
    }

    // The sessionId this page is addressed by on the wire.
    // Example:
    // console.print(page.session_id())
    method session_id():string {
        return session_of(this.index)
    }

    // -- locator:a miss returns a null handle, a hit counts --

    // Finds one element by CSS selector; a null handle when there is none.
    // Example:
    // let one: Element = page.find_element_by_css("h1")
    method find_element_by_css(selector:string):Element {
        return this.find_one(kind_css, selector)
    }

    // Finds one element by XPath; a null handle when there is none.
    // Example:
    // let one: Element = page.find_element_by_xpath("//h1")
    method find_element_by_xpath(xpath:string):Element {
        return this.find_one(kind_xpath, xpath)
    }

    // Finds one element by its visible text; a null handle when there is none.
    // Example:
    // let one: Element = page.find_element_by_text("submit")
    method find_element_by_text(needle:string):Element {
        return this.find_one(kind_text, needle)
    }

    // Finds every element the CSS selector matches.
    // Example:
    // console.print(length(page.find_elements_by_css("li")))
    method find_elements_by_css(selector:string):list<Element> {
        return this.find_many(kind_css, selector)
    }

    // Finds every element the XPath matches.
    // Example:
    // console.print(length(page.find_elements_by_xpath("//li")))
    method find_elements_by_xpath(xpath:string):list<Element> {
        return this.find_many(kind_xpath, xpath)
    }

    // Finds every element whose visible text contains what you are looking for.
    // Example:
    // console.print(length(page.find_elements_by_text("submit")))
    method find_elements_by_text(needle:string):list<Element> {
        return this.find_many(kind_text, needle)
    }

    // Counts the elements a CSS selector matches, touching none.
    // Example:
    // console.print(page.count_css("li"))
    method count_css(selector:string):int {
        return count_in(this.index, kind_css, selector)
    }

    // Counts the elements an XPath matches, touching none.
    // Example:
    // console.print(page.count_xpath("//li"))
    method count_xpath(xpath:string):int {
        return count_in(this.index, kind_xpath, xpath)
    }

    // Counts the elements whose visible text matches, touching none.
    // Example:
    // console.print(page.count_text("submit"))
    method count_text(needle:string):int {
        return count_in(this.index, kind_text, needle)
    }

    // Waits until that element shows up; 205 when it never does.
    // Example:
    // let one: Element = page.wait_for_element_by_css("#result", 8000)
    method wait_for_element_by_css(selector:string, timeout_ms:int = expect_ms):Element {
        return this.wait_for_one(kind_css, selector, timeout_ms)
    }

    // Waits until that element shows up, matched by XPath; 205 when it never does.
    // Example:
    // let one: Element = page.wait_for_element_by_xpath("//div[@id='result']", 8000)
    method wait_for_element_by_xpath(xpath:string, timeout_ms:int = expect_ms):Element {
        return this.wait_for_one(kind_xpath, xpath, timeout_ms)
    }

    // Waits until that element shows up, matched by visible text; 205 when it never does.
    // Example:
    // let one: Element = page.wait_for_element_by_text("login succeeded", 8000)
    method wait_for_element_by_text(needle:string, timeout_ms:int = expect_ms):Element {
        return this.wait_for_one(kind_text, needle, timeout_ms)
    }

    // -- Shortcut with a locator: that is "find then act", the same implementation as the element version --

    // Finds the element by CSS and clicks it; an error when it is not there.
    // Example:
    // page.click_css("#submit")
    method click_css(selector:string) {
        click_element(this.index, kind_css, selector, -1, 1)
    }

    // Finds the element by XPath and clicks it; an error when it is not there.
    // Example:
    // page.click_xpath("//button")
    method click_xpath(xpath:string) {
        click_element(this.index, kind_xpath, xpath, -1, 1)
    }

    // Finds the element by visible text and clicks it; an error when it is not there.
    // Example:
    // page.click_text("submit")
    method click_text(needle:string) {
        click_element(this.index, kind_text, needle, -1, 1)
    }

    // Finds the field by CSS and types into it, going through the page's own setter so framework state updates.
    // Example:
    // page.write_text_css("#name", "ming")
    method write_text_css(selector:string, value:string) {
        run_js_in(this.index, write_text_script(find_expression(kind_css, selector, -1), value))
    }

    // Finds the field by XPath and types into it the same way.
    // Example:
    // page.write_text_xpath("//input[@id='name']", "ming")
    method write_text_xpath(xpath:string, value:string) {
        run_js_in(this.index, write_text_script(find_expression(kind_xpath, xpath, -1), value))
    }

    // Finds the field by visible text and types into it the same way.
    // Example:
    // page.write_text_text("username", "ming")
    method write_text_text(needle:string, value:string) {
        run_js_in(this.index, write_text_script(find_expression(kind_text, needle, -1), value))
    }

    // Reads the text of the element found by CSS.
    // Example:
    // console.print(page.read_text_css("h1"))
    method read_text_css(selector:string):string {
        return run_js_in(this.index, read_text_script(find_expression(kind_css, selector, -1)))
    }

    // Reads the text of the element found by XPath.
    // Example:
    // console.print(page.read_text_xpath("//h1"))
    method read_text_xpath(xpath:string):string {
        return run_js_in(this.index, read_text_script(find_expression(kind_xpath, xpath, -1)))
    }

    // Reads the text of the element found by visible text.
    // Example:
    // console.print(page.read_text_text("title"))
    method read_text_text(needle:string):string {
        return run_js_in(this.index, read_text_script(find_expression(kind_text, needle, -1)))
    }

    // Asserts the text of the element found by CSS equals what is wanted; 206 once the timeout runs out.
    // Example:
    // page.expect_text_css("h1", "Example Domain", 4000)
    method expect_text_css(selector:string, want:string, timeout_ms:int = expect_ms) {
        expect_reading(this.index, read_text_script(find_expression(kind_css, selector, -1)), want, "按CSS「" + selector + "」上的字", timeout_ms)
    }

    // Asserts the text of the element found by XPath equals what is wanted; 206 once the timeout runs out.
    // Example:
    // page.expect_text_xpath("//h1", "Example Domain", 4000)
    method expect_text_xpath(xpath:string, want:string, timeout_ms:int = expect_ms) {
        expect_reading(this.index, read_text_script(find_expression(kind_xpath, xpath, -1)), want, "按XPath「" + xpath + "」上的字", timeout_ms)
    }

    // Asserts the text of the element found by visible text equals what is wanted; 206 once the timeout runs out.
    // Example:
    // page.expect_text_text("title", "Example Domain", 4000)
    method expect_text_text(needle:string, want:string, timeout_ms:int = expect_ms) {
        expect_reading(this.index, read_text_script(find_expression(kind_text, needle, -1)), want, "按可见文字「" + needle + "」上的字", timeout_ms)
    }

    // -- The page itself --

    // Sends the page to that URL and returns; nothing is waited for, so follow it with wait_until_ready when the document has to be there.
    // Example:
    // page.navigate("https://example.com/")
    method navigate(url:string) {
        ask(this.index, "Page.navigate", "{\"url\":" + json_string_of(url) + "}")
    }

    // Reloads the page, again without waiting for the document.
    // Example:
    // page.reload()
    method reload() {
        ask(this.index, "Page.reload", "{}")
    }

    // Close this page's tab.page indices are not reused:a later page keeps its original index,
    // Closes this page's tab. Page numbers are not recycled, so the handle of a later page keeps working while this one stops reading anything (208).
    // Example:
    // page.close()
    method close() {
        ask(this.index, "Page.close", "{}")
    }

    // Wait for a browser notification(write the name verbatim, such as `Page.loadEventFired`), return the original text.
    // Waits for one notification the browser sends on its own, named exactly as on the wire, and gives back its text; notifications carrying this page's sessionId count, others do not. 209 when none arrives.
    // Example:
    // console.print(page.wait_event("Page.loadEventFired", 6000))
    method wait_event(name:string, timeout_ms:int = expect_ms):string {
        return wait_event_in(this.index, name, timeout_ms)
    }

    // Captures the page as a png and writes it to that path.
    // Example:
    // page.screenshot("out/scene.png")
    method screenshot(file_path:string) {
        let answer:string = ask(this.index, "Page.captureScreenshot", "{\"format\":\"png\"}")
        file.write_bytes(file_path, png_from_reply_of(answer))
    }

    // Reads the document title.
    // Example:
    // console.print(page.read_title())
    method read_title():string {
        return run_js_in(this.index, title_script())
    }

    // Reads the URL the page is on now.
    // Example:
    // console.print(page.read_url())
    method read_url():string {
        return run_js_in(this.index, url_script())
    }

    // Reads the visible text of the whole page, which is body.innerText.
    // Example:
    // console.print(length(page.read_body_text()))
    method read_body_text():string {
        return run_js_in(this.index, body_text_script())
    }

    // Presses one key: Enter, Tab, Escape, Backspace, a single letter and the like.
    // Example:
    // page.press_key("Enter")
    method press_key(key_name:string) {
        key_by_name(this.index, key_name)
    }

    // Presses and releases at a page coordinate, counting as one click. Reach for this only when there is no element to click.
    // Example:
    // page.click_at(120, 60)
    method click_at(x:int, y:int) {
        mouse_at(this.index, "mousePressed", x, y, 1)
        mouse_at(this.index, "mouseReleased", x, y, 1)
    }

    // The wait after a navigation: the document has to report complete, or 207.
    // Example:
    // page.wait_until_ready(8000)
    method wait_until_ready(timeout_ms:int = expect_ms) {
        let waited:int = 0
        while (true) {
            if (run_js_in(this.index, ready_script()) == "complete") {
                return
            }
            if (waited >= timeout_ms) {
                throw (code_page_not_ready, "页面没到位：等 " + number.to_string(timeout_ms) + " 毫秒，readyState 还不是 complete")
            }
            time.sleep(wait_step_ms)
            waited = waited + wait_step_ms
        }
    }

    // the wait after opening a page, checks one more thing than the rule above:the document must be"already loading" one.
    // Target.createTarget with a URL, about:blank is attached first, its readyState is initially
    // complete(verified:reading the title then reads the blank page's, returns null).
    // The wait after opening a page. It looks at one thing more than wait_until_ready: the document has to be the one that started moving, not the blank page still attached when createTarget carries a URL.
    // Example:
    // page.settle_on("https://example.com/", 8000)
    method settle_on(want:string, timeout_ms:int) {
        let waited:int = 0
        while (true) {
            let state:string = run_js_in(this.index, ready_script())
            let here:string = run_js_in(this.index, url_script())
            let blank:boolean = here != null && here == "about:blank" && want != "about:blank"
            if (state == "complete" && !blank) {
                return
            }
            if (waited >= timeout_ms) {
                throw (code_page_not_ready, "页面没到位：等 " + number.to_string(timeout_ms) + " 毫秒，那一份文档是「" + first_chars_of(here + "|", 60) + "」，状态「" + first_chars_of(state + "|", 30) + "」")
            }
            time.sleep(wait_step_ms)
            waited = waited + wait_step_ms
        }
    }

    // Asserts the document title equals what is wanted; 206 once the timeout runs out.
    // Example:
    // page.expect_title("Example Domain", 4000)
    method expect_title(want:string, timeout_ms:int = expect_ms) {
        expect_reading(this.index, title_script(), want, "页面标题", timeout_ms)
    }

    // Asserts the page URL equals what is wanted; 206 once the timeout runs out.
    // Example:
    // page.expect_url("https://example.com/", 4000)
    method expect_url(want:string, timeout_ms:int = expect_ms) {
        expect_reading(this.index, url_script(), want, "页面网址", timeout_ms)
    }

    // The URL only has to contain that part, which is what a redirect with a query string needs.
    // Example:
    // page.expect_url_contains("iana.org", 6000)
    method expect_url_contains(part:string, timeout_ms:int = expect_ms) {
        let waited:int = 0
        while (true) {
            if ((this.read_url()).contains(part)) {
                return
            }
            if (waited >= timeout_ms) {
                throw (code_assert_failed, "断言不通过：页面网址是「" + first_chars_of(this.read_url() + "|", 60) + "」，要含的是「" + part + "」")
            }
            time.sleep(wait_step_ms)
            waited = waited + wait_step_ms
        }
    }

    // The step the three finders share: ask the page how many match, then give back a handle for the first one, or a null handle.
    // Example:
    // let one: Element = page.find_one(1, "h1")
    method find_one(kind:int, selector:string):Element {
        if (present(this.index, kind, selector, -1)) {
            return new Element(page_index: this.index, kind: kind, selector: selector, position: -1)
        }
        return null
    }

    // The step the three plural finders share: count the matches, then put a handle for each position into a list.
    // Example:
    // console.print(length(page.find_many(1, "li")))
    method find_many(kind:int, selector:string):list<Element> {
        let out:list<Element> = []
        let total:int = count_in(this.index, kind, selector)
        for (i:int from 0 until total) {
            out.add(new Element(page_index: this.index, kind: kind, selector: selector, position: i))
        }
        return out
    }

    // The step the three waiters share: ask once per step until the element shows up, and throw 205 at the deadline.
    // Example:
    // let one: Element = page.wait_for_one(1, "h1", 6000)
    method wait_for_one(kind:int, selector:string, timeout_ms:int):Element {
        if (!wait_present(this.index, kind, selector, timeout_ms)) {
            throw (code_element_missing, "等不到元素：按" + describe_kind(kind) + "「" + selector + "」等了 " + number.to_string(timeout_ms) + " 毫秒")
        }
        return new Element(page_index: this.index, kind: kind, selector: selector, position: -1)
    }
}

// An element on a page.It remembers"which page, which locator, what to find, which index", and relocates on every use:
// One element on a page. It remembers which page, which kind of locator, what to look for and which occurrence, and finds it again every time it is used - a page keeps changing, and holding on to last round's node would read something that no longer exists.
// Example:
// let box: wt.Element = page.find_element_by_css("input[name=user]")
export class Element {
    page_index:int
    kind:int
    selector:string
    position:int

    // Clicks the element: it is scrolled to the middle of the viewport first, then pressed at the centre of its box.
    // Example:
    // element.click()
    method click() {
        click_element(this.page_index, this.kind, this.selector, this.position, 1)
    }

    // Double-clicks the element.
    // Example:
    // element.double_click()
    method double_click() {
        click_element(this.page_index, this.kind, this.selector, this.position, 2)
    }

    // Moves the mouse onto the element without pressing a button.
    // Example:
    // element.hover()
    method hover() {
        // move the pointer to the top-left corner first, then to the target:mouseenter only fires when entering from elsewhere.
        // verified:double-click #box first, then move the pointer to #off just below it, the page receives no mouseenter;
        // insert a move to the top-left in between, and it arrives.
        let sel:string = this.selector
        let where:string = center_of(this.page_index, this.kind, sel, this.position)
        if (where == null) {
            throw (code_element_missing, "悬停不了：按" + describe_kind(this.kind) + "「" + sel + "」找不到元素")
        }
        let parts:list<string> = where.split(",")
        mouse_move(this.page_index, 1, 1)
        mouse_move(this.page_index, text.to_int(parts[0]), text.to_int(parts[1]))
    }

    // Scrolls the element to the middle of the viewport.
    // Example:
    // element.scroll_into_view()
    method scroll_into_view() {
        run_js_in(this.page_index, scroll_script(this.expression()))
    }

    // Types into this element through its own setter, so framework state follows the new value.
    // Example:
    // element.write_text("ming")
    method write_text(value:string) {
        run_js_in(this.page_index, write_text_script(this.expression(), value))
    }

    // Reads the text on this element.
    // Example:
    // console.print(element.read_text())
    method read_text():string {
        return run_js_in(this.page_index, read_text_script(this.expression()))
    }

    // Reads one attribute of the element; an empty text when it does not have one.
    // Example:
    // console.print(element.read_attribute("href"))
    method read_attribute(name:string):string {
        return run_js_in(this.page_index, attribute_script(this.expression(), name))
    }

    // Whether the element is visible on the page.
    // Example:
    // console.print(element.is_visible())
    method is_visible():boolean {
        return run_js_in(this.page_index, visible_script(this.expression())) == "true"
    }

    // Whether the element is usable, that is, not disabled.
    // Example:
    // console.print(element.is_enabled())
    method is_enabled():boolean {
        return run_js_in(this.page_index, enabled_script(this.expression())) == "true"
    }

    // Reads the element's box as one text: "x,y,w,h", in page coordinates.
    // Example:
    // console.print(element.read_box())
    method read_box():list<float> {
        let out:list<float> = []
        let box:string = run_js_in(this.page_index, box_script(this.expression()))
        if (box != null) {
            let parts:list<string> = box.split(",")
            for (i:int from 0 until length(parts)) {
                out.add(text.to_float(parts[i]))
            }
        }
        return out
    }

    // Asserts the element's text equals what is wanted; 206 once the timeout runs out.
    // Example:
    // element.expect_text("submit", 4000)
    method expect_text(want:string, timeout_ms:int = expect_ms) {
        expect_reading(this.page_index, read_text_script(this.expression()), want, "按" + describe_kind(this.kind) + "「" + this.selector + "」上的字", timeout_ms)
    }

    // Asserts the element is visible; 206 once the timeout runs out.
    // Example:
    // element.expect_visible(4000)
    method expect_visible(timeout_ms:int = expect_ms) {
        expect_reading(this.page_index, visible_script(this.expression()), "true", "按" + describe_kind(this.kind) + "「" + this.selector + "」是否看得见", timeout_ms)
    }

    // Asserts the element disappears; 206 if it is still there at the deadline.
    // Example:
    // element.expect_gone(4000)
    method expect_gone(timeout_ms:int = expect_ms) {
        let waited:int = 0
        while (true) {
            if (!present(this.page_index, this.kind, this.selector, this.position)) {
                return
            }
            if (waited >= timeout_ms) {
                throw (code_assert_failed, "断言不通过：按" + describe_kind(this.kind) + "「" + this.selector + "」等 " + number.to_string(timeout_ms) + " 毫秒还在页上")
            }
            time.sleep(wait_step_ms)
            waited = waited + wait_step_ms
        }
    }

    // Writes this element's position as the selector expression used inside the page's script. The members on the element and the shortcuts on the page both end up here.
    // Example:
    // console.print(element.expression())
    method expression():string {
        return find_expression(this.kind, this.selector, this.position)
    }
}

// -- free functions exported by the facade --

// Start a headless browser, connect, finish the handshake.port_wait is how long to wait for the port file, io_wait is
// Starts a headless browser, connects and completes the handshake. port_wait is how long to wait for that port file and io_wait how long each connect, send and receive may take - both numbers come from the caller.
// Example:
// let launched: wt.Browser = wt.start("msedge.exe", "profile")
export method start(exe:string, profile:string, port_wait:int = port_ms, io_wait:int = io_ms):Browser {
    file.ensure_directories(profile)
    let mark:string = profile + "/DevToolsActivePort"
    // delete a port file left by a previous run first: what is awaited is "which port this run's browser writes",
    // connecting with an old port, yields system error 10061(cannot connect), and the report is not about the port.
    if (file.exists(mark)) {
        file.remove(mark)
    }
    let line:string = "\"" + exe + "\" --headless=new --no-first-run --no-default-browser-check"
    line = line + " --remote-debugging-port=0 --user-data-dir=\"" + profile + "\" about:blank"
    link.proc = process.start(line)
    link.pending = bytes.allocate(0)
    link.held = bytes.allocate(0)
    link.sessions = []
    link.events = {}
    // any failure here must clean up the process before reporting:package state does not clean up automatically
    // (verified:without this, after a rejected handshake the browser and its nine children remain).
    try {
        wait_port(mark, port_wait)
        link.sock = net.connect("127.0.0.1", link.port, io_wait)
        handshake()
    } catch (code, msg, at) {
        if (link.sock != null) {
            link.sock.close()
            link.sock = null
        }
        if (link.proc != null) {
            link.proc.close()
            link.proc = null
        }
        throw (code, msg)
    }
    return new Browser()
}

// the upper layer obtains a browser handle here, no need to keep holding `start` returned: `Browser` has
// has no fields, the connection and process are held in package state.This is also why
// The layer above takes its browser handle from this member instead of holding on to the one `start` returned: `Browser` has no fields at all, and the connection and the process are both held in the package's state. This member exists precisely because a facade may only export types the package defines itself, so the layer above cannot keep a `wt.Browser` in a field.
// Example:
// let held: wt.Browser = wt.current_browser()
export method current_browser():Browser {
    return new Browser()
}

// get a Page back by page index.`Page` holds only the page index, so the same page can be fetched several times, holding both at once
// does not violate"one value has one owner"(each is its own handle, pointing to the same tab in the browser).
// Takes a Page out by its page number. A `Page` holds nothing but that number, so the same page may be taken any number of times and two handles held together do not break "one value, one holder" (each is its own handle pointing at the same browser tab). This is for the layer above: it keeps opening and closing pages itself, while the script is handed a fresh handle.
// Example:
// let taken: wt.Page = wt.page_at(0)
export method page_at(index:int):Page {
    return new Page(index: index)
}

// Treats an already connected socket as the connection: the package's self-test listens and connects by itself, without starting a browser.
// Example:
// let mine: wt.Browser = wt.wrap_socket(net.connect("127.0.0.1", 9222, 1000))
export method wrap_socket(take sock:Socket):Browser {
    link.sock = take sock
    link.pending = bytes.allocate(0)
    link.held = bytes.allocate(0)
    link.sessions = []
    link.events = {}
    return new Browser()
}

// wait for the browser to write the real port into the file:the first line is the port, the second is the WebSocket path
// (verified:both browsers write this file within 500 ms of starting).
method wait_port(mark:string, port_wait:int) {
    let waited:int = 0
    while (!file.exists(mark)) {
        time.sleep(20)
        waited = waited + 20
        if (waited > port_wait) {
            throw (code_port_timeout, "等不到浏览器写下那个端口：" + mark)
        }
    }
    let lines:list<string> = file.read(mark).split("\n")
    if (length(lines) < 2) {
        throw (code_port_timeout, "那个端口文件不像话：" + mark)
    }
    link.port = text.to_int(lines[0].trim())
    link.ws_path = lines[1].trim()
}

// after sending the handshake, read until the first blank line; a frame may already follow, the remaining bytes go to frame decoding.
// no Origin header:Chrome validates the origin from version 111, including it is rejected(verified:with Origin it returns 403).
// the handshake is bare HTTP text, cannot be sent as a frame(there is no frame before the upgrade):write bytes directly.
method handshake() {
    // read the path from link into a name first:passing a field directly to another function moves it, that position becomes empty immediately
    let route:string = link.ws_path
    send_all(build_handshake(link.port, route).to_bytes())
    let at:int = find_header_end()
    while (at < 0) {
        pull_into()
        at = find_header_end()
    }
    let head_buf:Bytes = take link.pending
    let head_bytes:Bytes = head_buf.slice(0, at)
    link.pending = head_buf.slice(at, length(head_buf))
    let head:string = text.from_bytes(head_bytes)
    if (!head.starts_with("HTTP/1.1 101")) {
        throw (code_handshake_failed, "浏览器不应这次握手：" + first_chars_of(head, 60))
    }
}

method find_header_end():int {
    let buf:Bytes = take link.pending
    let n:int = length(buf)
    let at:int = -1
    for (i:int from 0 until n - 3) {
        let head_ok:boolean = (buf[i] as int) == 13 && (buf[i + 1] as int) == 10
        let tail_ok:boolean = (buf[i + 2] as int) == 13 && (buf[i + 3] as int) == 10
        if (head_ok && tail_ok) {
            at = i + 4
            break
        }
    }
    // The line above `let buf:Bytes = take link.pending` hands out the field's value,
    // the position is empty immediately, so it must be written back after reading--whether or not it is used later, a move is a move.
    link.pending = take buf
    return at
}

// the following pass through frame.nf and wire.nf unchanged, for self-checks and the upper layer.

// Encodes one body into a whole WebSocket frame with this mask key; the key and the body both come in as parameters.
// Example:
// let packed: bytes = wt.build_frame("a", block)
export method build_frame(body:string, key:Bytes):Bytes {
    return encode_text(body.to_bytes(), key)
}

// Reads the frontmost frame out of this run of bytes, or a null handle when it is not a whole frame yet; the part consumed leaves the buffer.
// Example:
// let got: wt.Frame = wt.read_frame(block)
export method read_frame(buf:Bytes):Frame {
    return take_wire(buf)
}

// The handshake text, sent over the bare socket rather than through the browser: it carries no Origin, since Chrome checks the source from version 111 on.
// Example:
// let head:string = wt.handshake_text(9222, "/devtools/page/1")
export method handshake_text(port:int, path_value:string):string {
    return build_handshake(port, path_value)
}

// Takes one slot under result out of a reply, or a null handle when there is none.
// Example:
// let field:string = wt.reply_field(answer, "id")
export method reply_field(answer:string, key:string):string {
    return reply_field_of(answer, key)
}

// Decodes the base64 screenshot carried in a reply into a whole PNG block.
// Example:
// let picture: bytes = wt.png_from_reply(answer)
export method png_from_reply(answer:string):Bytes {
    return png_from_reply_of(answer)
}

// Takes the first count characters, or the whole text when it is already shorter: an error message quotes what it saw, and what it saw is often short.
// Example:
// let brief:string = wt.first_chars(answer, 60)
export method first_chars(value:string, count:int):string {
    return first_chars_of(value, count)
}
