// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"

	"neflang.org/nf/internal/rtre"
)

// nfLit turns a raw string into a Nef text literal.
//
// A text literal recognizes only five escapes (\n \t \" \\ \uXXXX), so a backslash in the pattern must be
// written twice in the source - `"\\d+"` means the pattern `\d+`. This helper gets that right for the tests.
func nfLit(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '\\':
			b.WriteString(`\\`)
		case '"':
			b.WriteString(`\"`)
		case '\n':
			b.WriteString(`\n`)
		case '\t':
			b.WriteString(`\t`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// TestRegexRun runs a real executable once for each of the four members; expected strings come from actual runs.
//
// The cases cover three rules: `.` matches one code point (a Han character counts as one), `|` prefers the
// earlier branch, and a pattern that can match empty is not split into one placeholder per code point.
func TestRegexRun(t *testing.T) {
	got, code := run(t, `let s:string = "let total:int = 42"
console.print(regular_expression.matches(s, "\\d+"), "|", regular_expression.matches(s, "^[a-z]+"), "|", regular_expression.matches(s, "\\w+:\\w+"))
console.print(regular_expression.replace(s, "\\s+", "_"))
for (x:string in regular_expression.find(s, "[a-z]+")) {
    console.print(x)
}
for (x:string in regular_expression.split(s, ":")) {
    console.print(x)
}
console.print(regular_expression.matches("甲乙", "^.乙$"), "|", regular_expression.matches("甲乙丙", "^.乙$"), "|", regular_expression.replace("aaa", "a?", "-"))
`)
	want := "true | true | true\n" +
		"let_total:int_=_42\n" +
		"let\ntotal\nint\n" +
		"let total\nint = 42\n" +
		"true | false | ---\n"
	if got != want || code != 0 {
		t.Fatalf("regular_expression 那四条不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestRegexMatchesReference uses the reference implementation in internal/rtre as a lookup table: for the same patterns and
// texts, the executable's match/find/replace/split results must agree byte for byte.
//
// This group is the main test of the matcher: hand-written expectations pin only a few points, while comparing
// item by item covers precedence, greediness, empty matches, character classes, anchors, and code points.
func TestRegexMatchesReference(t *testing.T) {
	pats := []string{
		`\d+`, `\w+`, `\s`, `\S+`, `[a-z]+`, `[^a-z]`, `a|b`, `ab|a`, `(a|b)+`, `(甲|乙)`,
		`a*b`, `ab?`, `a.c`, `.*`, `^let`, `total$`, `[0-9a-zA-Z_]+`, `[-a]`, `[]]`, `[a-]`,
		`\d\d\d\d-\d\d-\d\d`, `(\w)(\w)`, `\w+@[a-z]+`, `x*`, `let\s+\w+`,
	}
	texts := []string{
		`let total:int = 42`, `甲,乙,丙`, `a1b2c3`, `2026-10-01`, `中文 混着 english 一起`,
		`one two three`, `aaaab`, `...---...`, `X`, ``, `a@b`, `abab`,
	}
	// One executable handles a whole batch of assertions, avoiding the cost of dozens of builds for individual cases.
	var src strings.Builder
	for _, pat := range pats {
		for _, text := range texts {
			re, err := rtre.Compile(pat)
			if err != nil {
				t.Fatalf("%q 该是能编的：%v", pat, err)
			}
			src.WriteString("console.print(regular_expression.matches(" + nfLit(text) + ", " + nfLit(pat) + "))\n")
			for _, frag := range re.FindAll(text) {
				src.WriteString("console.print(" + nfLit(frag) + ")\n")
			}
			src.WriteString("console.print(regular_expression.replace(" + nfLit(text) + ", " + nfLit(pat) + ", \"#\"))\n")
			for _, seg := range re.Split(text) {
				src.WriteString("console.print(" + nfLit(seg) + ")\n")
			}
		}
	}
	got, code := run(t, src.String())
	if code != 0 {
		t.Fatalf("跑出来的码是 %d，输出：\n%s", code, got)
	}
	// Expected strings are assembled in the same order: one segment per print, with the executable emitting one line each in that order.
	var exp strings.Builder
	for _, pat := range pats {
		re, err := rtre.Compile(pat)
		if err != nil {
			t.Fatalf("%q：%v", pat, err)
		}
		for _, text := range texts {
			exp.WriteString(boolLine(re.Match(text)))
			for _, frag := range re.FindAll(text) {
				exp.WriteString(frag + "\n")
			}
			exp.WriteString(re.ReplaceAll(text, "#") + "\n")
			for _, seg := range re.Split(text) {
				exp.WriteString(seg + "\n")
			}
		}
	}
	if got != exp.String() {
		t.Fatalf("与那份参考实现对不上：\n got %q\nwant %q\n（前 %d 行一样）", got, exp.String(), commonPrefixLines(got, exp.String()))
	}
}

func boolLine(b bool) string {
	if b {
		return "true\n"
	}
	return "false\n"
}

// commonPrefixLines returns the number of identical leading lines: on a mismatch this is easier to read than two long strings.
func commonPrefixLines(a, b string) int {
	al, bl := strings.SplitAfter(a, "\n"), strings.SplitAfter(b, "\n")
	n := 0
	for i := 0; i < len(al) && i < len(bl); i++ {
		if al[i] != bl[i] {
			break
		}
		n++
	}
	return n
}

// TestRegexNamesBadPatterns pins 10071: unsupported syntax must be named on the spot, never silently swallowed as a literal character.
func TestRegexNamesBadPatterns(t *testing.T) {
	for _, one := range []struct{ pat, msg string }{
		{`a{2,3}`, "{m,n}"},
		{`a*?`, "quantifier"},
		{`(?i)ab`, "(?...)"},
		{`()`, "(?...)"},
		{`\1`, "backreference"},
		{`\b`, "word boundaries"},
		{`(a`, "unbalanced parentheses"},
		{`a)`, "unbalanced parentheses"},
		{`[a`, "missing the closing ]"},
		{`[z-a]`, "range is reversed"},
		{`[\D]`, "\\D \\W \\S"},
		{`\`, "ends with a backslash"},
		{`*a`, "quantifier has nothing to quantify"},
		{``, "pattern is empty"},
	} {
		got, code := run(t, "console.print(regular_expression.matches(\"甲1\", "+nfLit(one.pat)+"))\n")
		if code != 1 || !strings.Contains(got, "error (10071)") {
			t.Errorf("%q 该报 10071 号: got %q 码 %d", one.pat, got, code)
			continue
		}
		if !strings.Contains(got, one.msg) {
			t.Errorf("%q 该点名到 %q: got %q", one.pat, one.msg, got)
		}
	}
}

// TestRegexEmptyPatternIsRuntime checks that a pattern is a run-time value, so a bad pattern cannot be refused at check time.
// It is caught by catch, with error code 10071.
func TestRegexCatchSees71(t *testing.T) {
	got, code := run(t, `let pat:string = "a{2}"
try {
    console.print(regular_expression.matches("aa", pat))
} catch (code, msg, at) {
    console.print(code, "|", length(msg) > 0)
}
`)
	want := "10071 | true\n"
	if got != want || code != 0 {
		t.Fatalf("接住的该是 10071 号：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestRegexFailedCompileLeavesNoStaleBlocks pins the failure path of @rx_ensure. A pattern too
// large for the instruction block throws 10091; the three cells and the recorded capacity must
// be empty afterwards. Otherwise the next small pattern skips the allocation, writes into the
// freed blocks, and the free list is corrupted - the old code crashed with 0xC0000005 on the
// allocation after the catch.
func TestRegexFailedCompileLeavesNoStaleBlocks(t *testing.T) {
	got, code := run(t, `console.print(regular_expression.matches("abc", "a"))
let big:string = "a".repeat(13000000)
try {
    console.print(regular_expression.matches("abc", big))
} catch (c, m, at) {
    console.print("caught", c)
}
console.print("same", regular_expression.matches("abc", "b"))
let s1:string = "x".repeat(1200)
let s2:string = "y".repeat(1200)
console.print(length(s1), length(s2))
console.print("done")
`)
	want := "true\ncaught 10091\nsame true\n1200 1200\ndone\n"
	if got != want || code != 0 {
		t.Fatalf("编译失败后的格子没有清空：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestRegexAnchorsAndCodepoints checks the "all code points" rule: `.` and `[^x]` each match one code point,
// and a Han character is never counted as three bytes; `\w` covers ASCII only and excludes Han characters.
func TestRegexAnchorsAndCodepoints(t *testing.T) {
	got, code := run(t, `console.print(regular_expression.replace("甲乙", "[^甲]", "#"))
console.print(regular_expression.matches("甲", "."), "|", regular_expression.matches("甲乙", "^..$"), "|", regular_expression.matches("甲", "^...$"))
console.print(regular_expression.matches("中文", "\\w+"), "|", length(regular_expression.find("中文 a", "\\w+")))
`)
	want := "甲#\ntrue | true | false\nfalse | 1\n"
	if got != want || code != 0 {
		t.Fatalf("码点那一组不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}
