// Copyright 2026 Feng Tao (Nate)
//
// SPDX-License-Identifier: Apache-2.0
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package codegen

import (
	"encoding/binary"
	"unicode/utf8"

	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/runtime"
)

// Static .data section layout for user program data.
//
// The user half of .data precedes the runtime's static data and contains, in order:
//   1. 8-byte static global slots (top-level let/const/shared variables and `args`),
//   2. pooled string literals (8-byte zero heap-header sentinel + byte length + rune count
//      + zero RC slot + UTF-8 payload, 8-byte aligned),
//   3. runtime type descriptors and their field/tag tables,
//   4. the static call-trace table (when user calls exist), and
//   5. the optional 8-byte debug host callback slot at the end (when Debug is enabled).

// DataLayout records the byte offsets of global slots, string literals, type
// descriptors, call-trace entries, and the debug callback slot within User.
type DataLayout struct {
	User   []byte
	Global map[ir.G]int
	String map[ir.S]int
	Desc   map[ir.D]int
	// DbgHost is the byte offset of the debug host callback pointer in User, or -1 when Debug is false.
	DbgHost int
	// TraceBase is the byte offset of the static call-trace table in User, or -1 when TraceN == 0.
	TraceBase int
	TraceN    int
}

// pokeTraceCode patches the return-address code offset into call-trace row `row` once the call instruction is emitted.
func (d *DataLayout) pokeTraceCode(row int, off int64) {
	binary.LittleEndian.PutUint64(d.User[d.TraceBase+traceRowSize*row+traceCodeOff:], uint64(off))
}

// Call-trace table row layout (32 bytes): code offset of the return address,
// followed by signed byte offsets from TraceBase to the position, caller, and
// callee string literals (avoiding pointer relocations in .data).
const (
	traceRowSize = runtime.TraceRowSize
	traceCodeOff = runtime.TraceCode
	tracePos     = runtime.TracePos
	traceCaller  = runtime.TraceCaller
	traceCallee  = runtime.TraceCallee
)

// countTrace counts user function call sites carrying call-trace metadata,
// traversing reachable Prog.Funcs and instructions in the exact order used by code emission.
func countTrace(funcs []*ir.Func) int {
	n := 0
	for _, f := range funcs {
		for _, in := range f.Body {
			if ca, ok := in.(*ir.Call); ok && ca.Site != nil {
				n++
			}
		}
	}
	return n
}

// BuildData constructs the user static data buffer and offset maps for p.
func BuildData(p *ir.Prog) *DataLayout {
	d := &DataLayout{Global: map[ir.G]int{}, String: map[ir.S]int{}, Desc: map[ir.D]int{}, DbgHost: -1}
	for i := 0; i < p.Globals; i++ {
		d.Global[ir.G(i)] = len(d.User)
		d.User = append(d.User, make([]byte, 8)...)
	}
	for i, s := range p.Strings {
		var hdr [runtime.StrHead]byte
		binary.LittleEndian.PutUint64(hdr[0:], uint64(len(s)))
		binary.LittleEndian.PutUint64(hdr[8:], uint64(utf8.RuneCountInString(s)))
		// hdr[16:] is the RC slot; it stays zero because a literal is not on the heap.
		// Prepend an 8-byte zero allocation header before the string handle target
		// so `@free` sees size == 0 at [handle - 4] and treats static string literals as no-ops.
		d.User = append(d.User, make([]byte, 8)...)
		d.String[ir.S(i)] = len(d.User)
		d.User = append(d.User, hdr[:]...)
		d.User = append(d.User, s...)
		for len(d.User)%8 != 0 { // keep subsequent entries 8-byte aligned
			d.User = append(d.User, 0)
		}
	}
	d.Desc = buildDescs(p, &d.User, d.String)
	// Place the call-trace table before DbgHost so DbgHost remains at the very end of User.
	d.buildTrace(p)
	if p.Debug {
		d.DbgHost = len(d.User)
		d.User = append(d.User, make([]byte, 8)...)
	}
	return d
}

// buildTrace allocates the call-trace table and populates string offsets;
// return-address code offsets are patched later during instruction emission.
func (d *DataLayout) buildTrace(p *ir.Prog) {
	d.TraceBase, d.TraceN = -1, 0
	funcs := reachableIRFuncs(p)
	n := countTrace(funcs)
	if n == 0 {
		return
	}
	d.TraceBase = len(d.User)
	d.TraceN = n
	d.User = append(d.User, make([]byte, traceRowSize*n)...)
	k := 0
	for _, f := range funcs {
		for _, in := range f.Body {
			ca, ok := in.(*ir.Call)
			if !ok || ca.Site == nil {
				continue
			}
			at := d.TraceBase + traceRowSize*k
			for _, cell := range []struct {
				off int
				s   ir.S
			}{{tracePos, ca.Site.Pos}, {traceCaller, ca.Site.Caller}, {traceCallee, ca.Site.Callee}} {
				binary.LittleEndian.PutUint64(d.User[at+cell.off:], uint64(int64(d.String[cell.s]-d.TraceBase)))
			}
			k++
		}
	}
}

// Runtime type descriptor layout (72 bytes, 9 8-byte slots). Cross-references
// store signed byte offsets relative to the start of the enclosing descriptor
// so no pointer relocations are required in .data.
const (
	DescSize   = 72
	DstKind    = 0
	DstTag     = 8
	DstName    = 16
	DstElem    = 24
	DstKey     = 32
	DstNFields = 40
	DstFields  = 48
	DstNTags   = 56
	DstTags    = 64

	FieldSize = 24 // relative name offset, field byte offset, relative field descriptor offset
	fName     = 0
	fOff      = 8
	fType     = 16

	TagSize = 16 // type tag, relative descriptor offset
	tTag    = 0
	tDesc   = 8
)

// buildDescs lays out all runtime type descriptors, field arrays, and tag tables
// in two passes: reserving offsets first and writing relative cross-references second.
func buildDescs(p *ir.Prog, user *[]byte, str map[ir.S]int) map[ir.D]int {
	at := map[ir.D]int{}
	for i := range p.Descs {
		at[ir.D(i)] = len(*user)
		*user = append(*user, make([]byte, DescSize)...)
	}
	fld := map[ir.D]int{}
	for i, dd := range p.Descs {
		if len(dd.Fields) == 0 {
			continue
		}
		fld[ir.D(i)] = len(*user)
		*user = append(*user, make([]byte, FieldSize*len(dd.Fields))...)
	}
	tg := map[ir.D]int{}
	for i, dd := range p.Descs {
		if len(dd.Tags) == 0 {
			continue
		}
		tg[ir.D(i)] = len(*user)
		*user = append(*user, make([]byte, TagSize*len(dd.Tags))...)
	}
	for i, dd := range p.Descs {
		self := at[ir.D(i)]
		// Encode cross-references relative to `self` so runtime consumers can resolve
		// names, child descriptors, and field arrays from the descriptor pointer alone.
		poke := func(off int, target int) {
			binary.LittleEndian.PutUint64((*user)[self+off:], uint64(int64(target-self)))
		}
		set := func(off int, v int64) {
			binary.LittleEndian.PutUint64((*user)[self+off:], uint64(v))
		}
		set(DstKind, int64(dd.Kind))
		set(DstTag, dd.Tag)
		set(DstNFields, int64(len(dd.Fields)))
		set(DstNTags, int64(len(dd.Tags)))
		if tgt, ok := str[dd.Name]; ok {
			poke(DstName, tgt)
		}
		if tgt, ok := at[dd.Elem]; ok {
			poke(DstElem, tgt)
		}
		if tgt, ok := at[dd.Key]; ok {
			poke(DstKey, tgt)
		}
		if len(dd.Fields) > 0 {
			poke(DstFields, fld[ir.D(i)])
			for j, f := range dd.Fields {
				s := fld[ir.D(i)] + FieldSize*j
				put := func(off int, v int64) {
					binary.LittleEndian.PutUint64((*user)[s+off:], uint64(v))
				}
				put(fName, int64(str[f.Name]-self))
				put(fOff, f.Off)
				put(fType, int64(at[f.Type]-self))
			}
		}
		if len(dd.Tags) > 0 {
			poke(DstTags, tg[ir.D(i)])
			for j, g := range dd.Tags {
				s := tg[ir.D(i)] + TagSize*j
				binary.LittleEndian.PutUint64((*user)[s+tTag:], uint64(g.Tag))
				binary.LittleEndian.PutUint64((*user)[s+tDesc:], uint64(int64(at[g.Desc]-self)))
			}
		}
	}
	return at
}
