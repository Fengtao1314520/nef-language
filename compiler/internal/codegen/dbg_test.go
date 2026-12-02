// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// dbg_test.go pins two things on the emit side: in a debug build, every checkpoint is turned
// into machine code and its position is recorded; without debug, neither the data segment nor the
// code should grow by a single byte (the 507 tests measure today's shape).
package codegen_test

import (
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/codegen"
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/lower"
	"neflang.org/nf/internal/parser"
)

const src = "method twice(n: int): int {\n    let m: int = n * 2\n    return m\n}\n\nconsole.print(twice(3))\n"

func front(t *testing.T, debug bool) *ir.Prog {
	t.Helper()
	toks, err := lexer.Lex(src)
	if err != nil {
		t.Fatalf("lex: %v", err)
	}
	f, err := parser.Parse("t.nf", toks)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	prog := &check.Program{Files: []*ast.File{f}, Entry: "t.nf", Debug: debug}
	errs, facts := check.RunWithFacts(prog, true)
	if len(errs) > 0 {
		t.Fatalf("frontend: %v", errs)
	}
	p, err := lower.Run(prog, facts)
	if err != nil {
		t.Fatalf("lower: %v", err)
	}
	return p
}

func emit(t *testing.T, p *ir.Prog) (*codegen.Linker, *codegen.DataLayout, int) {
	t.Helper()
	l := codegen.NewLinker()
	d := codegen.BuildData(p)
	entry, err := codegen.Emit(p, l, d)
	if err != nil {
		t.Fatalf("emit: %v\n%s", err, ir.Dump(p))
	}
	return l, d, entry
}

func TestDebugSitesAreRecorded(t *testing.T) {
	plain, plainData, _ := emit(t, front(t, false))
	if got := plain.Sites(); len(got) != 0 {
		t.Fatalf("checkpoints recorded without debug: %+v", got)
	}

	l, d, _ := emit(t, front(t, true))
	got := l.Sites()
	if len(got) != 3 {
		t.Fatalf("should have three checkpoints (two in the function body, one at top level), got %d: %+v", len(got), got)
	}
	for _, s := range got {
		if s.File != "t.nf" {
			t.Errorf("file recorded wrong: %+v", s)
		}
		if s.ID == 0 || s.Offset < 0 {
			t.Errorf("checkpoint missing id or offset: %+v", s)
		}
	}
	// Line number set: lines 2 and 3 are in the twice position, line 6 is in the top-level
	// position.
	seen := map[int]bool{}
	for _, s := range got {
		seen[s.Line] = true
	}
	for _, line := range []int{2, 3, 6} {
		if !seen[line] {
			t.Errorf("line %d has no checkpoint: %+v", line, got)
		}
	}
	// The data section gains only the host pointer for those slots, eight bytes each; with debug off not one slot is added.
	if d.DbgHost != len(d.User)-8 {
		t.Errorf("宿主指针那一格该在数据段最尾，得到 %d，数据段长 %d", d.DbgHost, len(d.User))
	}
	if len(d.User) != len(plainData.User)+8 {
		t.Errorf("开了 debug 数据段多了 %d 字节，只该多那一格", len(d.User)-len(plainData.User))
	}
}

// Checkpoint offsets within one program must follow the order in the code: breakpoints and single
// stepping look up this table in both directions.
func TestDebugSiteOffsetsAscendWithinAFunction(t *testing.T) {
	l, _, _ := emit(t, front(t, true))
	var lastID, lastOff = 0, -1
	for _, s := range l.Sites() {
		if s.Func != "twice" {
			continue
		}
		if s.ID <= lastID || s.Offset <= lastOff {
			t.Errorf("twice 里的检查点没按先后排：%+v 在前一条 %+v/%+v 之后", s, lastID, lastOff)
		}
		lastID, lastOff = s.ID, s.Offset
	}
}
