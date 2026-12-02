// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// definition_test.go pins go-to-definition - which file and line a name resolves to - and
// whether initialize reports the capability and answers in the protocol's own shape.
package ls

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDefinitionOfLocalAndFunction(t *testing.T) {
	const text = `method twice(n:int):int {
    return n * 2
}

let total:int = 4
console.print(twice(total))
`
	locs := Definition("p.nf", text, Position{Line: 5, Character: 15})
	if len(locs) != 1 {
		t.Fatalf("the definition of twice was not found: %v", locs)
	}
	if locs[0].Range.Start.Line != 0 {
		t.Fatalf("twice should point to line 1, got %+v", locs[0])
	}
	locs = Definition("p.nf", text, Position{Line: 5, Character: 21})
	if len(locs) != 1 || locs[0].Range.Start.Line != 4 {
		t.Fatalf("total should point to line 5, got %v", locs)
	}
}

func TestDefinitionUnknownNameIsSilent(t *testing.T) {
	if locs := Definition("p.nf", "console.print(1)\n", Position{Line: 0, Character: 8}); len(locs) != 0 {
		t.Fatalf("a standard library group name is not written on a line in the source, should not point there: %v", locs)
	}
}

func TestServeAnswersDefinition(t *testing.T) {
	const uri = "file:///p/nf/sample.nf"
	const text = "let total:int = 4\\nconsole.print(total)\\n"
	msgs := exchange(t,
		frame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{}}}`),
		frame(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"`+uri+`","languageId":"nf","version":1,"text":"`+text+`"}}}`),
		frame(`{"jsonrpc":"2.0","id":4,"method":"textDocument/definition","params":{"textDocument":{"uri":"`+uri+`"},"position":{"line":1,"character":15}}}`),
		frame(`{"jsonrpc":"2.0","id":9,"method":"shutdown"}`),
		frame(`{"jsonrpc":"2.0","method":"exit"}`))

	var res initResult
	if err := json.Unmarshal(replyOf(t, msgs, "1").Result, &res); err != nil {
		t.Fatalf("the shape of the initialize reply is wrong: %v", err)
	}
	if !res.Capabilities.DefinitionProvider {
		t.Error("initialize did not agree to definitionProvider: the editor will not send go-to-definition requests")
	}

	var locs []Location
	if err := json.Unmarshal(replyOf(t, msgs, "4").Result, &locs); err != nil {
		t.Fatalf("the shape of the go-to-definition reply is wrong: %v", err)
	}
	if len(locs) != 1 || locs[0].Range.Start.Line != 0 {
		t.Fatalf("total should point to line 1, got %v", locs)
	}
	if !strings.HasPrefix(locs[0].URI, "file:///") {
		t.Errorf("the file in the reply must be written as a file: URI, got %q", locs[0].URI)
	}
}
