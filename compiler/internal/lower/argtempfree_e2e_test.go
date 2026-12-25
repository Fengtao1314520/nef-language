// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strconv"
	"strings"
	"testing"
)

// Who owns the block created on the spot in an argument or a receiver position. Every shape here
// is one standard-library action whose argument (or receiver) is another standard-library action: the
// inner one returns a block asked for at this moment, the outer one reads it once and keeps nothing,
// and no name holds it - so each round leaves one block behind. The release rule is the one
// noteBorrowed already states: register only inside the window of the read-only-borrow action itself,
// and that layer returns the block when the action is done. The sentence-level window does not take
// this family - the block handed to `xs.add(s.trim())` lives in a container position whose holder is
// that position, so returning it at the end of the sentence would dismantle a block the container is
// still using.
func TestHeapSlopeArgTempFree(t *testing.T) {
	cases := []struct {
		name   string
		reused bool
		tmpl   string
	}{
		{"text action's argument position creates a text on the spot", true, `
let s:string = "  甲乙丙  "
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length(s.trim())
}
console.print(total)
`},
		{"receiver position creates a byte sequence on the spot (two-step chain)", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length("甲乙".to_bytes().to_base64())
}
console.print(total)
`},
		{"join action's argument position creates a list on the spot", true, `
let parts:list<string> = ["甲", "乙", "丙"]
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length(text.join(parts, ","))
}
console.print(total)
`},
		{"byte list action's block created on the spot", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length(bytes.join(["甲".to_bytes(), "乙".to_bytes()]))
}
console.print(total)
`},
		{"parsed tree handed into the counting step", true, `
let doc:string = "[1, 2, 3]"
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length(json.parse(doc))
}
console.print(total)
`},
		{"a block created by a user-written function handed into the read-only borrow step", true, `
method build(n:int):list<int> {
    return [n, n]
}
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length(build(i))
}
console.print(total)
`},
		// The following seven entries are the seven "move a slot from the receiver" actions: only value-type
		// values move over (they owe no destruction); text is copied by the runtime, so returning the new table to
		// the heap never touches the receiver's data. Each round's usage is independent of the receiver and is pinned separately here, so a regression fails immediately.
		{"切片切出来的一小段交进只读借用", true, `
let xs:list<string> = ["甲乙", "丙丁", "戊己"]
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length(xs.slice(0, 2))
}
console.print(total)
`},
		{"转成集合那一步的新表", true, `
let xs:list<string> = ["甲乙", "丙丁"]
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length(xs.to_set())
}
console.print(total)
`},
		{"问出的键那一串", true, `
let d:dict<string, int> = {"甲": 1, "乙": 2}
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length(d.keys())
}
console.print(total)
`},
		{"问出的值那一串", true, `
let d:dict<string, string> = {"甲": "甲乙", "乙": "丙丁"}
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length(d.values())
}
console.print(total)
`},
		{"并集那一只新表", true, `
let a:hashset<string> = {"甲", "乙"}
let b:hashset<string> = {"丙"}
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length(a.union(b))
}
console.print(total)
`},
		{"交集那一只新表", true, `
let a:hashset<string> = {"甲", "乙"}
let b:hashset<string> = {"乙", "丙"}
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length(a.intersect(b))
}
console.print(total)
`},
		{"差集那一只新表", true, `
let a:hashset<string> = {"甲", "乙"}
let b:hashset<string> = {"乙", "丙"}
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length(a.difference(b))
}
console.print(total)
`},
		// The following three are controls: the blocks in question belong to something other than this
		// slot; and a concatenation is the outermost value, already covered by the end-of-statement rule. The three controls must not change when the release rule changes.
		// The concatenation is the outermost value, already covered by the end-of-statement rule.
		{"名字接住现造的那一段（对照：该由名字还）", true, `
let s:string = "  甲乙丙  "
let total:int = 0
for (i:int from 0 until @N@) {
    let t:string = s.trim()
    total = total + length(t)
}
console.print(total)
`},
		{"读容器槽位那一份交进实参（对照：本来就不交出）", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    let xs:list<string> = ["甲乙".slice(0, 2)]
    total = total + length(xs[0])
}
console.print(total)
`},
		{"拼出来的一段是最外层的值（对照：早就是 0）", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length("甲" + "乙")
}
console.print(total)
`},
		// A concatenation's **operands** are also freshly created values: the operator only reads them and keeps
		// neither, so they are registered in the operator's own window and released once the join is done. Without
		// registration one block would be left per round, its size following the string length (32 bytes per round measured for `"id" + number.to_string(i)`).
		{"拼接的右边是当场造出来的一段", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length("编号" + number.to_string(i))
}
console.print(total)
`},
		{"拼接的两边都是当场造出来的", true, `
let total:int = 0
for (i:int from 0 until @N@) {
    total = total + length(number.to_string(i) + number.to_string(i + 1))
}
console.print(total)
`},
	}
	for _, one := range cases {
		per := heapSlope(t, one.tmpl)
		t.Logf("%-30s 每圈 %8.1f 字节", one.name, per)
		if one.reused && per >= 2 {
			t.Errorf("%s：该还掉的每圈漏了 %.1f 字节", one.name, per)
		}
		if !one.reused && per <= 2 {
			t.Errorf("%s：这一类本来是故意不还的，每圈只漏 %.1f 字节？", one.name, per)
		}
	}
}

// TestArgTempFreeKeepsContainerValues pins "never return one block too many" as an outcome rather
// than a byte count: each round hands two freshly built texts into a list and every position is read
// back afterwards. If the release rule dismantled the block living in the position, the read-back
// shows an empty handle or garbage, which the byte-count rows would not reveal.
// TestArgTempFreeKeepsContainerValues pins "never return one block too many" as an outcome rather
// than a byte count: each round hands two freshly built texts into a list and every position is read
// back afterwards. If the release rule dismantled the block living in the position, the read-back
// shows an empty handle or garbage, which the byte-count rows would not reveal.
func TestArgTempFreeKeepsContainerValues(t *testing.T) {
	out, code := run(t, `
let xs:list<string> = []
for (i:int from 0 until 300) {
    let seed:string = "abcdefghij"
    xs.add(seed.slice(0, 3))
    xs.add(seed.to_bytes().to_base64())
}
let total:int = 0
for (i:int from 0 until length(xs)) {
    total = total + length(xs[i])
}
console.print(total, length(xs))
`)
	if code != 0 {
		t.Fatalf("退出码 %d，要 0：\n%s", code, out)
	}
	// Two segments per round: 3 code points plus 16 code points from base64-encoding 10 bytes, totaling 5,700 over 300 rounds
	if strings.TrimSpace(out) != "5700 600" {
		t.Fatalf("读回来的总长与格数 %q，要 \"5700 600\"", out)
	}
}

// TestArgTempFreeAcrossRounds is the same guarantee on the dictionary side: each round reads back
// what the previous round stored, and it must still be the text that was handed in. Enough rounds
// make a wrong release show up partway through.
// TestArgTempFreeAcrossRounds is the same guarantee on the dictionary side: each round reads back
// what the previous round stored, and it must still be the text that was handed in. Enough rounds
// make a wrong release show up partway through.
func TestArgTempFreeAcrossRounds(t *testing.T) {
	out, code := run(t, `
let d:dict<string, string> = {}
let wrong:int = 0
for (i:int from 0 until 2000) {
    let key:string = ("k" + number.to_string(i)).trim()
    d.set(take key, "v" + number.to_string(i))
    if (i > 0) {
        let prev:string = ("k" + number.to_string(i - 1)).trim()
        if (length(d[prev]) != length(prev)) {
            wrong = wrong + 1
        }
    }
}
console.print(wrong, length(d))
`)
	if code != 0 {
		t.Fatalf("退出码 %d，要 0：\n%s", code, out)
	}
	if strings.TrimSpace(out) != "0 2000" {
		t.Fatalf("读回来的长度对不上：%q", out)
	}
}

// TestArgTempFreePrintsRight pins the most travelled path: a block built on the spot in
// console.print's argument position. The printed text and the round count must both be right -
// printing is the most used read-only borrow, so a wrong rule shows there first.
// TestArgTempFreePrintsRight pins the most travelled path: a block built on the spot in
// console.print's argument position. The printed text and the round count must both be right -
// printing is the most used read-only borrow, so a wrong rule shows there first.
func TestArgTempFreePrintsRight(t *testing.T) {
	out, code := run(t, `
let total:int = 0
for (i:int from 0 until 50) {
    console.print("甲乙丙丁".trim().slice(0, 2))
    total = total + 1
}
console.print(total)
`)
	if code != 0 {
		t.Fatalf("退出码 %d，要 0：\n%s", code, out)
	}
	want := strings.Repeat("甲乙\n", 50) + "50\n"
	if out != want {
		t.Fatalf("印出来的不对：\n得到 %q\n要   %q", out, want)
	}
}

// The last row hands a freshly built block to the two places that keep it - a container position
// and an object field - then reads it back and uses it. A right count means the release never landed
// on the keeping side's block.
// The last row hands a freshly built block to the two places that keep it - a container position
// and an object field - then reads it back and uses it. A right count means the release never landed
// on the keeping side's block.
func TestArgTempFreeIntoKeepingPlaces(t *testing.T) {
	const rounds = 400
	out, code := run(t, `
class Holder {
    s:string
}
let keep:list<string> = []
let held:list<Holder> = []
for (i:int from 0 until `+strconv.Itoa(rounds)+`) {
    let seed:string = "  甲乙丙  "
    keep.add(seed.trim())
    held.add(new Holder(s: seed.trim()))
}
let total:int = 0
for (i:int from 0 until length(keep)) {
    total = total + length(keep[i]) + length(held[i].s)
}
console.print(total)
`)
	if code != 0 {
		t.Fatalf("退出码 %d，要 0：\n%s", code, out)
	}
	// Two texts per round: the list copy belongs to its slot and the field copy belongs to its field, 3 code points each
	if got := strings.TrimSpace(out); got != strconv.Itoa(rounds*6) {
		t.Fatalf("读回来的总长 %q，要 %d", got, rounds*6)
	}
}

// TestDerivedContainersKeepTheirSource pins the seven actions that move positions out of the
// receiver: after the new table goes back to the heap at the end of a read-only borrow, every
// position on the receiving side must still be what it was. What can move is either a value type
// (which owes no destruction) or text, and the runtime copies text element by element, so the two
// sides never point at one block. Break either half and the read-back below stops matching.
// TestDerivedContainersKeepTheirSource pins the seven actions that move positions out of the
// receiver: after the new table goes back to the heap at the end of a read-only borrow, every
// position on the receiving side must still be what it was. What can move is either a value type
// (which owes no destruction) or text, and the runtime copies text element by element, so the two
// sides never point at one block. Break either half and the read-back below stops matching.
func TestDerivedContainersKeepTheirSource(t *testing.T) {
	out, code := run(t, `
let xs:list<string> = ["甲乙", "丙丁", "戊己"]
let d:dict<string, string> = {"甲": "甲乙丙", "乙": "丁戊己"}
let s:hashset<string> = {"甲乙", "丙丁"}
let total:int = 0
for (i:int from 0 until 2000) {
    total = total + length(xs.slice(0, 2)) + length(xs.to_set())
    total = total + length(d.keys()) + length(d.values())
    total = total + length(s.union({"丁戊"})) + length(s.intersect({"甲乙"})) + length(s.difference({"甲乙"}))
}
let back:int = length(xs[0]) + length(xs[1]) + length(xs[2]) + length(d["甲"]) + length(d["乙"])
console.print(total, back, length(xs), length(d), length(s), xs[0], d["乙"])
`)
	if code != 0 {
		t.Fatalf("退出码 %d，要 0：\n%s", code, out)
	}
	// Seven actions per round return 2, 3, 2, 2, 3, 1, 1 ⇒ 14; the three receiver values read back total 12 code points
	want := "28000 12 3 2 2 甲乙 丁戊己"
	if got := strings.TrimSpace(out); got != want {
		t.Fatalf("读回来的不对：\n得到 %q\n要   %q", got, want)
	}
}
