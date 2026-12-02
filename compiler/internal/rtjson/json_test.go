// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// json_test.go is the acceptance check of the Go reference implementation itself: it compares
// and covers entries that cannot be written as single-line samples (newlines and control characters in text, very deep nesting).
package rtjson

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
	"testing"
)

// loneSurrogates is one place where this implementation is stricter than Go: a lone surrogate
// parsing, so these cases are not compared for validity (the language rule is specified separately).
var loneSurrogates = map[string]bool{
	`"\uD800"`:       true,
	`"\uDC00"`:       true,
	`"\uD800A"`:      true,
	`"\uD800\u0041"`: true,
}

// TestValidAgreesWithGoStdlib uses the standard library as a reference: apart from the four lone
// surrogate cases, "is this valid JSON" must agree exactly on both sides.
func TestValidAgreesWithGoStdlib(t *testing.T) {
	for _, c := range Cases {
		theirs := json.Valid([]byte(c.In))
		mine := Parse(c.In).Root != nil
		if loneSurrogates[c.In] {
			if !theirs || mine {
				t.Fatalf("%q：这一条要的是「Go 判合法、我们判坏」，得到 Go %v、我们 %v", c.In, theirs, mine)
			}
			continue
		}
		if mine != theirs {
			t.Errorf("%q：我们判 %v，Go 判 %v", c.In, mine, theirs)
		}
	}
}

// TestStructureAgreesWithGoStdlib parses every valid sample into Go's corresponding structures and
// compares item by item: key order, answers for duplicate keys, decoded text values, and number sizes.
//
// Go's `map[string]any` shuffles keys, so here the `json.Decoder` Token stream is read in order.
func TestStructureAgreesWithGoStdlib(t *testing.T) {
	for _, c := range Cases {
		if c.Want == Bad || loneSurrogates[c.In] {
			continue
		}
		tree := Parse(c.In)
		if tree.Root == nil {
			t.Fatalf("%q 应当拆得开，却报了 %s", c.In, ReasonName(tree.Reason))
		}
		// Numbers and literals: Go's Decode yields a value directly, and both sides compare the same number
		var got any
		dec := json.NewDecoder(strings.NewReader(c.In))
		dec.UseNumber() // numbers like 1e999 beyond the float64 range make Decode fail; take the raw text first and compare it directly
		if err := dec.Decode(&got); err != nil {
			t.Fatalf("%q：Go 读不动：%v", c.In, err)
		}
		check(t, tree.Root, got, c.In)
	}
}

// check compares one node against the corresponding value parsed by Go.
func check(t *testing.T, n *Node, got any, in string) {
	t.Helper()
	switch v := got.(type) {
	case nil:
		if n.Kind != KNull {
			t.Errorf("%q：Go 是 null，我们是 %s", in, n.Kind.Name())
		}
	case bool:
		if (v && n.Kind != KTrue) || (!v && n.Kind != KFalse) {
			t.Errorf("%q：Go 是 %v，我们印的是 %s", in, v, n.Kind.Name())
		}
	case string:
		if n.Kind != KStr || n.Text != v {
			t.Errorf("%q：Go 解出来 %q，我们解出来 %q", in, v, n.Text)
		}
	case json.Number:
		if n.Kind != KInt && n.Kind != KFloat {
			t.Fatalf("%q：Go 是数，我们这一号种类是 %s", in, n.Kind.Name())
		}
		f, _ := strconv.ParseFloat(string(v), 64)
		// The reference implementation keeps only the first 17 **significant** digits and restores the
		// magnitude with one multiplication by a power of ten, so a 19-digit integer is inherently less
		// must agree exactly; beyond that only a few ulps are allowed, and more means this implementation is wrong.
		if n.Float != f && !(isNaN(f) && isNaN(n.Float)) {
			if digits := sigDigits(string(v)); digits <= 17 || ulps(n.Float, f) > 4 {
				t.Errorf("%q：小数面两边不一样（有效数字 %d 位）：我们 %v，Go %v", in, digits, n.Float, f)
			}
		}
		if iv, err := v.Int64(); err == nil && n.Kind == KInt && iv != n.Int {
			t.Errorf("%q：整数面那一个数对不上：我们 %d，Go %v", in, n.Int, v)
		}
	case []any:
		if n.Kind != KArr || len(n.Vals) != len(v) {
			t.Fatalf("%q：数组对不上：我们 %d 样，Go %d 样", in, len(n.Vals), len(v))
		}
		for i := range v {
			check(t, n.Vals[i], v[i], in)
		}
	case map[string]any:
		if n.Kind != KObj {
			t.Fatalf("%q：Go 是对象，我们这一号种类是 %s", in, n.Kind.Name())
		}
		if len(n.Keys) != len(v) {
			t.Fatalf("%q：成员数对不上：我们 %d，Go %d", in, len(n.Keys), len(v))
		}
		for i, k := range n.Keys {
			one, ok := v[k]
			if !ok {
				t.Fatalf("%q：键 %q 在 Go 那一份里找不到", in, k)
			}
			check(t, n.Vals[i], one, in)
		}
	default:
		t.Fatalf("%q：Go 给了一个没见过的种类 %T", in, got)
	}
}

func isNaN(f float64) bool { return f != f }

// sigDigits counts significant digits in the raw text: the decimal point, exponent part, and leading zeros are not counted.
func sigDigits(face string) int {
	m := face
	if i := strings.IndexAny(m, "eE"); i >= 0 {
		m = m[:i]
	}
	if i := strings.IndexByte(m, '.'); i >= 0 {
		m = m[:i] + m[i+1:]
	}
	m = strings.TrimLeft(m, "+-0")
	return len(m)
}

// signed integer gives the ordering (with the negative side flipped).
func ulps(a, b float64) int64 {
	x, y := floatOrder(a), floatOrder(b)
	if x < y {
		return y - x
	}
	return x - y
}

func floatOrder(v float64) int64 {
	b := int64(math.Float64bits(v))
	if b < 0 {
		return math.MinInt64 - b
	}
	return b
}

// overwrites the earlier one without moving its slot.
func TestKeyOrderAndDup(t *testing.T) {
	tree := Parse(`{"乙":1,"甲":2,"乙":3}`)
	if tree.Root == nil {
		t.Fatalf("拆不开：%s", ReasonName(tree.Reason))
	}
	if strings.Join(tree.Root.Keys, ",") != "乙,甲" {
		t.Errorf("键的顺序应当是「乙,甲」，得到 %q", tree.Root.Keys)
	}
	if got := Sig(tree.Root); got != "o{乙:n3/3.0,甲:n2/2.0}" {
		t.Errorf("答复是 %q", got)
	}
}

// failures compare error categories.
func TestTable(t *testing.T) {
	for i, c := range Cases {
		tree := Parse(c.In)
		got, want := Bad+ReasonName(tree.Reason), c.First()
		if tree.Root != nil {
			got = Sig(tree.Root)
		}
		if got != want {
			t.Errorf("第 %d 条 %q：得到 %q，表里写的是 %q", i, clip(c.In), clip(got), clip(want))
		}
	}
}

// characters in text, and deep nesting.
func TestMultiline(t *testing.T) {
	deep := strings.Repeat("[", 400) + "1" + strings.Repeat("]", 400)
	deepWant := strings.Repeat("a[", 400) + "n1/1.0" + strings.Repeat("]", 400)
	cases := []struct {
		In   string
		Want string
	}{
		{"{\n  \"a\":\n  1\n}", "o{a:n1/1.0}"},
		{"[\r\n1,\r\n2\r\n]", "a[n1/1.0,n2/2.0]"},
		{`"a\nb"`, "s:a\nb"},
		{`"a\tb"`, "s:a\tb"},
		{`"a\rb"`, "s:a\rb"},
		{`"a\bb"`, "s:a\bb"},
		{`"a\fb"`, "s:a\fb"},
		{"\"a\x01b\"", Bad + "unescaped control character"},
		{"\"a\x7fb\"", "s:a\x7fb"}, // 0x7F is outside JSON's restriction: only 0x00 to 0x1F are limited
		{`"a\u0009b"`, "s:a\tb"},
		{`"\u65e5\u672c\u8a9e"`, "s:日本語"},
		{`{"a":1,"b":[true,null]}`, "o{a:n1/1.0,b:a[true,null]}"},
		{deep, deepWant},
	}
	for _, c := range cases {
		tree := Parse(c.In)
		got := Bad + ReasonName(tree.Reason)
		if tree.Root != nil {
			got = Sig(tree.Root)
		}
		if got != c.Want {
			t.Errorf("%q：得到 %q，要 %q", clip(c.In), clip(got), clip(c.Want))
		}
	}
}

// clip shortens long signatures in test output: a signature hundreds of levels deep is unreadable when printed whole.
func clip(s string) string {
	if len(s) > 60 {
		return s[:60] + "…"
	}
	return s
}

// TestLineCol checks line and column conversion on its own: columns count code points, and one Han character occupies one column.
func TestLineCol(t *testing.T) {
	text := "甲乙\nabc\r\nC"
	cases := []struct {
		at        int
		line, col int
	}{
		{0, 1, 1},
		{3, 1, 2},  // the start of the second Han character
		{6, 1, 3},  // the first newline itself is still on line one
		{7, 2, 1},  // a
		{10, 2, 4}, // \r
		{12, 3, 1}, // C
		{13, 3, 2}, // end of text: the column after C
		{99, 3, 2}, // position past the text length: treated as the end
	}
	for _, c := range cases {
		if l, col := LineCol(text, c.at); l != c.line || col != c.col {
			t.Errorf("位置 %d：得到第 %d 行第 %d 列，要第 %d 行第 %d 列", c.at, l, col, c.line, c.col)
		}
	}
}

// TestExplain pins the user-facing explanation: line and column, plus the error category.
func TestExplain(t *testing.T) {
	cases := []struct{ In, Want string }{
		{`{"a": 1}`, ""},
		{`[1, 2]`, ""},
		{`{"a": 1`, "line 1, column 8: input is truncated: the value is not finished"},
		{"{\n  \"a\": [1,\n", "line 3, column 1: input is truncated: the value is not finished"},
		{"\"甲乙", "line 1, column 4: missing the closing quote of the string"},
		{"[1, 甲]", "line 1, column 5: expected a value here"},
		{`123abc`, "line 1, column 4: trailing garbage after the value"},
		{"[\n1,\nx]", "line 3, column 1: expected a value here"},
		{`{"a":1"b":2}`, "line 1, column 7: expected a comma or a closing brace here"},
	}
	for _, c := range cases {
		if got := Parse(c.In).Explain(c.In); got != c.Want {
			t.Errorf("%q：explain 得到 %q，要 %q", c.In, got, c.Want)
		}
	}
}
