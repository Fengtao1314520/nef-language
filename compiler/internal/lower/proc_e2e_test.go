// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"path/filepath"
	"strings"
	"testing"
)

// proc_e2e_test.go covers three process-member behaviors: starting a program, waiting for it to get
// the exit code, and releasing it without waiting.
// Three paths each verify one thing:
// first, `wait()` returns the child's own exit code, while `console.print` prints the type name,
// not that number; second, `close()`, end of scope for the name, and destruction of the field block
// all really terminate the process - this can only be checked by "it would have written a file after
// one second, but after release three seconds pass and the file is absent" (a similar approach is in
// net_e2e_test.go's TestListenerScopeEndFreesPort: being able to rebind the port is the evidence that
// the close took effect); third, the error codes for failed start, a full process table, and member access on a null handle.
//
// Child processes always use the built-in `cmd.exe`: this group depends on no third-party program.

// slowLine builds that command line and file path: wait about one second, then write "late" to the
// out file. Quoting both ends is the convention here - the language neither splits arguments nor adds quotes.
func slowLine(out string) string {
	return `let line:string = "cmd.exe /c \"ping -n 2 127.0.0.1 >nul & echo late > ` +
		filepath.ToSlash(out) + `\""
`
}

func TestProcessWaitExitCode(t *testing.T) {
	got, code := run(t, `
let p:Process = process.start("cmd.exe /c exit 7")
console.print(p)
console.print(p.wait())
let q:Process = process.start("cmd.exe /c exit 0")
console.print(q.wait())
let none:Process = null
console.print(none)
`)
	want := "Process\n7\n0\nnull\n"
	if got != want || code != 0 {
		t.Fatalf("退出码那一头不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestProcessQuoteRule checks that "a path with spaces needs its own quotes" works:
// the program name is quoted as one piece, and later arguments still use spaces as separators.
func TestProcessQuoteRule(t *testing.T) {
	got, code := run(t, `
let root:string = environment.get("SystemRoot")
let line:string = "\"" + root + "\\System32\\cmd.exe\" /c exit 9"
let p:Process = process.start(line)
console.print(p.wait())
`)
	if got != "9\n" || code != 0 {
		t.Fatalf("加了引号的那一条起不成: got %q 码 %d", got, code)
	}
}

// TestProcessCloseEndsTheChild checks that early recycling really terminates the process: the
// child would have written that file after about one second, but close() is called at once and three
// seconds later the file is absent.
// An exit code cannot be used here: after close() the name is invalid and wait() raises 10092, so there is no exit code to get.
func TestProcessCloseEndsTheChild(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "close.txt")
	got, code := run(t, slowLine(marker)+`
let p:Process = process.start(line)
p.close()
time.sleep(3000)
console.print(file.exists("`+filepath.ToSlash(marker)+`"))
`)
	if got != "false\n" || code != 0 {
		t.Fatalf("收了之后那个文件还是落了（或跑不通）: got %q 码 %d", got, code)
	}
}

// TestProcessScopeEndEndsTheChild checks the end-of-scope path: a method starts one process and
// the @proc_close emitted by lowering at end of body and end of frame.
func TestProcessScopeEndEndsTheChild(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "scope.txt")
	got, code := run(t, slowLine(marker)+`
method fire(l:string) {
    let p:Process = process.start(l)
}
fire(line)
time.sleep(3000)
console.print(file.exists("`+filepath.ToSlash(marker)+`"))
`)
	if got != "false\n" || code != 0 {
		t.Fatalf("作用域尽头那一次没收掉进程（或跑不通）: got %q 码 %d", got, code)
	}
}

// TestProcessFieldEndsTheChild checks that Process can live in a `class` field and that destroying
// that block calls `@proc_close`, not `@net_close` (the runtime type descriptor table's type number exists precisely to tell these apart).
func TestProcessFieldEndsTheChild(t *testing.T) {
	dir := t.TempDir()
	marker := filepath.Join(dir, "field.txt")
	got, code := run(t, slowLine(marker)+`
class Holder {
    child:Process
}
method hold(l:string) {
    let h:Holder = new Holder(child: process.start(l))
}
hold(line)
time.sleep(3000)
console.print(file.exists("`+filepath.ToSlash(marker)+`"))
`)
	if got != "false\n" || code != 0 {
		t.Fatalf("字段那一头没把进程收掉: got %q 码 %d", got, code)
	}
}

// TestProcessRefused checks three failure paths: cannot start (with raw system error 2 = file not
// found; an empty command line has no system number), full process table, and member access on a null handle.
func TestProcessRefused(t *testing.T) {
	cases := []struct {
		src, want string
	}{
		{`let p:Process = process.start("没有这个程序.exe")`, "10111): failed to start process (system code 2)"},
		{`let p:Process = process.start("")`, "10111): failed to start process"},
		{`let none:Process = null
console.print(none.wait())`, "10092): null reference dereference"},
		{`let p:Process = process.start("cmd.exe /c exit 3")
p.close()
console.print(p.wait())`, "10092): null reference dereference"},
	}
	for _, c := range cases {
		got, code := run(t, c.src+"\n")
		if code != 1 || !strings.Contains(got, c.want) {
			t.Fatalf("%s 得到 %q 码 %d，要含 %q", c.src, got, code, c.want)
		}
	}

	// Full process table: 140 levels of recursion each holding an unreleased child (table capacity is 128)
	got, code := run(t, `
method hold(n:int) {
    let p:Process = process.start("cmd.exe /c exit 0")
    if (n > 0) {
        hold(n - 1)
    }
}
hold(140)
console.print("没撞")
`)
	if code != 1 || !strings.Contains(got, "10112): too many running child processes") {
		t.Fatalf("表满那一头得到 %q 码 %d，要 10112 那一句", got, code)
	}
}

// TestProcessNothingOnHeap checks that this group allocates nothing on the heap: the value in hand is
// a process-table entry, not a memory block. Two hundred rounds each start, wait, and release, and cumulative usage should stay near the first block.
func TestProcessNothingOnHeap(t *testing.T) {
	if used := heapAt(t, `
let total:int = 0
for (i:int from 0 until 200) {
    let p:Process = process.start("cmd.exe /c exit 0")
    total = total + p.wait()
}
console.print(total)
`); used > 4000 {
		t.Errorf("两百圈各起各等：累计 %d 字节：这一档不该在堆上要东西", used)
	}
}
