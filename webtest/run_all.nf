// webtest/run_all.nf -- run a batch of case files and merge their reports. This layer is also written in Nef:
// directory scanning uses file.list_names, process starts use process.start/wait, and each report is read with file.read + json.parse;
// no new language capability was added for this layer.
//
// Run it from the repository root; the cases directory must be absolute because the fixtures URL needs it:
//
//	./nf.exe webtest/run_all.nf "C:/Program Files/Google/Chrome/Application/chrome.exe" <repo>/webtest/cases <empty-output-dir>
//
// The fourth argument is nf.exe's own path (default `nf.exe` in the current directory);
// the fifth selects case files by name without .nf, comma-separated, such as login,list_page.
// Do not put a trailing separator on the cases directory: the fixtures directory is built from its parent.
//
// Output files:
//   <out>/<name>/report.jsonl, report.txt and screenshots   one set per case, written by test_run
//   <out>/all.jsonl                                      one line per case plus a final summary
//   <out>/all.txt                                        the same content, laid out for people
// Each case gets its own profile (<out>/profiles/<name>) so two processes do not contend for one browser directory.
//
// Exit code: 0 all pass; 1 a case failed; 2 the run could not complete (missing cases directory or a failed case process).

let browser:string = args[0]
let cases_dir:string = args[1]
let out_root:string = args[2]
let nf_path:string = "nf.exe"
let want:string = ""
// path.directory_name has no trailing separator by definition, so a slash is added explicitly below;
// otherwise webtest/cases + fixtures would become webtestfixtures.
let fixdir:string = path.directory_name(cases_dir) + "/fixtures"

let total:int = 0
let passed:int = 0
let failed:int = 0
let skipped:int = 0
let broken:int = 0
let all_rows:list<string> = []
let fail_notes:list<string> = []
let ran:list<string> = []

if (length(args) > 3) {
    nf_path = args[3]
}
if (length(args) > 4) {
    want = args[4]
}

method in_want(stem_name:string):boolean {
    if (want == "") {
        return true
    }
    let parts:list<string> = want.split(",")
    for (i:int from 0 until length(parts)) {
        let one:string = parts[i]
        if (one == stem_name) {
            return true
        }
    }
    return false
}

method text_of(slot:Json):string {
    if (slot == null) {
        return ""
    }
    let got:string = slot.to_text()
    if (got == null) {
        return ""
    }
    return got
}

// After a case finishes, read its report.jsonl back: add to the totals and append each line with the file name to all.jsonl.
// The appended line is not regenerated as JSON: a `file` field is inserted at the front and the rest is copied verbatim,
// avoiding a second escaping pass that would change paths and text in the original.
method collect(target_dir:string, stem_name:string) {
    let report:string = target_dir + "/report.jsonl"
    if (!file.exists(report)) {
        console.print("  这一份没有报告：" + report)
        broken = broken + 1
        return
    }
    let rows:list<string> = file.read(report).split("\n")
    for (i:int from 0 until length(rows)) {
        let row:string = rows[i]
        if (length(row) < 2) {
            continue
        }
        let doc:Json = json.parse(row)
        if (doc == null) {
            console.print("  报告里有一行不是 JSON，跳过去")
            continue
        }
        let kind:string = text_of(doc["state"])
        total = total + 1
        if (kind == "pass") {
            passed = passed + 1
        }
        if (kind == "skip") {
            skipped = skipped + 1
        }
        if (kind == "fail") {
            failed = failed + 1
            let title:string = text_of(doc["case"])
            let why:string = text_of(doc["msg"])
            let note:string = stem_name + " / " + title + "：" + why
            fail_notes.add(take note)
        }
        let cut:string = row.slice(1, length(row))
        let quoted:string = text.escape_json(stem_name)
        let merged:string = "{\"file\":\"" + quoted + "\"," + cut
        all_rows.add(take merged)
    }
    ran.add(take stem_name)
}

if (!file.exists(cases_dir)) {
    exit (2, "那个目录不在：" + cases_dir)
}
// The fixtures directory is built from the cases directory's parent, and case scripts need it as a file:/// URL;
// that URL form does not accept relative paths (verified: with webtest/cases the title came from
// `file:///webtest/fixtures/list.html`, not the intended page), so an absolute path is required here.
if (!path.is_absolute(cases_dir)) {
    exit (2, "cases 目录要给绝对路径（浏览器那头的 file:/// 网址要用到它）：" + cases_dir)
}
file.ensure_directories(out_root)

let names:list<string> = file.list_names(cases_dir)
for (i:int from 0 until length(names)) {
    let name:string = names[i]
    if (!name.ends_with(".nf")) {
        continue
    }
    let stem:string = name.slice(0, length(name) - 3)
    if (!in_want(stem)) {
        continue
    }
    let one_out:string = out_root + "/" + stem
    let one_prof:string = out_root + "/profiles/" + stem
    let case_path:string = cases_dir + "/" + name
    let cmd:string = nf_path + " \"" + case_path + "\" \"" + browser + "\" \"" + one_prof + "\" \"" + one_out + "\" \"" + fixdir + "\""
    console.print("跑 " + stem)
    let one:Process = process.start(cmd)
    let code:int = one.wait()
    if (code != 0 && code != 1) {
        console.print("  这一份没跑成：退出码 " + number.to_string(code))
        broken = broken + 1
    }
    collect(one_out, stem)
}

let tally:string = "→ " + number.to_string(length(ran)) + " 份，" + number.to_string(total) + " 条：通过 " + number.to_string(passed) + "，失败 " + number.to_string(failed) + "，跳过 " + number.to_string(skipped)
console.print("")
console.print(tally)
for (note:string in fail_notes) {
    console.print("  x " + note)
}
all_rows.add(take tally)
file.write(out_root + "/all.jsonl", text.join(all_rows, "\n") + "\n")
file.write(out_root + "/all.txt", text.join(all_rows, "\n") + "\n")
console.print("报告 " + out_root + "/all.jsonl")

if (broken > 0) {
    exit (2, "有 " + number.to_string(broken) + " 份没跑成")
}
if (failed > 0) {
    exit (1, "有 " + number.to_string(failed) + " 条用例没过")
}
