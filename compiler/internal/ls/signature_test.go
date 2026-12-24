// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// signature_test.go pins parameter help: what a declared function or method, a standard-library
// action and a member on a particular container each answer, which slot the cursor sits in, that an
// unrecognised callee answers "no help", and that initialize sends the trigger characters.
package ls

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestSignatureHelpForOwnFunction(t *testing.T) {
	const text = `method twice(n:int):int {
    return n * 2
}
console.print(twice(1))
`
	// The cursor is a bit after the left parenthesis of `twice(`: the position of that one
	// argument in `console.print(twice(1))`.
	help := SignatureHelpInfo("p.nf", text, Position{Line: 3, Character: 20})
	if help == nil {
		t.Fatal("no parameter help given in twice(")
	}
	if len(help.Signatures) != 1 {
		t.Fatalf("there should be only one line of signature: %+v", help.Signatures)
	}
	if got := help.Signatures[0].Label; got != "twice(n: int): int" {
		t.Errorf("the signature line is wrong: got %q", got)
	}
	if got := help.Signatures[0].Parameters; len(got) != 1 || got[0].Label != "n: int" {
		t.Errorf("each slot is not listed: %+v", got)
	}
	if help.ActiveParameter != 0 {
		t.Errorf("the cursor is in the first slot, activeParameter should be 0, got %d", help.ActiveParameter)
	}
}

func TestSignatureHelpCountsCommasAtThisLevel(t *testing.T) {
	const text = `method between(a:int, b:int):int {
    return a + b
}
let k:int = between(1, 2)
`
	help := SignatureHelpInfo("p.nf", text, Position{Line: 3, Character: 23})
	if help == nil {
		t.Fatal("no parameter help given in between(")
	}
	if help.ActiveParameter != 1 {
		t.Errorf("after the comma it should point to the second slot, got %d (signature %+v)", help.ActiveParameter, help.Signatures[0])
	}
	if got := help.Signatures[0].Parameters; len(got) != 2 || got[1].Label != "b: int" {
		t.Errorf("the two slots are not listed: %+v", got)
	}
	// Nesting another call inside the parentheses: the inner comma does not count for this one.
	inner := SignatureHelpInfo("p.nf", text, Position{Line: 3, Character: 20})
	if inner == nil {
		t.Fatal("the cursor a bit to the right of the left parenthesis should also have help")
	}
	if inner.ActiveParameter != 0 {
		t.Errorf("before the first argument it should be slot 0, got %d", inner.ActiveParameter)
	}
}

func TestSignatureHelpForStdGroupAndContainerMember(t *testing.T) {
	const printText = `console.print("甲", "乙")
`
	help := SignatureHelpInfo("p.nf", printText, Position{Line: 0, Character: 18})
	if help == nil {
		t.Fatal("no parameter help given in console.print(")
	}
	if !strings.HasPrefix(help.Signatures[0].Label, "console.print(") {
		t.Errorf("the signature head of the group action is wrong: %q", help.Signatures[0].Label)
	}
	if got := help.Signatures[0].Parameters; len(got) != 1 || !strings.HasPrefix(got[0].Label, "...") {
		t.Errorf("the variadic kind should list only one slot (`...values`): %+v", got)
	}
	if help.ActiveParameter != 0 {
		t.Errorf("一格也只有一个可指的位置，得到 %d", help.ActiveParameter)
	}

	const memberText = `let xs:list<int> = [1]
xs.add(2)
`
	help = SignatureHelpInfo("p.nf", memberText, Position{Line: 1, Character: 7})
	if help == nil {
		t.Fatal("xs.add( 里没有给出参数提示")
	}
	if !strings.Contains(help.Signatures[0].Label, "add(") {
		t.Errorf("具体容器上的成员签名不对：%q", help.Signatures[0].Label)
	}
	if got := help.Signatures[0].Parameters; len(got) == 0 || got[0].Label == "" {
		t.Errorf("这一格没列出来：%+v", got)
	}
}

func TestSignatureHelpStaysQuietWhenItCannotTell(t *testing.T) {
	// An unrecognised name: show nothing rather than guessing a signature.
	if help := SignatureHelpInfo("p.nf", "nope(1)\n", Position{Line: 0, Character: 5}); help != nil {
		t.Errorf("认不出的调用不该有提示：%+v", help)
	}
	// The cursor is not inside parentheses.
	if help := SignatureHelpInfo("p.nf", "let a:int = 1\n", Position{Line: 0, Character: 10}); help != nil {
		t.Errorf("不在调用里不该有提示：%+v", help)
	}
	// The opening parenthesis has not been typed yet.
	if help := SignatureHelpInfo("p.nf", "twice\n", Position{Line: 0, Character: 5}); help != nil {
		t.Errorf("括号没打开不该有提示：%+v", help)
	}
}

func TestServeAnswersSignatureHelp(t *testing.T) {
	const uri = "file:///p/nf/sample.nf"
	msgs := exchange(t,
		frame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{}}}`),
		frame(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"`+uri+
			`","languageId":"nf","version":1,"text":"method twice(n:int):int {\n    return n * 2\n}\nconsole.print(twice(\n"}}}`),
		frame(`{"jsonrpc":"2.0","id":4,"method":"textDocument/signatureHelp","params":{"textDocument":{"uri":"`+uri+
			`"},"position":{"line":3,"character":20}}}`),
		frame(`{"jsonrpc":"2.0","id":9,"method":"shutdown"}`),
		frame(`{"jsonrpc":"2.0","method":"exit"}`))

	var res initResult
	if err := json.Unmarshal(replyOf(t, msgs, "1").Result, &res); err != nil {
		t.Fatalf("initialize 的答复形状不对：%v", err)
	}
	sh := res.Capabilities.SignatureHelpProvider
	if sh == nil || len(sh.TriggerCharacters) == 0 {
		t.Fatalf("initialize 没答应 signatureHelpProvider 或没给触发键：%+v", sh)
	}
	var help SignatureHelp
	if err := json.Unmarshal(replyOf(t, msgs, "4").Result, &help); err != nil {
		t.Fatalf("参数提示的答复形状不对：%v", err)
	}
	if len(help.Signatures) != 1 || help.Signatures[0].Label != "twice(n: int): int" {
		t.Fatalf("答复里没有那一行签名：%+v", help.Signatures)
	}
}

func TestSignatureHelpNamedArguments(t *testing.T) {
	const text = `method connect(host:string, port:int = 443, timeout:int = 5000, secure:boolean = false) {
}
connect("example.com", timeout: 10000, secure: true)
`
	// Cursor inside `timeout: 10000` -> ActiveParameter should be 2 (timeout).
	help := SignatureHelpInfo("p.nf", text, Position{Line: 2, Character: 33})
	if help == nil {
		t.Fatal("expected signature help inside named argument")
	}
	if help.ActiveParameter != 2 {
		t.Errorf("expected ActiveParameter=2 for timeout:, got %d", help.ActiveParameter)
	}
	// Cursor inside `secure: true` -> ActiveParameter should be 3 (secure).
	help2 := SignatureHelpInfo("p.nf", text, Position{Line: 2, Character: 48})
	if help2 == nil {
		t.Fatal("expected signature help inside second named argument")
	}
	if help2.ActiveParameter != 3 {
		t.Errorf("expected ActiveParameter=3 for secure:, got %d", help2.ActiveParameter)
	}
}

func TestSignatureHelpAndLSPForTake(t *testing.T) {
	const text = `class Job { n:int }
method enqueue(take job:Job, priority:int = 1) {
    console.print(job.n, priority)
}
let j:Job = new Job(n: 1)
enqueue(job: take j)
`
	// Signature help shows `take job: Job` and resolves named `job: take j` to slot 0.
	help := SignatureHelpInfo("/p/t.nf", text, Position{Line: 5, Character: 18})
	if help == nil || len(help.Signatures) != 1 {
		t.Fatalf("expected signature help for enqueue(job: take j), got %+v", help)
	}
	if got := help.Signatures[0].Label; got != "enqueue(take job: Job, priority: int = 1)" {
		t.Fatalf("unexpected signature label: %q", got)
	}
	if help.ActiveParameter != 0 {
		t.Fatalf("expected ActiveParameter=0 for job: take j, got %d", help.ActiveParameter)
	}

	// Formatting preserves clean spacing around `take` in declarations, bindings, and named args.
	unformatted := "class Job {\nn:int\n}\nmethod enqueue(take   job:Job) {\nlet b:Job = take   job\nconsole.print(b.n)\n}\n"
	edits := Formatting("/p/t.nf", unformatted, FormattingOptions{TabSize: 4, InsertSpaces: true})
	if len(edits) != 1 {
		t.Fatalf("expected 1 formatting edit, got %d", len(edits))
	}
	if !strings.Contains(edits[0].NewText, "method enqueue(take job:Job)") ||
		!strings.Contains(edits[0].NewText, "let b:Job = take job") {
		t.Fatalf("unexpected formatted output:\n%s", edits[0].NewText)
	}

	// Find references includes `j` inside `enqueue(job: take j)`.
	refs := References("/p/t.nf", text, Position{Line: 4, Character: 4}, true)
	if len(refs) != 2 {
		t.Fatalf("expected 2 references for j (declaration + take j), got %d: %+v", len(refs), refs)
	}
}
