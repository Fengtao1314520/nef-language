// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// textshare_test.go pins the four places a text may now be used twice. A text is immutable,
// so an extra handle adds no second writer; the only ownership question left is who releases the
// block, and a block that was shared is never returned - it lives until the process ends. So
// assignment, an argument, reading a position and storing into a field or container no longer
// void the original name, and the `+ ""` copy idiom is not needed. Value types keep copying as
// before; `class`, containers, `bytes`, `Json` and the four system handles keep moving, because
// they are mutable and a second holder would mean either two writers or two releases.
package check

import "testing"

func TestTextAssignmentKeepsBothNames(t *testing.T) {
	expectOK(t, "let t:string = \"甲\" + \"乙\"\nlet u:string = t\nconsole.print(t, u)\n")
	expectOK(t, "method q(s:string) { console.print(s) }\nlet a:string = \"甲\"\nq(a)\nq(a)\nconsole.print(a)\n")
	// No ref needed and no + "" needed: the text tier is shared by default
	expectOK(t, "method q(s:string) { console.print(s) }\nlet a:string = \"甲\"\nq(a)\n")
}

func TestTextFromAPositionKeepsTheSource(t *testing.T) {
	expectOK(t, "let xs:list<string> = [\"甲\", \"乙\"]\nlet p:string = xs[0]\nconsole.print(p, xs[0], length(xs))\n")
	expectOK(t, "class C { name:string }\nlet o:C = new C(name: \"甲\")\nlet n:string = o.name\nconsole.print(n, o.name)\n")
	expectOK(t, "let d:dict<string, string> = {\"甲\": \"乙\"}\nlet v:string = d[\"甲\"]\nconsole.print(v, d[\"甲\"])\n")
}

func TestTextStoredIntoPositions(t *testing.T) {
	expectOK(t, "class Box { name:string }\nlet txt:string = \"甲\"\nlet b:Box = new Box(name: txt)\nconsole.print(b.name, txt)\n")
	expectOK(t, "let bag:list<string> = []\nlet txt:string = \"甲\"\nbag.add(txt)\nbag.add(txt)\nconsole.print(length(bag), txt)\n")
}

func TestMutableTypesStillMove(t *testing.T) {
	// The five hand-out spots that write into a position still void the name: catching into a
	// name, writing into a field, putting into a container position, boxing, return.
	// The parameter spot is not in this list, so these three use a container position.
	expectErr(t, "let a:list<int> = [1, 2]\nlet keep:list<int> = a\nconsole.print(length(keep), length(a))\n",
		"a has already been handed out, this name cannot be written again")
	expectErr(t, "class C { }\nlet o:C = new C()\nlet bag:list<C> = [o]\nconsole.print(o)\n",
		"o has already been handed out, this name cannot be written again")
	expectErr(t, "let buf:Bytes = bytes.allocate(8)\nlet keep:Bytes = buf\nconsole.print(length(keep), length(buf))\n",
		"buf has already been handed out, this name cannot be written again")
	// Text still cannot enter a box: that rule is unrelated to ownership; unboxing needs to
	// recognize the type word
	expectErr(t, "let o:object = \"甲\" as object\n", "as does not go between string and non-string: to make a string write number.to_string, to read back a number write text.to_int")
}
