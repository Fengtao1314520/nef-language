// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// workspace_test.go pins the two additions: workspace symbol search scans only open
// documents, and a message that is not JSON gets a parse-error reply instead of being dropped.
package ls

import (
	"encoding/json"
	"testing"
)

func TestServeAnswersWorkspaceSymbol(t *testing.T) {
	src := `class Note { body:string }
method twice(n:int):int {
    return n * 2
}
const limit:int = 3
`
	esc, _ := json.Marshal(src) // the text has newlines; escape as a JSON string before splicing into the message
	text := string(esc)
	msgs := exchange(t,
		frame(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"file:///p/ws.nf","languageId":"nf","version":1,"text":`+text+`}}}`),
		frame(`{"jsonrpc":"2.0","id":7,"method":"workspace/symbol","params":{"query":"tw"}}`),
	)
	var answer []SymbolInformation
	for _, m := range msgs {
		if string(m.ID) == "7" {
			if err := json.Unmarshal(m.Result, &answer); err != nil {
				t.Fatalf("cannot take apart the workspace/symbol reply: %v", err)
			}
		}
	}
	if len(answer) != 1 || answer[0].Name != "twice" {
		t.Fatalf("searching by tw should only find twice, got %+v", answer)
	}
	if answer[0].Location.URI != "file:///p/ws.nf" {
		t.Fatalf("the symbol points to the wrong file: %s", answer[0].Location.URI)
	}
}

func TestServeRepliesParseErrorForBrokenJSON(t *testing.T) {
	msgs := exchange(t, frame(`{"jsonrpc":"2.0",`))
	if len(msgs) != 1 || msgs[0].Error == nil || msgs[0].Error.Code != ErrParseError {
		t.Fatalf("broken JSON should reply with parse error %d, got %+v", ErrParseError, msgs)
	}
}
