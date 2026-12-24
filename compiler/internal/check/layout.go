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

package check

import "neflang.org/nf/internal/ast"

// Memory layout and alignment calculations for scalar values, structs, tagged enums, and heap objects.
//
// Widths and field offsets are attached to *Facts rather than package-level globals so
// layout state stays scoped to a single type-checking pass.

// FieldInfo describes a flattened struct or class field in declaration order
// (inherited interface fields first, followed by the type's own fields).
type FieldInfo struct {
	Name string
	Typ  Type
	Off  int64
}

// EnumVariantInfo describes one variant of a tagged data enum in declaration order.
// Payload fields are laid out starting at byte offset 8, immediately after the 8-byte tag.
type EnumVariantInfo struct {
	Name   string
	Tag    int64
	Fields []FieldInfo
	Size   int64 // Total heap payload size for this variant (>= 8).
}

// TaggedEnumInfo holds the resolved variant table and allocation size of a tagged data enum.
type TaggedEnumInfo struct {
	Name     string
	Variants []EnumVariantInfo
	MaxSize  int64 // Maximum variant size (>= 8).
}

// CaseBindingFact records the resolved synthetic declaration and field metadata for one
// destructured payload binding in a tagged-enum switch case.
type CaseBindingFact struct {
	Decl     *ast.Decl
	FieldOff int64
	Typ      Type
	Take     bool
}

// CasePatternFact records the resolved variant tag and bindings of a destructuring switch case.
type CasePatternFact struct {
	EnumName    string
	VariantName string
	VariantTag  int64
	Bindings    []CaseBindingFact
}

// Sizeof returns the slot width in bytes of a value or handle of type t.
// Reference handles (containers, strings, boxed objects, classes, tagged enums, Bytes) and
// heap-backed struct handles are 8 bytes wide; struct value semantics are enforced
// by deep-copying the backing block on assignment (`@copy_block`).
func (f *Facts) Sizeof(t Type) int {
	switch t.Kind {
	case Bool, Byte:
		return 1
	case Unicode:
		return 4
	case Int, Float, Enum:
		return 8
	case Str, Obj, Class, Iface, TaggedEnum, List, Dict, Set, Struct, Bytes:
		return 8
	}
	return 8
}

// computeTaggedEnumLayout computes naturally aligned payload field offsets starting at byte 8
// (after the 8-byte discriminant tag) for every variant of a tagged data enum.
func computeTaggedEnumLayout(name string, raw []EnumVariantInfo) TaggedEnumInfo {
	var f Facts
	info := TaggedEnumInfo{Name: name, MaxSize: 8}
	info.Variants = make([]EnumVariantInfo, 0, len(raw))
	for i, v := range raw {
		cur := int64(8)
		fields := make([]FieldInfo, 0, len(v.Fields))
		for _, fi := range v.Fields {
			al := int64(f.Alignof(fi.Typ))
			if al > 1 && cur%al != 0 {
				cur += al - cur%al
			}
			fields = append(fields, FieldInfo{Name: fi.Name, Typ: fi.Typ, Off: cur})
			cur += int64(f.Sizeof(fi.Typ))
		}
		if cur < 8 {
			cur = 8
		}
		if cur > info.MaxSize {
			info.MaxSize = cur
		}
		info.Variants = append(info.Variants, EnumVariantInfo{
			Name:   v.Name,
			Tag:    int64(i),
			Fields: fields,
			Size:   cur,
		})
	}
	return info
}

// BlockSize returns the total byte size of a struct's heap block, including internal
// alignment padding up to the end of the last field (0 for an empty struct).
// Summing individual field widths without alignment padding would under-allocate
// structs mixing narrow (1- or 4-byte) and 8-byte fields.
func (f *Facts) BlockSize(t Type) int64 {
	if t.Kind != Struct {
		return int64(f.Sizeof(t))
	}
	fields := f.Fields[t.Name]
	if len(fields) == 0 {
		return 0
	}
	last := fields[len(fields)-1]
	return last.Off + int64(f.Sizeof(last.Typ))
}

// Alignof returns the natural byte alignment of t (capped at 8 bytes).
func (f *Facts) Alignof(t Type) int {
	n := f.Sizeof(t)
	if n > 8 {
		return 8
	}
	if n == 0 {
		return 1
	}
	return n
}

// FieldOffsets returns the precomputed byte offsets for every field of the named struct or class.
func (f *Facts) FieldOffsets(name string) []int64 {
	fields := f.Fields[name]
	offs := make([]int64, len(fields))
	for i, fi := range fields {
		offs[i] = fi.Off
	}
	return offs
}

// ObjectSize returns the payload byte size of a class instance on the heap,
// excluding the 8-byte object header.
func (f *Facts) ObjectSize(name string) int64 {
	fields := f.Fields[name]
	if len(fields) == 0 {
		return 0
	}
	last := fields[len(fields)-1]
	return last.Off + int64(f.Sizeof(last.Typ))
}

// recordFields computes naturally aligned field offsets for a flattened type and stores them in Facts.
func (f *Facts) recordFields(name string, fields []field) {
	out := make([]FieldInfo, 0, len(fields))
	var cur int64
	for _, fi := range fields {
		al := int64(f.Alignof(fi.Typ))
		if al > 1 && cur%al != 0 {
			cur += al - cur%al
		}
		out = append(out, FieldInfo{Name: fi.Name, Typ: fi.Typ, Off: cur})
		cur += int64(f.Sizeof(fi.Typ))
	}
	f.Fields[name] = out
}
