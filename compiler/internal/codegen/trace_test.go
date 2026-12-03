// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// trace_test.go pins the shape of the call-chain table on the emit side: the number of rows,
// the order of rows, that the offset in position 0 really lands after the callee's call, and
// who each of the three text fields is.
//
// Each row in the table is 32 bytes: position 0 is the return address's offset in user code, and
// the next three are byte offsets from the table start (call-site position text, caller's name,
// callee's name). Those constants are not exported in the codegen package, so this test hard-codes
// the shape as an outside reader sees it; if the layout changes, update here too.
package codegen_test

import (
	"encoding/binary"
	"strings"
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/codegen"
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/lower"
	"neflang.org/nf/internal/parser"
	"neflang.org/nf/internal/runtime"
)

const (
	traceRowSize   = 32 // bytes per row
	traceRowCode   = 0  // return address position
	traceRowPos    = 8  // call-site position text position
	traceRowCaller = 16 // caller's name position
	traceRowCallee = 24 // callee's name position
)

// traceSrc has three calls to user functions: wrap calls twice once, and the top level calls
// wrap and twice once each.
// console.print is a built-in action and does not enter this table.
const traceSrc = "method twice(n: int): int {\n    return n * 2\n}\n\nmethod wrap(n: int): int {\n    return twice(n)\n}\n\nconsole.print(wrap(3) + twice(4))\n"

func traceFront(t *testing.T, src string) *ir.Prog {
	t.Helper()
	toks, err := lexer.Lex(src)
	if err != nil {
		t.Fatalf("lex: %v", err)
	}
	f, err := parser.Parse("t.nf", toks)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	prog := &check.Program{Files: []*ast.File{f}, Entry: "t.nf"}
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

// traceTextAt reads which string the position in row row of the table points to: that position
// stores a byte offset from the table start, and pointing there is a text object (byte count +
// code point count + RC slot + UTF-8 bytes).
func traceTextAt(d *codegen.DataLayout, row, cell int) string {
	obj := d.TraceBase + int(int64(binary.LittleEndian.Uint64(d.User[d.TraceBase+row*traceRowSize+cell:])))
	n := int(binary.LittleEndian.Uint64(d.User[obj:]))
	return string(d.User[obj+runtime.StrHead : obj+runtime.StrHead+n])
}

func traceCodeAt(d *codegen.DataLayout, row int) int {
	return int(int64(binary.LittleEndian.Uint64(d.User[d.TraceBase+row*traceRowSize+traceRowCode:])))
}

// TestTraceRowsCarryReturnAddresses is the main trunk of this step: the emit step, in the same
// order as BuildData, fills each row's position 0 with the first byte after that call. Three
// checks each pin one wrong way - offsets not increasing = the two sides count in different
// orders; the instruction is not a call = what was filled is not a return address; two calls to
// twice land differently = what was filled is a different call's position.
func TestTraceRowsCarryReturnAddresses(t *testing.T) {
	p := traceFront(t, traceSrc)
	l := codegen.NewLinker()
	d := codegen.BuildData(p)
	entry, err := codegen.Emit(p, l, d)
	if err != nil {
		t.Fatalf("发射：%v\n%s", err, ir.Dump(p))
	}
	userLen := l.Asm().PC() // before the runtime side is linked in, the length of user code
	ji, err := l.Jit(d.User, entry, 0)
	if err != nil {
		t.Fatalf("装配：%v", err)
	}
	code := ji.Img.Bytes // the full image after patching: code still starts at byte 0

	if d.TraceN != 3 {
		t.Fatalf("该有三项（wrap 里一次、顶层两次），得到 %d 项", d.TraceN)
	}
	if d.TraceBase < 0 {
		t.Fatalf("表没排出位置：%d", d.TraceBase)
	}
	var last = -1
	targets := make([]int, d.TraceN)
	for row := 0; row < d.TraceN; row++ {
		off := traceCodeAt(d, row)
		if off <= last {
			t.Fatalf("第 %d 项的返回地址 %#x 不比前一项 %#x 靠后：两边的顺序不一致", row, off, last)
		}
		last = off
		start := off - 5 // a direct call is five bytes: E8 plus rel32
		if start < 0 || off > userLen {
			t.Fatalf("第 %d 项的返回地址 %#x 落在用户代码之外（用户代码长 %#x）", row, off, userLen)
		}
		if got := code[start]; got != 0xE8 {
			t.Fatalf("第 %d 项的返回地址前面那一条不是直接调用：偏移 %#x 处是 %#02x", row, start, got)
		}
		rel := int(int32(binary.LittleEndian.Uint32(code[start+1:])))
		targets[row] = start + 5 + rel
	}
	if targets[0] != targets[2] || targets[1] == targets[0] {
		t.Errorf("第 0 与第 2 项都调 twice，落点该一样（%#x／%#x）；第 1 项调 wrap，该不一样（%#x）", targets[0], targets[2], targets[1])
	}

	wantCaller := []string{"wrap", "t.nf", "t.nf"}
	wantCallee := []string{"twice", "wrap", "twice"}
	wantPos := []string{"t.nf:6:", "t.nf:9:", "t.nf:9:"}
	for row := 0; row < d.TraceN; row++ {
		if got := traceTextAt(d, row, traceRowCaller); got != wantCaller[row] {
			t.Errorf("第 %d 项的调用者写成 %q，该是 %q", row, got, wantCaller[row])
		}
		if got := traceTextAt(d, row, traceRowCallee); got != wantCallee[row] {
			t.Errorf("第 %d 项的被调者写成 %q，该是 %q", row, got, wantCallee[row])
		}
		if pos := traceTextAt(d, row, traceRowPos); !strings.HasPrefix(pos, wantPos[row]) {
			t.Errorf("第 %d 项的位置写成 %q，该是 %q 起头（文件 行:列）", row, pos, wantPos[row])
		}
	}
}

// TestTraceTableIsEmptyWithoutUserCalls pins the reason for that cost: in a program with no user
// function calls the table occupies not a single byte, and none of the earlier offsets move.
func TestTraceTableIsEmptyWithoutUserCalls(t *testing.T) {
	p := traceFront(t, "console.print(1 + 2)\n")
	d := codegen.BuildData(p)
	if d.TraceN != 0 || d.TraceBase != -1 {
		t.Fatalf("没有一次用户函数调用，表该是空的：项数 %d，位置 %d", d.TraceN, d.TraceBase)
	}
	l := codegen.NewLinker()
	if _, err := codegen.Emit(p, l, d); err != nil {
		t.Fatalf("发射：%v\n%s", err, ir.Dump(p))
	}
}
