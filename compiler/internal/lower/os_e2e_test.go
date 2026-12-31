// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// TestEnvGetLeavesNoHeapResidue pins that @env_get releases its temporary wide-character
// buffer, so repeated environment.get calls leave no heap blocks behind.
func TestEnvGetLeavesNoHeapResidue(t *testing.T) {
	t.Setenv("NEF_LEAK_REPORT", "1")
	t.Setenv("NF_ENV_GET_PROBE", "probe-value-for-heap-check")
	out, code := run(t, `
let total:int = 0
for (i:int from 0 until 2) {
    let s:string = environment.get("NF_ENV_GET_PROBE")
    total = total + length(s)
}
console.print(total)
`)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d:\n%s", code, out)
	}
	m := parseLeakFields(t, out)
	if m["live_blocks"] != 0 || m["live_bytes"] != 0 {
		t.Fatalf("environment.get left heap residue: %v", m)
	}
}

// TestPathGroupRun: runs the parts of the four path members that do not involve disk: the three
// rules for adding separators, the last segment, and the part after the dot. Expected strings come
// from actual run results:
// If the end of the first is already a separator, do not add a second; if the start of the second
// is already a separator, do not add either; when the end is consecutively separators, `path.file_name`
// falls back to the last non-separator character; a dot at the start of a segment does not count as
// an extension (`.nf` returns an empty string).
func TestPathGroupRun(t *testing.T) {
	got, code := run(t, `console.print(path.join("docs", "SPEC.md"))
console.print(path.join("docs\\", "SPEC.md"), "|", path.join("docs", "\\SPEC.md"))
console.print(path.join("", "只有一头"), "|", path.join("另一头", ""))
console.print(path.file_name("a/b/c.nf"), "|", path.file_name("尾缀分隔符\\"))
console.print(path.file_name("整条都是\\") + "|")
console.print(path.extension("n.tar.gz"), "|", path.extension("没有点") + "|", path.extension(".nf"))
console.print(path.extension("a/b.txt\\"), "|", path.extension("尾点.") + "|")
`)
	want := "docs\\SPEC.md\n" +
		"docs\\SPEC.md | docs\\SPEC.md\n" +
		"只有一头 | 另一头\n" +
		"c.nf | 尾缀分隔符\n" +
		"整条都是|\n" +
		"gz | | \n" +
		"txt | |\n"
	if got != want || code != 0 {
		t.Fatalf("those path members are wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestEnvironmentRoundTrip: sets a variable itself and then reads it: does not depend on existing
// environment variables on the machine, so the expected string is the same on any Windows.
//
// The empty value position is the key of this test: the language rule requires that "never set"
// and "set to empty" are distinguishable, so setting to empty and then reading must yield empty
// text, not error 10061.
func TestEnvironmentRoundTrip(t *testing.T) {
	got, code := run(t, `environment.set("NEF_DEMO_KEY", "甲乙丙")
console.print(environment.get("NEF_DEMO_KEY"))
environment.set("NEF_DEMO_EMPTY", "")
let e:string = environment.get("NEF_DEMO_EMPTY")
console.print("[" + e + "]", length(e))
let dir:string = environment.current_directory()
console.print(length(dir) > 0, path.file_name(dir) != "")
console.print(path.join(dir, "x.nf").contains("x.nf"), path.extension(path.join(dir, "a.nf")) == "nf")
console.print(path.exists("."), path.exists("./一定没有这个东西.nf"))
`)
	want := "甲乙丙\n[] 0\ntrue true\ntrue true\ntrue false\n"
	if got != want || code != 0 {
		t.Fatalf("those environment members are wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestOsGroupThrows: pins the three error points of this group: variable does not exist is 10061,
// path cannot be passed is 10051, empty handle as path or as variable name are both 10092 (same
// null-check rule as reference types). Error 10061 should also be catchable by `catch`.
func TestOsGroupThrows(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"no such variable", "console.print(environment.get(\"一定没有的变量名\"))\n", "error (10061): no such environment variable"},
		{"empty name is also not found", "console.print(environment.get(\"\"))\n", "error (10061): no such environment variable"},
		{"empty path cannot be passed", "console.print(path.exists(\"\"))\n", "error (10051): this path is not usable on this machine"},
		{"name is an empty handle", "let z:string = null\nconsole.print(environment.get(z))\n", "error (10092)"},
		{"path is an empty handle", "let z:string = null\nconsole.print(path.file_name(z))\n", "error (10092)"},
		{"the second in join is an empty handle", "let z:string = null\nconsole.print(path.join(\"a\", z))\n", "error (10092)"},
		{"the value handle in set is empty", "let z:string = null\nenvironment.set(\"k\", z)\n", "error (10092)"},
	}
	for _, one := range cases {
		got, c := run(t, one.src)
		if c != 1 || !strings.Contains(got, one.want) {
			t.Fatalf("%s: got %q code %d, want to contain %q code 1", one.name, got, c, one.want)
		}
	}
	// Error 10061 goes through the "built-in errors and hand-written throw have unified shape" path,
	// wrapping in a try/catch can provide a default value
	got, code := run(t, `method or_default(key:string, fallback:string):string {
    try {
        return environment.get(key)
    } catch (code, msg, at) {
        return fallback
    }
}

console.print(or_default("一定没有的变量名", "算了"))
`)
	if got != "算了\n" || code != 0 {
		t.Fatalf("10061 号该能被接住: got %q 码 %d", got, code)
	}
}

// TestOsGroupsBorrow checks that arguments in this group are read-only borrows: after a call the
// original name is still present and usable, and what comes back is new text rather than the borrowed handle being passed out.
func TestOsGroupsBorrow(t *testing.T) {
	got, code := run(t, `let dir:string = environment.current_directory()
let one:string = path.file_name(dir)
console.print(length(dir) > 0, one != "")
console.print(dir == dir, path.join(dir, one) != dir)
let full:string = path.join("docs", "SPEC.md")
console.print(full, path.file_name(full), path.extension(full))
`)
	if code != 0 || !strings.HasPrefix(got, "true true\ntrue true\n") {
		t.Fatalf("借用不对: got %q 码 %d", got, code)
	}
	if !strings.Contains(got, "docs\\SPEC.md SPEC.md md") {
		t.Fatalf("三段交回的串不对: got %q", got)
	}
	// After a borrow the original name stays usable; handing text to another name follows the same rule: that value is shared, not invalidated
	if err := compileErr("let p:string = path.join(\"a\", \"b\")\nlet q:string = p\nconsole.print(p, q)\n"); err != nil {
		t.Fatalf("path 交回的文本共用后该留着原名: err=%v", err)
	}
}
