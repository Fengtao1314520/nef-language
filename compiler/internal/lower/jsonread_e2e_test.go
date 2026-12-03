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

// jsonread_e2e_test.go covers `json.to_value<T>`: nested object/array/table construction,
// the full JSON path in a caught diagnostic, strict scalar checking, and the promise that a
// throw part way through construction releases everything already built.
package lower_test

import (
	"testing"
)

// TestToValueNestedSuccess reads a struct containing both a list of structs and a dict.
func TestToValueNestedSuccess(t *testing.T) {
	got, code := run(t, `
struct Item {
    name:string
    score:int
}
class Root {
    items:list<Item>
    by:dict<string, int>
}
let doc:Json = json.parse("{\"items\":[{\"name\":\"甲\",\"score\":1},{\"name\":\"乙\",\"score\":2}],\"by\":{\"x\":7}}")
let v:Root = json.to_value<Root>(doc)
console.print(v.items[1].name, v.items[1].score, v.by["x"])
`)
	if code != 0 || got != "乙 2 7\n" {
		t.Fatalf("nested to_value failed: got %q code %d, want \"乙 2 7\"", got, code)
	}
}

// TestToValueScalarsAndRoundTrip checks strict scalar reads and that a value read back can
// be written into a tree again byte for byte.
func TestToValueScalarsAndRoundTrip(t *testing.T) {
	got, code := run(t, `
struct Scalars {
    n:int
    f:float
    flag:boolean
    label:string
    b:byte
}
let doc:Json = json.parse("{\"n\":-3,\"f\":1.5,\"flag\":true,\"label\":\"甲\",\"b\":255}")
let s:Scalars = json.to_value<Scalars>(doc)
console.print(s.n, s.f, s.flag, s.label, s.b)
console.print(json.from_value(s).to_json())
`)
	want := "-3 1.5 true 甲 255\n{\"n\":-3,\"f\":1.5,\"flag\":true,\"label\":\"甲\",\"b\":255}\n"
	if code != 0 || got != want {
		t.Fatalf("scalar to_value failed:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestToValueErrorPath pins the shape of the diagnostic: the field path runs through the
// array index down to the offending member.
func TestToValueErrorPath(t *testing.T) {
	got, code := run(t, `
struct Item {
    name:string
}
class Root {
    items:list<Item>
}
let doc:Json = json.parse("{\"items\":[{\"name\":\"a\"},{\"name\":\"b\"},{\"name\":7}]}")
try {
    let v:Root = json.to_value<Root>(doc)
} catch (code, msg, at) {
    console.print(code, msg)
}
`)
	want := "10115 json.to_value: expected a JSON string at $.items[2].name\n"
	if code != 0 || got != want {
		t.Fatalf("path diagnostic failed:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestToValueTypeMismatch checks that no implicit conversion happens for scalars.
func TestToValueTypeMismatch(t *testing.T) {
	got, code := run(t, `
class Row {
    n:int
}
let doc:Json = json.parse("{\"n\":\"7\"}")
try {
    let r:Row = json.to_value<Row>(doc)
} catch (code, msg, at) {
    console.print(code, msg)
}
`)
	want := "10115 json.to_value: expected an integer number at $.n\n"
	if code != 0 || got != want {
		t.Fatalf("strict scalar check failed:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestToValueThrowReleases pins exception safety: every round builds a struct, a list and a
// dict before failing on the last field. A leak per round would move the heap slope; released
// values keep it under the threshold used by the other heap tests.
func TestToValueThrowReleases(t *testing.T) {
	tmpl := `
class Row {
    kids:list<int>
    by:dict<string, int>
    name:string
}
let doc:Json = json.parse("{\"kids\":[1,2],\"by\":{\"a\":3},\"name\":9}")
let hits:int = 0
for (i:int from 0 until @N@) {
    try {
        let r:Row = json.to_value<Row>(doc)
        hits = hits + r.kids[0]
    } catch (code, msg, at) {
        hits = hits + 1
    }
}
console.print(hits)
`
	per := heapSlope(t, tmpl)
	if per >= 40 {
		t.Fatalf("throw during to_value leaks about %.1f bytes per round", per)
	}
}
