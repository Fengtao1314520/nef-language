// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package ls

import (
	"strings"
	"testing"
)

func TestTaggedEnumCompletionDiagnosticsDefinitionAndFormatting(t *testing.T) {
	const enumDef = `enum TaskState {
    Pending
    Failed(code:int, message:string)
}
`
	// 1. Dot completion on a tagged enum lists unit and payload variants with signatures.
	compSrc := enumDef + "let s:TaskState = TaskState.\n"
	items := Completion("/p/t.nf", compSrc, cursorAfter(compSrc, "TaskState."))
	if d := detailOf(items, "Pending"); d != "Pending: TaskState" {
		t.Fatalf("expected Pending completion detail, got %q", d)
	}
	if d := detailOf(items, "Failed"); d != "Failed(code: int, message: string): TaskState" {
		t.Fatalf("expected Failed completion detail, got %q", d)
	}

	// 2. Non-exhaustive switch diagnostic is surfaced via LSP Diagnostics.
	badSwitch := enumDef + `let s:TaskState = TaskState.Pending
switch (s) {
    case Pending:
        console.print(1)
}
`
	d := onlyDiag(t, "/p/t.nf", badSwitch)
	if !strings.Contains(d.Message, "missing variant(s): Failed") {
		t.Fatalf("expected non-exhaustive switch diagnostic, got %q", d.Message)
	}

	// 3. Go-to-definition on tagged enum variant jumps to its declaration inside enum.
	useSrc := enumDef + `let s:TaskState = TaskState.Failed(code: 500, message: "err")
switch (s) {
    case Pending:
        console.print(0)
    case Failed(code, msg):
        console.print(code, msg)
}
`
	locs := Definition("/p/t.nf", useSrc, cursorOn(useSrc, "Failed(code: 500"))
	if len(locs) != 1 {
		t.Fatalf("expected 1 definition location for TaskState.Failed, got %+v", locs)
	}
	if locs[0].Range.Start.Line != 2 {
		t.Fatalf("expected Failed definition on line 2, got line %d", locs[0].Range.Start.Line)
	}

	// 4. Formatting preserves clean layout for tagged enum and `case Ok(take d):`.
	unfmt := "enum Option<T> {\nNone\nSome(value:T)\n}\nmethod f(take o:Option<int>) {\nswitch (o) {\ncase Some(take   v):\nconsole.print(v)\ncase None:\nconsole.print(0)\n}\n}\n"
	edits := Formatting("/p/t.nf", unfmt, FormattingOptions{TabSize: 4, InsertSpaces: true})
	if len(edits) != 1 {
		t.Fatalf("expected 1 formatting edit, got %d", len(edits))
	}
	if !strings.Contains(edits[0].NewText, "case Some(take v):") ||
		!strings.Contains(edits[0].NewText, "Some(value:T)") {
		t.Fatalf("unexpected formatted tagged enum output:\n%s", edits[0].NewText)
	}
}
