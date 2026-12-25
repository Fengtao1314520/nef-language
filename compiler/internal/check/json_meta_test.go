// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import (
	"encoding/json"
	"strings"
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/parser"
)

func runProgramWithFacts(t *testing.T, src string) ([]Error, *Facts) {
	t.Helper()
	toks, err := lexer.LexFile("test.nf", src)
	if err != nil {
		t.Fatalf("LexFile failed: %v", err)
	}
	f, err := parser.Parse("test.nf", toks)
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	return RunWithFacts(&Program{Entry: "test.nf", Files: []*ast.File{f}}, true)
}

func TestJsonAnnotationValidationErrors(t *testing.T) {
	// 1. Unknown annotation name
	expectErr(t, `
@jso("a")
struct S { x: int }
`, "unknown annotation '@jso'")

	expectErr(t, `
struct S {
    @jso("a")
    x: int
}
`, "unknown annotation '@jso'")

	// 2. Misplaced or unknown @json options
	expectErr(t, `
@json("abc")
struct S { x: int }
`, "'@json' on type 'S' does not accept a string key; only 'allow_extra' is allowed")

	expectErr(t, `
@json(unknown_opt)
struct S { x: int }
`, "unknown '@json' option 'unknown_opt' on type 'S'; only 'allow_extra' is allowed")

	expectErr(t, `
struct S {
    @json(allow_extra)
    x: int
}
`, "unknown '@json' option 'allow_extra' on field 'x'; expected a wire name string or 'skip'")

	expectErr(t, `
@json(allow_extra)
enum Color { Red = 0, Green }
`, "'@json' is not allowed on enum declaration 'Color'; apply it to struct, class, or field declarations")

	// 3. Duplicate @json or mutually exclusive options
	expectErr(t, `
@json(allow_extra)
@json(allow_extra)
struct S { x: int }
`, "duplicate '@json' annotation on 'S'")

	expectErr(t, `
struct S {
    @json("a")
    @json("b")
    x: int
}
`, "duplicate '@json' annotation on field 'x'")

	expectErr(t, `
struct S {
    @json("x", skip)
    name: string
}
`, "'@json' on field 'name' cannot combine a wire name with 'skip'")

	// 4. Empty key name
	expectErr(t, `
struct S {
    @json("")
    x: int
}
`, `empty JSON key name in '@json("")' on field 'x'`)

	// 5. Key collisions (mapped vs mapped, mapped vs unmapped)
	expectErr(t, `
struct S {
    @json("same")
    a: int
    @json("same")
    b: int
}
`, "duplicate JSON key 'same' on 'S' (conflict between fields 'a' and 'b')")

	expectErr(t, `
struct S {
    @json("b")
    a: int
    b: int
}
`, "duplicate JSON key 'b' on 'S' (conflict between fields 'a' and 'b')")

	// 6. Tagged enum field mapped to "tag"
	expectErr(t, `
enum Ev {
    Data(@json("tag") kind: int)
}
`, "JSON wire name 'tag' is reserved for the enum variant discriminant on 'Ev.Data'")

	// 7. @json(skip) on required non-nullable fields
	expectErr(t, `
struct S {
    @json(skip)
    n: int
}
`, "'@json(skip)' cannot be used on required non-nullable field 'n' of type int")

	expectErr(t, `
struct S {
    @json(skip)
    ok: boolean
}
`, "'@json(skip)' cannot be used on required non-nullable field 'ok' of type boolean")

	expectErr(t, `
struct S {
    @json(skip)
    f: float
}
`, "'@json(skip)' cannot be used on required non-nullable field 'f' of type float")

	// 8. json.schema<T>() argument & unsupported type validation
	expectErr(t, `
let s: string = json.schema<Bytes>()
`, "cannot generate JSON schema for Bytes: bytes has no JSON form; decode a base64 string first")

	expectErr(t, `
let s: string = json.schema<int>(1)
`, "json.schema takes no arguments, got 1")
}

func TestJsonAnnotationValidAndSchemaSnapshot(t *testing.T) {
	src := `
enum Status {
    Idle = 0
    Active = 10
    Closed = 20
}

enum Option<T> {
    None
    Some(value: T)
}

@json(allow_extra)
class User {
    @json("user_id")
    id: int

    @json("display_name")
    name: string

    status: Status

    age: Option<int>

    @json(skip)
    temp_cache: string

    @json(skip)
    raw: Bytes
}

let s: string = json.schema<User>()
let u: User = json.to_value<User>(json.parse("{}"))
let j: Json = json.from_value(u)
console.print(s, j)
`
	errs, facts := runProgramWithFacts(t, src)
	if len(errs) > 0 {
		t.Fatalf("expected no check errors, got: %v", errs)
	}
	schema, err := facts.JsonSchema(Type{Kind: Class, Name: "User"})
	if err != nil {
		t.Fatalf("JsonSchema(User) failed: %v", err)
	}
	// Verify valid JSON and exact expected structure.
	var parsed map[string]any
	if err := json.Unmarshal([]byte(schema), &parsed); err != nil {
		t.Fatalf("schema is not valid JSON: %v\n%s", err, schema)
	}
	if parsed["$schema"] != "https://json-schema.org/draft/2020-12/schema" {
		t.Fatalf("unexpected $schema: %v", parsed["$schema"])
	}
	if parsed["additionalProperties"] != true {
		t.Fatalf("expected additionalProperties=true for @json(allow_extra), got %v", parsed["additionalProperties"])
	}
	props := parsed["properties"].(map[string]any)
	if _, has := props["user_id"]; !has {
		t.Fatalf("missing mapped key 'user_id' in schema properties: %s", schema)
	}
	if _, has := props["display_name"]; !has {
		t.Fatalf("missing mapped key 'display_name' in schema properties: %s", schema)
	}
	if _, has := props["temp_cache"]; has {
		t.Fatalf("skipped field 'temp_cache' must not appear in schema: %s", schema)
	}
	if _, has := props["raw"]; has {
		t.Fatalf("skipped field 'raw' must not appear in schema: %s", schema)
	}
	req := parsed["required"].([]any)
	if len(req) != 2 || req[0] != "user_id" || req[1] != "status" {
		t.Fatalf("expected required=[user_id, status] (excluding optional string and Option<int>), got %v", req)
	}
	statusProp := props["status"].(map[string]any)
	enumVals := statusProp["enum"].([]any)
	if len(enumVals) != 3 || enumVals[0] != float64(0) || enumVals[1] != float64(10) || enumVals[2] != float64(20) {
		t.Fatalf("expected plain enum values [0, 10, 20], got %v", enumVals)
	}
	if !strings.Contains(schema, `"anyOf"`) {
		t.Fatalf("expected Option<int> field schema to allow null via anyOf: %s", schema)
	}
}

func TestJsonSchemaStrictAdditionalPropertiesAndRecursiveClass(t *testing.T) {
	src := `
class Node {
    val: int
    children: list<Node>
}
let s: string = json.schema<Node>()
console.print(s)
`
	errs, facts := runProgramWithFacts(t, src)
	if len(errs) > 0 {
		t.Fatalf("expected no check errors, got: %v", errs)
	}
	schema, err := facts.JsonSchema(Type{Kind: Class, Name: "Node"})
	if err != nil {
		t.Fatalf("JsonSchema(Node) failed: %v", err)
	}
	if !strings.Contains(schema, `"additionalProperties":false`) {
		t.Fatalf("expected default strict additionalProperties:false, got %s", schema)
	}
	if !strings.Contains(schema, `"$ref":"#/$defs/Node"`) || !strings.Contains(schema, `"$defs":{"Node":`) {
		t.Fatalf("expected recursive $ref/$defs for Node, got %s", schema)
	}
}
