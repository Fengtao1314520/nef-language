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

// IR-synthesized JSON construction, native-value conversion (`nef.json.of`), and
// mutation routines (`nef.json.*`).
//
// `nef.json.of` walks runtime type descriptors using the same dispatch table as
// `nef.print` (print.go), building fresh `Json` tree nodes while borrowing source
// values read-only. Query/serialization routines live in jsonops.go; parsing lives
// in jsonparse.go.
package lower

import (
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/runtime"
)

const (
	fnJSONOf        = "nef.json.of"           // (val, desc) -> newly constructed Json node
	fnJSONOfInt     = "nef.json.of_int"       // (int64) -> number node with int and float slots populated
	fnJSONOfFloat   = "nef.json.of_float"     // (float64Bits) -> float number node
	fnJSONOfBool    = "nef.json.of_bool"      // (0 / 1) -> boolean node
	fnJSONOfText    = "nef.json.of_text"      // (str) -> string node owning a copied string payload
	fnJSONKeyText   = "nef.json.key_text"     // (keyVal, desc) -> freshly allocated object key string
	fnJSONNewObject = "nef.json.empty_object" // () -> empty JSON object node
	fnJSONNewArray  = "nef.json.empty_array"  // () -> empty JSON array node
	fnJSONSet       = "nef.json.set"          // (obj, key, node) -> insert or overwrite member
	fnJSONPush      = "nef.json.push"         // (arr, node) -> append element
	fnJSONInsertAt  = "nef.json.insert_at"    // (arr, index, node) -> insert element before index
	fnJSONReplaceAt = "nef.json.replace_at"   // (arr, index, node) -> overwrite element and free old subtree
	fnJSONDelKey    = "nef.json.remove_key"   // (obj, key) -> 1 if removed (freeing key & subtree), 0 otherwise
	fnJSONDelAt     = "nef.json.remove_at"    // (arr, index) -> detach and return element, shifting tail left
	fnJSONClearNode = "nef.json.clear_node"   // (node) -> free all children of an array or object in place
)

// jsonFnsWrite lists the fifteen JSON construction and mutation IR symbols.
var jsonFnsWrite = []string{
	fnJSONOf, fnJSONOfInt, fnJSONOfFloat, fnJSONOfBool, fnJSONOfText, fnJSONKeyText,
	fnJSONNewObject, fnJSONNewArray, fnJSONSet, fnJSONPush, fnJSONInsertAt, fnJSONReplaceAt,
	fnJSONDelKey, fnJSONDelAt, fnJSONClearNode,
}

// maxJSONDepth caps recursion depth in `nef.json.of` alongside cycle detection;
// both cycle hits and depth-limit hits produce a JSON `null` node.
const maxJSONDepth = maxPrintDepth

// buildJSONWrite emits all fifteen JSON construction and mutation IR functions.
func buildJSONWrite(l *L) {
	for _, name := range jsonFnsWrite {
		l.p.Func(name)
	}
	jsonBuildOfInt(l)
	jsonBuildOfFloat(l)
	jsonBuildOfBool(l)
	jsonBuildOfText(l)
	jsonBuildKeyText(l)
	jsonBuildNewObject(l)
	jsonBuildNewArray(l)
	jsonBuildSet(l)
	jsonBuildPush(l)
	jsonBuildInsertAt(l)
	jsonBuildReplaceAt(l)
	jsonBuildDelKey(l)
	jsonBuildDelAt(l)
	jsonBuildClearNode(l)
	jsonBuildOf(l)
}

// guardNode checks `ident` against the active ancestor trail and `maxJSONDepth`,
// returning a `jsonNull` node on reference cycles or depth overflow.
func guardNode(j *jb, ident ir.Val, body func() ir.Val) ir.Val {
	out := j.t()
	yes, hit, done, top := j.fresh(), j.fresh(), j.fresh(), j.fresh()

	tr := j.t()
	got, after := j.fresh(), j.fresh()
	j.mov(tr, j.g(j.s.trail))
	j.br("!=", tr, j.zero(), got)
	fresh := j.t()
	j.emit(&ir.Call{D: fresh, HasD: true, Fn: "@alloc",
		Args: []ir.Val{j.num(int64(maxJSONDepth) * 8), j.num(0)},
		FT:   []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	j.setG(j.s.trail, fresh)
	j.mov(tr, fresh)
	j.jmp(after)
	j.at(got)
	j.mov(tr, j.g(j.s.trail))
	j.at(after)

	depth := j.g(j.s.depth)
	j.br(">=", depth, j.num(int64(maxJSONDepth)), hit)
	i := j.t()
	j.mov(i, j.zero())
	j.at(top)
	j.br(">=", i, depth, yes)
	j.br("==", j.ld(j.idx(tr, i, 8), 0), ident, hit)
	j.addOne(i)
	j.jmp(top)

	j.at(yes)
	j.st(j.idx(tr, depth, 8), 0, ident)
	j.setG(j.s.depth, j.add(depth, j.num(1)))
	inner := body()
	j.setG(j.s.depth, j.minus(j.g(j.s.depth), j.num(1)))
	j.mov(out, inner)
	j.jmp(done)

	j.at(hit)
	j.mov(out, j.call(fnJSONNew, j.num(jsonNull)))
	j.at(done)
	return out
}

// shapeFail invokes `@json_shape_fail` in the runtime to throw error code 10114
// when a mutation operation targets an incompatible JSON node kind.
func shapeFail(j *jb) {
	j.void("@json_shape_fail")
}

// notKind asserts that `node` has kind `want`, throwing error 10114 otherwise.
func (j *jb) notKind(node ir.Val, want int64) {
	okay := j.fresh()
	j.br("==", j.ld(node, jsonKind), j.num(want), okay)
	shapeFail(j)
	j.at(okay)
}

// jsonBuildOfInt emits `nef.json.of_int(v)`, populating both `jsonInt` and `jsonFloat`
// so `to_int` and `to_float` both succeed on programmatically constructed integer nodes.
func jsonBuildOfInt(l *L) {
	j, ok := openJSON(l, fnJSONOfInt, 1)
	if !ok {
		return
	}
	v := param(0)
	node := j.call(fnJSONNew, j.num(jsonIntKind))
	j.st(node, jsonInt, v)
	dbl := j.t()
	j.emit(&ir.Cvt{D: dbl, S: v, To: ir.TFlt})
	j.st(node, jsonFloat, dbl)
	j.ret(node)
}

// jsonBuildOfFloat emits `nef.json.of_float(bits)` to construct a float number node.
func jsonBuildOfFloat(l *L) {
	j, ok := openJSON(l, fnJSONOfFloat, 1)
	if !ok {
		return
	}
	node := j.call(fnJSONNew, j.num(jsonFloatKind))
	j.st(node, jsonFloat, param(0))
	j.ret(node)
}

// jsonBuildOfBool emits `nef.json.of_bool(v)` to construct a `jsonTrue` or `jsonFalse` node.
func jsonBuildOfBool(l *L) {
	j, ok := openJSON(l, fnJSONOfBool, 1)
	if !ok {
		return
	}
	isTrue := j.fresh()
	j.br("==", param(0), j.zero(), isTrue)
	j.ret(j.call(fnJSONNew, j.num(jsonTrue)))
	j.at(isTrue)
	j.ret(j.call(fnJSONNew, j.num(jsonFalse)))
}

// jsonBuildOfText emits `nef.json.of_text(src)`, copying the UTF-8 payload so the
// resulting node owns its string independently of the caller.
func jsonBuildOfText(l *L) {
	j, ok := openJSON(l, fnJSONOfText, 1)
	if !ok {
		return
	}
	src := param(0)
	node := j.call(fnJSONNew, j.num(jsonTextKind))
	cp := j.call("@str_sub", src, j.zero(), j.ld(src, runtime.StrBytes))
	j.st(node, jsonText, cp)
	j.ret(node)
}

// jsonBuildKeyText emits `nef.json.key_text(val, desc)` to produce an owned object
// key string (copying string keys directly or formatting scalar keys via `nef.print`).
func jsonBuildKeyText(l *L) {
	j, ok := openJSON(l, fnJSONKeyText, 2)
	if !ok {
		return
	}
	v, desc := param(0), param(1)
	isText := j.fresh()
	j.br("==", j.ld(desc, pdKind), j.num(int64(ir.KindString)), isText)
	j.ret(j.call(printFn, v, desc))
	j.at(isText)
	j.ret(j.call("@str_sub", v, j.zero(), j.ld(v, runtime.StrBytes)))
}

// jsonBuildNewObject emits `nef.json.empty_object()`.
func jsonBuildNewObject(l *L) {
	j, ok := openJSON(l, fnJSONNewObject, 0)
	if !ok {
		return
	}
	node := j.call(fnJSONNew, j.num(jsonObjectKind))
	j.st(node, jsonKeys, j.call("@list_new", j.zero(), j.num(tagStr)))
	j.st(node, jsonVals, j.call("@list_new", j.zero(), j.zero()))
	j.ret(node)
}

// jsonBuildNewArray emits `nef.json.empty_array()`.
func jsonBuildNewArray(l *L) {
	j, ok := openJSON(l, fnJSONNewArray, 0)
	if !ok {
		return
	}
	node := j.call(fnJSONNew, j.num(jsonArrayKind))
	j.st(node, jsonVals, j.call("@list_new", j.zero(), j.num(tagList)))
	j.ret(node)
}

// jsonBuildSet emits `nef.json.set(obj, key, child)`, copying `key` and inserting or
// overwriting the entry via `nef.json.pair`.
func jsonBuildSet(l *L) {
	j, ok := openJSON(l, fnJSONSet, 3)
	if !ok {
		return
	}
	node, key, child := param(0), param(1), param(2)
	j.notKind(node, jsonObjectKind)
	cp := j.call("@str_sub", key, j.zero(), j.ld(key, runtime.StrBytes))
	j.void(fnJSONPair, node, cp, child)
	j.ret0()
}

// jsonBuildPush emits `nef.json.push(arr, child)` to append `child` to a JSON array.
func jsonBuildPush(l *L) {
	j, ok := openJSON(l, fnJSONPush, 2)
	if !ok {
		return
	}
	node, child := param(0), param(1)
	j.notKind(node, jsonArrayKind)
	j.void("@list_add", j.ld(node, jsonVals), child)
	j.ret0()
}

// jsonBuildInsertAt emits `nef.json.insert_at(arr, index, child)`. Out-of-range
// indices throw error code 10031 inside `@list_insert`.
func jsonBuildInsertAt(l *L) {
	j, ok := openJSON(l, fnJSONInsertAt, 3)
	if !ok {
		return
	}
	node, at, child := param(0), param(1), param(2)
	j.notKind(node, jsonArrayKind)
	j.void("@list_insert", j.ld(node, jsonVals), at, child)
	j.ret0()
}

// jsonBuildReplaceAt emits `nef.json.replace_at(arr, index, child)`, replacing the
// element at `index` and freeing the overwritten subtree.
func jsonBuildReplaceAt(l *L) {
	j, ok := openJSON(l, fnJSONReplaceAt, 3)
	if !ok {
		return
	}
	node, at, child := param(0), param(1), param(2)
	j.notKind(node, jsonArrayKind)
	cell := j.call("@list_at", j.ld(node, jsonVals), at)
	old := j.ld(cell, 0)
	j.st(cell, 0, child)
	j.void(fnJSONFree, old)
	j.ret0()
}

// jsonBuildDelKey emits `nef.json.remove_key(obj, key)`, removing `key` and its
// associated value from both parallel lists and freeing both allocations.
func jsonBuildDelKey(l *L) {
	j, ok := openJSON(l, fnJSONDelKey, 2)
	if !ok {
		return
	}
	nope := j.fresh()
	node, key := param(0), param(1)
	j.notKind(node, jsonObjectKind)
	keys := j.ld(node, jsonKeys)
	vals := j.ld(node, jsonVals)
	i := j.call("@list_index_of", keys, key, j.num(1))
	j.br("<", i, j.zero(), nope)
	j.void("@free_guarded", j.ld(j.call("@list_at", keys, i), 0))
	j.void(fnJSONFree, j.ld(j.call("@list_at", vals, i), 0))
	j.void("@list_shift_out", keys, i)
	j.void("@list_shift_out", vals, i)
	j.ret(j.num(1))
	j.at(nope)
	j.ret(j.zero())
}

// jsonBuildDelAt emits `nef.json.remove_at(arr, index)`, detaching and returning the
// element at `index` while shifting subsequent elements left.
func jsonBuildDelAt(l *L) {
	j, ok := openJSON(l, fnJSONDelAt, 2)
	if !ok {
		return
	}
	node, at := param(0), param(1)
	j.notKind(node, jsonArrayKind)
	vals := j.ld(node, jsonVals)
	cell := j.call("@list_at", vals, at)
	one := j.ld(cell, 0)
	j.void("@list_shift_out", vals, at)
	j.ret(one)
}

// jsonBuildClearNode emits `nef.json.clear_node(node)` to pop and free all children
// of a JSON array or object in place.
func jsonBuildClearNode(l *L) {
	j, ok := openJSON(l, fnJSONClearNode, 1)
	if !ok {
		return
	}
	node := param(0)
	isArr, isObj, done := j.fresh(), j.fresh(), j.fresh()
	kind := j.ld(node, jsonKind)
	j.br("==", kind, j.num(jsonArrayKind), isArr)
	j.br("==", kind, j.num(jsonObjectKind), isObj)
	shapeFail(j)
	j.at(isObj)
	j.dropAll(j.ld(node, jsonKeys), false)
	j.at(isArr)
	j.dropAll(j.ld(node, jsonVals), true)
	j.at(done)
	j.ret0()
}

// dropAll pops all elements from `list` via `@list_pop_last`, freeing child JSON
// subtrees when `sub == true` or string keys when `sub == false`.
func (j *jb) dropAll(list ir.Val, sub bool) {
	top, end := j.fresh(), j.fresh()
	j.at(top)
	j.br("==", j.ld(list, runtime.CellLen), j.zero(), end)
	one := j.call("@list_pop_last", list)
	if sub {
		j.void(fnJSONFree, one)
	} else {
		j.void("@free_guarded", one)
	}
	j.jmp(top)
	j.at(end)
}

// jsonBuildOf emits `nef.json.of(val, desc)` to convert a native Nef value into a
// freshly allocated `Json` tree via its runtime type descriptor without altering
// source ownership. Cycles and depth overflow yield `jsonNull` via `guardNode`.
func jsonBuildOf(l *L) {
	j, ok := openJSON(l, fnJSONOf, 2)
	if !ok {
		return
	}
	j.trail = l.json.trail
	j.depth = l.json.depth
	v, desc := param(0), param(1)
	child := func(off int) ir.Val { return j.bin("+", desc, j.ld(desc, off)) }

	cases := []struct {
		k  ir.DescKind
		fn func() ir.Val
	}{
		{ir.KindInt, func() ir.Val { return j.call(fnJSONOfInt, v) }},
		{ir.KindByte, func() ir.Val { return j.call(fnJSONOfInt, v) }},
		{ir.KindBool, func() ir.Val { return j.call(fnJSONOfBool, v) }},
		{ir.KindChar, func() ir.Val { return j.charNode(v) }},
		{ir.KindFloat, func() ir.Val { return j.call(fnJSONOfFloat, v) }},
		{ir.KindString, func() ir.Val { return j.notNull(v, func() ir.Val { return j.call(fnJSONOfText, v) }) }},
		{ir.KindList, func() ir.Val { return j.listNode(v, child(pdElem)) }},
		{ir.KindDict, func() ir.Val { return j.dictNode(v, child(pdKey), child(pdElem)) }},
		{ir.KindStruct, func() ir.Val { return j.shapeNode(v, desc) }},
		{ir.KindClass, func() ir.Val { return j.shapeNode(v, desc) }},
		{ir.KindTaggedEnum, func() ir.Val { return j.taggedEnumNode(v, desc) }},
		{ir.KindBox, func() ir.Val { return j.boxNode(v, child(pdElem)) }},
		{ir.KindNull, func() ir.Val { return j.call(fnJSONNew, j.num(jsonNull)) }},
	}
	body := make([]ir.Label, len(cases))
	kind := j.ld(desc, pdKind)
	for i, c := range cases {
		body[i] = j.fresh()
		j.br("==", kind, j.num(int64(c.k)), body[i])
	}
	last := j.fresh()
	j.jmp(last)
	for i := range cases {
		j.at(body[i])
		j.ret(cases[i].fn())
	}
	j.at(last)
	j.ret(j.call(fnJSONNew, j.num(jsonNull)))
}

// notNull returns a `jsonNull` node when `v == 0`, or evaluates `body` otherwise.
func (j *jb) notNull(v ir.Val, body func() ir.Val) ir.Val {
	out := j.t()
	yes, done := j.fresh(), j.fresh()
	j.br("!=", v, j.zero(), yes)
	j.mov(out, j.call(fnJSONNew, j.num(jsonNull)))
	j.jmp(done)
	j.at(yes)
	j.mov(out, body())
	j.at(done)
	return out
}

// charNode converts a `unicode` code point into a single-character JSON string node.
func (j *jb) charNode(v ir.Val) ir.Val {
	txt := j.call("@char_str", v)
	node := j.call(fnJSONOfText, txt)
	j.free(txt)
	return node
}

// listNode converts a native `list` into a JSON array node.
func (j *jb) listNode(v, ed ir.Val) ir.Val {
	return j.notNull(v, func() ir.Val {
		return guardNode(j, v, func() ir.Val {
			out := j.call(fnJSONNewArray)
			n := j.ld(v, runtime.CellLen)
			data := j.ld(v, runtime.CellData)
			i := j.t()
			j.mov(i, j.zero())
			top, end := j.fresh(), j.fresh()
			j.at(top)
			j.br(">=", i, n, end)
			one := j.call(fnJSONOf, j.ld(j.idx(data, i, 8), 0), ed)
			j.void("@list_add", j.ld(out, jsonVals), one)
			j.addOne(i)
			j.jmp(top)
			j.at(end)
			return out
		})
	})
}

// dictNode converts a native `dict` into a JSON object node by iterating occupied buckets.
func (j *jb) dictNode(v, kd, vd ir.Val) ir.Val {
	return j.notNull(v, func() ir.Val {
		return guardNode(j, v, func() ir.Val {
			out := j.call(fnJSONNewObject)
			cur := j.ld(v, runtime.CellData)
			top, end := j.fresh(), j.fresh()
			j.at(top)
			bk := j.call("@map_next", v, cur)
			j.br("==", bk, j.zero(), end)
			j.mov(cur, j.add(bk, j.num(runtime.BucketPad)))
			key := j.call(fnJSONKeyText, j.ld(bk, runtime.BucketKey), kd)
			one := j.call(fnJSONOf, j.ld(bk, runtime.BucketVal), vd)
			j.void(fnJSONPair, out, key, one)
			j.jmp(top)
			j.at(end)
			return out
		})
	})
}

// shapeNode converts a struct or class instance into a JSON object node by reading
// its registered field descriptors without disturbing source field ownership.
func (j *jb) shapeNode(v, desc ir.Val) ir.Val {
	return j.notNull(v, func() ir.Val {
		return guardNode(j, v, func() ir.Val {
			out := j.call(fnJSONNewObject)
			n := j.ld(desc, pdNField)
			arr := j.bin("+", desc, j.ld(desc, pdFields))
			i := j.t()
			j.mov(i, j.zero())
			top, end := j.fresh(), j.fresh()
			j.at(top)
			j.br(">=", i, n, end)
			e := j.idx(arr, i, pFieldSz)
			fdesc := j.bin("+", desc, j.ld(e, pfType))
			one := j.call(fnJSONOf, j.fieldVal(v, j.ld(e, pfOff), fdesc), fdesc)
			// Field names point into the static string pool (zero-size header), so @free_guarded is a no-op.
			name := j.bin("+", desc, j.ld(e, pfName))
			j.void(fnJSONPair, out, name, one)
			j.addOne(i)
			j.jmp(top)
			j.at(end)
			return out
		})
	})
}

// taggedEnumNode converts a tagged data enum instance into a flat JSON object:
// `{"tag": "<VariantName>", ...activeVariantFields}`.
func (j *jb) taggedEnumNode(v, desc ir.Val) ir.Val {
	return j.notNull(v, func() ir.Val {
		return guardNode(j, v, func() ir.Val {
			out := j.call(fnJSONNewObject)
			tag := j.ld(v, 0)
			// Scan desc.Tags for the active variant descriptor.
			nTags := j.ld(desc, pdNTag)
			tagArr := j.bin("+", desc, j.ld(desc, pdTags))
			ti := j.t()
			j.mov(ti, j.zero())
			vd := j.t()
			j.mov(vd, j.zero())
			findTop, findNext, findEnd := j.fresh(), j.fresh(), j.fresh()
			j.at(findTop)
			j.br(">=", ti, nTags, findEnd)
			te := j.idx(tagArr, ti, pTagSz)
			j.br("!=", j.ld(te, ptTag), tag, findNext)
			j.mov(vd, j.bin("+", desc, j.ld(te, ptDesc)))
			j.jmp(findEnd)
			j.at(findNext)
			j.addOne(ti)
			j.jmp(findTop)
			j.at(findEnd)

			done := j.fresh()
			j.br("==", vd, j.zero(), done)
			// Emit `"tag": "<VariantName>"`.
			vname := j.bin("+", vd, j.ld(vd, pdName))
			tagNode := j.call(fnJSONOfText, vname)
			j.void(fnJSONPair, out, j.msg("tag"), tagNode)
			// Emit each active variant payload field as a sibling key on the same flat object.
			n := j.ld(vd, pdNField)
			arr := j.bin("+", vd, j.ld(vd, pdFields))
			i := j.t()
			j.mov(i, j.zero())
			top, end := j.fresh(), j.fresh()
			j.at(top)
			j.br(">=", i, n, end)
			e := j.idx(arr, i, pFieldSz)
			fdesc := j.bin("+", vd, j.ld(e, pfType))
			one := j.call(fnJSONOf, j.fieldVal(v, j.ld(e, pfOff), fdesc), fdesc)
			name := j.bin("+", vd, j.ld(e, pfName))
			j.void(fnJSONPair, out, name, one)
			j.addOne(i)
			j.jmp(top)
			j.at(end)
			j.at(done)
			return out
		})
	})
}

// boxNode unwraps a boxed `object` via the runtime type tag table and converts its inner value.
func (j *jb) boxNode(v, tab ir.Val) ir.Val {
	return j.notNull(v, func() ir.Val {
		d := j.boxDesc(v, tab)
		return j.notNull(d, func() ir.Val {
			inner := j.t()
			direct, done := j.fresh(), j.fresh()
			k := j.ld(d, pdKind)
			j.br("==", k, j.num(int64(ir.KindStruct)), direct)
			j.br("==", k, j.num(int64(ir.KindClass)), direct)
			j.mov(inner, j.ld(v, 0))
			j.jmp(done)
			j.at(direct)
			j.mov(inner, v)
			j.at(done)
			return j.call(fnJSONOf, inner, d)
		})
	})
}
