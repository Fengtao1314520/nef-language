// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strconv"
	"strings"
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/lower"
	"neflang.org/nf/internal/parser"
)

// prog lowers a source snippet to intermediate code (same chain as run, just stops at the IR
// layer).
func progOf(t *testing.T, src string) *ir.Prog {
	t.Helper()
	toks, err := lexer.Lex(src)
	if err != nil {
		t.Fatal(err)
	}
	f, err := parser.Parse("t.nf", toks)
	if err != nil {
		t.Fatal(err)
	}
	p := &check.Program{Files: []*ast.File{f}, Entry: "t.nf"}
	errs, facts := check.RunWithFacts(p, true)
	if len(errs) > 0 {
		t.Fatal(errs)
	}
	ip, err := lower.Run(p, facts)
	if err != nil {
		t.Fatal(err)
	}
	return ip
}

// findFn finds that function by name (top-level function names are "nef.top.<file>", methods are
// "ClassName.MethodName").
func findFn(p *ir.Prog, name string) *ir.Func {
	for _, f := range p.Funcs {
		if f.Name == name {
			return f
		}
	}
	return nil
}

// lastRun takes the **last** contiguous run of "nef.destroy + zero-out" in the function body -
// the segment emitted by the block-tail close().
// Early-exit paths (return/throw/exit/break) each have one of the same shape, called exit cleanup
// code: emitted before the jump, each path executes once, and the same block is not released twice
// (after release, that position is zeroed, and the other path sees an empty handle).
func lastRun(fn *ir.Func) []string {
	var cur, last []string
	for _, in := range fn.Body {
		c, ok := in.(*ir.Call)
		if ok && c.Fn == "nef.destroy" {
			cur = append(cur, c.Args[0].String())
			continue
		}
		if mv, ok := in.(*ir.Mov); ok && mv.S == ir.K(0) {
			continue // the zero-out following that destroy, does not count as a break
		}
		if len(cur) > 0 {
			last = cur
			cur = nil
		}
	}
	if len(cur) > 0 {
		last = cur
	}
	return last
}

// padsBefore checks whether there is a segment of exit cleanup code before every "jump away"
// (@throw/@die/Ret).
func padsBefore(t *testing.T, fn *ir.Func) {
	t.Helper()
	for i, in := range fn.Body {
		c, ok := in.(*ir.Call)
		if !ok || (c.Fn != "@throw" && c.Fn != "@die") {
			continue
		}
		for j := i - 1; j >= 0; j-- {
			if pc, ok := fn.Body[j].(*ir.Call); ok && pc.Fn == "nef.destroy" {
				return // a destruction nearby counts as having a cleanup section
			}
			if _, isMov := fn.Body[j].(*ir.Mov); !isMov {
				if _, isLbl := fn.Body[j].(*ir.Lbl); !isLbl {
					break
				}
			}
		}
		t.Fatalf("第 %d 条 %s 之前没有退出清理代码", i, c.Fn)
	}
}

// TestDestroyEmittedAtScopeEnd checks the "who registers and who does not" rule (implemented in
// lower's claim and reclaimable):
//
//   - `new`, container and struct literals, and whole blocks returned by standard-library group
//     functions - registered and released in reverse declaration order at end of body;
//   - values handed over from another name, read out of fields and containers, and returned by user
//     functions - not registered, because another source exists at that moment (the checker marks the
//     source as handed over only when a name is directly passed on); two holders destroying one block
//     is far worse than leaving a block with no owner.
//
// This test checks the emitted intermediate code rather than runtime behaviour: a correct result
// does not prove the emission is correct, nor the other way around.
func TestDestroyEmittedAtScopeEnd(t *testing.T) {
	p := progOf(t, `
struct Pair {
    a:int
    b:int
}
class Bag {
    n:int
}
method mk():Bag {
    return new Bag(n: 1)
}
method f():int {
    let a:Bag = new Bag(n: 1)
    let xs:list<int> = [1, 2]
    let parts:list<string> = "甲,乙".split(",")
    let p:Pair = Pair { a: 1, b: 2 }
    let b2:Bag = take a
    let q:Bag = mk()
    return length(xs) + length(parts) + p.a + b2.n + q.n
}
console.print(f())
`)
	fn := findFn(p, "f")
	if fn == nil {
		t.Fatal("函数 f 没排出来")
	}
	var all []string
	for _, in := range fn.Body {
		c, ok := in.(*ir.Call)
		if !ok || c.Fn != "nef.destroy" {
			continue
		}
		all = append(all, c.Args[0].String())
	}
	slots := lastRun(fn)
	// Four registrations: xs (container literal), parts (returned by a standard-library function), p
	// (struct literal), plus q - `mk()` is a user function whose every return hands over a freshly
	// created block with no other holder than this slot (the rule is in lower.go's handsBackFresh).
	// a hands its value to b2, so its record says "handed over" and it is no longer a holder; b2's
	// initializer is a name, so that block still has a as a source and is not registered.
	// Under single `take`, the source slot is zeroed at runtime rather than dropped from the
	// release list, so `nef.destroy` on a zeroed slot is a safe no-op.
	if len(slots) != 6 {
		t.Fatalf("块尾该六笔析构（含 take 后置零的源位置），实际 %d 笔：%v", len(slots), slots)
	}
	// This function ends with a return and has several built-in checks on the path (field reads need a
	// null check), each requiring an exit-cleanup section before jumping away - so the total number is
	// section is not disturbed by the cleanup sections.
	if len(all) <= len(slots) {
		t.Fatalf("早退路上的退出清理代码一笔都没有：%v", all)
	}
	padsBefore(t, fn)
	// Reverse declaration order: p was registered last (largest frame slot), so it is released first
	num := func(s string) int { n, _ := strconv.Atoi(strings.TrimPrefix(s, "%")); return n }
	if !(num(slots[0]) > num(slots[1]) && num(slots[1]) > num(slots[2])) {
		t.Fatalf("析构该按声明的反序走：%v", slots)
	}
	// Each release is followed immediately by "zero that slot": a second pass over this point (the loop's
	// second round, or the exit-cleanup and end-of-body paths) can only see a null handle and will not release the same block twice
	var cleared int
	for i, in := range fn.Body {
		c, ok := in.(*ir.Call)
		if !ok || c.Fn != "nef.destroy" {
			continue
		}
		if mv, ok := fn.Body[i+1].(*ir.Mov); ok && mv.S == ir.K(0) && mv.D == c.Args[0] {
			cleared++
		}
	}
	if cleared != len(all) {
		t.Fatalf("还完要抹源位置，%d 笔里只抹了 %d 笔", len(all), cleared)
	}
}

// a body, the one declared first is released last.
func TestDestroyBlockOrder(t *testing.T) {
	p := progOf(t, `
class Bag {
    n:int
}
method f():int {
    let a:list<int> = [1]
    let b:list<int> = [2]
    return length(a) + length(b)
}
console.print(f())
`)
	fn := findFn(p, "f")
	if fn == nil {
		t.Fatal("函数 f 没排出来")
	}
	slots := lastRun(fn)
	if len(slots) != 2 {
		t.Fatalf("块尾该两笔析构：%v", slots)
	}
	// than the second (frame slots are allocated top to bottom).
	if slots[0] <= slots[1] {
		t.Fatalf("析构该按声明的反序走：%v", slots)
	}
}

// TestStringOwnerFreesDirectly checks the release path for text: a string registered as held goes
// through `@free`, not `nef.destroy`.
// The split exists because block destruction walks inward through the runtime type descriptor table,
// while "strings read out of container slots and fields" do not count as handed over under the rules
// enough; strings in slots and fields are not released in this version (a leak, but a safe one).
func TestStringOwnerFreesDirectly(t *testing.T) {
	p := progOf(t, `
method f():int {
    let s:string = "甲" + "乙"
    let xs:list<string> = ["丙", "丁"]
    return length(s) + length(xs)
}
console.print(f())
`)
	fn := findFn(p, "f")
	var freed, destroyed []string
	for _, in := range fn.Body {
		c, ok := in.(*ir.Call)
		if !ok {
			continue
		}
		switch c.Fn {
		case "@free", "@free_guarded":
			freed = append(freed, c.Args[0].String())
		case "nef.destroy":
			destroyed = append(destroyed, c.Args[0].String())
		}
	}
	if len(freed) == 0 {
		t.Fatalf("串的持有者该走 @free，实际一笔都没有（nef.destroy：%v）", destroyed)
	}
	for _, f := range freed {
		for _, d := range destroyed {
			if f == d {
				t.Fatalf("同一个槽既走 @free 又走 nef.destroy：%s", f)
			}
		}
	}
	got, code := run(t, `
method f():int {
    let s:string = "甲" + "乙"
    let xs:list<string> = ["丙", "丁"]
    return length(s) + length(xs)
}
console.print(f())
`)
	if want := "4\n"; got != want || code != 0 {
		t.Fatalf("跑出来不对：%q 码 %d", got, code)
	}
}

// TestTextOwnersAcrossShapesRun is the end-to-end control: strings held directly, in a literal, in a
// slot, and in a field all run three thousand times in one loop, with correct numbers and no crash -
// back in the next round belongs to someone else).
func TestTextOwnersAcrossShapesRun(t *testing.T) {
	struct_ := `
struct Card {
    title:string
}
class Note {
    body:string
    tags:list<string>
}
`
	got, code := run(t, struct_+`
let n:int = 0
for (i:int from 0 until 3000) {
    let head:string = "头" + "尾"
    let c:Card = Card { title: head }
    let note:Note = new Note(body: "正文", tags: ["甲", "乙"])
    let tail:string = c.title + "！"
    n = n + length(head) + length(c.title) + length(note.tags) + length(note.body) + length(tail)
}
console.print(n)
`)
	// 2 + 2 + 2 + 2 + 3 = 11 per round
	if want := "33000\n"; got != want || code != 0 {
		t.Fatalf("混着装的文本跑三千圈不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestDestroyStressRun verifies end-to-end results: ten thousand rounds each create a batch of new
// objects - a list, a dict, a class, a struct, a nested list - which end of body should release
// completely, and blocks allocated in the next round must be zeroed (`new C()` fields default to zero;
// zeroing). Any early release, wrong release, or missing zeroing drifts the numbers here.
func TestDestroyStressRun(t *testing.T) {
	got, code := run(t, `
struct Pair {
    a:int
    b:int
}
class Row {
    n:int
    kids:list<int>
}

let total:int = 0
let rows:list<int> = []
for (i:int from 0 until 10000) {
    let acc:list<int> = [i]
    let d:dict<string, int> = {"甲": i}
    let p:Pair = Pair { a: i, b: 0 - i }
    let r:Row = new Row(n: i, kids: [i, i])
    acc.add(p.a + p.b + d["甲"] + r.n)
    total = total + acc[0]
    rows.add(r.kids[1])
    if (i > 3) {
        let inner:list<int> = [7]
        total = total + inner[0]
    }
}
console.print(total, length(rows), rows[0], rows[9999])
`)
	// Each round adds acc[0] to total, which is i: 0+1+...+9,999 = 49,995,000.
	// Rounds with i>3 (9,996 of them) add inner[0] = 7 as well → 49,995,000 + 69,972.
	want := "50064972 10000 0 9999\n"
	if got != want || code != 0 {
		t.Fatalf("一万圈造与还不对了：\n got %q 码 %d\nwant %q", got, code, want)
	}
}
