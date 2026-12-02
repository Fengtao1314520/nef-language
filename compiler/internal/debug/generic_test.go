// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// generic_test.go pins that a generic instance reads in the variable view: the runtime type descriptor table row
// carries the arguments in its name (Cell<int>), a heap block is found either by that written name
// or - when the annotation only says object - by the runtime type tag in its header, while a static
// literal's header holds 0, so only the written name identifies it.
package debug_test

import (
	"testing"

	"neflang.org/nf/internal/debug"
	"neflang.org/nf/internal/ir"
)

const (
	classA    = uintptr(0x6000) // the Cell<int> on the heap
	staticLit = uintptr(0x6200) // the static literal: block header all 0
	slotHeap  = uintptr(0x6400) // slot: holds classA
	slotPlain = uintptr(0x6408) // slot: holds staticLit
)

func newInstTarget() *debug.Target {
	mem := make([]byte, 0x9000-base)
	put32(mem, classA-8, 77) // block header: runtime type tag
	put64(mem, classA, 5)    // field v
	put32(mem, staticLit-8, 0)
	put32(mem, staticLit-4, 0)
	put64(mem, staticLit, 6)
	put64(mem, slotHeap, uint64(classA))
	put64(mem, slotPlain, uint64(staticLit))
	prog := &ir.Prog{
		Strings: []string{"Cell<int>", "v", ""},
		Descs: []ir.Desc{
			{Kind: ir.KindInt, Name: 2},
			{Kind: ir.KindClass, Tag: 77, Name: 0,
				Fields: []ir.Field{{Name: 1, Off: 0, Type: 0}}},
		},
	}
	return debug.NewTarget(debug.Block{Base: base, Bytes: mem}, base, nil, prog)
}

func TestValueReadsAGenericInstance(t *testing.T) {
	tg := newInstTarget()
	cases := []struct {
		where string
		slot  uintptr
		text  string
		want  string
	}{
		{"heap one by written type name", slotHeap, "Cell<int>", "Cell<int> {v: 5}"},
		{"heap one annotation only says object", slotHeap, "object", "Cell<int> {v: 5}"},
		{"static literal one", slotPlain, "Cell<int>", "Cell<int> {v: 6}"},
	}
	for _, c := range cases {
		if got := tg.Value(c.slot, "handle", c.text, 0); got != c.want {
			t.Errorf("%s resolved to %q, want %q", c.where, got, c.want)
		}
	}
}
