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

// heapLine takes the "heap <cumulative bytes requested> <bytes currently on the chain>
// <live blocks> <live payload>" line from the end of the output, and removes that line from the
// output. It takes the first number (cumulative) - the per-round growth table answers "how many
// more bytes per extra round"; the second number is used for the "is it worth it" trade-off
// judgment. The two Gate-1 columns are read by heapGates below; the `(?: \d+)*` tail keeps this
// helper compatible with any future extra columns.
func heapLine(t *testing.T, out string) (string, int64) {
	t.Helper()
	re := regexp.MustCompile(`(?m)^heap (\d+)(?: \d+)*\r?\n$`)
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

// heapColumns reads one heap line with all eight columns: the two legacy numbers,
// Gate-1's live-block/live-payload pair, then the two independent lenses
// (scratchBlocks/scratchBytes and oversizeBlocks/oversizeBytes). It removes the line
// like heapLine does. The trailing four groups are optional so that a build with the
// old four-column report still parses here.
func heapColumns(t *testing.T, out string) (string, [8]int64) {
	t.Helper()
	re := regexp.MustCompile(`(?m)^heap (\d+) (\d+) (\d+) (\d+)(?: (\d+) (\d+) (\d+) (\d+))?\r?\n$`)
	m := re.FindStringSubmatchIndex(out)
	if m == nil {
		t.Fatalf("did not see a heap line with at least four columns: %q", out)
	}
	var nums [8]int64
	for i := range nums {
		if m[2+2*i] < 0 {
			break
		}
		n, err := strconv.ParseInt(out[m[2+2*i]:m[3+2*i]], 10, 64)
		if err != nil {
			t.Fatalf("heap usage line cannot be read as numbers: %q", out[m[0]:])
		}
		nums[i] = n
	}
	body := strings.TrimSuffix(strings.Replace(out, out[m[0]:m[1]], "", 1), "\n")
	return body, nums
}

// heapGates keeps the original four-column view for older call sites: they only
// care about the ownership gate, while heapColumns is used by tests that pin the
// appended scratch/oversize columns.
func heapGates(t *testing.T, out string) (string, int64, int64, int64, int64) {
	t.Helper()
	body, nums := heapColumns(t, out)
	return body, nums[0], nums[1], nums[2], nums[3]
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
	// 20,000 rounds, adding i to total each round: 0+1+...+19,999
	if strings.TrimSpace(out) != "199990000" {
		t.Fatalf("数不对：%q", out)
	}
	if used > 1<<20 {
		t.Fatalf("每圈造完就还，堆用量不该超过最初那一块：%d 字节", used)
	}
}

// TestGate1LiveCountersReturnToZero is the exact zero-leak gate: the two legacy columns only
// describe the arena and the free chain, while the Gate-1 columns count blocks still held by
// the program. Each round owns two containers and both are returned at the block tail; after
// top-level teardown and @heap_report, neither counter may be left behind.
func TestGate1LiveCountersReturnToZero(t *testing.T) {
	t.Setenv("NEF_HEAP", "1")
	out, code := run(t, `
let total:int = 0
for (i:int from 0 until 3) {
    let acc:list<int> = [i]
    let d:dict<string, int> = {"a": i}
    total = total + acc[0] + d["a"]
}
console.print(total)
`)
	if code != 0 {
		t.Fatalf("exit code %d, want 0:\n%s", code, out)
	}
	body, _, _, blocks, payload := heapGates(t, out)
	if strings.TrimSpace(body) != "6" {
		t.Fatalf("数不对：%q", body)
	}
	if blocks != 0 || payload != 0 {
		t.Fatalf("all blocks were returned, but Gate-1 still reports %d live blocks / %d live payload bytes:\n%s", blocks, payload, out)
	}
}

// TestHeapScratchColumnsCoverBorrowGrowth pushes the borrow table past its initial
// 64 slots with 81 nested frames (each borrows its list parameter), which goes through
// @buf_ensure. Scratch buffers are VirtualAlloc blocks and must never enter the four
// heap columns; they get their own pair at the end of the line instead.
func TestHeapScratchColumnsCoverBorrowGrowth(t *testing.T) {
	t.Setenv("NEF_HEAP", "1")
	out, code := run(t, `
method deep(n:int, xs:list<int>):int {
    if (n == 0) {
        return length(xs)
    }
    return deep(n - 1, xs) + 1
}
console.print(deep(80, [1]))
`)
	if code != 0 {
		t.Fatalf("exit code %d, want 0:\n%s", code, out)
	}
	body, nums := heapColumns(t, out)
	if strings.TrimSpace(body) != "81" {
		t.Fatalf("递归层数不对：%q", body)
	}
	if nums[4] < 1 || nums[5] < 8 {
		t.Fatalf("借用表经过了 @buf_ensure，但 scratch 列仍是 %d blocks / %d bytes:\n%s", nums[4], nums[5], out)
	}
	// Scratch is not heap: the zero-leak gate must stay at zero even with a live
	// scratch block at exit.
	if nums[2] != 0 || nums[3] != 0 {
		t.Fatalf("scratch 块混进了 live 列：%d / %d", nums[2], nums[3])
	}
}

// TestHeapOversizeColumnsReturnToZero allocates two blocks beyond the largest
// freeHeads bin (512 KiB) and lets them go out of scope. The oversize lens must
// cancel on release while the live pair keeps the "not returned" definition, so
// the appended oversize columns are 0/0 at exit and the block is visible there.
func TestHeapOversizeColumnsReturnToZero(t *testing.T) {
	t.Setenv("NEF_HEAP", "1")
	out, code := run(t, `
let total:int = 0
for (i:int from 0 until 2) {
    let b:Bytes = bytes.allocate(600000)
    total = total + length(b)
}
console.print(total)
`)
	if code != 0 {
		t.Fatalf("exit code %d, want 0:\n%s", code, out)
	}
	body, nums := heapColumns(t, out)
	if strings.TrimSpace(body) != "1200000" {
		t.Fatalf("数不对：%q", body)
	}
	if nums[6] != 0 || nums[7] != 0 {
		t.Fatalf("超大块已释放，oversize 列却还留着 %d blocks / %d bytes:\n%s", nums[6], nums[7], out)
	}
	// The block is parked on bigFree rather than dropped, so it is no longer live either.
	if nums[2] != 0 || nums[3] != 0 {
		t.Fatalf("超大块已挂到 bigFree，live 列应归零：%d / %d", nums[2], nums[3])
	}
}

// TestHeapKeptGrows keeps every object with the same workload: the three keep outer lists are
// top-level names in static slots, whose scope lasts until the whole program finishes, so they stay
// held for all 200,000 rounds; usage keeps growing, several new blocks are allocated, and everything is
// released only at exit (the heap log records the peak, which does not drop after a release). Read together, the two cases contrast releasing each round with holding all the way - neither alone proves the point.
func TestHeapKeptGrows(t *testing.T) {
	decls := `let keepA:list<list<int>> = []
let keepD:list<dict<string, int>> = []
let keepR:list<Row> = []`
	keeps := "    keepA.add(take acc)\n    keepD.add(take d)\n    keepR.add(take r)"
	out, used := runHeap(t, heapSrc(decls, keeps))
	if strings.TrimSpace(out) != "199990000" {
		t.Fatalf("数不对：%q", out)
	}
	if used < 4<<20 {
		t.Fatalf("一路留着不该只有 %d 字节——这一条是给上一条做对照的", used)
	}
}

// TestHeapQuietWithoutFlag checks that this self-check does not change normal output: with no variable set, nothing extra is printed.
// Every example output on the site is checked against a real run, so one extra line would break all of them.
func TestHeapQuietWithoutFlag(t *testing.T) {
	t.Setenv("NEF_HEAP", "")
	os.Unsetenv("NEF_HEAP")
	out, code := run(t, "console.print(1)\n")
	if code != 0 || out != "1\n" {
		t.Fatalf("没设 NEF_HEAP 还多印了东西：%q 码 %d", out, code)
	}
}

// Measured by kind: each kind runs with two round counts to compute "extra bytes per extra round".
//
// The increment rather than the absolute value is measured because where `heapFrom` lands and how
// large the first block is depend on the machine, so absolute numbers drift; "bytes leaked per round"
// depends only on the program: zero when released, a whole block when not. The threshold pair (released < 40 bytes /
// with its header is at least 40 bytes, and a two-character text is 32, so the two bands cannot be confused.
func heapAt(t *testing.T, src string) int64 {
	t.Helper()
	_, used := runHeap(t, src)
	return used
}

// heapSlope returns the extra bytes per extra round. Rounds are 200 and 5,000: both are far from
// single-round byte counts, so one- or two-block noise cannot change the sign of the increment.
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
		// The following kinds are **deliberately not released** by design: the registration condition is not
		// satisfied, so a small leak is preferable. Every entry corresponds to a rule, and any implementation
		// (only reading its length) leaves nobody in the callee holding it, and the caller is registered as holder.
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
		// The same workload differs in one place: that name hands the value into a field slot. The release
		// rule is "from now on the block is held by that slot, and the source name is invalid after handing
		// can no longer be written: an actual argument is a read-only borrow.
		{"写进 class 字段那一个位置", true, `
class Holder {
    data:list<int>
}
let total:int = 0
for (i:int from 0 until @N@) {
    let acc:list<int> = [i]
    let h:Holder = new Holder(data: [])
    h.data = take acc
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
		// Overwriting a container slot destroys the replaced old value and any key not taken in, on the spot.
		// Three cases each cover one form: a dict class value, text in a list, and a key handed in by add
		// when it hits an existing key. Each round only overwrites and never reads the slot again - reading does
		// not take the value, and who owns the read value has a separate case below; mixing it in would hide
		// the overwrite step. That key is created and put in the slot on the spot and nobody else holds it,
		// so no shared mark is written; the shape with a name first is measured below as "shared text key".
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
		// When a hash table grows, text keys and text values in slots must move with it: this case only adds
		// once, without overwrite or read-back, to verify that the container is the sole holder of the block in the slot.
		{"装进去的文本键与文本值（再散列时一起走）", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let d:dict<string, string> = {}
    d.set("甲".slice(0, 1), "旧旧".slice(0, 2))
    total = total + length(d)
}
console.print(total)
`},
		// A text that is first given a name and then placed in a container slot is retained once.
		// The name and the slot each own a reference; when both are released at the block tail
		// the count reaches zero and the block is returned, so the heap stops growing.
		{"共用过的文本键（名字与位置各拿一份，最后都还）", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let d:dict<string, int> = {}
    let k:string = "甲".slice(0, 1)
    let v:int = i
    d.set(take k, take v)
    total = total + length(d)
}
console.print(total)
`},
		// These two shapes previously had only written descriptions and no rerunnable source; the source is
		// pinned here so a future recheck can just run this case instead of rebuilding it.
		// A list grows to 20 slots per round (`@list_add` doubles and releases the old blocks) ⇒ it should be released.
		{"list 每轮长到 20 个位置再整条释放", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<int> = []
    for (j:int from 0 until 20) {
        let v:int = j
        xs.add(take v)
    }
    total = total + length(xs)
}
console.print(total)
`},
		// Three computed texts stored in a **top-level** dict ⇒ keys are still held, so heap usage growing with
		// rounds is expected. This line checks the reverse: do not treat "still held" as a leak and release it
		// anyway (slots do destroy values, but this dict is scattered only at exit, so each round's keys stay in its hands).
		{"算出来的三段文本存进顶层 dict（键还活着，该涨）", false, `
let d:dict<string, int> = {}
for (i:int from 0 until @N@) {
    let seed:string = number.to_string(i) + "abcdefghi"
    let v1:int = i
    let v2:int = i
    let v3:int = i
    d.set(seed.slice(0, 3), take v1)
    d.set(seed.slice(3, 6), take v2)
    d.set(seed.slice(6, 9), take v3)
}
console.print(length(d))
`},
		// A leak that **existed long ago**; tracing it to the root showed it is **not "the block in the slot was
		// not destroyed", but that the free list hands out a whole block without splitting it**.
		// A text key's block is 32 bytes (8 header + 8 byte count + 8 code-point count + UTF-8), and `Row2`'s
		// is 24 (8 header + two ints), both in the 32-byte upper band. Destroying the table frees the key first
		// and then the value, so the free-list head is the smaller block; the next round needs 32 bytes, the
		// head is only 24 ⇒ under the existing free-list rule it is put back whole and the request goes to bump ⇒
		// **one extra 32-byte block per round**. Eight controls pin this: same size (a three-int class = 32) 0 /
		// key changed to eight bytes (still 32) 32 / key to four code points (40, another band) 0 / value to a
		// one-int class (16, another band) 0 / value to int 0 / `hashset<string>` with one block 0 / `list<Row2>`
		// with one block 0. Nothing leaks; only heap usage rises by one band per round. **Splitting large
		// blocks in two does not fix this spot**: the remainder is only 24−16=8 bytes, too small for a new
		// block header plus the 8-byte linkage (`freeSplitMin`), so it is handed out whole (the "cannot split"
		// after the change: 32 bytes per round with power bands, 0 with exact bands.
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
		// Same family as the previous case (two sizes 8 bytes apart in one band ⇒ cannot split): the replaced
		// old value really is destroyed (the "overwrite a dict slot with a class value" row measures 0), but
		// here each slot asks once more for an alternating size, so it is 2 × 32 rather than 1 × 32.
		// Control: same two slots but `kids` has eight elements (that block is in another band) ⇒ 32 per round, not 64.
		// The exact low-range bands fix this too: this row went from 64 to 0 with the change.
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
		// A historical issue: reads like `xs[0]` or `d[k]` used to leave the handle in an **unnamed temporary
		// slot** - `claim` only covers named ones and `takeArg` only covers values handed to user functions, so
		// neither applied and 32 bytes were lost per round. That slot was first brought under the release rule
		// over its value, the value stays in the slot, and standard-library readers need not release it - still 0.
		{"按下标读出来交给标准库的那一步", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<string> = ["甲乙".slice(0, 2)]
    total = total + length(xs[0])
}
console.print(total)
`},
		// Fields follow the same rules as container slots: overwriting a field destroys the replaced value.
		// The old rule "reading a field is not handing over, so the field side must not destroy" is obsolete.
		// Under the current rule a field read counts as handing over only where a new holder appears, while
		// overwriting a field creates none - nobody but that slot holds the replaced value, so destroying it is safe.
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
		// Exit-cleanup code on early-return paths. One case for each of the three early exits: return, throw, break.
		// Without cleanup each would leak a whole block; the return side originally measured 40 bytes per round.
		{"函数以 return 收场（帧里登记过的靠退出清理代码还）", true, `
method make(n:int):int {
    let xs:list<int> = [n]
    let v:int = n
    xs.add(take v)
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
		// The catch block's fourth name (the call-chain text) is allocated once per round: it is a fresh heap
		// block registered in the catch scope and returned at its end, so the expected increment is 0 bytes.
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
		// A throw across frames: neither the intermediate frame nor the try body inside the catch block ran the
		// (one list in the intermediate frame and one in the try body); now it is 0.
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
		// A freshly created block handed straight in as an argument: the call site registers the holder for that slot.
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
		// The same workload hands the block into a container slot: that slot holds it after the write, and it is
		// be written now (the argument is a read-only borrow).
		{"当场新造的一块交给容器那个位置", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let bag:list<list<int>> = []
    bag.add([i, i])
    total = total + length(bag[0])
}
console.print(total)
`},
		// When a callee **creates a new value itself and returns it**, the caller did not dare release it (the
		// callee might have written the same block elsewhere), so those 88 bytes were unowned each round. The
		// slots handed over in the two rows above are held by a single place, so they measure 0. This row covers
		// can be narrowed; once that proof rule is implemented this family measures 0 again.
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
		// Under the old rule this was 104 bytes per round: `return h.peer` only copied the field handle to the
		// caller, while `h` still held the same block, so the whole frame could not be released and the extra 16
		// bytes were the Holder itself. With arguments always read-only borrows, `h` is a borrowed parameter and
		// `return h.peer` - handing the field value to the caller - is refused at check time; a field without a
		// take-out form cannot be handed over either (the mutable-data change kept mutable field reads as handing
		// over only inside methods of the type owning the field). This row uses a dict slot with `take`: the taken
		// "a callee-created value returned to a caller that did not dare release it", already proven by the two rows above ⇒ 0.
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
		// ---- First measure the per-round bytes of these three families; no implementation change ----
		// A value read out of a container enters an expression: in `xs[0] + "tail"` the left operand is a
		// once implemented this measures 0.
		{"读出来的文本进加法", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<string> = ["甲乙".slice(0, 2)]
    total = total + length(xs[0] + "丙丁")
}
console.print(total)
`},
		// The read-away handle goes into a box: `class` boxing hands over the same handle and the box is the new
		// holder. This measured 248 bytes per round - the bulk was not an ownership rule but the printer leaking
		// a whole assembled text on each compound print (each `@str_cat` dropped the previous segment). Releasing
		// on every concatenation (catFree in print.go) brings this row back to 0.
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
		// contributed by boxing.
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
		// The same workload with no read-away at all, printing the whole container.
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
		// the container slot stays intact, so 0 bytes per round.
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
		// slot; once implemented this returns to 0.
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
		// Text in a `class` field now carries one reference owned by the object. Its
		// constructor moves the fresh block into the field (no extra retain), and
		// nef.destroy drops that reference when the object leaves the scope, so the
		// block is reclaimed instead of living to the end of the program.
		{"class 里的文本字段（析构时归还）", true, `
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
		// Found while measuring the handing-over family: handing a struct to a function requires a full copy
		// at the call site (passing a value type gives it a copy), created at that moment for that slot and
		// held by nobody else ⇒ the caller registers as holder. Before the fix: 320,184 bytes over 20,000 rounds
		// (16 per round); `release/v0.2.0/nf.exe` measured 320,200 for the same workload, so this family existed already.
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
		// Intermediate values in an expression land in unnamed staging slots; the previous rule only saw the
		// outermost value. Below, every row measured 88 or 16 bytes per round before the fix (a list with its
		// header and slots, or a class object), and nine forms each cover a landing spot: an uncaught statement,
		// method receiver read, and a subscript access to a dict slot.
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
		// The four rows for `bytes`: one contiguous block of bytes, one byte per slot.
		// piece produced by a slice.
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

// TestHeapSlopeHandles covers a new resource kind: a handle is not a heap block, and the name calls
// `closesocket` once at end of scope, so extra bytes per round should be 0; a leak shows up as a failed
// connection, not as a byte count.
// This is a separate case rather than a row in the table above: those sources only need one @N@ filled
// filled into the second placeholder, @P@.
func TestHeapSlopeHandles(t *testing.T) {
	echo, stopEcho := echoServe(t)
	defer stopEcho()
	bind := freePort(t) // the port used by the listen case: obtained on the spot and returned to the system as soon as the test releases it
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

// TestStringInContainerAndFieldIsReclaimed pins the whole reference-count chain:
// one text is held simultaneously by a name, a list slot and a class field. Each
// additional holder increments the atomic count; when the block's scope ends all
// three releases run and the block returns to the free chain. The slope comes from
// heapLine via heapAt, so a leak shows up as many bytes per extra round.
func TestStringInContainerAndFieldIsReclaimed(t *testing.T) {
	const tmpl = `
class Holder {
    body:string
}
let total:int = 0
for (i:int from 0 until @N@) {
    let seed:string = "abcdefgh" + number.to_string(i)
    let xs:list<string> = [seed]
    let h:Holder = new Holder(body: seed)
    total = total + length(xs[0]) + length(h.body)
}
console.print(total)
`
	if per := heapSlope(t, tmpl); per >= 2 {
		t.Errorf("容器槽与对象字段共用的文本在最后一个持有者退出后该归还，实测每圈漏 %.1f 字节", per)
	}
}
