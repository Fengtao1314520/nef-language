// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

// Dual-position diagnostics for ownership errors. The primary squiggle stays on the illegal
// reuse; Related carries every place a branch may have handed the value over.

import (
	"testing"

	"neflang.org/nf/internal/ast"
)

const handoverMsg = "has already been handed out, this name cannot be written again"

func handoverErr(t *testing.T, errs []Error) Error {
	t.Helper()
	for _, e := range errs {
		if len(e.Msg) > len(handoverMsg) && e.Msg[len(e.Msg)-len(handoverMsg):] == handoverMsg {
			return e
		}
	}
	t.Fatalf("没有报出“已交出”错误：%v", msgs(errs))
	return Error{}
}

func TestHandoverRelatedIsFirstHandoverSite(t *testing.T) {
	const src = "class Bag {\n    n:int\n}\nlet b:Bag = new Bag(n: 1)\nlet keep:list<Bag> = [take b]\nconsole.print(b)\n"
	errs := Run(&Program{Files: []*ast.File{mustFile(t, "t.nf", src)}, Entry: "t.nf"})
	e := handoverErr(t, errs)
	if e.Line != 6 || e.Col != 15 {
		t.Fatalf("expected illegal reuse at 6:15, got %d:%d", e.Line, e.Col)
	}
	if len(e.Related) != 1 {
		t.Fatalf("expected 1 related handover site, got %d: %+v", len(e.Related), e.Related)
	}
	r := e.Related[0]
	if r.File != "t.nf" || r.Line != 5 || r.Col != 28 {
		t.Fatalf("expected first handover site at t.nf:5:28, got %+v", r)
	}
	if r.Msg != "'b' was handed out here" {
		t.Fatalf("unexpected related message: %q", r.Msg)
	}
}

func TestHandoverRelatedAcrossFiles(t *testing.T) {
	// Named imports reset the bare-name ledger, so exercise the cross-file state directly:
	// the handover was recorded while c.file pointed at a.nf, the reuse is now reported in b.nf.
	b := mustFile(t, "b.nf", "console.print(b)\n")
	c := &Checker{file: b, moved: map[string]moveInfo{}}
	c.moved["b"] = moveInfo{moved: true,
		origins: []RelatedInfo{handoverAt("a.nf", ast.Pos{Line: 5, Col: 23}, "b")}}
	n := &ast.Name{Pos: ast.Pos{Line: 2, Col: 15}, Text: "b"}
	if c.usable(n, Type{}) {
		t.Fatal("已经交出的名字不该通过检查")
	}
	if len(c.errs) != 1 {
		t.Fatalf("应该只有一条诊断，得到 %d 条", len(c.errs))
	}
	e := c.errs[0]
	if e.File != "b.nf" || e.Line != 2 || e.Col != 15 {
		t.Fatalf("复用点应在 b.nf:2:15，得到 %s:%d:%d", e.File, e.Line, e.Col)
	}
	if len(e.Related) != 1 || e.Related[0].File != "a.nf" || e.Related[0].Line != 5 || e.Related[0].Col != 23 {
		t.Fatalf("初次交出点应指向 a.nf:5:23，得到 %+v", e.Related)
	}
}

func TestHandoverRelatedBothBranches(t *testing.T) {
	const src = "class Bag {\n    n:int\n}\nlet b:Bag = new Bag(n: 1)\n" +
		"if (true) {\n    let keep:list<Bag> = [take b]\n    console.print(length(keep))\n" +
		"} else {\n    let more:list<Bag> = [take b]\n    console.print(length(more))\n}\nconsole.print(b)\n"
	e := handoverErr(t, Run(&Program{Files: []*ast.File{mustFile(t, "t.nf", src)}, Entry: "t.nf"}))
	if len(e.Related) != 2 {
		t.Fatalf("expected 2 related handover sites, got %d: %+v", len(e.Related), e.Related)
	}
	want := map[string]bool{"t.nf:6:32": true, "t.nf:9:32": true}
	for _, r := range e.Related {
		key := r.File + ":" + itoa(r.Line) + ":" + itoa(r.Col)
		delete(want, key)
	}
	if len(want) != 0 {
		t.Fatalf("branch handover sites mismatch, remaining %v; got %+v", want, e.Related)
	}
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}
