// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/parser"
)

// Every example must compile (only required to pass the checker, not actually run: network,
// process, and file entries need a sandbox to run).
// Syntax errors also count as failure here, so mustFile is not reused - that one is t.Fatalf,
// and one broken example would abort the whole test round.
func TestEveryStdExampleCompiles(t *testing.T) {
	for _, k := range StdDocKeys() {
		src := StdExample(k)
		toks, err := lexer.Lex(src)
		if err != nil {
			t.Errorf("%s example does not lex: %v", k, err)
			continue
		}
		f, err := parser.Parse("e.nf", toks)
		if err != nil {
			t.Errorf("%s example does not parse: %v", k, err)
			continue
		}
		if errs := Run(&Program{Files: []*ast.File{f}, Entry: "e.nf"}); len(errs) > 0 {
			t.Errorf("%s example does not compile: %s\nsource: %s", k, strings.Join(msgs(errs), "; "), src)
		}
	}
}

// Every built-in action must have a Chinese sentence, an English sentence, and a usage example;
// the table must not keep entries that no longer exist.
// This table and the parameter name table in params.go use the same set of landing point names,
// so the keys on both sides must be identical.
func TestEveryBuiltinHasBilingualDocAndExample(t *testing.T) {
	for k, d := range stdDocs {
		if d.Zh == "" || d.En == "" || d.Eg == "" {
			t.Errorf("%s is missing one of three: Chinese %q, English %q, example %q", k, d.Zh, d.En, d.Eg)
		}
		if _, ok := stdParamNames[k]; !ok {
			t.Errorf("%s is in stdDocs but not in the params.go table", k)
		}
	}
	for k := range stdParamNames {
		if _, ok := stdDocs[k]; !ok {
			t.Errorf("%s has parameter names but no description, the screen would show only the signature", k)
		}
	}

	// The group name section: each of the fourteen groups must have Chinese and English, and all
	// group names must be in stdGroups.
	if len(groupDocs) != len(stdGroups) {
		t.Errorf("group docs %d groups, stdGroups %d groups", len(groupDocs), len(stdGroups))
	}
	for _, g := range stdGroups {
		d, ok := groupDocs[g]
		if !ok || d.Zh == "" || d.En == "" {
			t.Errorf("group %s missing description", g)
		}
	}
}

// Landing point names must be findable in the two real tables: the description table must not
// invent an action that does not exist in the language.
func TestDocKeysResolveToRealActions(t *testing.T) {
	for k := range stdDocs {
		if _, ok := stdFuncs[k]; ok {
			continue
		}
		if !resolvesAsMember(k) {
			t.Errorf("%s is neither a landing point name in stdFuncs nor a member on any shape", k)
		}
	}
}

// resolvesAsMember recognizes the "shape.name" kind like "list.add", "string.slice": checks each
// entry in that table one by one.
func resolvesAsMember(dotName string) bool {
	for i := 0; i < len(dotName); i++ {
		if dotName[i] != '.' {
			continue
		}
		head, name := dotName[:i], dotName[i+1:]
		for _, k := range []Kind{List, Dict, Set, Str, Bytes, Json, Socket, Listener, Process, Thread} {
			shape := Type{Kind: k, Name: head}
			switch k {
			case List, Set, Thread:
				shape.Args = []Type{placeholderType(head, 0)}
			case Dict:
				shape.Args = []Type{placeholderType(head, 0), placeholderType(head, 1)}
			}
			if head != containerGroup(k) {
				continue
			}
			if mm := stdMember(shape, name); mm.typ.Kind == FuncT {
				return true
			}
		}
		return false
	}
	return false
}

// The writing of the doc raw text must match the two prefixes that ls recognizes: a Chinese
// segment, an `en: ` segment, and an `例：` segment.
func TestStdDocRawShapeMatchesTheEditorPrefixes(t *testing.T) {
	got := StdDocRaw("console.print")
	parts := strings.Split(got, "\n\n")
	if len(parts) != 3 {
		t.Fatalf("the doc raw text should be three segments, got %d segments: %q", len(parts), got)
	}
	if !strings.HasSuffix(parts[0], "。") || strings.Contains(parts[0], "en:") {
		t.Errorf("the first segment should be the Chinese sentence: %q", parts[0])
	}
	if !strings.HasPrefix(parts[1], "en: ") {
		t.Errorf("the second segment should start with en:: %q", parts[1])
	}
	if !strings.HasPrefix(parts[2], "例：\n") {
		t.Errorf("the third segment should start with 例：, and the next line is the example: %q", parts[2])
	}
	if StdDocRaw("没有这一条") != "" {
		t.Error("认不出的落点名要交回空串")
	}
	// 按形状查那一条也一样能落到：`xs.add(3)` 的接收者是 list 形状。
	if StdDocFor("", Type{Kind: List, Name: "list"}, "add") == "" {
		t.Error("list 形状上的 add 没找到说明")
	}
	if StdDocFor("console", Type{}, "print") == "" {
		t.Error("组名上的 console.print 没找到说明")
	}
	if StdDocFor("", Type{Kind: Str, Name: "string"}, "to_upper") == "" {
		t.Error("文本身上的 to_upper 没找到说明")
	}
}
