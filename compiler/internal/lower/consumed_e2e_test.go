// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// consumed_e2e_test.go covers the "did the receiving side keep it" half of the hand-out ledger
// rules.
//
// Previously "a value was handed out" was never registered, so each round leaked a whole block
// (measured 88 bytes/round).
// The current criterion has two layers: arguments are read-only borrows, so parameters of
// user-written functions and methods no longer take the copy from the caller; the name does not
// become invalid, and the source position is still released by the caller's frame. Only five
// positions take over - handing to a name, writing into a `class` field, writing into a container
// position, boxing, and `return` to the position that catches it - after these five, the source
// position must not release one extra time.
// Two holders releasing the same block equals wrongly destroying the other's memory, so
// registration errs on the conservative side.
//
// Both ends must be covered: after release, the program result is still correct (the leak side is
// measured by heap_e2e_test.go's per-round growth table); and the **no double release** side can
// only be verified by actual runs - destroying a block held by someone else shows up as numeric
// errors after dozens of rounds or an immediate segfault.

package lower_test

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/ir"
)

// dropCallee only reads the length, does not take it.
const dropCallee = `
method use(xs:list<int>):int {
    return length(xs)
}
`

// destroyedSlots returns the set of positions released by each nef.destroy in this function
// (static slots written as @N).
func destroyedSlots(fn *ir.Func) map[string]bool {
	out := map[string]bool{}
	for _, in := range fn.Body {
		if c, ok := in.(*ir.Call); ok && c.Fn == "nef.destroy" {
			out[c.Args[0].String()] = true
		}
	}
	return out
}

// TestConsumedArgFreedByCaller is the minimal case: the top level hands a static slot to a
// function that does not take it; this release should appear in the record at the end of the
// program (handed out ≠ not my job to release). The release position is in `nef.release_top` -
// top-level names live in static slots.
// Static slot numbering: acc=@0, the entry top-level args=@1 (the rule counts it as a `let` in
// the entry top level).
func TestConsumedArgFreedByCaller(t *testing.T) {
	src := dropCallee + `
let acc:list<int> = [1, 2, 3]
console.print(use(acc))
`
	got, code := run(t, src)
	if want := "3\n"; got != want || code != 0 {
		t.Fatalf("after handing to a function that does not take it, even the numbers are wrong:\n got %q code %d\nwant %q", got, code, want)
	}
	slots := destroyedSlots(findFn(progOf(t, src), releaseName))
	if !slots["@0"] {
		t.Fatalf("acc (@0) should be returned at the end of the program, the end record is %v", keys(slots))
	}
}

// TestAnonymousArgFreedAtCallSite covers the **nameless** half: `use([1, 2, 3])`,
// `count("甲" + "乙")`, `hold(new Bag(n: i))` - a block freshly created by an expression, with no
// second holder besides the call-site position register, and the callee does not take it, so the
// call layer registers it and releases it at the block tail (this family previously leaked whole
// blocks).
func TestAnonymousArgFreedAtCallSite(t *testing.T) {
	src := `
class Bag {
    n:int
}
method use(xs:list<int>):int {
    return length(xs)
}
method count(s:string):int {
    return length(s)
}
method hold(b:Bag) {
}
let total:int = 0
for (i:int from 0 until 2000) {
    total = total + use([i, i, i]) + count("甲" + "乙")
    hold(new Bag(n: i))
}
console.print(total)
`
	// 一圈 3 + 2 = 5
	out, used := runHeap(t, src)
	if strings.TrimSpace(out) != "10000" {
		t.Fatalf("没名字的新造一块跑两千圈数不对：%q", out)
	}
	if used > 1<<20 {
		t.Fatalf("交出去的三处都该有持有者，两千圈不该涨出最初那一块：%d 字节", used)
	}
	// 中间码那一侧：调用点上那个位置是本层唯一的一笔持有者（同一条路径可能执行三回——
	// 溢出退出清理代码、块尾、帧内清理记录，每回释放完都把那个位置抹成 0，所以数的是位置不是笔数）。
	top := findFn(progOf(t, `
method use(xs:list<int>):int {
    return length(xs)
}
let total:int = 0
total = total + use([1, 2])
console.print(total)
`), "nef.top.t.nf")
	if got := keys(destroyedSlots(top)); len(got) != 1 || got[0][0] != '%' {
		t.Fatalf("调用点那个位置该是本层唯一的持有者，实际还的是 %v", got)
	}
}

// TestAnonymousArgKeptFreedAtReceiver 覆盖转手规则的另一面：式子当场新造的那一块被容器接走，
// 再从容器里摘出来交给一个名字 ⇒ 新造它的那一处不许当场释放（释放过早），
// 而 `got` 那个位置登记成持有者、块尾释放。
//
// 两头都要固定：输出照旧正确（当场释放就会读到已析构的块），块尾那一笔也必须在。
// 旧规则里那条"被调方把参数原样 return 出来"已经走不通（实参是只读借用），
// 而系统句柄与 `thread.start` 那两处接手在别的用例里覆盖。
func TestAnonymousArgKeptFreedAtReceiver(t *testing.T) {
	src := `
let total:int = 0
for (i:int from 0 until 500) {
    let bag:list<list<int>> = []
    bag.add([i, i])
    let got:list<int> = bag.remove_at(0)
    total = total + length(got) + got[0]
}
console.print(total)
`
	// 一圈 2 + i：500×2 + (0+1+…+499) = 1000 + 124750
	got, code := run(t, src)
	if want := "125750\n"; got != want || code != 0 {
		t.Fatalf("被调方带走的写法被多还了一笔：\n got %q 码 %d\nwant %q", got, code, want)
	}
	if n := destroysIn(findFn(progOf(t, src), "nef.top.t.nf")); n == 0 {
		t.Fatalf("转手回来那个位置该在块尾还掉，实际一笔没有")
	}
}

// keys 把 map 的键摊平成切片，让报错更短。
func keys(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

// destroysIn 数这一个函数里有几笔 nef.destroy。
func destroysIn(fn *ir.Func) int {
	n := 0
	for _, in := range fn.Body {
		if c, ok := in.(*ir.Call); ok && c.Fn == "nef.destroy" {
			n++
		}
	}
	return n
}

// TestKeptArgNotFreedByCaller 反向验证：值交出去之后源位置那一笔都不许多还——
// 写进容器的那个位置、写进 class 的字段、交进另一条线程的入口、装进盒子，四处都是接手的位置，
// 那块内存从此另有出处（或者无人认领，那是泄漏不是错误）。
// 每一段都写明了哪些位置**该**释放：它们自己也是持有者，一释放其位置里那一块随之析构，
// 所以交进去的那一号绝不能再释放第二次。
//
// 旧规则里"实参交进用户函数、被调方把它留住"那几条已经不成立：实参是只读借用，
// 交不出去；剩下会接手的两处调用是系统句柄的参数与 `thread.start` 的第二个入参，这里取后者。
func TestKeptArgNotFreedByCaller(t *testing.T) {
	cases := []struct {
		name string
		src  string
		// denied 是这一段的源位置（不许出现在尽头那份记录上）
		denied string
		// extra 记的是这一段里**该**释放的那些编号，写出来以便静态槽编号漂移时能被发现
		extra []string
		want  string
	}{
		{"写进容器那一个位置", `
let acc:list<int> = [9]
let outer:list<list<int>> = []
outer.add(acc)
console.print(length(outer[0]))
`, "@0", []string{"@1"}, "1\n"},
		{"写进 class 字段那一个位置", `
class Box {
    held:list<int>
}
let box:Box = new Box(held: [])
let acc:list<int> = [3, 4, 5]
box.held = acc
console.print(length(box.held))
`, "@1", []string{"@0"}, "3\n"},
		{"交进另一条线程的入口", `
class Row {
    kids:list<int>
}
method work(row:Row):int {
    return length(row.kids)
}
let r:Row = new Row(kids: [1, 2])
let t:Thread<int> = thread.start(work, r)
console.print(t.wait())
`, "@0", nil, "2\n"},
		{"装进盒子", `
class Bag {
    n:int
}
let acc:Bag = new Bag(n: 1)
let o:object = acc as object
console.print((o as Bag).n)
`, "@0", nil, "1\n"},
	}
	for _, one := range cases {
		got, code := run(t, one.src)
		if strings.TrimSpace(got) != strings.TrimSpace(one.want) || code != 0 {
			t.Errorf("%s：跑出来 %q 码 %d，要 %q", one.name, got, code, one.want)
		}
		slots := destroyedSlots(findFn(progOf(t, one.src), releaseName))
		if slots[one.denied] {
			t.Errorf("%s：那一块已经交出去了，源位置 %s 一笔都不许还，实际那份记录是 %v", one.name, one.denied, keys(slots))
		}
		for _, s := range one.extra {
			if !slots[s] {
				t.Errorf("%s：位置 %s 本该在这一本记录里，实际是 %v", one.name, s, keys(slots))
			}
		}
	}
}

// TestConsumedMixedStress 是"跑几千圈不崩溃"的压力用例：三类位置混在一圈里——
// 交给只读借用的函数（本帧释放）、写进字段那一个位置（源名字交出之后作废）、
// 写进容器的一个位置再摘出来交给一个名字（由接住它的那个位置释放）、
// 就地修改它（修改不算带走，仍由本帧释放）。
// 数值正确、空闲链未被破坏，这条测试才算通过。
func TestConsumedMixedStress(t *testing.T) {
	src := `
class Box {
    held:list<int>
}
method use(xs:list<int>):int {
    return length(xs)
}
method grow(xs:list<int>) {
    xs.add(9)
}
method boom(xs:list<int>) {
    throw (141, "交进去的时候抛")
}
let total:int = 0
for (i:int from 0 until 3000) {
    let a:list<int> = [i]
    let b:list<int> = [i, i]
    let c:list<int> = [i, i, i]
    let e:list<int> = [i, i, i, i]
    let f:list<int> = [i, i, i, i, i]
    total = total + use(a)
    total = total + length(f)
    grow(f)
    let box:Box = new Box(held: [])
    box.held = b
    let bag:list<list<int>> = []
    bag.add(c)
    let got:list<int> = bag.remove_at(0)
    total = total + length(got) + length(box.held)
    try {
        boom(e)
    } catch (code, msg, at) {
        total = total + code
    }
}
console.print(total)
`
	// 一圈的账：use(a)=1、length(f)=5、length(got)=3、length(box.held)=2、code=141 ⇒ 一圈 152
	if got, code := run(t, src); got != "456000\n" || code != 0 {
		t.Fatalf("混着跑三千圈不对：\n got %q 码 %d\nwant 456000\n（一圈 152＝1+5+3+2+141）", got, code)
	}
}
