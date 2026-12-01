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
	expectErr(t, "let b:byte = 200\nlet n:int = b + 1\n", "both sides of + must be the same type: byte and int")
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
	const refuse = "the o handed over by the walk is a read-only borrow; the things inside cannot be handed out"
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
		"the one read out is a read-only borrow; it cannot be received into a name, written into a field, or handed to the caller: positions that can be plucked out use remove_at, d.take, or j.take to pluck them out")
}

func TestConstOnlyValueType(t *testing.T) {
	expectErr(t, "const items:list<int> = []\n", "const can only pair with value types, here it is list<int>")
	expectOK(t, "const limit:int = 100\n")
	// Text is immutable, and no second holder can change it, so it can be a constant: nine out of
	// ten constants in scripts are strings.
	expectOK(t, "const name:string = \"nef\"\nconsole.print(name)\n")
}

func TestStructLiteralMustBeComplete(t *testing.T) {
	src := "struct Point {\n    x:int\n    y:int\n}\nlet p:Point = Point { x: 1 }\n"
	expectErr(t, src, "the field y of Point was not given a value: a literal must list all fields")
	expectErr(t, "struct Point {\n    x:int\n}\nlet p:Point = Point { z: 1 }\n", "Point 里没有字段 z")
}

func TestShadowingRejected(t *testing.T) {
	src := "method f(x:int):int {\n    let x:int = 2\n    return x\n}\n"
	expectErr(t, src, "x 与外层的名字重名：不做内层顶掉外层")
}

func TestMissingReturn(t *testing.T) {
	src := "method pick(x:int):int {\n    if (x > 0) {\n        return x\n    }\n}\n"
	expectErr(t, src, "pick 标了返回类型 int，但有一条路没 return")
	expectOK(t, "method pick(x:int):int {\n    if (x > 0) {\n        return x\n    }\n    return 0\n}\n")
}

func TestTransferOnCallAndReuse(t *testing.T) {
	// 实参一律是只读借用，所以交进自己写的函数之后原来那个名字照旧能用——
	// 文本与可变的那一种在这一处同一件事。
	expectOK(t, "method eat(s:string) {\n}\nlet txt:string = \"喂\"\neat(txt)\neat(txt)\nconsole.print(txt)\n")
	expectOK(t, "method eat(xs:list<int>) {\n}\nlet txt:list<int> = [7]\neat(txt)\neat(txt)\nconsole.print(length(txt))\n")
	// 交出的那五处里剩下的那几处仍然作废：接给一个名字之后原来那个名字不能再写
	expectErr(t, "method eat(xs:list<int>) {\n}\nlet txt:list<int> = [7]\nlet keep:list<int> = txt\neat(txt)\n", "txt 已经交出去了，这个名字不能再写")
}

func TestLoopBorrowCannotEscape(t *testing.T) {
	// 遍历借来的文本接得住：收到名字里只是多一个读它的位置
	expectOK(t, "let items:list<string> = [\"a\"]\nfor (s:string in items) {\n    let keep:string = s\n    console.print(keep, s)\n}\n")
	// 可变的那一种照旧拒：那一块还有别人拿着，两个持有者就要归还两次
	expectErr(t, "class Bag {\n    n:int\n}\nlet items:list<Bag> = [new Bag(n: 1)]\nfor (s:Bag in items) {\n    let keep:Bag = s\n}\n", "遍历交出的 s 是只读借用，不能交出去")
}

// consumedOf 查一份记录：这个名称把值交出去过，而每一处交进去的位置是不是都没带走。
// 后端据此决定调用方那个位置还要不要还（Facts.Consumed）。
func consumedOf(t *testing.T, src, name string) bool {
	t.Helper()
	errs, facts := RunWithFacts(&Program{Files: []*ast.File{mustFile(t, "t.nf", src)}, Entry: "t.nf"}, true)
	if len(errs) > 0 {
		t.Fatalf("%s 这一段不该报错：%v", name, msgs(errs))
	}
	for node := range facts.Moved {
		if d, ok := node.(*ast.Decl); ok && d.NameText == name {
			return facts.Consumed[node]
		}
	}
	t.Fatalf("%s 没记进交出记录（Moved）", name)
	return false
}

// TestConsumedLedger 覆盖交出记录的另一半：**交出过不等于不需要还**。
// 实参一律改成只读借用之后自己写的函数那一个参数是只读借用，交进去的名字根本不记交出，所以这一本账
// 只剩两处交接出：四种系统句柄与被起的那一支函数那一个参数。
// 那两处**收方一定接手**：句柄由被调方那一个位置关，交进线程的那一份由那一条线程跑到尽头归还。
// 所以调用方那一个名字一律不再登记持有者——多留是泄漏，关错或拆错是把别人还在用的那一样东西弄坏。
//
// en: TestConsumedLedger covers the other half of the handover ledger: given away is not the same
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

// TestReceiverIsReadOnlyBorrow 覆盖：方法接收者是只读借用。
// 能读、能就地改这个对象、能连着调、能顺着装箱拆箱读、能交进另一个只读借用的位置；
// 把它交出去——`return this`、装进盒子再收进一个名字、交进要拿走的那一个位置——都在编译期拒绝。
//
// en: TestReceiverIsReadOnlyBorrow covers the receiver being a read-only borrow. It may read,
// modify the object in place, call on, be read through a box and unbox, and be passed to another
// read-only borrow; handing it over - return this, boxing it into a name, passing it to a position
// that takes - is refused at compile time.
func TestReceiverIsReadOnlyBorrow(t *testing.T) {
	expectOK(t, "class Bag {\n    n:int\n\n    method bump():int {\n        n = n + 1\n        return n\n    }\n}\nlet b:Bag = new Bag(n: 1)\nconsole.print(b.bump(), b.n)\n")
	expectOK(t, "class Bag {\n    n:int\n\n    method peek():boolean {\n        return (this as object) is Bag\n    }\n}\nlet b:Bag = new Bag(n: 1)\nconsole.print(b.peek())\n")
	expectErr(t, "class Bag {\n    n:int\n\n    method out():Bag {\n        return this\n    }\n}\n", "this 是方法接收者的只读借用，不能交出去")
	// 交进另一个只读借用的位置：两边都不接手那一块，多一个读它的位置不算交出
	expectOK(t, "class Bag {\n    n:int\n\n    method handOff() {\n        eat(this)\n    }\n}\nmethod eat(b:Bag) {\n    console.print(b.n)\n}\n")
	// 交进要拿走那一个位置（容器 add）仍然拒
	expectErr(t, "class Bag {\n    n:int\n\n    method boxed() {\n        let bag:list<Bag> = [this]\n    }\n}\n", "this 是方法接收者的只读借用，不能交出去")
	// 顺着读不改动盒子，接手才拒
	expectErr(t, "class Bag {\n    n:int\n\n    method boxed():object {\n        return this as object\n    }\n}\n", "读出来的那一份是只读借用，不能收到名字里、写进字段或者交给调用方：能摘出来的位置用 remove_at、d.take 或 j.take 摘出来")
}

// TestContainerLiteralTransfers 覆盖：容器字面量里的引用类型元素
// 与 `add` 是同一份记录——那个位置就是它的新家，原名当场作废，`[a, a]` 也就编不过去了。
func TestContainerLiteralTransfers(t *testing.T) {
	src := "class Bag {\n    n:int\n}\nlet a:Bag = new Bag(n: 1)\nlet hs:list<Bag> = [a]\nconsole.print(a)\n"
	expectErr(t, src, "a 已经交出去了，这个名字不能再写")
	expectErr(t, "class Bag {\n    n:int\n}\nlet a:Bag = new Bag(n: 1)\nlet hs:list<Bag> = [a, a]\n", "a 已经交出去了，这个名字不能再写")
	expectErr(t, "class Bag {\n    n:int\n}\nlet a:Bag = new Bag(n: 1)\nlet s:hashset<Bag> = {a}\nconsole.print(a)\n", "a 已经交出去了，这个名字不能再写")
	expectErr(t, "class Bag {\n    n:int\n}\nlet a:Bag = new Bag(n: 1)\nlet d:dict<string, Bag> = {\"一个\": a}\nconsole.print(a)\n", "a 已经交出去了，这个名字不能再写")
	expectOK(t, "class Bag {\n    n:int\n}\nlet a:Bag = new Bag(n: 1)\nlet hs:list<Bag> = [a]\nconsole.print(hs)\n")
	// 值类型那个位置是整份拷贝，原名照旧能用
	expectOK(t, "struct Point {\n    x:int\n}\nlet p:Point = Point { x: 1 }\nlet ps:list<Point> = [p, p]\nconsole.print(p.x, length(ps))\n")
	// 遍历交出的那个位置本来就是借用，装进字面量时按借用的规则报错
	expectErr(t, "class Bag {\n    n:int\n}\nlet cs:list<Bag> = [new Bag(n: 1)]\nfor (c:Bag in cs) {\n    let keep:list<Bag> = [c]\n}\n", "遍历交出的 c 是只读借用，不能交出去")
}

// TestDictIndexStoreTransfers 覆盖 `d[键] = 值`：文本的键与桶里那一个位置共用同一块，
// 原名不作废（遍历借来的那一份也一样写得进去）；值那一侧是可变的那一种时仍按交出算，
// 与 `d.set(键, 值)` 同一份记录。值类型那一侧的键（`int`）是拷贝，名字照旧能用。
//
// en: TestDictIndexStoreTransfers covers `d[key] = value`: a text key shares its block with that
// bucket position, so the name stays alive (a loop-borrowed text writes in as well). A mutable
// value is still handed over, the same ledger as `d.set(key, value)`. A value-typed key such as
// `int` is copied, so its name stays usable.
func TestDictIndexStoreTransfers(t *testing.T) {
	expectOK(t, "let d:dict<string, int> = {}\nlet k:string = \"甲\" + \"乙\"\nd[k] = 1\nconsole.print(k)\n")
	expectOK(t, "let src:dict<string, int> = {\"甲\": 1}\nlet dst:dict<string, int> = {}\nfor (k:string in src) {\n    dst[k] = 1\n}\nconsole.print(length(dst))\n")
	expectOK(t, "let d:dict<string, int> = {}\nlet k:string = \"甲\" + \"乙\"\nd[k] = 1\nconsole.print(length(d))\n")
	expectOK(t, "let d:dict<int, string> = {}\nlet i:int = 1\nlet v:string = \"甲\" + \"乙\"\nd[i] = v\nconsole.print(i, length(d))\n")
	expectErr(t, "class Bag {\n    n:int\n}\nlet xs:list<Bag> = [new Bag(n: 1)]\nlet b:Bag = new Bag(n: 2)\nxs[0] = b\nconsole.print(b)\n", "b 已经交出去了，这个名字不能再写")
}

// TestFnValueRules 钉住函数当值这一档的拒绝：方法不能按值交出去、
// 签名对不上就是类型不符、不参与归还的那一类参数与返回值才算数、
// 函数值装不进盒子、也打印不出来（容器里能存，见下面那一条）。
//
// en: TestFnValueRules pins the four refusals around functions used as values: a method is not
// handed over, a signature that does not match is a type mismatch, only parameters and return
// types that take no part in dismantling count, and a function value enters no container, fits in
// no box and prints nothing.
func TestFnValueRules(t *testing.T) {
	two := "method twice(v:int):int {\n    return v * 2\n}\n"
	expectOK(t, two+"let f:fn(int):int = twice\nconsole.print(f(3))\n")
	// 方法身上带着接收者，交出去那一份地址说不清接收者归谁：这一版只接顶层函数
	expectErr(t, "class C {\n    method m(v:int):int {\n        return v\n    }\n}\nlet f:fn(int):int = C.m\n", "C 是类型名，不是值（引用类型）")
	// 签名对不上：参数个数算签名。实参一律改成只读借用之后"参数怎么收"两侧都是只读借用，
	// 那一层不再进签名，所以先前那一条"一个写 一个不写就拒"跟着作废。
	expectErr(t, two+"let f:fn(int, int):int = twice\n", "这里要的是 fn(int,int):int，给的是 fn(int):int：签名要对得上，参数怎么收也要一样")
	expectOK(t, "method by(a:string, b:string):int {\n    return length(a) - length(b)\n}\nlet f:fn(string, string):int = by\nconsole.print(f(\"甲乙\", \"丙\"))\n")
	// 参数一律是只读借用，所以"参数的类型参与不参与归还"这一问在函数值这一侧不存在了
	expectOK(t, "method shout(s:string):int {\n    return length(s)\n}\nlet f:fn(string):int = shout\nconsole.print(f(\"甲\"))\n")
	// 返回的是要归还的那一类
	expectErr(t, "method make(v:int):string {\n    return \"甲\"\n}\nlet f:fn(int):string = make\n", "把 make 当值交出去不行：它返回 string，这一版只接不参与归还的返回类型")
	// 带类型参数的那一份声明按值交出去：那一只实例要填什么，值这一处没有凭据（类型参数只从实参推）。
	// 这一处必须在算签名之前拒：不拒的话拿没填的签名往下走，返回那一句里会出现"错误"那一个
	// 给编译器自己看的词（实测过：`twice 当值交出去不行：它返回 错误`）。借的是线程那一头同一句现成的话。
	expectErr(t, "method twice<Element>(v:Element):Element {\n    return v\n}\nlet f:fn(int):int = twice\n", "twice 是泛型，先填尖括号里的类型再交出去")
	expectErr(t, "method twice<Element>(v:Element):Element {\n    return v\n}\nmethod use(job:fn(int):int):int {\n    return job(3)\n}\nconsole.print(use(twice))\n", "twice 是泛型，先填尖括号里的类型再交出去")
	// 容器、盒子、打印这三处。容器那一条 2026-11-15 放开：函数值是 8 字节的入口地址，
	// 容器存得下，也没有需要归还的东西；打印那一侧仍然拒绝（容器里装着函数值也打印不出来）。
	expectOK(t, two+"let box:list<fn(int):int> = [twice]\nlet f:fn(int):int = box[0]\nconsole.print(f(3))\n")
	expectErr(t, two+"let box:list<fn(int):int> = [twice]\nconsole.print(box)\n", "list<fn(int):int> 里装着函数值，打印不出来：函数值只是一个入口地址，不是一个可展示的数")
	expectErr(t, two+"let f:fn(int):int = twice\nlet o:object = f as object\n", "fn(int):int 装不进盒子：盒子里那一个位置要靠类型字认回来，函数值没有")
	expectErr(t, two+"let f:fn(int):int = twice\nconsole.print(f)\n", "函数值打印不出来：它是机器代码里的一个入口，不是一个可展示的数")
	// fn 是关键字，不能拿去做名字
	expectErr(t, "let fn:int = 1\n", "fn 是关键字，不能拿去做名字")
	// 通过值调用的实参个数按那一份函数类型算
	expectErr(t, two+"let f:fn(int):int = twice\nconsole.print(f(1, 2))\n", "f 只收 1 个参数，这里给了 2 个")
	expectErr(t, two+"let f:fn(int):int = twice\nconsole.print(f())\n", "f 需要 1 个参数，这里只给了 0 个")
}

// TestNewFieldTransfers 覆盖 `new C(f: a)`：字段初值与容器字面量那个位置是同一份记录——
// 可变的那一种交进去就作废原名，值类型整份拷贝、名字照旧能用，文本是共用那一块、不作废。
func TestNewFieldTransfers(t *testing.T) {
	bag := "class Bag {\n    n:int\n}\n"
	// 引用类型：交进字段之后原名不能再写
	expectErr(t, bag+"class Box {\n    inner:Bag\n}\nlet b:Bag = new Bag(n: 1)\nlet x:Box = new Box(inner: b)\nconsole.print(b)\n", "b 已经交出去了，这个名字不能再写")
	// 同一个名字交两处字段：第二处当场拒绝（一块对象不能有两个持有者要还）
	expectErr(t, bag+"class Pair {\n    l:Bag\n    r:Bag\n}\nlet a:Bag = new Bag(n: 1)\nlet b:Bag = new Bag(n: 2)\nlet p:Pair = new Pair(l: a, r: a)\n", "a 已经交出去了，这个名字不能再写")
	// 两个名字各交一个，照放行
	expectOK(t, bag+"class Pair {\n    l:Bag\n    r:Bag\n}\nlet a:Bag = new Bag(n: 1)\nlet b:Bag = new Bag(n: 2)\nlet p:Pair = new Pair(l: a, r: b)\nconsole.print(p)\n")
	// 文本交进字段那一个位置是共用那一块：原名不作废，两处读出来还是同一段字
	expectOK(t, "class Tag {\n    label:string\n}\nlet s:string = \"甲\"\nlet t:Tag = new Tag(label: s)\nconsole.print(s, t.label)\n")
	// 值类型那个位置是整份拷贝，原名照旧能用
	expectOK(t, "struct Point {\n    x:int\n}\nclass Held {\n    at:Point\n}\nlet p:Point = Point { x: 1 }\nlet h:Held = new Held(at: p)\nconsole.print(h.at.x, p.x)\n")
	// 遍历交出的借用交不进字段：报的是借用那一句，不是交出那一句
	expectErr(t, bag+"class Box {\n    inner:Bag\n}\nlet cs:list<Bag> = [new Bag(n: 1)]\nfor (c:Bag in cs) {\n    let x:Box = new Box(inner: c)\n}\n", "遍历交出的 c 是只读借用，不能交出去")
	// 交出去之后再拿它交给别人，同样拒绝（线性判定没有留例外）
	expectErr(t, bag+"class Box {\n    inner:Bag\n}\nlet b:Bag = new Bag(n: 1)\nlet x:Box = new Box(inner: b)\nlet xs:list<Bag> = [b]\n", "b 已经交出去了，这个名字不能再写")
}

// TestFieldReadHandsOverThePosition 覆盖那一条收窄到可变数据之后的一半（那一条裁定只把文本那一档挪去
// 共用）：`class` 的可变引用类型字段读进"要接手那一个值的位置"就是交出，那一个位置读完空着；
// 顺着读一次不算（那一句没有新持有者）；文本字段两头都不动那一个位置。
// 自己写的函数与方法的参数是只读借用，所以字段交进参数既不抹那一个位置、
// 也不报借用——那一次调用多不出第二个持有者。
//
// en: TestFieldReadHandsOverThePosition covers the half of the field-handover rule that survives, narrowed by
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

	// 一、字段接给一个名字：那一次读就是交出，放行，后面那一读空着由运行期管
	expectOK(t, bag+made+"let picked:Bag = h.item\nconsole.print(picked.n)\n")
	// 二、字段交进只读借用的参数：那一个位置不动，也不报借用
	expectOK(t, bag+sink+made+"sink(h.item)\nconsole.print(h.item.n)\n")
	// 三、文本字段交给自己写的函数：共用那一块，两处都读得到
	expectOK(t, "class Chain {\n    name:string\n    size:int\n}\nmethod sink(s:string) {\n    console.print(s)\n}\nclass Carrier {\n    head:Chain\n    tag:string\n    n:int\n\n    method pass() {\n        sink(this.tag)\n        console.print(this.tag)\n    }\n}\n")
	// 四、值类型字段照旧放行：那一读是拷贝，不存在"那个位置归谁"的问题
	expectOK(t, bag+"method count(n:int) {\n    console.print(n + 1)\n}\n"+made+"count(h.count)\n")
	// 五、交给标准库那一类"只读一次"的参数不拒绝（arg 那一条只管自己写的函数与方法）
	expectOK(t, bag+made+"console.print(h.label)\n")
	// 六、字段 `return` 给调用方：交出那一个位置，放行（那一个位置读完空着，交出去的那一份只有一个持有者）
	expectOK(t, bag+"method give():Bag {\n    return h.item\n}\n"+made+"give()\n")
	// 七、装进容器那个位置：那一个位置接手字段里那一份
	expectOK(t, bag+made+"let xs:list<Bag> = [h.item]\nconsole.print(length(xs))\n")
	// 八、顺着字段读一次不动那一个位置：连着两读都拿得到
	expectOK(t, bag+made+"console.print(h.item.n, h.item.n, length(h.label))\n")
	// 九、方法体里直接写的字段名就是 this.那个字段，同一条
	expectOK(t, bag+"class Hold3 {\n    item:Bag\n\n    method take_out():Bag {\n        return item\n    }\n}\n")
	// 十、借来的那一个对象（遍历给的）手里那份不由它支配：照旧拒绝
	expectErr(t, bag+"class Box {\n    inner:Bag\n}\nmethod sink(xs:list<Bag>) {\n}\nlet cs:list<Bag> = [new Bag(n: 1)]\nfor (one:Bag in cs) {\n    sink([one])\n}\n",
		"遍历交出的 one 是只读借用，不能交出去")
	// 十一、只读借用的参数手里那个对象的字段也不由它支配
	expectErr(t, bag+"class Wrap {\n    held:Bag\n}\nmethod sink(w:Wrap) {\n    let out:Bag = w.held\n    console.print(out.n)\n}\nconsole.print(1)\n",
		"参数 w 是只读借用，不能把里面的东西交出去")
}

func TestBoxingTransfers(t *testing.T) {
	src := "let c:C = new C()\nlet o:object = c as object\nconsole.print(c)\n"
	expectErr(t, src, "c 已经交出去了，这个名字不能再写")
}

// TestTransferIsBranchLocal 覆盖交出记录是按分支分别累计的：一条分支里交掉了，
// 另一条分支照旧能用这个名字（`else if` 连着判断盒子全靠这一条）；
// 但两条路都可能交出之后，再写它就是错误。文本走的是共享，交出去不作废，所以这三段
// 都用可变的那一种容器，交出走的是"装进容器那一个位置"那一条（参数是只读借用，那一句不作废）。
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
	expectErr(t, later, "txt 已经交出去了，这个名字不能再写")
	onlyOne := `let txt:list<int> = [7]
if (length(txt) > 0) {
    let keep:list<int> = txt
    console.print(length(keep))
}
let bag:list<list<int>> = [txt]
`
	// 任一条路交出去，出了 if 就算"可能已经没了"
	expectErr(t, onlyOne, "txt 已经交出去了，这个名字不能再写")
}

// TestTransferResetsPerBinding 覆盖的是"每一个新绑定都从未交出的状态起头"：
// 两个函数各自把同名的那一个位置交出去，后一个不该沿用前一个的记录。
// 交出那张表按名字查、不随作用域回收，所以这条要留一道检查——
// 跨文件的写法最先撞上（被引方法的名字与本地方法的名字相同）。
//
// en: TestTransferResetsPerBinding pins that every new binding starts from "not handed over".
// The moved table is keyed by name and is not reclaimed when a scope closes, so this check stays:
// the cross-file spelling hits it first (a name in an imported routine and a local name the same).
func TestTransferResetsPerBinding(t *testing.T) {
	// 两个函数各自把**自己那一个局部量**交出去：交出那张表按名字查、不随作用域回收，
	// 所以后一个函数不该沿用前一个的记录。跨文件的写法最先撞上。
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
	// 真该报的还是得报：同一个函数体内第二次交出去同一个名字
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
	expectErr(t, reuse, "b 已经交出去了，这个名字不能再写")
}

func TestFloatKeyRejected(t *testing.T) {
	expectErr(t, "let d:dict<float, int> = {}\n", "float 不能当 dict 的键：NaN 不等于自己，这个键永远查不中")
	expectErr(t, "let s:hashset<struct_bad> = {}\n", "没有 struct_bad 这个类型")
}

func TestStringImmutable(t *testing.T) {
	expectErr(t, "let s:string = \"abc\"\ns[0] = 'x'\n", "string 不可变，不能改其中一格")
}

func TestSwitchMustCoverEnum(t *testing.T) {
	src := "enum D { a, b, c }\nmethod f(d:D) {\n    switch (d) {\n        D.a { console.print(1) }\n        D.b { console.print(2) }\n    }\n}\n"
	expectErr(t, src, "switch 漏了 D 的成员，又没写 default")
	expectOK(t, "enum D { a, b, c }\nmethod f(d:D) {\n    switch (d) {\n        D.a { console.print(1) }\n        D.b { console.print(2) }\n        default { console.print(3) }\n    }\n}\n")
}

func TestSwitchOnFloatRejected(t *testing.T) {
	expectErr(t, "method f(x:float) {\n    switch (x) {\n        1.0 { console.print(1) }\n        default { }\n    }\n}\n", "switch 只能判 enum、int、byte、unicode、boolean、string")
}

func TestInterfaceImplementation(t *testing.T) {
	missing := "interface A {\n    add(v:float):float\n}\nclass C base A {\n    f:float\n}\n"
	expectErr(t, missing, "C 没写出接口 A 声明的 add")
	nameMismatch := "interface A {\n    add(v:float):float\n}\nclass C base A {\n    f:float\n    method add(w:float):float { return w }\n}\n"
	expectErr(t, nameMismatch, "C.add 的第 1 个参数该叫 v")
	// 接口里写 method 是语法层的错
	expectParseErr(t, "interface A {\n    method add(v:float):float\n}\n")
}

func TestStructCannotImplementMethods(t *testing.T) {
	src := "interface A {\n    add(v:float):float\n}\nstruct S base A {\n    f:float\n}\n"
	expectErr(t, src, "S 是 struct，写不了方法，所以不能继承带方法声明的接口 A")
}

func TestNoOverload(t *testing.T) {
	expectErr(t, "method f(a:int) {\n}\nmethod f(b:int) {\n}\n", "函数 f 重复定义：一个名字只能有一个")
}

func TestEnumNoDuplicateValue(t *testing.T) {
	expectErr(t, "enum D { a = 5, b = 5 }\n", "枚举成员 b 与 a 同值 5")
}

func TestClassOneNamespace(t *testing.T) {
	expectErr(t, "class C {\n    x:int\n    method x():int { return 1 }\n}\n", "x 已经有同名成员（第 2 行）：字段与方法共用一个名字空间")
}

func TestInterfaceNameNotUsableAsType(t *testing.T) {
	expectErr(t, "interface A {\n    f:int\n}\nlet x:A = new C()\n", "A 是接口名，不能当类型写")
	expectErr(t, "interface A {\n    f:int\n}\nlet box:list<A> = []\n", "A 是接口名，不能当类型写")
}

func TestReservedNames(t *testing.T) {
	expectErr(t, "method length(n:int):int { return n }\n", "length 是内建名字，不能拿去做名字")
	expectErr(t, "method for(a:int) { }\n", "for 是关键字，不能拿去做名字")
}

func TestStdGroupAndMembers(t *testing.T) {
	expectErr(t, "console.printx(1)\n", "console 组里没有 printx")
	expectErr(t, "let n:int = length()\n", "length 收 1 个参数，这里给了 0 个")
	expectErr(t, "let s:string = \"abc\"\nconsole.print(s.to_int())\n", "string 上没有 to_int")
	expectOK(t, "let s:string = \"abc\"\nconsole.print(s.trim(), length(s), text.to_int(\"12\"))\n")
}

// TestThrowAndExitCodeRanges 覆盖那两段退出码：0～9999 归程序，10000 往上归语言自己。
// `exit (0, "…")` 是这一条开出来的新路——留一句话再正常退出；从前 0 被当成"太小说不定是内建的"拒绝掉。
func TestThrowAndExitCodeRanges(t *testing.T) {
	expectOK(t, "exit (0, \"跑完了\")\n")
	expectOK(t, "method f() {\n    throw (7, \"程序自己的号\")\n}\n")
	expectOK(t, "method f() {\n    throw (9999, \"区间的上界\")\n}\n")
	expectErr(t, "method f() {\n    throw (10000, \"混进内建段\")\n}\n", "throw 的码从 0 写到 9999，10000 落在语言自己那一段（10000 往上）")
	expectErr(t, "exit (10000, \"混进内建段\")\n", "exit 的码从 0 写到 9999，10000 落在语言自己那一段（10000 往上）")
	// 变量的值检查器拿不到，所以只判字面量
	expectOK(t, "let k:int = 20000\nmethod f() {\n    throw (k, \"来自变量的码不追值\")\n}\n")
	expectParseErr(t, "method f() {\n    throw (100)\n}\n")
}

func TestAsAndIs(t *testing.T) {
	expectErr(t, "let o:object = 1 as object\nlet s:string = o as string\n", "串与非串之间不走 as：变串写 number.to_string，读回数字写 text.to_int")
	expectErr(t, "let n:int = 3\nlet b:boolean = n is int\n", "is 只问引用位置上的值，int 不必问")
	expectErr(t, "class C {\n    f:int\n}\nlet c:C = new C()\nlet b:boolean = c is class_D\n", "没有 class_D 这个类型")
	expectOK(t, "class C {\n    f:int\n}\nlet o:object = new C(f: 1) as object\nlet b:boolean = o is C\n")
}

func TestNewOnlyOnClass(t *testing.T) {
	expectErr(t, "struct P {\n    x:int\n}\nlet p:P = new P()\n", "new 只用在 class 上，P 是 struct")
	expectErr(t, "class C {\n    a:int\n    b:int\n}\nlet c:C = new C(a: 1)\n", "new C 给了初值就得把字段给全，b 没给")
}

func TestBreakOutsideLoop(t *testing.T) {
	expectErr(t, "method f() {\n    break\n}\n", "break 只能写在循环里")
}

func TestArgsOnlyEntryTopLevel(t *testing.T) {
	expectErr(t, "method f() {\n    console.print(args[0])\n}\n", "args 只在入口文件的顶层写得到")
	expectOK(t, "if (length(args) > 0) {\n    console.print(args[0])\n}\n")
}

func TestUnreachableNameAndBadCall(t *testing.T) {
	expectErr(t, "console.print(nope)\n", "没有 nope 这个名字")
	expectErr(t, "let n:int = 1\nn(2)\n", "没有 n 这个函数")
}

// 跨文件：export／未用 import／互引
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
	if !strings.Contains(msgs(errs)[0], "没用到") {
		t.Fatalf("未用的 import 该报错：%v", msgs(errs))
	}
	errs = twoFiles(t,
		"import { helper } from \"./b.nf\"\nconsole.print(helper(1))\n",
		"method helper(n:int):int { return n }\n")
	if !strings.Contains(strings.Join(msgs(errs), "|"), "没有导出") {
		t.Fatalf("没 export 的名字不该拿得到：%v", msgs(errs))
	}
}

func TestImportCycle(t *testing.T) {
	errs := twoFiles(t,
		"import { b1 } from \"./b.nf\"\nconsole.print(b1())\n",
		"import { a1 } from \"./a.nf\"\nexport method b1():int { return a1() }\n")
	if !strings.Contains(strings.Join(msgs(errs), "|"), "互相引用") {
		t.Fatalf("互引该被拦下：%v", msgs(errs))
	}
}

func TestNestedContainersAndShift(t *testing.T) {
	expectOK(t, "let rows:list<dict<string, int>> = []\nlet n:int = 1 << 3\n")
	expectErr(t, "let n:int = 1 << 70\n", "移位量只能在 0～63 之间，这里写了 70")
}

// TestShiftAmountOnlyByte 覆盖：移位量这一侧只识别 `byte`，`int` 不行。
// 字面量是个例外——它落在要 `byte` 的位置上就按 `byte` 认，所以 `1 << 4` 通过，
// 而 `1 << 70` 这类越界的常数在编译期就报，越界的**算出来的量**留给运行期抛 10021 号（那条测在 `internal/lower`）。
func TestShiftAmountOnlyByte(t *testing.T) {
	expectOK(t, "let s:byte = 3\nlet n:int = 1 << s\nlet m:int = 1 >> s\n")
	expectOK(t, "let n:int = 1 << 4\nlet b:byte = 3\nlet m:int = b << 2\n")
	expectErr(t, "let s:int = 3\nlet n:int = 1 << s\n", "移位量只能写 byte 或一个 0～255 的整数，这里是 int")
	// 左式是 byte 时能移的那几个位置只有 0～7
	expectErr(t, "let b:byte = 3\nlet n:int = b << 8\n", "移位量只能在 0～7 之间，这里写了 8")
	// 字面量这一侧，越出 0～255 也是编译期就报
	expectErr(t, "let n:int = 1 << 300\n", "移位量只能在 0～63 之间，这里写了 300")
	expectErr(t, "let f:float = 1.5\nlet n:int = 1 << f\n", "移位量只能写 byte 或一个 0～255 的整数，这里是 float")
}

// expectParseErr 要求这段源码在语法层就被拒绝（括号形状那几类属于这一种）。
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
	expectErr(t, "method f(n:int, lo:int) {\n    switch (n) {\n        lo { console.print(1) }\n        default { }\n    }\n}\n", "switch 的标签只能写常量、const 或枚举成员")
	expectOK(t, "const lo:int = 3\nmethod f(n:int) {\n    switch (n) {\n        lo { console.print(1) }\n        default { }\n    }\n}\n")
}

func TestLocalNamesMustNotBeReserved(t *testing.T) {
	expectErr(t, "method f() {\n    let list:int = 1\n}\n", "list 是内建名字，不能拿去做名字")
	// shared 是关键字，先前漏在词法表之外，`let shared:int = 1` 一度能通过
	expectErr(t, "let shared:int = 1\nconsole.print(shared)\n", "shared 是关键字，不能拿去做名字")
}

// TestCalendarIsBuiltinName 覆盖 `Calendar` 这个类型名：它是编译器发出的类型名——能当类型写，
// 不能拿去做别的名字，也不能自己在文件里再定义一只同名类型。
func TestCalendarIsBuiltinName(t *testing.T) {
	expectOK(t, "let c:Calendar = time.calendar(0)\nconsole.print(c.year, c.weekday)\n")
	expectErr(t, "let Calendar:int = 1\n", "Calendar 是内建名字，不能拿去做名字")
	expectErr(t, "struct Calendar {\n    x:int\n}\n", "Calendar 是内建名字，不能拿去做名字")
}

func TestReturnCannotBeInterface(t *testing.T) {
	expectErr(t, "interface A {\n    f:int\n}\nmethod g():A {\n    return 1\n}\n", "A 是接口名，不能当类型写")
}

func TestEnumCannotDoArithmetic(t *testing.T) {
	expectErr(t, "enum D { a, b }\nmethod f(d:D):D {\n    return d + d\n}\n", "+ 用不到 D 上")
}

// enum 只有单向的换算——as int 取那个数，反过来不识别。
func TestEnumAsIntIsOneWay(t *testing.T) {
	expectOK(t, "enum Err { bad_path = 100 }\nthrow (Err.bad_path as int, \"路径不对\")\n")
	expectErr(t, "enum D { a, b }\nmethod f():D {\n    return 1 as D\n}\n", "int 不能 as 成 D")
}

// 整只容器与盒子都能进 `console.print`——运行期那一支打印机（形状表＋识别环）
// 通了，检查这一层就不该再拒绝。打印出来长什么样由 internal/lower 那组端到端测试覆盖，这里只覆盖"放行"。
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
	expectErr(t, "method f(a:int) {\n}\nmethod g() {\n    let h:auto = f\n}\n", "没有 auto 这个类型")
	expectErr(t, "method f(a:int) { }\nmethod g() {\n    let x:int = f\n}\n", "f 是函数名，不能当值传来传去")
}

func TestThrowExitAreStatements(t *testing.T) {
	expectParseErr(t, "let x:int = throw (100, \"a\")\n")
	expectParseErr(t, "method f(a:int) { }\nmethod g() {\n    f(exit (100, \"a\"))\n}\n")
	expectOK(t, "method f() {\n    throw (100, \"a\")\n}\n")
}

func TestImportedFileTopLevelRuns(t *testing.T) {
	// 每个文件的顶层都跑一遍，所以非入口文件顶层写 let 是合法的
	errs := twoFiles(t,
		"import { twice } from \"./b.nf\"\nconsole.print(twice(3))\n",
		"export method twice(n:int):int {\n    return n * 2\n}\nlet factor:int = 2\n")
	if len(errs) > 0 {
		t.Fatalf("非入口文件顶层的 let 不该报错：%v", msgs(errs))
	}
}

func TestLoopBodyCheckedTwice(t *testing.T) {
	// 第一圈把 b 交出去，第二圈开头又用：这一条要靠"循环体检查两遍"才抓得到。
	// 交出走的是"装进容器那一个位置"那一条（参数是只读借用，那一句不作废）。
	const bag = "class Bag {\n    n:int\n}\n"
	expectErr(t, bag+"let items:list<Bag> = [new Bag(n: 1)]\nfor (b:Bag in items) {\n    let keep:list<Bag> = [b]\n    let more:list<Bag> = [b]\n    console.print(length(keep), length(more))\n}\n",
		"遍历交出的 b 是只读借用，不能交出去")
	expectErr(t, bag+"let b:Bag = new Bag(n: 1)\nfor (i:int from 0 until 2) {\n    let keep:list<Bag> = [b]\n    let more:list<Bag> = [b]\n    console.print(length(keep), length(more))\n}\n", "b 已经交出去了，这个名字不能再写")
	// 文本走的是共享：交进参数不作废名字，同一圈连着用两次、下一圈再读都照旧
	expectOK(t, "method eat(s:string) {\n}\nlet items:list<string> = [\"a\"]\nfor (i:int from 0 until 2) {\n    let s:string = items[0]\n    eat(s)\n    console.print(s)\n}\n")
	// 只读借用的参数交进另一个只读借用的参数：两处都不接手，放行
	expectOK(t, bag+"method eat(b:Bag) {\n    console.print(b.n)\n}\nmethod hold(b:Bag) {\n    eat(b)\n}\nlet items:list<Bag> = [new Bag(n: 1)]\nfor (b:Bag in items) {\n    eat(b)\n    eat(b)\n}\n")
}

func TestSharedGlobals(t *testing.T) {
	// export shared 就地使用是合法的
	ok := twoFiles(t,
		"import { bag } from \"./b.nf\"\nbag.add(\"书包\")\nconsole.print(length(bag), bag[0])\n",
		"export shared bag:list<string> = []\n")
	if len(ok) > 0 {
		t.Fatalf("shared 就地用不该报错：%v", msgs(ok))
	}
	// 不能当参数交出去
	errs := twoFiles(t,
		"import { eat } from \"./b.nf\"\nlet xs:list<string> = []\n",
		"export method eat(s:list<string>) { }\nexport shared bag:list<string> = []\n")
	_ = errs
	errs = twoFiles(t,
		"import { bag, eat } from \"./b.nf\"\neat(bag)\n",
		"export method eat(s:list<string>) { }\nexport shared bag:list<string> = []\n")
	if !strings.Contains(strings.Join(msgs(errs), "|"), "只能就地用") {
		t.Fatalf("shared 当参数该被拦：%v", msgs(errs))
	}
}

func TestTopLevelLetCannotBeExported(t *testing.T) {
	expectErr(t, "export let count:int = 0\nconsole.print(count)\n", "顶层的 let 不能 export：跨文件共用一份可变的要写 export shared")
	expectOK(t, "export const LIMIT:int = 100\nconsole.print(LIMIT)\n")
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
	if errs[0].Line != 3 || !strings.Contains(errs[0].Msg, "没用到") {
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
	expectErr(t, "let n:int = null\n", "这里要的是 int，给的是 null；类型之间不自动转换")
}

func TestTopLevelMoveFlowsInWrittenOrder(t *testing.T) {
	expectErr(t, `class Box {
    n:int
}
let p:Box = new Box(n: 1)
let q:Box = p
console.print(q.n)
console.print(p.n)
`, "p 已经交出去了，这个名字不能再写")
	// 用在前面、写在后面：检查到那一行的时候还没交出，不该报错（按书写顺序检查）
	expectOK(t, `class Box {
    n:int
}
let p:Box = new Box(n: 1)
console.print(p.n)
let q:Box = p
`)
}

func TestTopLevelNamesAreCollectedFirst(t *testing.T) {
	// 函数体可以用下面才写的顶层名字
	expectOK(t, `method show() {
    console.print(noun)
}

let noun:string = "书包"
`)
	// 名字先收齐，参数与顶层名字重名就跟写在哪一行无关了
	expectErr(t, `method tally(width:int) {
    console.print(width)
}

const width:int = 20
`, "width 与外层的名字重名：不做内层顶掉外层")
	// 顶层块里的 let 不算"已经收齐的那一个"，照旧报重名
	expectErr(t, `let x:int = 1

if (x > 0) {
    let x:int = 2
}
`, "x 与外层的名字重名：不做内层顶掉外层")
}

func TestNullOnlyComparesWithRefs(t *testing.T) {
	expectOK(t, `let s:string = null
console.print(s == null, s != null)
`)
	expectErr(t, "console.print(null == 1)\n", "null 只能和引用类型比，这里是 int")
	expectErr(t, "let n:int = 1\nconsole.print(n > null)\n", "null 只能跟在 ==、!= 后面比，不能比大小")
}

func TestFloatCanCompareButNotBeAKey(t *testing.T) {
	// float 完全按 IEEE 语义，比大小一律有意义（NaN 参与比较得假）；拒绝的只是把它当散列键
	expectOK(t, `method near(a:float, b:float):boolean {
    if (a < b) {
        return a + 1.0 <= b
    }
    return a >= b
}

console.print(near(1.0, 2.0))
`)
	expectErr(t, "let d:dict<float, int> = {}\nd[1.5] = 1\n", "float 不能当 dict 的键：NaN 不等于自己，这个键永远查不中")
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
`, "name 标了返回类型 string，但有一条路没 return")
}

// "return 返回引用类的值同样是交出"这一条：检查器原先只做类型检查，
// 交出去之后原名还能写，是实现漏掉的一处。
// 两条一起看才算覆盖完整：引用类型算交出，值类型只是整份拷贝、原名照旧能用。
func TestReturnTransfersReferenceOnly(t *testing.T) {
	// 值类型（含 struct）：交出去的是这一份拷贝，p 还是持有者
	expectOK(t, "struct P {\n x:int\n}\nmethod f():int {\n let p:P = P { x: 3 }\n if (p.x > 0) {\n let q:P = p\n return q.x\n }\n return p.x\n}\n")
	// 引用类型：一个名字交出去两次，第二次就是错
	expectErr(t, "class Bag {\n n:int\n}\nmethod pick(flag:boolean):Bag {\n let b:Bag = new Bag(n: 1)\n if (flag) {\n return b\n }\n return b\n}\n", "b 已经交出去了，这个名字不能再写")
	// 交出去之前照样能用：这一条要是被拒绝就是记录得太早
	expectOK(t, "class Bag {\n n:int\n}\nmethod mk():Bag {\n let b:Bag = new Bag(n: 1)\n console.print(b.n)\n return b\n}\n")
	// 容器同一条：list 交出去，原名不再是持有者
	expectErr(t, "method f(flag:boolean):list<int> {\n let xs:list<int> = [1]\n if (flag) {\n return xs\n }\n return xs\n}\n", "xs 已经交出去了，这个名字不能再写")
}

// TestBareNullRefusedAtArgument 覆盖：**裸的 null 不能当实参**。
//
// 打印机靠运行期形状表识别对象，`null` 自己不是一个类型、那一个位置上没有形状——猜空句柄、
// 空文本还是空容器都有歧义。这一条先前要到生成机器码那一步才报出来（"印不出 null：运行期
// 还没有对应的例程"，把一条语言规矩说成了漏释放），现在在**参数那一处**就拒绝。
// 三样照旧放行：带类型的空句柄能印（那个位置上有形状）、`x == null` 能判、装进写着类型的
// 参数位置能过（`f(null)` 里 `f` 的参数写着 `string`，形状由那个位置给）。
func TestBareNullRefusedAtArgument(t *testing.T) {
	const want = "裸的 null 不能当实参：它自己不是一个类型，那一个位置上没有形状。要判空就写 x == null；要打印一个空句柄，先给它一个类型（let none:Bag = null）"
	expectErr(t, "console.print(null)\n", want)
	expectErr(t, "console.print(\"甲\", null)\n", want)
	expectErr(t, "let xs:list<int> = [1]\nconsole.print(xs, null)\n", want)
	expectErr(t, "let s:string = number.to_string(null)\nconsole.print(s)\n", want)
	expectErr(t, "console.print(length(null))\n", want)
	expectErr(t, "console.print(math.absolute_value(null))\n", want)
	// 带类型的空句柄：那个位置上有形状，照旧印得出 null
	expectOK(t, "class Bag {\n    n:int\n}\nlet none:Bag = null\nconsole.print(none, none == null)\n")
	// 判空本来就是这一条要给的路
	expectOK(t, "class Bag {\n    n:int\n}\nlet b:Bag = new Bag(n: 1)\nif (b != null) {\n    console.print(b.n)\n}\n")
	// 写着类型的参数位置给 null 是另一件事：那个位置自己带形状
	expectOK(t, "method f(s:string) {\n}\nf(null)\n")
}

// TestContainerCannotBeBoxed 覆盖：盒子只装 class、struct 和值类型，
// **整只**容器装不进去，而且这一条要在检查阶段就报——先前它是前端放行、降到后端才报出来
// （"把 list<int> 装进盒子：这一条还空着"），一条语言规矩被说成了后端少做了一块。
// 拆回来要认出尖括号里那一层，光一个形状表里的号不够，所以这一条是设计选择不是缺口。
// 三样照旧过：一个一个装进去、class 句柄装进去、struct 装进去。
func TestContainerCannotBeBoxed(t *testing.T) {
	expectErr(t, "let l:list<int> = [1]\nlet o:object = l as object\nconsole.print(o)\n", "list<int> 装不进盒子：盒子只装 class、struct 和值类型，要混装就一个一个装进去")
	expectErr(t, "let d:dict<string, int> = {}\nlet o:object = d as object\nconsole.print(o)\n", "dict<string, int> 装不进盒子：盒子只装 class、struct 和值类型，要混装就一个一个装进去")
	expectErr(t, "let s:hashset<int> = {1}\nlet o:object = s as object\nconsole.print(o)\n", "hashset<int> 装不进盒子：盒子只装 class、struct 和值类型，要混装就一个一个装进去")
	// 里面那一个装进去是另一回事：那个位置上有形状
	expectOK(t, "let l:list<int> = [1]\nlet o:object = l[0] as object\nconsole.print(o)\n")
	expectOK(t, "class Bag {\n    n:int\n}\nlet o:object = new Bag(n: 1) as object\nconsole.print(o)\n")
	expectOK(t, "struct Dot {\n    x:int\n}\nlet d:Dot = Dot { x: 1 }\nlet o:object = d as object\nconsole.print(o)\n")
}

// TestJsonCannotBeBoxed 覆盖另一半：Json 与三种容器同一档——进不了盒子，
// 也从盒子里拆不出来，`is` 也问不出来。这三处先前过了检查、到发码那一步报
// "Json 的类型字没排上"（`nf ir` 同一条路也断），现在在检查阶段拒绝。
func TestJsonCannotBeBoxed(t *testing.T) {
	expectErr(t, "let o:object = json.parse(\"1\") as object\nconsole.print(o)\n", "Json 装不进盒子：盒子只装 class、struct 和值类型，要混装就一个一个装进去")
	expectErr(t, "let j:Json = json.parse(\"1\")\nlet o:object = j as object\nconsole.print(o)\n", "Json 装不进盒子：盒子只装 class、struct 和值类型，要混装就一个一个装进去")
	expectErr(t, "let o:object = 5 as object\nlet j:Json = o as Json\nconsole.print(j)\n", "盒子里没有 Json：它进不了盒子，也拆不出来")
	expectErr(t, "let o:object = 5 as object\nlet xs:list<int> = o as list<int>\nconsole.print(xs)\n", "盒子里没有 list<int>：它进不了盒子，也拆不出来")
	expectErr(t, "let j:Json = json.parse(\"1\")\nconsole.print(j is Json)\n", "is 的右边只能写盒子里可能装的那个类型")
	// 该过的照旧过：Json 待在名字与返回值里、打印；盒子里拆的是进得去的那一档
	expectOK(t, "let j:Json = json.parse(\"1\")\nconsole.print(j)\n")
	expectOK(t, "method f():Json {\n    return json.parse(\"3\")\n}\nconsole.print(f())\n")
	expectOK(t, "let o:object = 5 as object\nconsole.print(o as int)\n")
}

// TestBoxTwiceRefused 覆盖：已经在盒子里的值不必再装箱。
// 先前 `o as object`（`o` 已经写着 `object`）检查放行、发码那一步才报
// "盒子转盒子这一版不发码"——那是一种没有意义的写法，被说成了这一版还没做。
// 装一次照旧过，拆箱那一侧（`object` 拆成具名类型）也照旧过，运行结果对不对由另一条覆盖（10011 号）。
func TestBoxTwiceRefused(t *testing.T) {
	const pre = "class Bag {\n    n:int\n}\nlet o:object = new Bag(n: 1) as object\n"
	expectErr(t, pre+"let p:object = o as object\nconsole.print(p)\n", "object 不必再装箱：它已经在盒子里，直接用它就行")
	expectOK(t, pre+"console.print(o)\n")
	expectOK(t, "class Bag {\n    n:int\n}\nlet o:object = new Bag(n: 1) as object\nlet b:Bag = o as Bag\nconsole.print(b.n)\n")
}

// TestToStringRefusesText 覆盖检查这一侧：`number.to_string` 不接文本，
// 因为文本本来就是文本、接进来只会多拷一份。这一条先前到发码那一步才报出来。
// 其余种类照旧过（`unicode` 与 `enum` 返回的是它那个数，不是它的名字）。
func TestToStringRefusesText(t *testing.T) {
	expectErr(t, "console.print(number.to_string(\"甲\"))\n", "number.to_string 不接 string：文本本来就是文本，接进来只会白拷一份")
	expectErr(t, "let s:string = \"12\"\nlet t:string = number.to_string(s)\nconsole.print(t)\n", "number.to_string 不接 string：文本本来就是文本，接进来只会白拷一份")
	expectOK(t, "console.print(number.to_string(1), number.to_string(1.5), number.to_string(true))\n")
	expectOK(t, "console.print(number.to_string(97 as unicode), number.to_string(1 as byte))\n")
	expectOK(t, "enum E { a = 0 }\nconsole.print(number.to_string(E.a))\n")
	expectOK(t, "let l:list<int> = [1]\nconsole.print(number.to_string(l))\n")
}

// TestOrderingRefusesUnorderedTypes 覆盖：比大小那四个记号只用于
// `int`、`float`、`byte`、`unicode`、`string` 的先后。先前引用类型、容器、`enum`、
// `boolean` 都能过检查，实际比较的是句柄地址——实测两只 `new Box()` 的 `x < y` 给 `true`、
// `x >= y` 给 `false`，顺序跟着分配走；`enum` 与 `boolean` 则没有先后可言。
// 判等那两条不受影响。
func TestOrderingRefusesUnorderedTypes(t *testing.T) {
	const classPre = "class Box {\n    n:int\n}\nlet x:Box = new Box(n: 1)\nlet y:Box = new Box(n: 2)\n"
	expectErr(t, classPre+"console.print(x < y)\n", "< 用不到 Box 上：比大小只有 int、float、byte、unicode、string 这五个类型")
	expectErr(t, classPre+"console.print(x >= y)\n", ">= 用不到 Box 上：比大小只有 int、float、byte、unicode、string 这五个类型")
	expectOK(t, classPre+"console.print(x == y, x != y)\n")

	const objPre = "let o:object = 7 as object\nlet p:object = 8 as object\n"
	expectErr(t, objPre+"console.print(o < p)\n", "< 用不到 object 上：比大小只有 int、float、byte、unicode、string 这五个类型")
	expectOK(t, objPre+"console.print(o == p)\n")

	expectErr(t, "let a:list<int> = [1, 2]\nlet b:list<int> = [3]\nconsole.print(a < b)\n", "< 用不到 list<int> 上：比大小只有 int、float、byte、unicode、string 这五个类型")
	expectErr(t, "let a:hashset<int> = {1}\nlet b:hashset<int> = {2}\nconsole.print(a > b)\n", "> 用不到 hashset<int> 上：比大小只有 int、float、byte、unicode、string 这五个类型")
	expectErr(t, "let a:dict<int, int> = {1: 2}\nlet b:dict<int, int> = {3: 4}\nconsole.print(a <= b)\n", "<= 用不到 dict<int, int> 上：比大小只有 int、float、byte、unicode、string 这五个类型")
	expectErr(t, "enum D { a = 1, b = 2 }\nconsole.print(D.a < D.b)\n", "< 用不到 D 上：比大小只有 int、float、byte、unicode、string 这五个类型")
	expectOK(t, "enum D { a = 1, b = 2 }\nconsole.print(D.a == D.b, D.a as int)\n")
	expectErr(t, "console.print(true < false)\n", "< 用不到 boolean 上：比大小只有 int、float、byte、unicode、string 这五个类型")
	expectOK(t, "console.print(true == false)\n")

	// 那五个类型照旧可比
	expectOK(t, "console.print(1 < 2, 1.5 <= 2.5)\n")
	expectOK(t, "let a:byte = 1\nlet b:byte = 2\nconsole.print(a < b)\n")
	expectOK(t, "let a:unicode = '甲'\nlet b:unicode = '乙'\nconsole.print(a < b)\n")
	expectOK(t, "console.print(\"abc\" < \"abd\")\n")
}

// TestArithmeticRefusesText 覆盖：文本只参与 `+`。
// 先前这四条过得去检查，后端拿文本的句柄去做算术——实测 `-`、`*` 让 nf.exe 自己段错误（退出 139），
// `/` 运行期抛 10092，`%` 把 `"abc" % "de"` 打印成 `abc`。
func TestArithmeticRefusesText(t *testing.T) {
	const pre = "let a:string = \"abc\"\nlet b:string = \"de\"\n"
	expectErr(t, pre+"console.print(a - b)\n", "- 用不到 string 上")
	expectErr(t, pre+"console.print(a * b)\n", "* 用不到 string 上")
	expectErr(t, pre+"console.print(a / b)\n", "/ 用不到 string 上")
	expectErr(t, pre+"console.print(a % b)\n", "% 用不到 string 上")
	expectOK(t, pre+"console.print(a + b)\n")
}

// TestUnusualOperatorMessages 覆盖那两句改过措辞的报错：自增自减那句先前开头多打印一个 `%`
// （Go 的格式串把 `%%` 当字面百分号），一元负号那句把 `byte` 列进可用名单、但它走的是另一句。
func TestUnusualOperatorMessages(t *testing.T) {
	expectErr(t, "let s:string = \"a\"\ns++\n", "++ 与 -- 只用在 int、float、byte 上，这里是 string")
	expectErr(t, "console.print(-\"a\")\n", "一元负号只用在 int、float 上，这里是 string")
	expectErr(t, "let b:byte = 3\nconsole.print(-b)\n", "byte 是 0～255 无符号，取负得先 as int")
}
