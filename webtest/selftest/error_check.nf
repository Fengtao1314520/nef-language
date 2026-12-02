// Two startup failures, one check each: the program does not exist (language error 10111),
// or it exists but is not a browser and never writes the port file (library error 200).
// The latter also verifies that a failed run leaves no process behind:
// cleanup happens inside start; after the test, Task Manager or Get-Process can count processes.
//
// Run with one argument: a profile directory that this program deletes when done:
//
//	./nf.exe webtest/selftest/error_check.nf /tmp/profile

import wt from "libs/web_test"

method check_int(title:string, got:int, want:int):boolean {
    if (got != want) {
        console.print("失败  " + title, "给", got, "要", want)
        return false
    }
    console.print("通过  " + title)
    return true
}

let bad:int = 0
let profile:string = args[0]

// 1. the program is missing
let code_one:int = -1
try {
    let nowhere:wt.Browser = wt.start("C:/Windows/没有这个程序.exe", profile + "/one", 800, 800)
    nowhere.close()
} catch (c, m, at) {
    code_one = c
    console.print("  第一句说的是：", m)
}
let ok1:boolean = check_int("一、程序不在是 10111", code_one, 10111)
if (!ok1) {
    bad = bad + 1
}

// 2. the program exists but is not a browser: it never writes the port file, so 200 is reported at the limit
let code_two:int = -1
try {
    let notabrowser:wt.Browser = wt.start("C:/Windows/System32/cmd.exe", profile + "/two", 800, 800)
    notabrowser.close()
} catch (c2, m2, at2) {
    code_two = c2
    console.print("  第二句说的是：", m2)
}
let ok2:boolean = check_int("二、等不到端口文件是 200", code_two, 200)
if (!ok2) {
    bad = bad + 1
}

file.remove_directory(profile + "/one")
file.remove_directory(profile + "/two")
file.remove_directory(profile)
console.print("—— 自测跑完，失败", bad, "处")
if (bad > 0) {
    exit (1, "起不来那两种情形有 " + number.to_string(bad) + " 处不对")
}
console.print("all passed")
