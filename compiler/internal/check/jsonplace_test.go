// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// jsonplace_test.go covers Json entering containers, generic instances and class fields.
// Two places used to refuse it: a container position's shape and dismantling relied on a runtime
// runtime type tag that a Json node did not carry, and a class field holding Json only failed later, at
// emit time, with "the backend does not do this yet". The runtime type descriptor table now always has its KindJson
// row (printing nef.json.render, dismantling nef.json.free), and a container's runtime type tag names
// the container itself rather than its element, so all three places accept it; keys still hash by
// identity, the same rule as a class.
package check

import "testing"

func TestJsonPlacesAccepted(t *testing.T) {
	expectOK(t, "let xs:list<Json> = [json.parse(\"[]\")]\n")
	expectOK(t, "let d:dict<string, Json> = {\"甲\": json.parse(\"[]\")}\n")
	expectOK(t, "let s:hashset<Json> = {json.parse(\"[]\")}\n")
	expectOK(t, "class Holder {\n    j:Json\n}\n")
	expectOK(t, "class Box<T> {\n    v:T\n}\nlet b:Box<Json> = new Box<Json>(v: json.parse(\"1\"))\n")
}

// TestJsonAsKeyCompiles re-checks that a tree can be written as a key (comparison by identity;
// the runtime-side coverage is in the e2e tests).
func TestJsonAsKeyCompiles(t *testing.T) {
	expectOK(t, "let d:dict<Json, int> = {}\nlet k:Json = json.parse(\"1\")\nd.set(take k, 1)\n")
	expectOK(t, "let s:hashset<Json> = {}\ns.add(json.parse(\"[1]\"))\n")
}
