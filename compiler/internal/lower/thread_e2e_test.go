// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"fmt"
	"os"
	"strings"

	"neflang.org/nf/internal/ir"
	"testing"

	"neflang.org/nf/internal/exetest"
)

// thread_e2e_test.go covers what happens once a second thread really runs: values travel both ways,
// an uncaught throw ends only that thread, the message from an erroneous wait can be caught, waiting
// twice is 10092, the automatic wait at end of scope does not raise, and the three concurrency cases
// accumulated in section 4 (one container, one heap block, one screen line).
// Every case in this file really starts a thread: the batch in sections 2 to 5 pins what must stay
// unchanged with a single thread, while this group pins what must change once a second thread exists.

// TestThreadHandbackInt is the shortest path: start a thread to compute a number, wait for it, and get that number back.
func TestThreadHandbackInt(t *testing.T) {
	got, code := run(t, `
method double(take n:int):int {
    return n * 2
}
let t:Thread<int> = thread.start(double, 21)
console.print(t.wait())
`)
	if got != "42\n" || code != 0 {
		t.Fatalf("得到 %q 码 %d，要 \"42\\n\" 码 0", got, code)
	}
}

// TestThreadHandbackString pins the return type following the angle-bracket parameter on the handle:
// the result is text, not an integer. On the IR and runtime path that value is just an 8-byte number,
// with the type existing only at check time, so this pins "the catching name can be used as text".
func TestThreadHandbackString(t *testing.T) {
	got, code := run(t, `
method shout(take s:string):string {
    return s + "！"
}
let t:Thread<string> = thread.start(shout, "甲")
let answer:string = t.wait()
console.print(answer + answer)
`)
	if got != "甲！甲！\n" || code != 0 {
		t.Fatalf("得到 %q 码 %d，要 \"甲！甲！\\n\" 码 0", got, code)
	}
}

// TestThreadNested pins starting a thread from inside a thread: the started function is an ordinary
// function whose frame lives on that thread's own stack; each thread waits for its own result and hands back its own state block.
func TestThreadNested(t *testing.T) {
	got, code := run(t, `
method inner(take n:int):int {
    return n + 1
}
method outer(take n:int):int {
    let t:Thread<int> = thread.start(inner, take n)
    return t.wait()
}
let a:Thread<int> = thread.start(outer, 40)
console.print(a.wait())
`)
	if got != "41\n" || code != 0 {
		t.Fatalf("得到 %q 码 %d，要 \"41\\n\" 码 0", got, code)
	}
}

// TestThreadClassHandedOver pins handing in a `class` handle: that object belongs to the thread,
// which hands it back at end of its scope, and the main thread never touches it again. There is one
// where a wrong path asks for one block too many or too few.
func TestThreadClassHandedOver(t *testing.T) {
	out, code, total := runHeapAny(t, `
class Count {
    n:int
}
method build(take box:Count):int {
    box.n = box.n + 1
    return box.n
}
let c:Count = new Count(n: 41)
let t:Thread<int> = thread.start(build, take c)
console.print(t.wait())
`)
	if code != 0 || !strings.HasPrefix(out, "42\n") {
		t.Fatalf("得到 %q 码 %d，要开头 \"42\\n\" 码 0", out, code)
	}
	// return changes the count.
	if total < 42 || total > 500 {
		t.Fatalf("堆用量 %d 不在单份归还的形状里", total)
	}
}

// TestThreadUncaughtEndsOnlyThatThread pins the settled rule that an uncaught throw in one thread
// ends only that thread. The screen must show that thread's own error message, after which the main
// thread finishes normally and the exit code remains 0 - ending the whole process would hide the later line.
func TestThreadUncaughtEndsOnlyThatThread(t *testing.T) {
	got, code := run(t, `
method crash(take n:int):int {
    throw (7, "这一条不走了")
}
let t:Thread<int> = thread.start(crash, 1)
console.print("主线程还在")
try {
    console.print(t.wait())
} catch (code, msg, at) {
    console.print("接住了", code)
}
`)
	if code != 0 {
		t.Fatalf("未接住的抛出只结束那一条线程，主线程的退出码仍是 0，得到 %d\n%s", code, got)
	}
	if !strings.Contains(got, "这一条不走了") {
		t.Fatalf("那一条线程自己那一句没打出来：%q", got)
	}
	if !strings.Contains(got, "主线程还在") || !strings.Contains(got, "接住了 10094") {
		t.Fatalf("主线程没接住那一条线程留下的错误号：%q", got)
	}
}

// TestThreadWaitTwiceThrows pins that a name is a null handle after one wait: waiting again is the
// 10092 message, the same answer as taking a member of a null handle.
func TestThreadWaitTwiceThrows(t *testing.T) {
	got, code := run(t, `
method work(take n:int):int {
    return n
}
let t:Thread<int> = thread.start(work, 1)
console.print(t.wait())
try {
    console.print(t.wait())
} catch (code, msg, at) {
    console.print("第二次是", code)
}
`)
	if code != 0 || !strings.Contains(got, "第二次是 10092") {
		t.Fatalf("等过两次要报 10092：%q 码 %d", got, code)
	}
}

// TestThreadScopeEndAutoWait pins the automatic wait at end of scope. It cannot be top-level: top-level
// names go through `nef.release_top`, which hands back program-level slots and does not include a
// thread handle. Inside a function, the `let` goes through this frame's release record, where the
// `ir.KindThread` case of `nef.destroy` emits the automatic wait.
//
// Make it end with an error: the screen must show that thread's own message, the main thread still
// throw in the middle of release code would interrupt the remaining releases.
func TestThreadScopeEndAutoWait(t *testing.T) {
	got, code := run(t, `
method crash(take n:int):int {
    throw (9, "自己结束")
}
method leave() {
    let t:Thread<int> = thread.start(crash, 1)
    console.print("不写 wait")
}
leave()
console.print("尽头之后")
`)
	if code != 0 {
		t.Fatalf("作用域尽头的自动等不该改退出码：%q 码 %d", got, code)
	}
	if !strings.Contains(got, "自己结束") || !strings.Contains(got, "尽头之后") {
		t.Fatalf("那一条线程没被自动等完：%q", got)
	}
	if strings.Contains(got, "10094") {
		t.Fatalf("作用域尽头那一次自动等不该抛 10094：%q", got)
	}
}

// TestThreadConcurrentSameListPush is the first case accumulated in section 4: two threads each take
// a list and allocate and release blocks on the same heap. The heap lock and the `lock xadd` land
// process (exit code 3221225477) or losing or gaining a block in the count.
func TestThreadConcurrentSameListPush(t *testing.T) {
	got, code := run(t, `
method fill(take n:int):int {
    let xs:list<int> = []
    for (i:int from 0 until n) {
        let v:int = i
        xs.add(take v)
    }
    return length(xs)
}
let a:Thread<int> = thread.start(fill, 200)
let b:Thread<int> = thread.start(fill, 300)
console.print(a.wait() + b.wait())
`)
	if code != 0 || got != "500\n" {
		t.Fatalf("两条线程各自推两百与三百项，要 \"500\\n\" 码 0，得到 %q 码 %d", got, code)
	}
}

// TestThreadConcurrentVersionCounter pins the "changed how many times" counter: when two threads
// change separate lists, their atomic increments must not be merged into one. The observable shape
// both threads hit the same slot at once; two lists changed a hundred times each expose this.
func TestThreadConcurrentVersionCounter(t *testing.T) {
	got, code := run(t, `
method churn(take n:int):int {
    let xs:list<int> = []
    for (i:int from 0 until n) {
        let v:int = i
        xs.add(take v)
        xs[0] = i
    }
    return length(xs) + xs[0]
}
let a:Thread<int> = thread.start(churn, 100)
let b:Thread<int> = thread.start(churn, 50)
console.print(a.wait() + b.wait())
`)
	if code != 0 || got != "298\n" {
		t.Fatalf("两条线程各推到一百与五十，要 \"298\\n\" 码 0，得到 %q 码 %d", got, code)
	}
}

// TestThreadPrintLinesNotSplit pins the settled rule that two threads printing at once cannot split
// lines, never in the middle of one.
func TestThreadPrintLinesNotSplit(t *testing.T) {
	got, code := run(t, `
method say(take n:int):int {
    for (i:int from 0 until 50) {
        console.print("线程", n, "的第", i, "行")
    }
    return n
}
let a:Thread<int> = thread.start(say, 1)
let b:Thread<int> = thread.start(say, 2)
console.print(a.wait(), b.wait())
`)
	if code != 0 {
		t.Fatalf("两条线程各打五十行要正常结束，码 %d", code)
	}
	for _, line := range strings.Split(strings.TrimRight(got, "\r\n"), "\n") {
		if !strings.HasPrefix(line, "线程") {
			continue // the final line holds the two threads' results, shaped like 1 2
		}
		if strings.Count(line, "线程") != 1 {
			t.Fatalf("有一行被拆开了：%q", line)
		}
	}
	if !strings.Contains(got, "1 2\n") {
		t.Fatalf("最后那一行没交出两条线程各自的结果：%q", got)
	}
}

// TestThreadTableCrossesChunk pins that the 129th thread is no longer refused: the table
// grows into a second stable chunk while the 128 earlier entry addresses stay valid. A slot
// stays occupied until someone waits for it, so all 129 handles are live when the extra one starts.
func TestThreadTableCrossesChunk(t *testing.T) {
	var src strings.Builder
	src.WriteString(`
method busy(take n:int):int {
    let sum:int = 0
    for (i:int from 0 until n) {
        sum = sum + i
    }
    return sum
}
method fill() {
`)
	for i := 0; i < 128; i++ {
		fmt.Fprintf(&src, "    let a%d:Thread<int> = thread.start(busy, 40)\n", i)
	}
	src.WriteString(`    try {
        let extra:Thread<int> = thread.start(busy, 40)
        console.print("第一百二十九条起成了")
    } catch (code, msg, at) {
        console.print("接住了", code)
    }
}
fill()
console.print("都等完了")
`)
	got, code := run(t, src.String())
	if code != 0 {
		t.Fatalf("跨块之后要正常结束：%q 码 %d", got, code)
	}
	if !strings.Contains(got, "第一百二十九条起成了") {
		t.Fatalf("第一百二十九条不该再被拒绝：%q", got)
	}
	if !strings.Contains(got, "都等完了") {
		t.Fatalf("一百二十九条句柄走到作用域尽头没等完：%q", got)
	}
}

// TestTwoThreadsHeapAlone is the second of the three deferred from segment 4: two threads
// allocating and releasing on the one heap at the same time. Three lists of fifty items each -
// one before the threads, two inside them - must report the same numbers, because there is one
// free list and interleaving without a lock breaks it. A break looks like a stalled process
// (exit code 3221225477) or one block counted twice, so this pins both the code and the totals.
// TestTwoThreadsHeapAlone is the second of the three deferred from segment 4: two threads
// allocating and releasing on the one heap at the same time. Three lists of fifty items each -
// one before the threads, two inside them - must report the same numbers, because there is one
// free list and interleaving without a lock breaks it. A break looks like a stalled process
// (exit code 3221225477) or one block counted twice, so this pins both the code and the totals.
func TestTwoThreadsHeapAlone(t *testing.T) {
	out, code, _ := runHeapAny(t, `
method build(take n:int):int {
    let xs:list<int> = []
    for (i:int from 0 until n) {
        xs.add(i * 2)
    }
    let sum:int = 0
    for (v:int in xs) {
        sum = sum + v
    }
    return sum
}
let before:int = build(50)
let a:Thread<int> = thread.start(build, 50)
let b:Thread<int> = thread.start(build, 50)
console.print(before, a.wait(), b.wait())
`)
	if code != 0 {
		t.Fatalf("两条线程同时在堆上拿放要正常结束（堆锁没护住时是 3221225477）：%q 码 %d", out, code)
	}
	if !strings.HasPrefix(out, "2450 2450 2450\n") {
		t.Fatalf("三份各五十项的读数要相同：%q", out)
	}
}

// TestTwoThreadsContainerTouch pins that one thread's bump does not cost the other its own.
// It cannot pin the atomic add itself: the two lists are two objects, so no cell is ever hit by
// both at once. What it does pin is that a bump is not lost while another thread bumps too.
// TestTwoThreadsContainerTouch pins that one thread's bump does not cost the other its own.
// It cannot pin the atomic add itself: the two lists are two objects, so no cell is ever hit by
// both at once. What it does pin is that a bump is not lost while another thread bumps too.
func TestTwoThreadsContainerTouch(t *testing.T) {
	got, code := run(t, `
method churn(take n:int):int {
    let xs:list<int> = []
    for (i:int from 0 until n) {
        let v:int = i
        xs.add(take v)
    }
    let last:int = 0
    for (i:int from 0 until n) {
        xs[0] = i
        last = xs[0]
    }
    return last
}
let a:Thread<int> = thread.start(churn, 50)
let b:Thread<int> = thread.start(churn, 50)
console.print(a.wait(), b.wait())
`)
	if code != 0 || got != "49 49\n" {
		t.Fatalf("两条线程各推到四十九，要 \"49 49\n\" 码 0，得到 %q 码 %d", got, code)
	}
}

// TestSampleThread compiles the whole `samples/thread.nf` into a real executable and runs it. This
// main thread waits for it before continuing, so those three lines always come first.
func TestSampleThread(t *testing.T) {
	const path = "../../../samples/thread.nf"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读样例失败：%v", err)
	}
	r := exetest.Run(t, buildAt(t, path, string(raw)), "thread.exe")
	want := "thread line  1\nthread line  2\nthread line  3\n" +
		"5050 甲号 42\n3 11\n"
	if r.Stdout != want || r.Code != 0 {
		t.Fatalf("thread.nf 跑出来是 %q 码 %d，要 %q 码 0", r.Stdout, r.Code, want)
	}
}

// TestThreadReleaseRoutesThroughDestroy pins that the automatic wait goes through the runtime type
// descriptor table. Two structurally visible facts: a user function's cleanup calls `nef.destroy`,
// and `@thread_join` appears only inside `nef.destroy`.
// The alternative is emitting `@thread_join` directly at the end of a block (that is what the
// `closerOf` table does). That would be a one-argument call whose result is discarded, while waiting
// that shape is only looked up in `nef.destroy` - so this band deliberately avoids `closerOf`.
func TestThreadReleaseRoutesThroughDestroy(t *testing.T) {
	const src = `
method w(take n:int):string {
    return "甲"
}
method leave():int {
    let t:Thread<string> = thread.start(w, 1)
    return 0
}
console.print(leave())
`
	p := progOf(t, src)
	leave := findFn(p, "leave")
	if leave == nil {
		t.Fatal("leave 没排出来")
	}
	if join := idxOf(leave, func(in ir.Inst) bool { return isCall(in, "@thread_join") }); join >= 0 {
		t.Fatalf("块尾直接发了 @thread_join（第 %d 条）：那一步按返回值形状归还的那一半就没了", join)
	}
	if d := idxOf(leave, func(in ir.Inst) bool { return isCall(in, "nef.destroy") }); d < 0 {
		t.Fatal("块尾没有 nef.destroy：线程句柄的收集点应在形状表那一条路上")
	}
	destroy := findFn(p, "nef.destroy")
	if destroy == nil {
		t.Fatal("nef.destroy 没排出来")
	}
	if idxOf(destroy, func(in ir.Inst) bool { return isCall(in, "@thread_join") }) < 0 {
		t.Fatal("nef.destroy 里没有 @thread_join：ir.KindThread 那一案没排进去")
	}
}

// TestThreadIdsAreTableSlots pins that the number inside a thread handle is the slot in the
// thread table: two live threads are 1 and 2, both waitings wipe their entries, and the third start
// scans the same first free slot, so it reads 1 again. thread.number emits no routine and leaves the
// entry alone, which is why this pins "the number handed back is that slot" - swap it for any other
// human-facing id (an ordinal, the system's number) and this turns red.
// TestThreadIdsAreTableSlots pins that the number inside a thread handle is the slot in the
// thread table: two live threads are 1 and 2, both waitings wipe their entries, and the third start
// scans the same first free slot, so it reads 1 again. thread.number emits no routine and leaves the
// entry alone, which is why this pins "the number handed back is that slot" - swap it for any other
// human-facing id (an ordinal, the system's number) and this turns red.
func TestThreadIdsAreTableSlots(t *testing.T) {
	got, code := run(t, `
method work(take n:int):int {
    return n
}
let a:Thread<int> = thread.start(work, 1)
let b:Thread<int> = thread.start(work, 2)
console.print(a.number(), b.number())
console.print(a.wait(), b.wait())
let c:Thread<int> = thread.start(work, 3)
console.print(c.number())
console.print(c.wait())
`)
	want := "1 2\n1 2\n1\n3\n"
	if code != 0 || got != want {
		t.Fatalf("句柄上的数要就是表项编号：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestWorkerStackGuardPrintsOneLine pins that the per-frame stack check works on a second
// thread too: two hundred thousand recursive levels trip code 10093 inside that thread, only that
// thread ends, and the main thread's wait reads 10094. Before this, the guard was only tested on the
// main thread (the two cases in stack_e2e_test.go), while the stack floor is computed per thread (the
// subtraction from tebStackBase inside @thread_begin). Skip that step and this thread walks straight
// into the operating system terminating the process: neither the printed line nor exit code 0 appears.
// TestWorkerStackGuardPrintsOneLine pins that the per-frame stack check works on a second
// thread too: two hundred thousand recursive levels trip code 10093 inside that thread, only that
// thread ends, and the main thread's wait reads 10094. Before this, the guard was only tested on the
// main thread (the two cases in stack_e2e_test.go), while the stack floor is computed per thread (the
// subtraction from tebStackBase inside @thread_begin). Skip that step and this thread walks straight
// into the operating system terminating the process: neither the printed line nor exit code 0 appears.
func TestWorkerStackGuardPrintsOneLine(t *testing.T) {
	got, code := run(t, `
method walk(n:int, seen:int, depth:int):int {
    if (n == 0) {
        return seen + depth;
    }
    return walk(n - 1, seen + 1, depth + 1);
}
method dive(take n:int):int {
    return walk(n, 0, 0);
}
let t:Thread<int> = thread.start(dive, 200000)
try {
    console.print(t.wait())
} catch (c, msg, at) {
    console.print("接住了", c)
}
console.print("主线程还在")
`)
	if code != 0 {
		t.Fatalf("那一条线程用完栈只结束那一条，主线程的退出码仍是 0，得到 %d\n%s", code, got)
	}
	if !strings.Contains(got, stackLine) {
		t.Fatalf("第二条线程上那段每帧开场的栈检查没生效，屏幕上少的是那一句 10093：%q", got)
	}
	if !strings.Contains(got, "接住了 10094") || !strings.Contains(got, "主线程还在") {
		t.Fatalf("主线程没等到那一条线程的错误结束：%q", got)
	}
}

// TestThreadGenericInstanceArg pins handing a generic instance to another thread. The whitelist
// asks whether a type's release point is per thread yet; the class-handle row is open under ruling
// 123's new reason, and an instance falls in exactly that row rather than through a separate door.
// Both ends need visible evidence: the handed-over box reads its field on the other thread, and the
// one that comes back is released along its own instance's shape entry (without that slot the run
// dies with 3221225477).
// TestThreadGenericInstanceArg pins handing a generic instance to another thread. The whitelist
// asks whether a type's release point is per thread yet; the class-handle row is open under ruling
// 123's new reason, and an instance falls in exactly that row rather than through a separate door.
// Both ends need visible evidence: the handed-over box reads its field on the other thread, and the
// one that comes back is released along its own instance's shape entry (without that slot the run
// dies with 3221225477).
func TestThreadGenericInstanceArg(t *testing.T) {
	got, code := run(t, `
class Box<Item> {
    v:Item
}

method unwrap(take b:Box<int>):int {
    return b.v
}

let g:Box<int> = new Box<int>(v: 41)
let t:Thread<int> = thread.start(unwrap, take g)
console.print(t.wait())
`)
	if code != 0 || got != "41\n" {
		t.Fatalf("泛型实例交进另一条线程：\n got %q 码 %d\nwant \"41\n\" 码 0", got, code)
	}
}

// TestThreadGenericStructArg pins a generic struct as the argument: the value-type row hands over
// a copy, so the original name still reads afterwards. Together with the case above this is what the
// two whitelist rows actually look like.
// TestThreadGenericStructArg pins a generic struct as the argument: the value-type row hands over
// a copy, so the original name still reads afterwards. Together with the case above this is what the
// two whitelist rows actually look like.
func TestThreadGenericStructArg(t *testing.T) {
	got, code := run(t, `
struct Pnt<N> {
    x:N
}

method sum(take p:Pnt<int>):int {
    return p.x + 1
}

let a:Pnt<int> = Pnt<int> { x: 8 }
let before:int = a.x
let t:Thread<int> = thread.start(sum, take a)
console.print(t.wait(), before)
`)
	if code != 0 || got != "9 8\n" {
		t.Fatalf("泛型 struct 交进去要的是拷一份、原来那个名字照旧读得出来：\n got %q 码 %d\nwant \"9 8\n\"", got, code)
	}
}

// TestThreadReturnIsGenericInstance pins an instance in Thread<T>: the started function returns
// Box<int>, so the handle still follows the return type, and what comes back prints and releases along
// that instance's shape. Nothing new is ruled here; what is pinned is that the return path and the
// argument path are not two separate implementations.
// TestThreadReturnIsGenericInstance pins an instance in Thread<T>: the started function returns
// Box<int>, so the handle still follows the return type, and what comes back prints and releases along
// that instance's shape. Nothing new is ruled here; what is pinned is that the return path and the
// argument path are not two separate implementations.
func TestThreadReturnIsGenericInstance(t *testing.T) {
	got, code := run(t, `
class Box<Item> {
    v:Item
}

method make(take n:int):Box<int> {
    return new Box<int>(v: n)
}

let t:Thread<Box<int>> = thread.start(make, 7)
let g:Box<int> = t.wait()
console.print(g, g.v)
`)
	if code != 0 || got != "Box<int> { v: 7 } 7\n" {
		t.Fatalf("尖括号里写一只实例的那一路：\n got %q 码 %d\nwant \"Box<int> { v: 7 } 7\n\"", got, code)
	}
}

// TestThreadCompositeTransferE2E verifies moving list, dict, Bytes, Json, and tagged enum
// values across threads under single `take` ownership with zero live heap/thread leaks.
func TestThreadCompositeTransferE2E(t *testing.T) {
	t.Setenv("NEF_LEAK_REPORT", "1")
	out, code := run(t, `
enum JobResult {
    Empty
    Ready(total:int, label:string)
}
method sumList(take xs:list<int>):list<int> {
    let extra:int = xs[0] + xs[1]
    xs.add(take extra)
    return xs
}
method bumpDict(take d:dict<string, int>):int {
    return d["k"] + 1
}
method wrapBytes(take b:Bytes):int {
    return length(b)
}
method readJson(take j:Json):string {
    return j.to_json()
}
method echoEnum(take r:JobResult):JobResult {
    return r
}
method runAll() {
    let xs:list<int> = [10, 20]
    let t1:Thread<list<int>> = thread.start(sumList, take xs)
    let ys:list<int> = t1.wait()

    let d:dict<string, int> = {"k": 41}
    let t2:Thread<int> = thread.start(bumpDict, take d)

    let b:Bytes = bytes.allocate(5)
    let t3:Thread<int> = thread.start(wrapBytes, take b)

    let j:Json = json.parse("[1,2]")
    let t4:Thread<string> = thread.start(readJson, take j)

    let r:JobResult = JobResult.Ready(total: 9, label: "ok")
    let t5:Thread<JobResult> = thread.start(echoEnum, take r)
    let r2:JobResult = t5.wait()

    let label:string = ""
    switch (r2) {
        case Empty:
            label = "empty"
        case Ready(tot, lbl):
            label = $"{lbl}:{tot}"
    }
    console.print(ys[2], t2.wait(), t3.wait(), t4.wait(), label)
}
runAll()
`)
	if code != 0 || !strings.HasPrefix(out, "30 42 5 [1,2] ok:9\n") {
		t.Fatalf("composite cross-thread transfer failed:\n got %q code %d", out, code)
	}
	if !strings.Contains(out, "live_blocks=0") || !strings.Contains(out, "threads=0") {
		t.Fatalf("expected zero live heap blocks and threads after composite transfer:\n%s", out)
	}
}

// TestThreadWaitTimeoutE2E verifies non-destructive timeout waiting: wait_timeout returns
// true once the worker completes without releasing the handle, so wait() still returns the result
// and NEF_LEAK_REPORT=1 reports zero live heap blocks and threads.
func TestThreadWaitTimeoutE2E(t *testing.T) {
	t.Setenv("NEF_LEAK_REPORT", "1")
	out, code := run(t, `
method slow(take n:int):int {
    time.sleep(60)
    return n * 3
}
let t:Thread<int> = thread.start(slow, 14)
let early:boolean = t.wait_timeout(0)
let ready:boolean = t.wait_timeout(5000)
let res:int = t.wait()
console.print(early, ready, res)
`)
	if code != 0 || !strings.HasPrefix(out, "false true 42\n") {
		t.Fatalf("thread.wait_timeout E2E failed:\n got %q code %d", out, code)
	}
	if !strings.Contains(out, "live_blocks=0") || !strings.Contains(out, "threads=0") {
		t.Fatalf("expected zero live heap blocks and threads after wait_timeout:\n%s", out)
	}
}
