// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// repair_test.go pins what the repair may touch: missing closers get appended, balanced text
// is left alone, and an unterminated string is not repaired. The added tokens come after the
// original text, so every existing token keeps its line and column.
package ls

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/lexer"
)

func TestCloseOpenBracketsAppendsOnlyWhatIsMissing(t *testing.T) {
	for _, tc := range []struct {
		name, text, want string
	}{
		{"balanced text is left alone", "let a:int = 1\n", "let a:int = 1\n"},
		{"missing one right brace", "class Note {\n", "class Note {\n}\n"},
		{"brackets are appended in reverse order", "let xs:list<int> = [f(1\n", "let xs:list<int> = [f(1\n)\n]\n"},
		{"unterminated string is not touched", "let a:string = \"甲\n", "let a:string = \"甲\n"},
	} {
		if got := closeOpenBrackets(tc.text); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestRepairKeepsEarlierTokensInPlace(t *testing.T) {
	const text = "method twice(n:int):int {\n    return twice(\n"
	fixed := closeOpenBrackets(text)
	before := tokensOf(text)
	after := tokensOf(fixed)
	if len(after) <= len(before) {
		t.Fatalf("after repair there should be more tokens: originally %d, now %d", len(before), len(after))
	}
	for i := range before {
		if before[i].Line != after[i].Line || before[i].Col != after[i].Col || before[i].Text != after[i].Text {
			t.Fatalf("the %dth token was moved: %+v vs %+v", i+1, before[i], after[i])
		}
	}
	if !strings.HasSuffix(fixed, ")\n}\n") {
		t.Errorf("the repaired content is wrong: %q", fixed)
	}
}

// tokensOf lexes one text, keeping whatever came out when the lexer stopped early.
func tokensOf(text string) []lexer.Tok {
	toks, _ := lexer.Lex(text)
	out := make([]lexer.Tok, 0, len(toks))
	for _, tk := range toks {
		if tk.Kind == lexer.EOF {
			continue
		}
		out = append(out, tk)
	}
	return out
}
