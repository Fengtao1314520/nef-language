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

// Compile-time JSON Schema (Draft 2020-12) generator shared by `json.schema<T>()`
// and `nf schema <entry.nf> [TypeName]`.
package check

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
)

const jsonSchemaDraft = "https://json-schema.org/draft/2020-12/schema"

// orderedObj renders a deterministic JSON object preserving key insertion order.
type orderedKV struct {
	key string
	val any
}

type orderedObj struct {
	items []orderedKV
}

func (o *orderedObj) set(k string, v any) {
	o.items = append(o.items, orderedKV{key: k, val: v})
}

func (o *orderedObj) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, kv := range o.items {
		if i > 0 {
			buf.WriteByte(',')
		}
		kb, err := json.Marshal(kv.key)
		if err != nil {
			return nil, err
		}
		buf.Write(kb)
		buf.WriteByte(':')
		vb, err := json.Marshal(kv.val)
		if err != nil {
			return nil, err
		}
		buf.Write(vb)
	}
	buf.WriteByte('}')
	return buf.Bytes(), nil
}

type schemaBuilder struct {
	f      *Facts
	active map[string]bool
	defs   map[string]*orderedObj
	order  []string
}

// JsonSchema returns a compact deterministic JSON Schema (Draft 2020-12) string for t.
func (f *Facts) JsonSchema(t Type) (string, error) {
	return f.buildJsonSchema(t, false)
}

// JsonSchemaPretty returns an indented deterministic JSON Schema (Draft 2020-12) string for t.
func (f *Facts) JsonSchemaPretty(t Type) (string, error) {
	return f.buildJsonSchema(t, true)
}

func (f *Facts) buildJsonSchema(t Type, pretty bool) (string, error) {
	b := &schemaBuilder{
		f:      f,
		active: map[string]bool{},
		defs:   map[string]*orderedObj{},
	}
	body, err := b.schemaOf(t)
	if err != nil {
		return "", err
	}
	root := &orderedObj{}
	root.set("$schema", jsonSchemaDraft)
	for _, kv := range body.items {
		root.set(kv.key, kv.val)
	}
	if len(b.order) > 0 {
		defsObj := &orderedObj{}
		sort.Strings(b.order)
		for _, name := range b.order {
			defsObj.set(name, b.defs[name])
		}
		root.set("$defs", defsObj)
	}
	var raw []byte
	if pretty {
		raw, err = json.MarshalIndent(root, "", "  ")
	} else {
		raw, err = json.Marshal(root)
	}
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// JsonSchemaBundle returns an indented JSON Schema document containing `$defs` for
// every named type in types (sorted by display name).
func (f *Facts) JsonSchemaBundle(types map[string]Type) (string, error) {
	b := &schemaBuilder{
		f:      f,
		active: map[string]bool{},
		defs:   map[string]*orderedObj{},
	}
	names := make([]string, 0, len(types))
	for name := range types {
		names = append(names, name)
	}
	sort.Strings(names)
	defsObj := &orderedObj{}
	for _, name := range names {
		obj, err := b.schemaOf(types[name])
		if err != nil {
			return "", err
		}
		defsObj.set(name, obj)
	}
	// Include any recursive helper definitions referenced via $ref.
	sort.Strings(b.order)
	for _, name := range b.order {
		if _, exists := types[name]; !exists {
			defsObj.set(name, b.defs[name])
		}
	}
	root := &orderedObj{}
	root.set("$schema", jsonSchemaDraft)
	root.set("$defs", defsObj)
	raw, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func (b *schemaBuilder) schemaOf(t Type) (*orderedObj, error) {
	obj := &orderedObj{}
	switch t.Kind {
	case Int:
		obj.set("type", "integer")
		return obj, nil
	case Byte:
		obj.set("type", "integer")
		obj.set("minimum", 0)
		obj.set("maximum", 255)
		return obj, nil
	case Float:
		obj.set("type", "number")
		return obj, nil
	case Bool:
		obj.set("type", "boolean")
		return obj, nil
	case Str:
		obj.set("type", "string")
		return obj, nil
	case Enum:
		obj.set("type", "integer")
		if vals := b.f.EnumMembers[t.Name]; len(vals) > 0 {
			obj.set("enum", vals)
		}
		return obj, nil
	case List:
		if len(t.Args) == 0 {
			return nil, fmt.Errorf("missing element type on %s", t)
		}
		items, err := b.schemaOf(t.Args[0])
		if err != nil {
			return nil, err
		}
		obj.set("type", "array")
		obj.set("items", items)
		return obj, nil
	case Dict:
		if len(t.Args) < 2 {
			return nil, fmt.Errorf("missing key/value types on %s", t)
		}
		valSchema, err := b.schemaOf(t.Args[1])
		if err != nil {
			return nil, err
		}
		obj.set("type", "object")
		obj.set("additionalProperties", valSchema)
		return obj, nil
	case Struct, Class:
		defName := bareName(t.Name)
		if b.active[t.Name] {
			if _, ok := b.defs[defName]; !ok {
				b.defs[defName] = nil
				b.order = append(b.order, defName)
			}
			obj.set("$ref", "#/$defs/"+defName)
			return obj, nil
		}
		b.active[t.Name] = true
		built, err := b.objectSchema(t)
		delete(b.active, t.Name)
		if err != nil {
			return nil, err
		}
		if _, referenced := b.defs[defName]; referenced {
			b.defs[defName] = built
		}
		return built, nil
	case TaggedEnum:
		defName := bareName(t.Name)
		if b.active[t.Name] {
			if _, ok := b.defs[defName]; !ok {
				b.defs[defName] = nil
				b.order = append(b.order, defName)
			}
			obj.set("$ref", "#/$defs/"+defName)
			return obj, nil
		}
		b.active[t.Name] = true
		built, err := b.taggedEnumSchema(t)
		delete(b.active, t.Name)
		if err != nil {
			return nil, err
		}
		if _, referenced := b.defs[defName]; referenced {
			b.defs[defName] = built
		}
		return built, nil
	}
	return nil, fmt.Errorf("type %s cannot be represented as JSON Schema", t)
}

func (b *schemaBuilder) fieldSchema(t Type) (*orderedObj, error) {
	inner, err := b.schemaOf(t)
	if err != nil {
		return nil, err
	}
	if !IsJsonNullable(t) {
		return inner, nil
	}
	// Nullable string/array/object types can carry JSON `null` in addition to their primary schema.
	if len(inner.items) == 1 && inner.items[0].key == "type" {
		if ts, ok := inner.items[0].val.(string); ok {
			out := &orderedObj{}
			out.set("type", []string{ts, "null"})
			return out, nil
		}
	}
	nullObj := &orderedObj{}
	nullObj.set("type", "null")
	out := &orderedObj{}
	out.set("anyOf", []*orderedObj{inner, nullObj})
	return out, nil
}

func (b *schemaBuilder) objectSchema(t Type) (*orderedObj, error) {
	fields := b.f.Fields[t.Name]
	props := &orderedObj{}
	var required []string
	for _, fi := range fields {
		if b.f.IsFieldSkipped(t.Name, fi.Name) {
			continue
		}
		wire := b.f.WireName(t.Name, fi.Name)
		fs, err := b.fieldSchema(fi.Typ)
		if err != nil {
			return nil, err
		}
		props.set(wire, fs)
		if !IsJsonNullable(fi.Typ) {
			required = append(required, wire)
		}
	}
	obj := &orderedObj{}
	obj.set("type", "object")
	obj.set("properties", props)
	if len(required) > 0 {
		obj.set("required", required)
	}
	obj.set("additionalProperties", b.f.AllowExtra(t.Name))
	return obj, nil
}

func (b *schemaBuilder) taggedEnumSchema(t Type) (*orderedObj, error) {
	te, ok := b.f.TaggedEnums[t.Name]
	if !ok {
		return nil, fmt.Errorf("missing tagged enum layout for %s", t)
	}
	branches := make([]*orderedObj, 0, len(te.Variants))
	for _, v := range te.Variants {
		props := &orderedObj{}
		tagSchema := &orderedObj{}
		tagSchema.set("const", v.Name)
		props.set("tag", tagSchema)
		required := []string{"tag"}
		for _, fi := range v.Fields {
			if b.f.IsVariantFieldSkipped(t.Name, v.Name, fi.Name) {
				continue
			}
			wire := b.f.VariantWireName(t.Name, v.Name, fi.Name)
			fs, err := b.fieldSchema(fi.Typ)
			if err != nil {
				return nil, err
			}
			props.set(wire, fs)
			if !IsJsonNullable(fi.Typ) {
				required = append(required, wire)
			}
		}
		branch := &orderedObj{}
		branch.set("type", "object")
		branch.set("properties", props)
		branch.set("required", required)
		branch.set("additionalProperties", false)
		branches = append(branches, branch)
	}
	obj := &orderedObj{}
	obj.set("oneOf", branches)
	return obj, nil
}

// Helper to ensure strconv is used if needed; avoid unused import.
var _ = strconv.Itoa
