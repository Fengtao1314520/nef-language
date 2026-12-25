// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"fmt"
	"os"
	"strings"
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/codegen"
	"neflang.org/nf/internal/exetest"
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/lower"
	"neflang.org/nf/internal/parser"
)

// build walks the full chain: lex → parse → static check → IR → machine code → PE.
// Any step failure prints the intermediate product, so a failure is not just "cannot run".
func build(t *testing.T, src string) []byte {
	t.Helper()
	toks, err := lexer.Lex(src)
	if err != nil {
		t.Fatalf("lex: %v", err)
	}
	f, err := parser.Parse("t.nf", toks)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	prog := &check.Program{Files: []*ast.File{f}, Entry: "t.nf"}
	errs, facts := check.RunWithFacts(prog, true)
	if len(errs) > 0 {
		t.Fatalf("frontend: %v", errs)
	}
	p, err := lower.Run(prog, facts)
	if err != nil {
		t.Fatalf("lower: %v", err)
	}
	l := codegen.NewLinker()
	d := codegen.BuildData(p)
	entry, err := codegen.Emit(p, l, d)
	if err != nil {
		t.Fatalf("emit: %v\n%s", err, ir.Dump(p))
	}
	exe, err := l.Build(d.User, entry)
	if err != nil {
		t.Fatalf("assemble: %v\n%s", err, ir.Dump(p))
	}
	return exe
}

func run(t *testing.T, src string) (string, int) {
	t.Helper()
	r := exetest.Run(t, build(t, src), "t.exe")
	// Uncaught exceptions and runtime error diagnostics write to stderr since Stage 1 #5.
	return r.Stdout + r.Stderr, r.Code
}

func TestPrintArithmetic(t *testing.T) {
	got, code := run(t, "console.print(1 + 2 * 3)\n")
	if got != "7\n" || code != 0 {
		t.Fatalf("got %q code %d, want \"7\\n\" code 0", got, code)
	}
}

func TestPrintSeveralValues(t *testing.T) {
	got, _ := run(t, "console.print(1, 2, 3)\nconsole.print()\n")
	if got != "1 2 3\n\n" {
		t.Fatalf("got %q, want \"1 2 3\\n\\n\"", got)
	}
}

func TestLetAndLoop(t *testing.T) {
	got, _ := run(t, `
let total:int = 0
for (i:int from 0 until 10) {
    total = total + i
}
console.print(total)
`)
	if got != "45\n" {
		t.Fatalf("got %q, want \"45\\n\"", got)
	}
}

func TestRecursion(t *testing.T) {
	got, _ := run(t, `
method fib(n:int):int {
    if (n < 2) {
        return n
    }
    return fib(n - 1) + fib(n - 2)
}
console.print(fib(10), fib(1))
`)
	if got != "55 1\n" {
		t.Fatalf("got %q, want \"55 1\\n\"", got)
	}
}

func TestStringsAndChars(t *testing.T) {
	got, _ := run(t, `
let name:string = "阿明"
console.print(name, '中', true, false)
`)
	if got != "阿明 中 true false\n" {
		t.Fatalf("got %q", got)
	}
}

func TestComparisonsAndLogic(t *testing.T) {
	got, _ := run(t, `
let n:int = 7
if (n > 5 && n < 10) {
    console.print("在区间里")
}
if (n == 1 || n == 7) {
    console.print(n != 7)
}
`)
	if got != "在区间里\nfalse\n" {
		t.Fatalf("got %q", got)
	}
}

func TestExitCode(t *testing.T) {
	_, code := run(t, "exit (100, \"要给我一个路径\")\n")
	if code != 100 {
		t.Fatalf("exit code %d, want 100", code)
	}
}

// Overflow and division by zero must throw on the spot, with the same shape as a hand-written
// throw.
func TestIntOverflowThrows(t *testing.T) {
	got, code := run(t, "console.print(9223372036854775807 + 1)\n")
	if code != 1 || !strings.Contains(got, "error (10021)") {
		t.Fatalf("got %q code %d, want to print \"error (10021)\" and exit with 1", got, code)
	}
}

func TestDivZeroThrows(t *testing.T) {
	got, code := run(t, `
let d:int = 0
console.print(6 / d)
`)
	if code != 1 || !strings.Contains(got, "error (10022)") {
		t.Fatalf("got %q code %d, want to print \"error (10022)\" and exit with 1", got, code)
	}
}

// Minimum value divided by -1 is a hardware exception on the CPU; it must be caught and
// converted to 10021.
func TestMinDivMinusOneThrows(t *testing.T) {
	got, code := run(t, `
let a:int = -9223372036854775807 - 1
let b:int = 0 - 1
console.print(a / b)
`)
	if code != 1 || !strings.Contains(got, "error (10021)") {
		t.Fatalf("got %q code %d", got, code)
	}
}

// Unsupported forms must be named on the spot; no quietly emitting code that does fewer checks.
// Samples change with implementation progress: list, dict, switch, struct, `++`/`--`, parameter
// defaults, number.to_string, the text action group, the math group (including `math.random`),
// the two clock ones, the path and environment groups, the four write-out ones, the basic
// regular_expression group, and the print form for whole containers and boxes (see
// print_e2e_test.go) are all implemented; what remains is its full syntax - this version only
// does a subset, so the sample is switched to it.
// The expression is a runtime value, cannot be rejected at compile time; what catches it is the
// 10071 named error.
func TestUnsupportedSaysSo(t *testing.T) {
	got, code := run(t, "console.print(regular_expression.matches(\"a\", "+nfLit("(?=a)")+"))\n")
	if code != 1 || !strings.Contains(got, "error (10071)") || !strings.Contains(got, "lookaheads") {
		t.Fatalf("the unimplemented one should be named, actually got %q code %d", got, code)
	}
	// Container print form is implemented: the same form now actually runs and produces values
	got, code = run(t, "let items:list<string> = [\"甲\"]\nconsole.print(items, number.to_string(items))\n")
	if got != "[\"甲\"] [\"甲\"]\n" || code != 0 {
		t.Fatalf("whole container print form did not run correctly: got %q code %d", got, code)
	}
	got, code = run(t, "console.print(regular_expression.matches(\"abc\", \"\\\\d\"), \"|\", regular_expression.matches(\"a1\", \"\\\\d\"))\n")
	if got != "false | true\n" || code != 0 {
		t.Fatalf("regular_expression did not run correctly: got %q code %d", got, code)
	}
	got, code = run(t, "console.print(math.random(7, 8))\n")
	if got != "7\n" || code != 0 {
		t.Fatalf("math.random did not run correctly: got %q code %d", got, code)
	}
	got, code = run(t, "let i:int = 0\ni++\ni++\ni--\nconsole.print(i)\n")
	if got != "1\n" || code != 0 {
		t.Fatalf("++ did not run correctly: got %q code %d", got, code)
	}
	got, code = run(t, "let n:int = 3\nconsole.print(number.to_string(n) + \" 件\")\n")
	if got != "3 件\n" || code != 0 {
		t.Fatalf("number.to_string did not run correctly: got %q code %d", got, code)
	}
}

// TestClassFieldAndMethod walks through a class: initial values in `new`, field reads, direct field
// names inside methods, field writes, handing a field to another name, and zero values for fields when `new C()` gives no initializer.
func TestClassFieldAndMethod(t *testing.T) {
	got, code := run(t, `
class Counter {
    n:int
    step:int
    method bump():int {
        n = n + step
        return n
    }
}

let c:Counter = new Counter(n: 1, step: 2)
console.print(c.n, c.step)
console.print(c.bump())
console.print(c.bump())
c.step = 10
console.print(c.bump())
let d:Counter = new Counter()
console.print(d.n, d.step)
let e:Counter = take c
console.print(e.n)
`)
	if got != "1 2\n3\n5\n15\n0 0\n15\n" || code != 0 {
		t.Fatalf("得到 %q 码 %d", got, code)
	}
}

// TestMethodWithArgs checks that a receiver and parameters arrive together: rcx is this, and rdx and r8 are the first two arguments.
func TestMethodWithArgs(t *testing.T) {
	got, _ := run(t, `
class Adder {
    seed:int
    method add(a:int, b:int):int { return seed + a + b }
}

let x:Adder = new Adder(seed: 100)
console.print(x.add(1, 2), x.add(10, 20))
`)
	if got != "103 130\n" {
		t.Fatalf("得到 %q", got)
	}
}

// TestThisAndBareField checks that `this.field` and a bare field name are equivalent.
func TestThisAndBareField(t *testing.T) {
	got, _ := run(t, `
class Box {
    w:int
    method wide():int { return this.w * 2 }
    method set(v:int) {
        this.w = v
    }
}

let b:Box = new Box(w: 21)
b.set(100)
console.print(b.wide(), b.w)
`)
	if got != "200 100\n" {
		t.Fatalf("得到 %q", got)
	}
}

// TestBoxAndUnbox covers boxing and unboxing: a class handle already points at a heap object with a
// runtime type tag, the box is just that handle, and unboxing returns the same object with readable fields.
func TestBoxAndUnbox(t *testing.T) {
	got, _ := run(t, `
class Point {
    x:int
    method hello():int { return x + 1 }
}

let p:Point = new Point(x: 41)
let o:object = (take p) as object
let back:Point = (take o) as Point
console.print(back.hello(), back.x)
`)
	if got != "42 41\n" {
		t.Fatalf("得到 %q", got)
	}
}

// TestBoxValueTypes needs a separate box for value types: int, boolean, and unicode each get their own runtime type tag.
func TestBoxValueTypes(t *testing.T) {
	got, _ := run(t, `
let n:int = 7
let nb:object = n as object
let ok:boolean = true
let okb:object = ok as object
let ch:unicode = '中'
let chb:object = ch as object
console.print(nb as int, okb as boolean, chb as unicode)
`)
	if got != "7 true 中\n" {
		t.Fatalf("得到 %q", got)
	}
}

// TestIsAsks checks that `is` only tests and changes nothing: a wrong type does not raise, it answers false.
func TestIsAsks(t *testing.T) {
	got, _ := run(t, `
class A {
    v:int
}

class B {
    v:int
}

let a:A = new A(v: 1)
let box:object = (take a) as object
console.print(box is A, box is B)
`)
	if got != "true false\n" {
		t.Fatalf("得到 %q", got)
	}
}

// Failed unboxing raises 10011, with the same shape as other runtime errors: one printed line and exit code 1.
func TestUnboxWrongThrows(t *testing.T) {
	got, code := run(t, `
class A {
    v:int
}

class B {
    v:int
}

let a:A = new A(v: 1)
let box:object = (take a) as object
let b:B = (take box) as B
console.print(b.v)
`)
	if got != "error (10011): type mismatch on unbox (at t.nf:12:15)\n" || code != 1 {
		t.Fatalf("得到 %q 码 %d", got, code)
	}
}

// Accessing a member without a null check raises 10092; both field reads and method calls carry this check.
// The positions differ (a field read lands on `.v`, a method call on `.get()`), so each is pinned separately.
func TestNullDerefThrows(t *testing.T) {
	for i, one := range []struct {
		src  string
		want string
	}{
		{"class A {\n    v:int\n}\n\nlet a:A = null\nconsole.print(a.v)\n",
			"error (10092): null reference dereference (at t.nf:6:17)\n"},
		{"class A {\n    v:int\n    method get():int { return v }\n}\n\nlet a:A = null\nconsole.print(a.get())\n",
			"error (10092): null reference dereference (at t.nf:7:17)\n"},
	} {
		got, code := run(t, one.src)
		if got != one.want || code != 1 {
			t.Fatalf("第 %d 条得到 %q 码 %d，要 %q 码 1", i, got, code, one.want)
		}
	}
}

// TestMethodCallsMethod checks calling one's own method from a method (`this.name`) and passing a handle to another function.
func TestMethodCallsMethod(t *testing.T) {
	got, code := run(t, `
class Chain {
    v:int
    method double():int { return v * 2 }
    method report():int { return this.double() + this.double() }
}

method peek(c:Chain):int { return c.v }

let ch:Chain = new Chain(v: 10)
console.print(ch.report())
console.print(peek(ch))
`)
	if got != "40\n10\n" || code != 0 {
		t.Fatalf("得到 %q 码 %d", got, code)
	}
}

// buildAt is like build but passes a real file name as the entry - needed when reading a sample file so its own path is the scope root.
func buildAt(t *testing.T, path, src string) []byte {
	t.Helper()
	toks, err := lexer.Lex(src)
	if err != nil {
		t.Fatalf("词法：%v", err)
	}
	f, err := parser.Parse(path, toks)
	if err != nil {
		t.Fatalf("语法：%v", err)
	}
	prog := &check.Program{Files: []*ast.File{f}, Entry: path}
	errs, facts := check.RunWithFacts(prog, true)
	if len(errs) > 0 {
		t.Fatalf("前端：%v", errs)
	}
	p, err := lower.Run(prog, facts)
	if err != nil {
		t.Fatalf("降级：%v", err)
	}
	l := codegen.NewLinker()
	d := codegen.BuildData(p)
	entry, err := codegen.Emit(p, l, d)
	if err != nil {
		t.Fatalf("发射：%v\n%s", err, ir.Dump(p))
	}
	exe, err := l.Build(d.User, entry)
	if err != nil {
		t.Fatalf("装配：%v\n%s", err, ir.Dump(p))
	}
	return exe
}

// TestListMoveOut pins "reading a slot does not take it": two consecutive reads yield the same value; to
// take the value out of the container, write `remove_at` - the length drops by one and the old second slot moves up.
func TestListMoveOut(t *testing.T) {
	got, code := run(t, `
let a:list<string> = ["甲", "乙"]
console.print(a[0])
console.print(a[0])
let s:string = a.remove_at(0)
console.print(s, length(a), a[0])
`)
	if got != "甲\n甲\n甲 1 乙\n" || code != 0 {
		t.Fatalf("得到 %q 码 %d", got, code)
	}
}

// TestListBounds checks that an out-of-range read raises 10031: the same rule as text, raising on the spot rather than returning zero.
func TestListBounds(t *testing.T) {
	got, code := run(t, `
let a:list<int> = [1, 2]
console.print(a[2])
`)
	if got != "error (10031): index out of bounds (at t.nf:3:16)\n" || code != 1 {
		t.Fatalf("得到 %q 码 %d", got, code)
	}
}

// TestListMutateWhileIterating checks that adding an element while iterating raises 10033 at the head of the next round.
func TestListMutateWhileIterating(t *testing.T) {
	got, code := run(t, `
let a:list<int> = [1, 2]
for (v:int in a) {
    a.add(9)
}
console.print(length(a))
`)
	if got != "error (10033): collection modified during iteration (at t.nf:4:7)\n" || code != 1 {
		t.Fatalf("得到 %q 码 %d", got, code)
	}
}

// TestListIterateKeepsCells: iteration hands over read-only borrows, and after a full round the container is
// still full with every slot's element present - the counterpart to TestListMoveOut.
func TestListIterateKeepsCells(t *testing.T) {
	got, _ := run(t, `
let a:list<string> = ["书包", "笔记本", "雨伞"]
let n:int = 0
for (s:string in a) {
    n = n + length(s)
}
console.print(n, length(a))
console.print(a[0])
`)
	if got != "7 3\n书包\n" {
		t.Fatalf("得到 %q", got)
	}
}

// TestListRemoveByContent removes text by content (equality compares content), and later elements shift up;
// when the target is absent the list is unchanged and nothing is raised.
func TestListRemoveByContent(t *testing.T) {
	got, _ := run(t, `
let a:list<string> = ["书包", "笔记本", "雨伞"]
a.remove("笔记本")
console.print(length(a), a[0], a[1])
a.remove("不存在的东西")
console.print(length(a))
`)
	if got != "2 书包 雨伞\n2\n" {
		t.Fatalf("得到 %q", got)
	}
}

// TestSampleShopping compiles samples/shopping.nf into an executable and runs it.
// The sample file is the acceptance criterion itself: if its claimed output differs from the real executable, this test must fail.
func TestSampleShopping(t *testing.T) {
	const path = "../../../samples/shopping.nf"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读样例失败：%v", err)
	}
	src := string(raw)
	r := exetest.Run(t, buildAt(t, path, src), "shopping.exe")
	want := "total  3  items, character count:  7\ndone\n"
	if r.Stdout != want || r.Code != 0 {
		t.Fatalf("shopping.nf跑出来是 %q 码 %d，要 %q 码 0", r.Stdout, r.Code, want)
	}
}

// TestSampleShapes runs shapes.nf: interfaces, boxing, unboxing, `is`, and fraction printing are all in this sample.
// Fraction printing was the last item implemented - until @put_float existed, this sample would not even compile.
func TestSampleShapes(t *testing.T) {
	const path = "../../../samples/shapes.nf"
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("读样例失败：%v", err)
	}
	src := string(raw)
	r := exetest.Run(t, buildAt(t, path, src), "shapes.exe")
	want := "circle:  12.56636  square:  12.0\nunboxed:  12.56636\na circle, perimeter:  12.56636\na square, perimeter:  12.0\n"
	if r.Stdout != want || r.Code != 0 {
		t.Fatalf("shapes.nf跑出来是 %q 码 %d，要 %q 码 0", r.Stdout, r.Code, want)
	}
}

// TestStrSplitAndToInt covers three text routines: splitting on a separator (including an empty separator
// and a trailing empty segment), a whole text with no separator, empty text, and converting text to an integer (both signs).
func TestStrSplitAndToInt(t *testing.T) {
	got, code := run(t, `
let parts:list<string> = "a,b,c".split(",")
console.print(length(parts), parts[0], parts[2])
let none:list<string> = "abc".split(",")
console.print(length(none), none[0])
let each:list<string> = "abc".split("")
console.print(length(each), each[0], each[2])
let trail:list<string> = "a,b,".split(",")
console.print(length(trail), trail[2] == "")
let one:list<string> = "".split(",")
console.print(length(one), one[0] == "")
let cn:list<string> = "汉字".split("")
console.print(length(cn), cn[1])
console.print(text.to_int("42"), text.to_int("-7"), text.to_int("+8"), text.to_int("0"))
`)
	want := "3 a c\n1 abc\n3 a c\n3 true\n1 true\n2 字\n42 -7 8 0\n"
	if got != want || code != 0 {
		t.Fatalf("得到 %q 码 %d，要 %q", got, code, want)
	}
}

// TestStrToInt pins two error codes: 10012 when the text is not a number, 10013 when the value is out of int range.
// Nobody catching it follows the usual runtime-error behavior: exit code 1 with one printed line.
func TestStrToIntThrows(t *testing.T) {
	cases := []struct {
		src  string
		want string
	}{
		{`console.print(text.to_int("12x"))`, "10012): text does not parse as a number"},
		{`console.print(text.to_int(""))`, "10012): text does not parse as a number"},
		{`console.print(text.to_int("-"))`, "10012): text does not parse as a number"},
		{`console.print(text.to_int(" 12"))`, "10012): text does not parse as a number"},
		{`console.print(text.to_int("9223372036854775808"))`, "10013): value out of range for int"},
		{`console.print(text.to_int("-9223372036854775809"))`, "10013): value out of range for int"},
	}
	for _, c := range cases {
		got, code := run(t, c.src+"\n")
		if code != 1 || !strings.Contains(got, c.want) {
			t.Fatalf("%s 得到 %q 码 %d，要含 %q", c.src, got, code, c.want)
		}
	}
}

// TestStrCompareContent pins equality by content, not by handle: a sliced segment and a literal with the
// same content must compare equal (text equality compares content); ordering compares bytes, and UTF-8
// byte order is code-point order. Equality with null still compares handles (an explicit null check).
func TestStrCompareContent(t *testing.T) {
	got, code := run(t, `
let parts:list<string> = "alpha,beta".split(",")
let a:string = parts[0] + ""
let b:string = parts[1] + ""
console.print(a == "alpha", b == "beta", a != b, a < b)
console.print("" < "a", "ab" < "b", "abc" < "abd", "abd" < "ab")
console.print(a == "beta", a == null, b == "beta")
`)
	want := "true true true true\ntrue true true false\nfalse false true\n"
	if got != want || code != 0 {
		t.Fatalf("得到 %q 码 %d，要 %q", got, code, want)
	}
}

// TestTryCatchChain walks the handler frame chain: a throw across functions, built-in errors and hand-written
// throws in the same shape, a throw out of a catch block caught by an outer handler, and a normal try that leaves later code unaffected.
func TestTryCatchChain(t *testing.T) {
	got, code := run(t, `
method pick(items:list<int>, i:int):int {
    return items[i]
}

method risky(n:int) {
    if (n > 0) {
        throw (101, "数太大了")
    }
    let s:string = null
    console.print(length(s))
}

try {
    console.print("体里先印一句")
    let v:int = pick([1, 2], 9)
    console.print("这一行跑不到", v)
} catch (c, m, at) {
    console.print("接住:", c, m)
}

try {
    risky(1)
} catch (c1, m1, at1) {
    console.print("手写的那一个:", c1, m1)
}

try {
    risky(0)
} catch (c2, m2, at2) {
    console.print("空引用:", c2, m2)
}

try {
    try {
        throw (102, "里面的")
    } catch (ci, mi, ai) {
        console.print("里层接住，再往外抛:", ci, mi)
        throw (ci, "外面这层也处理不了")
    }
} catch (co, mo, ao) {
    console.print("外层接住:", co, mo)
}

console.print("都接住了，程序继续")
`)
	want := "体里先印一句\n接住: 10031 index out of bounds\n手写的那一个: 101 数太大了\n空引用: 10092 null reference dereference\n" +
		"里层接住，再往外抛: 102 里面的\n外层接住: 102 外面这层也处理不了\n都接住了，程序继续\n"
	if got != want || code != 0 {
		t.Fatalf("得到 %q 码 %d，要 %q", got, code, want)
	}
}

// TestTryNotThrowing: the try body raises nothing, the catch block is never entered, and later code runs normally.
func TestTryNotThrowing(t *testing.T) {
	got, code := run(t, `
try {
    console.print("平平稳稳")
} catch (c, m, at) {
    console.print("不该走到这里", c, m)
}
console.print("后面照旧")
`)
	if got != "平平稳稳\n后面照旧\n" || code != 0 {
		t.Fatalf("得到 %q 码 %d", got, code)
	}
}

// TestDictBasics covers the dict set: building a table with a literal, reading by key, `d[k]=v` changing a
// value, writing an absent key adding an entry, contains and remove, and length.
func TestDictBasics(t *testing.T) {
	got, code := run(t, `
let d:dict<string, int> = {"a": 1, "bb": 2}
console.print(length(d), d["a"])
d["cc"] = 3
console.print(length(d), d.contains("cc"), d.contains("zz"))
d["a"] = 10
console.print(d["a"])
d.remove("bb")
console.print(length(d), d.contains("bb"))
`)
	if got != "2 1\n3 true false\n10\n2 false\n" || code != 0 {
		t.Fatalf("得到 %q 码 %d", got, code)
	}
}

// TestHashsetBasics covers hashset: it shares the table with dict and leaves the value slot unused.
func TestHashsetBasics(t *testing.T) {
	got, _ := run(t, `
let s:hashset<int> = {7, 8, 9}
console.print(length(s), s.contains(7), s.contains(100))
s.add(100)
s.add(7)
console.print(length(s))
s.remove(7)
console.print(length(s), s.contains(7))
`)
	if got != "3 true false\n4\n3 false\n" {
		t.Fatalf("得到 %q", got)
	}
}

// TestDictAndSetIterate: iterating a dict hands over keys and a hashset hands over members, with no
// guaranteed order, so this sums what it receives - the result is order-independent and matches that rule.
func TestDictAndSetIterate(t *testing.T) {
	got, _ := run(t, `
let d:dict<string, int> = {"a": 1, "bb": 2, "ccc": 3}
let sum:int = 0
for (k:string in d) {
    sum = sum + d[k]
}
let s:hashset<int> = {1, 2, 3}
let total:int = 0
for (v:int in s) {
    total = total + v
}
console.print(sum, total)
`)
	if got != "6 6\n" {
		t.Fatalf("得到 %q", got)
	}
}

// TestDictMissingKey: reading an absent key raises 10032, while writing an absent key adds an entry.
func TestDictMissingKey(t *testing.T) {
	got, code := run(t, `
let d:dict<string, int> = {"a": 1}
console.print(d["zz"])
`)
	if got != "error (10032): key not found (at t.nf:3:16)\n" || code != 1 {
		t.Fatalf("得到 %q 码 %d", got, code)
	}
}

// TestDictMutateWhileIterating checks that adding an entry while iterating raises 10033 on the next round.
func TestDictMutateWhileIterating(t *testing.T) {
	got, code := run(t, `
let d:dict<string, int> = {}
d.set("a", 1)
for (k:string in d) {
    d.set("b", 2)
}
console.print(length(d))
`)
	if got != "error (10033): collection modified during iteration (at t.nf:5:7)\n" || code != 1 {
		t.Fatalf("得到 %q 码 %d", got, code)
	}
}

// TestDictManyKeys adds enough keys to trigger several doublings and rehashes: every key must be found and the count must be right.
func TestDictManyKeys(t *testing.T) {
	var body strings.Builder
	body.WriteString("let d:dict<int, int> = {}\n")
	var want []string
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&body, "d.set(%d, %d)\n", i, i*3)
		want = append(want, fmt.Sprintf("%d", i*3))
	}
	fmt.Fprintf(&body, "console.print(length(d))\n")
	for i := 1; i <= 40; i++ {
		fmt.Fprintf(&body, "console.print(d[%d])\n", i)
	}
	got, _ := run(t, body.String())
	wantStr := "40\n" + strings.Join(want, "\n") + "\n"
	if got != wantStr {
		t.Fatalf("40 个键对不上: got %q", got)
	}
}

// TestSwitchShapes covers four switch predicates and two endings: several labels sharing one body, default,
// an enum listing all members so no default is needed, and text compared by content.
func TestSwitchShapes(t *testing.T) {
	got, code := run(t, `
enum Door { open, closed, broken }

method describe(d:Door):string {
    switch (d) {
        Door.open { return "开着" }
        Door.closed { return "关着" }
        Door.broken { return "坏了" }
    }
}

let score:int = 82
switch (score / 10) {
    9, 10 { console.print("甲") }
    8 { console.print("乙") }
    default { console.print("还要练") }
}

let k:string = "b"
switch (k) {
    "a" { console.print(1) }
    "b", "c" { console.print(2) }
    default { console.print(0) }
}

let t:boolean = true
switch (t) {
    true { console.print("是") }
    false { console.print("否") }
}

console.print(describe(Door.closed), describe(Door.broken))
`)
	want := "乙\n2\n是\n关着 坏了\n"
	if got != want || code != 0 {
		t.Fatalf("得到 %q 码 %d，要 %q", got, code, want)
	}
}

// TestEnumFieldRead pins the read path when an enum lives in a field: struct, class, a type alias, a
// borrowed container slot, equality, `as int`, a switch subject, a write followed by a read, and reading
// the same slot twice. Checking passed every form, but lowering treated "result type is an enum" as
// taking an enum member and stopped at "the value of enum member s.d was not recorded" (found 2026-11-04).
func TestEnumFieldRead(t *testing.T) {
	got, code := run(t, `
enum D { a, b = 10, c }
type Choice = D

struct S { d:D }
class C { e:Choice
    method ask():string {
        if (e == Choice.a) { return "裸名读到" }
        return "裸名读错"
    }
}

let s:S = S { d: D.b }
console.print(s.d)
s.d = D.c
console.print(s.d, s.d)
console.print(s.d == D.c, s.d as int)

let box:C = new C(e: Choice.a)
console.print(box.e, box.ask())

let rows:list<S> = [S { d: D.a }, S { d: D.c }]
console.print(rows[0].d, rows[1].d)

switch (box.e) {
    D.a { console.print("switch 命中 a") }
    D.b { console.print("不该命中") }
    D.c { console.print("不该命中") }
}
`)
	want := "10\n11 11\ntrue 11\n0 裸名读到\n0 11\nswitch 命中 a\n"
	if got != want || code != 0 {
		t.Fatalf("得到 %q 码 %d，要 %q", got, code, want)
	}
}

// TestSwitchNoFallthrough checks that switch does not fall through: a matching branch runs only its own
// body and then exits, without continuing into the next branch.
func TestSwitchNoFallthrough(t *testing.T) {
	got, _ := run(t, `
let i:int = 8
switch (i) {
    8 { console.print("只印这一行") }
    9 { console.print("不该来") }
    default { console.print("也不该来") }
}
`)
	if got != "只印这一行\n" {
		t.Fatalf("得到 %q", got)
	}
}

// TestSwitchInLoop puts a switch inside a loop and confirms that `break` exits the loop, not the switch:
// the checker only verifies "break must be inside a loop"; the jump target is verified here.
func TestSwitchInLoop(t *testing.T) {
	got, _ := run(t, `
let i:int = 0
while (i < 10) {
    switch (i) {
        3 { break }
        default { }
    }
    i = i + 1
}
console.print(i)
`)
	if got != "3\n" {
		t.Fatalf("得到 %q，要 3（break 该跳出循环）", got)
	}
}

// TestCrossFileShared compiles and runs the two-file project under testdata/shared as a whole:
// the `export shared` list gets two items added in the main file and read for length in a function of
// the imported file - both must land on the same static slot, or the length would be 0.
func TestCrossFileShared(t *testing.T) {
	r := exetest.Run(t, buildFiles(t,
		srcFile{"main.nf", "../../testdata/shared/main.nf"},
		srcFile{"registry.nf", "../../testdata/shared/registry.nf"},
	), "shared.exe")
	want := "带了: 书包\n带了: 雨伞\n一共 2 件\n"
	if r.Stdout != want || r.Code != 0 {
		t.Fatalf("跨文件共用那一份list不对：\n got %q 码 %d\nwant %q", r.Stdout, r.Code, want)
	}
}

// TestCrossFileImportedConst covers "imported names must resolve inside function bodies": the checker
// used to register imported names only after all definitions in the current file, so `return step * 2`
// could not find that const in a function body and reported "wanted int, got step".
// With registration moved before definitions, this must both check cleanly and run to the right number.
func TestCrossFileImportedConst(t *testing.T) {
	r := exetest.Run(t, buildFiles(t,
		srcFile{"main.nf", "../../testdata/constimport/main.nf"},
		srcFile{"dep.nf", "../../testdata/constimport/dep.nf"},
	), "constimport.exe")
	want := "14 2\n"
	if r.Stdout != want || r.Code != 0 {
		t.Fatalf("跨文件在函数体里用引来的 const 不对：\n got %q 码 %d\nwant %q", r.Stdout, r.Code, want)
	}
}

// srcFile is one source file: name is the identifier used in import paths, path is its location on disk.
type srcFile struct{ name, path string }

// buildFiles is like build but compiles several files at once (the entry last, the others processed in import order).
func buildFiles(t *testing.T, files ...srcFile) []byte {
	t.Helper()
	var parsed []*ast.File
	for _, f := range files {
		raw, err := os.ReadFile(f.path)
		if err != nil {
			t.Fatalf("读 %s 失败：%v", f.path, err)
		}
		toks, err := lexer.Lex(string(raw))
		if err != nil {
			t.Fatalf("%s 词法：%v", f.name, err)
		}
		file, err := parser.Parse(f.name, toks)
		if err != nil {
			t.Fatalf("%s 语法：%v", f.name, err)
		}
		parsed = append(parsed, file)
	}
	prog := &check.Program{Files: parsed, Entry: parsed[0].Path}
	errs, facts := check.RunWithFacts(prog, true)
	if len(errs) > 0 {
		t.Fatalf("前端：%v", errs)
	}
	p, err := lower.Run(prog, facts)
	if err != nil {
		t.Fatalf("降级：%v", err)
	}
	l := codegen.NewLinker()
	d := codegen.BuildData(p)
	entry, err := codegen.Emit(p, l, d)
	if err != nil {
		t.Fatalf("发射：%v\n%s", err, ir.Dump(p))
	}
	exe, err := l.Build(d.User, entry)
	if err != nil {
		t.Fatalf("装配：%v\n%s", err, ir.Dump(p))
	}
	return exe
}

// TestStrConcat checks text concatenation: the result is a freshly created object, with correct byte
// count and code-point count; concatenating empty text must not break the length (the object's shape).
// Both sides of `+` must have the same type, so numbers are not mixed into concatenation here.
func TestStrConcat(t *testing.T) {
	got, code := run(t, `
let a:string = "书"
let b:string = "包"
let one:string = ""
console.print(a + b, length(a + b))
console.print(one + b, length(one + b), b + one)
let twice:string = a + b + a + b
console.print(twice, length(twice))
`)
	want := "书包 2\n包 1 包\n书包书包 4\n"
	if got != want || code != 0 {
		t.Fatalf("得到 %q 码 %d，要 %q", got, code, want)
	}
}

// accessing one of its members, so a null handle raises 10092 on the spot.
func TestStrConcatNull(t *testing.T) {
	got, code := run(t, `
let a:string = "书"
let b:string = null
console.print(a + b)
`)
	if got != "error (10092): null reference dereference (at t.nf:4:17)\n" || code != 1 {
		t.Fatalf("得到 %q 码 %d", got, code)
	}
}

// compileOnly runs only through lowering, to exercise the check-time refusal path.
func compileOnly(src string) (any, error) {
	toks, err := lexer.Lex(src)
	if err != nil {
		return nil, err
	}
	f, err := parser.Parse("t.nf", toks)
	if err != nil {
		return nil, err
	}
	prog := &check.Program{Files: []*ast.File{f}, Entry: "t.nf"}
	errs, facts := check.RunWithFacts(prog, true)
	if len(errs) > 0 {
		return nil, fmt.Errorf("前端：%v", errs)
	}
	_, err = lower.Run(prog, facts)
	return nil, err
}

// TestRuntimeMessageSurvivesRepeatedThrows pins the static message header. Runtime messages
// are text objects in the static image; @free must see a zero allocation header before them.
// A shifted static layout once made @free reclaim the message itself, and the second throw
// printed an empty sentence.
func TestRuntimeMessageSurvivesRepeatedThrows(t *testing.T) {
	got, code := run(t, `
let xs:list<int> = [1]
try {
    console.print(xs[9])
} catch (c, m, at) {
    console.print(m)
}
try {
    console.print(xs[9])
} catch (c, m, at2) {
    console.print(m)
}
`)
	want := "index out of bounds\nindex out of bounds\n"
	if code != 0 || got != want {
		t.Fatalf("静态消息被归还后读空：got %q code %d, want %q", got, code, want)
	}
}
