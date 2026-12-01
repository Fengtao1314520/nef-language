// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// jsoncell_e2e_test.go covers Json entering containers and class fields: it goes in, comes
// out, and neither overwriting nor dismantling leaks. The tree's shape row is KindJson: printing
// goes through nef.json.render and dismantling through nef.json.free, which walks every node
// and returns the text, the key table and the value table too.

package lower_test

import "testing"

func TestJsonInContainers(t *testing.T) {
	got, code := run(t, `
let xs:list<Json> = [json.parse("{\"a\":1}"), json.parse("[1,2]")]
console.print(length(xs), xs[0].kind(), xs[1].kind())
console.print(xs)

let d:dict<string, Json> = {"甲": json.parse("true")}
console.print(d["甲"].kind(), d["甲"].to_boolean(false))

let s:hashset<Json> = {}
s.add(json.parse("null"))
console.print(length(s))
`)
	want := "2 object array\n[{\"a\":1}, [1,2]]\nboolean true\n1\n"
	if got != want || code != 0 {
		t.Fatalf("Json entering container is wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}

func TestJsonInClassField(t *testing.T) {
	got, code := run(t, `
class Holder {
    j:Json
}

let h:Holder = new Holder(j: json.parse("{\"a\":7}"))
console.print(h.j.kind(), h.j["a"].to_int(0))
h.j = json.parse("[3]")
console.print(h.j.kind(), length(h.j))
`)
	want := "object 7\narray 1\n"
	if got != want || code != 0 {
		t.Fatalf("Json entering class field is wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestJsonInContainersFrees: covers overwriting and dismantling: each round builds a tree into a
// container, overwrites a field, then lets the container and object go together; the peak does
// not grow with the round count.
func TestJsonInContainersFrees(t *testing.T) {
	if used := heapAt(t, `
class HolderJ {
    j:Json
}
for (i:int from 0 until 20000) {
    let xs:list<Json> = [json.parse("{\"a\":\"甲乙丙\"}")]
    xs[0] = json.parse("[1,2,3]")
    let d:dict<string, Json> = {"甲": json.parse("null")}
    d.set("甲", json.parse("true"))
    let h:HolderJ = new HolderJ(j: json.parse("{\"b\":\"丁\"}"))
    h.j = json.parse("[\"戊\"]")
}
`); used > 6000 {
		t.Fatalf("20,000 rounds each swapping once, peak %d bytes: the old trees probably have not been dismantled by anyone", used)
	}
}
