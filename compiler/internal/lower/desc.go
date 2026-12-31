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

// Runtime type descriptor table construction.
//
// Dynamic formatting (`console.print`, `number.to_string`), `json.from_value`, and
// heap destruction (`nef.destroy`) inspect runtime type descriptors for containers,
// boxed `object` values, structs, classes, and handles whose dynamic contents cannot
// be expanded purely at compile time.
//
// Cross-references between descriptors are stored as relative byte offsets from the
// descriptor base address (see internal/codegen/data.go for the data-section layout).
// Given a single descriptor pointer, IR routines reach child descriptors, type names,
// field metadata arrays, and the runtime type tag table via base-plus-offset arithmetic.
package lower

import (
	"fmt"
	"sort"

	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/ir"
)

// maxPrintDepth caps structural recursion depth in addition to reference-cycle
// detection, preventing deeply nested acyclic structures from producing unbounded output.
// Both cycle hits and depth-limit hits render as printEllipsis.
const maxPrintDepth = 32

// printEllipsis is emitted when printing reaches a reference cycle or maxPrintDepth.
const printEllipsis = "..."

// descOf returns the runtime type descriptor ID for t, deduplicating identical
// canonical type keys across the program.
//
// The descriptor slot is reserved before lowering child types so mutually recursive
// class definitions resolve back to the reserved descriptor ID and form a valid graph.
func (l *L) descOf(t check.Type) (ir.D, error) {
	// Key by package-qualified canonical key rather than display string so distinct
	// types with the same unqualified name across packages never share a descriptor.
	key := t.Key()
	if d := l.p.DescOf(key); d >= 0 {
		return d, nil
	}
	n := l.p.NewDesc(key)
	// Re-index l.p.Descs[n] on every write rather than caching &l.p.Descs[n],
	// because recursive descOf calls may grow the underlying Descs slice.
	d := func() *ir.Desc { return &l.p.Descs[n] }
	switch t.Kind {
	case check.Int, check.Byte, check.Enum:
		// Enums format as their underlying integer value; bytes also format in decimal
		// but occupy 1 byte in struct/class fields, so KindByte is recorded distinctly.
		d().Kind = ir.KindInt
		if t.Kind == check.Byte {
			d().Kind = ir.KindByte
		}
	case check.Bool:
		d().Kind = ir.KindBool
	case check.Unicode:
		d().Kind = ir.KindChar
	case check.Float:
		d().Kind = ir.KindFloat
	case check.Str:
		d().Kind = ir.KindString
	case check.List, check.Set:
		if len(t.Args) == 0 {
			return 0, fmt.Errorf("internal compiler error: missing element type on %s", t)
		}
		if t.Kind == check.List {
			d().Kind = ir.KindList
		} else {
			d().Kind = ir.KindSet
		}
		e, err := l.descOf(t.Args[0])
		if err != nil {
			return 0, err
		}
		d().Elem = e
	case check.Dict:
		if len(t.Args) < 2 {
			return 0, fmt.Errorf("internal compiler error: missing key or value type on %s", t)
		}
		k, err := l.descOf(t.Args[0])
		if err != nil {
			return 0, err
		}
		v, err := l.descOf(t.Args[1])
		if err != nil {
			return 0, err
		}
		d().Kind, d().Key, d().Elem = ir.KindDict, k, v
	case check.Struct, check.Class:
		tag, ok := l.tagOf(t)
		if !ok {
			return 0, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
		}
		if t.Kind == check.Struct {
			d().Kind = ir.KindStruct
		} else {
			d().Kind = ir.KindClass
		}
		// Store the user-facing type name (without internal package root prefix,
		// preserving generic type arguments such as `Box<int>`).
		d().Tag, d().Name = tag, l.msg(t.String())
		for _, fi := range l.f.Fields[t.Name] {
			fd, err := l.descOf(fi.Typ)
			if err != nil {
				return 0, err
			}
			d().Fields = append(d().Fields, ir.Field{Name: l.msg(fi.Name), Off: fi.Off, Type: fd})
		}
	case check.TaggedEnum:
		tag, ok := l.tagOf(t)
		if !ok {
			return 0, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
		}
		te, ok := l.f.TaggedEnums[t.Name]
		if !ok {
			return 0, fmt.Errorf("internal compiler error: missing tagged enum layout for %s", t)
		}
		d().Kind, d().Tag, d().Name = ir.KindTaggedEnum, tag, l.msg(t.String())
		// Emit one child descriptor per variant holding its name and payload field table,
		// indexed by 0-based discriminant tag in d().Tags.
		for _, v := range te.Variants {
			vkey := key + "#" + v.Name
			vdID := l.p.NewDesc(vkey)
			vd := func() *ir.Desc { return &l.p.Descs[vdID] }
			vd().Kind = ir.KindStruct
			vd().Tag = v.Tag
			vd().Name = l.msg(v.Name)
			for _, fi := range v.Fields {
				fd, err := l.descOf(fi.Typ)
				if err != nil {
					return 0, err
				}
				vd().Fields = append(vd().Fields, ir.Field{Name: l.msg(fi.Name), Off: fi.Off, Type: fd})
			}
			d().Tags = append(d().Tags, ir.TagRef{Tag: v.Tag, Desc: vdID})
		}
	case check.Json:
		// JSON nodes dispatch to nef.json.render and nef.json.free based on runtime
		// node kind tags, requiring only a single descriptor without static child fields.
		d().Kind = ir.KindJson
	case check.Bytes:
		// Byte buffers have a fixed 1-byte element layout handled directly in print and destroy.
		d().Kind = ir.KindBytes
	case check.Socket, check.Listener:
		// OS network handles format as their type name and close via @net_close.
		d().Kind = ir.KindHandle
		name := "Socket"
		if t.Kind == check.Listener {
			name = "Listener"
		}
		d().Name = l.msg(name)
	case check.Process:
		// Child process handles format like network handles but use a distinct descriptor
		// kind so nef.destroy dispatches to @proc_close (terminating unawaited processes).
		d().Kind = ir.KindProc
		d().Name = l.msg("Process")
	case check.HttpStream:
		// Streaming HTTP handles are single-owner table entries, closed like process handles.
		d().Kind = ir.KindHttpStream
		d().Name = l.msg("HttpStream")
	case check.FileReader:
		// Streaming line readers are single-owner table entries, closed like HttpStream handles.
		d().Kind = ir.KindFileReader
		d().Name = l.msg("FileReader")
	case check.Thread:
		// Thread handles format as `Thread<T>` and record the result descriptor in Elem
		// so nef.destroy can join the thread and release an unconsumed return value.
		d().Kind = ir.KindThread
		d().Name = l.msg(t.String())
		if len(t.Args) != 1 {
			return 0, fmt.Errorf("internal compiler error: missing result type on %s", t)
		}
		e, err := l.descOf(t.Args[0])
		if err != nil {
			return 0, err
		}
		d().Elem = e
	case check.Channel:
		// Channel handles print their type name and carry the element descriptor for
		// leftover element destruction when the last reference is released.
		d().Kind = ir.KindChannel
		d().Name = l.msg(t.String())
		if len(t.Args) != 1 {
			return 0, fmt.Errorf("internal compiler error: missing element type on %s", t)
		}
		e, err := l.descOf(t.Args[0])
		if err != nil {
			return 0, err
		}
		d().Elem = e
	case check.Obj:
		// Boxed `object` values inspect the 4-byte runtime type tag in the block header
		// and look up the concrete descriptor in the program-wide tag table.
		d().Kind = ir.KindBox
		tt, err := l.tagTable()
		if err != nil {
			return 0, err
		}
		d().Elem = tt
	default:
		return 0, fmt.Errorf("cannot format or print value of type %s", t)
	}
	return n, nil
}

// jsonDescOf returns a runtime type descriptor for JSON serialization (`json.from_value`,
// `j.set`, `j.add`, `j.insert_at`), honoring `@json("wire_name")` and `@json(skip)` on
// structs, classes, and tagged enum variants without altering `descOf` used by printing
// and heap destruction.
func (l *L) jsonDescOf(t check.Type) (ir.D, error) {
	switch t.Kind {
	case check.List:
		if len(t.Args) == 0 {
			return 0, fmt.Errorf("internal compiler error: missing element type on %s", t)
		}
		jkey := "json:" + t.Key()
		if d := l.p.DescOf(jkey); d >= 0 {
			return d, nil
		}
		n := l.p.NewDesc(jkey)
		e, err := l.jsonDescOf(t.Args[0])
		if err != nil {
			return 0, err
		}
		l.p.Descs[n].Kind = ir.KindList
		l.p.Descs[n].Elem = e
		return n, nil
	case check.Dict:
		if len(t.Args) < 2 {
			return 0, fmt.Errorf("internal compiler error: missing key or value type on %s", t)
		}
		jkey := "json:" + t.Key()
		if d := l.p.DescOf(jkey); d >= 0 {
			return d, nil
		}
		n := l.p.NewDesc(jkey)
		k, err := l.descOf(t.Args[0])
		if err != nil {
			return 0, err
		}
		v, err := l.jsonDescOf(t.Args[1])
		if err != nil {
			return 0, err
		}
		l.p.Descs[n].Kind, l.p.Descs[n].Key, l.p.Descs[n].Elem = ir.KindDict, k, v
		return n, nil
	case check.Struct, check.Class:
		jkey := "json:" + t.Key()
		if d := l.p.DescOf(jkey); d >= 0 {
			return d, nil
		}
		tag, ok := l.tagOf(t)
		if !ok {
			return 0, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
		}
		n := l.p.NewDesc(jkey)
		d := func() *ir.Desc { return &l.p.Descs[n] }
		if t.Kind == check.Struct {
			d().Kind = ir.KindStruct
		} else {
			d().Kind = ir.KindClass
		}
		d().Tag, d().Name = tag, l.msg(t.String())
		for _, fi := range l.f.Fields[t.Name] {
			if l.f.IsFieldSkipped(t.Name, fi.Name) {
				continue
			}
			fd, err := l.jsonDescOf(fi.Typ)
			if err != nil {
				return 0, err
			}
			wire := l.f.WireName(t.Name, fi.Name)
			d().Fields = append(d().Fields, ir.Field{Name: l.msg(wire), Off: fi.Off, Type: fd})
		}
		return n, nil
	case check.TaggedEnum:
		jkey := "json:" + t.Key()
		if d := l.p.DescOf(jkey); d >= 0 {
			return d, nil
		}
		tag, ok := l.tagOf(t)
		if !ok {
			return 0, fmt.Errorf("internal compiler error: missing runtime type tag for %s", t)
		}
		te, ok := l.f.TaggedEnums[t.Name]
		if !ok {
			return 0, fmt.Errorf("internal compiler error: missing tagged enum layout for %s", t)
		}
		n := l.p.NewDesc(jkey)
		d := func() *ir.Desc { return &l.p.Descs[n] }
		d().Kind, d().Tag, d().Name = ir.KindTaggedEnum, tag, l.msg(t.String())
		for _, v := range te.Variants {
			vkey := jkey + "#" + v.Name
			vdID := l.p.NewDesc(vkey)
			vd := func() *ir.Desc { return &l.p.Descs[vdID] }
			vd().Kind = ir.KindStruct
			vd().Tag = v.Tag
			vd().Name = l.msg(v.Name)
			for _, fi := range v.Fields {
				if l.f.IsVariantFieldSkipped(t.Name, v.Name, fi.Name) {
					continue
				}
				fd, err := l.jsonDescOf(fi.Typ)
				if err != nil {
					return 0, err
				}
				wire := l.f.VariantWireName(t.Name, v.Name, fi.Name)
				vd().Fields = append(vd().Fields, ir.Field{Name: l.msg(wire), Off: fi.Off, Type: fd})
			}
			d().Tags = append(d().Tags, ir.TagRef{Tag: v.Tag, Desc: vdID})
		}
		return n, nil
	default:
		return l.descOf(t)
	}
}

// tagTable lazily allocates and returns the program-wide runtime type tag table descriptor.
func (l *L) tagTable() (ir.D, error) {
	if l.tagTab >= 0 {
		return l.tagTab, nil
	}
	l.tagTab = l.p.NewDesc("object tag table")
	l.p.Descs[l.tagTab].Kind = ir.KindTagTable
	return l.tagTab, nil
}

// fillTagTable populates the runtime type tag table after all functions have lowered.
// Every boxable type—the five primitive value types plus all structs, classes, and enums—
// is registered in deterministic sorted name order for reproducible binary output.
func (l *L) fillTagTable() error {
	if l.tagTab < 0 {
		return nil // No boxed `object` descriptor was requested in this program.
	}
	prims := []check.Type{
		{Kind: check.Int}, {Kind: check.Float}, {Kind: check.Bool}, {Kind: check.Byte}, {Kind: check.Unicode},
	}
	names := make([]string, 0, len(l.tags))
	for n := range l.tags {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		t, ok := l.namedType(n)
		if !ok {
			continue // Skip names without a registered object kind (such as `object` itself).
		}
		if err := l.addTag(t); err != nil {
			return err
		}
	}
	for _, t := range prims {
		if err := l.addTag(t); err != nil {
			return err
		}
	}
	return nil
}

func (l *L) addTag(t check.Type) error {
	tag, ok := l.tagOf(t)
	if !ok {
		return nil
	}
	d, err := l.descOf(t)
	if err != nil {
		return err
	}
	l.p.Descs[l.tagTab].Tags = append(l.p.Descs[l.tagTab].Tags, ir.TagRef{Tag: tag, Desc: d})
	return nil
}

// namedType reconstructs a named struct, class, or enum check.Type from l.objKind.
func (l *L) namedType(name string) (check.Type, bool) {
	kind, ok := l.objKind[name]
	if !ok {
		return check.Type{}, false
	}
	return check.Type{Kind: kind, Name: name}, true
}
