// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Heap usage self-check (runtime routine @heap_report, only outputs when the NEF_HEAP
// environment variable is set).
//
// This group of tests covers the core judgment of the release strategy: "less is a safe leak;
// when two holders point to the same block, releasing the other's copy is an error". This
// judgment can only be reasoned about, not directly measured; and "how much was actually released"
// must be compared after every change. So two identical workloads are each run once: one releases
// at the block tail each round, one keeps every round's objects. The former should stay near the
// first block, the latter will expand into multiple new blocks.

// heapLine takes the "heap <cumulative bytes requested> <bytes currently on the chain>" line from
// the end of the output, and removes that line from the output.
// It takes the first number (cumulative) - the per-round growth table answers "how many more bytes
// per extra round"; the second number is used for the "is it worth it" trade-off judgment.
func heapLine(t *testing.T, out string) (string, int64) {
	t.Helper()
	re := regexp.MustCompile(`(?m)^heap (\d+)(?: \d+)?\r?\n$`)
	m := re.FindStringSubmatchIndex(out)
	if m == nil {
		t.Fatalf("did not see the heap usage line: %q", out)
	}
	n, err := strconv.ParseInt(out[m[2]:m[3]], 10, 64)
	if err != nil {
		t.Fatalf("heap usage line cannot be read as a number: %q", out[m[0]:])
	}
	return strings.TrimSuffix(strings.Replace(out, out[m[0]:m[1]], "", 1), "\n"), n
}

// runHeap sets NEF_HEAP and runs a source snippet, returning the program's own output and the
// total bytes cumulatively requested from the heap.
func runHeap(t *testing.T, src string) (string, int64) {
	t.Helper()
	t.Setenv("NEF_HEAP", "1")
	out, code := run(t, src)
	if code != 0 {
		t.Fatalf("exit code %d, want 0:\n%s", code, out)
	}
	body, used := heapLine(t, out)
	return body, used
}

// The two workloads differ only in "whether the created objects are kept": the algorithm, round
// count, and allocation count per step are exactly the same.
const heapWork = `
class Row {
    n:int
    kids:list<int>
}

let total:int = 0
@DECLS@
for (i:int from 0 until 20000) {
    let acc:list<int> = [i]
    let d:dict<string, int> = {"甲": i}
    let r:Row = new Row(n: i, kids: [i, i])
    acc.add(d["甲"] + r.kids[0])
    total = total + acc[0]
@KEEPS@
}
console.print(total)
`

// heapSrc fills two code segments into the template above: the keep version fills both
// placeholders, the release version leaves both empty.
func heapSrc(decls, keeps string) string {
	s := strings.ReplaceAll(heapWork, "@DECLS@", decls)
	return strings.ReplaceAll(s, "@KEEPS@", keeps)
}

// TestHeapFreedIsReused verifies "after a block is returned to the free chain, the next round can
// re-allocate it":
// each round creates a list, a dict, a class (along with its kids segment), released at the block
// tail in reverse declaration order.
// 200,000 allocations with no release would expand into several MB; normal release should stay
// within the first block.
func TestHeapFreedIsReused(t *testing.T) {
	out, used := runHeap(t, heapSrc("", ""))
	// 圈数 20000，每轮 total 加的是 i：0+1+…+19999
	if strings.TrimSpace(out) != "199990000" {
		t.Fatalf("数不对：%q", out)
	}
	if used > 1<<20 {
		t.Fatalf("每圈造完就还，堆用量不该超过最初那一块：%d 字节", used)
	}
}

// TestHeapKeptGrows 用同一段负载把对象全部保留：三个 keep 外层 list 是顶层名字，落在静态槽上，
// 作用域到整个程序跑完才结束——二十万圈里它们一直被持有，所以内存占用持续增长、
// 扩出多块新内存，到程序结束才一次释放（堆用量记录的是峰值，释放不会让它回落）。
// 两条一起看才是"每轮释放"与"一路持有"的对照，单看任何一条都不足以说明问题。
func TestHeapKeptGrows(t *testing.T) {
	decls := `let keepA:list<list<int>> = []
let keepD:list<dict<string, int>> = []
let keepR:list<Row> = []`
	keeps := "    keepA.add(acc)\n    keepD.add(d)\n    keepR.add(r)"
	out, used := runHeap(t, heapSrc(decls, keeps))
	if strings.TrimSpace(out) != "199990000" {
		t.Fatalf("数不对：%q", out)
	}
	if used < 4<<20 {
		t.Fatalf("一路留着不该只有 %d 字节——这一条是给上一条做对照的", used)
	}
}

// TestHeapQuietWithoutFlag 验证这条自检不改动正常输出：未设置环境变量时不额外打印任何内容。
// 网站上每段示例的输出都按实际运行核对，多出一行就会全部对不上。
func TestHeapQuietWithoutFlag(t *testing.T) {
	t.Setenv("NEF_HEAP", "")
	os.Unsetenv("NEF_HEAP")
	out, code := run(t, "console.print(1)\n")
	if code != 0 || out != "1\n" {
		t.Fatalf("没设 NEF_HEAP 还多印了东西：%q 码 %d", out, code)
	}
}

// 按种类度量：每一类各跑两种圈数，算出"每多一圈多要几个字节"。
//
// 度量每轮增量而不是绝对值的原因：`heapFrom` 落在哪儿、第一块多大都由本机决定，绝对值换台
// 机器就会漂移；而"每轮漏几个字节"只与程序本身有关——正常释放是 0，未释放是一整块的大小。
// 两个阈值（释放 < 40 字节／未释放 > 28 字节）之间留出的是同类差额的最小长度：一个空容器
// 连头带对象最小也有 40 字节，一段两个汉字的新文本 32 字节，所以两档之间不会混淆。
func heapAt(t *testing.T, src string) int64 {
	t.Helper()
	_, used := runHeap(t, src)
	return used
}

// heapSlope 返回每多一圈多要的字节数。圈数取 200 与 5000：两端都远离单圈的字节量级，
// 一两个块大小的噪声不会改变增量的正负。
func heapSlope(t *testing.T, tmpl string) float64 {
	t.Helper()
	const few, many = 200, 5000
	a := heapAt(t, strings.ReplaceAll(tmpl, "@N@", strconv.Itoa(few)))
	b := heapAt(t, strings.ReplaceAll(tmpl, "@N@", strconv.Itoa(many)))
	return float64(b-a) / float64(many-few)
}

func TestHeapSlopeByKind(t *testing.T) {
	cases := []struct {
		name   string
		reused bool
		tmpl   string
	}{
		{"list：块尾释放", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let acc:list<int> = [i]
    total = total + acc[0]
}
console.print(total)
`},
		{"class 连着它那条 list", true, `
class Row {
    n:int
    kids:list<int>
}
let total:int = 0
for (i:int from 0 until @N@) {
    let r:Row = new Row(n: i, kids: [i, i])
    total = total + r.kids[1]
}
console.print(total)
`},
		{"字典与集合（桶数组那一块）", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let d:dict<string, int> = {"甲": i}
    let s:hashset<int> = {i}
    total = total + d["甲"] + length(s)
}
console.print(total)
`},
		{"continue 走的那一轮", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let acc:list<int> = [i]
    if (i >= 0) {
        total = total + acc[0]
        continue
    }
    total = total + 1
}
console.print(total)
`},
		// 下面几类是设计上**故意不释放**的：登记条件不满足，宁可留下少量泄漏。
		// 每一笔都对应一条规则，任何把它们改小的实现改动都会在这里暴露。
		// 交进一个"不带走"的参数（只读一下长度）：出了被调方无人持有，调用方登记为持有者。
		{"交给不带走的函数", true, `
method use(xs:list<int>):int {
    return length(xs)
}
let total:int = 0
for (i:int from 0 until @N@) {
    let acc:list<int> = [i]
    total = total + use(acc)
}
console.print(total)
`},
		// 同一段负载只差一处：那一个名字把值交进字段那一个位置。释放判据是"这一块从此由那个位置持有，
		// 源名字交出之后就作废"（`Facts.Taken`／`Facts.Moved` 那两份记录）。
		// 旧规则里"被调方把参数原样 return 出去"那一行已经写不出来了：实参是只读借用。
		{"写进 class 字段那一个位置", true, `
class Holder {
    data:list<int>
}
let total:int = 0
for (i:int from 0 until @N@) {
    let acc:list<int> = [i]
    let h:Holder = new Holder(data: [])
    h.data = acc
    total = total + length(h.data)
}
console.print(total)
`},
		{"拼出来的文本（文本也按同一规则释放）", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let s:string = "甲" + "乙"
    total = total + length(s)
}
console.print(total)
`},
		{"split 交回的 list 里那三段新文本（位置里的串归位置）", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let parts:list<string> = "甲,乙,丙".split(",")
    total = total + length(parts)
}
console.print(total)
`},
		// 覆盖容器的那个位置：被换下来的旧值与没被收下的键都当场析构。
		// 三条各覆盖一种：dict 的 class 值、list 里的文本、add 命中已有键时交进来的那个键。
		// 每一轮都只覆盖、不再去读那个位置——读了不拿走，读出来的那一份归谁另有单独的覆盖点
		// （下面那一条验证它），混在这里就测不出覆盖这一步了。
		// 那一个键当场造、当场放进位置，除那一个位置没人拿着它，所以不写共享的标记；
		// 先给一个名字再放进去的形状在下面"共用过的文本键"那一条里量。
		{"覆盖 dict 的那个位置（换下来的 class 值）", true, `
class Row {
    n:int
}
let total:int = 0
for (i:int from 0 until @N@) {
    let d:dict<string, Row> = {}
    d.set("甲".slice(0, 1), new Row(n: i))
    d["甲".slice(0, 1)] = new Row(n: i + 1)
    total = total + length(d)
}
console.print(total)
`},
		{"覆盖 list 的那个位置（换下来的文本）", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<string> = ["甲"]
    xs[0] = "乙乙".slice(0, 2)
    total = total + length(xs)
}
console.print(total)
`},
		{"add 命中已有键（没收下的那个键）", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let d:dict<string, int> = {"甲": 1}
    d.set("甲".slice(0, 1), 2)
    total = total + length(d)
}
console.print(total)
`},
		// 散列表扩容时，位置里的文本键与文本值都要跟着搬：这一条只添加一次、不覆盖、不读回，
		// 专门验证"容器是该位置里那块内存唯一的持有者"。
		{"装进去的文本键与文本值（再散列时一起走）", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let d:dict<string, string> = {}
    d.set("甲".slice(0, 1), "旧旧".slice(0, 2))
    total = total + length(d)
}
console.print(total)
`},
		// 先给一个名字、再放进容器那一个位置的文本：那一块从这一句起是共用的，块头带着标记，
		// 名字到尽头不还、容器到尽头也不还——每轮漏的就是那一个键的 32 字节。
		// 这一条钉的是共享那一步的代价：文本不可变，宁可留一块内存，也不多拆一次。
		{"共用过的文本键（名字与位置各拿一份，两块都不还）", false, `
let total:int = 0
for (i:int from 0 until @N@) {
    let d:dict<string, int> = {}
    let k:string = "甲".slice(0, 1)
    d.set(k, i)
    total = total + length(d) + length(k)
}
console.print(total)
`},
		// 这两个形状此前只有文字描述、没有可复跑的源码，这里把源码固定进测试：
		// 以后复测直接跑这一条，不必重新构造。
		// list 每轮增长到 20 格（`@list_add` 一路翻倍、搬完把旧的几块释放）⇒ 应当释放。
		{"list 每轮长到 20 个位置再整条释放", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<int> = []
    for (j:int from 0 until 20) {
        xs.add(j)
    }
    total = total + length(xs)
}
console.print(total)
`},
		// 计算得到的三段文本存进**顶层** dict ⇒ 键仍被持有，堆用量按圈增长是预期行为。
		// 这一行验证反方向：不要把"仍被持有"当成"泄漏"去多余释放（容器位置会析构，
		// 但这本 dict 到程序结束才散，中间每一圈的键都还在它手里）。
		{"算出来的三段文本存进顶层 dict（键还活着，该涨）", false, `
let d:dict<string, int> = {}
for (i:int from 0 until @N@) {
    let seed:string = number.to_string(i) + "abcdefghi"
    d.set(seed.slice(0, 3), i)
    d.set(seed.slice(3, 6), i)
    d.set(seed.slice(6, 9), i)
}
console.print(length(d))
`},
		// 一处**早就存在**的泄漏，根因查到底后确认：**不是"位置里那块没析构"，而是空闲链表
		// 整块交出不拆两半**。
		// 一个文本键的块是 32 字节（头 8 ＋ 字节数 8 ＋ 码点数 8 ＋ UTF-8），`Row2` 的块是 24（头 8 ＋ 两个 int），
		// 两块同在上界 32 那一档。拆表时先释放键再释放值 ⇒ 链头是那块小的；下一圈先要 32 的那一笔，
		// 链头只有 24 ⇒ 按空闲链表的既有规矩原样挂回去、这一笔改走 bump ⇒ **每轮多切一块 32**。
		// 八条对照把这条固定住：两块一样大（三个 int 的 class＝32）0／键换成八个字节（还是 32）32／
		// 键换成四个码点（40，另一档）0／值换成一个 int 的 class（16，另一档）0／值换成 int 0／
		// `hashset<string>` 只一块 0／`list<Row2>` 只一块 0。一块都没漏还，只是堆用量每轮涨一档。
		// **"大块拆两半"的方案治不到这个位置**：余量只有 24−16＝8 字节，装不下一个新的块头加
		// 8 字节的挂链处（`freeSplitMin`），无法拆分 ⇒ 照旧整块给出去（`runtime` 那条测试里"无法拆分"
		// 那一半验证的就是这个）。收掉它的做法是**低段按 8 字节精确分档**：一档一种尺寸
		// ⇒ 24 与 32 分属两档，互不占用。改分档前后这一行的实测：幂档 32 字节／圈、精确档 0
		// （把 `heapClass` 换回单段翻倍，这一行立刻回到 32——已跑给测试看过，不必再反向验证）。
		{"同一档里差 8 字节的两大一小交替要块（低段精确分档）", true, `
class Row2 {
    n:int
    m:int
}
let total:int = 0
for (i:int from 0 until @N@) {
    let d:dict<string, Row2> = {}
    d.set("甲".slice(0, 1), new Row2(n: i, m: i))
    total = total + length(d)
}
console.print(total)
`},
		// 与上一条同族（同一档里两种尺寸差 8 字节 ⇒ 无法拆分）：换下来的旧值确实被析构了
		// （"覆盖 dict 的那个位置（换下来的 class 值）"那条量着 0），这里每格再要一次"大小交替"，
		// 所以是 2 × 32 而不是 1 × 32。
		// 对照：同样两个槽位、把 `kids` 换成八个元素（那块进入另一档）⇒ 每轮 32，不是 64。
		// 同样由低段精确分档收掉：改分档前后这一行 64 → 0。
		{"覆盖 dict 的那个位置（换下来的 class 连着 list，同属低段精确分档那一族）", true, `
class Row {
    n:int
    kids:list<int>
}
let total:int = 0
for (i:int from 0 until @N@) {
    let d:dict<string, Row> = {}
    d.set("甲".slice(0, 1), new Row(n: i, kids: [i, i]))
    d["甲".slice(0, 1)] = new Row(n: i + 1, kids: [i])
    total = total + length(d)
}
console.print(total)
`},
		// 一处历史遗留：`xs[0]`、`d[k]` 这种读法交出的句柄原先落在**没名字的临时槽**上——
		// `claim` 只管有名字的、`takeArg` 只管交给用户函数的，两头都不沾，量着 32 字节／圈。
		// 这个位置先收进释放规则（交给只读借用的那一步当场释放），现在整条改掉：
		// 读一个位置不再交出值，那个位置上还留着，标准库读完谁都不必释放它，量出来还是 0。
		{"按下标读出来交给标准库的那一步", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<string> = ["甲乙".slice(0, 2)]
    total = total + length(xs[0])
}
console.print(total)
`},
		// 字段这一侧与容器那个位置适用同一套规则：覆盖字段就把换下来的那一个析构。
		// 早前"读字段不算交出，所以字段那头不许析构"是旧规则；现行规则下
		// 读字段只在"多出一个新持有者"的那几处算交出，而覆盖字段不产生新持有者——
		// 被换下来的那一个除这个位置外无人持有，析构它是安全的。
		{"覆盖 class 的字段（旧的那一块当场拆掉）", true, `
class Row {
    n:int
}
class Box {
    inner:Row
}
let total:int = 0
for (i:int from 0 until @N@) {
    let b:Box = new Box(inner: new Row(n: i))
    b.inner = new Row(n: i + 1)
    total = total + b.inner.n
}
console.print(total)
`},
		// 早退路径上的退出清理代码。三条早退路各一条用例：return、throw、break。
		// 没有清理代码时这三条每条都会整块泄漏——最初量得 return 一侧为每轮 40 字节。
		{"函数以 return 收场（帧里登记过的靠退出清理代码还）", true, `
method make(n:int):int {
    let xs:list<int> = [n]
    xs.add(n)
    return length(xs)
}
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + make(i)
}
console.print(total)
`},
		{"每轮抛一次、由外面接住", true, `
method risky(n:int) {
    let xs:list<int> = [n]
    throw (120, "每圈都抛")
}
let total:int = 0
for (i:int from 0 until @N@) {
    try {
        risky(i)
    } catch (code, msg, at) {
        total = total + 1
    }
}
console.print(total)
`},
		// 接住块的第四个名字（调用链那一份文本）每轮排一份：那是一块新要到的堆，
		// 登记在接住那一段的作用域上，走到尽头当场还掉，所以每轮该是 0 字节。
		{"每轮抛一次、接住时取走链的那一份文本", true, `
method risky(n:int) {
    throw (120, "每圈都抛")
}
let total:int = 0
for (i:int from 0 until @N@) {
    try {
        risky(i)
    } catch (code, msg, at, trace) {
        total = total + length(trace)
    }
}
console.print(total)
`},
		{"内层每轮 break 出去", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    for (j:int from 0 until 2) {
        let inner:list<int> = [j]
        break
    }
    total = total + i
}
console.print(total)
`},
		// 跨帧抛出：中间那一帧与接住块自己 try 体里那一笔都没走过本帧的退出清理代码。
		// 补上帧内清理记录之前这一条实测每轮 176 字节（中间那一帧与 try 体里各一个 list），补完是 0。
		{"跨两帧抛（中间那一帧＋接住块那一层）", true, `
method deep(n:int) {
    throw (130, "跨帧抛")
}
method middle(n:int):int {
    let mid:list<int> = [n]
    deep(n)
    return length(mid)
}
let total:int = 0
for (i:int from 0 until @N@) {
    try {
        let held:list<int> = [i]
        total = total + middle(i) + length(held)
    } catch (code, msg, at) {
        total = total + code
    }
}
console.print(total)
`},
		// 没有名字的新造块直接当实参：调用点上这个位置登记持有者。
		{"直接交一只新造的list（不带走）", true, `
method use(xs:list<int>):int {
    return length(xs)
}
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + use([i, i])
}
console.print(total)
`},
		{"直接交一段新拼的文本（不带走）", true, `
method count(s:string):int {
    return length(s)
}
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + count("甲" + "乙")
}
console.print(total)
`},
		// 同一段负载把那一块交给容器那一个位置：写进去之后由那个位置持有，圈尾随容器一起散。
		// 旧规则里"被调方把参数原样 return 出来"那一行写不出来了（实参是只读借用）。
		{"当场新造的一块交给容器那个位置", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let bag:list<list<int>> = []
    bag.add([i, i])
    total = total + length(bag[0])
}
console.print(total)
`},
		// 被调方**自己新造**一个值 `return` 给调用方时，调用方原本不敢释放（被调方也许还把
		// 同一块写在别处），所以每一圈那 88 字节无人认领。上面两行交出去的位置由那一个位置
		// 单独持有，出处只有一处，所以是 0。这一行覆盖的写法需要为每条函数证明"返回的那一块
		// 没有别的持有者"才敢收窄；该证明规则实现后这一族量回 0。
		{"被调方新造一个值 return 给调用方（证明返回块无其他持有者后调用方可释放）", true, `
method build(n:int):list<int> {
    return [n]
}
let total:int = 0
for (i:int from 0 until @N@) {
    let got:list<int> = build(i)
    total = total + length(got)
}
console.print(total)
`},
		// 旧规则下这一条是 104 字节／圈：`return h.peer` 只把字段里那个句柄复制一份给调用方，
		// `h` 那一侧还持有同一块，所以整帧不许释放，多出的是 Holder 自身那 16 字节。
		// 实参一律改成只读借用之后 `h` 是只读借用的参数，`return h.peer` 要把字段里那一份交给调用方，
		// 编译期就拒；字段没有摘出来的写法（可变数据那一段留着之后，可变字段那一读照旧交出，
		// 但只在字段所属的那个类型自己的方法里交得出去）。这一行改走字典那一个位置（字典那一个位置摘出来的写法
		// `take`）：摘出来的那一份归接住它的名字，桶里那一个位置读回来是 null。剩下的 88 来自
		// "被调方自己新造一个值 return 给调用方时调用方不敢释放"，同一族上面两行已经把它证掉 ⇒ 0。
		{"从字典那一个位置摘出来交给调用方", true, `
method hand(n:int):list<int> {
    let d:dict<string, list<int>> = {"甲": [n]}
    return d.take("甲")
}
let total:int = 0
for (i:int from 0 until @N@) {
    let got:list<int> = hand(i)
    total = total + got[0]
}
console.print(total)
`},
		// ---- 先度量这三族的每轮字节，不改实现 ----
		// 读出来的那一份进了运算式：`xs[0] + "丙丁"` 左边是借来的那一份，只读着拼出新的一段，
		// 拼出来的那一段交给外层那一步（`length(...)`）用完再释放。该规则实现后量回 0。
		{"读出来的文本进加法", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<string> = ["甲乙".slice(0, 2)]
    total = total + length(xs[0] + "丙丁")
}
console.print(total)
`},
		// 读走的那一个句柄进盒子：`class` 装箱交出的是同一份句柄，盒子就是新持有者。
		// 曾量得 248 字节／圈——大头不在归属规则，而是**打印机每打印一次复合值就泄漏一整段
		// 攒出来的文本**（一路 `@str_cat` 把前一段丢了）。改为每拼一次释放一次（print.go 的
		// catFree）之后，这一条回到 0。
		{"读出来的 class 进盒子", true, `
class Note {
    n:int
}
let total:int = 0
for (i:int from 0 until @N@) {
    let cs:list<Note> = [new Note(n: i)]
    console.print(cs[0] as object)
    total = total + length(cs)
}
console.print(total)
`},
		// 同一份负载把装箱去掉，只打印字段：用于分离 248 字节里由装箱那一步贡献的部分。
		{"对照：读出来的 class 只读字段就印", true, `
class Note {
    n:int
}
let total:int = 0
for (i:int from 0 until @N@) {
    let cs:list<Note> = [new Note(n: i)]
    console.print(cs[0].n)
    total = total + length(cs)
}
console.print(total)
`},
		// 同一份负载一次都不读走，整个容器直接打印。
		{"对照：整只 list 直接印，不读里面的位置", true, `
class Note {
    n:int
}
let total:int = 0
for (i:int from 0 until @N@) {
    let cs:list<Note> = [new Note(n: i)]
    console.print(cs)
    total = total + length(cs)
}
console.print(total)
`},
		// 读出来的那一份直接交给只读借用的参数：被调方读完就还，容器那个位置也不空，每轮 0 字节。
		{"读出来的 class 交给只读借用的参数", true, `
class Note {
    n:int
}
method onlyRead(n:Note):int {
    return n.n
}
let total:int = 0
for (i:int from 0 until @N@) {
    let cs:list<Note> = [new Note(n: i)]
    total = total + onlyRead(cs[0])
}
console.print(total)
`},
		// 从容器那一个位置摘出来、经被调方 `return` 转手回来，由接住它的那一个 `let` 位置持有；实现后回到 0。
		{"摘出来的 class 转手回来", true, `
class Note {
    n:int
}
method passOn(cs:list<Note>):Note {
    return cs.remove_at(0)
}
let total:int = 0
for (i:int from 0 until @N@) {
    let cs:list<Note> = [new Note(n: i)]
    let got:Note = passOn(cs)
    total = total + got.n
}
console.print(total)
`},
		// `class` 里那条文本：析构那一步不往串里走。规则把"读 class 的引用类型字段"
		// 改成算交出之后，字段就是那块文本唯一的持有者、这一族本可以正常析构；这条语言规则
		// 已裁定维持原样，所以这一行验证"故意不释放"仍然生效：数值一旦归零就说明规则被改动。
		{"class 里的文本字段（设计上不释放）", false, `
class Box {
    v:string
}
let total:int = 0
for (i:int from 0 until @N@) {
    let b:Box = new Box(v: "甲乙" + "丙丁")
    total = total + i
}
console.print(total)
`},
		// 度量交出一族时新查出来的一行：把 struct 交给一条函数，调用点要整份拷贝一块
		// （传参对值类型就是"给它一份副本"），那一块是这一刻为这一个位置造的，
		// 除了被调方那个位置无人持有 ⇒ 调用方登记成持有者。收掉之前两万圈 320,184 字节（每轮 16），
		// `release/v0.2.0/nf.exe` 同一段是 320,200——这一族早就存在，不是新引入的。
		{"值类型实参在调用点拷出来的那一块", true, `
struct P {
    t:string
}
method count(p:P):int {
    return length(p.t)
}
let q:P = P { t: "甲" + "乙" }
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + count(q)
}
console.print(total)
`},
		// 一个式子中间那几步读走的值，落在没名字的中转位置上，此前的规则只看得到最外面那一个值。
		// 下面每一行收掉之前都是每轮 88 或 16 字节（一个 list 连头带那一串位置、或一个 class 对象），
		// 九种写法各覆盖一处落点：这一句无人接、声明的初值、赋值两侧、return、遍历所用的那一条、
		// 计数边界、读出来作方法接收者、字典位置的下标访问。
		{"这一句没人接住、中间那一步读出来的那一条（xs[0][0]）", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<list<int>> = [[i, i], [i, i]]
    xs[0][0];
    total = total + 1
}
console.print(total)
`},
		{"声明的初值里中间那一步读出来的那一条", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<list<int>> = [[i, i], [i, i]]
    let t:int = xs[0][0];
    total = total + t
}
console.print(total)
`},
		{"等号右边中间那一步读出来的那一条", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<list<int>> = [[i, i], [i, i]]
    let k:int = 0
    k = xs[0][0];
    total = total + k
}
console.print(total)
`},
		{"等号左边先把那个位置摘出来再写", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<list<int>> = [[1, 1], [1, 1]]
    let row:list<int> = xs.remove_at(0)
    row[0] = 7;
    total = total + row[0] + length(xs)
}
console.print(total)
`},
		{"return 那一句里中间那一步读到的那一个位置", true, `
method head(xs:list<list<int>>):int {
    return xs[0][0];
}
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<list<int>> = [[i, i], [i, i]]
    total = total + head(xs)
}
console.print(total)
`},
		{"遍历用的那一条是读出来的", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<list<int>> = [[i, i], [i, i]]
    for (v:int in xs[0]) {
        total = total + v
    }
}
console.print(total)
`},
		{"计数循环的边界里中间那一步读出来的那一条", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<list<int>> = [[2, 2], [2, 2]]
    for (j:int from 0 until xs[0][0]) {
        total = total + j
    }
}
console.print(total)
`},
		{"读出来当方法接收者的那一个对象", true, `
class Node {
    v:int
    method ping() {
        console.print(v)
    }
}
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<Node> = [new Node(v: 7), new Node(v: 8)]
    xs[0].ping()
    total = total + 1
}
console.print(total)
`},
		{"字典里那个位置再点一下", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let d:dict<string, list<int>> = {"甲": [1, 2], "乙": [3, 4]}
    d["甲"][0];
    total = total + 1
}
console.print(total)
`},
		// `bytes` 那一档的四行：一块连续存放的字节，每格宽一个字节。
		// 这四行各覆盖一处"谁持有这一块"：名字作废、容器的那个位置、字段被换下、slice 造出的那一片。
		{"每一轮造一块 bytes，名字到尽头就散", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let b:Bytes = bytes.allocate(24)
    total = total + length(b)
}
console.print(total)
`},
		{"每一轮把一块 bytes 放进容器那个位置", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<Bytes> = [bytes.allocate(24)]
    total = total + length(xs)
}
console.print(total)
`},
		{"覆盖 class 字段里那一块 bytes（旧的那一块当场拆）", true, `
class Holder {
    data:Bytes
}
let total:int = 0
for (i:int from 0 until @N@) {
    let h:Holder = new Holder(data: bytes.allocate(16))
    h.data = bytes.allocate(8)
    total = total + length(h.data)
}
console.print(total)
`},
		{"每一轮从一块 bytes 里 slice 出那一片（顶层那一块留着，slice 的每一片散）", true, `
let head:Bytes = bytes.allocate(64)
let total:int = 0
for (i:int from 0 until @N@) {
    let cut:Bytes = head.slice(0, 8)
    total = total + length(cut)
}
console.print(total)
`},
	}
	for _, one := range cases {
		per := heapSlope(t, one.tmpl)
		t.Logf("%-34s 每圈 %8.1f 字节", one.name, per)
		if one.reused && per >= 2 {
			t.Errorf("%s：该还掉的每圈漏了 %.1f 字节", one.name, per)
		}
		if !one.reused && per <= 2 {
			t.Errorf("%s：这一类本来是故意不还的，每圈只漏 %.1f 字节？", one.name, per)
		}
	}
}

// TestHeapSlopeHandles 覆盖新增的一类资源：句柄不是堆上的一块内存，名字到作用域尽头调用一次
// `closesocket`，所以每轮多出来的字节应为 0；漏关的那种写法暴露的是"连不上"，不是字节数。
//
// 单独成一条而不并入上面那张表：那几条的源码只有一个 @N@ 要填，这几条还需要一个本机监听端——
// 端口由测试进程现场取得，填入的是第二个位置 @P@。
func TestHeapSlopeHandles(t *testing.T) {
	echo, stopEcho := echoServe(t)
	defer stopEcho()
	bind := freePort(t) // listen 那条用例绑定的端口：现场取得，测试进程释放后立即归还系统
	rows := []struct {
		name string
		port int
		tmpl string
	}{
		{"每一轮连一次、送一段、再收回来", echo, `
let total:int = 0
for (i:int from 0 until @N@) {
    let s:Socket = net.connect("127.0.0.1", @P@, 3000)
    let msg:Bytes = "ping".to_bytes()
    s.send(msg)
    let back:Bytes = bytes.allocate(8)
    total = total + s.recv_into(back)
}
console.print(total)
`},
		{"每一轮连一次（不设超时那一条路）", echo, `
let total:int = 0
for (i:int from 0 until @N@) {
    let s:Socket = net.connect("127.0.0.1", @P@, 0)
    total = total + 1
}
console.print(total)
`},
		{"每一轮 listen 一次", bind, `
let total:int = 0
for (i:int from 0 until @N@) {
    let l:Listener = net.listen(@P@)
    total = total + 1
}
console.print(total)
`},
	}
	for _, one := range rows {
		tmpl := strings.ReplaceAll(one.tmpl, "@P@", strconv.Itoa(one.port))
		per := heapSlope(t, tmpl)
		t.Logf("%-34s 每圈 %8.1f 字节", one.name, per)
		if per >= 2 {
			t.Errorf("%s：句柄那一档该还掉的每圈漏了 %.1f 字节", one.name, per)
		}
	}
}
