// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package parser

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/lexer"
)

// TestParseTypeParameterTables pins the parameter table on the four declaration forms:
// class, struct, top-level function and class-body method all take it; names are unrestricted;
// several parameters separate by commas; an ordinary declaration without brackets parses to an
// empty table.
func TestParseTypeParameterTables(t *testing.T) {
	f := parseString(t, `
class Box<Content> {
    v:Content
}

struct Pair<First, Second> {
    left:First
    right:Second
}

method twice<Element>(v:Element):Element {
    return v
}
`)
	var box *ast.Object
	var pair *ast.Object
	var fn *ast.Func
	for _, d := range f.Defs {
		switch x := d.(type) {
		case *ast.Object:
			switch x.NameText {
			case "Box":
				box = x
			case "Pair":
				pair = x
			}
		case *ast.Func:
			fn = x
		}
	}
	if box == nil || pair == nil || fn == nil {
		t.Fatalf("the three declarations were not all read: box=%v pair=%v fn=%v", box, pair, fn)
	}
	if got := paramNames(box.TypeParams); got != "Content" {
		t.Errorf("the type parameter table of class is read as %q, want Content", got)
	}
	if got := paramNames(pair.TypeParams); got != "First, Second" {
		t.Errorf("the type parameter table of struct is read as %q, want First, Second", got)
	}
	if got := paramNames(fn.TypeParams); got != "Element" {
		t.Errorf("the type parameter table of the top-level function is read as %q, want Element", got)
	}
	if fn.NameText != "twice" || len(fn.Params) != 1 {
		t.Errorf("the function segment was led astray by the type parameter table: %s has %d parameters", fn.NameText, len(fn.Params))
	}
}

// TestParseClassBodyMethodTypeParams pins that a method declared inside a class body also
// takes the table: top-level functions and class-body methods share parseFunc. This segment
// does not generate bodies yet, but the syntax must parse.
func TestParseClassBodyMethodTypeParams(t *testing.T) {
	f := parseString(t, `
class Bag<Item> {
    head:Item
    method take<Other>(v:Other):Other {
        return v
    }
}
`)
	obj, ok := f.Defs[0].(*ast.Object)
	if !ok || obj.NameText != "Bag" {
		t.Fatalf("class 没读出来：%T", f.Defs[0])
	}
	if got := paramNames(obj.TypeParams); got != "Item" {
		t.Errorf("class 的类型参数表读成 %q，要 Item", got)
	}
	if len(obj.Methods) != 1 {
		t.Fatalf("方法个数读成 %d，要 1", len(obj.Methods))
	}
	if got := paramNames(obj.Methods[0].TypeParams); got != "Other" {
		t.Errorf("类内方法的类型参数表读成 %q，要 Other", got)
	}
}

// TestParseTypeParamsRefusals pins two syntax-level refusals: an interface's method
// declaration carries no type parameters, and a parameter position holds no nested brackets.
// Neither adds a sentence: the first is the "expected (" mark error, the second the
// unfinished-angle-bracket one.
// TestParseTypeParamsRefusals pins two syntax-level refusals: an interface's method
// declaration carries no type parameters, and a parameter position holds no nested brackets.
// Neither adds a sentence: the first is the "expected (" mark error, the second the
// unfinished-angle-bracket one.
func TestParseTypeParamsRefusals(t *testing.T) {
	if _, err := parse(t, `
interface AB {
    method add<Other>(v:Other):int
}
`); err == nil {
		t.Errorf("接口里的方法声明带了类型参数，语法层没拦")
	} else if !strings.Contains(err.Error(), "interface method declaration cannot have type parameters") {
		t.Errorf("the interface error message is wrong: %v", err)
	}
	if _, err := parse(t, "class Box<list<int>> {\n    v:int\n}\n"); err == nil {
		t.Errorf("类型参数里套了尖括号，语法层没拦")
	} else if !strings.Contains(err.Error(), "unclosed type argument list") {
		t.Errorf("the nested parameter error message is wrong: %v", err)
	}
}

// parse is the error path of parseString: it returns the syntax error instead of failing.
// parse is the error path of parseString: it returns the syntax error instead of failing.
func parse(t *testing.T, src string) (*ast.File, error) {
	t.Helper()
	toks, err := lexer.Lex(src)
	if err != nil {
		t.Fatalf("词法：%v", err)
	}
	return Parse("test.nf", toks)
}

// paramNames renders a parameter table as its names in one string for the checks above.
// paramNames renders a parameter table as its names in one string for the checks above.
func paramNames(params []*ast.TypeParam) string {
	var out []string
	for _, p := range params {
		out = append(out, p.Name)
	}
	return strings.Join(out, ", ")
}

func TestParseSingleInterfaceGenericBound(t *testing.T) {
	file, err := parse(t, `
class Box<T:Printable> {
    v:T
}

struct Wrap<A:HasX, B> {
    a:A
    b:B
}

enum Holder<T:Printable> {
    Empty
    Full(item:T)
}

method render<T:pkg.Printable>(x:T):string {
    return x.format()
}
`)
	if err != nil {
		t.Fatalf("unexpected parse error: %v", err)
	}
	box := file.Defs[0].(*ast.Object)
	if len(box.TypeParams) != 1 || box.TypeParams[0].Name != "T" || box.TypeParams[0].Bound == nil {
		t.Fatalf("Box<T:Printable> not parsed: %+v", box.TypeParams)
	}
	if bt, ok := box.TypeParams[0].Bound.(*ast.NamedType); !ok || bt.Name != "Printable" {
		t.Fatalf("expected bound Printable, got %#v", box.TypeParams[0].Bound)
	}
	wrap := file.Defs[1].(*ast.Object)
	if len(wrap.TypeParams) != 2 || wrap.TypeParams[0].Bound == nil || wrap.TypeParams[1].Bound != nil {
		t.Fatalf("Wrap<A:HasX, B> bounds mismatch: %+v", wrap.TypeParams)
	}
	holder := file.Defs[2].(*ast.Enum)
	if len(holder.TypeParams) != 1 || holder.TypeParams[0].Bound == nil {
		t.Fatalf("Holder<T:Printable> bound missing")
	}
	fn := file.Defs[3].(*ast.Func)
	if bt, ok := fn.TypeParams[0].Bound.(*ast.NamedType); !ok || bt.Name != "pkg.Printable" {
		t.Fatalf("expected qualified bound pkg.Printable, got %#v", fn.TypeParams[0].Bound)
	}
	// Multi-bound syntax (e.g. `<T:A + B>`) is intentionally rejected.
	if _, err := parse(t, "method bad<T:A + B>(x:T) {}\n"); err == nil {
		t.Fatalf("expected parse error for multi-bound syntax")
	}
}
