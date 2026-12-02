// One case file holds one group: this is the form login group, five cases.
//
// Run from the repository root; fixdir is the absolute path of webtest/fixtures in forward-slash form:
//
//	./nf.exe webtest/cases/login.nf "C:/Program Files/Google/Chrome/Application/chrome.exe" /tmp/profile /tmp/out <repo>/webtest/fixtures
//
// The fifth argument is the title to select; omit it to run all cases.
// Results go to /tmp/out: one line per case in the terminal, the same batch in report.jsonl, and a failed case carries a screenshot and full-page text.
//
// Four writing rules in this file need explanation:
// 1. `run` and `page` are at top level and the functions below access them directly: a case file runs once, and top-level variables are
//    overwritten once per case; that is shorter than passing handles into each function (which is possible: parameters are read-only borrows and do not void the name);
// 2. a top-level `let` can be reassigned in a user function, so `page = wt.page_at(...)` is valid and
//    is overwritten once per case;
// 3. reading a position gives a read-only borrow and leaves the position in place; a borrow cannot be bound directly to a name,
//    so a title to keep is written as `let title:string = titles[i]` (text bound to a name shares the block and does not void the position), and that name is used afterwards;
// 4. retries live in the script: the 'waits for a later element' case runs twice, the first time waiting only
//    20 ms and deliberately failing with 205, the second waiting 3000 ms and passing -- the report therefore has two lines with the same title.

import wt from "libs/web_test"
import tr from "libs/test_run"

method before_each(which:int) {
    run.step("每条用例开头先确认这一页开门")
    page.expect_title("登录")
}

method after_each(which:int) {
    run.step("把那句提示清掉")
    page.find_element_by_css("#tip").write_text("")
}

method one_case(which:int) {
    switch (which) {
        0 {
            run.step("填上用户名")
            page.find_element_by_css("#name").write_text("nef")
            run.step("填上密码")
            page.find_element_by_css("#pass").write_text("1234")
            run.step("点登录")
            page.find_element_by_css("#submit").click()
            run.step("看到欢迎那一句")
            page.expect_text_css("#tip", "欢迎, nef")
        }
        1 {
            run.step("填上用户名与不对的密码")
            page.find_element_by_css("#name").write_text("nef")
            page.find_element_by_css("#pass").write_text("不对的那一个")
            run.step("点登录")
            page.find_element_by_css("#submit").click()
            run.step("看到那一句拒绝")
            page.expect_text_css("#tip", "用户名或密码不对")
        }
        2 {
            run.step("等那半秒后自己消失的提示")
            page.find_element_by_css(".banner").expect_gone(3000)
        }
        4 {
            run.step("等那块 400 毫秒后才出来的方块")
            if (tries == 1) {
                page.wait_for_element_by_css("#arrived", 20)
            } else {
                let arrived:wt.Element = page.wait_for_element_by_css("#arrived", 3000)
                arrived.expect_text("后出来的那块", 1000)
            }
        }
    }
}

method group_login() {
    let home_index:int = run.group_begin("表单登录", start_url)
    wt.page_at(home_index).expect_title("登录")
    for (i:int from 0 until length(titles)) {
        let title:string = titles[i]
        if (!run.picked(title)) {
            continue
        }
        if (i == 3) {
            run.skip(title, "这一条要先把那句空账号的提示文案定了再开")
            continue
        }
        let passes:int = 1
        if (i == 4) {
            passes = 2
        }
        for (pass:int from 0 until passes) {
            tries = pass + 1
            page = wt.page_at(run.case_begin(title))
            try {
                before_each(i)
                one_case(i)
                run.case_pass()
            } catch (bad_code, bad_msg, bad_at) {
                run.case_fail(bad_code, bad_msg)
            }
            try {
                after_each(i)
            } catch (bad_code2, bad_msg2, bad_at2) {
                run.case_fail(bad_code2, bad_msg2)
            }
            run.case_end()
        }
    }
    run.group_end()
}

let titles:list<string> = ["填对了就进得去", "错密码进不去", "那半秒后的提示自己消失", "空账号也点", "等那块后出来的"]
let picks:list<string> = []
let exe:string = args[0]
let profile:string = args[1]
let out_dir:string = args[2]
let fixdir:string = args[3]
let start_url:string = "file:///" + fixdir + "/form.html"
let page:wt.Page = null
let tries:int = 0
let run:tr.Run = tr.begin_run(exe, profile, out_dir)

if (length(args) > 4) {
    picks.add(args[4])
}
run.pick(picks)
group_login()
run.finish()
