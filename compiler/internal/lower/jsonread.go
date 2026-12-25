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

// IR-synthesized `json.to_value<T>` readers.
//
// One helper routine is emitted per canonical target type. Each helper takes the JSON node
// and the path text accumulated by its caller, checks the node kind, and recursively builds
// a fresh value. Every owned slot created while building is registered in the helper frame's
// ownership ledger; a shape error releases that ledger before throwing code 10115 with a
// message such as `json.to_value: expected string at $.items[2].name`. A child value stored
// into a parent field or container cell is disowned after the store, so the parent's
// descriptor is the only owner and no block is released twice.
package lower

import (
	"fmt"

	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/ir"
	"neflang.org/nf/internal/runtime"
)

// codeJsonToValue is the diagnostic for a tree that does not match the requested type.
const codeJsonToValue = runtime.CodeJsonToValue

// tvGen builds one synthesized `nef.json.to_value.N` helper.
type tvGen struct {
	c    *fc
	name string
}

// toValueFn reserves (and, on first use, emits) the helper reading t. The reservation
// happens before the body is generated so a recursive class shape can call its own helper.
func (l *L) toValueFn(t check.Type) (string, error) {
	key := t.Key()
	if name := l.tvFns[key]; name != "" {
		return name, nil
	}
	ensureJSON(l)
	name := fmt.Sprintf("nef.json.to_value.%d", len(l.tvFns))
	l.tvFns[key] = name
	f := l.p.Func(name)
	node := f.Temp() // slot 0: borrowed JSON node
	path := f.Temp() // slot 1: borrowed path text, e.g. "$" or "$.items[2]"
	f.Params = 2
	f.PT = []ir.T{ir.TInt, ir.TInt}
	c := &fc{l: l, f: f, name: name}
	c.open()
	g := &tvGen{c: c, name: name}
	var v ir.Val
	var err error
	if t.Kind == check.Struct || t.Kind == check.Class {
		v, err = g.buildObject(node, path, t)
	} else if t.Kind == check.TaggedEnum {
		v, err = g.buildTaggedEnum(node, path, t)
	} else {
		v, err = g.build(node, path, t)
	}
	if err != nil {
		return "", err
	}
	// The result leaves the helper as a newly owned value; remove it from the scope ledger
	// so the normal exit path does not destroy it. Its exception-pad entry stays harmless:
	// the pad is only reached by a throw inside this frame, before this point.
	g.disown(v, false)
	c.endValueFrame(v, t)
	return name, nil
}

// call emits an integer-argument call used by the generated reader.
func (g *tvGen) call(fn string, args ...ir.Val) ir.Val {
	d := g.c.f.Temp()
	ft := make([]ir.T, len(args))
	for i := range ft {
		ft[i] = ir.TInt
	}
	g.c.f.Emit(&ir.Call{D: d, HasD: true, Fn: fn, Args: args, FT: ft, RT: ir.TInt})
	return d
}

func (g *tvGen) void(fn string, args ...ir.Val) {
	ft := make([]ir.T, len(args))
	for i := range ft {
		ft[i] = ir.TInt
	}
	g.c.f.Emit(&ir.Call{Fn: fn, Args: args, FT: ft})
}

func (g *tvGen) str(s string) ir.Val { return g.c.l.msg(s) }
func (g *tvGen) ld(base ir.Val, off int) ir.Val {
	d := g.c.f.Temp()
	g.c.f.Emit(&ir.Load{D: d, Base: base, Off: off, T: ir.TInt})
	return d
}

func (g *tvGen) cat(a, b ir.Val) ir.Val {
	return g.call("@str_cat", a, b)
}

func (g *tvGen) intStr(v ir.Val) ir.Val {
	return g.call("@int_str", v)
}

// freeStr releases a path string created by cat. Static literals are no-ops in @free_guarded.
func (g *tvGen) freeStr(v ir.Val) { g.void("@free_guarded", v) }

// kindIs branches to `good` when node carries the requested JSON node tag, otherwise it
// throws with the caller's full path.
func (g *tvGen) kindIs(node, path ir.Val, want int64, reason string) ir.Label {
	good := g.c.f.Fresh()
	k := g.ld(node, jsonKind)
	g.c.f.Emit(&ir.Br{Op: "==", A: k, B: ir.K(want), To: good, T: ir.TInt})
	g.throwShape(reason, path)
	g.c.f.Emit(&ir.Lbl{At: good})
	return good
}

// throwShape emits the shape diagnostic and never returns. The path text is copied into
// the message first, then released (static literals are no-ops); a caller whose child
// throws never resumes, so no owner can use the path again. The frame's ownership ledger
// is released by leaveToHandler before @throw walks outward.
func (g *tvGen) throwShape(reason string, path ir.Val) {
	msg := g.cat(g.str("json.to_value: "+reason+" at "), path)
	g.freeStr(path)
	g.c.leaveToHandler()
	g.c.f.Emit(&ir.Call{Fn: "@throw", Args: []ir.Val{ir.K(int64(codeJsonToValue)), msg},
		FT: []ir.T{ir.TInt, ir.TInt}})
}

// own registers a freshly built value in the helper frame's ownership ledger.
func (g *tvGen) own(v ir.Val, t check.Type) error {
	if !reclaimable(t) {
		return nil
	}
	d, err := g.c.l.descOf(t)
	if err != nil {
		return err
	}
	o := own{slot: v, desc: d, direct: t.Kind == check.Str, closer: closerOf(t)}
	g.c.owns = append(g.c.owns, o)
	g.c.held = append(g.c.held, o)
	return nil
}

// disown removes v from the active ledger. When zero is true, its frame slot is cleared
// after the value has been stored in its new owner, so an exception pad cannot release it twice.
func (g *tvGen) disown(v ir.Val, zero bool) {
	for i := len(g.c.owns) - 1; i >= 0; i-- {
		if g.c.owns[i].slot == v {
			g.c.owns = append(g.c.owns[:i], g.c.owns[i+1:]...)
			break
		}
	}
	if zero {
		g.c.f.Emit(&ir.Mov{D: v, S: ir.K(0), T: ir.TInt})
	}
}

// build reads node into a freshly allocated value of type t, using path for diagnostics.
// path is borrowed from the caller; every extended path created here is freed on normal return.
func (g *tvGen) build(node, path ir.Val, t check.Type) (ir.Val, error) {
	switch t.Kind {
	case check.Int:
		g.kindIs(node, path, jsonIntKind, "expected an integer number")
		return g.ld(node, jsonInt), nil
	case check.Enum:
		g.kindIs(node, path, jsonIntKind, "expected an integer number")
		v := g.ld(node, jsonInt)
		if vals := g.c.l.f.EnumMembers[t.Name]; len(vals) > 0 {
			ok := g.c.f.Fresh()
			for _, ev := range vals {
				g.c.f.Emit(&ir.Br{Op: "==", A: v, B: ir.K(ev), To: ok, T: ir.TInt})
			}
			g.throwShape("unknown enum value", path)
			g.c.f.Emit(&ir.Lbl{At: ok})
		}
		return v, nil
	case check.Byte:
		g.kindIs(node, path, jsonIntKind, "expected an integer number")
		v := g.ld(node, jsonInt)
		bad := g.c.f.Fresh()
		ok := g.c.f.Fresh()
		g.c.f.Emit(&ir.Br{Op: "<", A: v, B: ir.K(0), To: bad, T: ir.TInt})
		g.c.f.Emit(&ir.Br{Op: ">", A: v, B: ir.K(255), To: bad, T: ir.TInt})
		g.c.f.Emit(&ir.Jump{To: ok})
		g.c.f.Emit(&ir.Lbl{At: bad})
		g.throwShape("byte value out of range", path)
		g.c.f.Emit(&ir.Lbl{At: ok})
		return v, nil
	case check.Float:
		good := g.c.f.Fresh()
		k := g.ld(node, jsonKind)
		g.c.f.Emit(&ir.Br{Op: "==", A: k, B: ir.K(jsonIntKind), To: good, T: ir.TInt})
		g.c.f.Emit(&ir.Br{Op: "==", A: k, B: ir.K(jsonFloatKind), To: good, T: ir.TInt})
		g.throwShape("expected a JSON number", path)
		g.c.f.Emit(&ir.Lbl{At: good})
		return g.ld(node, jsonFloat), nil
	case check.Bool:
		good := g.c.f.Fresh()
		k := g.ld(node, jsonKind)
		g.c.f.Emit(&ir.Br{Op: "==", A: k, B: ir.K(jsonTrue), To: good, T: ir.TInt})
		g.c.f.Emit(&ir.Br{Op: "==", A: k, B: ir.K(jsonFalse), To: good, T: ir.TInt})
		g.throwShape("expected a JSON boolean", path)
		g.c.f.Emit(&ir.Lbl{At: good})
		v := g.c.f.Temp()
		g.c.f.Emit(&ir.Mov{D: v, S: ir.K(0), T: ir.TInt})
		yes := g.c.f.Fresh()
		done := g.c.f.Fresh()
		g.c.f.Emit(&ir.Br{Op: "==", A: k, B: ir.K(jsonTrue), To: yes, T: ir.TInt})
		g.c.f.Emit(&ir.Jump{To: done})
		g.c.f.Emit(&ir.Lbl{At: yes})
		g.c.f.Emit(&ir.Mov{D: v, S: ir.K(1), T: ir.TInt})
		g.c.f.Emit(&ir.Lbl{At: done})
		return v, nil
	case check.Str:
		g.kindIs(node, path, jsonTextKind, "expected a JSON string")
		v := g.call(fnJSONToText, node)
		bad := g.c.f.Fresh()
		ok := g.c.f.Fresh()
		g.c.f.Emit(&ir.Jz{V: v, To: bad})
		g.c.f.Emit(&ir.Jump{To: ok})
		g.c.f.Emit(&ir.Lbl{At: bad})
		g.throwShape("expected a JSON string", path)
		g.c.f.Emit(&ir.Lbl{At: ok})
		if err := g.own(v, t); err != nil {
			return nil, err
		}
		return v, nil
	case check.List:
		return g.buildList(node, path, t)
	case check.Dict:
		return g.buildDict(node, path, t)
	case check.Struct, check.Class, check.TaggedEnum:
		// Nested named values go through their own helper; this is what makes cyclic
		// shapes terminate at generation time.
		return g.callTarget(node, path, t)
	}
	return nil, fmt.Errorf("internal compiler error: unsupported json.to_value target %s", t)
}

// callTarget reads a nested value through the helper reserved for its concrete type.
// Recursive class shapes use the same route, so generation terminates on cyclic types.
func (g *tvGen) callTarget(node, path ir.Val, t check.Type) (ir.Val, error) {
	fn, err := g.c.l.toValueFn(t)
	if err != nil {
		return nil, err
	}
	v := g.c.f.Temp()
	rt := g.c.rt(t)
	g.c.f.Emit(&ir.Call{D: v, HasD: true, Fn: fn, Args: []ir.Val{node, path},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: rt})
	if err := g.own(v, t); err != nil {
		return nil, err
	}
	return v, nil
}

func (g *tvGen) rt(t check.Type) ir.T { return g.c.rt(t) }

// fieldPath extends path with `.name` for a struct or class field.
func (g *tvGen) fieldPath(path ir.Val, name string) ir.Val {
	return g.cat(path, g.str("."+name))
}

// indexPath extends path with `[index]` for an array element.
func (g *tvGen) indexPath(path ir.Val, i ir.Val) (ir.Val, func()) {
	a := g.cat(path, g.str("["))
	b := g.intStr(i)
	c := g.cat(a, b)
	g.freeStr(a)
	g.freeStr(b)
	d := g.cat(c, g.str("]"))
	g.freeStr(c)
	return d, func() { g.freeStr(d) }
}

// keyPath extends path with `["key"]` for an object member read into a dict.
func (g *tvGen) keyPath(path ir.Val, key ir.Val) (ir.Val, func()) {
	a := g.cat(path, g.str("[\""))
	b := g.cat(a, key)
	g.freeStr(a)
	c := g.cat(b, g.str("\"]"))
	g.freeStr(b)
	return c, func() { g.freeStr(c) }
}

func (g *tvGen) buildList(node, path ir.Val, t check.Type) (ir.Val, error) {
	g.kindIs(node, path, jsonArrayKind, "expected a JSON array")
	vals := g.ld(node, jsonVals)
	n := g.ld(vals, runtime.CellLen)
	data := g.ld(vals, runtime.CellData)
	d := g.call("@list_new", n, ir.K(tagList))
	if err := g.own(d, t); err != nil {
		return nil, err
	}
	elem := t.Args[0]
	i := g.c.f.Temp()
	g.c.f.Emit(&ir.Mov{D: i, S: ir.K(0), T: ir.TInt})
	top, done := g.c.f.Fresh(), g.c.f.Fresh()
	g.c.f.Emit(&ir.Lbl{At: top})
	g.c.f.Emit(&ir.Br{Op: ">=", A: i, B: n, To: done, T: ir.TInt})
	addr := g.c.f.Temp()
	g.c.f.Emit(&ir.Bin{Op: "*", D: addr, A: i, B: ir.K(8), T: ir.TInt})
	g.c.f.Emit(&ir.Bin{Op: "+", D: addr, A: addr, B: data, T: ir.TInt})
	child := g.ld(addr, 0)
	bad := g.c.f.Fresh()
	good := g.c.f.Fresh()
	g.c.f.Emit(&ir.Jz{V: child, To: bad})
	g.c.f.Emit(&ir.Jump{To: good})
	g.c.f.Emit(&ir.Lbl{At: bad})
	ep, _ := g.indexPath(path, i)
	g.throwShape("missing array element", ep)
	g.c.f.Emit(&ir.Lbl{At: good})
	ep, freePath := g.indexPath(path, i)
	v, err := g.build(child, ep, elem)
	if err != nil {
		return nil, err
	}
	cell := g.call("@list_at", d, i)
	g.c.f.Emit(&ir.Store{Base: cell, Off: 0, S: v, T: g.rt(elem), Size: g.c.l.narrow(elem)})
	g.disown(v, true)
	freePath()
	g.c.f.Emit(&ir.Bin{Op: "+", D: i, A: i, B: ir.K(1), T: ir.TInt})
	g.c.f.Emit(&ir.Jump{To: top})
	g.c.f.Emit(&ir.Lbl{At: done})
	return d, nil
}

func (g *tvGen) buildDict(node, path ir.Val, t check.Type) (ir.Val, error) {
	g.kindIs(node, path, jsonObjectKind, "expected a JSON object")
	keys := g.ld(node, jsonKeys)
	vals := g.ld(node, jsonVals)
	n := g.ld(keys, runtime.CellLen)
	keyData := g.ld(keys, runtime.CellData)
	valData := g.ld(vals, runtime.CellData)
	d := g.call("@map_new", n, ir.K(tagDict), ir.K(1))
	if err := g.own(d, t); err != nil {
		return nil, err
	}
	valT := t.Args[1]
	strT := check.Type{Kind: check.Str, Name: "string"}
	i := g.c.f.Temp()
	g.c.f.Emit(&ir.Mov{D: i, S: ir.K(0), T: ir.TInt})
	top, done := g.c.f.Fresh(), g.c.f.Fresh()
	g.c.f.Emit(&ir.Lbl{At: top})
	g.c.f.Emit(&ir.Br{Op: ">=", A: i, B: n, To: done, T: ir.TInt})
	off := g.c.f.Temp()
	g.c.f.Emit(&ir.Bin{Op: "*", D: off, A: i, B: ir.K(8), T: ir.TInt})
	keyAddr := g.c.f.Temp()
	g.c.f.Emit(&ir.Bin{Op: "+", D: keyAddr, A: off, B: keyData, T: ir.TInt})
	rawKey := g.ld(keyAddr, 0)
	valAddr := g.c.f.Temp()
	g.c.f.Emit(&ir.Bin{Op: "+", D: valAddr, A: off, B: valData, T: ir.TInt})
	child := g.ld(valAddr, 0)
	bad := g.c.f.Fresh()
	good := g.c.f.Fresh()
	g.c.f.Emit(&ir.Jz{V: child, To: bad})
	g.c.f.Emit(&ir.Jump{To: good})
	g.c.f.Emit(&ir.Lbl{At: bad})
	kp, _ := g.keyPath(path, rawKey)
	g.throwShape("missing object member", kp)
	g.c.f.Emit(&ir.Lbl{At: good})
	// The dict owns its own copy of the key text, not the one inside the JSON tree.
	key := g.call("@str_sub", rawKey, ir.K(0), g.ld(rawKey, runtime.StrBytes))
	if err := g.own(key, strT); err != nil {
		return nil, err
	}
	kp, freePath := g.keyPath(path, key)
	v, err := g.build(child, kp, valT)
	if err != nil {
		return nil, err
	}
	g.void("@map_put", d, key, v)
	g.disown(v, true)
	g.disown(key, true)
	freePath()
	g.c.f.Emit(&ir.Bin{Op: "+", D: i, A: i, B: ir.K(1), T: ir.TInt})
	g.c.f.Emit(&ir.Jump{To: top})
	g.c.f.Emit(&ir.Lbl{At: done})
	return d, nil
}

// allocOptionNone allocates a fresh `Option<T>.None` tagged enum block.
// No intervening calls occur before the caller stores the handle into its parent object,
// so the parent assumes ownership immediately.
func (g *tvGen) allocOptionNone(t check.Type, opt check.OptionShape) (ir.Val, error) {
	typeTag, hasTag := g.c.l.tagOf(t)
	if !hasTag {
		return nil, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
	}
	v := g.c.f.Temp()
	g.c.f.Emit(&ir.Call{D: v, HasD: true, Fn: "@alloc", Args: []ir.Val{ir.K(opt.MaxSize), ir.K(typeTag)},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	g.c.f.Emit(&ir.Store{Base: v, Off: 0, S: ir.K(opt.NoneTag), T: ir.TInt})
	return v, nil
}

// decodeObjectField reads one declared field (required, optional/nullable, or skipped)
// from JSON object `node` into `d + off`, incrementing `matched` when the wire key is present.
func (g *tvGen) decodeObjectField(node, path, d, matched ir.Val, wire string, ft check.Type, off int64, skipped bool) error {
	if skipped {
		if opt, isOpt := g.c.l.f.OptionShapeOf(ft); isOpt {
			nv, err := g.allocOptionNone(ft, opt)
			if err != nil {
				return err
			}
			g.c.f.Emit(&ir.Store{Base: d, Off: int(off), S: nv, T: g.rt(ft), Size: g.c.l.narrow(ft)})
		} else {
			g.c.f.Emit(&ir.Store{Base: d, Off: int(off), S: ir.K(0), T: g.rt(ft), Size: g.c.l.narrow(ft)})
		}
		return nil
	}
	fp := g.fieldPath(path, wire)
	child := g.call(fnJSONAt, node, g.str(wire))
	if check.IsJsonNullable(ft) {
		opt, isOpt := g.c.l.f.OptionShapeOf(ft)
		missing := g.c.f.Fresh()
		present := g.c.f.Fresh()
		isNull := g.c.f.Fresh()
		decode := g.c.f.Fresh()
		fieldDone := g.c.f.Fresh()
		g.c.f.Emit(&ir.Jz{V: child, To: missing})
		g.c.f.Emit(&ir.Jump{To: present})

		g.c.f.Emit(&ir.Lbl{At: present})
		g.c.f.Emit(&ir.Bin{Op: "+", D: matched, A: matched, B: ir.K(1), T: ir.TInt})
		k := g.ld(child, jsonKind)
		g.c.f.Emit(&ir.Br{Op: "==", A: k, B: ir.K(jsonNull), To: isNull, T: ir.TInt})
		g.c.f.Emit(&ir.Jump{To: decode})

		g.c.f.Emit(&ir.Lbl{At: missing})
		g.c.f.Emit(&ir.Lbl{At: isNull})
		if isOpt {
			nv, err := g.allocOptionNone(ft, opt)
			if err != nil {
				return err
			}
			g.c.f.Emit(&ir.Store{Base: d, Off: int(off), S: nv, T: g.rt(ft), Size: g.c.l.narrow(ft)})
		} else {
			g.c.f.Emit(&ir.Store{Base: d, Off: int(off), S: ir.K(0), T: g.rt(ft), Size: g.c.l.narrow(ft)})
		}
		g.c.f.Emit(&ir.Jump{To: fieldDone})

		g.c.f.Emit(&ir.Lbl{At: decode})
		v, err := g.build(child, fp, ft)
		if err != nil {
			return err
		}
		g.c.f.Emit(&ir.Store{Base: d, Off: int(off), S: v, T: g.rt(ft), Size: g.c.l.narrow(ft)})
		g.disown(v, true)

		g.c.f.Emit(&ir.Lbl{At: fieldDone})
		g.freeStr(fp)
		return nil
	}
	bad := g.c.f.Fresh()
	good := g.c.f.Fresh()
	g.c.f.Emit(&ir.Jz{V: child, To: bad})
	g.c.f.Emit(&ir.Jump{To: good})
	g.c.f.Emit(&ir.Lbl{At: bad})
	g.throwShape("missing field", fp)
	g.c.f.Emit(&ir.Lbl{At: good})
	g.c.f.Emit(&ir.Bin{Op: "+", D: matched, A: matched, B: ir.K(1), T: ir.TInt})
	v, err := g.build(child, fp, ft)
	if err != nil {
		return err
	}
	g.c.f.Emit(&ir.Store{Base: d, Off: int(off), S: v, T: g.rt(ft), Size: g.c.l.narrow(ft)})
	g.disown(v, true)
	g.freeStr(fp)
	return nil
}

func (g *tvGen) buildObject(node, path ir.Val, t check.Type) (ir.Val, error) {
	g.kindIs(node, path, jsonObjectKind, "expected a JSON object")
	fields := g.c.l.f.Fields[t.Name]
	tag, hasTag := g.c.l.tagOf(t)
	if !hasTag {
		return nil, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
	}
	d := g.c.f.Temp()
	size := g.c.l.f.ObjectSize(t.Name)
	if t.Kind == check.Struct {
		size = g.c.l.f.BlockSize(t)
	}
	g.c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@alloc", Args: []ir.Val{ir.K(size), ir.K(tag)},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	if err := g.own(d, t); err != nil {
		return nil, err
	}
	matched := g.c.f.Temp()
	g.c.f.Emit(&ir.Mov{D: matched, S: ir.K(0), T: ir.TInt})
	for _, f := range fields {
		off, found := g.c.l.fieldOff(t.Name, f.Name)
		if !found {
			return nil, fmt.Errorf("%s has no field %s: the field table from the front end does not match", t, f.Name)
		}
		wire := g.c.l.f.WireName(t.Name, f.Name)
		skipped := g.c.l.f.IsFieldSkipped(t.Name, f.Name)
		if err := g.decodeObjectField(node, path, d, matched, wire, f.Typ, off, skipped); err != nil {
			return nil, err
		}
	}
	// Unless `@json(allow_extra)` is declared, any key not matched by a declared field is an error.
	if !g.c.l.f.AllowExtra(t.Name) {
		vals := g.ld(node, jsonVals)
		n := g.ld(vals, runtime.CellLen)
		extra := g.c.f.Fresh()
		okCount := g.c.f.Fresh()
		g.c.f.Emit(&ir.Br{Op: "!=", A: n, B: matched, To: extra, T: ir.TInt})
		g.c.f.Emit(&ir.Jump{To: okCount})
		g.c.f.Emit(&ir.Lbl{At: extra})
		g.throwShape("object has an unexpected number of members", path)
		g.c.f.Emit(&ir.Lbl{At: okCount})
	}
	return d, nil
}

// buildTaggedEnum strictly validates and decodes a flat JSON object
// (`{"tag": "<Variant>", ...fields}`) into a heap-allocated tagged data enum block.
// Rejects non-object root, missing/non-string/unknown `tag`, missing required fields,
// mismatched field types, and any undeclared extra keys.
func (g *tvGen) buildTaggedEnum(node, path ir.Val, t check.Type) (ir.Val, error) {
	g.kindIs(node, path, jsonObjectKind, "expected a JSON object")
	te, ok := g.c.l.f.TaggedEnums[t.Name]
	if !ok {
		return nil, fmt.Errorf("internal compiler error: missing tagged enum layout for %s", t)
	}
	typeTag, hasTag := g.c.l.tagOf(t)
	if !hasTag {
		return nil, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
	}

	tagPath := g.fieldPath(path, "tag")
	tagNode := g.call(fnJSONAt, node, g.str("tag"))
	missingTag := g.c.f.Fresh()
	hasTagLbl := g.c.f.Fresh()
	g.c.f.Emit(&ir.Jz{V: tagNode, To: missingTag})
	g.c.f.Emit(&ir.Jump{To: hasTagLbl})
	g.c.f.Emit(&ir.Lbl{At: missingTag})
	g.throwShape("missing required 'tag' field", tagPath)
	g.c.f.Emit(&ir.Lbl{At: hasTagLbl})

	g.kindIs(tagNode, tagPath, jsonTextKind, "expected string for 'tag'")
	tagStr := g.call(fnJSONToText, tagNode)
	strT := check.Type{Kind: check.Str, Name: "string"}
	if err := g.own(tagStr, strT); err != nil {
		return nil, err
	}

	vals := g.ld(node, jsonVals)
	memberCount := g.ld(vals, runtime.CellLen)

	d := g.c.f.Temp()
	g.c.f.Emit(&ir.Call{D: d, HasD: true, Fn: "@alloc", Args: []ir.Val{ir.K(te.MaxSize), ir.K(typeTag)},
		FT: []ir.T{ir.TInt, ir.TInt}, RT: ir.TInt})
	if err := g.own(d, t); err != nil {
		return nil, err
	}

	varLabels := make([]ir.Label, len(te.Variants))
	for i, v := range te.Variants {
		varLabels[i] = g.c.f.Fresh()
		eq := g.call("@str_eq", tagStr, g.str(v.Name))
		g.c.f.Emit(&ir.Jnz{V: eq, To: varLabels[i]})
	}
	g.throwShape("unknown enum variant tag", tagPath)

	done := g.c.f.Fresh()
	for i, v := range te.Variants {
		g.c.f.Emit(&ir.Lbl{At: varLabels[i]})
		// tagPath is no longer needed once a valid variant matches; free it before any field throw.
		g.freeStr(tagPath)
		// Write discriminant tag before decoding payload fields so any partial failure destroys
		// already-decoded fields under the active variant tag.
		g.c.f.Emit(&ir.Store{Base: d, Off: 0, S: ir.K(v.Tag), T: ir.TInt})
		matched := g.c.f.Temp()
		g.c.f.Emit(&ir.Mov{D: matched, S: ir.K(1), T: ir.TInt}) // 1 for "tag"
		for _, f := range v.Fields {
			wire := g.c.l.f.VariantWireName(t.Name, v.Name, f.Name)
			skipped := g.c.l.f.IsVariantFieldSkipped(t.Name, v.Name, f.Name)
			if err := g.decodeObjectField(node, path, d, matched, wire, f.Typ, f.Off, skipped); err != nil {
				return nil, err
			}
		}
		// Reject undeclared extra keys: every key in the JSON object must have been matched.
		badCount := g.c.f.Fresh()
		okCount := g.c.f.Fresh()
		g.c.f.Emit(&ir.Br{Op: "!=", A: memberCount, B: matched, To: badCount, T: ir.TInt})
		g.c.f.Emit(&ir.Jump{To: okCount})
		g.c.f.Emit(&ir.Lbl{At: badCount})
		g.throwShape("object has an unexpected number of members", path)
		g.c.f.Emit(&ir.Lbl{At: okCount})
		g.c.f.Emit(&ir.Jump{To: done})
	}
	g.c.f.Emit(&ir.Lbl{At: done})
	return d, nil
}

// endValueFrame is endFrame's value-returning counterpart for synthesized readers.
func (c *fc) endValueFrame(v ir.Val, t check.Type) {
	n := c.borrows
	c.dropBorrows(n)
	c.close()
	c.f.Emit(&ir.Ret{D: v, Has: true, T: c.rt(t)})
	if len(c.held) == 0 && n == 0 {
		return
	}
	pad := c.f.Fresh()
	old := c.f.Body
	body := make([]ir.Inst, 0, len(old)+2*len(c.held)+5)
	for _, o := range c.held {
		body = append(body, &ir.Mov{D: o.slot, S: ir.K(0), T: ir.TInt})
	}
	rec := c.f.Reserve(recordSlots)
	body = append(body, &ir.PushAbandon{Pad: pad, Rec: rec + ir.L(recordSlots-1)})
	for _, in := range old {
		if _, stop := in.(*ir.Ret); stop {
			body = append(body, &ir.PopHandler{})
		}
		body = append(body, in)
	}
	c.f.Body = body
	c.f.Emit(&ir.Lbl{At: pad})
	c.dropBorrows(n)
	c.destroyAll(c.held)
	c.f.Emit(&ir.Call{Fn: "@throw_walk", FT: []ir.T{}})
}
