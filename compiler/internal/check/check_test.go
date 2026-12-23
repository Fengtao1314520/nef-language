// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/parser"
)

func mustFile(t *testing.T, path, src string) *ast.File {
	t.Helper()
	toks, err := lexer.Lex(src)
	if err != nil {
		t.Fatalf("%s lex error: %v", path, err)
	}
	f, err := parser.Parse(path, toks)
	if err != nil {
		t.Fatalf("%s parse error: %v", path, err)
	}
	return f
}

// expectErr runs the checker once, requiring one error message to match want exactly. It
// compares the Error.Msg body - the "t.nf line 3 column 1:" prefix is not in Msg. Half a match
// fails; changing one character fails.
func expectErr(t *testing.T, src, want string) {
	t.Helper()
	errs := Run(&Program{Files: []*ast.File{mustFile(t, "t.nf", src)}, Entry: "t.nf"})
	for _, e := range errs {
		if e.Msg == want {
			return
		}
	}
	t.Fatalf("did not report the full sentence %q; actual errors: %v", want, msgs(errs))
}

func expectOK(t *testing.T, src string) {
	t.Helper()
	errs := Run(&Program{Files: []*ast.File{mustFile(t, "t.nf", src)}, Entry: "t.nf"})
	if len(errs) > 0 {
		t.Fatalf("should not error, actual: %v", msgs(errs))
	}
}

func msgs(errs []Error) []string {
	var out []string
	for _, e := range errs {
		out = append(out, e.Error())
	}
	return out
}

func TestNoImplicitConversion(t *testing.T) {
	expectErr(t, "let f:float = 1\n", "expected float, got int; types do not convert automatically")
	expectErr(t, "let b:byte = 300\n", "byte can only hold 0-255, got 300")
	expectOK(t, "let f:float = 1.0\nlet i:int = 3\n")
}

// TestByteArithmeticPromotes covers "byte in arithmetic yields int": whether it can land in
// `int` is the test for this rule, so each operator is placed in `let n:int` once and in
// `let c:byte` once. `&`, `<<`, `~` and `+ - * / %` go through the same message.
func TestByteArithmeticPromotes(t *testing.T) {
	for _, expr := range []string{"b + b", "b - b", "b * b", "b / b", "b % b", "b & b", "b | b", "b ^ b", "b << 3", "b >> 1", "~b"} {
		src := "let b:byte = 200\nlet n:int = " + expr + "\n"
		expectOK(t, src)
		expectErr(t, "let b:byte = 200\nlet c:byte = "+expr+"\n", "expected byte, got int; types do not convert automatically")
	}
	expectErr(t, "let b:byte = 200\nlet n:int = b + 1\n", "operands of + must have the same type: byte and int")
}

// TestByteConvert covers the two halves of `as byte`: literals are rejected at compile time,
// computed values are left to the runtime.
func TestByteConvert(t *testing.T) {
	expectErr(t, "let n:byte = 300 as byte\n", "byte can only hold 0-255, got 300")
	expectErr(t, "let n:byte = 256 as byte\n", "byte can only hold 0-255, got 256")
	expectOK(t, "let n:byte = 200 as byte\n")
	expectOK(t, "let m:int = 5\nlet n:byte = m as byte\n")
}

// TestFieldTakeFromBorrowed covers the borrow boundary: what a borrowed object (one a walk
// hands over, a read-only borrow parameter) holds in its fields is not its to give away - taking
// a field into a name or boxing it reports the sentence naming where the object came from. For an
// object the program does own, reading a field into a name is the handover rule (the field handover, see
// TestFieldReadHandsOverThePosition). A look-through is not a taking (`console.print(o.inner.v)`)
// and must pass, otherwise every walk could read only one field.
func TestFieldTakeFromBorrowed(t *testing.T) {
	const pre = "class Inner {\n    v:int\n}\nclass Outer {\n    inner:Inner\n}\n" +
		"let os:list<Outer> = [new Outer(inner: new Inner(v: 1))]\n"
	const refuse = "o handed out by iteration is a read-only borrow; its contents cannot be handed out"
	expectErr(t, pre+"for (o:Outer in os) {\n    let a:Inner = o.inner\n    console.print(a.v)\n}\n", refuse)
	expectErr(t, pre+"for (o:Outer in os) {\n    let a:object = o.inner as object\n    console.print(a)\n}\n", refuse)
	expectOK(t, pre+"for (o:Outer in os) {\n    console.print(o.inner.v, o.inner.v + 1)\n}\n")
	// Value-type fields are not in this rule: that is a full copy, and a borrow gives it just the
	// same
	expectOK(t, pre+"for (o:Outer in os) {\n    let n:int = o.inner.v\n    console.print(n)\n}\n")
	// The box side is only reading, not taking over: reading through the unboxing once, neither the
	// container nor the field is modified
	expectOK(t, pre+"for (o:Outer in os) {\n    console.print((o.inner as object) is Inner)\n}\n")
	// The one read out of that container position cannot be received into a name: that general
	// sentence is still there
	expectErr(t, "class Bag {\n    n:int\n}\nlet xs:list<Bag> = [new Bag(n: 1)]\nlet one:Bag = xs[0]\n",
		"cannot transfer ownership of read-only borrow; extract it with remove_at, take, or take_at")
}

func TestConstOnlyValueType(t *testing.T) {
	expectErr(t, "const items:list<int> = []\n", "'const' requires a value type or string, got list<int>")
	expectOK(t, "const limit:int = 100\n")
	// Text is immutable, and no second holder can change it, so it can be a constant: nine out of
	// ten constants in scripts are strings.
	expectOK(t, "const name:string = \"nef\"\nconsole.print(name)\n")
}

func TestStructLiteralMustBeComplete(t *testing.T) {
	src := "struct Point {\n    x:int\n    y:int\n}\nlet p:Point = Point { x: 1 }\n"
	expectErr(t, src, "Point's field y was not given a value: a literal must list all fields")
	expectErr(t, "struct Point {\n    x:int\n}\nlet p:Point = Point { z: 1 }\n", "type Point has no field z")
}

func TestShadowingRejected(t *testing.T) {
	src := "method f(x:int):int {\n    let x:int = 2\n    return x\n}\n"
	expectErr(t, src, "'x' shadows an outer declaration")
}

func TestMissingReturn(t *testing.T) {
	src := "method pick(x:int):int {\n    if (x > 0) {\n        return x\n    }\n}\n"
	expectErr(t, src, "missing return in 'pick' (expected int)")
	expectOK(t, "method pick(x:int):int {\n    if (x > 0) {\n        return x\n    }\n    return 0\n}\n")
}

func TestTransferOnCallAndReuse(t *testing.T) {
	// All arguments are read-only borrows, so passing one into a user-written function leaves the original name usable -
	// text and the mutable kind behave the same way here.
	expectOK(t, "method eat(s:string) {\n}\nlet txt:string = \"喂\"\neat(txt)\neat(txt)\nconsole.print(txt)\n")
	expectOK(t, "method eat(xs:list<int>) {\n}\nlet txt:list<int> = [7]\neat(txt)\neat(txt)\nconsole.print(length(txt))\n")
	// The remaining handover sites still invalidate: after binding to a name, the original name can no longer be written.
	expectErr(t, "method eat(xs:list<int>) {\n}\nlet txt:list<int> = [7]\nlet keep:list<int> = txt\neat(txt)\n", "txt has already been handed out, this name cannot be written again")
}

func TestLoopBorrowCannotEscape(t *testing.T) {
	// Borrowed text from a walk can be bound: receiving it into a name only adds another place to read it.
	expectOK(t, "let items:list<string> = [\"a\"]\nfor (s:string in items) {\n    let keep:string = s\n    console.print(keep, s)\n}\n")
	// The mutable kind is still rejected: somebody else still holds the block, and two owners would mean two returns.
	expectErr(t, "class Bag {\n    n:int\n}\nlet items:list<Bag> = [new Bag(n: 1)]\nfor (s:Bag in items) {\n    let keep:Bag = s\n}\n", "s handed out by iteration is a read-only borrow and cannot be handed out")
}

// consumedOf examines a record: this name handed its value over, and every position it was passed into did not take it away.
// The backend uses this to decide whether the caller's position still needs to be returned (Facts.Consumed).
func consumedOf(t *testing.T, src, name string) bool {
	t.Helper()
	errs, facts := RunWithFacts(&Program{Files: []*ast.File{mustFile(t, "t.nf", src)}, Entry: "t.nf"}, true)
	if len(errs) > 0 {
		t.Fatalf("%s 这一段不该报错：%v", name, msgs(errs))
	}
	for node, ow := range facts.Ownership.Decls {
		if !ow.Moved {
			continue
		}
		if d, ok := node.(*ast.Decl); ok && d.NameText == name {
			return ow.Consumed
		}
	}
	t.Fatalf("%s 没记进交出记录（Moved）", name)
	return false
}

// TestConsumedLedger covers the other half of the handover ledger: given away is not the same
// as nobody to return it. Since the read-only-argument rule a user function's parameter is a read-only borrow and
// the caller's name is never marked there, so only two boundaries still move: the four system
// handles and the single parameter of a function started as a thread (that one stays
// a transfer). In both, the receiving side definitely takes it: a handle is closed by the
// callee's position, and what goes into a thread is returned when that thread ends. So the
// caller's name is never registered as the holder - keeping one extra block would leak, and
// closing or dismantling the wrong one would break something somebody still uses.
func TestConsumedLedger(t *testing.T) {
	cases := []struct {
		who       string
		want      bool
		name, src string
	}{
		{"acc", false, "句柄交进被调方，被调方把它 return 出去", "method passOn(l:Listener):Listener {\n    return l\n}\nlet acc:Listener = net.listen(9301)\nlet got:Listener = passOn(acc)\nconsole.print(1)\n"},
		{"acc", false, "句柄交进被调方，被调方写进字段", "class Box {\n    held:Listener\n}\nmethod stash(b:Box, l:Listener) {\n    b.held = l\n}\nlet box:Box = new Box()\nlet acc:Listener = net.listen(9301)\nstash(box, acc)\n"},
		{"acc", true, "句柄只读一下名字里有没有它，被调方没留住 ⇒ 调用方仍然持有", "method use(l:Listener):int {\n    return 1\n}\nlet acc:Listener = net.listen(9301)\nconsole.print(use(acc))\n"},
		{"r", false, "class 句柄交进另一条线程", "class Row {\n    kids:list<int>\n}\nmethod work(row:Row):int {\n    return length(row.kids)\n}\nlet r:Row = new Row(kids: [1, 2])\nlet t:Thread<int> = thread.start(work, r)\nconsole.print(t.wait())\n"},
	}
	for _, one := range cases {
		if got := consumedOf(t, one.src, one.who); got != one.want {
			t.Errorf("%s：登记成持有者这件事判成 %v，要 %v", one.name, got, one.want)
		}
	}
}

// TestReceiverIsReadOnlyBorrow covers the receiver being a read-only borrow. It may read,
// modify the object in place, call on, be read through a box and unbox, and be passed to another
// read-only borrow; handing it over - return this, boxing it into a name, passing it to a position
// that takes - is refused at compile time.
func TestReceiverIsReadOnlyBorrow(t *testing.T) {
	expectOK(t, "class Bag {\n    n:int\n\n    method bump():int {\n        n = n + 1\n        return n\n    }\n}\nlet b:Bag = new Bag(n: 1)\nconsole.print(b.bump(), b.n)\n")
	expectOK(t, "class Bag {\n    n:int\n\n    method peek():boolean {\n        return (this as object) is Bag\n    }\n}\nlet b:Bag = new Bag(n: 1)\nconsole.print(b.peek())\n")
	expectErr(t, "class Bag {\n    n:int\n\n    method out():Bag {\n        return this\n    }\n}\n", "'this' is a read-only borrow of the method receiver and cannot be handed out")
	// Passing into another read-only borrowed position: neither side takes over the block, and adding a place to read it is not a handover.
	expectOK(t, "class Bag {\n    n:int\n\n    method handOff() {\n        eat(this)\n    }\n}\nmethod eat(b:Bag) {\n    console.print(b.n)\n}\n")
	// Passing into a position that takes it away (container `add`) is still rejected.
	expectErr(t, "class Bag {\n    n:int\n\n    method boxed() {\n        let bag:list<Bag> = [this]\n    }\n}\n", "'this' is a read-only borrow of the method receiver and cannot be handed out")
	// Reading through does not change the box; only taking it over is rejected.
	expectErr(t, "class Bag {\n    n:int\n\n    method boxed():object {\n        return this as object\n    }\n}\n", "cannot transfer ownership of read-only borrow; extract it with remove_at, take, or take_at")
}

// TestContainerLiteralTransfers covers: a reference-typed element in a container literal
// follows the same record as `add` - that position is its new home, the original name is invalidated on the spot, so `[a, a]` does not compile.
func TestContainerLiteralTransfers(t *testing.T) {
	src := "class Bag {\n    n:int\n}\nlet a:Bag = new Bag(n: 1)\nlet hs:list<Bag> = [a]\nconsole.print(a)\n"
	expectErr(t, src, "a has already been handed out, this name cannot be written again")
	expectErr(t, "class Bag {\n    n:int\n}\nlet a:Bag = new Bag(n: 1)\nlet hs:list<Bag> = [a, a]\n", "a has already been handed out, this name cannot be written again")
	expectErr(t, "class Bag {\n    n:int\n}\nlet a:Bag = new Bag(n: 1)\nlet s:hashset<Bag> = {a}\nconsole.print(a)\n", "a has already been handed out, this name cannot be written again")
	expectErr(t, "class Bag {\n    n:int\n}\nlet a:Bag = new Bag(n: 1)\nlet d:dict<string, Bag> = {\"一个\": a}\nconsole.print(a)\n", "a has already been handed out, this name cannot be written again")
	expectOK(t, "class Bag {\n    n:int\n}\nlet a:Bag = new Bag(n: 1)\nlet hs:list<Bag> = [a]\nconsole.print(hs)\n")
	// A value-typed position is copied whole, so the original name stays usable.
	expectOK(t, "struct Point {\n    x:int\n}\nlet p:Point = Point { x: 1 }\nlet ps:list<Point> = [p, p]\nconsole.print(p.x, length(ps))\n")
	// A borrow handed over by a walk is already borrowed, so putting it into a literal reports the borrow diagnostic.
	expectErr(t, "class Bag {\n    n:int\n}\nlet cs:list<Bag> = [new Bag(n: 1)]\nfor (c:Bag in cs) {\n    let keep:list<Bag> = [c]\n}\n", "c handed out by iteration is a read-only borrow and cannot be handed out")
}

// TestDictIndexStoreTransfers covers `d[key] = value`: a text key shares its block with that
// bucket position, so the name stays alive (a loop-borrowed text writes in as well). A mutable
// value is still handed over, the same ledger as `d.set(key, value)`. A value-typed key such as
// `int` is copied, so its name stays usable.
func TestDictIndexStoreTransfers(t *testing.T) {
	expectOK(t, "let d:dict<string, int> = {}\nlet k:string = \"甲\" + \"乙\"\nd[k] = 1\nconsole.print(k)\n")
	expectOK(t, "let src:dict<string, int> = {\"甲\": 1}\nlet dst:dict<string, int> = {}\nfor (k:string in src) {\n    dst[k] = 1\n}\nconsole.print(length(dst))\n")
	expectOK(t, "let d:dict<string, int> = {}\nlet k:string = \"甲\" + \"乙\"\nd[k] = 1\nconsole.print(length(d))\n")
	expectOK(t, "let d:dict<int, string> = {}\nlet i:int = 1\nlet v:string = \"甲\" + \"乙\"\nd[i] = v\nconsole.print(i, length(d))\n")
	expectErr(t, "class Bag {\n    n:int\n}\nlet xs:list<Bag> = [new Bag(n: 1)]\nlet b:Bag = new Bag(n: 2)\nxs[0] = b\nconsole.print(b)\n", "b has already been handed out, this name cannot be written again")
}

// TestFnValueRules pins the four refusals around functions used as values: a method is not
// handed over, a signature that does not match is a type mismatch, only parameters and return
// types that take no part in dismantling count, and a function value enters no container, fits in
// no box and prints nothing.
func TestFnValueRules(t *testing.T) {
	two := "method twice(v:int):int {\n    return v * 2\n}\n"
	expectOK(t, two+"let f:fn(int):int = twice\nconsole.print(f(3))\n")
	// A method carries a receiver, and a handed-over address cannot say who owns the receiver: this version accepts only top-level functions.
	expectErr(t, "class C {\n    method m(v:int):int {\n        return v\n    }\n}\nlet f:fn(int):int = C.m\n", "C is a type name, not a value (reference type)")
	// Signature mismatch: the argument count is part of the signature. With all arguments changed to read-only borrows, "how arguments are taken" is the same on both sides,
	// so that layer no longer enters the signature and the old rule "one declared, one not - reject" is void.
	expectErr(t, two+"let f:fn(int, int):int = twice\n", "expected fn(int,int):int, got fn(int):int; signatures and parameter passing must match")
	expectOK(t, "method by(a:string, b:string):int {\n    return length(a) - length(b)\n}\nlet f:fn(string, string):int = by\nconsole.print(f(\"甲乙\", \"丙\"))\n")
	// All arguments are read-only borrows, so the question of whether an argument type participates in returning does not arise on the function-value side.
	expectOK(t, "method shout(s:string):int {\n    return length(s)\n}\nlet f:fn(string):int = shout\nconsole.print(f(\"甲\"))\n")
	// What is returned belongs to the kind that must be returned.
	expectErr(t, "method make(v:int):string {\n    return \"甲\"\n}\nlet f:fn(int):string = make\n", "cannot pass make as a value: it returns string, and only return types that do not require cleanup are supported")
	// A declaration with type parameters handed over by value: there is no evidence here for which instance to fill (type parameters are inferred from arguments only).
	// This must be rejected before computing the signature; otherwise the uninstantiated signature leaks through and the resulting message contains
	// a compiler-internal word (observed in practice). It borrows the existing wording from the thread side.
	expectErr(t, "method twice<Element>(v:Element):Element {\n    return v\n}\nlet f:fn(int):int = twice\n", "twice is generic; provide its type arguments before using it as a value")
	expectErr(t, "method twice<Element>(v:Element):Element {\n    return v\n}\nmethod use(job:fn(int):int):int {\n    return job(3)\n}\nconsole.print(use(twice))\n", "twice is generic; provide its type arguments before using it as a value")
	// Three sites: containers, boxes and printing. The container case was allowed on 2026-11-15: a function value is an 8-byte entry address,
	// a container can hold it and there is nothing to return; printing still rejects it (a function value inside a container cannot be printed either).
	expectOK(t, two+"let box:list<fn(int):int> = [twice]\nlet f:fn(int):int = box[0]\nconsole.print(f(3))\n")
	expectErr(t, two+"let box:list<fn(int):int> = [twice]\nconsole.print(box)\n", "cannot print list<fn(int):int> containing a function value: function values are entry addresses, not displayable values")
	expectErr(t, two+"let f:fn(int):int = twice\nlet o:object = f as object\n", "cannot box fn(int):int: boxed values need a runtime type tag, which function values do not have")
	expectErr(t, two+"let f:fn(int):int = twice\nconsole.print(f)\n", "function values cannot be printed: they are code entry points, not displayable values")
	// `fn` is a keyword and cannot be used as a name.
	expectErr(t, "let fn:int = 1\n", "'fn' is a keyword and cannot be used as an identifier")
	// The argument count of a by-value call follows that function type.
	expectErr(t, two+"let f:fn(int):int = twice\nconsole.print(f(1, 2))\n", "f accepts 1 argument(s), got 2")
	expectErr(t, two+"let f:fn(int):int = twice\nconsole.print(f())\n", "f requires 1 argument(s), got 0")
}

// TestNewFieldTransfers covers `new C(f: a)`: a field initialiser follows the same record as a container literal position -
// the mutable kind invalidates the original name, a value type is copied whole and the name stays usable, text shares the same block and is not invalidated.
func TestNewFieldTransfers(t *testing.T) {
	bag := "class Bag {\n    n:int\n}\n"
	// Reference type: after passing into a field the original name can no longer be written.
	expectErr(t, bag+"class Box {\n    inner:Bag\n}\nlet b:Bag = new Bag(n: 1)\nlet x:Box = new Box(inner: b)\nconsole.print(b)\n", "b has already been handed out, this name cannot be written again")
	// The same name into two fields: the second is rejected on the spot (one object cannot have two owners to return).
	expectErr(t, bag+"class Pair {\n    l:Bag\n    r:Bag\n}\nlet a:Bag = new Bag(n: 1)\nlet b:Bag = new Bag(n: 2)\nlet p:Pair = new Pair(l: a, r: a)\n", "a has already been handed out, this name cannot be written again")
	// Two names handed into two fields: allowed.
	expectOK(t, bag+"class Pair {\n    l:Bag\n    r:Bag\n}\nlet a:Bag = new Bag(n: 1)\nlet b:Bag = new Bag(n: 2)\nlet p:Pair = new Pair(l: a, r: b)\nconsole.print(p)\n")
	// Text into a field position shares the block: the original name stays valid and both reads yield the same text.
	expectOK(t, "class Tag {\n    label:string\n}\nlet s:string = \"甲\"\nlet t:Tag = new Tag(label: s)\nconsole.print(s, t.label)\n")
	// A value-typed position is copied whole, so the original name stays usable.
	expectOK(t, "struct Point {\n    x:int\n}\nclass Held {\n    at:Point\n}\nlet p:Point = Point { x: 1 }\nlet h:Held = new Held(at: p)\nconsole.print(h.at.x, p.x)\n")
	// A borrow handed over by a walk cannot go into a field: the borrow diagnostic is reported, not the handover one.
	expectErr(t, bag+"class Box {\n    inner:Bag\n}\nlet cs:list<Bag> = [new Bag(n: 1)]\nfor (c:Bag in cs) {\n    let x:Box = new Box(inner: c)\n}\n", "c handed out by iteration is a read-only borrow and cannot be handed out")
	// Passing it on again after handing it over is also rejected (linearity leaves no exception).
	expectErr(t, bag+"class Box {\n    inner:Bag\n}\nlet b:Bag = new Bag(n: 1)\nlet x:Box = new Box(inner: b)\nlet xs:list<Bag> = [b]\n", "b has already been handed out, this name cannot be written again")
}

// TestFieldReadHandsOverThePosition covers the half of the field-handover rule that survives, narrowed by
// narrowed to the mutable tier, which moved only the text tier to sharing: reading a `class` mutable
// reference-typed field into a position that takes the value IS the handover and that position
// reads back empty; a look-through does not count (no new holder); a text field leaves the
// position alone on both roads. A parameter of a user-written function or method is a read-only
// borrow (the read-only-argument rule), so passing a field into one neither empties the position nor reports a
// borrow - that call adds no second holder.
func TestFieldReadHandsOverThePosition(t *testing.T) {
	const bag = "class Bag {\n    n:int\n}\nclass Hold {\n    item:Bag\n    label:string\n    count:int\n}\n"
	const made = "let h:Hold = new Hold(item: new Bag(n: 1), label: \"甲\", count: 2)\n"
	const sink = "method sink(b:Bag) {\n    console.print(b.n)\n}\n"

	// 1. Field bound to a name: that read is the handover, allowed; a later read of the emptied position is a runtime matter.
	expectOK(t, bag+made+"let picked:Bag = h.item\nconsole.print(picked.n)\n")
	// 2. Field passed to a read-only borrowed parameter: the position is untouched and no borrow diagnostic is reported.
	expectOK(t, bag+sink+made+"sink(h.item)\nconsole.print(h.item.n)\n")
	// 3. Text field passed to a user-written function: the block is shared and both places can read it.
	expectOK(t, "class Chain {\n    name:string\n    size:int\n}\nmethod sink(s:string) {\n    console.print(s)\n}\nclass Carrier {\n    head:Chain\n    tag:string\n    n:int\n\n    method pass() {\n        sink(this.tag)\n        console.print(this.tag)\n    }\n}\n")
	// 4. A value-typed field is still allowed: the read is a copy, so there is no question of who owns the position.
	expectOK(t, bag+"method count(n:int) {\n    console.print(n + 1)\n}\n"+made+"count(h.count)\n")
	// 5. Passing a field to a standard-library "read once" parameter is not rejected (the `arg` rule only covers user-written functions and methods).
	expectOK(t, bag+made+"console.print(h.label)\n")
	// 6. Returning a field to the caller: the position is handed over and allowed (the position is empty after the read, and the handed-over value has one owner).
	expectOK(t, bag+"method give():Bag {\n    return h.item\n}\n"+made+"give()\n")
	// 7. Putting it into a container position: that position takes over what was in the field.
	expectOK(t, bag+made+"let xs:list<Bag> = [h.item]\nconsole.print(length(xs))\n")
	// 8. Reading through a field does not change the position: two consecutive reads both work.
	expectOK(t, bag+made+"console.print(h.item.n, h.item.n, length(h.label))\n")
	// 9. A bare field name in a method body means `this` plus that field; same rule.
	expectOK(t, bag+"class Hold3 {\n    item:Bag\n\n    method take_out():Bag {\n        return item\n    }\n}\n")
	// 10. Fields of a borrowed object (one given by a walk) are not at its disposal: still rejected.
	expectErr(t, bag+"class Box {\n    inner:Bag\n}\nmethod sink(xs:list<Bag>) {\n}\nlet cs:list<Bag> = [new Bag(n: 1)]\nfor (one:Bag in cs) {\n    sink([one])\n}\n",
		"one handed out by iteration is a read-only borrow and cannot be handed out")
	// 11. Fields of an object held by a read-only borrowed parameter are also not at its disposal.
	expectErr(t, bag+"class Wrap {\n    held:Bag\n}\nmethod sink(w:Wrap) {\n    let out:Bag = w.held\n    console.print(out.n)\n}\nconsole.print(1)\n",
		"parameter w is a read-only borrow; its contents cannot be handed out")
}

func TestBoxingTransfers(t *testing.T) {
	src := "let c:C = new C()\nlet o:object = c as object\nconsole.print(c)\n"
	expectErr(t, src, "c has already been handed out, this name cannot be written again")
}

// TestTransferIsBranchLocal covers handover records accumulating per branch: one branch hands a value over,
// and another branch can still use the name (chained `else if` checks over boxes rely on this);
// but if both paths may hand it over, writing it again is an error. Text uses sharing, so handing it over does not invalidate it; these three cases
// all use a mutable container, with handover via the "put into a container position" path (arguments are read-only borrows, so that rule does not invalidate).
func TestTransferIsBranchLocal(t *testing.T) {
	ok := `let txt:list<int> = [7]
if (length(txt) > 0) {
    let keep:list<int> = txt
    console.print(length(keep))
} else if (length(txt) < 0) {
    let keep:list<int> = txt
    console.print(length(keep))
} else {
    let keep:list<int> = txt
    console.print(length(keep))
}
`
	expectOK(t, ok)
	later := `let txt:list<int> = [7]
if (length(txt) > 0) {
    let keep:list<int> = txt
    console.print(length(keep))
} else {
    let keep:list<int> = txt
    console.print(length(keep))
}
let bag:list<list<int>> = [txt]
`
	expectErr(t, later, "txt has already been handed out, this name cannot be written again")
	onlyOne := `let txt:list<int> = [7]
if (length(txt) > 0) {
    let keep:list<int> = txt
    console.print(length(keep))
}
let bag:list<list<int>> = [txt]
`
	// If either path hands it over, past the `if` it is "possibly gone".
	expectErr(t, onlyOne, "txt has already been handed out, this name cannot be written again")
}

// TestTransferResetsPerBinding pins that every new binding starts from "not handed over".
// The moved table is keyed by name and is not reclaimed when a scope closes, so this check stays:
// the cross-file spelling hits it first (a name in an imported routine and a local name the same).
func TestTransferResetsPerBinding(t *testing.T) {
	// Two functions each hand over their own local value: the handover table is keyed by name and is not reclaimed with the scope,
	// so the later function must not inherit the earlier one's record. Cross-file spellings hit this first.
	share := `class Bag {
    n:int
}

method first() {
    let b:Bag = new Bag(n: 1)
    let keep:list<Bag> = [b]
    console.print(length(keep))
}

method second() {
    let b:Bag = new Bag(n: 2)
    let keep:list<Bag> = [b]
    console.print(length(keep))
}

console.print(1)
`
	expectOK(t, share)
	// A genuine error must still be reported: handing over the same name a second time inside one function body.
	reuse := `class Bag {
    n:int
}

method use() {
    let b:Bag = new Bag(n: 1)
    let keep:list<Bag> = [b]
    let more:list<Bag> = [b]
    console.print(length(keep), length(more))
}

console.print(1)
`
	expectErr(t, reuse, "b has already been handed out, this name cannot be written again")
}

func TestFloatKeyRejected(t *testing.T) {
	expectErr(t, "let d:dict<float, int> = {}\n", "type float cannot be used as dict key: float keys are not allowed because NaN != NaN")
	expectErr(t, "let s:hashset<struct_bad> = {}\n", "undefined type 'struct_bad'")
}

func TestStringImmutable(t *testing.T) {
	expectErr(t, "let s:string = \"abc\"\ns[0] = 'x'\n", "cannot assign to index of immutable string")
}

func TestSwitchMustCoverEnum(t *testing.T) {
	src := "enum D { a, b, c }\nmethod f(d:D) {\n    switch (d) {\n        D.a { console.print(1) }\n        D.b { console.print(2) }\n    }\n}\n"
	expectErr(t, src, "non-exhaustive switch on enum 'D'; add missing cases or 'default'")
	expectOK(t, "enum D { a, b, c }\nmethod f(d:D) {\n    switch (d) {\n        D.a { console.print(1) }\n        D.b { console.print(2) }\n        default { console.print(3) }\n    }\n}\n")
}

func TestSwitchOnFloatRejected(t *testing.T) {
	expectErr(t, "method f(x:float) {\n    switch (x) {\n        1.0 { console.print(1) }\n        default { }\n    }\n}\n", "switch expression must have type enum, int, byte, unicode, boolean, or string")
}

func TestInterfaceImplementation(t *testing.T) {
	missing := "interface A {\n    method add(v:float):float\n}\nclass C base A {\n    f:float\n}\n"
	expectErr(t, missing, "type 'C' does not implement interface 'A': missing method 'add'")
	nameMismatch := "interface A {\n    method add(v:float):float\n}\nclass C base A {\n    f:float\n    method add(w:float):float { return w }\n}\n"
	expectErr(t, nameMismatch, "method 'C.add' parameter 1 must be named 'v'")
	// Omitting `method` inside an interface is a syntax-level error.
	expectParseErr(t, "interface A {\n    add(v:float):float\n}\n")
}

func TestStructCannotImplementMethods(t *testing.T) {
	src := "interface A {\n    method add(v:float):float\n}\nstruct S base A {\n    f:float\n}\n"
	expectErr(t, src, "struct 'S' cannot implement interface 'A' because structs cannot have methods")
}

func TestNoOverload(t *testing.T) {
	expectErr(t, "method f(a:int) {\n}\nmethod f(b:int) {\n}\n", "redefinition of function 'f'")
}

func TestEnumNoDuplicateValue(t *testing.T) {
	expectErr(t, "enum D { a = 5, b = 5 }\n", "enum member 'b' has the same value as 'a' (5)")
}

func TestClassOneNamespace(t *testing.T) {
	expectErr(t, "class C {\n    x:int\n    method x():int { return 1 }\n}\n", "duplicate member 'x' (previously declared at line 2)")
}

func TestInterfaceNameNotUsableAsType(t *testing.T) {
	expectErr(t, "interface A {\n    f:int\n}\nlet x:A = new C()\n", "interface 'A' cannot be used as a concrete value or variable type")
	expectErr(t, "interface A {\n    f:int\n}\nlet box:list<A> = []\n", "interface 'A' cannot be used as a concrete value or variable type")
}

func TestReservedNames(t *testing.T) {
	expectErr(t, "method length(n:int):int { return n }\n", "'length' is a built-in name and cannot be used as an identifier")
	expectErr(t, "method for(a:int) { }\n", "'for' is a keyword and cannot be used as an identifier")
}

func TestStdGroupAndMembers(t *testing.T) {
	expectErr(t, "console.printx(1)\n", "module console has no member printx")
	expectErr(t, "let n:int = length()\n", "length takes 1 argument(s), got 0")
	expectErr(t, "let s:string = \"abc\"\nconsole.print(s.to_int())\n", "string has no member to_int")
	expectOK(t, "let s:string = \"abc\"\nconsole.print(s.trim(), length(s), text.to_int(\"12\"))\n")
}

// TestThrowAndExitCodeRanges covers the two exit-code ranges: 0-9999 belong to the program, 10000 and above to the language itself.
// `exit (0, "…")` is a new path opened by this rule - leave a message and then exit normally; previously 0 was rejected as "too small, might be built-in".
func TestThrowAndExitCodeRanges(t *testing.T) {
	expectOK(t, "exit (0, \"跑完了\")\n")
	expectOK(t, "method f() {\n    throw (7, \"程序自己的号\")\n}\n")
	expectOK(t, "method f() {\n    throw (9999, \"区间的上界\")\n}\n")
	expectErr(t, "method f() {\n    throw (10000, \"混进内建段\")\n}\n", "throw codes must be between 0 and 9999, 10000 is in the language-reserved range (10000 and above)")
	expectErr(t, "exit (10000, \"混进内建段\")\n", "exit codes must be between 0 and 9999, 10000 is in the language-reserved range (10000 and above)")
	// The checker cannot know a variable's value, so only literals are checked.
	expectOK(t, "let k:int = 20000\nmethod f() {\n    throw (k, \"来自变量的码不追值\")\n}\n")
	expectParseErr(t, "method f() {\n    throw (100)\n}\n")
}

func TestAsAndIs(t *testing.T) {
	expectErr(t, "let o:object = 1 as object\nlet s:string = o as string\n", "as cannot convert between text and non-text; use number.to_string to produce text and text.to_int to parse a number")
	expectErr(t, "let n:int = 3\nlet b:boolean = n is int\n", "is only tests values in reference storage; int does not need this test")
	expectErr(t, "class C {\n    f:int\n}\nlet c:C = new C()\nlet b:boolean = c is class_D\n", "undefined type 'class_D'")
	expectOK(t, "class C {\n    f:int\n}\nlet o:object = new C(f: 1) as object\nlet b:boolean = o is C\n")
}

func TestNewOnlyOnClass(t *testing.T) {
	expectErr(t, "struct P {\n    x:int\n}\nlet p:P = new P()\n", "new is only for classes, got P of kind struct")
	expectOK(t, "class C {\n    a:int\n    b:int\n    s:string\n}\nlet c:C = new C(a: 1)\nconsole.print(c.a, c.b)\n")
	expectErr(t, "class C {\n    a:int\n}\nlet c:C = new C(a: 1, a: 2)\n", "duplicate field 'a'")
	expectErr(t, "class C {\n    a:int\n}\nlet c:C = new C(z: 1)\n", "type C has no field z")
}

func TestBreakOutsideLoop(t *testing.T) {
	expectErr(t, "method f() {\n    break\n}\n", "'break' is only allowed inside a loop")
}

func TestArgsOnlyEntryTopLevel(t *testing.T) {
	expectErr(t, "method f() {\n    console.print(args[0])\n}\n", "'args' is only allowed at the top level of the entry file")
	expectOK(t, "if (length(args) > 0) {\n    console.print(args[0])\n}\n")
}

func TestUnreachableNameAndBadCall(t *testing.T) {
	expectErr(t, "console.print(nope)\n", "undefined name 'nope'")
	expectErr(t, "let n:int = 1\nn(2)\n", "undefined function 'n'")
}

// Cross-file: export / unused import / mutual references.
func twoFiles(t *testing.T, a, b string) []Error {
	t.Helper()
	return Run(&Program{
		Files: []*ast.File{mustFile(t, "a.nf", a), mustFile(t, "b.nf", b)},
		Entry: "a.nf",
	})
}

func TestImportExport(t *testing.T) {
	ok := twoFiles(t,
		"import { helper } from \"./b.nf\"\nconsole.print(helper(1))\n",
		"export method helper(n:int):int { return n }\n")
	if len(ok) > 0 {
		t.Fatalf("该有的没有：%v", msgs(ok))
	}
	errs := twoFiles(t,
		"import { helper } from \"./b.nf\"\n",
		"export method helper(n:int):int { return n }\n")
	if !strings.Contains(msgs(errs)[0], "unused") {
		t.Fatalf("未用的 import 该报错：%v", msgs(errs))
	}
	errs = twoFiles(t,
		"import { helper } from \"./b.nf\"\nconsole.print(helper(1))\n",
		"method helper(n:int):int { return n }\n")
	if !strings.Contains(strings.Join(msgs(errs), "|"), "does not export") {
		t.Fatalf("没 export 的名字不该拿得到：%v", msgs(errs))
	}
}

func TestImportCycle(t *testing.T) {
	errs := twoFiles(t,
		"import { b1 } from \"./b.nf\"\nconsole.print(b1())\n",
		"import { a1 } from \"./a.nf\"\nexport method b1():int { return a1() }\n")
	if !strings.Contains(strings.Join(msgs(errs), "|"), "circular import") {
		t.Fatalf("互引该被拦下：%v", msgs(errs))
	}
}

func TestNestedContainersAndShift(t *testing.T) {
	expectOK(t, "let rows:list<dict<string, int>> = []\nlet n:int = 1 << 3\n")
	expectErr(t, "let n:int = 1 << 70\n", "shift count must be between 0 and 63, got 70")
}

// TestShiftAmountOnlyByte covers: the shift amount is recognised only as `byte`, not `int`.
// A literal is an exception - in a byte position it is treated as byte, so `1 << 4` passes,
// while out-of-range literal constants such as `1 << 70` are reported at compile time, and out-of-range computed amounts are left to a runtime throw of code 10021 (tested in `internal/lower`).
func TestShiftAmountOnlyByte(t *testing.T) {
	expectOK(t, "let s:byte = 3\nlet n:int = 1 << s\nlet m:int = 1 >> s\n")
	expectOK(t, "let n:int = 1 << 4\nlet b:byte = 3\nlet m:int = b << 2\n")
	expectErr(t, "let s:int = 3\nlet n:int = 1 << s\n", "shift count must be a byte or an integer from 0 to 255, got int")
	// When the left operand is byte, the only positions that can be shifted are 0-7.
	expectErr(t, "let b:byte = 3\nlet n:int = b << 8\n", "shift count must be between 0 and 7, got 8")
	// On the literal side, going outside 0-255 is also reported at compile time.
	expectErr(t, "let n:int = 1 << 300\n", "shift count must be between 0 and 63, got 300")
	expectErr(t, "let f:float = 1.5\nlet n:int = 1 << f\n", "shift count must be a byte or an integer from 0 to 255, got float")
}

// expectParseErr requires the source to be rejected at the syntax level (bracket-shape cases belong here).
func expectParseErr(t *testing.T, src string) {
	t.Helper()
	toks, err := lexer.Lex(src)
	if err != nil {
		return
	}
	if _, err := parser.Parse("t.nf", toks); err == nil {
		t.Fatalf("这段源码该在语法层就被拒：%s", src)
	}
}

func TestSwitchLabelsMustBeConstant(t *testing.T) {
	expectErr(t, "method f(n:int, lo:int) {\n    switch (n) {\n        lo { console.print(1) }\n        default { }\n    }\n}\n", "switch case label must be a literal, const, or enum member")
	expectOK(t, "const lo:int = 3\nmethod f(n:int) {\n    switch (n) {\n        lo { console.print(1) }\n        default { }\n    }\n}\n")
}

func TestLocalNamesMustNotBeReserved(t *testing.T) {
	expectErr(t, "method f() {\n    let list:int = 1\n}\n", "'list' is a built-in name and cannot be used as an identifier")
	// `shared` is a keyword that used to be missing from the lexer table, so `let shared:int = 1` once passed.
	expectErr(t, "let shared:int = 1\nconsole.print(shared)\n", "'shared' is a keyword and cannot be used as an identifier")
}

// TestCalendarIsBuiltinName covers the type name `Calendar`: it is a compiler-generated type name - usable as a type,
// but not as any other name, and a same-named type cannot be defined in a file.
func TestCalendarIsBuiltinName(t *testing.T) {
	expectOK(t, "let c:Calendar = time.calendar(0)\nconsole.print(c.year, c.weekday)\n")
	expectErr(t, "let Calendar:int = 1\n", "'Calendar' is a built-in name and cannot be used as an identifier")
	expectErr(t, "struct Calendar {\n    x:int\n}\n", "'Calendar' is already defined")
}

func TestReturnCannotBeInterface(t *testing.T) {
	expectErr(t, "interface A {\n    f:int\n}\nmethod g():A {\n    return 1\n}\n", "interface 'A' cannot be used as a concrete value or variable type")
}

func TestEnumCannotDoArithmetic(t *testing.T) {
	expectErr(t, "enum D { a, b }\nmethod f(d:D):D {\n    return d + d\n}\n", "operator + cannot be applied to D")
}

// `enum` only has one-way conversion - `as int` yields its number; the reverse is not recognised.
func TestEnumAsIntIsOneWay(t *testing.T) {
	expectOK(t, "enum Err { bad_path = 100 }\nthrow (Err.bad_path as int, \"路径不对\")\n")
	expectErr(t, "enum D { a, b }\nmethod f():D {\n    return 1 as D\n}\n", "cannot convert int to D with as")
}

// A whole container or a box can go into `console.print` - once the runtime printer (runtime type descriptor table + recognition cycle)
// works, the checker should no longer reject it. The printed shape is covered by end-to-end tests in internal/lower; here we only cover acceptance.
func TestConsolePrintTakesContainers(t *testing.T) {
	expectOK(t, "let items:list<int> = [1]\nconsole.print(items)\n")
	expectOK(t, "let d:dict<string, int> = {}\nconsole.print(d)\n")
	expectOK(t, "let s:hashset<int> = {1}\nconsole.print(s)\n")
	expectOK(t, "let o:object = 1 as object\nconsole.print(o)\n")
	expectOK(t, "let items:list<int> = [1]\nconsole.print(length(items), items[0])\n")
}

func TestAssignmentNotExpression(t *testing.T) {
	expectParseErr(t, "let a:int = 1\nlet b:int = (a = 2)\n")
}

func TestFunctionValueRejected(t *testing.T) {
	expectErr(t, "method f(a:int) {\n}\nmethod g() {\n    let h:auto = f\n}\n", "undefined type 'auto'")
	expectErr(t, "method f(a:int) { }\nmethod g() {\n    let x:int = f\n}\n", "f is a function name and cannot be used as a value")
}

func TestThrowExitAreStatements(t *testing.T) {
	expectParseErr(t, "let x:int = throw (100, \"a\")\n")
	expectParseErr(t, "method f(a:int) { }\nmethod g() {\n    f(exit (100, \"a\"))\n}\n")
	expectOK(t, "method f() {\n    throw (100, \"a\")\n}\n")
}

func TestImportedFileTopLevelRuns(t *testing.T) {
	// The top level of every file is run, so a top-level `let` in a non-entry file is legal.
	errs := twoFiles(t,
		"import { twice } from \"./b.nf\"\nconsole.print(twice(3))\n",
		"export method twice(n:int):int {\n    return n * 2\n}\nlet factor:int = 2\n")
	if len(errs) > 0 {
		t.Fatalf("非入口文件顶层的 let 不该报错：%v", msgs(errs))
	}
}

func TestLoopBodyCheckedTwice(t *testing.T) {
	// The first iteration hands b over, and the second uses it at the start: this requires checking the loop body twice.
	// Handover goes through the "put into a container position" path (arguments are read-only borrows, so that rule does not invalidate).
	const bag = "class Bag {\n    n:int\n}\n"
	expectErr(t, bag+"let items:list<Bag> = [new Bag(n: 1)]\nfor (b:Bag in items) {\n    let keep:list<Bag> = [b]\n    let more:list<Bag> = [b]\n    console.print(length(keep), length(more))\n}\n",
		"b handed out by iteration is a read-only borrow and cannot be handed out")
	expectErr(t, bag+"let b:Bag = new Bag(n: 1)\nfor (i:int from 0 until 2) {\n    let keep:list<Bag> = [b]\n    let more:list<Bag> = [b]\n    console.print(length(keep), length(more))\n}\n", "b has already been handed out, this name cannot be written again")
	// Text uses sharing: passing it into a parameter does not invalidate the name, so two uses in one iteration and a read in the next are fine.
	expectOK(t, "method eat(s:string) {\n}\nlet items:list<string> = [\"a\"]\nfor (i:int from 0 until 2) {\n    let s:string = items[0]\n    eat(s)\n    console.print(s)\n}\n")
	// A read-only borrowed parameter passed into another read-only borrowed parameter: neither side takes over, so it is allowed.
	expectOK(t, bag+"method eat(b:Bag) {\n    console.print(b.n)\n}\nmethod hold(b:Bag) {\n    eat(b)\n}\nlet items:list<Bag> = [new Bag(n: 1)]\nfor (b:Bag in items) {\n    eat(b)\n    eat(b)\n}\n")
}

func TestSharedGlobals(t *testing.T) {
	// Using `export shared` in place is legal and emits a deprecation warning.
	ok := twoFiles(t,
		"import { bag } from \"./b.nf\"\nbag.add(\"书包\")\nconsole.print(length(bag), bag[0])\n",
		"export shared bag:list<string> = []\n")
	if len(ok) > 0 {
		t.Fatalf("shared 就地用不该报错：%v", msgs(ok))
	}
	prog := &Program{Files: []*ast.File{mustFile(t, "t.nf", "export shared bag:list<string> = []\nbag.add(\"甲\")\n")}, Entry: "t.nf"}
	errs, facts := RunWithFacts(prog, true)
	if len(errs) > 0 {
		t.Fatalf("shared 就地用不该报错：%v", msgs(errs))
	}
	if len(facts.Warnings) == 0 || !strings.Contains(facts.Warnings[0].Msg, "deprecated") {
		t.Fatalf("expected deprecation warning for export shared, got %+v", facts.Warnings)
	}
	// It cannot be passed as an argument.
	errs = twoFiles(t,
		"import { eat } from \"./b.nf\"\nlet xs:list<string> = []\n",
		"export method eat(s:list<string>) { }\nexport shared bag:list<string> = []\n")
	_ = errs
	errs = twoFiles(t,
		"import { bag, eat } from \"./b.nf\"\neat(bag)\n",
		"export method eat(s:list<string>) { }\nexport shared bag:list<string> = []\n")
	if !strings.Contains(strings.Join(msgs(errs), "|"), "can only be used in place") {
		t.Fatalf("shared 当参数该被拦：%v", msgs(errs))
	}
}

func TestTopLevelLetCannotBeExported(t *testing.T) {
	expectErr(t, "export let count:int = 0\nconsole.print(count)\n", "cannot export top-level 'let'; use 'export shared' for shared mutable state")
	expectOK(t, "export const LIMIT:int = 100\nconsole.print(LIMIT)\n")
	expectOK(t, "export const HOST:string = \"127.0.0.1\"\nconsole.print(HOST)\n")
}

func TestSharedMustPairWithExport(t *testing.T) {
	expectParseErr(t, "shared bag:list<int> = []\n")
}

func TestUnusedImportPointsAtItsOwnLine(t *testing.T) {
	errs := twoFiles(t,
		"console.print(\"先看这行\")\nconsole.print(1 + 1)\nimport { h } from \"./b.nf\"\n",
		"export method h():int { return 1 }\n")
	if len(errs) != 1 {
		t.Fatalf("该只报一条：%v", msgs(errs))
	}
	if errs[0].Line != 3 || !strings.Contains(errs[0].Msg, "unused") {
		t.Fatalf("报错该指到 import 那一行： %+v", errs[0])
	}
}

func TestNullableRefsAcceptNull(t *testing.T) {
	expectOK(t, `class C {
    f:int
}
let s:string = null
let xs:list<int> = null
let d:dict<string, int> = null
let c:C = null
`)
	expectErr(t, "let n:int = null\n", "expected int, got null; types do not convert automatically")
}

func TestTopLevelMoveFlowsInWrittenOrder(t *testing.T) {
	expectErr(t, `class Box {
    n:int
}
let p:Box = new Box(n: 1)
let q:Box = p
console.print(q.n)
console.print(p.n)
`, "p has already been handed out, this name cannot be written again")
	// Used before, declared later: at the line being checked nothing has been handed over yet, so no error (checking follows source order).
	expectOK(t, `class Box {
    n:int
}
let p:Box = new Box(n: 1)
console.print(p.n)
let q:Box = p
`)
}

func TestTopLevelNamesAreCollectedFirst(t *testing.T) {
	// A function body may use a top-level name declared further down.
	expectOK(t, `method show() {
    console.print(noun)
}

let noun:string = "书包"
`)
	// Names are gathered first, so a collision between a parameter and a top-level name no longer depends on the line where it is written.
	expectErr(t, `method tally(width:int) {
    console.print(width)
}

const width:int = 20
`, "'width' shadows an outer declaration")
	// A `let` inside a top-level block does not count as one of the gathered names, so the duplicate-name error is still reported.
	expectErr(t, `let x:int = 1

if (x > 0) {
    let x:int = 2
}
`, "'x' shadows an outer declaration")
}

func TestNullOnlyComparesWithRefs(t *testing.T) {
	expectOK(t, `let s:string = null
console.print(s == null, s != null)
`)
	expectErr(t, "console.print(null == 1)\n", "null can only be compared with a reference type, got int")
	expectErr(t, "let n:int = 1\nconsole.print(n > null)\n", "null can only be compared with == or !=, not ordered")
}

func TestFloatCanCompareButNotBeAKey(t *testing.T) {
	// `float` follows IEEE semantics completely, so ordering is always meaningful (NaN comparisons are false); only its use as a hash key is rejected.
	expectOK(t, `method near(a:float, b:float):boolean {
    if (a < b) {
        return a + 1.0 <= b
    }
    return a >= b
}

console.print(near(1.0, 2.0))
`)
	expectErr(t, "let d:dict<float, int> = {}\nd[1.5] = 1\n", "type float cannot be used as dict key: float keys are not allowed because NaN != NaN")
}

func TestExhaustiveSwitchCountsAsReturn(t *testing.T) {
	expectOK(t, `enum D { a, b, c }
method name(d:D):string {
    switch (d) {
        D.a { return "甲" }
        D.b { return "乙" }
        D.c { return "丙" }
    }
}
`)
	expectOK(t, `method yes(b:boolean):int {
    switch (b) {
        true { return 1 }
        false { return 0 }
    }
}
`)
	expectErr(t, `enum D { a, b, c }
method name(d:D):string {
    switch (d) {
        D.a { return "甲" }
        D.b { return "乙" }
    }
}
`, "missing return in 'name' (expected string)")
}

// The rule "returning a reference-type value is also a handover": the checker used to only type-check,
// so the original name stayed writable after handover - a missed implementation.
// The two cases must be read together for full coverage: reference types are handed over, value types are only copied whole and the name stays usable.
func TestReturnTransfersReferenceOnly(t *testing.T) {
	// Value types (including struct): what is handed over is that copy; p remains an owner.
	expectOK(t, "struct P {\n x:int\n}\nmethod f():int {\n let p:P = P { x: 3 }\n if (p.x > 0) {\n let q:P = p\n return q.x\n }\n return p.x\n}\n")
	// Reference type: handing over one name twice is an error the second time.
	expectErr(t, "class Bag {\n n:int\n}\nmethod pick(flag:boolean):Bag {\n let b:Bag = new Bag(n: 1)\n if (flag) {\n return b\n }\n return b\n}\n", "b has already been handed out, this name cannot be written again")
	// It stays usable before the handover: rejecting it here would mean the record was made too early.
	expectOK(t, "class Bag {\n n:int\n}\nmethod mk():Bag {\n let b:Bag = new Bag(n: 1)\n console.print(b.n)\n return b\n}\n")
	// Same for containers: handing over a list means the original name is no longer an owner.
	expectErr(t, "method f(flag:boolean):list<int> {\n let xs:list<int> = [1]\n if (flag) {\n return xs\n }\n return xs\n}\n", "xs has already been handed out, this name cannot be written again")
}

// TestBareNullRefusedAtArgument covers: a bare `null` cannot be an argument.
//
// The printer relies on the runtime runtime type descriptor table; `null` is not a type and carries no shape at that position - guessing whether it is an empty handle,
// empty text or empty container is ambiguous. This used to be reported only at machine-code generation ("cannot print null: no runtime routine"),
// turning a language rule into a missing feature; it is now rejected at the argument position.
// Three cases remain allowed: a typed null handle can be printed (the position has a shape), `x == null` can be tested, and passing null into a
// typed parameter position works (`f(null)` with `f` taking `string` gets its shape from that position).
func TestBareNullRefusedAtArgument(t *testing.T) {
	const want = "a bare null cannot be passed as an argument: null has no type and the parameter has no declared type. test for null with x == null; to print a null handle, give it a type first (let none: Bag = null)"
	expectErr(t, "console.print(null)\n", want)
	expectErr(t, "console.print(\"甲\", null)\n", want)
	expectErr(t, "let xs:list<int> = [1]\nconsole.print(xs, null)\n", want)
	expectErr(t, "let s:string = number.to_string(null)\nconsole.print(s)\n", want)
	expectErr(t, "console.print(length(null))\n", want)
	expectErr(t, "console.print(math.absolute_value(null))\n", want)
	// A typed null handle: that position has a shape, so printing null still works.
	expectOK(t, "class Bag {\n    n:int\n}\nlet none:Bag = null\nconsole.print(none, none == null)\n")
	// Null testing is precisely the path this rule is meant to leave open.
	expectOK(t, "class Bag {\n    n:int\n}\nlet b:Bag = new Bag(n: 1)\nif (b != null) {\n    console.print(b.n)\n}\n")
	// Passing null into a typed parameter position is a separate matter: the position carries its own shape.
	expectOK(t, "method f(s:string) {\n}\nf(null)\n")
}

// TestContainerCannotBeBoxed covers: a box holds only class, struct and value types,
// and a WHOLE container cannot go in - and this must be reported during checking; previously the front end allowed it and the backend reported it
// ("boxing list<int>: not implemented yet"), turning a language rule into a missing backend feature.
// Unpacking would have to recognise the angle-bracket layer; a single shape-table number is not enough, so this is a design choice, not a gap.
// Three cases still pass: inserting elements one by one, boxing a class handle, and boxing a struct.
func TestContainerCannotBeBoxed(t *testing.T) {
	expectErr(t, "let l:list<int> = [1]\nlet o:object = l as object\nconsole.print(o)\n", "cannot box list<int>: a box holds class, struct, or value types; store each value separately")
	expectErr(t, "let d:dict<string, int> = {}\nlet o:object = d as object\nconsole.print(o)\n", "cannot box dict<string, int>: a box holds class, struct, or value types; store each value separately")
	expectErr(t, "let s:hashset<int> = {1}\nlet o:object = s as object\nconsole.print(o)\n", "cannot box hashset<int>: a box holds class, struct, or value types; store each value separately")
	// Putting an element from inside into a box is a different matter: that position has a shape.
	expectOK(t, "let l:list<int> = [1]\nlet o:object = l[0] as object\nconsole.print(o)\n")
	expectOK(t, "class Bag {\n    n:int\n}\nlet o:object = new Bag(n: 1) as object\nconsole.print(o)\n")
	expectOK(t, "struct Dot {\n    x:int\n}\nlet d:Dot = Dot { x: 1 }\nlet o:object = d as object\nconsole.print(o)\n")
}

// TestJsonCannotBeBoxed covers the other half: Json is in the same category as the three containers - it cannot be boxed,
// unpacked from a box, or asked about with `is`. These three used to pass checking and were reported at code generation as
// "Json's type tag not laid out" (`nf ir` broke on the same path), and are now rejected during checking.
func TestJsonCannotBeBoxed(t *testing.T) {
	expectErr(t, "let o:object = json.parse(\"1\") as object\nconsole.print(o)\n", "cannot box Json: a box holds class, struct, or value types; store each value separately")
	expectErr(t, "let j:Json = json.parse(\"1\")\nlet o:object = j as object\nconsole.print(o)\n", "cannot box Json: a box holds class, struct, or value types; store each value separately")
	expectErr(t, "let o:object = 5 as object\nlet j:Json = o as Json\nconsole.print(j)\n", "a box cannot contain Json: it cannot be boxed or unboxed")
	expectErr(t, "let o:object = 5 as object\nlet xs:list<int> = o as list<int>\nconsole.print(xs)\n", "a box cannot contain list<int>: it cannot be boxed or unboxed")
	expectErr(t, "let j:Json = json.parse(\"1\")\nconsole.print(j is Json)\n", "the right operand of is must be a type that can be stored in a box")
	// What should pass still passes: Json stays in names and return values and can be printed; what is unpacked from a box is a boxable category.
	expectOK(t, "let j:Json = json.parse(\"1\")\nconsole.print(j)\n")
	expectOK(t, "method f():Json {\n    return json.parse(\"3\")\n}\nconsole.print(f())\n")
	expectOK(t, "let o:object = 5 as object\nconsole.print(o as int)\n")
}

// TestBoxTwiceRefused covers: a value already in a box need not be boxed again.
// Previously `o as object` (with `o` already typed `object`) passed checking and failed at code generation with
// "box-to-box is not emitted in this version" - a meaningless spelling presented as unfinished work.
// Boxing once still passes, as does unboxing (`object` to a named type); whether the result is correct is covered by another test (code 10011).
func TestBoxTwiceRefused(t *testing.T) {
	const pre = "class Bag {\n    n:int\n}\nlet o:object = new Bag(n: 1) as object\n"
	expectErr(t, pre+"let p:object = o as object\nconsole.print(p)\n", "object is already boxed and does not need boxing again")
	expectOK(t, pre+"console.print(o)\n")
	expectOK(t, "class Bag {\n    n:int\n}\nlet o:object = new Bag(n: 1) as object\nlet b:Bag = o as Bag\nconsole.print(b.n)\n")
}

// TestToStringRefusesText covers the checker side: `number.to_string` does not accept text,
// because text is already text and accepting it would only add a copy. This used to be reported at code generation.
// The other kinds still pass (`unicode` and `enum` return their number, not their name).
func TestToStringRefusesText(t *testing.T) {
	expectErr(t, "console.print(number.to_string(\"甲\"))\n", "number.to_string does not accept string: text is already text and would only be copied")
	expectErr(t, "let s:string = \"12\"\nlet t:string = number.to_string(s)\nconsole.print(t)\n", "number.to_string does not accept string: text is already text and would only be copied")
	expectOK(t, "console.print(number.to_string(1), number.to_string(1.5), number.to_string(true))\n")
	expectOK(t, "console.print(number.to_string(97 as unicode), number.to_string(1 as byte))\n")
	expectOK(t, "enum E { a = 0 }\nconsole.print(number.to_string(E.a))\n")
	expectOK(t, "let l:list<int> = [1]\nconsole.print(number.to_string(l))\n")
}

// TestOrderingRefusesUnorderedTypes covers: the four ordering operators apply only to
// `int`, `float`, `byte`, `unicode` and `string`. Previously reference types, containers, `enum`
// and `boolean` passed checking and the comparison actually used handle addresses - two `new Box()` values gave `x < y == true`
// and `x >= y == false`, with order following allocation; `enum` and `boolean` have no order at all.
// The two equality operators are unaffected.
func TestOrderingRefusesUnorderedTypes(t *testing.T) {
	const classPre = "class Box {\n    n:int\n}\nlet x:Box = new Box(n: 1)\nlet y:Box = new Box(n: 2)\n"
	expectErr(t, classPre+"console.print(x < y)\n", "operator < cannot be applied to Box; ordering is only defined for int, float, byte, unicode and string")
	expectErr(t, classPre+"console.print(x >= y)\n", "operator >= cannot be applied to Box; ordering is only defined for int, float, byte, unicode and string")
	expectOK(t, classPre+"console.print(x == y, x != y)\n")

	const objPre = "let o:object = 7 as object\nlet p:object = 8 as object\n"
	expectErr(t, objPre+"console.print(o < p)\n", "operator < cannot be applied to object; ordering is only defined for int, float, byte, unicode and string")
	expectOK(t, objPre+"console.print(o == p)\n")

	expectErr(t, "let a:list<int> = [1, 2]\nlet b:list<int> = [3]\nconsole.print(a < b)\n", "operator < cannot be applied to list<int>; ordering is only defined for int, float, byte, unicode and string")
	expectErr(t, "let a:hashset<int> = {1}\nlet b:hashset<int> = {2}\nconsole.print(a > b)\n", "operator > cannot be applied to hashset<int>; ordering is only defined for int, float, byte, unicode and string")
	expectErr(t, "let a:dict<int, int> = {1: 2}\nlet b:dict<int, int> = {3: 4}\nconsole.print(a <= b)\n", "operator <= cannot be applied to dict<int, int>; ordering is only defined for int, float, byte, unicode and string")
	expectErr(t, "enum D { a = 1, b = 2 }\nconsole.print(D.a < D.b)\n", "operator < cannot be applied to D; ordering is only defined for int, float, byte, unicode and string")
	expectOK(t, "enum D { a = 1, b = 2 }\nconsole.print(D.a == D.b, D.a as int)\n")
	expectErr(t, "console.print(true < false)\n", "operator < cannot be applied to boolean; ordering is only defined for int, float, byte, unicode and string")
	expectOK(t, "console.print(true == false)\n")

	// Those five types remain comparable.
	expectOK(t, "console.print(1 < 2, 1.5 <= 2.5)\n")
	expectOK(t, "let a:byte = 1\nlet b:byte = 2\nconsole.print(a < b)\n")
	expectOK(t, "let a:unicode = '甲'\nlet b:unicode = '乙'\nconsole.print(a < b)\n")
	expectOK(t, "console.print(\"abc\" < \"abd\")\n")
}

// TestArithmeticRefusesText covers: text takes part only in `+`.
// Previously these four passed checking and the backend did arithmetic on the text handle - in practice `-` and `*` segfaulted nf.exe (exit 139),
// `/` threw 10092 at runtime, and `%` printed `"abc" % "de"` as `abc`.
func TestArithmeticRefusesText(t *testing.T) {
	const pre = "let a:string = \"abc\"\nlet b:string = \"de\"\n"
	expectErr(t, pre+"console.print(a - b)\n", "operator - cannot be applied to string")
	expectErr(t, pre+"console.print(a * b)\n", "operator * cannot be applied to string")
	expectErr(t, pre+"console.print(a / b)\n", "operator / cannot be applied to string")
	expectErr(t, pre+"console.print(a % b)\n", "operator % cannot be applied to string")
	expectOK(t, pre+"console.print(a + b)\n")
}

// TestUnusualOperatorMessages covers two reworded diagnostics: the increment/decrement message used to print an extra leading `%`
// (Go format strings treat `%%` as a literal percent), and the unary minus message listed `byte` among the usable types even though it follows a different rule.
func TestUnusualOperatorMessages(t *testing.T) {
	expectErr(t, "let s:string = \"a\"\ns++\n", "increment/decrement requires int, float, or byte, got string")
	expectErr(t, "console.print(-\"a\")\n", "unary minus is only supported for int and float, got string")
	expectErr(t, "let b:byte = 3\nconsole.print(-b)\n", "byte is an unsigned 0-255 value; convert to int before negating")
}
