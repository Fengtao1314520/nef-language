// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import (
	"regexp"
	"strings"
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/parser"
)

var cjkRE = regexp.MustCompile(`[\p{Han}]`)

// quotedRE matches sample text inside double quotes. A prose sentence may quote a
// non-ASCII example (for example a CJK character in a JSON string), which is data rather than prose.
var quotedRE = regexp.MustCompile(`"[^"]*"`)

func proseWithoutSamples(s string) string {
	return quotedRE.ReplaceAllString(s, "")
}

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

// Every built-in action must have a non-empty English description and a usage example. The
// table must not keep entries that no longer exist, and the prose shown on the hover card must
// be English-only. Examples are nf source: Chinese text inside a string literal is sample data,
// not prose, and is checked separately by TestEveryStdExampleCompiles.
func TestEveryBuiltinHasEnglishDocAndExample(t *testing.T) {
	for k, d := range stdDocs {
		if d.En == "" || d.Eg == "" {
			t.Errorf("%s is missing a description or an example: %q, %q", k, d.En, d.Eg)
		}
		if cjkRE.MatchString(proseWithoutSamples(d.En)) {
			t.Errorf("%s still contains Chinese prose: %q", k, d.En)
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

	// Each standard-library group must have one non-empty English description.
	if len(groupDocs) != len(stdGroups) {
		t.Errorf("group docs %d groups, stdGroups %d groups", len(groupDocs), len(stdGroups))
	}
	for _, g := range stdGroups {
		d, ok := groupDocs[g]
		if !ok || d.En == "" || cjkRE.MatchString(d.En) {
			t.Errorf("group %s has no English description", g)
		}
		if zh, en := GroupDoc(g); zh != "" || en == "" {
			t.Errorf("group %s returns an unexpected description pair: %q, %q", g, zh, en)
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
	if name, ok := strings.CutPrefix(dotName, "response."); ok {
		return stdMember(Type{Kind: Struct, Name: "Response"}, name).typ.Kind == FuncT
	}
	for i := 0; i < len(dotName); i++ {
		if dotName[i] != '.' {
			continue
		}
		head, name := dotName[:i], dotName[i+1:]
		for _, k := range []Kind{List, Dict, Set, Str, Bytes, Json, Socket, Listener, Process, Thread, HttpStream, FileReader, Channel} {
			shape := Type{Kind: k, Name: head}
			switch k {
			case List, Set, Thread, Channel:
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

// A hover card follows the standard layout: an nf signature block, a horizontal rule, an
// English description, a Throws contract, and a fenced **Example** section.
func TestStdDocCardLayout(t *testing.T) {
	card := StdDocCard("console.print")
	if !strings.HasPrefix(card, "```nf\n") {
		t.Errorf("card must start with an nf signature block: %q", card)
	}
	if !strings.Contains(card, "\n---\n\n") {
		t.Errorf("card must separate the signature with a horizontal rule: %q", card)
	}
	body := StdDocRaw("console.print")
	parts := strings.SplitN(body, "\n\n例：\n", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		t.Fatalf("card body must have English prose and a fenced example: %q", body)
	}
	if cjkRE.MatchString(proseWithoutSamples(parts[0])) {
		t.Errorf("card prose must be English: %q", parts[0])
	}
	if !strings.HasPrefix(parts[0], "Prints any number of values") {
		t.Errorf("card body must begin with the English description: %q", parts[0])
	}
	if !strings.Contains(body, "例：\n") {
		t.Errorf("the third segment should start with 例：, and the next line is the example: %q", body)
	}
	if strings.HasSuffix(body, "```") {
		t.Errorf("the example must not close a fence the hover layer owns: %q", body)
	}
	if !strings.Contains(StdDocCard("text.to_int"), "Throws `10012`") {
		t.Errorf("error-code contract is missing from text.to_int: %q", StdDocCard("text.to_int"))
	}
	if StdDocRaw("没有这一条") != "" {
		t.Error("认不出的落点名要交回空串")
	}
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
