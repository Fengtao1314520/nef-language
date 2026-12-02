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

// Memory layout and alignment calculations for scalar values, structs, and heap objects.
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

// Sizeof returns the slot width in bytes of a value or handle of type t.
// Reference handles (containers, strings, boxed objects, classes, Bytes) and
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
	case Str, Obj, Class, Iface, List, Dict, Set, Struct, Bytes:
		return 8
	}
	return 8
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
