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

// IR-synthesized JSON subsystem (`nef.json.*`).
//
// JSON parsing, serialization, tree manipulation, and destruction are emitted as
// IR functions matching the reference implementation in `internal/rtjson`
// (verified by `internal/lower/json_e2e_test.go`):
//
//   - Shared parser/serializer state resides in static slots (`jstate`), guarded on
//     entry and exit of every `nef.json.*` routine by a reentrant lock
//     (`@json_enter` / `@json_leave`) so recursive descent on one thread increments
//     lock depth while concurrent threads serialize cleanly.
//   - Recursion depth uses the native call stack; stack overflow is caught by the
//     standard function prologue check (error code 10093).
//   - Syntax errors return a null handle, recording the first failure code and byte
//     offset in `jstate.err` / `jstate.errAt` while freeing any partially built subtree.
package lower

import (
	"fmt"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/runtime"
)

// A JSON node is a 48-byte heap allocation of six 8-byte slots following the block header.
// Object keys and values are stored in parallel `list` instances to preserve insertion order;
// arrays populate only `jsonVals`.
const (
	jsonNodeSize = 48
	jsonKind     = 0  // Internal node kind tag (jsonNull..jsonObjectKind).
	jsonInt      = 8  // Signed 64-bit integer value for integer-literal nodes.
	jsonFloat    = 16 // IEEE-754 float64 bit pattern (populated for both int and float nodes).
	jsonText     = 24 // Decoded string handle for string nodes.
	jsonKeys     = 32 // Object keys (`list<string>`).
	jsonVals     = 40 // Array elements or object values (`list`).
)

// Internal JSON node kinds. Both boolean variants report `"boolean"` and both
// numeric variants report `"number"` via `json.kind`.
const (
	jsonNull = iota
	jsonTrue
	jsonFalse
	jsonIntKind   // Integer literal fitting in int64.
	jsonFloatKind // Floating-point literal or integer literal overflowing int64.
	jsonTextKind
	jsonArrayKind
	jsonObjectKind
)

// Parse failure reason codes. Must stay synchronized with `internal/rtjson`.
const (
	jsonCut = iota + 1
	jsonValue
	jsonObjEnd
	jsonKey
	jsonColon
	jsonArrEnd
	jsonQuote
	jsonControl
	jsonEscape
	jsonHex
	jsonSurrogate
	jsonNumber
	jsonNullLit
	jsonTrueLit
	jsonFalseLit
	jsonJunk
)

// jsonReasons maps parse failure reason codes (0..16) to diagnostic messages for
// `json.explain`. Must match `rtjson`'s `reasonText` table entry for entry.
var jsonReasons = []string{
	"",
	"input is truncated: the value is not finished",
	"expected a value here",
	"expected a comma or a closing brace here",
	"expected a quoted key here",
	"expected a colon after the key",
	"expected a comma or a closing bracket here",
	"missing the closing quote of the string",
	"unescaped control character in the string",
	"invalid escape after the backslash",
	"expected four hexadecimal digits after u",
	"lone surrogate half that cannot form a pair",
	"malformed number",
	"null is cut off mid-word",
	"true is cut off mid-word",
	"false is cut off mid-word",
	"trailing garbage after the value",
}

// jsonKinds maps internal node kind numbers to the six strings returned by `json.kind`.
var jsonKinds = []string{"null", "boolean", "boolean", "number", "number", "string", "array", "object"}

// Internal IR function symbols for the JSON subsystem.
const (
	fnJSONNew     = "nef.json.new"       // (kind) -> zeroed 48-byte node with kind set
	fnJSONLit     = "nef.json.lit"       // (word, kind, errCode) -> node or null handle
	fnJSONHex     = "nef.json.hex4"      // (absOffset) -> code point or -1
	fnJSONUnesc   = "nef.json.unesc"     // () -> decoded code point or -1
	fnJSONText    = "nef.json.textof"    // () -> decoded string handle or null
	fnJSONString  = "nef.json.string"    // () -> string node or null
	fnJSONNumber  = "nef.json.number"    // () -> number node or null
	fnJSONValue   = "nef.json.value"     // () -> value node (recursive-descent entry)
	fnJSONObject  = "nef.json.object"    // () -> object node or null
	fnJSONArray   = "nef.json.array"     // () -> array node or null
	fnJSONPair    = "nef.json.pair"      // (obj, key, val) -> insert or overwrite key
	fnJSONParse   = "nef.json.parse"     // (src) -> root node or null handle
	fnJSONFree    = "nef.json.free"      // (node) -> recursively free subtree
	fnJSONRender  = "nef.json.render"    // (node) -> serialized JSON string
	fnJSONQuote   = "nef.json.quote"     // (str) -> quoted and escaped JSON string
	fnJSONKind    = "nef.json.kind"      // (node) -> one of the six kind names
	fnJSONCount   = "nef.json.count"     // (node) -> element or member count
	fnJSONKeys    = "nef.json.keys"      // (node) -> list<string> of object keys in order
	fnJSONHas     = "nef.json.has"       // (node, key) -> 1 or 0
	fnJSONAt      = "nef.json.at"        // (node, key) -> borrowed child node or null
	fnJSONItem    = "nef.json.item"      // (node, index) -> borrowed child node or null
	fnJSONTake    = "nef.json.take"      // (node, key) -> detach and transfer child node
	fnJSONTakeI   = "nef.json.take_item" // (node, index) -> detach and transfer child node
	fnJSONToText  = "nef.json.to_text"   // (node) -> copied string value or null
	fnJSONToInt   = "nef.json.to_int"    // (node, default) -> int64 value or default
	fnJSONToFloat = "nef.json.to_float"  // (node, defaultBits) -> float64 bits or default
	fnJSONToBool  = "nef.json.to_bool"   // (node, default) -> boolean or default
	fnJSONExplain = "nef.json.explain"   // (src) -> diagnostic string or ""
)

// jsonFns lists all JSON IR functions pre-registered before emitting bodies so
// mutually recursive calls resolve their target symbols cleanly.
var jsonFns = []string{
	fnJSONNew, fnJSONLit, fnJSONHex, fnJSONUnesc, fnJSONText, fnJSONString,
	fnJSONNumber, fnJSONValue, fnJSONObject, fnJSONArray, fnJSONPair, fnJSONParse,
	fnJSONFree, fnJSONRender, fnJSONQuote, fnJSONKind, fnJSONCount, fnJSONKeys,
	fnJSONHas, fnJSONAt, fnJSONItem, fnJSONTake, fnJSONTakeI, fnJSONToText, fnJSONToInt, fnJSONToFloat,
	fnJSONToBool, fnJSONExplain,
	fnJSONFreeKeys, fnJSONFreeVals, fnJSONRenderList, fnJSONHexChar,
}

// jstate holds static global slots shared across `nef.json.*` routines under `@json_enter`.
type jstate struct {
	src   ir.G // Input string handle being parsed.
	buf   ir.G // UTF-8 payload start address (`src + 16`).
	len   ir.G // Input byte length.
	pos   ir.G // Current byte cursor.
	err   ir.G // First recorded failure code (0 if none).
	errAt ir.G // Byte offset of the first recorded failure.
	esc   ir.G // Decoded UTF-8 byte length of the last escape sequence.

	// Cycle-detection trail and recursion depth for `nef.json.of` on native values.
	trail ir.G // Lazily allocated ancestor-address array.
	depth ir.G // Current traversal depth.
}

// jsonTextBody is the byte offset of UTF-8 payload data past the string header
// (byte length + rune count + atomic reference-count slot).
const jsonTextBody = int64(runtime.StrHead)

// ensureJSON emits all `nef.json.*` IR functions once per program.
func ensureJSON(l *L) {
	if l.json != nil {
		return
	}
	l.json = &jstate{
		src: l.hidden(), buf: l.hidden(), len: l.hidden(), pos: l.hidden(),
		err: l.hidden(), errAt: l.hidden(), esc: l.hidden(),
		trail: l.hidden(), depth: l.hidden(),
	}
	for _, name := range jsonFns {
		l.p.Func(name) // Pre-declare symbols for mutually recursive calls.
	}
	jsonBuildNew(l)
	jsonBuildLit(l)
	jsonBuildHex(l)
	jsonBuildUnesc(l)
	jsonBuildText(l)
	jsonBuildString(l)
	jsonBuildNumber(l)
	jsonBuildValue(l)
	jsonBuildObject(l)
	jsonBuildArray(l)
	jsonBuildPair(l)
	jsonBuildParse(l)
	jsonBuildFree(l)
	jsonBuildFreeKeys(l)
	jsonBuildFreeVals(l)
	jsonBuildHexChar(l)
	jsonBuildQuote(l)
	jsonBuildRender(l)
	jsonBuildRenderList(l)
	jsonBuildKind(l)
	jsonBuildCount(l)
	jsonBuildKeys(l)
	jsonBuildHas(l)
	jsonBuildAt(l, false)
	jsonBuildItem(l, false)
	jsonBuildAt(l, true)
	jsonBuildItem(l, true)
	jsonBuildToText(l)
	jsonBuildToInt(l)
	jsonBuildToFloat(l)
	jsonBuildToBool(l)
	jsonBuildExplain(l)
	buildJSONWrite(l)
}

// ---- IR builder helpers for nef.json.* ----

// jb wraps pb with shared JSON parser state (`jstate`) for emitting `nef.json.*` functions.
type jb struct {
	*pb
	s *jstate
}

func openJSON(l *L, name string, params int) (*jb, bool) {
	f := l.p.Func(name)
	if len(f.Body) > 0 {
		return nil, false
	}
	f.Params = params
	f.PT = make([]ir.T, params)
	for i := range f.PT {
		f.PT[i] = ir.TInt
	}
	// Reserve parameter slots at the bottom of the frame before allocating Temps.
	f.Slots = f.Params
	j := &jb{pb: &pb{f: f, msg: l.msg, selfFn: name}, s: l.json}
	// Acquire the reentrant JSON state lock on entry.
	j.void("@json_enter")
	return j, true
}

// ret and ret0 release the reentrant JSON state lock on every return path.
func (j *jb) ret(v ir.Val) { j.void("@json_leave"); j.pb.ret(v) }
func (j *jb) ret0()        { j.void("@json_leave"); j.pb.ret0() }

// param returns the frame slot for the i-th incoming parameter.
func param(i int) ir.L { return ir.L(i) }

func (j *jb) mov(d, s ir.Val) { j.emit(&ir.Mov{D: d, S: s, T: ir.TInt}) }
func (j *jb) br(op string, a, b ir.Val, to ir.Label) {
	j.emit(&ir.Br{Op: op, A: a, B: b, To: to, T: ir.TInt})
}
func (j *jb) jnz(v ir.Val, to ir.Label) { j.emit(&ir.Jnz{V: v, To: to}) }
func (j *jb) addOne(d ir.Val) {
	j.emit(&ir.Bin{Op: "+", D: d, A: d, B: j.num(1), T: ir.TInt})
}
func (j *jb) minus(a, b ir.Val) ir.Val { return j.bin("-", a, b) }

// call invokes a runtime helper or another `nef.json.*` routine, passing all arguments
// as 64-bit integer slots (including float64 bit patterns) and returning the result slot.
func (j *jb) call(fn string, args ...ir.Val) ir.Val {
	d := j.t()
	ft := make([]ir.T, len(args))
	for i := range ft {
		ft[i] = ir.TInt
	}
	j.emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: args, FT: ft, RT: ir.TInt})
	return d
}

func (j *jb) void(fn string, args ...ir.Val) {
	ft := make([]ir.T, len(args))
	for i := range ft {
		ft[i] = ir.TInt
	}
	j.emit(&ir.Call{Fn: fn, Args: args, FT: ft})
}

func (j *jb) pos() ir.Val     { return j.g(j.s.pos) }
func (j *jb) setPos(v ir.Val) { j.setG(j.s.pos, v) }
func (j *jb) textLen() ir.Val { return j.g(j.s.len) }

// adv advances the byte cursor by k bytes.
func (j *jb) adv(k int64) { j.setPos(j.add(j.pos(), j.num(k))) }

// byteAt loads a zero-extended byte (0..255) from `addr`.
func (j *jb) byteAt(addr ir.Val) ir.Val {
	d := j.t()
	j.emit(&ir.Load{D: d, Base: addr, Off: 0, T: ir.TInt, Size: 1})
	return d
}

func (j *jb) stByte(addr, v ir.Val) {
	j.emit(&ir.Store{Base: addr, Off: 0, S: v, T: ir.TInt, Size: 1})
}

// char returns the byte at `pos + k`, or -1 if past the end of input.
func (j *jb) char(k int64) ir.Val {
	at := j.add(j.pos(), j.num(k))
	out := j.t()
	j.mov(out, j.num(-1))
	over := j.fresh()
	j.br(">=", at, j.textLen(), over)
	j.mov(out, j.byteAt(j.add(j.g(j.s.buf), at)))
	j.at(over)
	return out
}

// wsIn skips JSON whitespace characters (' ', '\t', '\n', '\r').
func (j *jb) wsIn() {
	top, done := j.fresh(), j.fresh()
	j.at(top)
	p := j.pos()
	j.br(">=", p, j.textLen(), done)
	j.setPos(j.add(p, j.num(1)))
	c := j.byteAt(j.add(j.g(j.s.buf), p))
	for _, w := range []int64{' ', '\t', '\n', '\r'} {
		j.br("==", c, j.num(w), top)
	}
	j.setPos(p) // Non-whitespace byte: restore cursor to p.
	j.at(done)
}

// errIn records the first parse failure reason code at the current cursor position,
// ignoring subsequent cascading errors while unwinding.
func (j *jb) errIn(code int64) { j.errVal(j.num(code)) }

// errVal records a dynamic failure reason code if no earlier error has been recorded.
func (j *jb) errVal(code ir.Val) {
	already := j.fresh()
	j.jnz(j.g(j.s.err), already)
	j.setG(j.s.err, code)
	j.setG(j.s.errAt, j.pos())
	j.at(already)
}

// freshText allocates a heap copy of a static string pool entry via `@str_wrap`
// so callers taking ownership can free the returned string safely.
func (j *jb) freshText(which ir.Val) ir.Val {
	n := j.ld(which, runtime.StrBytes)
	r := j.ld(which, runtime.StrCount)
	return j.call("@str_wrap", j.add(which, j.num(jsonTextBody)), n, r)
}

// ---- Node allocation and keyword literals ----

// jsonBuildNew emits `nef.json.new(kind)`: allocates a zeroed 48-byte node with tag 0
// and initializes `jsonKind`.
func jsonBuildNew(l *L) {
	j, ok := openJSON(l, fnJSONNew, 1)
	if !ok {
		return
	}
	n := j.call("@alloc", j.num(jsonNodeSize), j.zero())
	for off := 0; off < jsonNodeSize; off += 8 {
		j.st(n, off, j.zero())
	}
	j.st(n, jsonKind, param(0))
	j.ret(n)
}

// jsonBuildLit emits `nef.json.lit(word, kind, errCode)` to match `true`, `false`, or `null`
// byte by byte, leaving the cursor at the first mismatching byte on failure.
func jsonBuildLit(l *L) {
	j, ok := openJSON(l, fnJSONLit, 3)
	if !ok {
		return
	}
	word, kind, why := param(0), param(1), param(2)
	n := j.ld(word, runtime.StrBytes)
	k := j.t()
	j.mov(k, j.zero())
	top, bad, done := j.fresh(), j.fresh(), j.fresh()
	j.at(top)
	j.br(">=", k, n, done)
	at := j.add(j.pos(), k)
	j.br(">=", at, j.textLen(), bad)
	got := j.byteAt(j.add(j.g(j.s.buf), at))
	want := j.byteAt(j.add(j.add(word, j.num(jsonTextBody)), k))
	j.br("!=", got, want, bad)
	j.addOne(k)
	j.jmp(top)
	j.at(bad)
	j.setPos(j.add(j.pos(), k)) // Leave cursor on the first mismatching or truncated position.
	j.errVal(why)
	j.ret(j.zero())
	j.at(done)
	j.setPos(j.add(j.pos(), n))
	j.ret(j.call(fnJSONNew, kind))
}

// jsonBuildHex emits `nef.json.hex4(absPos)` to parse four hexadecimal digits into a
// code point, or return -1 with the cursor positioned at the offending byte/EOF.
func jsonBuildHex(l *L) {
	j, ok := openJSON(l, fnJSONHex, 1)
	if !ok {
		return
	}
	base := j.add(j.g(j.s.buf), param(0))
	cp := j.t()
	j.mov(cp, j.zero())
	var next [4]ir.Label
	for k := range next {
		next[k] = j.fresh()
	}
	for k := 0; k < 4; k++ {
		idx := j.add(param(0), j.num(int64(k)))
		eof, got := j.fresh(), j.t()
		j.br(">=", idx, j.textLen(), eof)
		j.mov(got, j.byteAt(j.add(base, j.num(int64(k)))))
		v := j.t()
		bad, digit, low, up, have := j.fresh(), j.fresh(), j.fresh(), j.fresh(), j.fresh()
		// Accept '0'..'9', 'a'..'f', or 'A'..'F'.
		j.br("<=", got, j.num('9'), digit)
		j.br(">", got, j.num('f'), bad)
		j.br(">=", got, j.num('a'), low)
		j.br(">", got, j.num('F'), bad)
		j.br("<", got, j.num('A'), bad)
		j.jmp(up)
		j.at(digit)
		j.br("<", got, j.num('0'), bad)
		j.mov(v, j.minus(got, j.num('0')))
		j.jmp(have)
		j.at(low)
		j.mov(v, j.add(j.minus(got, j.num('a')), j.num(10)))
		j.jmp(have)
		j.at(up)
		j.mov(v, j.add(j.minus(got, j.num('A')), j.num(10)))
		j.at(have)
		j.mov(cp, j.add(j.bin("*", cp, j.num(16)), v))
		j.jmp(next[k])
		j.at(bad)
		j.setPos(idx) // Position cursor at the invalid hex digit.
		j.ret(j.num(-1))
		j.at(eof)
		j.setPos(j.textLen())
		j.ret(j.num(-1))
		j.at(next[k])
	}
	j.ret(cp)
}

// ---- Escape decoding and standard-library call lowering ----

// jsonBuildUnesc emits `nef.json.unesc()` to decode an escape sequence starting at `\`.
// On success, advances `pos`, records the UTF-8 byte width in `jstate.esc`, and returns
// the decoded code point (combining UTF-16 surrogate pairs). On failure, records the
// error in `jstate` and returns -1.
func jsonBuildUnesc(l *L) {
	j, ok := openJSON(l, fnJSONUnesc, 0)
	if !ok {
		return
	}
	var (
		pairNo = j.fresh() // High surrogate not followed by a valid low surrogate.
		adv6   = j.fresh() // BMP code point: advance 6 bytes past `\uXXXX`.
	)
	e := j.char(1)
	// Trailing backslash at EOF: report unexpected end of input.
	there := j.fresh()
	j.br("!=", e, j.num(-1), there)
	j.adv(1)
	j.errIn(jsonCut)
	j.ret(j.num(-1))
	j.at(there)
	for _, one := range []struct {
		c, out int64
	}{
		{'"', '"'}, {'\\', '\\'}, {'/', '/'}, {'b', 0x08}, {'f', 0x0C},
		{'n', '\n'}, {'r', '\r'}, {'t', '\t'},
	} {
		no := j.fresh()
		j.br("!=", e, j.num(one.c), no)
		j.setG(j.s.esc, j.num(1))
		j.adv(2)
		j.ret(j.num(one.out))
		j.at(no)
	}
	// Must be `\uXXXX`; any other character is an invalid escape sequence.
	isU := j.fresh()
	j.br("==", e, j.num('u'), isU)
	j.adv(1) // Leave cursor at the invalid escape character.
	j.errIn(jsonEscape)
	j.ret(j.num(-1))
	j.at(isU)
	cp := j.call(fnJSONHex, j.add(j.pos(), j.num(2)))
	isHex := j.fresh()
	j.br("!=", cp, j.num(-1), isHex) // hex4 already positioned cursor at the offending byte.
	cutHalf := j.fresh()
	j.br("<", j.pos(), j.textLen(), cutHalf)
	j.errIn(jsonCut) // Truncated before completing four hex digits.
	j.ret(j.num(-1))
	j.at(cutHalf)
	j.errIn(jsonHex)
	j.ret(j.num(-1))
	j.at(isHex)
	// Check UTF-16 surrogate ranges: high (0xD800..0xDBFF), low (0xDC00..0xDFFF), or BMP scalar.
	notHigh := j.fresh()
	lowAlone := j.fresh()
	j.br("<", cp, j.num(0xD800), notHigh)
	isHigh := j.fresh()
	j.br("<=", cp, j.num(0xDBFF), isHigh)
	j.br("<=", cp, j.num(0xDFFF), lowAlone)
	j.jmp(notHigh)

	// High surrogate must be followed immediately by `\uDC00`..`\uDFFF`.
	j.at(isHigh)
	pair := j.fresh()
	j.br("<=", j.add(j.pos(), j.num(12)), j.textLen(), pair)
	j.jmp(pairNo)
	j.at(pair)
	j.br("!=", j.char(6), j.num('\\'), pairNo)
	j.br("!=", j.char(7), j.num('u'), pairNo)
	low := j.call(fnJSONHex, j.add(j.pos(), j.num(8)))
	lowOk := j.fresh()
	j.br("!=", low, j.num(-1), lowOk)
	lowCut := j.fresh()
	j.br("<", j.pos(), j.textLen(), lowCut)
	j.errIn(jsonCut)
	j.ret(j.num(-1))
	j.at(lowCut)
	j.errIn(jsonHex)
	j.ret(j.num(-1))
	j.at(lowOk)
	pairBad := j.fresh()
	j.br("<", low, j.num(0xDC00), pairBad)
	j.br(">", low, j.num(0xDFFF), pairBad)
	// Combine surrogate pair: 0x10000 + (high - 0xD800)*0x400 + (low - 0xDC00).
	joined := j.add(j.num(0x10000),
		j.add(j.bin("*", j.minus(cp, j.num(0xD800)), j.num(0x400)), j.minus(low, j.num(0xDC00))))
	j.setG(j.s.esc, j.num(4))
	j.adv(12)
	j.ret(joined)

	j.at(pairBad) // Second `\uXXXX` is not a low surrogate: advance past both escapes.
	j.adv(12)
	j.errIn(jsonSurrogate)
	j.ret(j.num(-1))

	j.at(pairNo) // Unpaired high surrogate.
	j.adv(6)
	j.errIn(jsonSurrogate)
	j.ret(j.num(-1))
	j.at(lowAlone) // Leading low surrogate.
	j.adv(6)
	j.errIn(jsonSurrogate)
	j.ret(j.num(-1))

	// BMP scalar value: record UTF-8 byte length (1, 2, or 3 bytes).
	j.at(notHigh)
	j.setG(j.s.esc, j.num(1))
	j.br("<", cp, j.num(0x80), adv6)
	j.setG(j.s.esc, j.num(2))
	j.br("<", cp, j.num(0x800), adv6)
	j.setG(j.s.esc, j.num(3))
	j.at(adv6)
	j.adv(6)
	j.ret(cp)
}

// jsonMemberFn maps `json.*` standard-library identifiers to their synthesized IR functions.
// Subscript reads (`json.at`, `json.item`) and `length` lower via `indexRead` and `stdContainer`.
var jsonMemberFn = map[string]string{
	"json.parse":      fnJSONParse,
	"json.explain":    fnJSONExplain,
	"json.kind":       fnJSONKind,
	"json.keys":       fnJSONKeys,
	"json.contains":   fnJSONHas,
	"json.take":       fnJSONTake,
	"json.take_at":    fnJSONTakeI,
	"json.to_text":    fnJSONToText,
	"json.to_int":     fnJSONToInt,
	"json.to_float":   fnJSONToFloat,
	"json.to_boolean": fnJSONToBool,
	"json.to_json":    fnJSONRender,
	// Construction and mutation members
	"json.empty_object": fnJSONNewObject,
	"json.empty_array":  fnJSONNewArray,
	"json.from_value":   fnJSONOf,
	"json.set":          fnJSONSet,
	"json.add":          fnJSONPush,
	"json.insert_at":    fnJSONInsertAt,
	"json.remove":       fnJSONDelKey,
	"json.remove_at":    fnJSONDelAt,
	"json.clear":        fnJSONClearNode,
}

// jsonValueOf lowers `e` into a `Json` tree node, passing existing `Json` handles
// directly or converting native values via `nef.json.of` using their runtime type descriptor.
func (c *fc) jsonValueOf(e ast.Expr) (ir.Val, error) {
	v, t, err := c.expr(e)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, fmt.Errorf("expected a value, but %s returns void", describe(e))
	}
	return c.jsonNodeOf(v, t)
}

func (c *fc) jsonNodeOf(v ir.Val, t check.Type) (ir.Val, error) {
	if t.Kind == check.Json {
		return v, nil
	}
	d, err := c.l.jsonDescOf(t)
	if err != nil {
		return nil, err
	}
	if t.Kind == check.Float {
		v = c.bitsOf(v, t)
	}
	out := c.f.Temp()
	c.f.Emit(&ir.Call{D: out, HasD: true, Fn: fnJSONOf, Args: []ir.Val{v, ir.D(d)},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	return out, nil
}

// jsonCall lowers a `json.*` call expression into an IR call to its synthesized routine.
//
// Borrowed arguments are released at the end of the call window, while node arguments
// inserted into a tree (`json.set`, `json.add`, `json.insert_at`) transfer ownership
// to the target container node. Float defaults/results travel as raw 64-bit bit patterns.
func (c *fc) jsonCall(x *ast.Call, ref check.CallRef, t check.Type) (ir.Val, check.Type, error) {
	if ref.Std == "json.schema" {
		if ref.Type.Kind == 0 || ref.Type.Kind == check.ErrT {
			return nil, t, fmt.Errorf("internal compiler error: json.schema has no target type in the call facts")
		}
		schema, err := c.l.f.JsonSchema(ref.Type)
		if err != nil {
			return nil, t, err
		}
		return c.l.msg(schema), check.Type{Kind: check.Str, Name: "string"}, nil
	}
	ensureJSON(c.l)
	if ref.Std == "json.from_value" {
		node, err := c.jsonValueOf(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		return node, check.Type{Kind: check.Json, Name: "Json"}, nil
	}
	if ref.Std == "json.to_value" {
		if ref.Type.Kind == 0 || ref.Type.Kind == check.ErrT {
			return nil, t, fmt.Errorf("internal compiler error: json.to_value has no target type in the call facts")
		}
		doc, _, err := c.expr(x.Args[0])
		if err != nil {
			return nil, t, err
		}
		c.guardNotNull(doc)
		fn, err := c.l.toValueFn(ref.Type)
		if err != nil {
			return nil, t, err
		}
		d := c.f.Temp()
		c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: []ir.Val{doc, c.l.msg("$")},
			FT: []ir.T{ir.TInt, ir.TInt}, RT: c.rt(ref.Type)})
		return d, ref.Type, nil
	}
	fn := jsonMemberFn[ref.Std]
	if fn == "" {
		return nil, t, fmt.Errorf("unsupported standard library call %s in backend", ref.Std)
	}
	// Mutation calls transfer the constructed/passed JSON value node into the tree,
	// while releasing any temporary native values created during argument evaluation.
	slot, isVal := check.JsonValueArg[ref.Std]
	var winOuter, winFrom, winStd int
	if isVal {
		winOuter, winFrom = c.openWindow()
		winStd = c.stdWin
		c.stdWin = c.borrow
	}
	var args []ir.Val
	// Prepend the receiver when invoked as a method on a `Json` expression rather than a group function on `json`.
	if m, ok := x.Callee.(*ast.Member); ok {
		if mt, has := c.l.f.Types[m.What]; has && mt.Kind == check.Json {
			recv, _, err := c.expr(m.What)
			if err != nil {
				return nil, t, err
			}
			c.guardNotNull(recv)
			args = append(args, recv)
		}
	}
	var keep ir.Val
	if ref.ArgOrder != nil {
		raw := make([]ir.Val, len(x.Args))
		slotFor := make([]int, len(x.Args))
		for j, srcIdx := range ref.ArgOrder {
			if srcIdx >= 0 && srcIdx < len(slotFor) {
				slotFor[srcIdx] = j
			}
		}
		for i, e := range x.Args {
			if isVal && slotFor[i] == slot {
				node, err := c.jsonValueOf(e)
				if err != nil {
					return nil, t, err
				}
				raw[i] = node
				keep = node
				continue
			}
			v, _, err := c.expr(e)
			if err != nil {
				return nil, t, err
			}
			if v == nil {
				return nil, t, fmt.Errorf("expected a value, but %s returns void", describe(e))
			}
			if et, ok := c.l.f.Types[e]; ok && !et.ByValue() {
				c.guardNotNull(v)
			}
			raw[i] = v
		}
		for _, srcIdx := range ref.ArgOrder {
			if srcIdx >= 0 && srcIdx < len(raw) {
				args = append(args, raw[srcIdx])
			}
		}
	} else {
		for i, e := range x.Args {
			if isVal && i == slot {
				node, err := c.jsonValueOf(e)
				if err != nil {
					return nil, t, err
				}
				args = append(args, node)
				keep = node
				continue
			}
			v, _, err := c.expr(e)
			if err != nil {
				return nil, t, err
			}
			if v == nil {
				return nil, t, fmt.Errorf("expected a value, but %s returns void", describe(e))
			}
			// Guard reference-typed arguments against null; value-typed defaults (e.g. int/float/bool) are exempt.
			if et, ok := c.l.f.Types[e]; ok && !et.ByValue() {
				c.guardNotNull(v)
			}
			args = append(args, v)
		}
	}
	fts := make([]ir.T, len(args))
	for i := range fts {
		fts[i] = ir.TInt
	}
	d := c.f.Temp()
	c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: args, FT: fts, RT: ir.TInt})
	if isVal {
		c.stdWin = winStd
		c.closeWindow(winOuter, winFrom, keep)
	}
	return d, t, nil
}
