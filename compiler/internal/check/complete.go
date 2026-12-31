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

// Editor completion and signature queries backed directly by type-checker tables.
//
// Rather than maintaining a parallel member list, completion queries stdMember for
// built-in types, stdFuncs for standard-library modules, and Facts for user-defined
// types and imported packages. stdMemberNames enumerates candidate member names;
// complete_test.go verifies that it stays in sync with stdMember.
package check

import (
	"sort"
	"strconv"
	"strings"

	"neflang.org/nf/internal/ast"
)

// Member represents a single completion candidate.
type Member struct {
	Name   string
	Detail string // One-line signature or field type, e.g. `trim(): string` or `count: int`.
	// Field reports whether the entry is a field, enum member, or exported type/constant
	// rather than a callable function or method.
	Field bool
	// Doc points to the AST declaration node carrying the doc comment for exported package
	// constants (functions and methods resolve through Facts.Funcs instead).
	Doc any
}

// stdMemberNames lists all candidate member names across built-in container, string,
// Bytes, Json, Socket, Listener, Process, Thread, and built-in Response types. stdMember
// determines which members actually exist on a given receiver type.
var stdMemberNames = []string{
	"accept", "add", "add_all", "clear", "clone", "close", "contains", "difference", "ends_with",
	"first", "get", "header", "header_all", "index_of", "insert_at", "intersect", "kind", "keys", "last", "last_index_of",
	"pad_end", "pad_start", "peer_address", "read", "read_line", "recv", "recv_into", "remove", "remove_at", "repeat", "replace", "reverse",
	"send", "send_all", "set", "slice", "sort", "sort_by", "split", "starts_with", "take", "take_at", "to_base64", "to_boolean",
	"to_bytes", "to_int", "to_json", "to_list", "to_float", "to_set", "to_text", "to_upper",
	"to_lower", "trim", "trim_end", "trim_start", "union", "values", "number", "wait", "wait_timeout",
}

// GroupNames returns the sorted list of standard-library module names.
func GroupNames() []string {
	out := make([]string, len(stdGroups))
	copy(out, stdGroups)
	sort.Strings(out)
	return out
}

// IsGroup reports whether name is a standard-library module name.
func IsGroup(name string) bool { return isStdGroup(name) }

// MembersOn returns the members available after a dot on receiver with resolved type t.
// Standard-library modules are resolved by receiver name; built-in and user-defined types
// are resolved from t and f.
func MembersOn(receiver string, t Type, f *Facts) []Member {
	if isStdGroup(receiver) {
		return groupFunctions(receiver)
	}
	switch t.Kind {
	case List, Dict, Set, Str, Bytes, Socket, Listener, Process, Thread, HttpStream, FileReader, Channel:
		out := make([]Member, 0, len(stdMemberNames))
		for _, name := range stdMemberNames {
			mm := stdMember(t, name)
			if mm.typ.Kind != FuncT {
				continue
			}
			out = append(out, Member{Name: name, Detail: SigText(name, containerGroup(t.Kind)+"."+name, mm.sig.Params, mm.sig.Ret, false)})
		}
		return sorted(out)
	case Struct, Class, Iface, Enum, TaggedEnum:
		if t.Kind == Struct && t.Name == "Response" {
			out := make([]Member, 0, 2)
			for _, name := range stdMemberNames {
				mm := stdMember(t, name)
				if mm.typ.Kind != FuncT {
					continue
				}
				out = append(out, Member{Name: name, Detail: SigText(name, "response."+name, mm.sig.Params, mm.sig.Ret, false)})
			}
			return sorted(out)
		}
		if f == nil {
			return nil
		}
		if t.Kind == Enum || t.Kind == TaggedEnum {
			return enumValues(t, f)
		}
		return typeMembers(t, f)
	}
	return nil
}

// ReceiverIsPackage reports whether receiver is a package alias bound in file,
// returning the target package root when found.
func ReceiverIsPackage(file, receiver string, f *Facts) (string, bool) {
	if f == nil {
		return "", false
	}
	root, ok := f.Packages[NameKey(file, receiver)]
	return root, ok
}

// PackageMembers returns the exported functions, types, and constants of the package at root.
func PackageMembers(root string, f *Facts) []Member {
	if f == nil || root == "" {
		return nil
	}
	prefix := root + pkgSep
	var out []Member
	for key, sg := range f.Sigs {
		if !strings.HasPrefix(key, prefix) || sg.Method {
			continue
		}
		name := key[len(prefix):]
		if strings.Contains(name, ".") || strings.Contains(name, pkgSep) {
			continue // Method keys have the form "root/Type.method", not top-level package functions.
		}
		fn := f.Funcs[key]
		if fn == nil || !fn.Exported() {
			continue
		}
		out = append(out, Member{Name: name, Detail: SigText(name, name, sg.Params, sg.Ret, false)})
	}
	for key, d := range f.Declared {
		if !strings.HasPrefix(key, prefix) || !d.Export {
			continue
		}
		name := key[len(prefix):]
		if strings.Contains(name, ".") || strings.Contains(name, pkgSep) {
			continue
		}
		if fn := f.Funcs[key]; fn != nil {
			continue
		}
		out = append(out, Member{Name: name, Detail: Declaration(name, d), Field: true})
	}
	// Include exported constants; `export shared` variables are package-internal and omitted.
	for key, tv := range f.TopValues {
		if !strings.HasPrefix(key, prefix) || !tv.Export || tv.Shared {
			continue
		}
		name := key[len(prefix):]
		if strings.Contains(name, ".") || strings.Contains(name, pkgSep) {
			continue
		}
		if fn := f.Funcs[key]; fn != nil {
			continue
		}
		out = append(out, Member{Name: name, Detail: name + ": " + tv.Typ.String(), Field: true, Doc: tv.Decl})
	}
	return sorted(out)
}

// typeMembers returns the flattened fields (including inherited interface fields) and methods
// of a class, struct, or interface.
func typeMembers(t Type, f *Facts) []Member {
	var out []Member
	for _, fl := range f.Fields[t.Name] {
		out = append(out, Member{Name: fl.Name, Detail: fl.Name + ": " + fl.Typ.String(), Field: true})
	}
	prefix := t.Name + "."
	// Generic methods are instantiated under keys like `Cell<int>.take<string>`;
	// deduplicate by base method name so completion offers `take` once.
	seen := map[string]bool{}
	keys := make([]string, 0, len(f.Sigs))
	for key := range f.Sigs {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		sg := f.Sigs[key]
		if !strings.HasPrefix(key, prefix) || !sg.Method {
			continue
		}
		name := key[len(prefix):]
		if i := strings.Index(name, "<"); i >= 0 {
			name = name[:i]
		}
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, Member{Name: name, Detail: SigText(name, name, sg.Params, sg.Ret, false)})
	}
	return sorted(out)
}

func enumValues(t Type, f *Facts) []Member {
	if te, ok := f.TaggedEnums[t.Name]; ok {
		out := make([]Member, 0, len(te.Variants))
		for _, v := range te.Variants {
			if len(v.Fields) == 0 {
				out = append(out, Member{Name: v.Name, Detail: v.Name + ": " + t.String(), Field: true})
				continue
			}
			parts := make([]string, 0, len(v.Fields))
			for _, fl := range v.Fields {
				parts = append(parts, fl.Name+": "+fl.Typ.String())
			}
			out = append(out, Member{
				Name:   v.Name,
				Detail: v.Name + "(" + strings.Join(parts, ", ") + "): " + t.String(),
				Field:  false,
			})
		}
		return sorted(out)
	}
	prefix := t.Name + "."
	var out []Member
	for key, v := range f.EnumVals {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		name := key[len(prefix):]
		out = append(out, Member{Name: name, Detail: name + " = " + strconv.FormatInt(v, 10), Field: true})
	}
	return sorted(out)
}

// groupFunctions returns the functions belonging to a standard-library module.
func groupFunctions(group string) []Member {
	prefix := group + "."
	var out []Member
	for key, sg := range stdFuncs {
		if !strings.HasPrefix(key, prefix) {
			continue
		}
		name := key[len(prefix):]
		out = append(out, Member{Name: name, Detail: SigText(name, key, sg.params, sg.ret, sg.vararg)})
	}
	return sorted(out)
}

// StdSignature returns the one-line signature for a built-in function or member (e.g.
// "console.print" or "list.add"), or "" if dotName is unknown. Generic container members
// use T, K, and V as type placeholders when no concrete receiver is available.
func StdSignature(dotName string) string {
	sg, ok := stdFuncs[dotName]
	if ok {
		if sg.typeArg {
			if dotName == "channel.new" {
				return SigText(dotName+"<T>", dotName, sg.params, Type{Kind: Channel, Name: "Channel", Args: []Type{Type{Kind: ErrT, Name: "T"}}}, sg.vararg)
			}
			return SigText(dotName+"<T>", dotName, sg.params, Type{Kind: ErrT}, sg.vararg) + ": T"
		}
		return SigText(dotName, dotName, sg.params, sg.ret, sg.vararg)
	}
	i := strings.IndexByte(dotName, '.')
	if i < 0 {
		return ""
	}
	name := dotName[i+1:]
	group := dotName[:i]
	k, ok := kindOfGroup(group)
	if !ok {
		return ""
	}
	t := Type{Kind: k, Name: group}
	switch k {
	case List, Set, Channel:
		t.Args = []Type{placeholderType(group, 0)}
	case Dict:
		t.Args = []Type{placeholderType(group, 0), placeholderType(group, 1)}
	}
	if mm := stdMember(t, name); mm.typ.Kind == FuncT {
		return SigText(dotName, dotName, mm.sig.Params, mm.sig.Ret, false)
	}
	return ""
}

// StdParameters returns the formatted parameter labels for a built-in function or member,
// or nil if dotName is unknown.
func StdParameters(dotName string) []string {
	if sg, ok := stdFuncs[dotName]; ok {
		return ParamLabels(dotName, sg.params, sg.vararg)
	}
	i := strings.IndexByte(dotName, '.')
	if i < 0 {
		return nil
	}
	group, name := dotName[:i], dotName[i+1:]
	k, ok := kindOfGroup(group)
	if !ok {
		return nil
	}
	t := Type{Kind: k, Name: group}
	switch k {
	case List, Set, Channel:
		t.Args = []Type{placeholderType(group, 0)}
	case Dict:
		t.Args = []Type{placeholderType(group, 0), placeholderType(group, 1)}
	}
	mm := stdMember(t, name)
	if mm.typ.Kind != FuncT {
		return nil
	}
	return ParamLabels(dotName, mm.sig.Params, false)
}

// kindOfGroup maps a built-in receiver group name (such as "list" or "string") to its Kind.
func kindOfGroup(group string) (Kind, bool) {
	for _, k := range []Kind{List, Dict, Set, Str, Bytes, Json, Socket, Listener, Process, Thread, HttpStream, FileReader, Channel} {
		if containerGroup(k) == group {
			return k, true
		}
	}
	return ErrT, false
}

// MemberSignature returns the concrete one-line signature for a built-in member on recv
// (e.g. `list.add(value: int)`).
func MemberSignature(recv Type, name string) string {
	group := containerGroup(recv.Kind)
	if group == "" {
		return ""
	}
	mm := stdMember(recv, name)
	if mm.typ.Kind != FuncT {
		return ""
	}
	key := group + "." + name
	return SigText(key, key, mm.sig.Params, mm.sig.Ret, false)
}

// MemberParameters returns the concrete parameter labels for a built-in member on recv.
func MemberParameters(recv Type, name string) []string {
	group := containerGroup(recv.Kind)
	if group == "" {
		return nil
	}
	mm := stdMember(recv, name)
	if mm.typ.Kind != FuncT {
		return nil
	}
	key := group + "." + name
	return ParamLabels(key, mm.sig.Params, false)
}

// Signature returns the one-line display signature for a user-defined function or method
// identified by its canonical key, or "" if unknown.
func (f *Facts) Signature(key string) string {
	if f == nil {
		return ""
	}
	sg, ok := f.Sigs[key]
	if !ok {
		return ""
	}
	head := displayHead(key)
	if sg.Method {
		head = bareName(sg.Owner) + "." + head
		return SigText(head, head, sg.Params, sg.Ret, false)
	}
	return SigText(head, head, sg.Params, sg.Ret, false)
}

// TmplSignature returns the uninstantiated declaration signature for a generic method or
// method inside a generic type, preserving type parameter names.
func (f *Facts) TmplSignature(fn *ast.Func, owner string) string {
	if f == nil || fn == nil {
		return ""
	}
	sg, ok := f.TmplSigs[fn]
	if !ok {
		return ""
	}
	head := fn.NameText
	if owner != "" {
		head = bareName(owner) + "." + head
	}
	return SigText(head, head, sg.Params, sg.Ret, false)
}

// displayHead strips trailing callable type arguments (`twice<int>` -> `twice`) while
// preserving receiver type arguments on `sg.Owner` (`Cell<int>.get`).
func displayHead(key string) string {
	name := SealedName(key)
	if !strings.HasSuffix(name, ">") {
		return name
	}
	if i := strings.LastIndexByte(name, '<'); i >= 0 {
		return name[:i]
	}
	return name
}

// CallAt looks up the resolved target callable key for the call expression starting at (line, col).
func (f *Facts) CallAt(line, col int) (string, bool) {
	if f == nil {
		return "", false
	}
	for node, ref := range f.Calls {
		if node == nil {
			continue
		}
		if node.Pos.Line == line && node.Pos.Col == col && ref.Func != "" {
			return ref.Func, true
		}
	}
	return "", false
}

// SignatureParams returns the ordered parameter labels for a user-defined function or method.
func (f *Facts) SignatureParams(key string) []string {
	if f == nil {
		return nil
	}
	sg, ok := f.Sigs[key]
	if !ok {
		return nil
	}
	head := displayHead(key)
	if sg.Method {
		head = bareName(sg.Owner) + "." + head
	}
	return ParamLabels(head, sg.Params, false)
}

// SealedName extracts the unqualified trailing identifier from a canonical symbol key
// (stripping package-root `/` and owner-type `.` prefixes).
func SealedName(key string) string {
	if i := strings.LastIndexAny(key, "/."); i >= 0 {
		return key[i+1:]
	}
	return key
}

// Declaration formats the short declaration header of a named type (e.g. `class Page`, `enum Kind`, `type Row`).
func Declaration(name string, d Declared) string {
	switch d.Kind {
	case "class", "struct", "interface", "enum":
		return d.Kind + " " + name
	}
	return "type " + name
}

// DeclaredHover formats the hover header and constructor signature for a declared type.
func (f *Facts) DeclaredHover(key string, d Declared) string {
	name := SealedName(key)
	head := Declaration(name, d)
	switch d.Kind {
	case "class", "struct":
	default:
		return head
	}
	parts := make([]string, 0, len(f.Fields[key]))
	for _, fl := range f.Fields[key] {
		parts = append(parts, fl.Name+": "+fl.Typ.String())
	}
	return head + "\n\nnew " + name + "(" + strings.Join(parts, ", ") + ")"
}

func sorted(in []Member) []Member {
	out := make([]Member, len(in))
	copy(out, in)
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}
