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
