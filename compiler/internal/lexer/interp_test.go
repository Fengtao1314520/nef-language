// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lexer

import "testing"

func TestLexInterpString(t *testing.T) {
	toks, err := Lex(`let s:string = $"hi {name}, {{x}}={1 + 2}, q={"a"}"`)
	if err != nil {
		t.Fatalf("unexpected lex error: %v", err)
	}
	found := false
	for _, tok := range toks {
		if tok.Kind == Interp {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected Interp token in %+v", toks)
	}

	// Regular identifier starting with '$' must remain a Name token.
	toks, err = Lex(`$foo`)
	if err != nil || len(toks) == 0 || toks[0].Kind != Name || toks[0].Text != "$foo" {
		t.Fatalf("expected Name($foo), got %+v err=%v", toks, err)
	}

	// Unmatched '}' and unterminated strings must fail.
	for _, bad := range []string{`$"bad } brace"`, `$"unterminated`, `$"a {b`} {
		if _, err := Lex(bad); err == nil {
			t.Errorf("expected lex error for %q", bad)
		}
	}
}
