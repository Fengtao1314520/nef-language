// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/ir"
)

func TestJsonMetaIRWireNamesSkipAllowExtraOptional(t *testing.T) {
	src := `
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

    age: Option<int>

    @json(skip)
    temp_cache: string
}

let doc: Json = json.parse("{}")
let u: User = json.to_value<User>(doc)
let out: Json = json.from_value(u)
console.print(u, out)
`
	p := front(t, src, false)

	// 1. JSON serialization descriptor uses mapped wire names and omits `@json(skip)` field,
	//    while print/destroy descriptor preserves original field names and includes `temp_cache`.
	var printDesc, jsonDesc *ir.Desc
	for i := range p.Descs {
		d := &p.Descs[i]
		if d.Kind != ir.KindClass {
			continue
		}
		if len(d.Fields) == 4 {
			printDesc = d
		} else if len(d.Fields) == 3 {
			jsonDesc = d
		}
	}
	if printDesc == nil || jsonDesc == nil {
		t.Fatalf("expected both 4-field print/destroy descriptor and 3-field JSON descriptor for User")
	}
	jsonFieldNames := make([]string, len(jsonDesc.Fields))
	for i, f := range jsonDesc.Fields {
		jsonFieldNames[i] = p.Strings[f.Name]
	}
	wantJsonNames := []string{"user_id", "display_name", "age"}
	for i, w := range wantJsonNames {
		if jsonFieldNames[i] != w {
			t.Fatalf("jsonDesc field %d = %q, want %q (all: %v)", i, jsonFieldNames[i], w, jsonFieldNames)
		}
	}
	printFieldNames := make([]string, len(printDesc.Fields))
	for i, f := range printDesc.Fields {
		printFieldNames[i] = p.Strings[f.Name]
	}
	wantPrintNames := []string{"id", "name", "age", "temp_cache"}
	for i, w := range wantPrintNames {
		if printFieldNames[i] != w {
			t.Fatalf("printDesc field %d = %q, want %q (all: %v)", i, printFieldNames[i], w, printFieldNames)
		}
	}

	// 2. Synthesized `nef.json.to_value.0` for @json(allow_extra) User:
	//    - looks up mapped wire names ("user_id", "display_name")
	//    - does NOT emit extra-member rejection diagnostic
	tvFn := findIRFunc(t, p, "nef.json.to_value.0")
	dump := ir.Dump(&ir.Prog{Funcs: []*ir.Func{tvFn}, Strings: p.Strings})
	if !strings.Contains(dump, "nef.json.at") {
		t.Fatalf("expected nef.json.at lookup in %s", tvFn.Name)
	}
	strSet := map[string]bool{}
	for _, s := range p.Strings {
		strSet[s] = true
	}
	if !strSet["user_id"] || !strSet["display_name"] {
		t.Fatalf("expected mapped wire names in string pool")
	}
	if strSet["json.to_value: object has an unexpected number of members at "] {
		// Note: Option<int> inside User is a tagged enum and STILL enforces strict keys on itself,
		// so check that User's own tvFn does not reference that string directly.
		extraID := -1
		for i, s := range p.Strings {
			if s == "json.to_value: object has an unexpected number of members at " {
				extraID = i
				break
			}
		}
		for _, in := range tvFn.Body {
			if cal, ok := in.(*ir.Call); ok && cal.Fn == "@str_cat" {
				for _, arg := range cal.Args {
					if s, ok := arg.(ir.S); ok && int(s) == extraID {
						t.Fatalf("@json(allow_extra) type User must not throw extra-member error in %s", tvFn.Name)
					}
				}
			}
		}
	}
}

func TestPlainEnumIRStrictMemberValidation(t *testing.T) {
	src := `
enum Code {
    Ok = 0
    Retry = 42
    Fatal = 99
}
let doc: Json = json.parse("42")
let c: Code = json.to_value<Code>(doc)
console.print(c as int)
`
	p := front(t, src, false)
	tvFn := findIRFunc(t, p, "nef.json.to_value.0")
	checked := map[int64]bool{}
	for _, in := range tvFn.Body {
		if br, ok := in.(*ir.Br); ok && br.Op == "==" {
			if k, isK := br.B.(ir.K); isK {
				checked[int64(k)] = true
			}
		}
	}
	for _, want := range []int64{0, 42, 99} {
		if !checked[want] {
			t.Fatalf("expected strict plain enum check against member value %d in %s:\n%s", want, tvFn.Name, ir.Dump(&ir.Prog{Funcs: []*ir.Func{tvFn}, Strings: p.Strings}))
		}
	}
	foundErrStr := false
	for _, s := range p.Strings {
		if s == "json.to_value: unknown enum value at " {
			foundErrStr = true
			break
		}
	}
	if !foundErrStr {
		t.Fatalf("expected strict plain enum diagnostic string in pool")
	}
}

func TestJsonSchemaCompileTimeFoldZeroRuntimeJSON(t *testing.T) {
	src := `
struct Item {
    @json("item_id")
    id: int
    label: string
}
let s: string = json.schema<Item>()
console.print(s)
`
	p := front(t, src, false)

	// The entry function must fold json.schema<T>() to a constant string with zero calls to nef.json.*.
	entryFn := findIRFunc(t, p, p.Entry)
	for _, in := range entryFn.Body {
		if cal, ok := in.(*ir.Call); ok && strings.HasPrefix(cal.Fn, "nef.json.") {
			t.Fatalf("json.schema<T>() must fold at compile time without calling %s", cal.Fn)
		}
	}
	found := false
	for _, s := range p.Strings {
		if strings.Contains(s, `"$schema":"https://json-schema.org/draft/2020-12/schema"`) &&
			strings.Contains(s, `"item_id"`) &&
			strings.Contains(s, `"additionalProperties":false`) {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("expected folded JSON Schema string constant in string pool, got %v", p.Strings)
	}
}
