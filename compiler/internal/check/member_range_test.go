// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import "testing"

// member_range_test.go covers the scope of three rules: who can be sorted, and what keys and
// values hand back.
// Both are whole-sentence comparisons (`expectErr` checks `Error.Msg` equality); changing one
// character fails.

func TestSortRefusesUnorderedElements(t *testing.T) {
	cases := []struct{ src, want string }{
		{"let b:list<boolean> = [true, false]\nb.sort()\n", "boolean cannot be ordered: comparison is only for int, float, byte, unicode, string"},
		{"class C { i: int }\nlet cs:list<C> = []\ncs.sort()\n", "C cannot be ordered: comparison is only for int, float, byte, unicode, string"},
		{"struct P { x: int }\nlet ps:list<P> = []\nps.sort()\n", "P cannot be ordered: comparison is only for int, float, byte, unicode, string"},
		{"let xs:list<int> = [3, 1]\nxs.sort()\nlet bs:list<byte> = [3 as byte, 1 as byte]\nbs.sort()\nlet fs:list<float> = [3.0, 1.0]\nfs.sort()\nlet us:list<unicode> = []\nus.sort()\nlet ss:list<string> = []\nss.sort()\n", ""},
	}
	for _, c := range cases {
		if c.want == "" {
			expectOK(t, c.src)
			continue
		}
		expectErr(t, c.src, c.want)
	}
}

func TestDictEntriesRefuseHandles(t *testing.T) {
	cases := []struct{ src, want string }{
		{"class C { i: int }\nlet d:dict<string, C> = {}\nconsole.print(d.values())\n", "C cannot hand over its own copy: handing over a C creates two owners, and only value types and text can be handed back"},
		{"class C { i: int }\nlet d:dict<C, int> = {}\nconsole.print(d.keys())\n", "C cannot hand over its own copy: handing over a C creates two owners, and only value types and text can be handed back"},
		{"struct P { x: int }\nlet d:dict<string, P> = {}\nconsole.print(d.values())\n", "P cannot hand over its own copy: handing over a P creates two owners, and only value types and text can be handed back"},
		{"let s:hashset<int> = {1}\nconsole.print(s.keys())\n", "no keys on hashset<int>"},
		{"let l:list<int> = [1]\nconsole.print(l.keys())\n", "no keys on list<int>"},
	}
	for _, c := range cases {
		expectErr(t, c.src, c.want)
	}
}

func TestDictEntriesAcceptValueTypesAndText(t *testing.T) {
	expectOK(t, `
let d:dict<string, int> = {"a": 1, "b": 2}
let ks:list<string> = d.keys()
let vs:list<int> = d.values()
ks.sort()
vs.sort()
let e:dict<int, string> = {1: "甲"}
console.print(length(e.keys()), length(e.values()))
console.print(e.keys().index_of(1), e.values().index_of("甲"))
`)
}

// The next section covers: who can take head and tail, what the three set operations hand back,
// and the rules for the two positions of dict.get (the key is only looked at, the default value
// is handed out).

func TestSetOpsRefuseHandles(t *testing.T) {
	cases := []struct{ src, want string }{
		{"class C { i: int }\nlet s:hashset<C> = {}\nlet t:hashset<C> = {}\nlet u:hashset<C> = s.union(t)\n", "C cannot hand over its own copy: handing over a C creates two owners, and only value types and text can be handed back"},
		{"struct P { x: int }\nlet s:hashset<P> = {}\nlet t:hashset<P> = {}\nconsole.print(s.intersect(t))\n", "P cannot be a hashset key: field-by-field comparison with mutable fields, the hash value cannot be kept"},
		{"let l:list<int> = [1, 2]\nlet k:list<int> = [2]\nconsole.print(l.union(k))\n", "no union on list<int>"},
	}
	for _, c := range cases {
		expectErr(t, c.src, c.want)
	}
	expectOK(t, `
let s:hashset<string> = {"甲"}
let t:hashset<int> = {1, 2}
let u:hashset<string> = s.difference(s)
let v:hashset<int> = t.intersect(t)
console.print(length(u), length(v))
`)
}

func TestHeadTailClearOnlyOnList(t *testing.T) {
	cases := []struct{ src, want string }{
		{"let s:hashset<int> = {1}\nconsole.print(s.first())\n", "no first on hashset<int>"},
		{"let d:dict<string, int> = {}\nconsole.print(d.last())\n", "no last on dict<string, int>"},
		{"let s:string = \"甲\"\ns.clear()\n", "no clear on string"},
		{"let s:hashset<int> = {1}\ns.clear()\n", "no clear on hashset<int>"},
	}
	for _, c := range cases {
		expectErr(t, c.src, c.want)
	}
	expectOK(t, `
let xs:list<string> = ["甲", "乙"]
console.print(xs.first(), xs.last())
xs.clear()
console.print(length(xs), xs.first())
`)
}

// TestDictGetOwnsItsArguments `d.get(key, default)` both positions are only read once: the
// original names of the key and default are still usable, and the copy read back is borrowed and
// cannot be taken into a name. A miss reads the default, a hit reads the table position; neither
// modifies the table.
func TestDictGetOwnsItsArguments(t *testing.T) {
	expectOK(t, `
let d:dict<string, list<int>> = {}
let miss:list<int> = [9]
console.print(d.get("无", miss)[0], length(miss))
`)
	expectErr(t, `
let d:dict<string, list<int>> = {}
let got:list<int> = d.get("无", [9])
console.print(length(got))
`, "the copy read out is a read-only borrow and cannot be taken into a name, written into a field, or handed to the caller: use remove_at, d.take, or j.take to take out a position that can be removed")
	expectErr(t, `
let d:dict<string, int> = {}
console.print(d.get("无", null))
`, "expected int, got null; types do not convert automatically")
	expectOK(t, `
let d:dict<string, int> = {}
let s:string = "无"
console.print(d.get(s, 1), s)
`)
	expectErr(t, `
let d:dict<string, int> = {}
console.print(d.get("无"))
`, "get takes 2 arguments, got 1")
	expectErr(t, `
let xs:list<int> = [1]
console.print(xs.get(0, 0))
`, "no get on list<int>")
}

func TestPadAndFloatArities(t *testing.T) {
	expectErr(t, `console.print("甲".pad_start(3))`, "pad_start takes 2 arguments, got 1")
	expectErr(t, `console.print("甲".pad_end("x", "x"))`, "expected int, got string; types do not convert automatically")
	expectErr(t, `console.print(text.to_float())`, "to_float takes 1 argument, got 0")
	expectErr(t, `console.print(math.pi(1))`, "pi takes 0 arguments, got 1")
	expectOK(t, `
console.print("甲".pad_start(3, "○"), "甲".pad_end(3, "○"))
console.print(text.to_float("1.5"), math.pi(), math.sine(0.0), math.cosine(0.0), math.natural_log(1.0), math.random_float() >= 0.0)
`)
}
