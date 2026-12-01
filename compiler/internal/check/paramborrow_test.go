// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// paramborrow_test.go covers item 127-3.1: every parameter of a user-written function or
// method is a read-only borrow, and the ref marker is gone (the language keeps zero ownership
// markers). The rule matches the three places that already borrowed - a standard library
// argument, a loop variable, a method receiver. A borrower gets no ownership, so it cannot
// destroy the original place: it may read, modify in place and call on, while returning it,
// storing it into a field, putting it into a container, boxing it, and handing it to a position
// that takes are compile errors. Two tiers sit outside this rule: text is shared (one more
// reader of an immutable block adds no writer), and a system handle's position transfers
// (otherwise the callee closes once at the end of its frame and the caller's name closes once
// too).
package check

import "testing"

func TestParamKeepsTheCallerName(t *testing.T) {
	expectOK(t, "method q(s:string) { console.print(s) }\nlet a:string = \"甲\"\nq(a)\nq(a)\nconsole.print(a)\n")
	expectOK(t, "method q(xs:list<int>) { console.print(length(xs)) }\nlet a:list<int> = [1, 2]\nq(a)\nq(a)\nconsole.print(length(a))\n")
	expectOK(t, "class C { n:int }\nmethod q(c:C) { console.print(c.n) }\nlet o:C = new C(n: 1)\nq(o)\nq(o)\nconsole.print(o.n)\n")
	expectOK(t, "method q(b:Bytes) { console.print(length(b)) }\nlet buf:Bytes = bytes.allocate(8)\nq(buf)\nq(buf)\nconsole.print(length(buf))\n")
	// A system handle goes through the hand-out rule: the caller's name written a second time
	// reports "already handed out"
	expectErr(t, "method q(l:Listener) { }\nlet s:Listener = net.listen(9301, 5000)\nq(s)\nq(s)\n",
		"s has already been handed out, this name cannot be written again")
}

func TestParamRefusesToTakeAway(t *testing.T) {
	// The text spots are shared: `return`ing, writing into a field, putting into a container all
	// just add one more reader of it; that block is not returned by anyone from this sentence on,
	// so text can be handed out. The boxing spot does not count - the position in a box relies on
	// a type word to recognize it back, and text cannot enter a box (that is the unboxing type-
	// word rule, unrelated to ownership).
	expectOK(t, "method q(s:string):string { return s }\n")
	expectOK(t, "class W { t:string }\nmethod q(s:string) { let w:W = new W(t: s) }\n")
	expectOK(t, "method q(xs:list<string>, one:string) { xs.add(one) }\n")
	// Text cannot enter a box: that rule is unrelated to ownership (unboxing relies on a type
	// word to recognize it back), and the boxing message is reported
	expectErr(t, "method q(s:string) { let box:object = s }\n", "这里要的是 object，给的是 string；类型之间不自动转换")
	// 可变的那一种照旧拒绝，各有一句报错文案
	expectErr(t, "class C { }\nmethod q(c:C) { let o:object = c as object }\n",
		"the copy read out is a read-only borrow and cannot be taken into a name, written into a field, or handed to the caller: use remove_at, d.take, or j.take to take out a position that can be removed")
	expectOK(t, "class C { n:int }\nmethod q(c:C):boolean { return (c as object) is C }\n")
	// The borrowed object handle itself cannot be handed out: that copy is in the caller's hands
	expectErr(t, "class Bag {\n    n:int\n}\nmethod q(c:Bag) { let out:Bag = c }\n", "parameter c is a read-only borrow and cannot be handed out")
	// The fields inside the borrowed object are also not under its control
	expectErr(t, "class Box {\n    item:list<int>\n}\nmethod q(b:Box) { let out:list<int> = b.item }\n",
		"parameter b is a read-only borrow and cannot hand out what is inside")
	// Reading a position in a borrowed container: when the element is text, that position is not
	// modified and no returnable owner is added, so it can be caught; when the element is the
	// mutable kind, it is still rejected (the borrowed container itself is still readable).
	expectOK(t, "method q(xs:list<string>) { let out:string = xs[0]\n    console.print(out, xs[0]) }\n")
	expectErr(t, "class Bag {\n    n:int\n}\nmethod q(xs:list<Bag>) { let out:Bag = xs[0] }\n", "the copy read out is a read-only borrow and cannot be taken into a name, written into a field, or handed to the caller: use remove_at, d.take, or j.take to take out a position that can be removed")
	// The borrowed copy cannot be handed into a container position: that position must hold its
	// own copy
	expectErr(t, "method q(xs:list<int>) { let bag:list<list<int>> = [xs] }\n",
		"parameter xs is a read-only borrow and cannot be handed out")
}

func TestParamAcceptsEveryBorrowSource(t *testing.T) {
	// Handing a borrowed value to another borrower: no new owner is created, so it is legal
	expectOK(t, "method b(s:string) { console.print(s) }\nmethod a(s:string) { b(s) }\na(\"甲\")\n")
	expectOK(t, "method b(s:string) { console.print(s) }\nlet xs:list<string> = [\"甲\"]\nfor (one:string in xs) { b(one) }\n")
	expectOK(t, "class P { n:string\n    method shout(other: P) { console.print(other.n) }\n}\nlet p:P = new P(n: \"甲\")\np.shout(p)\nconsole.print(p.n)\n")
	// The `export shared` name cannot be handed into a parameter: that copy is a piece of mutable
	// state shared across files
	expectErr(t, "export shared bag:list<string> = []\nmethod q(b:list<string>) { console.print(length(b)) }\nq(bag)\n",
		"bag is an export shared name and can only be used in place, not handed out as a parameter")
	// A field read into a borrowed position: that position is unchanged (a read-only borrow only
	// manages whether the receiver takes the copy)
	expectOK(t, "class H { t:string }\nmethod q(s:string) { console.print(s) }\nlet h:H = new H(t: \"甲\")\nq(h.t)\nconsole.print(h.t)\n")
	// In-place modification is a legal use: what is changed is the caller's copy (same treatment
	// as standard library arguments)
	expectOK(t, "method q(xs:list<string>) { xs.add(\"乙\") }\nlet items:list<string> = [\"甲\"]\nq(items)\nconsole.print(length(items))\n")
	// The default-value tier is unaffected: the default value is the copy created at this moment
	expectOK(t, "method q(s:string = \"甲\") { console.print(s) }\nq()\n")
	// Value-type parameters and reference-type parameters written together: that copy is a full
	// copy, and borrowing and handing out are the same thing
	expectOK(t, "method q(head:string, tail:int) { console.print(head, tail) }\nlet a:string = \"甲\"\nq(a, 1)\nconsole.print(a)\n")
}

// TestInterfaceParamShape 钉的是接口那一边不再有 `ref`：实参一律改成只读借用之后两侧写的形状一样，
// 所以先前那一条"一个写一个不写就拒绝"跟着作废，只剩类型与参数个数还得对上。
//
// en: TestInterfaceParamShape pins that the interface side no longer spells ref. After item
// 127-3.1 both sides write the same shape, so the old refusal for a one-sided marker is void and
// only the types and the parameter count still have to line up.
func TestInterfaceParamShape(t *testing.T) {
	expectOK(t, "interface A {\n    draw(s:string)\n}\nclass C base A {\n    f:float\n    method draw(s:string) { console.print(s) }\n}\n")
	expectErr(t, "interface A {\n    draw(s:string)\n}\nclass C base A {\n    f:float\n    method draw(n:int) { console.print(n) }\n}\n",
		"C.draw 的第 1 个参数该叫 s")
}
