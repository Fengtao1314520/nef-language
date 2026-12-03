// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// symbols_test.go pins the outline: whether top-level types, functions and constants are
// listed, fields and methods nest under them, a declaration's range runs up to where the next item
// starts, and whether initialize advertises the capability.
package ls

import (
	"encoding/json"
	"testing"
)

const outlineSample = `class Note {
    body:string
    method shout():string {
        return this.body
    }
}

struct Point {
    x:int
    y:int
}

enum Color {
    red = 0,
    green
}

method twice(n:int):int {
    return n * 2
}

const limit:int = 3
`

func TestOutlineWithLeadingBOM(t *testing.T) {
	syms := Outline("p.nf", "\ufefflet rows:list<int> = [1]\n")
	if len(syms) != 1 || syms[0].Name != "rows" {
		t.Fatalf("BOM should not hide the top-level declaration: %v", syms)
	}
	if got := syms[0].SelectionRange.Start.Character; got != 5 {
		t.Errorf("name after BOM should start at UTF-16 column 5, got %d", got)
	}
}

func TestOutlineListsDeclarationsAndMembers(t *testing.T) {
	syms := Outline("p.nf", outlineSample)
	if len(syms) != 5 {
		t.Fatalf("there should be five top-level items (Note, Point, Color, twice, limit), got %d: %v", len(syms), namesOf(syms))
	}
	names := namesOf(syms)
	for i, want := range []string{"Note", "Point", "Color", "twice", "limit"} {
		if names[i] != want {
			t.Fatalf("the %dth should be %s, got %v", i+1, want, names)
		}
	}
	if syms[0].Kind != symKind.class {
		t.Errorf("class should report SymbolKind 5, got %d", syms[0].Kind)
	}
	if syms[1].Kind != symKind.structKind {
		t.Errorf("struct should report SymbolKind 23, got %d", syms[1].Kind)
	}
	if syms[4].Kind != symKind.constant {
		t.Errorf("const should report SymbolKind 14, got %d", syms[4].Kind)
	}
	if got := namesOf(syms[0].Children); len(got) != 2 || got[0] != "body" || got[1] != "shout" {
		t.Errorf("the fields and methods on Note are not nested: %v", got)
	}
	if syms[0].Children[1].Kind != symKind.method {
		t.Errorf("method should report SymbolKind 6, got %d", syms[0].Children[1].Kind)
	}
	if got := namesOf(syms[2].Children); len(got) != 2 || got[0] != "red" {
		t.Errorf("enum members are not nested: %v", got)
	}
}

func TestOutlineRangesCoverTheWholeDeclaration(t *testing.T) {
	syms := Outline("p.nf", outlineSample)
	by := map[string]DocumentSymbol{}
	for _, s := range syms {
		by[s.Name] = s
	}
	// class Note runs from line 1 to the blank line before struct Point (line 6); folding it
	// exactly covers this whole body.
	if n := by["Note"].Range; n.Start.Line != 0 || n.End.Line < 5 {
		t.Errorf("Note's range does not cover the whole declaration: %+v", n)
	}
	// The name span must sit on the column where the name is written; outline jumps and rename use it for locating.
	sel := by["twice"].SelectionRange
	if sel.Start.Line != 17 || sel.Start.Character != 7 {
		t.Errorf("twice 的名字该在第 18 行第 8 列，得到 %+v", sel)
	}
	// A method on a type occupies its own span and must not run to the end of the file.
	shout := by["Note"].Children[1]
	if r := shout.Range; r.Start.Line != 2 || r.End.Line > 4 {
		t.Errorf("shout 的范围越出了 class：%+v", r)
	}
}

func TestOutlineKeepsMultiLineValuesInside(t *testing.T) {
	const text = `let rows:list<int> = [
    1,
    2,
]
console.print(length(rows))
`
	syms := Outline("p.nf", text)
	if len(syms) != 1 {
		t.Fatalf("顶层只有一条 let，得到 %v", namesOf(syms))
	}
	if r := syms[0].Range; r.Start.Line != 0 || r.End.Line < 3 {
		t.Errorf("跨行的字面量没被整条圈进来：%+v", r)
	}
}

func TestOutlineRecoversUnfinishedBrackets(t *testing.T) {
	// Unclosed brackets are normal mid-typing: add the closing bracket before computing, and the outline must not disappear.
	syms := Outline("p.nf", "class Note {\n")
	if len(syms) != 1 || syms[0].Name != "Note" {
		t.Fatalf("没闭合的 class 该照样列出来，得到 %+v", namesOf(syms))
	}
	// When no structure can be added (unterminated string), answer empty: there is no reliable structure to list on screen.
	if syms := Outline("p.nf", "let a:string = \"甲\n"); syms != nil {
		t.Errorf("字符串没收尾就该答空，得到 %v", namesOf(syms))
	}
}

func TestServeAnswersDocumentSymbols(t *testing.T) {
	const uri = "file:///p/nf/sample.nf"
	msgs := exchange(t,
		frame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{}}}`),
		frame(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"`+uri+
			`","languageId":"nf","version":1,"text":"method twice(n:int):int {\n    return n * 2\n}\n"}}}`),
		frame(`{"jsonrpc":"2.0","id":4,"method":"textDocument/documentSymbol","params":{"textDocument":{"uri":"`+uri+`"}}}`),
		frame(`{"jsonrpc":"2.0","id":9,"method":"shutdown"}`),
		frame(`{"jsonrpc":"2.0","method":"exit"}`))

	var res initResult
	if err := json.Unmarshal(replyOf(t, msgs, "1").Result, &res); err != nil {
		t.Fatalf("initialize 的答复形状不对：%v", err)
	}
	if !res.Capabilities.DocumentSymbolProvider {
		t.Error("initialize 没答应 documentSymbolProvider：编辑器就不会问大纲")
	}
	var syms []DocumentSymbol
	if err := json.Unmarshal(replyOf(t, msgs, "4").Result, &syms); err != nil {
		t.Fatalf("大纲的答复形状不对：%v", err)
	}
	if len(syms) != 1 || syms[0].Name != "twice" {
		t.Fatalf("答复里没有 twice：%+v", syms)
	}
}

func namesOf(syms []DocumentSymbol) []string {
	out := make([]string, 0, len(syms))
	for _, s := range syms {
		out = append(out, s.Name)
	}
	return out
}
