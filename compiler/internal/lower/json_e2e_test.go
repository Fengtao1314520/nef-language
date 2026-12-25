// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// json_e2e_test.go is a test that accepts against real products: compiles the json group members
// into a product and runs it through.
//
// The three checks each have their origin:
//
//   - TestJSONCorpusThroughProgram writes rtjson's comparison table into a file; the product reads
//     it line by line, uses only the twelve json members to assemble a one-line reply, and compares
//     character by character with the reference implementation's result.
//     If either the implementation or the comparison table has an error, this one goes red.
//   - TestJSONHeapSlope verifies the ownership rule: when a tree is parsed and nobody catches it,
//     finishing that statement leaves no memory.
//   - TestJSONChecksRefuse verifies the spellings refused at the check stage (built-in names,
//     boxes, length).
package lower_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"neflang.org/nf/internal/rtjson"
)

// jsonSigProg is a Nef program that uses only the twelve json members: writes a tree as a one-line
// signature.
//
// The intent of writing it is "only accessed through the twelve public members": the signature
// function cannot access node internals, can only use json.kind, json.count, json.keys, json.at,
// json.item, json.to_* - so if the signature matches, it proves these twelve members can indeed
// fully describe the tree. @PATH@ is replaced by the test with a written sample file path.
const jsonSigProg = `method signature(x:Json):string {
    let k:string = x.kind()
    if (k == "null") {
        return "null"
    }
    if (k == "boolean") {
        if (x.to_boolean(false)) {
            return "true"
        }
        return "false"
    }
    if (k == "number") {
        return "n" + number.to_string(x.to_int(0)) + "/" + number.to_string(x.to_float(0.0))
    }
    if (k == "string") {
        return "s:" + x.to_text()
    }
    let n:int = length(x)
    let out:string = ""
    if (k == "array") {
        out = "a["
        for (i:int from 0 until n) {
            if (i > 0) {
                out = out + ","
            }
            out = out + signature(x[i])
        }
        return out + "]"
    }
    let keys:list<string> = x.keys()
    out = "o{"
    for (i:int from 0 until n) {
        if (i > 0) {
            out = out + ","
        }
        let key:string = keys[i] + ""
        out = out + key + ":" + signature(x[key])
    }
    return out + "}"
}

let body:string = file.read("@PATH@")
let lines:list<string> = body.split("\n")
for (i:int from 0 until length(lines)) {
    let line:string = lines[i] + ""
    let tree:Json = json.parse(line)
    if (tree == null) {
        console.print("bad:" + json.explain(line))
    } else {
        console.print(signature(tree))
    }
}
`

func TestJSONCorpusThroughProgram(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "sample.jsonl")
	if err := os.WriteFile(src, []byte(rtjson.Text()), 0o644); err != nil {
		t.Fatalf("setup failed: %v", err)
	}
	prog := strings.ReplaceAll(jsonSigProg, "@PATH@", filepath.ToSlash(src))
	got, code := run(t, prog)
	if code != 0 {
		t.Fatalf("code %d, want 0. Output:\n%s", code, got)
	}
	want := rtjson.Answers()
	if strings.TrimSuffix(got, "\n") != want {
		g, w := strings.Split(strings.TrimSuffix(got, "\n"), "\n"),
			strings.Split(strings.TrimSuffix(want, "\n"), "\n")
		if len(g) != len(w) {
			t.Fatalf("line count does not match: product %d lines, answer sheet %d lines", len(g), len(w))
		}
		list := rtjson.Cases
		for i := range w {
			if g[i] != w[i] {
				t.Errorf("item %d %q: product %q, answer sheet %q", i, clip(list[i].In), clip(g[i]), clip(w[i]))
			}
		}
		t.FailNow()
	}
}

// clip is a truncated snippet for error reporting: writing a signature of hundreds of layers in
// full into test output would be unreadable.
func clip(s string) string {
	if len(s) > 70 {
		return s[:70] + "…"
	}
	return s
}

// TestJSONAccessors: verifies the output of each of the twelve members, plus two behaviors:
// printing the whole tree, and that position becoming empty after being read out.
func TestJSONAccessors(t *testing.T) {
	cases := []struct{ name, src, want string }{
		{"print the whole tree in original text form, count counts members", `
let j:Json = json.parse("{ \"a\": [1, 2], \"b\": \"甲\" }")
console.print(j)
console.print(length(j))
`, "{\"a\":[1,2],\"b\":\"甲\"}\n2\n"},
		{"reading twice is still there, only empty after being taken out", `
let j:Json = json.parse("{ \"a\": 1 }")
console.print(j["a"].kind(), j["a"].to_int(-1))
let one:Json = j.take("a")
console.print(one.kind(), one.to_int(-1))
console.print(j["a"])
console.print(j)
`, "number 1\nnumber 1\nnull\n{\"a\":null}\n"},
		{"the no-problem one is empty, the broken one states row and column clearly", `
console.print(json.explain("[1, 2]"))
console.print(json.explain("[1,"))
`, "\nline 1, column 4: input is truncated: the value is not finished\n"},
		{"数组按下标摘一个，越界给 null", `
let j:Json = json.parse("[10, 20, 30]")
console.print(length(j))
let mid:Json = j.take_at(1)
console.print(mid.kind(), mid.to_int(0))
console.print(j[9] == null)
console.print(j)
`, "3\nnumber 20\ntrue\n[10,null,30]\n"},
		{"has、keys 与那三条带默认值的取法", `
let j:Json = json.parse("{ \"甲\": true, \"乙\": 2.5, \"丙\": \"喂\" }")
console.print(j.contains("甲"), j.contains("丁"))
let keys:list<string> = j.keys()
console.print(length(keys), keys[0], keys[2])
let v:Json = j.take("乙")
console.print(v.to_float(0.0), v.to_int(-1))
console.print(j["丙"].to_text())
console.print(j.to_text(), j["甲"].to_boolean(false))
`, "true false\n3 甲 丙\n2.5 -1\n喂\nnull true\n"},
	}
	for _, c := range cases {
		got, code := run(t, c.src)
		if code != 0 {
			t.Errorf("%s：码 %d，要 0。输出 %q", c.name, code, got)
			continue
		}
		if got != c.want {
			t.Errorf("%s：\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}

// TestJSONHeapSlope checks ownership: parsing a tree with nobody catching it leaves no block behind at end of statement.
func TestJSONHeapSlope(t *testing.T) {
	cases := []struct {
		name, tmpl string
		want       float64
	}{
		{"拆一片没人接", `
let total:int = 0
for (i:int from 0 until @N@) {
    json.parse("{ \"甲\": [1, 2, 3], \"乙\": \"丙\", \"丁\": true }")
    total = total + 1
}
console.print(total)
`, 0},
		{"接住它的那个名字走完就还", `
let total:int = 0
for (i:int from 0 until @N@) {
    let j:Json = json.parse("[1, \"甲\", { \"k\": 2 }]")
    total = total + length(j)
}
console.print(total)
`, 0},
		{"一层层取出来也照还", `
let total:int = 0
for (i:int from 0 until @N@) {
    let j:Json = json.parse("{ \"a\": { \"b\": [1, 2] } }")
    let one:Json = j.take("a")
    let two:Json = one.take("b")
    total = total + length(two)
}
console.print(total)
`, 0},
		{"拆坏了的那一片也不留东西", `
let total:int = 0
for (i:int from 0 until @N@) {
    json.parse("{ \"a\": [1, 2, x")
    total = total + 1
}
console.print(total)
`, 0},
	}
	for _, c := range cases {
		if got := heapSlope(t, c.tmpl); got != c.want {
			t.Errorf("%s：每圈 %v 字节，要 %v", c.name, got, c.want)
		}
	}
}

// TestJSONParseDeep checks "no separate limit for deep nesting": a 500-level nested array parses, and the deepest level can be counted.
func TestJSONParseDeep(t *testing.T) {
	got, code := run(t, `
let deep:string = ""
for (i:int from 0 until 500) {
    deep = deep + "["
}
for (i:int from 0 until 500) {
    deep = deep + "]"
}
let j:Json = json.parse(deep)
console.print(j.kind(), length(j))
let inmost:Json = take j
while (length(inmost) == 1) {
    inmost = inmost.take_at(0)
}
console.print(inmost.kind(), length(inmost))
`)
	// Five hundred levels each contain one child, so the outermost is array 1 and the innermost is empty array 0.
	if code != 0 || got != "array 1\narray 0\n" {
		t.Fatalf("五百层套娃读不动：码 %d，输出 %q", code, got)
	}
}
