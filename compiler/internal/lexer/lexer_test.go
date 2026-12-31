// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lexer

import (
	"strings"
	"testing"
)

func kinds(toks []Tok) string {
	var b strings.Builder
	for _, tk := range toks {
		if tk.Kind == EOF {
			b.WriteString("eof")
			continue
		}
		b.WriteString(tk.Kind.String())
		b.WriteByte(':')
		b.WriteString(tk.Text)
		b.WriteByte(' ')
	}
	return strings.TrimSpace(b.String())
}

func TestLexBasics(t *testing.T) {
	got := kinds(mustLex(t, "let n:int = 3 + 4\n"))
	want := "name:let name:n op:: name:int op:= num:3 op:+ num:4 nl:\n eof"
	if got != want {
		t.Fatalf("token stream is wrong\ngot %s\nwant %s", got, want)
	}
}

func TestLiterals(t *testing.T) {
	for _, tc := range []struct {
		src  string
		want string
	}{
		{"1_000", "num:1_000 eof"},
		{"0xFF", "num:0xFF eof"},
		{"2.5", "num:2.5 eof"},
		{`"a\tb"`, "str:a\tb eof"},
		{`"a\r\nb"`, "str:a\r\nb eof"},
		{`'\r'`, "char:\r eof"},
		{"1e-6", "num:1e-6 eof"},
		{"1e9", "num:1e9 eof"},
		{"1.5E+3", "num:1.5E+3 eof"},
		{`'中'`, "char:中 eof"},
		{`"\u4e2d"`, "str:中 eof"},
		{"true false null", "name:true name:false name:null eof"},
	} {
		toks := mustLex(t, tc.src)
		if g := kinds(toks); g != tc.want {
			t.Errorf("%s → got %s, want %s", tc.src, g, tc.want)
		}
	}
}

func TestNumberFollowedByBareName(t *testing.T) {
	if _, err := Lex("let x:int = 123abc"); err == nil || !strings.Contains(err.Error(), "invalid identifier suffix on numeric literal") {
		t.Fatalf("123abc should error, got %v", err)
	}
	if _, err := Lex("let x:float = 1e"); err == nil || !strings.Contains(err.Error(), "expected exponent digits in float literal") {
		t.Fatalf("1e should error, got %v", err)
	}
	if _, err := Lex("let x:float = 1e+"); err == nil || !strings.Contains(err.Error(), "expected exponent digits in float literal") {
		t.Fatalf("1e+ should error, got %v", err)
	}
	toks := mustLex(t, "1e-6 1e9 1.5E+2")
	for i := 0; i < 3; i++ {
		if !toks[i].IsFloat {
			t.Fatalf("scientific literal %q should have IsFloat=true", toks[i].Text)
		}
	}
}

// This version has no octal: a 0-prefixed form followed by more digits is an error on the spot,
// it must not be quietly accepted as decimal.
func TestLeadingZeroNumberRejected(t *testing.T) {
	for _, src := range []string{"let n:int = 0644", "let n:int = 00", "let n:int = 0_644"} {
		if _, err := Lex(src); err == nil || !strings.Contains(err.Error(), "leading zero in integer literal") {
			t.Fatalf("%s should error, got %v", src, err)
		}
	}
	for _, src := range []string{"let n:int = 0", "let x:float = 0.5", "let n:int = 1_000", "let n:int = 0xFF"} {
		if _, err := Lex(src); err != nil {
			t.Fatalf("%s should not error, got %v", src, err)
		}
	}
}

// A 0x prefix at the very end of the source has no digit after it. Fuzzing found that the
// digit check used to read one byte past the end and panic instead of reporting an error.
func TestHexPrefixAtEndOfSource(t *testing.T) {
	for _, src := range []string{"0x", "0X", "let n:int = 0x"} {
		if _, err := Lex(src); err == nil || !strings.Contains(err.Error(), "expected hexadecimal digits after '0x'") {
			t.Fatalf("%q should report a missing hex digit, got %v", src, err)
		}
	}
}

func TestFloatFlag(t *testing.T) {
	toks := mustLex(t, "3 3.5")
	if toks[0].IsFloat || !toks[1].IsFloat {
		t.Fatalf("3 should not be float, 3.5 should be: %+v %+v", toks[0], toks[1])
	}
}

func TestDotIsMemberAccess(t *testing.T) {
	toks := mustLex(t, "a.b")
	if kinds(toks) != "name:a op:. name:b eof" {
		t.Fatalf("dot should be a separate token: %s", kinds(toks))
	}
}

func TestTrailingDotNotNumber(t *testing.T) {
	// `1.` is not part of the grammar, but the member name after the dot must not be swallowed into the number
	toks := mustLex(t, "1.")
	if kinds(toks) != "num:1 op:. eof" {
		t.Fatalf("got %s", kinds(toks))
	}
}

func TestComments(t *testing.T) {
	toks := mustLex(t, "// 一行\n1 /* 一块\n还在一块 */ 2")
	if kinds(toks) != "nl:\n num:1 num:2 eof" {
		t.Fatalf("comments were not consumed: %s", kinds(toks))
	}
	if _, err := Lex("/* 没完成"); err == nil || !strings.Contains(err.Error(), "unterminated block comment") {
		t.Fatalf("unterminated block comment should error, got %v", err)
	}
}

func TestBadEscape(t *testing.T) {
	if _, err := Lex(`"a\zb"`); err == nil || !strings.Contains(err.Error(), "unknown escape sequence") {
		t.Fatalf("invalid escape should error, got %v", err)
	}
}

func TestNonASCIIIdent(t *testing.T) {
	if _, err := Lex("变量 = 1"); err == nil || !strings.Contains(err.Error(), "non-ASCII character in identifier") {
		t.Fatalf("non-ASCII identifier should error, got %v", err)
	}
	if _, err := Lex("ab变量"); err == nil || !strings.Contains(err.Error(), "non-ASCII character in identifier") {
		t.Fatalf("non-ASCII character after an identifier should error, got %v", err)
	}
}

func TestUnterminatedString(t *testing.T) {
	if _, err := Lex("let s:string = \"没收尾\n"); err == nil {
		t.Fatal("unterminated string literal should error")
	}
}

func TestKeywordsAndReservedAreListed(t *testing.T) {
	for _, w := range []string{"let", "const", "method", "struct", "class", "interface", "enum", "type", "fn", "import", "export",
		"shared", "base", "this", "new", "return", "as", "is", "throw", "try", "catch", "finally", "if", "else", "while", "for",
		"in", "until", "switch", "default", "break", "continue", "true", "false", "null"} {
		if !Keywords[w] {
			t.Errorf("keyword table missing %s", w)
		}
	}
	// Once actual arguments all become read-only borrows, the `ref` token is retired: the keyword table drops from 36 to 35.
	if Keywords["ref"] {
		t.Errorf("ref is no longer a keyword: arguments are read-only borrows")
	}
	if len(Keywords) != 35 {
		t.Errorf("keyword count should be 35, got %d", len(Keywords))
	}
	for _, w := range []string{"boolean", "int", "float", "byte", "unicode", "string", "object",
		"list", "dict", "hashset", "Calendar", "length", "exit", "console", "text", "number", "math", "time",
		"file", "path", "environment", "regular_expression", "json", "Json", "Bytes", "bytes", "Socket", "Listener",
		"Response", "net", "http", "args", "Process", "process", "Thread", "thread",
		"ProcessResult", "HttpStream", "FileReader", "Channel", "channel"} {
		if !Reserved[w] {
			t.Errorf("reserved-name table missing %s", w)
		}
	}
	if len(Reserved) != 41 {
		t.Errorf("reserved-name count should be 41, got %d", len(Reserved))
	}
}

func TestCharMustBeOneCodepoint(t *testing.T) {
	if _, err := Lex("let u:unicode = 'ab'"); err == nil {
		t.Fatal("two characters in a char literal should error")
	}
	// Surrogate code points cannot occur in valid UTF-8 source and can only be produced by `int as unicode`, which the static check refuses
	if _, err := Lex("let u:unicode = ''"); err == nil {
		t.Fatal("empty char literal should error")
	}
}

func mustLex(t *testing.T, src string) []Tok {
	t.Helper()
	toks, err := Lex(src)
	if err != nil {
		t.Fatalf("lexing should not fail: %v", err)
	}
	return toks
}

// Recognizing one punctuation mark compares the remaining source against every operator in turn.
// Copying that tail into a string first makes the cost tokens × file length: a 3,000-line,
// 120,000-character program takes 2.9 seconds just to lex, versus 7.7 milliseconds without
// copying. Allocation counts are identical on every run, so they are the assertion, not elapsed time.
func TestLexAllocatesPerTokenNotPerFileLength(t *testing.T) {
	src := strings.Repeat("method m17():int { return 7 }\n", 200)
	toks := mustLex(t, src)
	allocs := testing.AllocsPerRun(10, func() { _, _ = Lex(src) })
	per := allocs / float64(len(toks))
	t.Logf("%d tokens, %d allocations, %.2f allocations per token", len(toks), int(allocs), per)
	if per > 6 {
		t.Errorf("%.2f allocations per token: the source tail was copied while matching operators", per)
	}
}

func TestLeadingBOMKeepsByteColumns(t *testing.T) {
	plain, err := LexFile("plain.nf", "let n:int = 3\n")
	if err != nil {
		t.Fatal(err)
	}
	bom, err := LexFile("bom.nf", "\ufefflet n:int = 3\n")
	if err != nil {
		t.Fatal(err)
	}
	if len(plain) != len(bom) {
		t.Fatalf("BOM changed the token count: %d vs %d", len(plain), len(bom))
	}
	for i := range plain {
		if plain[i].Kind != bom[i].Kind || plain[i].Text != bom[i].Text || plain[i].Line != bom[i].Line {
			t.Fatalf("token %d changed: %+v vs %+v", i, plain[i], bom[i])
		}
		wantCol := plain[i].Col
		if bom[i].Line == 1 {
			wantCol += 3 // the three BOM bytes stay in the byte column count
		}
		if bom[i].Col != wantCol {
			t.Fatalf("token %d column: got %d, want %d", i, bom[i].Col, wantCol)
		}
	}
	if bom[0].Col != 4 {
		t.Fatalf("first token after BOM must start at byte column 4, got %d", bom[0].Col)
	}
	only, err := LexFile("only.nf", "\ufeff")
	if err != nil || len(only) != 1 || only[0].Kind != EOF || only[0].Col != 4 {
		t.Fatalf("BOM-only source: tokens %+v, error %v", only, err)
	}
	if _, err := LexFile("middle.nf", "\ufefflet n=1\n\ufeff"); err == nil {
		t.Fatal("a BOM after the first line must still be rejected")
	}
}

func BenchmarkLexLarge(b *testing.B) {
	src := strings.Repeat("method m17():int { return 7 }\n", 3000)
	for i := 0; i < b.N; i++ {
		if _, err := Lex(src); err != nil {
			b.Fatal(err)
		}
	}
}
