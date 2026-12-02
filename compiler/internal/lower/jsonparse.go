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

// Recursive-descent JSON parser routines (`nef.json.*`): strings, numbers, objects,
// arrays, and top-level input validation. Shared state and IR helpers live in json.go.
package lower

import (
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/runtime"
)

// jsonBuildText emits `nef.json.textof()` to parse a quoted JSON string and return
// its decoded heap string (or a null handle on syntax error).
//
// Pass 1 validates UTF-8 bytes and escape sequences up to the closing quote and records
// whether any escape occurred. Unescaped strings return via a single `@str_sub` slice;
// escaped strings run Pass 2 to concatenate literal spans and decoded code points.
func jsonBuildText(l *L) {
	j, ok := openJSON(l, fnJSONText, 0)
	if !ok {
		return
	}
	j.wsIn()
	quote := j.fresh()
	j.br("==", j.char(0), j.num('"'), quote)
	j.errIn(jsonQuote)
	j.ret(j.zero())
	j.at(quote)
	j.adv(1)
	start := j.t()
	j.mov(start, j.pos())
	esc := j.t()
	j.mov(esc, j.zero())

	// ---- Pass 1: validate string literal and detect escapes ----
	top, cut, ctrl, plain, escBad, done, second := j.fresh(), j.fresh(), j.fresh(),
		j.fresh(), j.fresh(), j.fresh(), j.fresh()
	j.at(top)
	c := j.char(0)
	j.br("==", c, j.num(-1), cut)
	j.br("==", c, j.num('"'), done)
	j.br("<", c, j.num(0x20), ctrl)
	j.br("!=", c, j.num('\\'), plain)
	cp := j.call(fnJSONUnesc)
	j.br("==", cp, j.num(-1), escBad) // Error already recorded in jstate by nef.json.unesc.
	j.mov(esc, j.num(1))
	j.jmp(top)
	j.at(escBad)
	j.ret(j.zero())
	j.at(cut)
	j.errIn(jsonQuote) // EOF inside string literal reports an unterminated string literal.
	j.ret(j.zero())
	j.at(ctrl)
	j.errIn(jsonControl)
	j.ret(j.zero())
	j.at(plain)
	j.adv(1)
	j.jmp(top)

	// ---- Fast path: no escapes, slice directly ----
	j.at(done)
	q := j.t()
	j.mov(q, j.pos())
	j.br("!=", esc, j.zero(), second)
	j.adv(1) // Consume closing quote.
	j.ret(j.call("@str_sub", j.g(j.s.src), start, j.minus(q, start)))

	// ---- Pass 2: assemble literal spans and decoded escapes ----
	j.at(second)
	acc := j.t()
	j.mov(acc, j.str(""))
	run := j.t()
	j.mov(run, start)
	j.setPos(start)
	t2, e2, step2, notBack, gap := j.fresh(), j.fresh(), j.fresh(), j.fresh(), j.fresh()
	j.at(t2)
	c2 := j.char(0)
	j.br("==", c2, j.num('"'), e2)
	j.br("!=", c2, j.num('\\'), notBack)
	// Flush preceding unescaped span [run, pos).
	j.br("<=", j.pos(), run, gap)
	piece := j.call("@str_sub", j.g(j.s.src), run, j.minus(j.pos(), run))
	j.mov(acc, j.catFree(acc, piece))
	j.free(piece)
	j.at(gap)
	// Pass 1 already validated every escape sequence.
	cp2 := j.call(fnJSONUnesc)
	piece2 := j.call("@char_str", cp2)
	j.mov(acc, j.catFree(acc, piece2))
	j.free(piece2)
	j.mov(run, j.pos())
	j.jmp(t2)
	j.at(notBack)
	j.adv(1)
	j.jmp(t2)
	j.at(e2)
	j.br("<=", j.pos(), run, step2)
	piece3 := j.call("@str_sub", j.g(j.s.src), run, j.minus(j.pos(), run))
	j.mov(acc, j.catFree(acc, piece3))
	j.free(piece3)
	j.at(step2)
	j.adv(1) // Consume closing quote.
	j.ret(acc)
}

// jsonBuildString emits `nef.json.string()` to wrap a decoded string into a `jsonTextKind` node.
func jsonBuildString(l *L) {
	j, ok := openJSON(l, fnJSONString, 0)
	if !ok {
		return
	}
	txt := j.call(fnJSONText)
	failed := j.fresh()
	j.br("==", txt, j.zero(), failed)
	n := j.call(fnJSONNew, j.num(jsonTextKind))
	j.st(n, jsonText, txt)
	j.ret(n)
	j.at(failed)
	j.ret(j.zero())
}

// jsonBuildNumber emits `nef.json.number()` to validate and parse a JSON number literal.
//
// Stage 1 validates RFC 8259 number syntax (optional minus, integer digits without
// leading zeros, optional fraction, optional exponent) and records whether a fraction
// or exponent appeared.
// Stage 2 accumulates integer-only literals into int64 with overflow checking against
// MaxInt64/MinInt64. In-range integers produce `jsonIntKind` (storing both int64 and
// float64 representations); floats and overflowing integers parse via `@str_to_float`
// into `jsonFloatKind`.
func jsonBuildNumber(l *L) {
	j, ok := openJSON(l, fnJSONNumber, 0)
	if !ok {
		return
	}
	const intLim = 922337203685477580 // MaxInt64 / 10
	var (
		numFirst   = j.fresh()
		numNotZero = j.fresh()
		numLoop    = j.fresh()
		numFrac    = j.fresh()
		numFracDot = j.fresh()
		numFracEnd = j.fresh()
		numExp     = j.fresh()
		expGo      = j.fresh()
		expDigits  = j.fresh()
		expSign    = j.fresh()
		expLoop    = j.fresh()
		expEnd     = j.fresh()
		numShape   = j.fresh()
		numInt     = j.fresh()
		accLoop    = j.fresh()
		accMul     = j.fresh()
		accLast    = j.fresh()
		accRun     = j.fresh()
		accOver    = j.fresh()
		accEnd     = j.fresh()
		numFloat   = j.fresh()
		numKeep    = j.fresh()
		numNeg     = j.fresh()
		numBad     = j.fresh()
		numCut     = j.fresh()
	)
	start := j.t()
	j.mov(start, j.pos())
	neg := j.t()
	j.mov(neg, j.zero())
	frac := j.t()
	j.mov(frac, j.zero())
	any := j.t()
	j.mov(any, j.zero())
	// Optional leading minus; keep the first digit byte in `digit` along both paths.
	digit := j.t()
	c := j.char(0)
	j.mov(digit, c)
	j.br("==", c, j.num(-1), numCut)
	j.br("!=", c, j.num('-'), numFirst)
	j.mov(neg, j.num(1))
	j.adv(1)
	c = j.char(0)
	j.mov(digit, c)
	j.br("==", c, j.num(-1), numCut)
	j.at(numFirst)
	// Integer part: a leading '0' cannot be followed immediately by another digit.
	j.br("!=", digit, j.num('0'), numNotZero)
	j.adv(1)
	j.mov(any, j.num(1))
	after := j.char(0)
	j.br("<", after, j.num('0'), numFrac)
	j.br(">", after, j.num('9'), numFrac)
	j.jmp(numBad) // Leading zero followed by digit (e.g. "01").
	j.at(numNotZero)
	j.br("<", digit, j.num('1'), numBad)
	j.br(">", digit, j.num('9'), numBad)
	j.mov(any, j.num(1))
	j.adv(1)
	j.at(numLoop)
	digit = j.char(0)
	j.br("<", digit, j.num('0'), numFrac)
	j.br(">", digit, j.num('9'), numFrac)
	j.adv(1)
	j.jmp(numLoop)

	// Fractional part: '.' must be followed by at least one digit.
	j.at(numFrac)
	c = j.char(0)
	j.br("!=", c, j.num('.'), numExp)
	j.mov(frac, j.num(1))
	j.adv(1)
	j.mov(any, j.zero())
	j.at(numFracDot)
	c = j.char(0)
	j.br("<", c, j.num('0'), numFracEnd)
	j.br(">", c, j.num('9'), numFracEnd)
	j.mov(any, j.num(1))
	j.adv(1)
	j.jmp(numFracDot)
	j.at(numFracEnd)
	j.br("!=", any, j.zero(), numExp)
	j.jmp(numBad)

	// Exponent part: 'e'/'E', optional '+'/'-', and at least one digit.
	j.at(numExp)
	c = j.char(0)
	j.br("==", c, j.num('e'), expGo)
	j.br("!=", c, j.num('E'), numShape)
	j.at(expGo)
	j.mov(frac, j.num(1))
	j.adv(1)
	c = j.char(0)
	j.br("==", c, j.num('+'), expSign)
	j.br("!=", c, j.num('-'), expDigits)
	j.at(expSign)
	j.adv(1)
	j.at(expDigits)
	j.mov(any, j.zero())
	j.at(expLoop)
	c = j.char(0)
	j.br("<", c, j.num('0'), expEnd)
	j.br(">", c, j.num('9'), expEnd)
	j.mov(any, j.num(1))
	j.adv(1)
	j.jmp(expLoop)
	j.at(expEnd)
	j.br("!=", any, j.zero(), numShape)
	j.jmp(numBad) // Missing exponent digits.

	// Stage 2: accumulate integer-only literals into int64.
	j.at(numShape)
	j.br("!=", frac, j.zero(), numFloat)
	acc := j.t()
	j.mov(acc, j.zero())
	over := j.t()
	j.mov(over, j.zero())
	p := j.t()
	j.mov(p, start)
	j.br("==", neg, j.zero(), numInt)
	j.mov(p, j.add(p, j.num(1))) // Skip leading '-'.
	j.at(numInt)
	lim := j.t()
	j.at(accLoop)
	j.br(">=", p, j.pos(), accEnd)
	digit = j.byteAt(j.add(j.g(j.s.buf), p))
	j.mov(digit, j.minus(digit, j.num('0')))
	j.br("!=", over, j.zero(), accRun)
	j.br(">", acc, j.num(intLim), accOver)
	j.br("!=", acc, j.num(intLim), accMul)
	j.br("!=", p, j.minus(j.pos(), j.num(1)), accMul)
	j.mov(lim, j.num(7))
	j.br("==", neg, j.zero(), accLast)
	j.mov(lim, j.num(8)) // Negative bound allows magnitude 2^63 (...808).
	j.at(accLast)
	j.br(">", digit, lim, accOver)
	j.at(accMul)
	j.mov(acc, j.add(j.bin("*", acc, j.num(10)), digit))
	j.at(accRun)
	j.mov(p, j.add(p, j.num(1)))
	j.jmp(accLoop)
	j.at(accOver)
	j.mov(over, j.num(1))
	j.mov(p, j.add(p, j.num(1)))
	j.jmp(accLoop)
	j.at(accEnd)
	j.br("==", over, j.zero(), numKeep)

	// Float literal or overflowing integer literal: parse via @str_to_float.
	j.at(numFloat)
	txt := j.call("@str_sub", j.g(j.s.src), start, j.minus(j.pos(), start))
	bits := j.call("@str_to_float", txt)
	j.void("@free_guarded", txt)
	n := j.call(fnJSONNew, j.num(jsonFloatKind))
	j.st(n, jsonFloat, bits)
	j.ret(n)

	// In-range integer literal: populate both jsonInt and jsonFloat.
	j.at(numKeep)
	j.br("==", neg, j.zero(), numNeg)
	j.emit(&ir.Neg{D: acc, S: acc, T: ir.TInt})
	j.at(numNeg)
	node := j.call(fnJSONNew, j.num(jsonIntKind))
	j.st(node, jsonInt, acc)
	dbl := j.t()
	j.emit(&ir.Cvt{D: dbl, S: acc, To: ir.TFlt})
	j.st(node, jsonFloat, dbl)
	j.ret(node)

	j.at(numBad)
	j.errIn(jsonNumber)
	j.ret(j.zero())
	j.at(numCut)
	j.errIn(jsonCut)
	j.ret(j.zero())
}

// jsonBuildValue emits `nef.json.value()`, skipping leading whitespace and dispatching
// on the next byte. Call stack depth is enforced by the standard function prologue.
func jsonBuildValue(l *L) {
	j, ok := openJSON(l, fnJSONValue, 0)
	if !ok {
		return
	}
	var (
		cut    = j.fresh()
		notObj = j.fresh()
		notArr = j.fresh()
		notStr = j.fresh()
		notNum = j.fresh()
		notDig = j.fresh()
	)
	j.wsIn()
	c := j.char(0)
	j.br("==", c, j.num(-1), cut)
	j.br("!=", c, j.num('{'), notObj)
	j.ret(j.call(fnJSONObject))
	j.at(notObj)
	j.br("!=", c, j.num('['), notArr)
	j.ret(j.call(fnJSONArray))
	j.at(notArr)
	j.br("!=", c, j.num('"'), notStr)
	j.ret(j.call(fnJSONString))
	j.at(notStr)
	j.br("!=", c, j.num('-'), notNum)
	j.ret(j.call(fnJSONNumber))
	j.at(notNum)
	for _, one := range []struct {
		c    int64
		word string
		kind int64
		why  int64
	}{
		{'t', "true", jsonTrue, jsonTrueLit},
		{'f', "false", jsonFalse, jsonFalseLit},
		{'n', "null", jsonNull, jsonNullLit},
	} {
		no := j.fresh()
		j.br("!=", c, j.num(one.c), no)
		j.ret(j.call(fnJSONLit, j.str(one.word), j.num(one.kind), j.num(one.why)))
		j.at(no)
	}
	// Digits '0'..'9' also start a number literal.
	j.br("<", c, j.num('0'), notDig)
	j.br(">", c, j.num('9'), notDig)
	j.ret(j.call(fnJSONNumber))
	j.at(notDig)
	j.errIn(jsonValue)
	j.ret(j.zero())
	j.at(cut)
	j.errIn(jsonCut)
	j.ret(j.zero())
}

// jsonBuildObject emits `nef.json.object()` to parse `{ ... }`.
//
// The object node and its key/value lists are allocated on entry so `nef.json.free`
// reclaims all accepted members on mid-object syntax errors; an uninserted key string
// is freed explicitly on the `objFree` error path.
func jsonBuildObject(l *L) {
	j, ok := openJSON(l, fnJSONObject, 0)
	if !ok {
		return
	}
	var (
		objTop   = j.fresh()
		objNoKey = j.fresh()
		objColon = j.fresh()
		objChild = j.fresh()
		objNext  = j.fresh()
		objComma = j.fresh()
		objClose = j.fresh()
		objCut   = j.fresh()
		objFree  = j.fresh()
		objClean = j.fresh()
	)
	node := j.call(fnJSONNew, j.num(jsonObjectKind))
	keys := j.call("@list_new", j.zero(), j.num(tagStr))
	j.st(node, jsonKeys, keys)
	vals := j.call("@list_new", j.zero(), j.zero())
	j.st(node, jsonVals, vals)
	j.adv(1) // Consume opening '{'.
	j.wsIn()
	j.br("!=", j.char(0), j.num('}'), objTop)
	j.adv(1)
	j.ret(node) // Empty object.

	j.at(objTop)
	j.wsIn()
	j.br("==", j.char(0), j.num(-1), objCut)
	j.br("!=", j.char(0), j.num('"'), objNoKey)
	key := j.call(fnJSONText)
	j.br("==", key, j.zero(), objClean)
	j.wsIn()
	j.br("==", j.char(0), j.num(':'), objColon)
	j.errIn(jsonColon)
	j.jmp(objFree)
	j.at(objColon)
	j.adv(1)
	child := j.call(fnJSONValue)
	j.br("!=", child, j.zero(), objChild)
	j.jmp(objFree) // Value parse failed: free `key` before freeing `node`.
	j.at(objChild)
	j.void(fnJSONPair, node, key, child)
	j.wsIn()
	j.at(objNext)
	c := j.char(0)
	j.br("==", c, j.num(-1), objCut)
	j.br("!=", c, j.num(','), objComma)
	j.adv(1)
	j.jmp(objTop)
	j.at(objComma)
	j.br("==", c, j.num('}'), objClose)
	j.errIn(jsonObjEnd)
	j.jmp(objClean)
	j.at(objClose)
	j.adv(1)
	j.ret(node)

	j.at(objNoKey)
	j.errIn(jsonKey)
	j.jmp(objClean)
	j.at(objCut)
	j.errIn(jsonCut)
	j.jmp(objClean)
	j.at(objFree)
	j.void("@free_guarded", key)
	j.at(objClean)
	j.void(fnJSONFree, node)
	j.ret(j.zero())
}

// jsonBuildArray emits `nef.json.array()` to parse `[ ... ]`.
func jsonBuildArray(l *L) {
	j, ok := openJSON(l, fnJSONArray, 0)
	if !ok {
		return
	}
	var (
		arrTop   = j.fresh()
		arrGot   = j.fresh()
		arrComma = j.fresh()
		arrClose = j.fresh()
		arrCut   = j.fresh()
		arrClean = j.fresh()
	)
	node := j.call(fnJSONNew, j.num(jsonArrayKind))
	vals := j.call("@list_new", j.zero(), j.num(tagList))
	j.st(node, jsonVals, vals)
	j.adv(1) // Consume opening '['.
	j.wsIn()
	j.br("!=", j.char(0), j.num(']'), arrTop)
	j.adv(1)
	j.ret(node) // Empty array.
	j.at(arrTop)
	child := j.call(fnJSONValue)
	j.br("!=", child, j.zero(), arrGot)
	j.jmp(arrClean)
	j.at(arrGot)
	j.void("@list_add", vals, child)
	j.wsIn()
	c := j.char(0)
	j.br("==", c, j.num(-1), arrCut)
	j.br("!=", c, j.num(','), arrComma)
	j.adv(1)
	j.jmp(arrTop)
	j.at(arrComma)
	j.br("==", c, j.num(']'), arrClose)
	j.errIn(jsonArrEnd)
	j.jmp(arrClean)
	j.at(arrClose)
	j.adv(1)
	j.ret(node)
	j.at(arrCut)
	j.errIn(jsonCut)
	j.jmp(arrClean)
	j.at(arrClean)
	j.void(fnJSONFree, node)
	j.ret(j.zero())
}

// jsonBuildPair emits `nef.json.pair(obj, key, child)` to insert or overwrite a key-value
// pair on a JSON object, preserving original insertion order when overwriting an existing
// key and freeing both the replaced subtree and the duplicate key string.
func jsonBuildPair(l *L) {
	j, ok := openJSON(l, fnJSONPair, 3)
	if !ok {
		return
	}
	node, key, child := param(0), param(1), param(2)
	keys := j.ld(node, jsonKeys)
	vals := j.ld(node, jsonVals)
	i := j.call("@list_index_of", keys, key, j.num(1))
	fresh := j.fresh()
	j.br("==", i, j.num(-1), fresh)
	// Duplicate key: overwrite value at index i, free old subtree, and free the redundant key string.
	cell := j.idx(j.ld(vals, runtime.CellData), i, 8)
	old := j.ld(cell, 0)
	j.st(cell, 0, child)
	j.void(fnJSONFree, old)
	j.void("@free_guarded", key)
	j.ret(j.zero())
	j.at(fresh)
	j.void("@list_add", keys, key)
	j.void("@list_add", vals, child)
	j.ret(j.zero())
}

// jsonBuildParse emits `nef.json.parse(src)` to parse a complete JSON document,
// rejecting trailing non-whitespace characters and freeing the parsed tree on error.
func jsonBuildParse(l *L) {
	j, ok := openJSON(l, fnJSONParse, 1)
	if !ok {
		return
	}
	src := param(0)
	j.setG(j.s.src, src)
	j.setG(j.s.buf, j.add(src, j.num(jsonTextBody)))
	j.setG(j.s.len, j.ld(src, runtime.StrBytes))
	j.setG(j.s.pos, j.zero())
	j.setG(j.s.err, j.zero())
	j.setG(j.s.errAt, j.zero())
	var (
		bad  = j.fresh()
		tail = j.fresh()
	)
	root := j.call(fnJSONValue)
	j.br("==", root, j.zero(), bad)
	j.wsIn()
	j.br("==", j.pos(), j.textLen(), tail)
	// Trailing non-whitespace characters: free the parsed root and report jsonJunk.
	j.void(fnJSONFree, root)
	j.errIn(jsonJunk)
	j.at(bad)
	j.ret(j.zero())
	j.at(tail)
	j.ret(root)
}
