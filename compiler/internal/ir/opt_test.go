// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package ir

import (
	"math"
	"testing"
)

func TestOptimizePeepholeRules(t *testing.T) {
	p := &Prog{
		Entry: "main",
		Funcs: []*Func{{
			Name: "main",
			Body: []Inst{
				&Dbg{ID: 1, File: "t.nf", Line: 1, Col: 1},
				&Mov{D: L(0), S: L(0), T: TInt},                               // dropped (self-move)
				&Bin{Op: "+", D: L(1), A: K(2), B: K(3), T: TInt},             // folded -> Mov L(1), K(5)
				&Bin{Op: "+", D: L(2), A: K(math.MaxInt64), B: K(1), T: TInt}, // NOT folded (overflow)
				&Bin{Op: "+", D: L(3), A: K(1), B: K(2), T: TInt},             // NOT folded (followed by IfOverflow)
				&IfOverflow{To: Label(9)},
				&Cmp{Op: "<", D: L(4), A: K(2), B: K(5), T: TInt}, // folded -> Mov L(4), K(1)
				&Jz{V: K(0), To: Label(1)},                        // folded -> Jump L1 -> dropped (next is Lbl L1)
				&Lbl{At: Label(1)},
				&Jnz{V: K(0), To: Label(2)},                            // dropped (never taken)
				&Br{Op: "==", A: K(7), B: K(7), To: Label(3), T: TInt}, // folded -> Jump L3 -> dropped (next is Lbl L3)
				&Lbl{At: Label(3)},
				&Ret{},
			},
		}},
	}

	got := Optimize(p)
	if got != 8 {
		t.Fatalf("expected 8 rewrites, got %d:\n%s", got, Dump(p))
	}
	body := p.Funcs[0].Body
	if _, ok := body[0].(*Dbg); !ok {
		t.Fatalf("expected Dbg checkpoint preserved at index 0, got %T", body[0])
	}
	mv1, ok := body[1].(*Mov)
	if !ok || mv1.S != K(5) {
		t.Fatalf("expected folded Mov L(1)=5 at index 1, got %+v", body[1])
	}
	if _, ok := body[2].(*Bin); !ok {
		t.Fatalf("expected overflowing Bin preserved at index 2, got %T", body[2])
	}
	if _, ok := body[3].(*Bin); !ok {
		t.Fatalf("expected Bin before IfOverflow preserved at index 3, got %T", body[3])
	}
	if _, ok := body[4].(*IfOverflow); !ok {
		t.Fatalf("expected IfOverflow preserved at index 4, got %T", body[4])
	}
	mv4, ok := body[5].(*Mov)
	if !ok || mv4.S != K(1) {
		t.Fatalf("expected folded Cmp -> Mov 1 at index 5, got %+v", body[5])
	}
	if _, ok := body[6].(*Lbl); !ok {
		t.Fatalf("expected Lbl(1) preserved at index 6, got %T", body[6])
	}
	if _, ok := body[7].(*Lbl); !ok {
		t.Fatalf("expected Lbl(3) preserved at index 7, got %T", body[7])
	}
}
