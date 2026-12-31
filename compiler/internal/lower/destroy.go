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

// IR-synthesized heap destructor routine `nef.destroy(val, desc)`.
//
// `nef.destroy` traverses runtime type descriptors inside out—mirroring `nef.print`
// in print.go—and returns heap allocations via their 8-byte block headers:
//
//   - Single-entry cycle & alias guard: before descending into a heap block, the
//     4-byte runtime type tag in its header is overwritten with DestroyingTag.
//     Blocks already marked with DestroyingTag or FreeSentinel are skipped immediately,
//     preventing infinite recursion on cyclic object graphs and double frees without
//     allocating an auxiliary visited set.
//   - Field strings are released like any other owned child: @free_guarded drops one
//     atomic reference, so a literal (zero-size header) is a no-op and a string still
//     held elsewhere simply has its count reduced. Every place that copies a struct
//     block retains its string fields (see copyValAt), so original and copy each own
//     one reference and neither can leave the other with a dangling handle. Direct
//     string variables owned by a scope frame call @free_guarded directly (see
//     own.direct in lower.go), and container elements take the same route.
//   - Non-heap scalar descriptors and unrecognized descriptor kinds are no-ops.
package lower

import (
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/runtime"
)

// destroyFn is the internal IR symbol for the synthesized destructor routine.
// User-defined identifiers cannot contain dots, preventing symbol collisions.
const destroyFn = "nef.destroy"

// buildDestroy emits the IR body of nef.destroy once per program.
func buildDestroy(l *L) {
	f := l.p.Func(destroyFn)
	if len(f.Body) > 0 {
		return
	}
	f.Params, f.PT = 2, []ir.T{ir.TInt, ir.TInt}
	// Advance Slots past the two incoming parameter slots so Temps do not overwrite %0/%1.
	f.Slots = f.Params
	b := &pb{f: f, msg: l.msg, selfFn: destroyFn}
	v, desc := ir.L(0), ir.L(1)
	kind := b.ld(desc, pdKind)
	// Descriptor child references store relative byte offsets from `desc`.
	child := func(off int) ir.Val { return b.bin("+", desc, b.ld(desc, off)) }

	usedKinds := map[ir.DescKind]bool{}
	for _, desc := range l.p.Descs {
		usedKinds[desc.Kind] = true
	}

	cases := []struct {
		k  ir.DescKind
		fn func()
	}{
		// List: destroy each element, free the backing element array, then free the list header.
		{ir.KindList, func() {
			b.block(v, func() {
				ed := child(pdElem)
				n, data := b.ld(v, runtime.CellLen), b.ld(v, runtime.CellData)
				i := b.t()
				b.emit(&ir.Mov{D: i, S: b.zero(), T: ir.TInt})
				top, end := b.fresh(), b.fresh()
				b.at(top)
				b.ge(i, n, end)
				b.cellVal(b.ld(b.idx(data, i, 8), 0), ed)
				b.emit(&ir.Bin{Op: "+", D: i, A: i, B: b.num(1), T: ir.TInt})
				b.jmp(top)
				b.at(end)
				b.free(data) // Backing slice buffer is owned by the list (reallocated buffers are freed in @list_add).
			})
		}},
		{ir.KindSet, func() { b.block(v, func() { b.walkKeys(v, child(pdElem), nil) }) }},
		{ir.KindDict, func() { b.block(v, func() { b.walkKeys(v, child(pdKey), child(pdElem)) }) }},
		// Structs and classes share the same field-table layout; DestroyingTag guards against reference cycles.
		{ir.KindStruct, func() { b.block(v, func() { b.walkFields(v, desc) }) }},
		{ir.KindClass, func() { b.block(v, func() { b.walkFields(v, desc) }) }},
		// Tagged data enums read the active 0-based discriminant tag at byte offset 0,
		// resolve the matching variant descriptor in desc.Tags, and destroy only that variant's fields.
		{ir.KindTaggedEnum, func() {
			b.block(v, func() {
				tag := b.ld(v, 0)
				vd := b.variantDesc(tag, desc)
				noVar := b.fresh()
				b.jz(vd, noVar)
				b.walkFields(v, vd)
				b.at(noVar)
			})
		}},
		// Byte buffers contain no nested pointers; b.block stamps DestroyingTag and frees the block.
		{ir.KindBytes, func() { b.block(v, func() {}) }},
		// Strings are intentionally omitted from this switch: reading a string from a field
		// or container borrows or shares the block, whereas direct string owners emit @free_guarded.
		//
		// Boxed `object` values inspect the runtime type tag table: boxed classes and structs
		// reuse their own heap block and recurse with the resolved descriptor, while boxed
		// scalars occupy a dedicated wrapper block freed directly.
		{ir.KindBox, func() {
			done := b.fresh()
			b.jz(v, done) // Null object handle.
			d2 := b.boxDesc(v, child(pdElem))
			ref := b.t() // Non-zero when the boxed payload is a class or struct block.
			b.emit(&ir.Mov{D: ref, S: b.zero(), T: ir.TInt})
			notBox, isRef := b.fresh(), b.fresh()
			b.jz(d2, notBox) // Unknown tag: free only the outer block.
			k := b.ld(d2, pdKind)
			b.ne(k, b.num(int64(ir.KindClass)), isRef)
			b.eq(k, b.num(int64(ir.KindStruct)), isRef)
			b.jmp(notBox)
			b.at(isRef)
			b.emit(&ir.Mov{D: ref, S: b.num(1), T: ir.TInt})
			b.at(notBox)
			byInner := b.fresh()
			b.jz(ref, byInner)
			b.self(v, d2)
			b.jmp(done)
			b.at(byInner)
			b.free(v)
			b.at(done)
		}},
	}
	// Emit OS-handle and JSON teardown arms only when the program actually references
	// those descriptor kinds, allowing the linker to prune unused runtime routines and DLLs.
	if usedKinds[ir.KindHandle] {
		cases = append(cases, struct {
			k  ir.DescKind
			fn func()
		}{ir.KindHandle, func() {
			b.emit(&ir.Call{Fn: "@net_close", Args: []ir.Val{v}, FT: []ir.T{ir.TInt}})
		}})
	}
	if usedKinds[ir.KindProc] {
		cases = append(cases, struct {
			k  ir.DescKind
			fn func()
		}{ir.KindProc, func() {
			b.emit(&ir.Call{Fn: "@proc_close", Args: []ir.Val{v}, FT: []ir.T{ir.TInt}})
		}})
	}
	if usedKinds[ir.KindHttpStream] {
		cases = append(cases, struct {
			k  ir.DescKind
			fn func()
		}{ir.KindHttpStream, func() {
			b.emit(&ir.Call{Fn: "@http_stream_close_quiet", Args: []ir.Val{v}, FT: []ir.T{ir.TInt}})
		}})
	}
	if usedKinds[ir.KindFileReader] {
		cases = append(cases, struct {
			k  ir.DescKind
			fn func()
		}{ir.KindFileReader, func() {
			b.emit(&ir.Call{Fn: "@file_reader_close_quiet", Args: []ir.Val{v}, FT: []ir.T{ir.TInt}})
		}})
	}
	if usedKinds[ir.KindThread] {
		cases = append(cases, struct {
			k  ir.DescKind
			fn func()
		}{ir.KindThread, func() {
			r := b.t()
			b.emit(&ir.Call{D: r, HasD: true, Fn: "@thread_join", Args: []ir.Val{v}, FT: []ir.T{ir.TInt}})
			none := b.fresh()
			b.jz(r, none) // Zero if the thread returned a zero/null value or was already joined.
			b.cellVal(r, child(pdElem))
			b.at(none)
		}})
	}
	if usedKinds[ir.KindJson] {
		cases = append(cases, struct {
			k  ir.DescKind
			fn func()
		}{ir.KindJson, func() {
			b.emit(&ir.Call{Fn: fnJSONFree, Args: []ir.Val{v}, FT: []ir.T{ir.TInt}})
		}})
	}
	if usedKinds[ir.KindChannel] {
		cases = append(cases, struct {
			k  ir.DescKind
			fn func()
		}{ir.KindChannel, func() {
			// Leftover element destruction happens inside @chan_release when refCount reaches 0.
			b.emit(&ir.Call{Fn: "@chan_release", Args: []ir.Val{v}, FT: []ir.T{ir.TInt}})
		}})
	}
	// Dispatch by descriptor kind; scalar types and strings fall through to a no-op return.
	body := make([]ir.Label, len(cases))
	for i, c := range cases {
		body[i] = b.fresh()
		b.eq(kind, b.num(int64(c.k)), body[i])
	}
	b.ret0()
	for i, c := range cases {
		b.at(body[i])
		c.fn()
		b.ret0() // Return at the end of each case arm rather than falling through.
	}
}

// block guards heap-block destruction: null handles and blocks already marked with
// FreeSentinel or DestroyingTag return immediately; otherwise the block header is
// stamped with DestroyingTag, body destroys child allocations, and v itself is freed.
func (b *pb) block(v ir.Val, body func()) {
	done := b.fresh()
	b.jz(v, done)
	tag := b.ldSz(v, -8, 4)
	b.eq(tag, b.num(runtime.FreeSentinel), done)
	b.eq(tag, b.num(runtime.DestroyingTag), done)
	b.st32(v, -8, b.num(runtime.DestroyingTag))
	body()
	b.free(v)
	b.at(done)
}

// walkKeys iterates occupied hash-table buckets via @map_next, destroying keys and
// (for dicts, when vd != nil) values before freeing the bucket array base pointer.
func (b *pb) walkKeys(h, kd, vd ir.Val) {
	data := b.ld(h, runtime.CellData)
	// Keep the iteration cursor in a separate slot so advancing cur preserves `data` for freeing.
	cur := b.t()
	b.emit(&ir.Mov{D: cur, S: data, T: ir.TInt})
	top, end := b.fresh(), b.fresh()
	b.at(top)
	bk := b.call2("@map_next", h, cur)
	b.jz(bk, end)
	b.emit(&ir.Bin{Op: "+", D: cur, A: bk, B: b.num(runtime.BucketPad), T: ir.TInt})
	b.cellVal(b.ld(bk, runtime.BucketKey), kd)
	if vd != nil {
		b.cellVal(b.ld(bk, runtime.BucketVal), vd)
	}
	b.jmp(top)
	b.at(end)
	b.free(data)
}

// cellVal destroys a container element, a thread return value, or a struct/class
// string field: string slots call @free_guarded directly, while other heap types
// recurse into nef.destroy.
func (b *pb) cellVal(val, ed ir.Val) {
	notText, done := b.fresh(), b.fresh()
	k := b.t()
	b.emit(&ir.Mov{D: k, S: b.ld(ed, pdKind), T: ir.TInt})
	b.ne(k, b.num(int64(ir.KindString)), notText)
	b.free(val)
	b.jmp(done)
	b.at(notText)
	b.self(val, ed)
	b.at(done)
}

// walkFields iterates the descriptor's field table, loading each field at its exact
// byte width and recursing into nef.destroy.
func (b *pb) walkFields(v, desc ir.Val) {
	n := b.ld(desc, pdNField)
	arr := b.bin("+", desc, b.ld(desc, pdFields))
	i := b.t()
	b.emit(&ir.Mov{D: i, S: b.zero(), T: ir.TInt})
	top, end := b.fresh(), b.fresh()
	b.at(top)
	b.ge(i, n, end)
	e := b.idx(arr, i, pFieldSz)
	foff := b.ld(e, pfOff)
	fdesc := b.bin("+", desc, b.ld(e, pfType))
	// A string field owns one reference just like a container slot: release it here
	// (a no-op for a literal), while every other field kind recurses as before.
	b.cellVal(b.fieldVal(v, foff, fdesc), fdesc)
	b.emit(&ir.Bin{Op: "+", D: i, A: i, B: b.num(1), T: ir.TInt})
	b.jmp(top)
	b.at(end)
}

// boxDesc looks up the 4-byte runtime type tag from v's block header in the tag
// table `tab`, returning the matching descriptor address or 0 if not found.
func (b *pb) boxDesc(v, tab ir.Val) ir.Val {
	tag := b.ldSz(v, -8, 4)
	return b.variantDesc(tag, tab)
}

// variantDesc scans the Tags table of `tab` for an entry whose Tag equals `tag`,
// returning the matching descriptor address or 0 if not found.
func (b *pb) variantDesc(tag, tab ir.Val) ir.Val {
	n := b.ld(tab, pdNTag)
	arr := b.bin("+", tab, b.ld(tab, pdTags))
	i := b.t()
	b.emit(&ir.Mov{D: i, S: b.zero(), T: ir.TInt})
	d := b.t()
	b.emit(&ir.Mov{D: d, S: b.zero(), T: ir.TInt})
	top, loop, end := b.fresh(), b.fresh(), b.fresh()
	b.at(top)
	b.ge(i, n, end)
	e := b.idx(arr, i, pTagSz)
	b.ne(b.ld(e, ptTag), tag, loop)
	b.emit(&ir.Mov{D: d, S: b.bin("+", tab, b.ld(e, ptDesc)), T: ir.TInt})
	b.jmp(end)
	b.at(loop)
	b.emit(&ir.Bin{Op: "+", D: i, A: i, B: b.num(1), T: ir.TInt})
	b.jmp(top)
	b.at(end)
	return d
}
