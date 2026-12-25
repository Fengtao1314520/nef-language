// test_run: the script runner, layered on top of web_test.
//
// A script has four concepts: group, case, step, and two kinds of hook. One case file is one group; each case in it is written as
// a function in the same file and dispatched by an integer index in a switch (function values cannot be stored in containers, so there is no
// 'title -> function' table). Retries belong to the script; this layer has no notion of a pass number.
//
// Three language facts shape the code below:
// 1. Parameters are read-only borrows: read but do not keep the value. Text assigned to a field or put in a container shares one block, and after it is passed in
//    the original name still belongs to the script, so this layer does not copy it.
// 2. A top-level `let` can be reassigned in a user function, so the script can keep `page` at top level and overwrite it once per case.
// 3. A parameter name may not shadow a top-level name.
// Content written inside opening brackets may span lines; one entry per line is accepted in containers and dictionaries.
//
// The compiler adds one more rule: a package facade may only export types defined in that package (the compiler says
// 'Page is a type from another package; a facade can only export types defined in this package'). So `case_begin` and
// `group_begin` return a **page index**, which the script turns back into a handle with `wt.page_at(index)`;
// This layer also stores no `wt.Browser`; ask `wt.current_browser()` whenever a browser handle is needed.
//
// Outputs, all written to the directory given to begin_run and cleared before each run:
//   report.jsonl   one line per case, for machines
//   report.txt     the terminal copy, for people
//   case-3.png     screenshot of a failed case (3 is the case index)
//   case-3.txt     full-page text for that same case

import wt from "libs/web_test"

const state_open:int = 0
const state_pass:int = 1
const state_fail:int = 2
const state_skip:int = 3

// Content inside JSON quotes: escaping is delegated to the standard library; this layer adds the surrounding quotes.
// A null handle is written as the empty string, not null: the reader does not need to handle two kinds of empty.
method quoted(value:string):string {
    if (value == null) {
        return "\"\""
    }
    return "\"" + text.escape_json(value) + "\""
}

method one_line(group_name:string, title:string, state_name:string, ms:int, code:int, msg:string, shot:string, body:string, steps_text:string):string {
    let head:string = "{\"group\":" + quoted(group_name)
    head = head + ",\"case\":" + quoted(title) + ",\"state\":\"" + state_name + "\""
    head = head + ",\"ms\":" + number.to_string(ms) + ",\"code\":" + number.to_string(code)
    head = head + ",\"msg\":" + quoted(msg) + ",\"shot\":" + quoted(shot)
    head = head + ",\"text\":" + quoted(body) + ",\"steps\":" + quoted(steps_text) + "}"
    return head
}

method state_name_of(state:int):string {
    if (state == state_pass) {
        return "pass"
    }
    if (state == state_skip) {
        return "skip"
    }
    return "fail"
}

method mark_of(state_name:string):string {
    if (state_name == "pass") {
        return "ok"
    }
    if (state_name == "skip") {
        return "--"
    }
    return "x"
}

// A handle for one run of a batch: it records the output directory, the current group, the current case, and progress,
// The handle that runs a batch of cases: it keeps this run's output directory, which group is current and how far the current case has got, and writes the steps, the scene and the report. The script only calls its members and never touches those fields.
// Example:
// let started: tr.Run = tr.begin_run("nf.exe", "profile", "out")
export class Run {
    dir:string
    group:string
    group_url:string
    picks:list<string>
    steps:list<string>
    extra:list<string>
    lines:list<string>
    case_name:string
    case_index:int
    home_index:int
    begun:float
    state:int
    code:int
    message:string
    shot:string
    body_file:string
    order:int
    passed:int
    failed:int
    skipped:int

    // -- Selection --

    // An empty list means everything runs. The script picks those titles out of its arguments and hands them over here.
    // Arguments are read-only borrows; keeping a copy is explicit: `slice` returns a new list,
    // while the text inside is shared by both sides.
    // Example:
    // run.pick(["login succeeded"])
    method pick(names:list<string>) {
        this.picks = names.slice(0, length(names))
    }

    // Whether this title is on the picked list; with an empty list everyone is in.
    // Example:
    // console.print(run.picked("title matches"))
    method picked(title:string):boolean {
        if (length(this.picks) == 0) {
            return true
        }
        for (one:string in this.picks) {
            if (one == title) {
                return true
            }
        }
        return false
    }

    // -- Group --

    // A once-per-group opener: record the group name and start URL, then open a tab for group setup such as login,
    // The once-per-group opening: it records the group name and the start URL and opens one tab to build the group's preconditions (logging in and the like). The answer is that page's number, and the script turns it back into a handle with wt.page_at. An empty start URL opens about:blank.
    // Example:
    // let home: int = run.group_begin("login group", "https://example.com/")
    method group_begin(name:string, url:string):int {
        this.group = name
        this.group_url = url
        let start:string = url
        if (start == "") {
            start = "about:blank"
        }
        console.print("")
        console.print(name)
        let made:wt.Page = wt.current_browser().open_page(start)
        this.home_index = made.index
        return made.index
    }

    // The group's ending: closes the tab the group opened. Failing to close it is not an error, since the precondition has already done its job.
    // Example:
    // run.group_end()
    method group_end() {
        if (this.home_index < 0) {
            return
        }
        let gone:wt.Page = wt.page_at(this.home_index)
        this.home_index = -1
        try {
            gone.close()
        } catch (bad_code, bad_msg, bad_at) {
            console.print("  组那一只页签关不掉：" + bad_msg)
        }
    }

    // -- Case --

    // A case opener: open another tab in the same browser (carrying the group's login state) and return its page index.
    // The start of one case: opens another tab in the same browser, so it carries the login the group established, and returns that page's number. The number is kept here, so the screenshot and the page text of a failed case need no help from the script.
    // Example:
    // let index: int = run.case_begin("title matches")
    method case_begin(title:string):int {
        this.order = this.order + 1
        this.case_name = title
        this.state = state_open
        this.code = 0
        this.message = ""
        this.shot = ""
        this.body_file = ""
        this.steps = []
        this.extra = []
        this.begun = time.elapsed()
        let start:string = this.group_url
        if (start == "") {
            start = "about:blank"
        }
        let made:wt.Page = wt.current_browser().open_page(start)
        this.case_index = made.index
        return made.index
    }

    // Write one of these for each step you want recorded; a passing case prints nothing, while a failed one lists the steps it got through.
    // Example:
    // run.step("open login")
    method step(label:string) {
        let ms:int = ((time.elapsed() - this.begun) * 1000.0) as int
        this.steps.add(label + "  " + number.to_string(ms) + " 毫秒")
    }

    // Marks this case passed; case_end prints the line and appends it to the reports.
    // Example:
    // run.case_pass()
    method case_pass() {
        if (this.state == state_open) {
            this.state = state_pass
        }
    }

    // The first case_fail decides the result, so a later assertion failure cannot overwrite the message from the try/catch that already recorded what happened.
    // Example:
    // run.case_fail(205, "element not found")
    method case_fail(bad_code:int, bad_msg:string) {
        if (this.state == state_skip) {
            return
        }
        if (this.state != state_fail) {
            this.state = state_fail
            this.code = bad_code
            this.message = bad_msg
            this.take_scene()
        } else {
            let extra_msg:string = bad_msg
            this.extra.add(take extra_msg)
        }
    }

    // Failure scene: a screenshot and the full-page text. A capture failure is not a new error; the report field is left empty,
    // The scene of a failure: one screenshot and the page's whole text. Failing to capture them is not reported separately, because the report says what the capture threw.
    // Example:
    // run.take_scene()
    method take_scene() {
        let stem:string = this.dir + "/case-" + number.to_string(this.order)
        let page:wt.Page = wt.page_at(this.case_index)
        try {
            page.screenshot(stem + ".png")
            this.shot = stem + ".png"
        } catch (bad_code, bad_msg, bad_at) {
            this.shot = ""
            this.extra.add("截图没拿到：" + bad_msg)
        }
        try {
            let body:string = page.read_body_text()
            if (body == null) {
                body = ""
            }
            file.write(stem + ".txt", body)
            this.body_file = stem + ".txt"
        } catch (bad_code2, bad_msg2, bad_at2) {
            this.body_file = ""
            this.extra.add("整页文字没拿到：" + bad_msg2)
        }
    }

    // The end of one case: prints that line, appends the two reports, and closes the tab this case opened.
    // Example:
    // run.case_end()
    method case_end() {
        let ms:int = ((time.elapsed() - this.begun) * 1000.0) as int
        if (this.state == state_open) {
            this.state = state_fail
            this.message = "这一条没报结果就走到了 case_end"
        }
        let title:string = this.case_name
        let steps_text:string = text.join(this.steps, "; ")
        if (this.state == state_fail) {
            this.failed = this.failed + 1
            console.print("  x " + title + "  " + number.to_string(ms) + " 毫秒")
            for (one:string in this.steps) {
                console.print("      - " + one)
            }
            console.print("      ! " + this.message + "（" + number.to_string(this.code) + "）")
            for (two:string in this.extra) {
                console.print("      ! " + two)
            }
            if (this.shot != "") {
                console.print("      图 " + this.shot + "  页面 " + this.body_file)
            }
        } else {
            this.passed = this.passed + 1
            console.print("  ok " + title + "  " + number.to_string(ms) + " 毫秒")
        }
        this.write_line(ms, title, state_name_of(this.state), this.message, this.shot, this.body_file, steps_text)
        this.close_case_page()
    }

    // Skip: write one report line saying the case exists but was not verified this time. The script decides whether to run it;
    // Skips it: the report keeps one line so a reader can see the case exists and was not checked in this run.
    // Example:
    // run.skip("waits for a later element", "manual check")
    method skip(title:string, reason:string) {
        this.order = this.order + 1
        this.skipped = this.skipped + 1
        console.print("  -- " + title + "  跳过：" + reason)
        this.write_line(0, title, "skip", reason, "", "", "")
    }

    // One result goes to two places at once: a line of jsonl for machines and a line of terminal text for people.
    // Example:
    // run.write_line(12, "title matches", "pass", "", "", "", "")
    method write_line(ms:int, title:string, state_name:string, msg:string, shot_path:string, body_path:string, steps_text:string) {
        let group_name:string = this.group
        let record:string = one_line(group_name, title, state_name, ms, this.code, msg, shot_path, body_path, steps_text)
        file.append(this.dir + "/report.jsonl", record + "\n")
        this.lines.add("[" + mark_of(state_name) + "] " + group_name + " / " + title + "  " + msg + "  " + shot_path)
    }

    // Closes the tab this case opened. A failed close is not reported here; the ending looks once more.
    // Example:
    // run.close_case_page()
    method close_case_page() {
        if (this.case_index < 0) {
            return
        }
        let gone:wt.Page = wt.page_at(this.case_index)
        this.case_index = -1
        try {
            gone.close()
        } catch (bad_code, bad_msg, bad_at) {
            this.extra.add("这一页关不掉：" + bad_msg)
        }
    }

    // The ending: prints the summary, writes the terminal report and closes the browser. A failed case still leaves the exit code at 1, so a batch can tell.
    // Example:
    // run.finish()
    method finish() {
        let total:int = this.passed + this.failed + this.skipped
        let tally:string = "→ " + number.to_string(total) + " 条：通过 " + number.to_string(this.passed) + "，失败 " + number.to_string(this.failed) + "，跳过 " + number.to_string(this.skipped)
        console.print(tally)
        console.print("报告 " + this.dir + "/report.jsonl")
        this.lines.add(take tally)
        file.write(this.dir + "/report.txt", text.join(this.lines, "\n") + "\n")
        wt.current_browser().close()
        if (this.failed > 0) {
            exit (1, "有 " + number.to_string(this.failed) + " 条用例没过")
        }
    }
}

// Starts one run: the output directory is cleared and recreated and the browser is launched. The three arguments line up one for one with the three the script read off the command line.
// Example:
// let opening: tr.Run = tr.begin_run("nf.exe", "profile", "out")
export method begin_run(exe:string, profile:string, dir:string):Run {
    let place:string = dir
    if (file.exists(place)) {
        file.remove_tree(place)
    }
    file.ensure_directories(place)
    let made:Run = new Run()
    made.dir = place
    // Start the browser. The returned handle is not stored: `Browser` has no fields; the connection and process are held in web_test's
    // package-internal state, so ask wt.current_browser() whenever a handle is needed (this layer's fields cannot hold
    // types from another package).
    wt.start(exe, profile)
    made.group = ""
    made.group_url = ""
    made.picks = []
    made.steps = []
    made.extra = []
    made.lines = []
    made.case_name = ""
    made.case_index = -1
    made.home_index = -1
    made.begun = time.elapsed()
    made.state = state_open
    made.code = 0
    made.message = ""
    made.shot = ""
    made.body_file = ""
    made.order = 0
    made.passed = 0
    made.failed = 0
    made.skipped = 0
    return made
}
