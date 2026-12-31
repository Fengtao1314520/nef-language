// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// params_test.go verifies that the parameter name table in params.go stays consistent with the
// two real tables (stdFuncs, stdMember): every parameter of every built-in action must have a
// display name, and conversely the table must not keep entries that no longer exist.
//
// The consequence of a mismatch is incomplete signature display: missing names leave only types,
// and extra names do not correspond to any parameter.
package check

import (
	"sort"
	"strings"
	"testing"
)

func TestEveryBuiltinParamHasADisplayName(t *testing.T) {
	// The group function table.
	for key, sg := range stdFuncs {
		names, ok := stdParamNames[key]
		if !ok {
			t.Errorf("%s has no parameter names in params.go", key)
			continue
		}
		want := len(sg.params)
		if sg.vararg {
			want = 1 // variadic parameters write only one (...values), regardless of how many
			// arguments they take
		}
		if len(names) != want {
			t.Errorf("%s has %d parameters, params.go gave %d names: %v", key, len(sg.params), len(names), names)
		}
	}

	// Members on containers, text, byte blocks, sockets, listener handles, and process handles.
	for _, k := range []Kind{List, Dict, Set, Str, Bytes, Json, Socket, Listener, Process, Thread, HttpStream, FileReader, Channel} {
		group := containerGroup(k)
		shape := Type{Kind: k, Name: group}
		switch k {
		case List, Set, Thread, Channel:
			shape.Args = []Type{placeholderType(group, 0)}
		case Dict:
			shape.Args = []Type{placeholderType(group, 0), placeholderType(group, 1)}
		}
		for _, name := range stdMemberNames {
			mm := stdMember(shape, name)
			if mm.typ.Kind != FuncT {
				continue
			}
			key := group + "." + name
			names, ok := stdParamNames[key]
			if !ok {
				t.Errorf("%s has no parameter names in params.go", key)
				continue
			}
			if len(names) != len(mm.sig.Params) {
				t.Errorf("%s has %d parameters, params.go gave %d names: %v", key, len(mm.sig.Params), len(names), names)
			}
		}
	}

	// The built-in Response struct has no Kind of its own; its two query members take the same
	// parameter-name and documentation checks as the container members.
	for _, name := range stdMemberNames {
		mm := stdMember(Type{Kind: Struct, Name: "Response"}, name)
		if mm.typ.Kind != FuncT {
			continue
		}
		names, ok := stdParamNames["response."+name]
		if !ok || len(names) != len(mm.sig.Params) {
			t.Errorf("response.%s has no matching parameter names in params.go", name)
		}
	}

	// Reverse direction: the table must not keep entries that no longer exist in the real tables.
	for key := range stdParamNames {
		if _, ok := stdFuncs[key]; ok {
			continue
		}
		i := strings.IndexByte(key, '.')
		if i < 0 || !memberExists(key[:i], key[i+1:]) {
			t.Errorf("%s in params.go does not match any built-in action", key)
		}
	}
}

// memberExists determines whether the "shape.name" entry can be recognized by stdMember.
func memberExists(group, name string) bool {
	if group == "response" {
		return stdMember(Type{Kind: Struct, Name: "Response"}, name).typ.Kind == FuncT
	}
	for _, k := range []Kind{List, Dict, Set, Str, Bytes, Json, Socket, Listener, Process, Thread, HttpStream, FileReader, Channel} {
		if containerGroup(k) != group {
			continue
		}
		shape := Type{Kind: k, Name: group}
		switch k {
		case List, Set, Thread, Channel:
			shape.Args = []Type{placeholderType(group, 0)}
		case Dict:
			shape.Args = []Type{placeholderType(group, 0), placeholderType(group, 1)}
		}
		return stdMember(shape, name).typ.Kind == FuncT
	}
	return false
}

// TestSignatureShape covers what the written line looks like: a programming-language signature, not prose.
func TestSignatureShape(t *testing.T) {
	for _, c := range []struct{ dotName, want string }{
		{"console.print", "console.print(...values)"},
		{"console.read", "console.read(): string"},
		{"length", "length(value): int"},
		{"text.to_int", "text.to_int(text: string): int"},
		{"file.read_bytes_from", "file.read_bytes_from(path: string, at: int, count: int): string"},
		{"http.post", "http.post(url: string, body: Bytes, headers: list<string> = [], timeout_ms: int = 30000): Response"},
		{"math.smaller", "math.smaller(a, b)"},
		{"list.add", "list.add(take value: T)"},
		{"list.slice", "list.slice(start: int, end: int): list<T>"},
		{"dict.get", "dict.get(key: K, fallback: V): V"},
		{"dict.set", "dict.set(take key: K, take value: V)"},
		{"string.replace", "string.replace(from: string, to: string): string"},
		{"socket.send", "socket.send(data: Bytes): int"},
		{"process.wait", "process.wait(): int"},
	} {
		if got := StdSignature(c.dotName); got != c.want {
			t.Errorf("line for %s was %q, want %q", c.dotName, got, c.want)
		}
	}

	// A concrete type must appear as a real type in completion, not as T.
	list := Type{Kind: List, Name: "list", Args: []Type{{Kind: Int, Name: "int"}}}
	if got := detailOfMap(MembersOn("xs", list, nil), "add"); got != "add(take value: int)" {
		t.Errorf("list<int>.add was %q", got)
	}

	// Prose-style placeholders must not come back: if this line contains "thing" or a bare ellipsis, we have reverted to the old wording.
	for _, key := range allStdKeys() {
		s := StdSignature(key)
		if strings.Contains(s, "thing") {
			t.Errorf("line for %s still reads like prose: %q", key, s)
		}
	}
}

func allStdKeys() []string {
	var out []string
	for key := range stdFuncs {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func detailOfMap(in []Member, name string) string {
	for _, m := range in {
		if m.Name == name {
			return m.Detail
		}
	}
	return ""
}
