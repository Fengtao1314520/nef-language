// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package rtre

import (
	"regexp"
	"strings"
	"testing"
)

// TestSubsetMatchesGoRegexp uses Go's standard library as the reference table: for the
// notations in the minimal usable subset, the results on both sides must agree (Go's regexp is
// also "leftmost, priority by written order", the same priority as this VM).
//
// What is compared is Match and the extracted fragments, two things. Go's `.` does not match
// newlines by default, while this implementation does, so texts containing `.` do not include
// newlines - this is a design difference, not an implementation error.
func TestSubsetMatchesGoRegexp(t *testing.T) {
	texts := []string{
		`let total:int = 0`, `  甲,乙,丙  `, `a1b2c3`, `没有数字的一行`, `X`, ``,
		`one two three four`, `2026-10-01`, `中文 混着 english 一起`, `...---...`, `aaaab`,
	}
	pats := []string{
		`\w+`, `\d+`, `\s`, `[abc]+`, `[^abc]`, `a|b`, `(a|b)+`, `ab?`, `a*b`, `a+b`,
		`^a`, `a$`, `let\s+\w+`, `\d\d\d\d-\d\d-\d\d`, `.*`, `x`, `\w\W\s\S\d\D`,
		`[0-9a-zA-Z_]+`, `(甲|乙)`, `[-a]`, `[]]`, `[a-]`, `\s+`, `(\w)(\w)`, `a.c`,
	}
	for _, pat := range pats {
		mine, err := Compile(pat)
		if err != nil {
			t.Fatalf("%q should be compilable: %v", pat, err)
		}
		theirs, terr := regexp.Compile(pat)
		if terr != nil {
			t.Fatalf("Go's side actually cannot compile %q: %v", pat, terr)
		}
		for _, text := range texts {
			if got, want := mine.Match(text), theirs.MatchString(text); got != want {
				t.Errorf("%q on %q: mine %v, Go %v", pat, text, got, want)
			}
			g, w := mine.FindAll(text), theirs.FindAllString(text, -1)
			if strings.Join(g, "|") != strings.Join(w, "|") {
				t.Errorf("%q on %q extracts different fragments: mine %q, Go %q", pat, text, g, w)
			}
		}
	}
}

// TestReplaceAndSplit also compares value by value with Go: replacement uses literal stand-ins
// (this implementation does not support $1), and the chosen expressions are all guaranteed to
// match only non-empty - the empty-match rule is separately prescribed by this language and is
// covered in the next group of tests.
func TestReplaceAndSplit(t *testing.T) {
	cases := []struct{ pat, rep, text string }{
		{`total`, `count`, `let total:int = total`},
		{`\s+`, `_`, `one  two\tthree`},
		{`,`, `、`, `甲,乙,,丙,`},
		{`\d`, `#`, `a1b22c333`},
		{`[,;]`, `|`, `甲,乙;丙`},
	}
	for _, one := range cases {
		mine, err := Compile(one.pat)
		if err != nil {
			t.Fatalf("%q：%v", one.pat, err)
		}
		theirs := regexp.MustCompile(one.pat)
		if got, want := mine.ReplaceAll(one.text, one.rep), theirs.ReplaceAllLiteralString(one.text, one.rep); got != want {
			t.Errorf("%q 替身 %q 在 %q 上：我 %q，Go %q", one.pat, one.rep, one.text, got, want)
		}
		gs, ws := mine.Split(one.text), theirs.Split(one.text, -1)
		if strings.Join(gs, "/") != strings.Join(ws, "/") {
			t.Errorf("%q 在 %q 上切得不一样：我 %q，Go %q", one.pat, one.text, gs, ws)
		}
	}
}

// TestEmptyMatchIsSkipped covers one deliberate difference from Go ("empty matches are not split or given placeholders"):
// a pattern that can match empty is not split per code point; instead the empty match is skipped and the scan moves one position forward.
func TestEmptyMatchIsSkipped(t *testing.T) {
	star, err := Compile(`x*`)
	if err != nil {
		t.Fatal(err)
	}
	if got := star.FindAll("abxc"); strings.Join(got, "|") != "x" {
		t.Errorf(`x* 在 "abxc" 上只该取到那个 x，got %q`, got)
	}
	if got := star.Split("abxc"); strings.Join(got, "|") != "ab|c" {
		t.Errorf(`x* 切 "abxc"（ab／x／c 三段）该得 ab｜c，got %q`, got)
	}
	if got := star.ReplaceAll("abxc", "-"); got != "ab-c" {
		t.Errorf(`x* 替身该只动那个 x，got %q`, got)
	}
	// A pattern that can only match empty: find returns an empty list, replace changes no character, and split returns the whole text as one segment.
	never, err := Compile(`x?y?`)
	if err != nil {
		t.Fatal(err)
	}
	if got := never.FindAll("甲乙"); len(got) != 0 {
		t.Errorf("全是空匹配时 find 该交回空list，got %q", got)
	}
	if got := never.ReplaceAll("甲乙", "#"); got != "甲乙" {
		t.Errorf("全是空匹配时不该改动一个字，got %q", got)
	}
	if got := never.Split("甲乙"); strings.Join(got, "|") != "甲乙" {
		t.Errorf("全是空匹配时切一段就该是原串，got %q", got)
	}
	// Match still holds for empty matches: matching empty counts as a match
	if !never.Match("甲乙") {
		t.Error(`x?y? 该能匹配上（空匹配也算）`)
	}
}

// TestDotAndCodepoints pins "all code points": `.` consumes one code point (three bytes still count as one), and also consumes newlines;
// `\w` covers ASCII only, so Han characters are outside it, but a Han character written into a character class counts as one code point.
func TestDotAndCodepoints(t *testing.T) {
	dot, err := Compile(`^.$`)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"甲", "a", "\n"} {
		if !dot.Match(s) {
			t.Errorf("`.` 该吃下 %q 这一个码点", s)
		}
	}
	if dot.Match("甲乙") {
		t.Errorf("`.` 是一个码点，不该把两个吞成一段")
	}
	w, err := Compile(`^\w+$`)
	if err != nil {
		t.Fatal(err)
	}
	if w.Match("中文") {
		t.Errorf(`\w 只认 ASCII，中文落不进去`)
	}
	cn, err := Compile(`^[中]+$`)
	if err != nil {
		t.Fatal(err)
	}
	if !cn.Match("中中中") {
		t.Errorf("字符组里写汉字该按码点算")
	}
}

// TestUnsupportedRefuses pins the group that is "10071 as soon as it is written": unsupported syntax must be refused on the spot,
// not silently treated as literal characters - that would be worse than an error.
func TestUnsupportedRefuses(t *testing.T) {
	badPats := []string{
		`a{2,3}`, `a{2,}`, `a{`, `a*?`, `a+?`, `(?i)ab`, `(?:ab)`, `(?<n>a)`, `\1`,
		`\b`, `\B`, `()`, `a)`, `(a`, `[a`, `[]`, `[z-a]`, `a**`, ``, `\`, `[a-\`,
	}
	for _, pat := range badPats {
		_, err := Compile(pat)
		if err == nil {
			t.Errorf("%q 该被拦下，却编过了", pat)
			continue
		}
		if _, ok := err.(*ErrBad); !ok {
			t.Errorf("%q 该交回 *ErrBad（10071 号），got %T：%v", pat, err, err)
		}
	}
	// Valid forms that are easy to misjudge: a trailing `-` is literal, a leading `]` is literal, and `\-` is literal
	for _, pat := range []string{`[a-z-]`, `[]a]`, `[-]`, `[\]]`, `\]`, `\\`, `[^\]]`} {
		if _, err := Compile(pat); err != nil {
			t.Errorf("%q 该编得过：%v", pat, err)
		}
	}
}

// TestAnchors pins the two rules for `^` and `$`: they match only the start and end of the text, with no multiline flag.
func TestAnchors(t *testing.T) {
	both, err := Compile(`^ab$`)
	if err != nil {
		t.Fatal(err)
	}
	if !both.Match("ab") {
		t.Error(`^ab$ 该匹配得上 "ab"`)
	}
	if both.Match("xab") || both.Match("abx") {
		t.Error(`^ab$ 不该在中间匹配上`)
	}
	if both.Match("ab\ncd") {
		t.Error("没有多行标志：$ 只认文本末尾")
	}
	multi, err := Compile(`^\d+$`)
	if err != nil {
		t.Fatal(err)
	}
	if multi.Match("1\n2") {
		t.Error("^ 与 $ 都不认行边界：多行文本里的 1 与 2 不该被当成两个匹配")
	}
}

// TestGreedyAndOrder pins precedence: greediness, earlier `|` branches first, and non-overlapping matches from left to right.
func TestGreedyAndOrder(t *testing.T) {
	greedy, err := Compile(`a*`)
	if err != nil {
		t.Fatal(err)
	}
	if got := greedy.FindAll("aaabaa"); strings.Join(got, "|") != "aaa||aa" && strings.Join(got, "|") != "aaa|aa" {
		// The empty match is skipped under our rule, so only the two nonempty segments remain
		t.Errorf("`a*` 该取到 aaa 与 aa，got %q", greedy.FindAll("aaabaa"))
	}
	alt, err := Compile(`ab|a`)
	if err != nil {
		t.Fatal(err)
	}
	if got := alt.FindAll("ab"); strings.Join(got, "|") != "ab" {
		t.Errorf("`ab|a` 该取先写的那支 ab，got %q", got)
	}
	group, err := Compile(`(\w)(\w)`)
	if err != nil {
		t.Fatal(err)
	}
	if got := group.FindAll("abcd"); strings.Join(got, "|") != "ab|cd" {
		t.Errorf("不重叠、从左往右：got %q", got)
	}
}
