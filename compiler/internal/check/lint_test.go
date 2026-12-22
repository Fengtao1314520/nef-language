// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/parser"
)

func parseSingleForLint(t *testing.T, src string) *Program {
	t.Helper()
	toks, err := lexer.Lex(src)
	if err != nil {
		t.Fatalf("lex failed: %v", err)
	}
	f, err := parser.Parse("lint_test.nf", toks)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	return &Program{Entry: "lint_test.nf", Files: []*ast.File{f}}
}

func TestLintDuplicateNumericConst(t *testing.T) {
	prog := parseSingleForLint(t, `const A:int = 42
const B:int = 42
const C:float = 42.0
const D:int = -1
const E:int = -1
`)
	warns := Lint(prog)
	if len(warns) != 2 {
		t.Fatalf("got %d warnings, want 2: %+v", len(warns), warns)
	}
	if !strings.Contains(warns[0].Msg, "duplicate const value 42") || !strings.Contains(warns[0].Msg, "'A'") {
		t.Fatalf("unexpected first warning: %+v", warns[0])
	}
	if len(warns[0].Related) != 1 || warns[0].Related[0].Line != 1 {
		t.Fatalf("expected related info pointing to line 1, got %+v", warns[0].Related)
	}
	if !strings.Contains(warns[1].Msg, "duplicate const value -1") || !strings.Contains(warns[1].Msg, "'D'") {
		t.Fatalf("unexpected second warning: %+v", warns[1])
	}
}

func TestLintDistinctNumericConstsNoWarning(t *testing.T) {
	prog := parseSingleForLint(t, `const A:int = 1
const B:int = 2
const C:float = 1.0
const S1:string = "ok"
const S2:string = "ok"
`)
	if warns := Lint(prog); len(warns) != 0 {
		t.Fatalf("expected 0 warnings, got %+v", warns)
	}
}
