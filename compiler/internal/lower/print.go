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

// IR-synthesized value formatter `nef.print(val, desc)`.
//
// `nef.print` inspects a 64-bit value slot alongside its runtime type descriptor
// and returns a freshly allocated string (`console.print` and `number.to_string`
// both route compound and boxed values through this routine):
//
//   - Formatting matches literal syntax: lists `[3, 1, 2]`, dicts `{"a": 1}`,
//     sets `{1, 2}`, structs and classes `Name { f: v }`, unboxed inner values
//     for `object`, `null` for null handles, and JSON-quoted strings inside containers/fields.
//   - Reference cycles render as `...` using an ancestor identity trail (`pb.trail`).
//   - Structural depth beyond `maxPrintDepth` (32) also renders as `...` to bound
//     output size on deeply nested acyclic structures.
package lower

import (
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/runtime"
)

// printFn is the internal IR symbol for the synthesized formatter routine.
// User-defined identifiers cannot contain dots, preventing symbol collisions.
const printFn = "nef.print"

// Byte offsets within runtime type descriptors and field/tag entries.
// Must remain synchronized with internal/codegen/data.go.
const (
	pdKind   = 0
	pdTag    = 8
	pdName   = 16
	pdElem   = 24
	pdKey    = 32
	pdNField = 40
	pdFields = 48
	pdNTag   = 56
	pdTags   = 64

	pFieldSz = 24
	pfName   = 0
	pfOff    = 8
	pfType   = 16

	pTagSz = 16
	ptTag  = 0
	ptDesc = 8
)

// String literals emitted for cycle/depth truncation, null handles, and string quoting.
const (
	pEllipsis = "..."
	pNull     = "null"
	pQuote    = `"`
)

// pb is the IR builder helper shared by compiler-synthesized routines (`nef.print`,
// `nef.destroy`, and `nef.json.*`), operating directly on IR temporaries without
// lexical scopes or user ownership ledgers.
type pb struct {
	f      *ir.Func
	msg    func(string) ir.S // Interned static string pool shared with the lowering pass.
	trail  ir.G              // Static slot holding the heap address of the visited-object trail.
	depth  ir.G              // Static slot tracking active recursion depth.
	selfFn string            // Target IR function symbol for recursive `self` calls.
}

func (b *pb) emit(in ir.Inst)            { b.f.Emit(in) }
func (b *pb) t() ir.Val                  { return b.f.Temp() }
func (b *pb) fresh() ir.Label            { return b.f.Fresh() }
func (b *pb) at(l ir.Label)              { b.emit(&ir.Lbl{At: l}) }
func (b *pb) jmp(l ir.Label)             { b.emit(&ir.Jump{To: l}) }
func (b *pb) ret(v ir.Val)               { b.emit(&ir.Ret{D: v, Has: true, T: ir.TInt}) }
func (b *pb) ret0()                      { b.emit(&ir.Ret{}) }
func (b *pb) num(v int64) ir.Val         { return ir.K(v) }
func (b *pb) str(s string) ir.Val        { return b.msg(s) }
func (b *pb) zero() ir.Val               { return b.num(0) }
func (b *pb) eq(a, c ir.Val, l ir.Label) { b.emit(&ir.Br{Op: "==", A: a, B: c, To: l, T: ir.TInt}) }
func (b *pb) ne(a, c ir.Val, l ir.Label) { b.emit(&ir.Br{Op: "!=", A: a, B: c, To: l, T: ir.TInt}) }
func (b *pb) ge(a, c ir.Val, l ir.Label) { b.emit(&ir.Br{Op: ">=", A: a, B: c, To: l, T: ir.TInt}) }
func (b *pb) jz(v ir.Val, l ir.Label)    { b.emit(&ir.Jz{V: v, To: l}) }

// ld and st load and store at `base + off`. Computed addresses are materialized in
// temporary slots before dereferencing.
func (b *pb) ld(base ir.Val, off int) ir.Val {
	d := b.t()
	b.emit(&ir.Load{D: d, Base: base, Off: off, T: ir.TInt})
	return d
}

func (b *pb) ldSz(base ir.Val, off int, size int) ir.Val {
	d := b.t()
	b.emit(&ir.Load{D: d, Base: base, Off: off, T: ir.TInt, Size: size})
	return d
}

func (b *pb) st(base ir.Val, off int, src ir.Val) {
	b.emit(&ir.Store{Base: base, Off: off, S: src, T: ir.TInt})
}

// st32 writes a 4-byte integer (used to stamp the 4-byte runtime type tag in a block
// header without clobbering the adjacent 4-byte size field).
func (b *pb) st32(base ir.Val, off int, src ir.Val) {
	b.emit(&ir.Store{Base: base, Off: off, S: src, T: ir.TInt, Size: 4})
}

// g and setG read and write a static global slot via Mov (Load/Store would dereference
// the integer value stored inside the global slot as a pointer).
func (b *pb) g(slot ir.G) ir.Val {
	d := b.t()
	b.emit(&ir.Mov{D: d, S: slot, T: ir.TInt})
	return d
}

func (b *pb) setG(slot ir.G, src ir.Val) {
	b.emit(&ir.Mov{D: slot, S: src, T: ir.TInt})
}

func (b *pb) bin(op string, a, c ir.Val) ir.Val {
	d := b.t()
	b.emit(&ir.Bin{Op: op, D: d, A: a, B: c, T: ir.TInt})
	return d
}

func (b *pb) add(a, c ir.Val) ir.Val { return b.bin("+", a, c) }
func (b *pb) sub(a, c ir.Val) ir.Val { return b.bin("-", a, c) }
func (b *pb) idx(base, i ir.Val, size int64) ir.Val {
	return b.add(base, b.bin("*", i, b.num(size)))
}

// cat concatenates two strings via @str_cat, returning a newly allocated string
// without freeing either operand.
func (b *pb) cat(a, c ir.Val) ir.Val {
	d := b.t()
	b.emit(&ir.Call{D: d, HasD: true, Fn: "@str_cat", Args: []ir.Val{a, c},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	return d
}

// catFree concatenates `a` and `c` and frees the intermediate accumulator `a`.
// Static string literals carry a zero-size header, so @free_guarded treats them as no-ops.
func (b *pb) catFree(a, c ir.Val) ir.Val {
	d := b.cat(a, c)
	b.free(a)
	return d
}

// wrap encloses `mid` between `open` and `closing` delimiters and frees `mid`.
func (b *pb) wrap(open string, mid ir.Val, closing string) ir.Val {
	head := b.cat(b.str(open), mid)
	b.free(mid)
	return b.catFree(head, b.str(closing))
}

func (b *pb) call1(fn string, v ir.Val) ir.Val {
	d := b.t()
	b.emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: []ir.Val{v}, FT: []ir.T{ir.TInt}, RT: ir.TInt})
	return d
}

// call2 invokes a two-argument runtime helper returning a 64-bit integer (e.g., @map_next).
func (b *pb) call2(fn string, x, y ir.Val) ir.Val {
	d := b.t()
	b.emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: []ir.Val{x, y},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	return d
}

// self emits a recursive call to b.selfFn (`nef.print` or `nef.destroy`) for `(v, desc)`.
func (b *pb) self(v, desc ir.Val) ir.Val {
	d := b.t()
	b.emit(&ir.Call{D: d, HasD: true, Fn: b.selfFn, Args: []ir.Val{v, desc},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	return d
}

// free releases a heap allocation through the borrow-guarded runtime deallocator.
func (b *pb) free(v ir.Val) {
	b.emit(&ir.Call{Fn: "@free_guarded", Args: []ir.Val{v}, FT: []ir.T{ir.TInt}})
}

// stringList starts an empty list<string> that collects formatted pieces. Building printed
// text through a list and joining once keeps container formatting linear: the previous
// accumulator appended with catFree and copied the whole prefix for every element.
func (b *pb) stringList() ir.Val {
	d := b.t()
	b.emit(&ir.Call{D: d, HasD: true, Fn: "@list_new", Args: []ir.Val{b.zero(), b.num(tagStr)},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	return d
}

// addPiece appends one already-owned piece to the list. @list_add stores the handle as it is,
// so the list takes over the piece; static literals stay valid and are no-ops to release.
func (b *pb) addPiece(list, piece ir.Val) {
	b.emit(&ir.Call{Fn: "@list_add", Args: []ir.Val{list, piece}, FT: []ir.T{ir.TInt, ir.TInt}})
}

// joinPieces joins the collected pieces with no separator and releases the list and every
// piece it owns. The returned text is a fresh block.
func (b *pb) joinPieces(list ir.Val) ir.Val {
	d := b.t()
	b.emit(&ir.Call{D: d, HasD: true, Fn: "@list_join", Args: []ir.Val{list, b.str("")},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	b.emit(&ir.Call{Fn: "@list_free_strings", Args: []ir.Val{list}, FT: []ir.T{ir.TInt}})
	return d
}

// orNull evaluates to `"null"` when `v` is a null handle, or runs `body` otherwise.
// Null handles must be checked before reading headers or lengths to avoid null dereferences.
func (b *pb) orNull(v ir.Val, body func() ir.Val) ir.Val {
	out := b.t()
	notNull, done := b.fresh(), b.fresh()
	b.ne(v, b.zero(), notNull)
	b.emit(&ir.Mov{D: out, S: b.str(pNull), T: ir.TInt})
	b.jmp(done)
	b.at(notNull)
	b.emit(&ir.Mov{D: out, S: body(), T: ir.TInt})
	b.at(done)
	return out
}

// guarded checks `ident` against the active ancestor trail and `maxPrintDepth`,
// returning `"..."` on a cycle or depth overflow and lazily allocating the trail buffer on first use.
func (b *pb) guarded(ident ir.Val, body func() ir.Val) ir.Val {
	out := b.t()
	yes, hit, done, top := b.fresh(), b.fresh(), b.fresh(), b.fresh()

	tr := b.t()
	got, after := b.fresh(), b.fresh()
	b.emit(&ir.Mov{D: tr, S: b.g(b.trail), T: ir.TInt})
	b.ne(tr, b.zero(), got)
	// Lazily allocate maxPrintDepth 8-byte slots with tag 0 (internal buffer, never boxed).
	fresh := b.t()
	b.emit(&ir.Call{D: fresh, HasD: true, Fn: "@alloc",
		Args: []ir.Val{b.num(maxPrintDepth * 8), b.num(0)}, FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	b.setG(b.trail, fresh)
	b.emit(&ir.Mov{D: tr, S: fresh, T: ir.TInt})
	b.jmp(after)
	// Reload from the static slot on the fast path so `tr` is defined along both incoming edges.
	b.at(got)
	b.emit(&ir.Mov{D: tr, S: b.g(b.trail), T: ir.TInt})
	b.at(after)

	depth := b.g(b.depth)
	// Check depth before scanning or writing to `trail` to stay within maxPrintDepth slots.
	b.ge(depth, b.num(maxPrintDepth), hit)
	i := b.t()
	b.emit(&ir.Mov{D: i, S: b.zero(), T: ir.TInt})
	b.at(top)
	b.ge(i, depth, yes)
	b.eq(b.ld(b.idx(tr, i, 8), 0), ident, hit)
	b.emit(&ir.Bin{Op: "+", D: i, A: i, B: b.num(1), T: ir.TInt})
	b.jmp(top)

	b.at(yes)
	b.st(b.idx(tr, depth, 8), 0, ident)
	b.setG(b.depth, b.add(depth, b.num(1)))
	inner := body()
	b.setG(b.depth, b.sub(b.g(b.depth), b.num(1)))
	b.emit(&ir.Mov{D: out, S: inner, T: ir.TInt})
	b.jmp(done)

	b.at(hit)
	b.emit(&ir.Mov{D: out, S: b.str(pEllipsis), T: ir.TInt})
	b.at(done)
	return out
}

// buildPrint emits the IR body of `nef.print` once per program.
func buildPrint(l *L) {
	f := l.p.Func(printFn)
	if len(f.Body) > 0 {
		return
	}
	f.Params, f.PT = 2, []ir.T{ir.TInt, ir.TInt}
	// Advance Slots past %0 and %1 (populated from rcx/rdx in the prologue) so Temps do not clobber parameters.
	f.Slots = f.Params
	b := &pb{f: f, msg: l.msg, trail: l.hidden(), depth: l.hidden(), selfFn: printFn}
	v, desc := ir.L(0), ir.L(1)
	kind := b.ld(desc, pdKind)
	// Descriptor child references store relative byte offsets from `desc`.
	child := func(off int) ir.Val { return b.bin("+", desc, b.ld(desc, off)) }

	// Dispatch by descriptor kind; handle-backed kinds guard against null pointers via orNull.
	cases := []struct {
		k  ir.DescKind
		fn func() ir.Val
	}{
		{ir.KindInt, func() ir.Val { return b.call1("@int_str", v) }},
		{ir.KindByte, func() ir.Val { return b.call1("@int_str", v) }}, // Format byte values in decimal.
		{ir.KindBool, func() ir.Val { return b.call1("@bool_str", v) }},
		{ir.KindChar, func() ir.Val { return b.call1("@char_str", v) }},
		{ir.KindFloat, func() ir.Val { return b.call1("@float_str", v) }},
		// Strings inside containers and fields format as JSON-quoted literals via nef.json.quote;
		// the freshly allocated string is returned to the caller without freeing here.
		{ir.KindString, func() ir.Val {
			return b.orNull(v, func() ir.Val { return b.call1(fnJSONQuote, v) })
		}},
		{ir.KindList, func() ir.Val {
			return b.orNull(v, func() ir.Val {
				return b.guarded(v, func() ir.Val {
					n, data := b.ld(v, runtime.CellLen), b.ld(v, runtime.CellData)
					return b.wrap("[", b.walkList(n, data, child(pdElem)), "]")
				})
			})
		}},
		{ir.KindSet, func() ir.Val {
			return b.orNull(v, func() ir.Val {
				return b.guarded(v, func() ir.Val {
					return b.wrap("{", b.walkTable(v, child(pdElem), nil), "}")
				})
			})
		}},
		{ir.KindDict, func() ir.Val {
			return b.orNull(v, func() ir.Val {
				return b.guarded(v, func() ir.Val {
					kd, vd := child(pdKey), child(pdElem)
					return b.wrap("{", b.walkTable(v, kd, vd), "}")
				})
			})
		}},
		// Structs and classes share the same field-table formatter and depth guard.
		{ir.KindStruct, func() ir.Val {
			return b.orNull(v, func() ir.Val { return b.guarded(v, func() ir.Val { return b.shape(v, desc) }) })
		}},
		{ir.KindClass, func() ir.Val {
			return b.orNull(v, func() ir.Val { return b.guarded(v, func() ir.Val { return b.shape(v, desc) }) })
		}},
		{ir.KindTaggedEnum, func() ir.Val {
			return b.orNull(v, func() ir.Val {
				return b.guarded(v, func() ir.Val {
					vd := b.variantDesc(b.ld(v, 0), desc)
					return b.orNull(vd, func() ir.Val { return b.shape(v, vd) })
				})
			})
		}},
		// Boxed values delegate cycle/depth tracking to the unwrapped inner descriptor
		// so boxed class/struct handles do not trigger false self-cycles on the same address.
		{ir.KindBox, func() ir.Val {
			return b.orNull(v, func() ir.Val { return b.boxed(v, child(pdElem)) })
		}},
		// JSON nodes delegate directly to nef.json.render, which already renders null handles as `"null"`.
		{ir.KindJson, func() ir.Val { return b.call1(fnJSONRender, v) }},
		// Byte buffers format as `[65, 66, 67]` matching `list<byte>` output.
		{ir.KindBytes, func() ir.Val {
			return b.orNull(v, func() ir.Val {
				return b.guarded(v, func() ir.Val {
					return b.wrap("[", b.walkBytes(b.ld(v, runtime.BytesLen), v), "]")
				})
			})
		}},
		// OS and runtime handles format deterministically as their static type names (`Socket`, `Listener`, `Process`, `Thread<T>`).
		{ir.KindHandle, func() ir.Val {
			return b.orNull(v, func() ir.Val { return b.strOf(desc, pdName) })
		}},
		{ir.KindProc, func() ir.Val {
			return b.orNull(v, func() ir.Val { return b.strOf(desc, pdName) })
		}},
		{ir.KindHttpStream, func() ir.Val {
			return b.orNull(v, func() ir.Val { return b.strOf(desc, pdName) })
		}},
		{ir.KindFileReader, func() ir.Val {
			return b.orNull(v, func() ir.Val { return b.strOf(desc, pdName) })
		}},
		{ir.KindThread, func() ir.Val {
			return b.orNull(v, func() ir.Val { return b.strOf(desc, pdName) })
		}},
		{ir.KindChannel, func() ir.Val {
			return b.orNull(v, func() ir.Val { return b.strOf(desc, pdName) })
		}},
	}
	body := make([]ir.Label, len(cases))
	for i, c := range cases {
		body[i] = b.fresh()
		b.eq(kind, b.num(int64(c.k)), body[i])
	}
	last := b.fresh()
	b.jmp(last)
	for i, c := range cases {
		b.at(body[i])
		b.ret(c.fn())
	}
	b.at(last)
	b.ret(b.str(pEllipsis))
}

// walkList formats the 8-byte elements of a list separated by `", "` (without outer brackets).
func (b *pb) walkList(n, data, ed ir.Val) ir.Val {
	pieces := b.stringList()
	i := b.t()
	b.emit(&ir.Mov{D: i, S: b.zero(), T: ir.TInt})
	top, end, notFirst := b.fresh(), b.fresh(), b.fresh()
	b.at(top)
	b.ge(i, n, end)
	b.eq(i, b.zero(), notFirst)
	b.addPiece(pieces, b.str(", "))
	b.at(notFirst)
	b.addPiece(pieces, b.self(b.ld(b.idx(data, i, 8), 0), ed))
	b.emit(&ir.Bin{Op: "+", D: i, A: i, B: b.num(1), T: ir.TInt})
	b.jmp(top)
	b.at(end)
	return b.joinPieces(pieces)
}

// walkBytes formats the 1-byte elements of a `bytes` buffer in decimal separated by `", "`.
func (b *pb) walkBytes(n, h ir.Val) ir.Val {
	pieces := b.stringList()
	i := b.t()
	b.emit(&ir.Mov{D: i, S: b.zero(), T: ir.TInt})
	top, end, notFirst := b.fresh(), b.fresh(), b.fresh()
	b.at(top)
	b.ge(i, n, end)
	b.eq(i, b.zero(), notFirst)
	b.addPiece(pieces, b.str(", "))
	b.at(notFirst)
	b.addPiece(pieces, b.call1("@int_str", b.ldSz(b.add(h, i), runtime.BytesBody, 1)))
	b.emit(&ir.Bin{Op: "+", D: i, A: i, B: b.num(1), T: ir.TInt})
	b.jmp(top)
	b.at(end)
	return b.joinPieces(pieces)
}

// walkTable formats occupied hash-table buckets as keys (`hashset`) or `key: value`
// pairs (`dict`, when `vd != nil`), skipping empty and tombstone buckets via @map_next.
func (b *pb) walkTable(h, kd, vd ir.Val) ir.Val {
	pieces := b.stringList()
	cur := b.ld(h, runtime.CellData)
	first := b.t()
	b.emit(&ir.Mov{D: first, S: b.num(1), T: ir.TInt})
	top, end, sep := b.fresh(), b.fresh(), b.fresh()
	notFirst := b.fresh()
	b.at(top)
	bk := b.t()
	b.emit(&ir.Call{D: bk, HasD: true, Fn: "@map_next", Args: []ir.Val{h, cur},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	b.jz(bk, end)
	b.emit(&ir.Bin{Op: "+", D: cur, A: bk, B: b.num(runtime.BucketPad), T: ir.TInt})
	// The first visited bucket takes no separator. The flag is cleared on that first pass so
	// every later bucket takes one.
	b.jz(first, notFirst)
	b.emit(&ir.Mov{D: first, S: b.zero(), T: ir.TInt})
	b.jmp(sep)
	b.at(notFirst)
	b.addPiece(pieces, b.str(", "))
	b.at(sep)
	one := b.self(b.ld(bk, runtime.BucketKey), kd)
	if vd != nil {
		head := b.catFree(one, b.str(": "))
		val := b.self(b.ld(bk, runtime.BucketVal), vd)
		one = b.catFree(head, val)
		b.free(val)
	}
	b.addPiece(pieces, one)
	b.jmp(top)
	b.at(end)
	return b.joinPieces(pieces)
}

// strOf resolves a descriptor-relative string offset into a static string handle (`base + *(base + off)`).
func (b *pb) strOf(base ir.Val, off int) ir.Val {
	return b.bin("+", base, b.ld(base, off))
}

// shape formats a struct or class instance as `Name { f1: v1, f2: v2 }` (or `Name { }` when empty).
func (b *pb) shape(v, desc ir.Val) ir.Val {
	pieces := b.stringList()
	b.addPiece(pieces, b.strOf(desc, pdName))
	b.addPiece(pieces, b.str(" {"))
	n := b.ld(desc, pdNField)
	arr := b.bin("+", desc, b.ld(desc, pdFields))
	i := b.t()
	b.emit(&ir.Mov{D: i, S: b.zero(), T: ir.TInt})
	top, end, notFirst, sep := b.fresh(), b.fresh(), b.fresh(), b.fresh()
	b.at(top)
	b.ge(i, n, end)
	b.ne(i, b.zero(), notFirst)
	// Prepend a single space before the first field so empty structs format as `Name { }`.
	b.addPiece(pieces, b.str(" "))
	b.jmp(sep)
	b.at(notFirst)
	b.addPiece(pieces, b.str(", "))
	b.at(sep)
	e := b.idx(arr, i, pFieldSz)
	foff := b.ld(e, pfOff)
	fdesc := b.bin("+", desc, b.ld(e, pfType))
	// Field names reside in static read-only data (relative to `desc`), so join with `cat` rather than `catFree`.
	b.addPiece(pieces, b.cat(b.bin("+", desc, b.ld(e, pfName)), b.str(": ")))
	b.addPiece(pieces, b.self(b.fieldVal(v, foff, fdesc), fdesc))
	b.emit(&ir.Bin{Op: "+", D: i, A: i, B: b.num(1), T: ir.TInt})
	b.jmp(top)
	b.at(end)
	b.addPiece(pieces, b.str(" }"))
	return b.joinPieces(pieces)
}

// fieldVal loads a struct or class field at its exact storage width (1 byte for bool/byte,
// 4 bytes for unicode, 8 bytes otherwise) so narrow fields do not read adjacent bytes.
func (b *pb) fieldVal(v, off, fdesc ir.Val) ir.Val {
	out := b.t()
	kind := b.ld(fdesc, pdKind)
	base := b.bin("+", v, off)
	narrow, one, four := b.fresh(), b.fresh(), b.fresh()
	b.eq(kind, b.num(int64(ir.KindBool)), one)
	b.eq(kind, b.num(int64(ir.KindByte)), one)
	b.eq(kind, b.num(int64(ir.KindChar)), four)
	b.emit(&ir.Load{D: out, Base: base, Off: 0, T: ir.TInt})
	b.jmp(narrow)
	b.at(one)
	b.emit(&ir.Load{D: out, Base: base, Off: 0, T: ir.TInt, Size: 1})
	b.jmp(narrow)
	b.at(four)
	b.emit(&ir.Load{D: out, Base: base, Off: 0, T: ir.TInt, Size: 4})
	b.at(narrow)
	return out
}

// boxed formats a boxed `object` value by resolving its header type tag in `tab`.
// Boxed classes and structs pass the block pointer directly; boxed scalars dereference slot 0.
func (b *pb) boxed(v, tab ir.Val) ir.Val {
	d := b.boxDesc(v, tab)
	return b.orNull2(d, func() ir.Val {
		k := b.ld(d, pdKind)
		val := b.t()
		direct, done := b.fresh(), b.fresh()
		b.eq(k, b.num(int64(ir.KindStruct)), direct)
		b.eq(k, b.num(int64(ir.KindClass)), direct)
		b.emit(&ir.Mov{D: val, S: b.ld(v, 0), T: ir.TInt})
		b.jmp(done)
		b.at(direct)
		b.emit(&ir.Mov{D: val, S: v, T: ir.TInt})
		b.at(done)
		return b.self(val, d)
	}, pEllipsis) // Fall back to `...` if the header tag is missing from the tag table.
}

// orNull2 returns `orWhat` when `v == 0`, or evaluates `body` otherwise.
func (b *pb) orNull2(v ir.Val, body func() ir.Val, orWhat string) ir.Val {
	out := b.t()
	yes, done := b.fresh(), b.fresh()
	b.ne(v, b.zero(), yes)
	b.emit(&ir.Mov{D: out, S: b.str(orWhat), T: ir.TInt})
	b.jmp(done)
	b.at(yes)
	b.emit(&ir.Mov{D: out, S: body(), T: ir.TInt})
	b.at(done)
	return out
}
