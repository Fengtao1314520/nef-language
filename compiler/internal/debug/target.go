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

// target.go is the place that turns raw memory into something a person can read. When the
// program is stopped the host holds: the address the image was placed at, the checkpoint table
// from the emit step, and the intermediate code itself (the runtime type descriptor table ir.Desc and the text
// pool p.Strings are both in there, so decoding never has to re-parse the bytes in the data
// section). The values themselves are always read from live memory: after the program runs,
// static slots, frame slots and heap blocks all change, so the bytes as compiled cannot be
// trusted.
package debug

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"neflang.org/nf/internal/codegen"
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/runtime"
)

const (
	// The block header sits before the handle: a four-byte runtime type tag and a four-byte data length. Counting backwards uses subtraction,
	// because uintptr is unsigned and adding a negative constant would not compile.
	hdrTagBack  = 8
	hdrSizeBack = 4

	textBytes = 0               // text object: number of UTF-8 bytes
	textRunes = 8               // number of code points
	textData  = runtime.StrHead // body starts at this offset

	jsonKind   = 0 // a Json block is 48 bytes: kind, integer, decimal scale, text handle, key table, value table
	jsonInt    = 8
	jsonFloat  = 16
	jsonText   = 24
	jsonKeys   = 32
	jsonValues = 40

	jsonNull, jsonBool, jsonIntKind, jsonFloatKind, jsonStringKind, jsonListKind, jsonObjectKind = 0, 1, 2, 3, 4, 5, 6

	bucketUsed = 1 // three bucket states: 0 empty, 1 used, 2 deleted
	maxItems   = 20
	maxDepth   = 2
	maxFrames  = 64
)

// Reader copies n bytes out of the controlled program's address space. Inside the same process, reading that VirtualAlloc'd memory goes
// Reader copies n bytes out of the controlled program's address space. Inside the same
// process, reading that VirtualAlloc'd block goes through ReadProcessMemory - paired with the
// WriteProcessMemory used for writing - rather than converting a uintptr back into a pointer.
type Reader interface {
	Read(addr uintptr, n int) ([]byte, bool)
}

// Block is one contiguous stretch of memory, used by the unit tests and for the image
// itself: address = Base + index.
type Block struct {
	Base  uintptr
	Bytes []byte
}

func (b Block) Read(addr uintptr, n int) ([]byte, bool) {
	if addr < b.Base {
		return nil, false
	}
	off := int(addr - b.Base)
	if off+n > len(b.Bytes) {
		return nil, false
	}
	return b.Bytes[off : off+n], true
}

// Multi asks several memory sources in order and takes the first that answers: heap and
// static data first (another Reader), then the image itself.
type Multi []Reader

func (m Multi) Read(addr uintptr, n int) ([]byte, bool) {
	for _, r := range m {
		if b, ok := r.Read(addr, n); ok {
			return b, true
		}
	}
	return nil, false
}

// Target is what this debugging session has in hand.
type Target struct {
	rd    Reader
	Base  uintptr // address where the image was placed: subtracting it from a return address gives the code offset
	Sites []codegen.Site
	Prog  *ir.Prog
	// Statics holds the address of each static slot in memory, indexed by slot number (used by codegen's DataLayout.Global).
	// Top-level lets and consts live there, not on any frame; both the "static" scope and hover read from it.
	Statics []uintptr
}

func NewTarget(rd Reader, base uintptr, sites []codegen.Site, p *ir.Prog) *Target {
	return &Target{rd: rd, Base: base, Sites: sites, Prog: p}
}

func (t *Target) u64(addr uintptr) (uint64, bool) {
	b, ok := t.rd.Read(addr, 8)
	if !ok {
		return 0, false
	}
	return uint64(b[0]) | uint64(b[1])<<8 | uint64(b[2])<<16 | uint64(b[3])<<24 |
		uint64(b[4])<<32 | uint64(b[5])<<40 | uint64(b[6])<<48 | uint64(b[7])<<56, true
}

func (t *Target) u32(addr uintptr) (uint32, bool) {
	b, ok := t.rd.Read(addr, 4)
	if !ok {
		return 0, false
	}
	return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 | uint32(b[3])<<24, true
}

// slot returns the position of slot N on this frame, using the same formula as the emit
// side (slotOff in codegen/frame.go).
func slotAddr(rbp uintptr, slot int) uintptr {
	return rbp - uintptr(8*(slot+1))
}

// Frame is one position in the call stack.
type Frame struct {
	Number int
	Name   string // function name, as written in the intermediate code
	File   string
	Line   int
	Col    int
	RBP    uintptr
}

// siteAt finds "the last checkpoint whose offset is not greater than pc": a return address
// points at the instruction after the call, and that position belongs to this checkpoint
// itself, so looking back for the nearest one is correct.
func (t *Target) siteAt(off int) (codegen.Site, bool) {
	var best codegen.Site
	found := false
	for _, s := range t.Sites {
		if s.Offset <= off && (!found || s.Offset > best.Offset) {
			best, found = s, true
		}
	}
	return best, found
}

// SiteAtAddr turns an absolute address in the code into the checkpoint of the statement it
// belongs to: the throw hands back the first byte after that call, and looking back for the
// nearest checkpoint is correct (the same rule Stack uses). An address outside the image - below
// where the code was placed - is reported as unknown. Nothing else is filtered out beyond the
// checkpoint table's stretch: the runtime has already compared the end of user code (codeEnd)
// while walking the frames, so the address reaching here is inside user code, and code still
// follows the last checkpoint (the tail of a function and its closing lines) - filtering on that
// last offset would call those positions unknown.
func (t *Target) SiteAtAddr(addr uintptr) (codegen.Site, bool) {
	if addr < t.Base {
		return codegen.Site{}, false
	}
	return t.siteAt(int(addr - t.Base))
}

// Stack walks up along [rbp+0] (the previous frame's rbp) and [rbp+8] (the return address).
// The position of frame 0 must not be looked up through the return address: that slot says
// "where to continue after the call returns", which belongs to the frame ABOVE. So the topmost
// position uses the checkpoint that stopped, and from the second entry on each frame's position
// is the return address read from the frame INSIDE it - "where this frame resumes after calling
// the one below". That number was taken in frame k-1, not from frame k's own [rbp+8], which
// belongs to frame k+1 (reading it here was wrong: every outer frame showed the line of the one
// further out - measured, stopping on the throwing statement inside pick showed pick 2:5 again
// for the second entry). top is the position of the checkpoint that stopped; pass a zero value
// when there is none and that position is described by its return address alone.
func (t *Target) Stack(rbp uintptr, top codegen.Site) []Frame {
	var out []Frame
	// back is the return address read from [rbp+8] on the previous iteration; useBack says whether one has been seen yet.
	var back uint64
	useBack := false
	for len(out) < maxFrames && rbp != 0 {
		saved, ok1 := t.u64(rbp)
		ret, ok2 := t.u64(rbp + 8)
		if !ok1 || !ok2 {
			break
		}
		f := Frame{Number: len(out), RBP: rbp}
		// Frame 0 has no address read on a previous iteration (useBack is still false), so it keeps its own return address.
		at := ret
		if useBack {
			at = back
		}
		switch {
		case len(out) == 0 && top.Line != 0:
			f.Name, f.File, f.Line, f.Col = top.Func, top.File, top.Line, top.Col
		default:
			if s, ok := t.siteAt(int(at) - int(t.Base)); ok {
				f.Name, f.File, f.Line, f.Col = s.Func, s.File, s.Line, s.Col
			}
		}
		out = append(out, f)
		back, useBack = ret, true
		next := uintptr(saved)
		if next == 0 || next <= rbp { // the chain no longer grows upwards: either the end or unrelated data was read
			break
		}
		rbp = next
	}
	return out
}

// Depth is this frame's number in the call stack; both over and out of stepping decide by
// it.
func (t *Target) Depth(rbp uintptr) int { return len(t.Stack(rbp, codegen.Site{})) }

// Local is one position the editor wants listed when the program is stopped. Addr is where
// that position lives in memory, and the memory view starts reading from it.
type Local struct {
	Name  string
	Type  string
	Value string
	Addr  uintptr
}

// Locals lists every named position on a given frame. What is returned is the whole frame,
// not filtered by scope: a slot that has never been written holds bytes left by the previous
// occupant, and when it cannot be decoded the answer says "unreadable" rather than pretending
// to be null.
func (t *Target) Locals(f Frame) []Local {
	fn := t.lookup(f.Name)
	if fn == nil {
		return nil
	}
	var out []Local
	for _, l := range fn.Locals {
		addr := slotAddr(f.RBP, l.Slot)
		out = append(out, Local{Name: l.Name, Type: l.Type, Value: t.Value(addr, l.Kind, l.Type, 0), Addr: addr})
	}
	return out
}

// Globals lists the top-level names: they live in static slots and belong to no frame, so
// whichever frame the call stack is on, the same batch is shown. Slots with no address given (a
// program compiled without debug, for instance) are left out.
func (t *Target) Globals() []Local {
	var out []Local
	for _, n := range t.prog().Names {
		addr, ok := t.static(n.Slot)
		if !ok {
			continue
		}
		out = append(out, Local{Name: n.Name, Type: n.Type, Value: t.Value(addr, n.Kind, n.Type, 0), Addr: addr})
	}
	return out
}

func (t *Target) static(slot int) (uintptr, bool) {
	if slot < 0 || slot >= len(t.Statics) || t.Statics[slot] == 0 {
		return 0, false
	}
	return t.Statics[slot], true
}

// Evaluate asks for the value of a position by name: the mouse hovers over a variable, the
// editor sends an evaluate request, and the name is looked up in that frame. Only positions
// named on this frame are recognised - expressions cannot be evaluated (that would mean running
// the checker and the lowering at the moment of the stop, and this version has no such thing),
// and container indices and field paths are not parsed either, so hovering on `xs` already
// shows the whole container. If the frame has no such name, the top level is tried: stopped at
// file top level, none of the names under the mouse are on the frame.
func (t *Target) Evaluate(f Frame, name string) (string, bool) {
	if fn := t.lookup(f.Name); fn != nil {
		for _, l := range fn.Locals {
			if l.Name == name {
				return t.Value(slotAddr(f.RBP, l.Slot), l.Kind, l.Type, 0), true
			}
		}
	}
	for _, n := range t.prog().Names {
		if n.Name != name {
			continue
		}
		if addr, ok := t.static(n.Slot); ok {
			return t.Value(addr, n.Kind, n.Type, 0), true
		}
	}
	return "", false
}

// Memory copies n bytes from an address for the editor's memory view, and reports failure when they cannot be read.
// Memory copies n bytes starting at an address for the editor's memory view, and says so
// when it cannot read. One call is capped at 4 KiB: more than that is not readable by a person
// anyway, and an out-of-range read would wander past the controlled region.
func (t *Target) Memory(addr uintptr, n int) ([]byte, bool) {
	if n <= 0 || n > 4096 {
		return nil, false
	}
	return t.rd.Read(addr, n)
}

// lookup finds the position function by name. ir.Prog.Func cannot be used: it creates a
// function when it finds none, and the debugging side only wants to read a table - it must not
// modify the debugged program's intermediate code.
func (t *Target) lookup(name string) *ir.Func {
	for _, fn := range t.prog().Funcs {
		if fn.Name == name {
			return fn
		}
	}
	return nil
}

func (t *Target) prog() *ir.Prog {
	if t.Prog == nil {
		return &ir.Prog{}
	}
	return t.Prog
}

// Value reads one position. kind is one of the six classes recorded by the lowering path,
// text is the type annotation as written.
func (t *Target) Value(addr uintptr, kind, text string, depth int) string {
	raw, ok := t.u64(addr)
	if !ok {
		return "unreadable"
	}
	switch kind {
	case "float":
		return trimFloat(math.Float64frombits(raw))
	case "bool":
		if raw == 0 {
			return "false"
		}
		return "true"
	case "byte":
		return fmt.Sprintf("%d", raw)
	case "rune":
		if r := rune(raw); r > 0 && r < 0x110000 {
			return fmt.Sprintf("'%c'", r)
		}
		return fmt.Sprintf("%d", raw)
	case "int":
		return fmt.Sprintf("%d", int64(raw))
	}
	return t.handle(raw, text, depth)
}

// handle decodes one handle. It first follows the type as written, which is the most
// accurate: a static literal's block header carries runtime type tag 0, and only the written
// annotation says it is a piece of text. When the written type gives no answer, the block
// header is consulted.
func (t *Target) handle(h uint64, text string, depth int) string {
	if h == 0 {
		return "null"
	}
	addr := uintptr(h)
	switch {
	case text == "string":
		return t.text(addr, depth)
	case strings.HasPrefix(text, "list<"):
		return t.list(addr, inner(text), depth)
	case strings.HasPrefix(text, "dict<"):
		k, v := kvInner(text)
		return t.dict(addr, k, v, depth)
	case strings.HasPrefix(text, "hashset<"):
		return t.set(addr, inner(text), depth)
	case text == "Json":
		return t.json(addr, depth)
	case text == "object":
		if d := t.byTag(addr); d != nil {
			return t.byDesc(h, d, depth)
		}
		return fmt.Sprintf("#%#x (runtime type unknown)", h)
	default:
		if d := t.byName(text); d != nil {
			return t.fields(h, d, depth)
		}
		if d := t.byTag(addr); d != nil {
			return t.byDesc(h, d, depth)
		}
	}
	// Reaching here means the position matches neither the written type nor a header type: most likely an unwritten slot.
	if size, ok := t.u32(addr - hdrSizeBack); ok && size > 0 && size < 1<<28 {
		return fmt.Sprintf("#%#x（%s）", h, text)
	}
	return fmt.Sprintf("%d (not a handle; shown as an integer)", int64(h))
}

func (t *Target) byDesc(h uint64, d *ir.Desc, depth int) string {
	switch d.Kind {
	case ir.KindString:
		return t.text(uintptr(h), depth)
	case ir.KindList:
		return t.list(uintptr(h), t.nameOf(d.Elem), depth)
	case ir.KindDict:
		return t.dict(uintptr(h), t.nameOf(d.Key), t.nameOf(d.Elem), depth)
	case ir.KindSet:
		return t.set(uintptr(h), t.nameOf(d.Elem), depth)
	case ir.KindStruct, ir.KindClass:
		return t.fields(h, d, depth)
	}
	return fmt.Sprintf("#%#x", h)
}

func (t *Target) text(addr uintptr, depth int) string {
	n, ok := t.u64(addr + textBytes)
	if !ok || n > 1<<20 {
		return "unreadable (not text)"
	}
	b, ok := t.rd.Read(addr+textData, int(n))
	if !ok {
		return "unreadable (not text)"
	}
	if len(b) > 120 {
		return fmt.Sprintf("%q... (%d bytes total)", b[:120], n)
	}
	return fmt.Sprintf("%q", b)
}

func (t *Target) list(addr uintptr, elem string, depth int) string {
	n, ok := t.u64(addr + runtime.CellLen)
	data, ok2 := t.u64(addr + runtime.CellData)
	if !ok || !ok2 {
		return "unreadable (not a container)"
	}
	parts := []string{}
	for i := uint64(0); i < n && i < maxItems; i++ {
		parts = append(parts, t.item(addrOf(data)+uintptr(8*i), elem, depth))
	}
	if n > maxItems {
		parts = append(parts, fmt.Sprintf("... %d more items", n))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func (t *Target) set(addr uintptr, elem string, depth int) string {
	return t.walkBuckets(addr, elem, "object", depth, func(k, v string) string { return k })
}

func (t *Target) dict(addr uintptr, key, val string, depth int) string {
	return t.walkBuckets(addr, key, val, depth, func(k, v string) string { return k + ": " + v })
}

// walkBuckets walks the bucket table of a dict/hashset: three slots per bucket (state, key,
// value), linear probing. The table's length comes from CellCap, and a removed position (state
// 2) is skipped.
func (t *Target) walkBuckets(addr uintptr, key, val string, depth int, join func(k, v string) string) string {
	n, ok := t.u64(addr + runtime.CellLen)
	room, ok2 := t.u64(addr + runtime.CellCap)
	data, ok3 := t.u64(addr + runtime.CellData)
	if !ok || !ok2 || !ok3 {
		return "unreadable (not a hash table)"
	}
	parts := []string{}
	base := addrOf(data)
	for i := uint64(0); i < room && uint64(len(parts)) < n && i < maxItems*4; i++ {
		b := base + uintptr(i*runtime.BucketPad)
		st, ok := t.u64(b)
		if !ok || st != bucketUsed {
			continue
		}
		k := t.item(b+runtime.BucketKey, key, depth)
		v := t.item(b+runtime.BucketVal, val, depth)
		parts = append(parts, join(k, v))
	}
	if uint64(len(parts)) < n {
		parts = append(parts, fmt.Sprintf("... %d more items", n))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// item reads one element of a container. A narrow element still occupies a full 8 bytes
// inside a container, so this follows the same layout.
func (t *Target) item(addr uintptr, kindText string, depth int) string {
	if depth >= maxDepth {
		return "…"
	}
	kind := "handle"
	switch kindText {
	case "int":
		kind = "int"
	case "float":
		kind = "float"
	case "boolean":
		kind = "bool"
	case "byte":
		kind = "byte"
	case "unicode":
		kind = "rune"
	}
	return t.Value(addr, kind, kindText, depth+1)
}

// Children reads the direct children of a compound value for the debugger's variable pane.
// It shares the address arithmetic with the string-printing helpers (list/dict/fields) but
// returns named positions with addresses, so the editor can expand one item into another. Value
// types, text and handles have no children and return an empty list.
func (t *Target) Children(addr uintptr, text string) []Local {
	h, ok := t.u64(addr)
	if !ok || h == 0 {
		return nil
	}
	body := uintptr(h)
	var out []Local
	switch {
	case strings.HasPrefix(text, "list<"):
		elem := inner(text)
		n, ok := t.u64(body + runtime.CellLen)
		data, ok2 := t.u64(body + runtime.CellData)
		if !ok || !ok2 {
			return nil
		}
		base := addrOf(data)
		for i := uint64(0); i < n && i < maxItems; i++ {
			at := base + uintptr(8*i)
			out = append(out, Local{Name: "[" + strconv.FormatUint(i, 10) + "]", Type: elem,
				Value: t.item(at, elem, 1), Addr: at})
		}
	case strings.HasPrefix(text, "dict<"):
		k, v := kvInner(text)
		out = t.bucketChildren(body, k, v, true)
	case strings.HasPrefix(text, "hashset<"):
		e := inner(text)
		out = t.bucketChildren(body, e, "object", false)
	default:
		d := t.byName(text)
		if d == nil {
			d = t.byTag(body)
		}
		if d == nil {
			return nil
		}
		for _, f := range d.Fields {
			ft := t.nameOf(f.Type)
			at := uintptr(h) + uintptr(f.Off)
			out = append(out, Local{Name: t.str(f.Name), Type: ft,
				Value: t.Value(at, "handle", ft, 1), Addr: at})
		}
	}
	return out
}

// bucketChildren reads a dict/hashset bucket table into a list of children. With wantVal the
// name is "key: value", otherwise just the key; in both cases Address points at the key slot.
func (t *Target) bucketChildren(addr uintptr, key, val string, wantVal bool) []Local {
	n, ok := t.u64(addr + runtime.CellLen)
	room, ok2 := t.u64(addr + runtime.CellCap)
	data, ok3 := t.u64(addr + runtime.CellData)
	if !ok || !ok2 || !ok3 {
		return nil
	}
	base := addrOf(data)
	var out []Local
	for i := uint64(0); i < room && uint64(len(out)) < n && i < maxItems*4; i++ {
		b := base + uintptr(i*runtime.BucketPad)
		st, ok := t.u64(b)
		if !ok || st != bucketUsed {
			continue
		}
		name := t.item(b+runtime.BucketKey, key, 1)
		if wantVal {
			name += ": " + t.item(b+runtime.BucketVal, val, 1)
		}
		out = append(out, Local{Name: name, Type: val, Value: name, Addr: b + runtime.BucketVal})
	}
	return out
}

func (t *Target) fields(h uint64, d *ir.Desc, depth int) string {
	name := t.str(d.Name)
	if depth >= maxDepth {
		return name + " {…}"
	}
	parts := []string{}
	for _, f := range d.Fields {
		ft := t.nameOf(f.Type)
		kind := "handle"
		switch ft {
		case "int":
			kind = "int"
		case "float":
			kind = "float"
		case "boolean":
			kind = "bool"
		case "byte":
			kind = "byte"
		case "unicode":
			kind = "rune"
		}
		// A field's position in the block: the 8 bytes before the handle are the header and the body starts at +0,
		// while Field.Off records the offset within the body (computed in check/layout.go).
		v := t.Value(uintptr(h)+uintptr(f.Off), kind, ft, depth+1)
		parts = append(parts, fmt.Sprintf("%s: %s", t.str(f.Name), v))
	}
	return name + " {" + strings.Join(parts, ", ") + "}"
}

func (t *Target) json(addr uintptr, depth int) string {
	k, ok := t.u64(addr + jsonKind)
	if !ok {
		return "unreadable (not a Json value)"
	}
	switch k {
	case jsonNull:
		return "null"
	case jsonBool:
		v, _ := t.u64(addr + jsonInt)
		if v == 0 {
			return "false"
		}
		return "true"
	case jsonIntKind:
		v, _ := t.u64(addr + jsonInt)
		return fmt.Sprintf("%d", int64(v))
	case jsonFloatKind:
		v, _ := t.u64(addr + jsonFloat)
		return trimFloat(math.Float64frombits(v))
	case jsonStringKind:
		h, _ := t.u64(addr + jsonText)
		if h == 0 {
			return `""`
		}
		return t.text(uintptr(h), depth)
	case jsonListKind, jsonObjectKind:
		h, _ := t.u64(addr + jsonKeys)
		if k == jsonListKind {
			return t.list(uintptr(h), "Json", depth)
		}
		v, _ := t.u64(addr + jsonValues)
		return t.dict2(uintptr(h), uintptr(v), depth)
	}
	return fmt.Sprintf("Json (unknown kind %d)", k)
}

// dict2 is the layout used by the Json tree, where the key table and the value table are
// two separate containers, position against position.
func (t *Target) dict2(keys, vals uintptr, depth int) string {
	n, ok := t.u64(keys + runtime.CellLen)
	if !ok {
		return "unreadable (not an object)"
	}
	parts := []string{}
	for i := uint64(0); i < n && i < maxItems; i++ {
		kp, _ := t.u64(keys + uintptr(runtime.CellData) + uintptr(8*i))
		vp, _ := t.u64(vals + uintptr(runtime.CellData) + uintptr(8*i))
		parts = append(parts, t.text(uintptr(kp), depth)+" = "+t.json(uintptr(vp), depth+1))
	}
	if n > maxItems {
		parts = append(parts, fmt.Sprintf("... %d more pairs", n))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// byTag finds a shape from the single runtime type tag in the block header; a static literal's
// header holds 0, so nothing is found there.
func (t *Target) byTag(addr uintptr) *ir.Desc {
	tag, ok := t.u32(addr - hdrTagBack)
	if !ok || tag == 0 {
		return nil
	}
	for i := range t.prog().Descs {
		if t.prog().Descs[i].Tag == int64(tag) && t.prog().Descs[i].Kind != ir.KindBox {
			return &t.prog().Descs[i]
		}
	}
	return nil
}

// byName finds a shape by the type name as written. A name carrying a package root
// ("greet.Pair") is exactly the name stored in the runtime type descriptor table, and so is one carrying type
// arguments ("Cell<int>"): generics generate one copy per instance, so that string is what the
// table holds - and the written name is the only way to read a static literal, whose header
// carries runtime type tag 0 (`Cell<int> { v: 1 }`). Containers do not come here: the switch above
// already routes the list<, dict< and hashset< spellings, and those rows are not struct or class.
func (t *Target) byName(name string) *ir.Desc {
	if name == "" || name == "?" {
		return nil
	}
	for i := range t.prog().Descs {
		d := &t.prog().Descs[i]
		if (d.Kind == ir.KindStruct || d.Kind == ir.KindClass) && t.str(d.Name) == name {
			return d
		}
	}
	return nil
}

func (t *Target) nameOf(d ir.D) string {
	for i := range t.prog().Descs {
		if ir.D(i) == d {
			if n := t.str(t.prog().Descs[i].Name); n != "" {
				switch t.prog().Descs[i].Kind {
				case ir.KindList:
					return "list<" + t.nameOf(t.prog().Descs[i].Elem) + ">"
				case ir.KindSet:
					return "hashset<" + t.nameOf(t.prog().Descs[i].Elem) + ">"
				case ir.KindDict:
					return "dict<" + t.nameOf(t.prog().Descs[i].Key) + ", " + t.nameOf(t.prog().Descs[i].Elem) + ">"
				}
				return n
			}
			switch t.prog().Descs[i].Kind {
			case ir.KindInt:
				return "int"
			case ir.KindFloat:
				return "float"
			case ir.KindBool:
				return "boolean"
			case ir.KindByte:
				return "byte"
			case ir.KindChar:
				return "unicode"
			case ir.KindString:
				return "string"
			}
			return "?"
		}
	}
	return "?"
}

func (t *Target) str(s ir.S) string {
	list := t.prog().Strings
	if int(s) < len(list) {
		return list[s]
	}
	return ""
}

func addrOf(v uint64) uintptr { return uintptr(v) }

// inner and kvInner take the segments inside angle brackets out of a written annotation: list<int> → int,
// inner and kvInner take the segments inside the angle brackets out of the written
// annotation: list<int> gives int, dict<string, int> gives two. Nesting is cut at the last
// comma - enough, and it avoids writing a second parser.
func inner(text string) string {
	i := strings.IndexByte(text, '<')
	j := strings.LastIndexByte(text, '>')
	if i < 0 || j <= i {
		return "?"
	}
	return strings.TrimSpace(text[i+1 : j])
}

func kvInner(text string) (string, string) {
	body := inner(text)
	if i := strings.LastIndexByte(body, ','); i >= 0 {
		return strings.TrimSpace(body[:i]), strings.TrimSpace(body[i+1:])
	}
	return body, "?"
}

// trimFloat is the display text of a float value: it takes Go's shortest roundtrip.
// text.to_float uses a different algorithm, and the two differ by one ulp at the extremes -
// the debug panel shows "roughly what value this slot holds", which is not judged at that
// precision.
func trimFloat(v float64) string {
	if v == math.Trunc(v) && math.Abs(v) < 1e15 {
		return fmt.Sprintf("%.1f", v)
	}
	return strconv.FormatFloat(v, 'g', -1, 64)
}
