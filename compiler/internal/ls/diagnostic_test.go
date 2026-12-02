// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// diagnostic_test.go pins the conversion of "error message + line/column" into the editor's
// squiggle at that position.
//
// Two things easily confused: nf's column is a 1-based **byte** column (advance in
// internal/lexer/lexer.go adds one for each byte consumed), LSP's character is a 0-based
// **UTF-16** unit count, so as long as a line has had non-ASCII text or emoji, the two numbers
// differ; the other is that when an error points past the end of a line, a backwards-going
// squiggle must not be drawn.
package ls

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func onlyDiag(t *testing.T, path, text string) Diagnostic {
	t.Helper()
	got := Diagnostics(path, text)
	list := got[path]
	if len(list) != 1 {
		t.Fatalf("%s should have only one diagnostic, actually %d: %+v", path, len(list), list)
	}
	return list[0]
}

func wantRange(t *testing.T, d Diagnostic, line, from, to int) {
	t.Helper()
	if d.Range.Start.Line != line || d.Range.Start.Character != from || d.Range.End.Character != to {
		t.Errorf("squiggle position is wrong\nwant: line %d %d~%d\ngot: line %d %d~%d",
			line, from, to, d.Range.Start.Line, d.Range.Start.Character, d.Range.End.Character)
	}
}

// Name not found: the squiggle covers that name.
func TestCheckErrorUnderlinesTheName(t *testing.T) {
	const text = "method main(): int {\n    let n: int = tru\n    return n\n}\n"

	d := onlyDiag(t, "/p/p1.nf", text)
	if d.Message != "undefined name 'tru'" {
		t.Errorf("the error message is wrong: %s", d.Message)
	}
	// Source line 2, column 18 (1-based) is exactly the three letters of tru.
	wantRange(t, d, 1, 17, 20)
	if d.Severity != 1 {
		t.Errorf("the diagnostic severity should be 1 (error), got %d", d.Severity)
	}
	if d.Source != "nf" {
		t.Errorf("the source should be nf, got %q", d.Source)
	}
}

// When there is non-ASCII text and emoji earlier on the same line, the byte column must be converted to
// a UTF-16 column: three CJK ideographs each count as one position, while 😀 counts as two cells.
func TestByteColumnBecomesUTF16Column(t *testing.T) {
	const text = "method main(): int {\n    let s: string = \"甲乙😀丙\" + tru\n    return 0\n}\n"

	d := onlyDiag(t, "/p/p4.nf", text)
	if d.Message != "undefined name 'tru'" {
		t.Errorf("the error message is wrong: %s", d.Message)
	}
	wantRange(t, d, 1, 30, 33)
}

// The squiggle for a text literal must cover the quotes too: that token is "abc" five characters
// in the source.
func TestStringLiteralUnderlinesQuotes(t *testing.T) {
	const text = "method main(): int {\n    let n: int = \"abc\"\n    return n\n}\n"

	d := onlyDiag(t, "/p/p6.nf", text)
	if d.Message != "expected int, got string; types do not convert automatically" {
		t.Errorf("the error message is wrong: %s", d.Message)
	}
	wantRange(t, d, 1, 17, 22)
}

// With a missing closing parenthesis the diagnostic sits past end of line: step back one position to cover that line's last character, never draw on the next line.
func TestErrorPastEndOfLineClampsToLastChar(t *testing.T) {
	const text = "method main(): int {\n    let n: int = (1 + 2\n    return n\n}\n"

	d := onlyDiag(t, "/p/p2.nf", text)
	if d.Message != `expected ")", found newline` {
		t.Errorf("语法错的原文不对：%s", d.Message)
	}
	wantRange(t, d, 1, 22, 23)
}

// With a lexical error the whole token stream is unavailable, but this diagnostic must still be drawn rather than returning no answer at all.
func TestLexerErrorIsStillReported(t *testing.T) {
	const text = "method main(): int {\n    console.print(\"abc\n    return 0\n}\n"

	d := onlyDiag(t, "/p/p3.nf", text)
	if d.Message != "unterminated string literal" {
		t.Errorf("词法错的原文不对：%s", d.Message)
	}
	if d.Range.Start.Line != 1 {
		t.Errorf("词法错该画在第 2 行，得到第 %d 行", d.Range.Start.Line+1)
	}
	if d.Range.End.Character <= d.Range.Start.Character {
		t.Errorf("波浪线是空的：%+v", d.Range)
	}
}

func TestCleanProgramHasNoDiagnostics(t *testing.T) {
	const text = "method main(): int {\n    let xs: list<int> = [1, 2]\n    return length(xs)\n}\n"

	got := Diagnostics("/p/clean.nf", text)
	if len(got["/p/clean.nf"]) != 0 {
		t.Errorf("一份没毛病的程序不该有诊断：%+v", got["/p/clean.nf"])
	}
}

// When an import cannot be read, say which import failed to find its file, not just "undefined name".
func TestMissingImportFilePointsAtTheImport(t *testing.T) {
	const text = "import { half } from \"./gone.nf\"\n\nmethod main(): int {\n    return 0\n}\n"

	got := Diagnostics("/p/main.nf", text)
	var found *Diagnostic
	for i, d := range got["/p/main.nf"] {
		if d.Message == "cannot read file ./gone.nf" {
			found = &got["/p/main.nf"][i]
		}
	}
	if found == nil {
		t.Fatalf("missing diagnostic for the unreadable import: %+v", got["/p/main.nf"])
	}
	if found.Range.Start.Line != 0 || found.Range.Start.Character != 21 {
		t.Errorf("diagnostic should cover the import path, got %+v", found.Range)
	}
}

// An error inside an imported file must be returned per file so the editor can draw it on the correct tab.
func TestErrorsAreGroupedByFile(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, "main.nf")
	utilPath := filepath.Join(dir, "util.nf")
	write(t, mainPath, "import { half } from \"./util.nf\"\n\nmethod main(): int {\n    return half(6)\n}\n")
	write(t, utilPath, "export method half(x: int): int {\n    return x / 2 + nope\n}\n")

	entry := filepath.ToSlash(mainPath)
	other := filepath.ToSlash(utilPath)
	got := Diagnostics(entry, read(t, mainPath))

	if len(got[entry]) != 0 {
		t.Errorf("main.nf has no error but got a diagnostic: %+v", got[entry])
	}
	list := got[other]
	if len(list) != 1 {
		t.Fatalf("util.nf should have one diagnostic, got %d: %+v", len(list), list)
	}
	if list[0].Message != "undefined name 'nope'" {
		t.Errorf("diagnostic message is wrong: %s", list[0].Message)
	}
	if list[0].Range.Start.Line != 1 || list[0].Range.Start.Character != 19 {
		t.Errorf("diagnostic position is wrong: %+v", list[0].Range)
	}
	if len(got) != 2 {
		t.Errorf("expected diagnostics for exactly two files, got %d: %v", len(got), got)
	}
}

// The whole-module form `import greet from "libs/greet"` follows pkgload rules: that
// path is a directory or a container, not a .nf file. If the loader computes a different path it says "cannot read libs/greet
// file" while the CLI compiles fine - the two paths must agree.
func TestPackageImportFollowsTheLoaderRules(t *testing.T) {
	dir := t.TempDir()
	writeIn(t, dir, filepath.Join("libs", "greet", "nf.json"), `{"name":"greet","version":"1.0.0"}`)
	writeIn(t, dir, filepath.Join("libs", "greet", "greet.nf"),
		"export method twice(n: int): int {\n    return n * 2 + gone\n}\n")
	entry := filepath.ToSlash(filepath.Join(dir, "main.nf"))
	src := "import greet from \"libs/greet\"\n\nmethod main(): int {\n    return greet.twice(3)\n}\n"

	got := Diagnostics(entry, src)
	for _, d := range got[entry] {
		if strings.Contains(d.Message, "cannot read") {
			t.Errorf("package directory should not be reported as unreadable: %s", d.Message)
		}
	}
	var inside []Diagnostic
	for file, list := range got {
		if strings.HasSuffix(file, "greet.nf") {
			inside = list
		}
	}
	if len(inside) != 1 || inside[0].Message != "undefined name 'gone'" {
		t.Fatalf("error should be reported in libs/greet/greet.nf; got %+v", got)
	}
}

func writeIn(t *testing.T, dir, rel, text string) {
	t.Helper()
	full := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatalf("cannot create directory %s: %v", filepath.Dir(full), err)
	}
	write(t, full, text)
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatalf("cannot write %s: %v", path, err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("cannot read %s: %v", path, err)
	}
	return string(src)
}
