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

// Compile-time `@json` annotation validation and metadata recorded in `Facts`.
package check

import (
	"strings"

	"neflang.org/nf/internal/ast"
)

// JsonFieldMeta holds validated compile-time `@json` metadata for one field.
type JsonFieldMeta struct {
	WireName string // custom JSON key name; empty means use the declared field name
	Skip     bool   // true when annotated with `@json(skip)`
}

// JsonTypeMeta holds validated compile-time `@json` metadata for a struct, class,
// or tagged data enum.
type JsonTypeMeta struct {
	AllowExtra    bool                     // true when type is annotated with `@json(allow_extra)`
	Fields        map[string]JsonFieldMeta // field name -> metadata (struct / class)
	VariantFields map[string]JsonFieldMeta // "VariantName.fieldName" -> metadata (tagged enum)
}

// OptionShape describes a recognized `Option<T>` tagged enum (unit `None` + 1-field `Some`).
type OptionShape struct {
	NoneTag   int64
	SomeTag   int64
	SomeField FieldInfo
	MaxSize   int64
}

// WireName returns the JSON key name for fieldName on typeName (falling back to fieldName).
func (f *Facts) WireName(typeName, fieldName string) string {
	if f != nil && f.JsonMeta != nil {
		if tm := f.JsonMeta[typeName]; tm != nil {
			if fm, ok := tm.Fields[fieldName]; ok && fm.WireName != "" {
				return fm.WireName
			}
		}
	}
	return fieldName
}

// IsFieldSkipped reports whether fieldName on typeName is annotated with `@json(skip)`.
func (f *Facts) IsFieldSkipped(typeName, fieldName string) bool {
	if f != nil && f.JsonMeta != nil {
		if tm := f.JsonMeta[typeName]; tm != nil {
			return tm.Fields[fieldName].Skip
		}
	}
	return false
}

// AllowExtra reports whether typeName is annotated with `@json(allow_extra)`.
func (f *Facts) AllowExtra(typeName string) bool {
	if f != nil && f.JsonMeta != nil {
		if tm := f.JsonMeta[typeName]; tm != nil {
			return tm.AllowExtra
		}
	}
	return false
}

// VariantWireName returns the JSON key name for a tagged enum variant payload field.
func (f *Facts) VariantWireName(typeName, variantName, fieldName string) string {
	if f != nil && f.JsonMeta != nil {
		if tm := f.JsonMeta[typeName]; tm != nil {
			if fm, ok := tm.VariantFields[variantName+"."+fieldName]; ok && fm.WireName != "" {
				return fm.WireName
			}
		}
	}
	return fieldName
}

// IsVariantFieldSkipped reports whether a tagged enum variant payload field is `@json(skip)`.
func (f *Facts) IsVariantFieldSkipped(typeName, variantName, fieldName string) bool {
	if f != nil && f.JsonMeta != nil {
		if tm := f.JsonMeta[typeName]; tm != nil {
			return tm.VariantFields[variantName+"."+fieldName].Skip
		}
	}
	return false
}

// OptionShapeOf recognizes user-defined `Option<T>` tagged enums with a unit `None`
// variant and a single-field `Some` variant.
func (f *Facts) OptionShapeOf(t Type) (OptionShape, bool) {
	if f == nil || t.Kind != TaggedEnum {
		return OptionShape{}, false
	}
	bare := bareName(t.Name)
	if bare != "Option" && !strings.HasPrefix(bare, "Option<") {
		return OptionShape{}, false
	}
	te, ok := f.TaggedEnums[t.Name]
	if !ok || len(te.Variants) != 2 {
		return OptionShape{}, false
	}
	var hasNone, hasSome bool
	var out OptionShape
	out.MaxSize = te.MaxSize
	for _, v := range te.Variants {
		if v.Name == "None" && len(v.Fields) == 0 {
			hasNone = true
			out.NoneTag = v.Tag
		} else if v.Name == "Some" && len(v.Fields) == 1 {
			hasSome = true
			out.SomeTag = v.Tag
			out.SomeField = v.Fields[0]
		}
	}
	if !hasNone || !hasSome {
		return OptionShape{}, false
	}
	return out, true
}

// IsJsonNullable reports whether t has null/optional semantics in JSON
// (`Option<T>`, `string`, and reference types). Value types without a null state
// (`int`, `byte`, `float`, `boolean`, `unicode`, plain `enum`, `struct`) return false.
func IsJsonNullable(t Type) bool {
	switch t.Kind {
	case Str, Class, List, Dict, Set, Json, Bytes, TaggedEnum, Obj,
		Socket, Listener, Process, Thread, HttpStream, FileReader, FuncVal:
		return true
	}
	return false
}

// validateTypeAttrs validates annotations attached directly to a `struct` or `class`.
// Returns allowExtra when `@json(allow_extra)` is present.
func (c *Checker) validateTypeAttrs(typeName string, attrs []*ast.Attr) bool {
	seenJson := false
	allowExtra := false
	for _, a := range attrs {
		if a.Name != "json" {
			c.fail(a.Pos, "unknown annotation '@%s'", a.Name)
			continue
		}
		if seenJson {
			c.fail(a.Pos, "duplicate '@json' annotation on '%s'", bareName(typeName))
			continue
		}
		seenJson = true
		if len(a.Args) == 0 {
			c.fail(a.Pos, "'@json' on type '%s' requires an option such as 'allow_extra'", bareName(typeName))
			continue
		}
		for _, arg := range a.Args {
			if arg.Key != "" {
				c.fail(arg.Pos, "unknown '@json' option '%s' on type '%s'; only 'allow_extra' is allowed", arg.Key, bareName(typeName))
				continue
			}
			if arg.IsString {
				c.fail(arg.Pos, "'@json' on type '%s' does not accept a string key; only 'allow_extra' is allowed", bareName(typeName))
				continue
			}
			if arg.Value != "allow_extra" {
				c.fail(arg.Pos, "unknown '@json' option '%s' on type '%s'; only 'allow_extra' is allowed", arg.Value, bareName(typeName))
				continue
			}
			if allowExtra {
				c.fail(arg.Pos, "duplicate '@json' option 'allow_extra' on type '%s'", bareName(typeName))
				continue
			}
			allowExtra = true
		}
	}
	return allowExtra
}

// validateEnumTypeAttrs rejects annotations on enum declarations (only unknown-annotation
// or misplaced `@json` errors are emitted).
func (c *Checker) validateEnumTypeAttrs(enumName string, attrs []*ast.Attr) {
	for _, a := range attrs {
		if a.Name != "json" {
			c.fail(a.Pos, "unknown annotation '@%s'", a.Name)
			continue
		}
		c.fail(a.Pos, "'@json' is not allowed on enum declaration '%s'; apply it to struct, class, or field declarations", bareName(enumName))
	}
}

// validateFieldAttrs validates annotations attached to a struct/class/variant field.
// When checkNullable is true, `@json(skip)` is checked against IsJsonNullable(fieldTyp).
func (c *Checker) validateFieldAttrs(fieldName string, fieldTyp Type, checkNullable bool, attrs []*ast.Attr) JsonFieldMeta {
	var meta JsonFieldMeta
	seenJson := false
	for _, a := range attrs {
		if a.Name != "json" {
			c.fail(a.Pos, "unknown annotation '@%s'", a.Name)
			continue
		}
		if seenJson {
			c.fail(a.Pos, "duplicate '@json' annotation on field '%s'", fieldName)
			continue
		}
		seenJson = true
		if len(a.Args) == 0 {
			c.fail(a.Pos, "'@json' on field '%s' requires a wire name string or 'skip'", fieldName)
			continue
		}
		hasName := false
		hasSkip := false
		for _, arg := range a.Args {
			if arg.Key != "" {
				c.fail(arg.Pos, "unknown '@json' option '%s' on field '%s'; expected a wire name string or 'skip'", arg.Key, fieldName)
				continue
			}
			if arg.IsString {
				if hasName {
					c.fail(arg.Pos, "duplicate wire name in '@json' on field '%s'", fieldName)
					continue
				}
				if arg.Value == "" {
					c.fail(arg.Pos, "empty JSON key name in '@json(\"\")' on field '%s'", fieldName)
					continue
				}
				hasName = true
				meta.WireName = arg.Value
				continue
			}
			if arg.Value == "skip" {
				if hasSkip {
					c.fail(arg.Pos, "duplicate 'skip' option in '@json' on field '%s'", fieldName)
					continue
				}
				hasSkip = true
				meta.Skip = true
				continue
			}
			c.fail(arg.Pos, "unknown '@json' option '%s' on field '%s'; expected a wire name string or 'skip'", arg.Value, fieldName)
		}
		if hasName && hasSkip {
			c.fail(a.Pos, "'@json' on field '%s' cannot combine a wire name with 'skip'", fieldName)
		}
		if hasSkip && checkNullable && fieldTyp.Kind != ErrT && !IsJsonNullable(fieldTyp) {
			c.fail(a.Pos, "'@json(skip)' cannot be used on required non-nullable field '%s' of type %s", fieldName, fieldTyp)
		}
	}
	return meta
}

// recordObjectJsonMeta validates and records `@json` metadata for a concrete struct/class
// (including inherited interface fields for wire-name conflict detection).
func (c *Checker) recordObjectJsonMeta(typeName string, o *ast.Object, resolved []field) {
	if o == nil {
		return
	}
	allowExtra := c.validateTypeAttrs(typeName, o.Attrs)
	astFields := map[string]*ast.Field{}
	for _, f := range o.Fields {
		astFields[f.NameText] = f
	}
	meta := &JsonTypeMeta{
		AllowExtra: allowExtra,
		Fields:     map[string]JsonFieldMeta{},
	}
	hasMeta := allowExtra
	wireOwner := map[string]string{}
	for _, f := range resolved {
		var fm JsonFieldMeta
		if af, ok := astFields[f.Name]; ok && len(af.Attrs) > 0 {
			fm = c.validateFieldAttrs(f.Name, f.Typ, true, af.Attrs)
			meta.Fields[f.Name] = fm
			hasMeta = true
		}
		if fm.Skip {
			continue
		}
		wire := f.Name
		if fm.WireName != "" {
			wire = fm.WireName
		}
		if prev, dup := wireOwner[wire]; dup {
			pos := f.Pos
			if af, ok := astFields[f.Name]; ok {
				pos = af.Where()
			}
			c.fail(pos, "duplicate JSON key '%s' on '%s' (conflict between fields '%s' and '%s')", wire, bareName(typeName), prev, f.Name)
		} else {
			wireOwner[wire] = f.Name
		}
	}
	if hasMeta && c.facts != nil {
		c.facts.JsonMeta[typeName] = meta
	}
}

// recordTaggedEnumJsonMeta validates and records `@json` metadata for a concrete tagged enum.
func (c *Checker) recordTaggedEnumJsonMeta(typeName string, e *ast.Enum, te TaggedEnumInfo) {
	if e == nil {
		return
	}
	meta := &JsonTypeMeta{
		VariantFields: map[string]JsonFieldMeta{},
	}
	hasMeta := false
	for vi, m := range e.Members {
		if vi >= len(te.Variants) {
			break
		}
		v := te.Variants[vi]
		wireOwner := map[string]string{}
		for fi, af := range m.Fields {
			if fi >= len(v.Fields) {
				break
			}
			ft := v.Fields[fi].Typ
			var fm JsonFieldMeta
			if len(af.Attrs) > 0 {
				fm = c.validateFieldAttrs(af.NameText, ft, true, af.Attrs)
				meta.VariantFields[m.NameText+"."+af.NameText] = fm
				hasMeta = true
			}
			if fm.Skip {
				continue
			}
			wire := af.NameText
			if fm.WireName != "" {
				wire = fm.WireName
			}
			if wire == "tag" {
				c.fail(af.Pos, "JSON wire name 'tag' is reserved for the enum variant discriminant on '%s.%s'", bareName(typeName), m.NameText)
				continue
			}
			if prev, dup := wireOwner[wire]; dup {
				c.fail(af.Pos, "duplicate JSON key '%s' on '%s.%s' (conflict between fields '%s' and '%s')", wire, bareName(typeName), m.NameText, prev, af.NameText)
			} else {
				wireOwner[wire] = af.NameText
			}
		}
	}
	if hasMeta && c.facts != nil {
		c.facts.JsonMeta[typeName] = meta
	}
}
