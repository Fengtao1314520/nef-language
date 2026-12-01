// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// cellfree_e2e_test.go covers several scenarios that guarantee "not destroying the wrong holder"
// after the "container position overwrite" implementation.
//
// Overwriting a container position destroys the old value that was swapped out, so three things
// must hold:
//   - reading a position does not take the value; that position still holds the original after,
//     and only overwriting it counts as "swapping out";
//   - overwriting while iterating this list hits 10033 (the borrow is the old block), and does not
//     walk a full round holding already-released memory;
//   - overwriting a class field still does not destroy - reading a field still counts as handing
//     out, and that block may be held by another holder.
package lower_test

import (
	"strings"
	"testing"
)

// TestTakeThenOverwrite: first copy out the one in that position (reading a position does not
// take it; to keep it, take a copy yourself), then overwrite it: the overwrite destroys the old
// value that was swapped out, the copy in hand is unaffected; and when the list is later torn
// down, it must not destroy a second time.
func TestTakeThenOverwrite(t *testing.T) {
	got, code := run(t, `
let xs:list<string> = ["甲", "乙"]
let a:string = xs[0] + ""
xs[0] = "丙丙".slice(0, 2)
console.print(a, xs[0], length(xs))
`)
	if got != "甲 丙丙 2\n" || code != 0 {
		t.Fatalf("overwriting a position does not touch the copy in hand: got %q code %d", got, code)
	}
}

// TestOverwriteWhileIterating: iteration hands out a read-only borrow, borrowing the old block in
// that position; overwriting it must make this round hit 10033, rather than continuing to walk
// with an already-destroyed object.
func TestOverwriteWhileIterating(t *testing.T) {
	got, code := run(t, `
let xs:list<string> = ["甲", "乙"]
for (s:string in xs) {
    xs[0] = "丙".slice(0, 1)
}
console.print("走完")
`)
	if code == 0 {
		t.Fatalf("overwriting that position while iterating the list should be caught, but it ran to completion: %q", got)
	}
	if code != 1 || got != "error (10033): container modified during iteration (at t.nf 4:7)\n" {
		t.Fatalf("overwriting during iteration should be the 10033 message, got %q code %d", got, code)
	}
}

// TestDictValueCycleStress: mixes "add, overwrite, read, remove" in one round and runs 8000
// rounds: the numbers must be right, no crash, and nothing still alive must be destroyed
// (destroying the wrong object would make this round read 0 or throw an empty handle).
func TestDictValueCycleStress(t *testing.T) {
	got, code := run(t, `
class Row {
    n:int
    kids:list<int>
}
let d:dict<string, Row> = {}
let first:string = "头".slice(0, 1)
d.set(first, new Row(n: 1, kids: [1, 2]))
let total:int = 0
for (i:int from 0 until 8000) {
    let k:string = "头".slice(0, 1)
    d.set(k, new Row(n: i, kids: [i]))       // 命中：没收下的那个键当场拆，旧值也拆
    total = total + d["头"].n + length(d["头"].kids)   // 读两遍同一个位置，第二遍还在
    let k2:string = "头".slice(0, 1)
    d.set(k2, new Row(n: 1, kids: [1, 2, 3]))
    total = total + length(d["头"].kids)
    let k3:string = "尾".slice(0, 1)
    d.set(k3, new Row(n: 3, kids: []))
    d.remove("尾")
}
console.print(total, length(d), d["头"].n)
`)
	// Hand-computed numbers for this round: after the first add, that position is Row(n=i, kids
	// one position) → add i+1; the second add swaps to kids three positions → add 3. Each round
	// i+4, 8000 rounds = 8000×7999/2 + 32000 = **32,028,000**.
	// The table ends with 1 entry ("尾" is removed right after being added), and the "头" position
	// is the n=1 added by k2.
	if got != "32028000 1 1\n" || code != 0 {
		t.Fatalf("mixed 8000 rounds did not run correctly: got %q code %d", got, code)
	}
}

// TestTakeIntoBorrow 从容器里读出来的那一份交给只读借用的标准库组函数：调用结束谁都不析构它，
// 那个位置之后还留着值。核对"读两遍值一样、位置不为空句柄"。
func TestTakeIntoBorrow(t *testing.T) {
	got, code := run(t, `
let xs:list<string> = ["甲乙丙".slice(0, 3)]
console.print(length(xs[0]), xs[0] == null)
`)
	if got != "3 false\n" || code != 0 {
		t.Fatalf("读出来交给标准库那一路不对：得到 %q 码 %d", got, code)
	}
}

// TestTakeBorrowTwice 同一个位置读两次：读一个位置不拿走，第二趟读到的还是那一份。
// 这一条若第二趟读到空句柄，就是把借来的那一份当成要归还的中间值析构掉了。
func TestTakeBorrowTwice(t *testing.T) {
	got, code := run(t, `
let xs:list<string> = ["甲"]
console.print(xs[0])
console.print(xs[0] == null)
let d:dict<string, int> = {"k": 1}
console.print(d["k"] + 1, d.contains("k"))
`)
	want := "甲\nfalse\n2 true\n"
	if got != want || code != 0 {
		t.Fatalf("读两遍不空：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestTakeToNameThenBorrow 三条路混在一起：摘出来交给有名字的变量（由声明那个位置负责释放）、
// 读一个位置交给只读借用的用户函数、
// 写进字段那一个位置（交接手，源名字交出之后就作废）。
// 三千圈跑下来数对、不崩溃，说明这三套规则互不干扰。
func TestTakeToNameThenBorrow(t *testing.T) {
	got, code := run(t, `
class Node {
    n:int
}
class Hold {
    item:Node
}
method peek(nd:Node):int {
    return nd.n
}
let total:int = 0
for (i:int from 0 until 3000) {
    let ns:list<Node> = [new Node(n: i), new Node(n: i + 1)]
    let a:Node = ns.remove_at(0)
    let h:Hold = new Hold(item: a)
    total = total + peek(ns[0]) + h.item.n
}
console.print(total)
`)
	if code != 0 {
		t.Fatalf("混合三千圈退出码 %d（要 0）：\n%s", code, got)
	}
	// 每轮 (i+1) + i = 2i+1，三千圈 = 2×4,498,500 + 3,000 = 9,000,000
	if got != "9000000\n" {
		t.Fatalf("混合三千圈的总数不对：得到 %q", got)
	}
}

// TestHandBackRegistersReceiver 覆盖 return 那一侧的释放规则：被调方把从容器里摘出来的那一份
// return 出来，递进去的那一块出了被调方只剩接住它的那个位置持有 ⇒ 那个位置登记成持有者、块尾释放。
// 三千圈混两条路（读走的与当场新造的），释放早了就会读到已析构的块、总数就不对。
//
// 旧规则里"被调方把参数原样 return 出来"那一条已经走不通了：实参是只读借用，
// `return 那一个参数` 在编译期就拒，所以这里换用容器那一个位置摘出来的那一份。
func TestHandBackRegistersReceiver(t *testing.T) {
	got, code := run(t, `
class Note {
    n:int
}
method back(cs:list<Note>):Note {
    return cs.remove_at(0)
}
method peek(cs:list<Note>):int {
    return length(cs)
}
let total:int = 0
for (i:int from 0 until 3000) {
    let cs:list<Note> = [new Note(n: i), new Note(n: 7)]
    let got:Note = back(cs)
    total = total + got.n + peek(cs)
}
console.print(total)
`)
	if code != 0 {
		t.Fatalf("转手回来三千圈退出码 %d（要 0）：\n%s", code, got)
	}
	// 每轮 i + 1（摘走一个之后容器里还剩一个）：4,498,500 + 3,000
	if got != "4501500\n" {
		t.Fatalf("转手回来三千圈的总数不对：得到 %q", got)
	}
}

// TestHandBackTwoPathsNotRegistered 覆盖保守的一面：函数有两条带值的 return，只有一条把
// 容器里那一块交出去，另一条当场新造 ⇒ 两条路递出来的块不是同一处来历，接住的那个位置
// 只能按"return 出去的那一份归调用方"这一条通用规则释放，一笔画多了就是错误析构。
func TestHandBackTwoPathsNotRegistered(t *testing.T) {
	got, code := run(t, `
class Note {
    n:int
}
method pick(cs:list<Note>, fresh:boolean):Note {
    if (fresh) {
        return new Note(n: 7)
    }
    return cs.remove_at(0)
}
let total:int = 0
for (i:int from 0 until 300) {
    let cs:list<Note> = [new Note(n: i)]
    let got:Note = pick(cs, i == 0)
    total = total + got.n
}
console.print(total)
`)
	if code != 0 {
		t.Fatalf("两条 return 路三百圈退出码 %d（要 0）：\n%s", code, got)
	}
	// 头一圈走的是 fresh 那一支拿到 7，其余 299 圈拿到 i
	if got != "44857\n" {
		t.Fatalf("两条 return 路的总数不对：得到 %q", got)
	}
}

// TestHandBackPremiseHeldByFrontEnd 验证这一族的前提由前端守住：实参是只读借用，
// 被调方既不能把参数 `return` 给调用方，也不能把它交进容器或字段那一个位置——
// "带回来了"与"另有持有者"两种情况不会同时出现。
func TestHandBackPremiseHeldByFrontEnd(t *testing.T) {
	if err := compileErr(`
class Note {
    n:int
}
method stash(n:Note):Note {
    return n
}
console.print(1)
`); err == nil || !strings.Contains(err.Error(), "参数 n 是只读借用") {
		t.Fatalf("把只读借用的参数 return 出去该被拦：err=%v", err)
	}
	if err := compileErr(`
class Note {
    n:int
}
method stash(cs:list<Note>, n:Note) {
    cs.add(n)
}
console.print(1)
`); err == nil || !strings.Contains(err.Error(), "参数 n 是只读借用") {
		t.Fatalf("把只读借用的参数交进容器那一个位置该被拦：err=%v", err)
	}
}
