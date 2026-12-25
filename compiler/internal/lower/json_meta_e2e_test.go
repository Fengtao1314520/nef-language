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

// json_meta_e2e_test.go covers end-to-end execution of Phase 3 #14
// (`@json("wire_name")`, `@json(skip)`, `@json(allow_extra)`, optional/nullable fields,
// strict plain-int enum validation, and `json.schema<T>()` runtime output).
package lower_test

import (
	"strings"
	"testing"
)

func TestJsonMetaE2ERoundTrip(t *testing.T) {
	got, code := run(t, `
enum Option<T> {
    None
    Some(value:T)
}

@json(allow_extra)
class User {
    @json("user_id")
    id:int

    @json("display_name")
    name:string

    age:Option<int>

    @json(skip)
    temp_cache:string
}

method describeAge(u:User):string {
    switch (u.age) {
        case None:
            return "none"
        case Some(v):
            return number.to_string(v)
    }
}

let doc1:Json = json.parse("{\"user_id\":7,\"display_name\":\"Alice\",\"extra\":true}")
let u1:User = json.to_value<User>(doc1)
console.print(u1.id, u1.name, describeAge(u1), u1.temp_cache == null)
console.print(json.from_value(u1).to_json())

let doc2:Json = json.parse("{\"user_id\":8,\"display_name\":\"Bob\",\"age\":null}")
let u2:User = json.to_value<User>(doc2)
console.print(u2.id, u2.name, describeAge(u2))

let doc3:Json = json.parse("{\"user_id\":9,\"display_name\":\"Carol\",\"age\":{\"tag\":\"Some\",\"value\":30}}")
let u3:User = json.to_value<User>(doc3)
console.print(u3.id, u3.name, describeAge(u3))
`)
	want := strings.Join([]string{
		"7 Alice none true",
		`{"user_id":7,"display_name":"Alice","age":{"tag":"None"}}`,
		"8 Bob none",
		"9 Carol 30",
	}, "\n") + "\n"
	if code != 0 || got != want {
		t.Fatalf("json meta round-trip mismatch:\n got %q code %d\nwant %q", got, code, want)
	}
}

func TestJsonMetaE2EStrictExtraRejected(t *testing.T) {
	got, code := run(t, `
struct Item {
    @json("item_id")
    id:int
}
let doc:Json = json.parse("{\"item_id\":1,\"unexpected\":2}")
try {
    let it:Item = json.to_value<Item>(doc)
} catch (code, msg, at) {
    console.print(code, msg)
}
`)
	want := "10115 json.to_value: object has an unexpected number of members at $\n"
	if code != 0 || got != want {
		t.Fatalf("strict extra-field check mismatch:\n got %q code %d\nwant %q", got, code, want)
	}
}

func TestJsonMetaE2EPlainEnumStrictValidation(t *testing.T) {
	got, code := run(t, `
enum Code {
    Ok = 0
    Retry = 42
    Fatal = 99
}
let good:Json = json.parse("42")
let c:Code = json.to_value<Code>(good)
console.print(c as int)

let bad:Json = json.parse("13")
try {
    let x:Code = json.to_value<Code>(bad)
} catch (code, msg, at) {
    console.print(code, msg)
}
`)
	want := "42\n10115 json.to_value: unknown enum value at $\n"
	if code != 0 || got != want {
		t.Fatalf("plain enum strict check mismatch:\n got %q code %d\nwant %q", got, code, want)
	}
}

func TestJsonSchemaE2ERuntimeOutput(t *testing.T) {
	got, code := run(t, `
enum Option<T> {
    None
    Some(value:T)
}
class Product {
    @json("product_id")
    id:int
    note:Option<string>
    @json(skip)
    scratch:string
}
console.print(json.schema<Product>())
`)
	if code != 0 {
		t.Fatalf("json.schema<Product>() failed with code %d: %q", code, got)
	}
	for _, wantSub := range []string{
		`"$schema":"https://json-schema.org/draft/2020-12/schema"`,
		`"product_id"`,
		`"required":["product_id"]`,
		`"additionalProperties":false`,
	} {
		if !strings.Contains(got, wantSub) {
			t.Fatalf("expected schema output to contain %s, got %q", wantSub, got)
		}
	}
	if strings.Contains(got, `"scratch"`) {
		t.Fatalf("skipped field must not appear in schema output, got %q", got)
	}
}
