// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package parser

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/lexer"
)

func parseString(t *testing.T, src string) *ast.File {
	t.Helper()
	toks, err := lexer.Lex(src)
	if err != nil {
		t.Fatalf("lexer: %v", err)
	}
	f, err := Parse("test.nf", toks)
	if err != nil {
		t.Fatalf("parser: %v", err)
	}
	return f
}

// decls extracts the top-level let/const (they count as definitions in the syntax tree).
func decls(f *ast.File) []*ast.Decl {
	var out []*ast.Decl
	for _, d := range f.Defs {
		if dc, ok := d.(*ast.Decl); ok {
			out = append(out, dc)
		}
	}
	return out
}

func TestParseInterfaceStructClass(t *testing.T) {
	f := parseString(t, `
interface AB {
    a:int
    b:float
}

struct B base AB {
    c:boolean
}

interface A base AB {
    method add(v:float):float
}

class C base A {
    method add(v:float):float { return a + b + v }
}

enum D { a = 0, b, c }
`)
	if len(f.Defs) != 5 {
		t.Fatalf("the number of definitions is wrong: %d", len(f.Defs))
	}
	iface, ok := f.Defs[0].(*ast.Interface)
	if !ok || len(iface.Fields) != 2 {
		t.Fatalf("the interface fields are not all collected: %+v", f.Defs[0])
	}
	obj := f.Defs[1].(*ast.Object)
	if obj.Kind != "struct" || obj.Base == nil || len(obj.Fields) != 1 {
		t.Fatalf("the struct shape is wrong: %+v", obj)
	}
	c := f.Defs[3].(*ast.Object)
	if len(c.Methods) != 1 || c.Methods[0].NameText != "add" || c.Methods[0].Ret == nil {
		t.Fatalf("the class method is wrong: %+v", c.Methods)
	}
	e := f.Defs[4].(*ast.Enum)
	if len(e.Members) != 3 || e.Members[2].Value != nil {
		t.Fatalf("the enum members are wrong: %+v", e.Members)
	}
}

func TestParseStatements(t *testing.T) {
	f := parseString(t, `
let items:list<string> = ["书包", "笔记本"]
const want:int = 3
for (i:int from 0 until 10) {
    items.add("雨伞")
}
for (s:string in items) {
    if (s.contains("雨")) {
        console.print("有伞")
    } else {
        console.print("没伞", length(items))
    }
}
while (want > 0) {
}
switch (items[0]) {
    "a", "b" { console.print("甲") }
    default { }
}
try {
    let n:int = items[0].to_int()
} catch (code, msg, at) {
    throw (code, msg)
}
exit (100, "收工")
`)
	if len(f.Stmts) != 8 {
		t.Fatalf("顶层语句数不对：%d", len(f.Stmts))
	}
	if len(f.Defs) != 2 {
		t.Fatalf("顶层声明该进 Defs：%d", len(f.Defs))
	}
	// Top-level let/const goes into both lists: Defs serves visibility and imports, while Stmts preserves source order.
	if _, ok := f.Stmts[0].(*ast.Decl); !ok {
		t.Fatalf("顶层第一条语句该是那个 let，实际 %T", f.Stmts[0])
	}
	for _, s := range f.Stmts {
		if s == nil {
			t.Fatal("有空语句")
		}
	}
}

func TestParseExpressionsAndTypes(t *testing.T) {
	f := parseString(t, `
let rows:list<dict<string, int>> = []
let m:int = 1 + 2 * 3
let b:boolean = m > 0 && m != 2
let s:string = "a" + m.to_string()
let u:unicode = '中'
let o:object = 42 as object
let back:int = o as int
let p:Point = Point { x: 1, y: 2 }
let c:C = new Circle(r: 2.0)
let n:int = -7 % 2
let sh:int = 1 << 3
let d:dict<string, int> = {"a": 1, "b": 2}
let hs:hashset<int> = {1, 2, 3}
`)
	ds := decls(f)
	if len(ds) != 13 {
		t.Fatalf("声明条数不对：%d", len(ds))
	}
	if _, ok := ds[0].Typ.(*ast.NamedType).Args[0].(*ast.NamedType); !ok {
		t.Fatalf("容器套容器没读出来：%+v", ds[0].Typ)
	}
	if _, ok := ds[6].Value.(*ast.Convert); !ok {
		t.Fatalf("装箱没读成 as：%T", ds[6].Value)
	}
	if _, ok := ds[8].Value.(*ast.New); !ok {
		t.Fatalf("new 没读出来：%T", ds[8].Value)
	}
	if _, ok := ds[11].Value.(*ast.MapLit); !ok {
		t.Fatalf("dict 字面量：%T", ds[11].Value)
	}
	if _, ok := ds[12].Value.(*ast.SetLit); !ok {
		t.Fatalf("hashset 字面量：%T", ds[12].Value)
	}
}

func TestPrecedenceFollowsSpec125(t *testing.T) {
	f := parseString(t, "let x:int = 1 + 2 * 3")
	bin := decls(f)[0].Value.(*ast.Binary)
	if bin.Op != "+" {
		t.Fatalf("加法该在外面，实际 %s", bin.Op)
	}
	if r, ok := bin.Right.(*ast.Binary); !ok || r.Op != "*" {
		t.Fatalf("乘法该先结合")
	}
}

func TestAsBindsTighterThanCompare(t *testing.T) {
	f := parseString(t, "let x:boolean = o as int > 3")
	bin := decls(f)[0].Value.(*ast.Binary)
	if bin.Op != ">" {
		t.Fatalf("外层该是比较，实际 %s", bin.Op)
	}
	if _, ok := bin.Left.(*ast.Convert); !ok {
		t.Fatalf("`as` 该先结合：%T", bin.Left)
	}
}

func TestIsTestNode(t *testing.T) {
	f := parseString(t, "let x:boolean = one is Circle")
	if _, ok := decls(f)[0].Value.(*ast.Test); !ok {
		t.Fatalf("is 没读成判类型节点：%T", decls(f)[0].Value)
	}
}

func TestSemicolonAccepted(t *testing.T) {
	f := parseString(t, "let a:int = 1; let b:int = 2;\n")
	if len(decls(f)) != 2 {
		t.Fatalf("分号该当终止符：%d", len(f.Defs))
	}
}

// TestLiteralsSpanLines pins writing across lines: a container literal, a struct literal,
// the field values of `new` and an argument list treat a line feed as whitespace while their
// bracket stays open. Once the bracket closes, a line feed ends the statement again.
// TestLiteralsSpanLines pins writing across lines: a container literal, a struct literal,
// the field values of `new` and an argument list treat a line feed as whitespace while their
// bracket stays open. Once the bracket closes, a line feed ends the statement again.
func TestLiteralsSpanLines(t *testing.T) {
	f := parseString(t, `
let xs:list<int> = [
    1,
    2,
    3
]
let d:dict<string,int> = {
    "甲": 1,
    "乙": 2,
}
let s:hashset<int> = {
    7
}
struct P {
    x:int
    y:int
}
let p:P = P {
    x: 1,
    y: 2
}
class B {
    n:int
}
let b:B = new B(
    n: 9
)
`)
	var got []string
	for _, dc := range decls(f) {
		switch v := dc.Value.(type) {
		case *ast.ListLit:
			got = append(got, "list "+itoa(len(v.Items)))
		case *ast.MapLit:
			got = append(got, "dict "+itoa(len(v.Pairs)))
		case *ast.SetLit:
			got = append(got, "set "+itoa(len(v.Items)))
		case *ast.StructLit:
			got = append(got, "struct "+itoa(len(v.Fields)))
		case *ast.New:
			got = append(got, "new "+itoa(len(v.Fields)))
		}
	}
	want := "list 3 dict 2 set 1 struct 2 new 1"
	if strings.Join(got, " ") != want {
		t.Fatalf("跨行字面量收得不全：%q，要 %q", strings.Join(got, " "), want)
	}
}

func itoa(n int) string { return strconv.Itoa(n) }

// TestStatementStillEndsAtLineFeed is the counterpart: once the bracket closes a line feed
// ends the statement again, so the next line is another statement rather than a continuation.
// TestStatementStillEndsAtLineFeed is the counterpart: once the bracket closes a line feed
// ends the statement again, so the next line is another statement rather than a continuation.
func TestStatementStillEndsAtLineFeed(t *testing.T) {
	f := parseString(t, "let xs:list<int> = [\n    1\n]\nlet n:int = xs[0]\n")
	if len(decls(f)) != 2 {
		t.Fatalf("闭合之后该分成两条语句，实际收了 %d 条", len(decls(f)))
	}
}

// TestLiteralsHangOnNextLine pins the "newline before the opening mark" case: the whole value
// on the line after `=`, a struct's brace or a new's paren on the line after the name - each is a
// continuation of the same statement. The relaxation only applies where the grammar forces a
// continuation (a value must follow `=`, parens must follow `new C`, and the brace after a name
// really is `name: value` or empty).
// TestLiteralsHangOnNextLine pins the "newline before the opening mark" case: the whole value
// on the line after `=`, a struct's brace or a new's paren on the line after the name - each is a
// continuation of the same statement. The relaxation only applies where the grammar forces a
// continuation (a value must follow `=`, parens must follow `new C`, and the brace after a name
// really is `name: value` or empty).
func TestLiteralsHangOnNextLine(t *testing.T) {
	f := parseString(t, `
struct P {
    x:int
    y:int
}
let a:list<int> =
    [
        1,
        2
    ]
let b:P = P
{
    x: 1,
    y: 2
}
class B {
    n:int
}
let c:B = new B
(
    n: 3
)
`)
	var got []string
	for _, dc := range decls(f) {
		switch v := dc.Value.(type) {
		case *ast.ListLit:
			got = append(got, "list "+itoa(len(v.Items)))
		case *ast.StructLit:
			got = append(got, "struct "+itoa(len(v.Fields)))
		case *ast.New:
			got = append(got, "new "+itoa(len(v.Fields)))
		}
	}
	if strings.Join(got, " ") != "list 2 struct 2 new 1" {
		t.Fatalf("悬挂到下一行的字面量收得不全：%q", strings.Join(got, " "))
	}
}

// TestNameThenBraceOnNextLineStaysTwoStatements is the counterpart: a name, a line feed, then
// a brace that is not a `name: value` struct body - the brace is the next statement's set literal
// and the name stands as its own expression statement, so `flag` and the next line's `{...}` must
// not be glued into one `flag{...}` struct literal.
// TestNameThenBraceOnNextLineStaysTwoStatements is the counterpart: a name, a line feed, then
// a brace that is not a `name: value` struct body - the brace is the next statement's set literal
// and the name stands as its own expression statement, so `flag` and the next line's `{...}` must
// not be glued into one `flag{...}` struct literal.
func TestNameThenBraceOnNextLineStaysTwoStatements(t *testing.T) {
	f := parseString(t, "let flag:bool = true\nflag\n{ 1, 2 }\n")
	stmts := 0
	for _, s := range f.Stmts {
		if _, ok := s.(*ast.ExprStmt); ok {
			stmts++
		}
	}
	if stmts != 2 {
		t.Fatalf("`flag` 换行接 `{ 1, 2 }` 该是两条表达式语句（名字一条、集合一条），实际 %d 条", stmts)
	}
}

func TestMissingTypeAnnotationIsError(t *testing.T) {
	toks, err := lexer.Lex("let x = 1")
	if err != nil {
		t.Fatal(err)
	}
	_, err = Parse("t.nf", toks)
	if err == nil || !strings.Contains(err.Error(), "requires an explicit type annotation") {
		t.Fatalf("missing type annotation should be an error, got %v", err)
	}
}

// TestParseTypeAlias pins the shape of a type alias declaration: `type name = type`, with the right
// side read by parseType; angle brackets and `export` must both be recognized.
func TestParseTypeAlias(t *testing.T) {
	f := parseString(t, "type Names = list<string>\nexport type Row2 = Row\n")
	if len(f.Defs) != 2 {
		t.Fatalf("两条定义该收下：%d", len(f.Defs))
	}
	a, ok := f.Defs[0].(*ast.TypeAlias)
	if !ok {
		t.Fatalf("第一条该是类型别名，实际 %T", f.Defs[0])
	}
	nt, ok := a.Typ.(*ast.NamedType)
	if !ok || nt.Name != "list" || len(nt.Args) != 1 {
		t.Fatalf("右边没读成 list<…>：%+v", a.Typ)
	}
	b := f.Defs[1].(*ast.TypeAlias)
	if !b.Exported() || b.NameText != "Row2" {
		t.Fatalf("export 那一头没收对：%+v", b)
	}
}

func TestEnumMembersMayEndWithNewline(t *testing.T) {
	f := parseString(t, "enum Err {\n    bad_path = 100,\n    empty_input = 101\n}\n")
	e, ok := f.Defs[0].(*ast.Enum)
	if !ok {
		t.Fatalf("顶层该是一个 enum，实际 %T", f.Defs[0])
	}
	if len(e.Members) != 2 || e.Members[1].NameText != "empty_input" {
		t.Fatalf("成员没收全：%+v", e.Members)
	}
}

// TestParseFinally pins the three shapes of finally: try/finally, try/catch/finally, and a
// `finally { … }` written on the line after the closing brace - still the same statement. Writing
// neither catch nor finally is an error.
// TestParseFinally pins the three shapes of finally: try/finally, try/catch/finally, and a
// `finally { … }` written on the line after the closing brace - still the same statement. Writing
// neither catch nor finally is an error.
func TestParseFinally(t *testing.T) {
	f := parseString(t, "try {\n    console.print(\"甲\")\n} finally {\n    console.print(\"乙\")\n}\n")
	st, ok := f.Stmts[0].(*ast.Try)
	if !ok || !st.HasFinally || st.HasCatch || len(st.Finally) != 1 {
		t.Fatalf("try / finally 没读对：%+v", f.Stmts[0])
	}

	f = parseString(t, "try {\n    console.print(\"甲\")\n} catch (c, m, at) {\n    console.print(c)\n}\nfinally {\n    console.print(\"乙\")\n}\n")
	st, ok = f.Stmts[0].(*ast.Try)
	if !ok || !st.HasCatch || !st.HasFinally {
		t.Fatalf("换行写的 finally 没算进这一句：%+v", f.Stmts[0])
	}
	if len(f.Stmts) != 1 {
		t.Fatalf("这一句该是一条语句，实际 %d 条", len(f.Stmts))
	}

	toks, err := lexer.Lex("try {\n    console.print(1)\n}\nconsole.print(2)\n")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Parse("t.nf", toks); err == nil || !strings.Contains(err.Error(), "try must be followed by catch or finally") {
		t.Fatalf("neither catch nor finally should be an error, got %v", err)
	}
}

func TestParseNamedArgs(t *testing.T) {
	f := parseString(t, `connect("example.com", timeout: 10000, secure: true)`+"\n")
	es, ok := f.Stmts[0].(*ast.ExprStmt)
	if !ok {
		t.Fatalf("expected ExprStmt, got %T", f.Stmts[0])
	}
	cal, ok := es.E.(*ast.Call)
	if !ok || len(cal.Args) != 3 || len(cal.ArgNames) != 3 {
		t.Fatalf("unexpected call AST: %+v", es.E)
	}
	if cal.ArgNames[0] != "" || cal.ArgNames[1] != "timeout" || cal.ArgNames[2] != "secure" {
		t.Fatalf("unexpected ArgNames: %+v", cal.ArgNames)
	}
	if _, err := parse(t, `connect(host: "a", 123)`+"\n"); err == nil || !strings.Contains(err.Error(), "positional argument cannot follow a named argument") {
		t.Fatalf("expected positional-after-named parse error, got %v", err)
	}
}

func TestParseTakeSyntax(t *testing.T) {
	src := `
interface Sink {
    method put(take x:Job)
}

class Holder {
    job:Job
    method push<T>(take item:T, take:int) {
        let b:Job = take a
        let c:Job = take o.child
        let d:Job = take o.a.b
        let o2:object = take a as object
        enqueue(take job)
        enqueue(job: take j)
        let h:Holder = new Holder(job: take j)
        let s:Box = Box { job: take j }
        return take o.child
    }
}

method fnTypes(f:fn(take Job, int):int, g:fn(take):int, h:fn(take take):int, take take:Job):Job {
    return take take
}
`
	f := parseString(t, src)
	if len(f.Defs) != 3 {
		t.Fatalf("expected 3 definitions, got %d", len(f.Defs))
	}

	iface := f.Defs[0].(*ast.Interface)
	if !iface.Methods[0].Params[0].Take || iface.Methods[0].Params[0].NameText != "x" {
		t.Fatalf("interface param take flag wrong: %+v", iface.Methods[0].Params[0])
	}

	cls := f.Defs[1].(*ast.Object)
	push := cls.Methods[0]
	if !push.Params[0].Take || push.Params[0].NameText != "item" {
		t.Fatalf("generic method param 0 wrong: %+v", push.Params[0])
	}
	if push.Params[1].Take || push.Params[1].NameText != "take" {
		t.Fatalf("parameter literally named 'take' should not set Take=true: %+v", push.Params[1])
	}

	// let b:Job = take a
	declB := push.Body[0].(*ast.Decl)
	tkB, ok := declB.Value.(*ast.Take)
	if !ok {
		t.Fatalf("expected *ast.Take for 'take a', got %T", declB.Value)
	}
	if nm, ok := tkB.What.(*ast.Name); !ok || nm.Text != "a" {
		t.Fatalf("expected Take(Name(a)), got %+v", tkB.What)
	}

	// let c:Job = take o.child
	declC := push.Body[1].(*ast.Decl)
	tkC, ok := declC.Value.(*ast.Take)
	if !ok {
		t.Fatalf("expected *ast.Take for 'take o.child', got %T", declC.Value)
	}
	if m, ok := tkC.What.(*ast.Member); !ok || m.NameText != "child" {
		t.Fatalf("expected Take(Member(o, child)), got %+v", tkC.What)
	}

	// let d:Job = take o.a.b
	declD := push.Body[2].(*ast.Decl)
	tkD, ok := declD.Value.(*ast.Take)
	if !ok {
		t.Fatalf("expected *ast.Take for 'take o.a.b', got %T", declD.Value)
	}
	if m, ok := tkD.What.(*ast.Member); !ok || m.NameText != "b" {
		t.Fatalf("expected Take(Member(..., b)), got %+v", tkD.What)
	}

	// let o2:object = take a as object -> Convert(Take(a), object)
	declO2 := push.Body[3].(*ast.Decl)
	conv, ok := declO2.Value.(*ast.Convert)
	if !ok {
		t.Fatalf("expected *ast.Convert wrapping *ast.Take for 'take a as object', got %T", declO2.Value)
	}
	if _, ok := conv.What.(*ast.Take); !ok {
		t.Fatalf("expected inner *ast.Take inside Convert, got %T", conv.What)
	}

	// enqueue(take job)
	call1 := push.Body[4].(*ast.ExprStmt).E.(*ast.Call)
	if _, ok := call1.Args[0].(*ast.Take); !ok {
		t.Fatalf("expected *ast.Take positional arg, got %T", call1.Args[0])
	}

	// enqueue(job: take j)
	call2 := push.Body[5].(*ast.ExprStmt).E.(*ast.Call)
	if len(call2.ArgNames) != 1 || call2.ArgNames[0] != "job" {
		t.Fatalf("expected named arg 'job', got %+v", call2.ArgNames)
	}
	if _, ok := call2.Args[0].(*ast.Take); !ok {
		t.Fatalf("expected *ast.Take named arg value, got %T", call2.Args[0])
	}

	// new Holder(job: take j)
	declH := push.Body[6].(*ast.Decl)
	nw := declH.Value.(*ast.New)
	if nw.Fields[0].NameText != "job" {
		t.Fatalf("expected field name 'job', got %q", nw.Fields[0].NameText)
	}
	if _, ok := nw.Fields[0].Value.(*ast.Take); !ok {
		t.Fatalf("expected *ast.Take in new field, got %T", nw.Fields[0].Value)
	}

	// Box { job: take j }
	declS := push.Body[7].(*ast.Decl)
	sl := declS.Value.(*ast.StructLit)
	if _, ok := sl.Fields[0].Value.(*ast.Take); !ok {
		t.Fatalf("expected *ast.Take in struct literal field, got %T", sl.Fields[0].Value)
	}

	// return take o.child
	ret := push.Body[8].(*ast.Return)
	if _, ok := ret.Val.(*ast.Take); !ok {
		t.Fatalf("expected *ast.Take in return, got %T", ret.Val)
	}

	// Function types and `take take:Job`
	fn := f.Defs[2].(*ast.Func)
	ftF := fn.Params[0].Typ.(*ast.FuncType)
	if !ftF.Params[0].Take || ftF.Params[1].Take {
		t.Fatalf("fn(take Job, int):int params wrong: %+v", ftF.Params)
	}
	ftG := fn.Params[1].Typ.(*ast.FuncType)
	if ftG.Params[0].Take || ftG.Params[0].Typ.(*ast.NamedType).Name != "take" {
		t.Fatalf("fn(take):int should treat 'take' as type name: %+v", ftG.Params[0])
	}
	ftH := fn.Params[2].Typ.(*ast.FuncType)
	if !ftH.Params[0].Take || ftH.Params[0].Typ.(*ast.NamedType).Name != "take" {
		t.Fatalf("fn(take take):int should set Take=true and type name 'take': %+v", ftH.Params[0])
	}
	if !fn.Params[3].Take || fn.Params[3].NameText != "take" {
		t.Fatalf("param 'take take:Job' wrong: %+v", fn.Params[3])
	}
	retTake := fn.Body[0].(*ast.Return).Val.(*ast.Take)
	if nm, ok := retTake.What.(*ast.Name); !ok || nm.Text != "take" {
		t.Fatalf("return take take wrong: %+v", retTake.What)
	}
}

func TestParseTakeAsIdentifier(t *testing.T) {
	src := `
let take:int = 1
take = take + 1
take++
let a:int = take
let b:int = take as int
let c:boolean = take is int
for (i:int from take until 10) {
    f(take)
    f(take: 1)
    f(take: take)
    f(take: take a)
    f(job: take take)
    take(1)
    obj.take(1)
    let x:int = obj.take + take.x + take[0]
}
method getTake():int {
    let take:int = 2
    return take
}
`
	f := parseString(t, src)
	if len(f.Stmts) < 7 {
		t.Fatalf("expected statements using 'take' as identifier, got %d", len(f.Stmts))
	}
	if d := f.Stmts[0].(*ast.Decl); d.NameText != "take" {
		t.Fatalf("expected decl named 'take', got %q", d.NameText)
	}
	if _, ok := f.Stmts[4].(*ast.Decl).Value.(*ast.Convert); !ok {
		t.Fatalf("expected 'take as int' to parse as *ast.Convert, got %T", f.Stmts[4].(*ast.Decl).Value)
	}
	if _, ok := f.Stmts[5].(*ast.Decl).Value.(*ast.Test); !ok {
		t.Fatalf("expected 'take is int' to parse as *ast.Test, got %T", f.Stmts[5].(*ast.Decl).Value)
	}
	loop := f.Stmts[6].(*ast.For)
	if nm, ok := loop.From.(*ast.Name); !ok || nm.Text != "take" {
		t.Fatalf("expected 'from take until 10' From to be Name(take), got %+v", loop.From)
	}
	// f(take)
	c0 := loop.Body[0].(*ast.ExprStmt).E.(*ast.Call)
	if nm, ok := c0.Args[0].(*ast.Name); !ok || nm.Text != "take" {
		t.Fatalf("f(take) should pass Name(take), got %+v", c0.Args[0])
	}
	// f(take: take)
	c2 := loop.Body[2].(*ast.ExprStmt).E.(*ast.Call)
	if c2.ArgNames[0] != "take" {
		t.Fatalf("f(take: take) arg name wrong: %+v", c2.ArgNames)
	}
	if nm, ok := c2.Args[0].(*ast.Name); !ok || nm.Text != "take" {
		t.Fatalf("f(take: take) value wrong: %+v", c2.Args[0])
	}
	// f(take: take a)
	c3 := loop.Body[3].(*ast.ExprStmt).E.(*ast.Call)
	if tk, ok := c3.Args[0].(*ast.Take); !ok || tk.What.(*ast.Name).Text != "a" {
		t.Fatalf("f(take: take a) value wrong: %+v", c3.Args[0])
	}
	// f(job: take take)
	c4 := loop.Body[4].(*ast.ExprStmt).E.(*ast.Call)
	if tk, ok := c4.Args[0].(*ast.Take); !ok || tk.What.(*ast.Name).Text != "take" {
		t.Fatalf("f(job: take take) value wrong: %+v", c4.Args[0])
	}
}

func TestParseTakeReversedNamedRejected(t *testing.T) {
	if _, err := parse(t, "enqueue(take job: j)\n"); err == nil || !strings.Contains(err.Error(), "name: take expr") {
		t.Fatalf("expected reversed named arg error, got %v", err)
	}
	if _, err := parse(t, "let h:Holder = new Holder(take job: j)\n"); err == nil || !strings.Contains(err.Error(), "name: take expr") {
		t.Fatalf("expected reversed named field error, got %v", err)
	}
}

func TestParseTaggedEnumAndSwitchPatterns(t *testing.T) {
	src := `
enum TaskState {
    Pending
    Running(progress:int)
    Success(output:string)
    Failed(code:int, message:string)
}

enum Option<T> {
    None
    Some(value:T)
}

method inspect(s:TaskState, o:Option<int>) {
    let a:TaskState = TaskState.Pending
    let b:TaskState = TaskState.Failed(code: 500, message: "timeout")
    let c:Option<int> = Option<int>.None
    let d:Option<int> = Option<int>.Some(value: 42)
    let case:int = 1
    switch (s) {
        case Pending:
            console.print(case)
        case Running(progress):
            console.print(progress)
        case Success(take out): {
            console.print(out)
        }
        TaskState.Failed(code, msg) {
            console.print(code, msg)
        }
        default:
            console.print(0)
    }
}
`
	f := parseString(t, src)
	if len(f.Defs) != 3 {
		t.Fatalf("expected 3 defs, got %d", len(f.Defs))
	}
	ts := f.Defs[0].(*ast.Enum)
	if len(ts.Members) != 4 || len(ts.Members[0].Fields) != 0 || len(ts.Members[3].Fields) != 2 {
		t.Fatalf("TaskState members parsed wrong: %+v", ts.Members)
	}
	opt := f.Defs[1].(*ast.Enum)
	if len(opt.TypeParams) != 1 || opt.TypeParams[0].Name != "T" || len(opt.Members) != 2 {
		t.Fatalf("Option<T> parsed wrong: %+v", opt)
	}

	fn := f.Defs[2].(*ast.Func)
	// Option<int>.None
	declC := fn.Body[2].(*ast.Decl)
	memC := declC.Value.(*ast.Member)
	nmC := memC.What.(*ast.Name)
	if nmC.Text != "Option" || len(nmC.TypeArgs) != 1 || memC.NameText != "None" {
		t.Fatalf("Option<int>.None parsed wrong: %+v", declC.Value)
	}
	// Option<int>.Some(value: 42)
	declD := fn.Body[3].(*ast.Decl)
	calD := declD.Value.(*ast.Call)
	memD := calD.Callee.(*ast.Member)
	if memD.NameText != "Some" || len(calD.ArgNames) != 1 || calD.ArgNames[0] != "value" {
		t.Fatalf("Option<int>.Some(value: 42) parsed wrong: %+v", declD.Value)
	}

	sw := fn.Body[5].(*ast.Switch)
	if len(sw.Cases) != 5 || !sw.HasDefault {
		t.Fatalf("expected 5 switch cases with default, got %d (HasDefault=%v)", len(sw.Cases), sw.HasDefault)
	}
	if sw.Cases[0].Pattern != nil || len(sw.Cases[0].Labels) != 1 {
		t.Fatalf("case Pending should parse as label, got %+v", sw.Cases[0])
	}
	if p := sw.Cases[1].Pattern; p == nil || p.Variant != "Running" || len(p.Bindings) != 1 || p.Bindings[0].Take {
		t.Fatalf("case Running(progress) wrong: %+v", p)
	}
	if p := sw.Cases[2].Pattern; p == nil || p.Variant != "Success" || len(p.Bindings) != 1 || !p.Bindings[0].Take || p.Bindings[0].NameText != "out" {
		t.Fatalf("case Success(take out) wrong: %+v", p)
	}
	if p := sw.Cases[3].Pattern; p == nil || p.EnumName != "TaskState" || p.Variant != "Failed" || len(p.Bindings) != 2 {
		t.Fatalf("TaskState.Failed(code, msg) wrong: %+v", p)
	}
	if sw.Cases[4].Labels != nil || sw.Cases[4].Pattern != nil {
		t.Fatalf("default arm should have nil Labels and nil Pattern, got %+v", sw.Cases[4])
	}
}

func TestParseTaggedEnumInvalidForms(t *testing.T) {
	if _, err := parse(t, "enum E {\n    Empty()\n}\n"); err == nil || !strings.Contains(err.Error(), "at least one field") {
		t.Fatalf("expected empty variant payload error, got %v", err)
	}
	if _, err := parse(t, "enum E {\n    A(x:int) = 1\n}\n"); err == nil || !strings.Contains(err.Error(), "explicit integer value") {
		t.Fatalf("expected explicit integer value on tagged variant error, got %v", err)
	}
}

func TestSamplesParse(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "samples")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Skipf("找不到 samples 目录：%v", err)
	}
	for _, e := range entries {
		if !strings.HasSuffix(e.Name(), ".nf") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		toks, err := lexer.Lex(string(src))
		if err != nil {
			t.Errorf("%s 词法报错：%v", e.Name(), err)
			continue
		}
		if _, err := Parse(e.Name(), toks); err != nil {
			t.Errorf("%s 语法报错：%v", e.Name(), err)
		}
	}
}
