// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// listremove_e2e_test.go covers the two equality rules of `list`.remove(value).
//
// At run time, "what counts as equal" follows the same rule as @key_eq: **0 compares the 64 bits, 1 compares text content**.
// @list_remove used to have this reversed, producing one error for each element kind: a numeric list compared text
// (reading 1, 2, 3 as pointers, sometimes faulting on the spot and sometimes reading the wrong place silently), while a text list compared handles only
// (`xs.remove(an identically computed string)` could not remove anything; only the same literal matched).
// This test came from a real sample run - previously only hashset/dict remove had coverage, and `list` had none.

package lower_test

import "testing"

func TestListRemoveByValue(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"删中间那个数", `
let xs:list<int> = [1, 2, 3]
xs.remove(2)
console.print(length(xs), xs[0], xs[1])
`, "2 1 3\n"},
		{"删最后那个数", `
let xs:list<int> = [1, 2, 3]
xs.remove(3)
console.print(length(xs), xs[1])
`, "2 2\n"},
		{"删第一个数", `
let xs:list<int> = [1, 2, 3]
xs.remove(1)
console.print(length(xs), xs[0])
`, "2 2\n"},
		{"按内容删文本：算出来的那一个串", `
let xs:list<string> = ["甲乙", "丙丁"]
let key:string = "丙" + "丁"
xs.remove(key)
console.print(length(xs), xs[0])
`, "1 甲乙\n"},
		{"按内容删文本：字面量那一个串", `
let xs:list<string> = ["甲乙", "丙丁"]
xs.remove("甲乙")
console.print(length(xs), xs[0])
`, "1 丙丁\n"},
		{"没有那一个值就原样过去", `
let xs:list<int> = [1, 2, 3]
xs.remove(9)
console.print(length(xs))
`, "3\n"},
	}
	for _, one := range cases {
		got, code := run(t, one.src)
		if got != one.want || code != 0 {
			t.Errorf("%s：\n got %q 码 %d\nwant %q", one.name, got, code, one.want)
		}
	}
}

// TestListRemoveFreesTheRemovedOne covers a fixed leak: the element removed by `xs.remove(value)`
// was overwritten by the following elements and no name pointed at it, so it was never destroyed - 20,000 rounds left one block each time (measured peak 800,224 bytes,
// versus 264 for the same code without removal). Now @list_remove returns that handle and lowering destroys it according to the element's shape.
//
// The second case covers the tail slot after the move: that slot and the new last slot point to the same block, and without
// zeroing it there would be two holders, so destroying this list would destroy the same block twice. Removing down to one slot and then removing the last one is the shortest way to hit both.
func TestListRemoveFreesTheRemovedOne(t *testing.T) {
	got, code := run(t, `
let xs:list<string> = ["甲", "乙", "丙"]
xs.remove("甲")
console.print(length(xs), xs)
xs.remove("丙")
console.print(length(xs), xs)
xs.remove("乙")
console.print(length(xs), xs)
xs.add("新的")
console.print(length(xs), xs)

let ns:list<int> = [1, 2, 3]
ns.remove(2)
ns.remove(9)
console.print(ns)
`)
	want := "2 [\"乙\", \"丙\"]\n1 [\"乙\"]\n0 []\n1 [\"新的\"]\n[1, 3]\n"
	if got != want || code != 0 {
		t.Fatalf("删掉之后剩下的与再往里添不对：\n got %q 码 %d\nwant %q", got, code, want)
	}

	// heapAt sets NEF_HEAP in this test's child process; comparing other output afterwards would add an extra line, so this check runs last
	if used := heapAt(t, `
for (i:int from 0 until 20000) {
    let xs:list<string> = ["甲乙" + "丙丁", "尾"]
    xs.remove("甲乙丙丁")
}
`); used > 4000 {
		t.Fatalf("两万圈各删一次，峰值 %d 字节：被删那一份大概还没人拆", used)
	}
}

// TestRemoveAnswersBoolean checks that remove on all three containers now answers boolean: true when something was removed, false otherwise.
// The value-type path is easiest to get wrong - the removed value itself may be 0, indistinguishable from the 0 meaning "nothing removed",
// so that band uses dedicated routines answering 1/0 (@list_remove_flag/@map_remove_flag).
func TestRemoveAnswersBoolean(t *testing.T) {
	got, code := run(t, `
let xs:list<int> = [0, 1]
console.print(xs.remove(0), length(xs))
console.print(xs.remove(9), length(xs))
console.print(xs.remove(1), length(xs))

let d:dict<string, int> = {"甲": 0}
console.print(d.remove("甲"), length(d))
console.print(d.remove("乙"), length(d))

let s:hashset<int> = {0}
console.print(s.remove(0), length(s))
console.print(s.remove(0), length(s))

let names:list<string> = ["甲", "乙"]
console.print(names.remove("甲"), length(names))
`)
	want := "true 1\nfalse 1\ntrue 0\ntrue 0\nfalse 0\ntrue 0\nfalse 0\ntrue 1\n"
	if got != want || code != 0 {
		t.Fatalf("remove 的布尔结果不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestRemoveBooleanFreesLikeBefore rechecks that after answering boolean, the removed value is still destroyed on the spot.
func TestRemoveBooleanFreesLikeBefore(t *testing.T) {
	if used := heapAt(t, `
for (i:int from 0 until 20000) {
    let d:dict<string, string> = {"甲": "乙丙" + "丁"}
    d.remove("甲")
    let s:hashset<string> = {"甲乙" + "丙丁"}
    s.remove("甲乙丙丁")
}
`); used > 8000 {
		t.Fatalf("两万圈各删一次，峰值 %d 字节：删掉的那一份大概还没人拆", used)
	}
}
