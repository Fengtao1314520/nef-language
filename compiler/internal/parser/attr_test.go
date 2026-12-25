// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package parser_test

import (
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/parser"
)

func TestParseAnnotations(t *testing.T) {
	src := `
@json(allow_extra)
export struct User {
    @json("user_id")
    id: int

    @json(skip)
    temp_cache: string

    @custom(flag, key = "val")
    extra: string
}

enum Event {
    Ping
    Message(
        @json("msg_id")
        id: int,
        @json(skip)
        note: string
    )
}
`
	toks, err := lexer.Lex(src)
	if err != nil {
		t.Fatalf("Lex failed: %v", err)
	}
	f, err := parser.Parse("test.nf", toks)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if len(f.Defs) != 2 {
		t.Fatalf("expected 2 defs, got %d", len(f.Defs))
	}
	obj, ok := f.Defs[0].(*ast.Object)
	if !ok {
		t.Fatalf("expected *ast.Object, got %T", f.Defs[0])
	}
	if !obj.Export || len(obj.Attrs) != 1 || obj.Attrs[0].Name != "json" {
		t.Fatalf("unexpected object attrs: %+v", obj.Attrs)
	}
	if len(obj.Attrs[0].Args) != 1 || obj.Attrs[0].Args[0].Value != "allow_extra" || obj.Attrs[0].Args[0].IsString {
		t.Fatalf("unexpected allow_extra arg: %+v", obj.Attrs[0].Args)
	}
	if len(obj.Fields) != 3 {
		t.Fatalf("expected 3 fields, got %d", len(obj.Fields))
	}
	if a := obj.Fields[0].Attrs[0]; a.Name != "json" || len(a.Args) != 1 || !a.Args[0].IsString || a.Args[0].Value != "user_id" {
		t.Fatalf("unexpected id field attr: %+v", a)
	}
	if a := obj.Fields[1].Attrs[0]; a.Name != "json" || len(a.Args) != 1 || a.Args[0].IsString || a.Args[0].Value != "skip" {
		t.Fatalf("unexpected temp_cache field attr: %+v", a)
	}
	if a := obj.Fields[2].Attrs[0]; a.Name != "custom" || len(a.Args) != 2 || a.Args[1].Key != "key" || a.Args[1].Value != "val" || !a.Args[1].IsString {
		t.Fatalf("unexpected custom field attr: %+v", a)
	}

	en, ok := f.Defs[1].(*ast.Enum)
	if !ok {
		t.Fatalf("expected *ast.Enum, got %T", f.Defs[1])
	}
	if len(en.Members) != 2 || len(en.Members[1].Fields) != 2 {
		t.Fatalf("unexpected enum members: %+v", en.Members)
	}
	if a := en.Members[1].Fields[0].Attrs[0]; a.Name != "json" || a.Args[0].Value != "msg_id" {
		t.Fatalf("unexpected enum payload field attr: %+v", a)
	}
	if a := en.Members[1].Fields[1].Attrs[0]; a.Name != "json" || a.Args[0].Value != "skip" {
		t.Fatalf("unexpected enum payload skip attr: %+v", a)
	}
}

func TestParseAnnotationErrors(t *testing.T) {
	cases := []struct {
		name string
		src  string
	}{
		{"on method", "@json(allow_extra)\nmethod f() {}\n"},
		{"on class method", "class C {\n@json(skip)\nmethod m() {}\n}\n"},
		{"bad arg", "@json(123)\nstruct S { x: int }\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			toks, err := lexer.Lex(tc.src)
			if err != nil {
				t.Fatalf("Lex failed: %v", err)
			}
			if _, err := parser.Parse("bad.nf", toks); err == nil {
				t.Fatalf("expected parse error for %q, got nil", tc.name)
			}
		})
	}
}
