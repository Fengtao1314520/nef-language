// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// tokens_test.go pins semantic colours: which kind a declared name, a parameter, a field, a
// call site and a field read each report, that keywords and built-in names are never reported (the
// grammar owns those), and that initialize's legend and the numbers sent share one convention.
package ls

import (
	"encoding/json"
	"testing"
)

const tokensSample = `class Note {
    body:string
    method shout():string {
        return this.body
    }
}

method twice(n:int):int {
    return n * 2
}

let rows:list<int> = [1]
console.print(twice(1), rows)
`

// oneToken is one decoded token: position, length, kind and modifiers.
type oneToken struct {
	line, char, length, kind, modifiers int
}

// decodeTokens turns the protocol's deltas back into absolute positions so each token can be
// compared one by one.
func decodeTokens(t *testing.T, data []int) []oneToken {
	t.Helper()
	if len(data)%5 != 0 {
		t.Fatalf("the semantic tokens data is not in groups of five: %d numbers", len(data))
	}
	out := make([]oneToken, 0, len(data)/5)
	line, char := 0, 0
	for i := 0; i < len(data); i += 5 {
		line += data[i]
		if data[i] == 0 {
			char += data[i+1]
		} else {
			char = data[i+1]
		}
		out = append(out, oneToken{line, char, data[i+2], data[i+3], data[i+4]})
	}
	return out
}

func (o oneToken) at(line, char, kind int) bool {
	return o.line == line && o.char == char && o.kind == kind
}

func TestU16ColWithLeadingBOM(t *testing.T) {
	s := newSource("\ufefflet rows:list<int> = [1]\n")
	if got := s.u16Col(1, 4); got != 1 {
		t.Errorf("first token after BOM should start at UTF-16 column 1, got %d", got)
	}
	if got := s.u16Col(1, 8); got != 5 {
		t.Errorf("column byte 7 should be UTF-16 column 5, got %d", got)
	}
}

func TestSemanticTokensClassifyNames(t *testing.T) {
	list := decodeTokens(t, SemanticTokens("p.nf", tokensSample))
	wants := []struct {
		what               string
		line, char, kind   int
		wantDeclarationMod bool
	}{
		{"the class name", 0, 6, tokType.class, true},
		{"the field name", 1, 4, tokType.property, true},
		{"the method name", 2, 11, tokType.method, true},
		{"the function name", 7, 7, tokType.function, true},
		{"the parameter name", 7, 13, tokType.parameter, true},
		{"the top-level let name", 11, 4, tokType.globalVar, true},
	}
	for _, w := range wants {
		var hit *oneToken
		for i := range list {
			if list[i].at(w.line, w.char, w.kind) {
				hit = &list[i]
			}
		}
		if hit == nil {
			t.Errorf("%s 没报成第 %d 档（第 %d 行第 %d 列）：%+v", w.what, w.kind, w.line+1, w.char+1, list)
			continue
		}
		declared := hit.modifiers&modDeclaration != 0
		if declared != w.wantDeclarationMod {
			t.Errorf("the declaration modifier of %s is wrong: %+v", w.what, hit)
		}
	}
}

func TestSemanticTokensClassifyUses(t *testing.T) {
	list := decodeTokens(t, SemanticTokens("p.nf", tokensSample))
	// The callee at a call site: the `twice` in `twice(1)` on line 12, starting at column 14.
	var callHit *oneToken
	for i := range list {
		if list[i].at(12, 14, tokType.function) {
			callHit = &list[i]
		}
	}
	if callHit == nil {
		t.Fatalf("调用点上的 twice 没报成 function：%+v", list)
	}
	if callHit.modifiers&modDeclaration != 0 {
		t.Errorf("调用点不是声明，不该带 declaration：%+v", callHit)
	}
	// A field read in `this.body`: in line 4 (`        return this.body`) `body` starts at column 21.
	var fieldHit *oneToken
	for i := range list {
		if list[i].at(3, 20, tokType.property) {
			fieldHit = &list[i]
		}
	}
	if fieldHit == nil {
		t.Fatalf("this.body 里的 body 没报成 property：%+v", list)
	}
	// The action in `console.print(`: a dot followed by an opening parenthesis, reported as method (line 13, column 9).
	var printHit *oneToken
	for i := range list {
		if list[i].at(12, 8, tokType.method) {
			printHit = &list[i]
		}
	}
	if printHit == nil {
		t.Fatalf("console.print 的 print 没报成 method：%+v", list)
	}
}

// the name after a dot comes from the checker: a method is a method, a field is a field, and
// appearance plays no part. The line p.body("item") does not compile (a field cannot be called), yet
// the checker still resolves body as a field, so the editor paints a field - the case where
// classifying by shape gets it wrong.
func TestSemanticTokensAskTheCheckerForMembers(t *testing.T) {
	const src = `class Note {
    body:string
    method shout():string {
        return this.body
    }
}

enum Color { red = 1, blue = 2 }

let p:Note = new Note(body: "甲")
let c:Color = Color.red
p.body("乙")
console.print(p.shout(), p.body, c)
`
	list := decodeTokens(t, SemanticTokens("p.nf", src))
	wants := []struct {
		what       string
		line, char int
		kind       int
	}{
		{"自己写的方法的调用点", 12, 16, tokType.method},
		{"读出来的字段", 12, 27, tokType.property},
		{"字段后面写了左括号", 11, 2, tokType.property},
		{"枚举的成员", 10, 20, tokType.enumMember},
	}
	for _, w := range wants {
		var hit *oneToken
		for i := range list {
			if list[i].at(w.line, w.char, w.kind) {
				hit = &list[i]
			}
		}
		if hit == nil {
			t.Errorf("%s 没报成第 %d 档（第 %d 行第 %d 列）：%+v", w.what, w.kind, w.line+1, w.char+1, list)
		}
	}
}

func TestSemanticTokensReportBuiltinsAndKeywords(t *testing.T) {
	list := decodeTokens(t, SemanticTokens("p.nf", tokensSample))
	// Built-in type names are now reported as builtinType so themes can colour them independently.
	var listHit *oneToken
	for i := range list {
		if list[i].at(11, 9, tokType.builtinType) {
			listHit = &list[i]
		}
	}
	if listHit == nil {
		t.Errorf("内建类型名 list 没报成 builtinType：%+v", list)
	}
	// Group names are reported as namespace (groupName).
	var consoleHit *oneToken
	for i := range list {
		if list[i].at(12, 0, tokType.groupName) {
			consoleHit = &list[i]
		}
	}
	if consoleHit == nil {
		t.Errorf("组名 console 没报成 namespace：%+v", list)
	}
	// Keywords are reported as keyword.
	var letHit *oneToken
	for i := range list {
		if list[i].at(11, 0, tokType.keyword) {
			letHit = &list[i]
		}
	}
	if letHit == nil {
		t.Errorf("关键字 let 没报成 keyword：%+v", list)
	}
}

func TestSemanticTokensOnUnfinishedText(t *testing.T) {
	// Unclosed parenthesis: adding the closing bracket should still report the names already written.
	// Now that keywords are also reported, `class Note {` yields two tokens: `class` (keyword) and `Note` (class).
	if data := SemanticTokens("p.nf", "class Note {\n"); len(data) != 10 {
		t.Errorf("没闭合的 class 该报出 class 与 Note 两档，得到 %+v", data)
	}
	// Unterminated string: nothing is reported here, and the grammar-based colouring takes over.
	if data := SemanticTokens("p.nf", "let a:string = \"甲\n"); data != nil {
		t.Errorf("字符串没收尾就该答空，得到 %+v", data)
	}
}

func TestServeAnswersSemanticTokens(t *testing.T) {
	const uri = "file:///p/nf/sample.nf"
	msgs := exchange(t,
		frame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{}}}`),
		frame(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"`+uri+
			`","languageId":"nf","version":1,"text":"method twice(n:int):int {\n    return n * 2\n}\n"}}}`),
		frame(`{"jsonrpc":"2.0","id":4,"method":"textDocument/semanticTokens/full","params":{"textDocument":{"uri":"`+uri+`"}}}`),
		frame(`{"jsonrpc":"2.0","id":9,"method":"shutdown"}`),
		frame(`{"jsonrpc":"2.0","method":"exit"}`))

	var res initResult
	if err := json.Unmarshal(replyOf(t, msgs, "1").Result, &res); err != nil {
		t.Fatalf("initialize 的答复形状不对：%v", err)
	}
	legend := res.Capabilities.SemanticTokensProvider
	if legend == nil || !legend.Full || len(legend.Legend.TokenTypes) == 0 {
		t.Fatalf("initialize 没答应 semanticTokensProvider（或图例是空的）：%+v", legend)
	}
	var got SemanticTokensResult
	if err := json.Unmarshal(replyOf(t, msgs, "4").Result, &got); err != nil {
		t.Fatalf("语义着色的答复形状不对：%v", err)
	}
	if len(got.Data) == 0 || len(got.Data)%5 != 0 {
		t.Fatalf("twice 与 n 都没报出来：%+v", got.Data)
	}
	for i := 0; i < len(got.Data); i += 5 {
		if got.Data[i+3] >= len(legend.Legend.TokenTypes) {
			t.Fatalf("第 %d 组的种类序号 %d 出了图例的范围（图例 %d 条）", i/5+1, got.Data[i+3], len(legend.Legend.TokenTypes))
		}
	}
}
