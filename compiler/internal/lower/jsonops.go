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

// IR-synthesized JSON tree teardown, serialization, and query routines (`nef.json.*`).
// Core state and helpers reside in json.go; recursive-descent parsing resides in jsonparse.go.
package lower

import (
	"neflang.org/nf/internal/runtime"
)

// Internal helper symbols used within the JSON subsystem.
const (
	fnJSONFreeKeys   = "nef.json.free_keys"   // (keyList) -> free string keys, backing array, and list
	fnJSONFreeVals   = "nef.json.free_vals"   // (valList) -> recursively free child nodes, array, and list
	fnJSONRenderList = "nef.json.render_list" // (node, 0 array / 1 object) -> serialized JSON text
	fnJSONHexChar    = "nef.json.hex_char"    // (0..15) -> lowercase ASCII hex byte
)

// jsonBuildFree emits `nef.json.free(node)` to recursively deallocate a JSON tree.
//
// Like `nef.destroy`, each block header is checked for `FreeSentinel` and `DestroyingTag`
// and stamped with `DestroyingTag` before freeing child allocations. String payloads
// and object key strings are owned exclusively by their JSON node and freed directly.
func jsonBuildFree(l *L) {
	j, ok := openJSON(l, fnJSONFree, 1)
	if !ok {
		return
	}
	node := param(0)
	done := j.fresh()
	j.br("==", node, j.zero(), done)
	tag := j.ldSz(node, -8, 4)
	j.br("==", tag, j.num(runtime.FreeSentinel), done)
	j.br("==", tag, j.num(runtime.DestroyingTag), done)
	j.st32(node, -8, j.num(runtime.DestroyingTag))
	j.void("@free_guarded", j.ld(node, jsonText)) // Zero on non-string nodes (@free_guarded is a no-op on 0).
	j.void(fnJSONFreeKeys, j.ld(node, jsonKeys))
	j.void(fnJSONFreeVals, j.ld(node, jsonVals))
	j.void("@free_guarded", node)
	j.at(done)
	j.ret0()
}

// jsonBuildFreeKeys emits `nef.json.free_keys(list)` to free exclusively owned object
// key strings, followed by the backing slice buffer and the `list` header.
// Null handles (e.g., on array or scalar nodes) return immediately.
func jsonBuildFreeKeys(l *L) {
	j, ok := openJSON(l, fnJSONFreeKeys, 1)
	if !ok {
		return
	}
	list := param(0)
	done, gone := j.fresh(), j.fresh()
	j.br("==", list, j.zero(), gone)
	n := j.ld(list, runtime.CellLen)
	data := j.ld(list, runtime.CellData)
	i := j.t()
	j.mov(i, j.zero())
	top := j.fresh()
	j.at(top)
	j.br(">=", i, n, done)
	j.void("@free_guarded", j.ld(j.idx(data, i, 8), 0))
	j.addOne(i)
	j.jmp(top)
	j.at(done)
	j.void("@free_guarded", data)
	j.void("@free_guarded", list)
	j.at(gone)
	j.ret0()
}

// jsonBuildFreeVals emits `nef.json.free_vals(list)` to recursively free child subtrees,
// followed by the backing slice buffer and the `list` header.
func jsonBuildFreeVals(l *L) {
	j, ok := openJSON(l, fnJSONFreeVals, 1)
	if !ok {
		return
	}
	list := param(0)
	done, gone, top, empty := j.fresh(), j.fresh(), j.fresh(), j.fresh()
	j.br("==", list, j.zero(), gone)
	n := j.ld(list, runtime.CellLen)
	data := j.ld(list, runtime.CellData)
	i := j.t()
	j.mov(i, j.zero())
	j.at(top)
	j.br(">=", i, n, done)
	v := j.ld(j.idx(data, i, 8), 0)
	j.br("==", v, j.zero(), empty) // Slot detached by `take` / `take_at` holds null.
	j.void(fnJSONFree, v)
	j.at(empty)
	j.addOne(i)
	j.jmp(top)
	j.at(done)
	j.void("@free_guarded", data)
	j.void("@free_guarded", list)
	j.at(gone)
	j.ret0()
}

// jsonBuildHexChar emits `nef.json.hex_char(0..15)`, returning its lowercase ASCII hex byte.
func jsonBuildHexChar(l *L) {
	j, ok := openJSON(l, fnJSONHexChar, 1)
	if !ok {
		return
	}
	v := param(0)
	letter := j.fresh()
	j.br("<", v, j.num(10), letter)
	j.ret(j.add(v, j.num('a'-10)))
	j.at(letter)
	j.ret(j.add(v, j.num('0')))
}

// jsonBuildQuote emits `nef.json.quote(str)`, returning a newly allocated JSON string
// literal with `"`, `\`, and control characters `0x00..0x1F` (`\u00xx`) escaped and
// valid UTF-8 non-ASCII bytes copied verbatim in two passes (measure then populate).
func jsonBuildQuote(l *L) {
	j, ok := openJSON(l, fnJSONQuote, 1)
	if !ok {
		return
	}
	src := param(0)
	n := j.ld(src, runtime.StrBytes)
	body := j.add(src, j.num(jsonTextBody))
	// Pass 1: compute total output byte length.
	out := j.t()
	j.mov(out, j.num(2)) // Opening and closing quotes.
	i := j.t()
	j.mov(i, j.zero())
	top, end, two, six, cont := j.fresh(), j.fresh(), j.fresh(), j.fresh(), j.fresh()
	j.at(top)
	j.br(">=", i, n, end)
	c := j.byteAt(j.add(body, i))
	j.br("==", c, j.num('"'), two)
	j.br("==", c, j.num('\\'), two)
	j.br("<", c, j.num(0x20), six)
	j.mov(out, j.add(out, j.num(1)))
	j.jmp(cont)
	j.at(two)
	j.mov(out, j.add(out, j.num(2)))
	j.jmp(cont)
	j.at(six)
	j.mov(out, j.add(out, j.num(6)))
	j.at(cont)
	j.addOne(i)
	j.jmp(top)
	j.at(end)
	// Pass 2: allocate `[byteLen(8) | runeCount(8) | utf8Payload]` and emit escaped bytes.
	blk := j.call("@alloc", j.add(out, j.num(jsonTextBody)), j.num(runtime.TagStringRC))
	j.st(blk, runtime.StrBytes, out)
	w := j.add(blk, j.num(jsonTextBody))
	j.stByte(w, j.num('"'))
	j.mov(w, j.add(w, j.num(1)))
	j.mov(i, j.zero())
	fill, filled, escTwo, escSix, step := j.fresh(), j.fresh(), j.fresh(), j.fresh(), j.fresh()
	j.at(fill)
	j.br(">=", i, n, filled)
	c = j.byteAt(j.add(body, i))
	j.br("==", c, j.num('"'), escTwo)
	j.br("==", c, j.num('\\'), escTwo)
	j.br("<", c, j.num(0x20), escSix)
	j.stByte(w, c)
	j.mov(w, j.add(w, j.num(1)))
	j.jmp(step)
	j.at(escTwo)
	j.stByte(w, j.num('\\'))
	j.stByte(j.add(w, j.num(1)), c)
	j.mov(w, j.add(w, j.num(2)))
	j.jmp(step)
	j.at(escSix)
	// Write `\u00` followed by high and low hex nybbles.
	j.stByte(w, j.num('\\'))
	j.stByte(j.add(w, j.num(1)), j.num('u'))
	j.stByte(j.add(w, j.num(2)), j.num('0'))
	j.stByte(j.add(w, j.num(3)), j.num('0'))
	hi := j.bin(">>", c, j.num(4))
	j.stByte(j.add(w, j.num(4)), j.call(fnJSONHexChar, hi))
	lo := j.bin("&", c, j.num(0xF))
	j.stByte(j.add(w, j.num(5)), j.call(fnJSONHexChar, lo))
	j.mov(w, j.add(w, j.num(6)))
	j.at(step)
	j.addOne(i)
	j.jmp(fill)
	j.at(filled)
	j.stByte(w, j.num('"'))
	runes := j.call("@count_runes", j.add(blk, j.num(jsonTextBody)), out)
	j.st(blk, runtime.StrCount, runes)
	j.ret(blk)
}

// jsonBuildRender emits `nef.json.render(node)`, serializing a JSON tree into a freshly
// allocated JSON string. Null handles (including detached slots) serialize as `"null"`.
func jsonBuildRender(l *L) {
	j, ok := openJSON(l, fnJSONRender, 1)
	if !ok {
		return
	}
	var (
		null    = j.fresh()
		isInt   = j.fresh()
		isFloat = j.fresh()
		isText  = j.fresh()
		isArr   = j.fresh()
		isObj   = j.fresh()
		theEnd  = j.fresh()
	)
	node := param(0)
	j.br("==", node, j.zero(), null)
	kind := j.ld(node, jsonKind)
	for _, one := range []struct {
		k    int64
		word string
	}{
		{jsonNull, "null"}, {jsonTrue, "true"}, {jsonFalse, "false"},
	} {
		no := j.fresh()
		j.br("!=", kind, j.num(one.k), no)
		j.ret(j.freshText(j.str(one.word)))
		j.at(no)
	}
	j.br("==", kind, j.num(jsonIntKind), isInt)
	j.br("==", kind, j.num(jsonFloatKind), isFloat)
	j.br("==", kind, j.num(jsonTextKind), isText)
	j.br("==", kind, j.num(jsonArrayKind), isArr)
	j.br("==", kind, j.num(jsonObjectKind), isObj)
	j.jmp(theEnd)
	j.at(isArr)
	j.ret(j.call(fnJSONRenderList, node, j.zero()))
	j.at(isObj)
	j.ret(j.call(fnJSONRenderList, node, j.num(1)))
	j.at(isInt)
	j.ret(j.call("@int_str", j.ld(node, jsonInt)))
	j.at(isFloat)
	// Non-finite floats (NaN, ±Inf) are invalid JSON numbers and serialize as `null`.
	finite := j.call("@f_is_finite", j.ld(node, jsonFloat))
	okFloat := j.fresh()
	j.jnz(finite, okFloat)
	j.ret(j.freshText(j.str("null")))
	j.at(okFloat)
	j.ret(j.call("@float_str", j.ld(node, jsonFloat)))
	j.at(isText)
	j.ret(j.call(fnJSONQuote, j.ld(node, jsonText)))
	j.at(null)
	j.ret(j.freshText(j.str("null")))
	j.at(theEnd)
	j.ret(j.freshText(j.str("null")))
}

// jsonBuildRenderList emits `nef.json.render_list(node, wantObj)` to serialize a JSON
// array (`wantObj == 0`) or object (`wantObj == 1`). `jsonKeys` is loaded only on the
// object branch because array nodes leave `jsonKeys` null.
func jsonBuildRenderList(l *L) {
	j, ok := openJSON(l, fnJSONRenderList, 2)
	if !ok {
		return
	}
	var (
		top      = j.fresh()
		end      = j.fresh()
		notFirst = j.fresh()
		noKey    = j.fresh()
		isArr    = j.fresh()
		tailArr  = j.fresh()
		headOf   = j.fresh()
		tailOf   = j.fresh()
	)
	node, wantObj := param(0), param(1)
	vals := j.ld(node, jsonVals)
	n := j.ld(vals, runtime.CellLen)
	data := j.ld(vals, runtime.CellData)
	// Collect the pieces in a list and join them once. Concatenating into an accumulator copied
	// the whole prefix per element: rendering an n-element array was O(n²) in time and in bytes
	// allocated. The pieces are either static literals or freshly allocated text, so the list is
	// their only owner and @list_free_strings can release the element strings, the data block and
	// the list itself after the join.
	pieces := j.call("@list_new", j.zero(), j.num(tagStr))
	open := j.t()
	j.br("==", wantObj, j.zero(), isArr)
	j.mov(open, j.str("{"))
	j.jmp(headOf)
	j.at(isArr)
	j.mov(open, j.str("["))
	j.at(headOf)
	j.void("@list_add", pieces, open)
	i := j.t()
	j.mov(i, j.zero())
	j.at(top)
	j.br(">=", i, n, end)
	j.br("==", i, j.zero(), notFirst)
	j.void("@list_add", pieces, j.str(","))
	j.at(notFirst)
	j.br("==", wantObj, j.zero(), noKey)
	// Object member: emit `"key":` before the value.
	keys := j.ld(node, jsonKeys)
	keyTxt := j.ld(j.idx(j.ld(keys, runtime.CellData), i, 8), 0)
	j.void("@list_add", pieces, j.call(fnJSONQuote, keyTxt))
	j.void("@list_add", pieces, j.str(":"))
	j.at(noKey)
	child := j.ld(j.idx(data, i, 8), 0)
	j.void("@list_add", pieces, j.call(fnJSONRender, child))
	j.addOne(i)
	j.jmp(top)
	j.at(end)
	closer := j.t()
	j.br("==", wantObj, j.zero(), tailArr)
	j.mov(closer, j.str("}"))
	j.jmp(tailOf)
	j.at(tailArr)
	j.mov(closer, j.str("]"))
	j.at(tailOf)
	j.void("@list_add", pieces, closer)
	out := j.call("@list_join", pieces, j.str(""))
	j.void("@list_free_strings", pieces)
	j.ret(out)
}

// ---- JSON query and conversion routines ----

// jsonBuildKind emits `nef.json.kind(node)`, returning a freshly allocated string
// naming the node's JSON type (`"null"`, `"boolean"`, `"number"`, `"string"`, `"array"`, `"object"`).
func jsonBuildKind(l *L) {
	j, ok := openJSON(l, fnJSONKind, 1)
	if !ok {
		return
	}
	kind := j.ld(param(0), jsonKind)
	for k, word := range jsonKinds {
		no := j.fresh()
		j.br("!=", kind, j.num(int64(k)), no)
		j.ret(j.freshText(j.str(word)))
		j.at(no)
	}
	j.ret(j.freshText(j.str("null")))
}

// jsonBuildCount emits `nef.json.count(node)`, returning the item/member count for
// arrays and objects or 0 for scalar and null nodes.
func jsonBuildCount(l *L) {
	j, ok := openJSON(l, fnJSONCount, 1)
	if !ok {
		return
	}
	yes, nope := j.fresh(), j.fresh()
	node := param(0)
	kind := j.ld(node, jsonKind)
	j.br("==", kind, j.num(jsonArrayKind), yes)
	j.br("!=", kind, j.num(jsonObjectKind), nope)
	j.at(yes)
	j.ret(j.ld(j.ld(node, jsonVals), runtime.CellLen))
	j.at(nope)
	j.ret(j.zero())
}

// jsonBuildKeys emits `nef.json.keys(node)`, returning a new `list<string>` containing
// fresh copies of an object's keys in insertion order (or an empty list for non-objects).
func jsonBuildKeys(l *L) {
	j, ok := openJSON(l, fnJSONKeys, 1)
	if !ok {
		return
	}
	done, top := j.fresh(), j.fresh()
	node := param(0)
	out := j.call("@list_new", j.zero(), j.num(tagStr))
	j.br("!=", j.ld(node, jsonKind), j.num(jsonObjectKind), done)
	keys := j.ld(node, jsonKeys)
	n := j.ld(keys, runtime.CellLen)
	data := j.ld(keys, runtime.CellData)
	i := j.t()
	j.mov(i, j.zero())
	j.at(top)
	j.br(">=", i, n, done)
	one := j.ld(j.idx(data, i, 8), 0)
	fresh := j.call("@str_sub", one, j.zero(), j.ld(one, runtime.StrBytes))
	j.void("@list_add", out, fresh)
	j.addOne(i)
	j.jmp(top)
	j.at(done)
	j.ret(out)
}

// jsonBuildHas emits `nef.json.has(node, key)`, returning 1 if `node` is an object
// containing `key` and 0 otherwise without modifying the tree.
func jsonBuildHas(l *L) {
	j, ok := openJSON(l, fnJSONHas, 2)
	if !ok {
		return
	}
	nope := j.fresh()
	node, key := param(0), param(1)
	j.br("!=", j.ld(node, jsonKind), j.num(jsonObjectKind), nope)
	i := j.call("@list_index_of", j.ld(node, jsonKeys), key, j.num(1))
	j.br("<", i, j.num(0), nope)
	j.ret(j.num(1))
	j.at(nope)
	j.ret(j.zero())
}

// jsonBuildAt emits `nef.json.at(node, key)` (`take == false`, read-only borrow) or
// `nef.json.take(node, key)` (`take == true`, zeroes the slot and transfers ownership),
// returning a null handle if `node` is not an object or `key` is absent.
func jsonBuildAt(l *L, take bool) {
	name := fnJSONAt
	if take {
		name = fnJSONTake
	}
	j, ok := openJSON(l, name, 2)
	if !ok {
		return
	}
	nope := j.fresh()
	node, key := param(0), param(1)
	j.br("!=", j.ld(node, jsonKind), j.num(jsonObjectKind), nope)
	i := j.call("@list_index_of", j.ld(node, jsonKeys), key, j.num(1))
	j.br("<", i, j.num(0), nope)
	cell := j.idx(j.ld(j.ld(node, jsonVals), runtime.CellData), i, 8)
	v := j.ld(cell, 0)
	if take {
		j.st(cell, 0, j.zero())
	}
	j.ret(v)
	j.at(nope)
	j.ret(j.zero())
}

// jsonBuildItem emits `nef.json.item(node, index)` (`take == false`, read-only borrow)
// or `nef.json.take_item(node, index)` (`take == true`, zeroes the slot and transfers
// ownership while keeping array length unchanged), returning null if out of bounds.
func jsonBuildItem(l *L, take bool) {
	name := fnJSONItem
	if take {
		name = fnJSONTakeI
	}
	j, ok := openJSON(l, name, 2)
	if !ok {
		return
	}
	nope := j.fresh()
	node, at := param(0), param(1)
	j.br("!=", j.ld(node, jsonKind), j.num(jsonArrayKind), nope)
	vals := j.ld(node, jsonVals)
	j.br("<", at, j.zero(), nope)
	j.br(">=", at, j.ld(vals, runtime.CellLen), nope)
	cell := j.idx(j.ld(vals, runtime.CellData), at, 8)
	v := j.ld(cell, 0)
	if take {
		j.st(cell, 0, j.zero())
	}
	j.ret(v)
	j.at(nope)
	j.ret(j.zero())
}

// jsonBuildToText emits `nef.json.to_text(node)`, returning a fresh copy of the string
// payload for string nodes or a null handle otherwise.
func jsonBuildToText(l *L) {
	j, ok := openJSON(l, fnJSONToText, 1)
	if !ok {
		return
	}
	nope := j.fresh()
	node := param(0)
	j.br("!=", j.ld(node, jsonKind), j.num(jsonTextKind), nope)
	one := j.ld(node, jsonText)
	j.ret(j.call("@str_sub", one, j.zero(), j.ld(one, runtime.StrBytes)))
	j.at(nope)
	j.ret(j.zero())
}

// jsonBuildToInt emits `nef.json.to_int(node, default)`, returning the int64 value
// for integer-literal nodes or `default` otherwise.
func jsonBuildToInt(l *L) {
	j, ok := openJSON(l, fnJSONToInt, 2)
	if !ok {
		return
	}
	nope := j.fresh()
	node := param(0)
	j.br("!=", j.ld(node, jsonKind), j.num(jsonIntKind), nope)
	j.ret(j.ld(node, jsonInt))
	j.at(nope)
	j.ret(param(1))
}

// jsonBuildToFloat emits `nef.json.to_float(node, defaultBits)`, returning the float64
// bit pattern for both integer and float nodes or `defaultBits` otherwise.
func jsonBuildToFloat(l *L) {
	j, ok := openJSON(l, fnJSONToFloat, 2)
	if !ok {
		return
	}
	yes, nope := j.fresh(), j.fresh()
	node := param(0)
	kind := j.ld(node, jsonKind)
	j.br("==", kind, j.num(jsonIntKind), yes)
	j.br("!=", kind, j.num(jsonFloatKind), nope)
	j.at(yes)
	j.ret(j.ld(node, jsonFloat))
	j.at(nope)
	j.ret(param(1))
}

// jsonBuildToBool emits `nef.json.to_bool(node, default)`, returning 1 or 0 for
// boolean nodes or `default` otherwise.
func jsonBuildToBool(l *L) {
	j, ok := openJSON(l, fnJSONToBool, 2)
	if !ok {
		return
	}
	yes, nope := j.fresh(), j.fresh()
	kind := j.ld(param(0), jsonKind)
	j.br("==", kind, j.num(jsonTrue), yes)
	j.br("!=", kind, j.num(jsonFalse), nope)
	j.ret(j.zero()) // jsonFalse node
	j.at(yes)
	j.ret(j.num(1))
	j.at(nope)
	j.ret(param(1))
}

// jsonBuildExplain emits `nef.json.explain(src)`, returning `""` if `src` is valid JSON
// or `"line <line>, column <col>: <reason>"` describing the first syntax error.
// Re-parsing makes `json.explain` stateless with respect to prior `json.parse` calls.
func jsonBuildExplain(l *L) {
	j, ok := openJSON(l, fnJSONExplain, 1)
	if !ok {
		return
	}
	var (
		isBad = j.fresh()
		top   = j.fresh()
		end   = j.fresh()
		isNL  = j.fresh()
		isCP  = j.fresh()
		cont  = j.fresh()
		done  = j.fresh()
	)
	root := j.call(fnJSONParse, param(0))
	j.br("==", root, j.zero(), isBad)
	j.void(fnJSONFree, root)
	j.ret(j.freshText(j.str(""))) // Valid JSON: return empty string.
	j.at(isBad)
	// Compute 1-based line and Unicode code-point column up to `jstate.errAt`.
	buf := j.g(j.s.buf)
	at := j.g(j.s.errAt)
	line := j.t()
	col := j.t()
	i := j.t()
	j.mov(line, j.num(1))
	j.mov(col, j.num(1))
	j.mov(i, j.zero())
	j.at(top)
	j.br(">=", i, at, end)
	c := j.byteAt(j.add(buf, i))
	j.br("==", c, j.num('\n'), isNL)
	// Count ASCII bytes (< 0x80) and UTF-8 lead bytes (>= 0xC0) as one column each;
	// skip UTF-8 continuation bytes (0x80..0xBF).
	j.br("<", c, j.num(0x80), isCP)
	j.br(">=", c, j.num(0xC0), isCP)
	j.jmp(cont)
	j.at(isCP)
	j.addOne(col)
	j.jmp(cont)
	j.at(isNL)
	j.addOne(line)
	j.mov(col, j.num(1))
	j.at(cont)
	j.addOne(i)
	j.jmp(top)
	j.at(end)
	// Assemble `"line <line>, column <col>: <reason>"` into `acc`, updating the same IR slot at each step.
	acc := j.t()
	j.mov(acc, j.str(""))
	one := j.t()
	j.mov(acc, j.catFree(acc, j.str("line ")))
	j.mov(one, j.call("@int_str", line))
	j.mov(acc, j.catFree(acc, one))
	j.free(one)
	j.mov(acc, j.catFree(acc, j.str(", column ")))
	j.mov(one, j.call("@int_str", col))
	j.mov(acc, j.catFree(acc, one))
	j.free(one)
	j.mov(acc, j.catFree(acc, j.str(": ")))
	code := j.g(j.s.err)
	for k := 1; k < len(jsonReasons); k++ {
		no := j.fresh()
		j.br("!=", code, j.num(int64(k)), no)
		piece := j.freshText(j.str(jsonReasons[k]))
		j.mov(acc, j.catFree(acc, piece))
		j.free(piece)
		j.jmp(done)
		j.at(no)
	}
	j.at(done)
	j.ret(acc)
}
