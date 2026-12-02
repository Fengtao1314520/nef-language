// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// dbg_test.go pins the debugger's first position: in a debug build, each statement gets an extra
// checkpoint before it, carrying its file and line/column; without this switch, the intermediate
// code is byte-for-byte identical to today (all 507 tests take the non-debug path).
package lower_test

import (
	"fmt"
	"sort"
	"strings"
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/lower"
	"neflang.org/nf/internal/parser"
)

// dbgSrc has three statements: two in the function body (lines 2, 3), one at top level (line 6).
const dbgSrc = "method twice(n: int): int {\n    let m: int = n * 2\n    return m\n}\n\nconsole.print(twice(3))\n"

func front(t *testing.T, src string, debug bool) *ir.Prog {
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

// marks collects all checkpoints, shaped as "file:line:col", and checks the numbering along the
// way: the host side uses it as an index, and one number matching two places means the breakpoint
// would stop in the wrong place.
func marks(t *testing.T, p *ir.Prog) []string {
	t.Helper()
	var out []string
	seen := map[int]bool{}
	for _, f := range p.Funcs {
		for _, in := range f.Body {
			d, ok := in.(*ir.Dbg)
			if !ok {
				continue
			}
			if seen[d.ID] {
				t.Fatalf("checkpoint number %d used twice", d.ID)
			}
			seen[d.ID] = true
			out = append(out, fmt.Sprintf("%s:%d:%d", d.File, d.Line, d.Col))
		}
	}
	sort.Strings(out)
	return out
}

func TestDebugBuildMarksEveryStatement(t *testing.T) {
	if got := marks(t, front(t, dbgSrc, false)); len(got) != 0 {
		t.Fatalf("checkpoints inserted without debug: %v", got)
	}

	want := []string{"t.nf:2:5", "t.nf:3:5", "t.nf:6:9"}
	// The one on line 6 does not start at column 1, but at column 9: the position of an
	// expression statement follows that call token; the parser sets Call.Pos at the member name
	// position (parser.go:1117), and the checker pointing wrong also points to the same position.
	// The debugger's arrow and the error landing on the same position is better than forcing it to
	// the line start.
	have := marks(t, front(t, dbgSrc, true))
	if strings.Join(have, " ") != strings.Join(want, " ") {
		t.Fatalf("checkpoints wrong\nwant: %v\ngot: %v", want, have)
	}
}

// Checkpoints report positions only and compute nothing: with the dbg lines removed, the IR with and without them must be byte-for-byte identical.
func TestDebugBuildAddsNothingButCheckpoints(t *testing.T) {
	plain := ir.Dump(front(t, dbgSrc, false))
	dbg := ir.Dump(front(t, dbgSrc, true))

	var kept []string
	n := 0
	for _, line := range strings.Split(dbg, "\n") {
		if strings.HasPrefix(line, "  dbg #") {
			n++
			continue
		}
		kept = append(kept, line)
	}
	if n == 0 {
		t.Fatal("一份 dbg 中间码里连一条检查点都没有，这条测试就成了空转")
	}
	if got := strings.Join(kept, "\n"); got != plain {
		t.Errorf("去掉检查点之后与不开 debug 的那一份对不上：\n%s", firstDiff(got, plain))
	}
}

// Stopping must let the debugger read local values, so each frame needs a table of "slot number →
// name and shape". Today that table only lives in lowering's scopes and is dropped by lower.go's close, so the backend cannot see it.
func TestFrameRecordsItsLocals(t *testing.T) {
	const src = "method twice(n: int): int {\n    let m: int = n * 2\n    let s: string = \"甲\"\n    let f: float = 1.5\n    return m\n}\n"

	p := front(t, src, true)
	var twice *ir.Func
	for _, f := range p.Funcs {
		if f.Name == "twice" {
			twice = f
		}
	}
	if twice == nil {
		t.Fatalf("降级结果里找不到 twice：%+v", p.Funcs)
	}
	byName := map[string]ir.Local{}
	for _, l := range twice.Locals {
		byName[l.Name] = l
	}
	for name, want := range map[string]string{"n": "int", "m": "int", "s": "handle", "f": "float"} {
		got, ok := byName[name]
		if !ok {
			t.Errorf("帧上没记下 %s：%+v", name, twice.Locals)
			continue
		}
		if got.Kind != want {
			t.Errorf("%s 的形状记成 %q，要 %q", name, got.Kind, want)
		}
		if got.Slot < 0 || got.Slot >= twice.Slots {
			t.Errorf("%s 的槽号 %d 不在这一帧的 %d 格里", name, got.Slot, twice.Slots)
		}
	}
	if s := byName["s"]; s.Type != "string" {
		t.Errorf("给人看的那一种写法该是 string，得到 %q", s.Type)
	}
}

// Top-level statements belong to no frame: the editor "static" column lists them using the name table left behind by lowering.
func TestDebugBuildRecordsStaticNames(t *testing.T) {
	const src = "let k: int = 21\nconst limit: int = 8\nlet tag: string = \"甲\"\nlet xs: list<int> = [1, 2]\nmethod twice(n: int): int {\n    return n * 2\n}\n"

	p := front(t, src, true)
	byName := map[string]ir.GlobalName{}
	for _, n := range p.Names {
		if _, dup := byName[n.Name]; dup {
			t.Fatalf("%s 记了两回：%+v", n.Name, p.Names)
		}
		byName[n.Name] = n
	}
	for name, want := range map[string]string{"k": "int", "limit": "int", "tag": "handle", "xs": "handle"} {
		got, ok := byName[name]
		if !ok {
			t.Errorf("静态名字表里没有 %s：%+v", name, p.Names)
			continue
		}
		if got.Kind != want {
			t.Errorf("%s 的形状记成 %q，要 %q", name, got.Kind, want)
		}
		if got.File != "t.nf" || got.Line < 1 || got.Line > 4 {
			t.Errorf("%s 写在哪一行记成 %s:%d", name, got.File, got.Line)
		}
		// The slot number is the index into codegen's Global table; an out-of-range value makes the debugger read a slot that does not exist.
		if got.Slot < 0 || got.Slot >= p.Globals {
			t.Errorf("%s 的槽号 %d 不在 %d 个静态槽里", name, got.Slot, p.Globals)
		}
	}
	if got := byName["tag"].Type; got != "string" {
		t.Errorf("给人看的那一种写法该是 string，得到 %q", got)
	}
	if plain := front(t, src, false); len(plain.Names) != 0 {
		t.Errorf("没开 debug 也记了静态名字：%+v", plain.Names)
	}
}

func nameDup(name string) string { return name }

func firstDiff(a, b string) string {
	la, lb := strings.Split(a, "\n"), strings.Split(b, "\n")
	for i := 0; i < len(la) || i < len(lb); i++ {
		var x, y string
		if i < len(la) {
			x = la[i]
		}
		if i < len(lb) {
			y = lb[i]
		}
		if x != y {
			return fmt.Sprintf("第 %d 行起不同：\n  开：  %q\n  不开：%q", i+1, x, y)
		}
	}
	return ""
}
