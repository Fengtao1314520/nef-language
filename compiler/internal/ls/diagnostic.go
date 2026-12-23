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

// diagnostic.go turns the front end's line-and-column errors into squiggles an editor can
// draw. The whole craft is two conversions: nf columns are 1-based byte columns (advance in
// internal/lexer/lexer.go adds one per byte) while LSP columns count 0-based UTF-16 units, so
// any line containing Chinese has to be converted or every squiggle shifts right; and errors
// often land past the end of the line ("expected ), saw end of line" points at the newline), in
// which case the position steps back one character to cover the last real character - otherwise
// a zero-width squiggle is drawn and nothing is visible on screen. Every file that took part in
// the check carries its own text lines and token widths: when the error is on the import side,
// using the current file's lines to convert another file's column draws the squiggle in the
// wrong place.
package ls

import (
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/lower"
	"neflang.org/nf/internal/parser"
	"neflang.org/nf/internal/pkgload"
)

// sourceOverlay maps normDocKey(path) -> unsaved editor text.
type sourceOverlay map[string]string

// normDocKey normalizes a file path to a canonical slash-separated key with a lowercased
// Windows drive letter so dependency graphs, overlays, and import sets match consistently.
func normDocKey(p string) string {
	p = filepath.ToSlash(filepath.Clean(p))
	if len(p) >= 2 && p[1] == ':' {
		p = strings.ToLower(p[:1]) + p[1:]
	}
	return p
}

// unit is one file taking part in this check pass, carrying its own text lines and token
// widths.
type unit struct {
	lines  []string
	widths map[[2]int]int
}

// at converts one 1-based, byte-counted line/column error into a diagnostic.
func (u *unit) at(line, col int, msg string) Diagnostic {
	if line < 1 {
		line = 1
	}
	if line > len(u.lines) {
		line = len(u.lines)
	}
	text := u.lines[line-1]

	byteCol := col - 1
	if byteCol < 0 {
		byteCol = 0
	}
	if byteCol > len(text) {
		byteCol = len(text)
	}
	width := u.widths[[2]int{line, col}]
	if width < 0 {
		width = 0
	}
	if byteCol+width > len(text) {
		width = len(text) - byteCol
	}
	start := utf16Len(text[:byteCol])
	end := utf16Len(text[:byteCol+width])
	if end != start {
		return diag(line-1, start, end, msg)
	}
	// Zero-width spans (past end of line, or at EOF) step back one position to cover the last character on the line.
	if byteCol == 0 {
		return diag(line-1, 0, utf16Len(text), msg)
	}
	prev := prevRuneStart(text, byteCol)
	return diag(line-1, utf16Len(text[:prev]), start, msg)
}

func diag(line, from, to int, msg string) Diagnostic {
	return Diagnostic{
		Range:    Range{Start: Position{Line: line, Character: from}, End: Position{Line: line, Character: to}},
		Severity: SeverityError,
		Message:  msg,
		Source:   "nf",
	}
}

// relatedInfo turns one checker secondary position into LSP relatedInformation. The named
// file's own lines and token widths drive the UTF-16 conversion, so a handover recorded in an
// imported file gets the same accurate squiggle a primary error there would get.
func relatedInfo(fe *front, r check.RelatedInfo) (DiagnosticRelatedInformation, bool) {
	u, ok := fe.units[r.File]
	if !ok {
		return DiagnosticRelatedInformation{}, false
	}
	d := u.at(r.Line, r.Col, r.Msg)
	return DiagnosticRelatedInformation{
		Location: Location{URI: uriFromPath(r.File), Range: d.Range},
		Message:  r.Msg,
	}, true
}

// Diagnostics runs lexer, parser and static check over the text held in memory and returns
// diagnostics grouped by file. The current file is not read from disk; only the files `import`
// points at are, and one that cannot be read is noted on that import line. Every file that took
// part gets a key in the returned table, even a clean one, so the editor can erase last round's
// squiggles.
func Diagnostics(path, text string) map[string][]Diagnostic {
	diags, _, _ := diagnosticsWithOverlay(path, text, nil)
	return diags
}

// diagnosticsWithOverlay runs Diagnostics using in-memory overlay texts for open imported files,
// also returning the normalized keys of every encountered import and whether lex/parse failed early.
func diagnosticsWithOverlay(path, text string, overlay sourceOverlay) (map[string][]Diagnostic, map[string]struct{}, bool) {
	fe := frontEndWithOverlay(path, text, overlay)
	out := map[string][]Diagnostic{path: {}}
	if fe.early != nil {
		out[path] = []Diagnostic{*fe.early}
		return out, fe.imported, true
	}
	checkErrs := fe.checkErrs
	for _, e := range checkErrs {
		file := e.File
		u, ok := fe.units[file]
		if !ok {
			file, u = path, fe.entry
		}
		d := u.at(e.Line, e.Col, e.Msg)
		for _, r := range e.Related {
			if info, ok := relatedInfo(fe, r); ok {
				d.RelatedInformation = append(d.RelatedInformation, info)
			}
		}
		out[file] = append(out[file], d)
	}
	// A check may pass and still be rejected by lowering (for example, mismatched standard-library lists). Those rejections now carry line and column,
	// so the editor can point at the place; when checking has already reported an error, lower's cascading errors are not added.
	if fe.facts != nil {
		for _, w := range fe.facts.Warnings {
			file := w.File
			u, ok := fe.units[file]
			if !ok {
				file, u = path, fe.entry
			}
			d := u.at(w.Line, w.Col, w.Msg)
			d.Severity = SeverityWarning
			out[file] = append(out[file], d)
		}
	}
	if len(checkErrs) == 0 {
		for file, ds := range lowerDiags(fe) {
			out[file] = append(out[file], ds...)
		}
	}
	for _, m := range fe.missing {
		out[path] = append(out[path], fe.entry.at(m.line, m.col, m.msg))
	}
	for p := range fe.units {
		if _, ok := out[p]; !ok {
			out[p] = []Diagnostic{}
		}
	}
	return out, fe.imported, false
}

// lowerDiags runs lowering once and turns its positioned refusals into squiggles. The caller
// skips this when checking already failed - lowering a broken program only produces cascading
// errors. Whole-program errors with no position go to line one of the entry file, and Source
// says nf-lower so the editor can tell a backend gap from a language-rule mistake.
func lowerDiags(fe *front) map[string][]Diagnostic {
	out := map[string][]Diagnostic{}
	if fe.facts == nil {
		return out
	}
	_, err := lower.Run(fe.prog, fe.facts)
	var les lower.Errors
	if !errors.As(err, &les) {
		return out
	}
	for _, e := range les {
		file, u := e.File, fe.units[e.File]
		if u == nil {
			file, u = fe.prog.Entry, fe.entry
		}
		line, col := e.Line, e.Col
		if line <= 0 {
			line, col = 1, 1
		}
		d := u.at(line, col, e.Msg)
		d.Source = "nf-lower"
		out[file] = append(out[file], d)
	}
	return out
}

// front is the result of lexing and parsing one text, plus the files that took part in this
// pass. A non-empty early means the first two steps already failed: there is no program to
// check then, and the only squiggle is that one.
type front struct {
	prog      *check.Program
	facts     *check.Facts
	checkErrs []check.Error
	units     map[string]*unit
	entry     *unit
	missing   []plain
	early     *Diagnostic
	imported  map[string]struct{} // normDocKey of every local or package-facade import encountered
}

// frontEnd is the single load shared by squiggles, completion and hover: all three want the
// same text and the same import resolution, and writing it three times would drift.
func frontEnd(path, text string) *front {
	return frontEndWithOverlay(path, text, nil)
}

func frontEndWithOverlay(path, text string, overlay sourceOverlay) *front {
	entry := &unit{lines: splitLines(text)}
	fe := &front{
		units:    map[string]*unit{path: entry},
		entry:    entry,
		imported: map[string]struct{}{},
	}
	toks, err := lexer.Lex(text)
	if err != nil {
		d := entry.at(errPos(err), errCol(err), errText(err))
		fe.early = &d
		return fe
	}
	entry.widths = tokenWidths(entry.lines, toks)
	f, err := parser.Parse(path, toks)
	if err != nil {
		d := entry.at(errPos(err), errCol(err), errText(err))
		fe.early = &d
		return fe
	}
	fe.prog = &check.Program{Entry: path, Files: []*ast.File{f}}
	fe.missing = loadImports(fe.prog, fe.units, map[string]bool{normDocKey(path): true}, fe.imported, pkgload.New(), f, "", overlay)
	// The fact table is kept for lowering's own decision: Diagnostics runs lower only when checking has fully passed.
	fe.checkErrs, fe.facts = check.RunWithFacts(fe.prog, true)
	return fe
}

// inspect runs the front end and keeps the fact table: completion and hover ask "what did the checker compute?", not "where are the errors?".
// inspect runs the front end and keeps the resulting tables: completion and hover ask "what
// did the checker compute", not "where did it error". It returns nil when lexing or parsing
// fails - a half-written statement never gives the checker a chance to work out the type left
// of the dot.
func inspect(path, text string) (*check.Program, *check.Facts) {
	fe := frontEnd(path, text)
	if fe.early != nil {
		return nil, nil
	}
	return fe.prog, fe.facts
}

type plain struct {
	line, col int
	msg       string
}

// loadImports recursively reads the files import points at, together with their own
// imports. A file that cannot be read (missing, or failing lex or parse) is noted on that
// import line only and does not block the other files: creating a new file before writing it is
// the most common case, and what is wanted then is one hint, not a screen full of "no such name
// xxx". root is the package root this file belongs to (empty for the project's own files), and
// whole-module imports are resolved by pk.
func loadImports(prog *check.Program, units map[string]*unit, seen map[string]bool, imported map[string]struct{}, pk *pkgload.Loader, f *ast.File, root string, overlay sourceOverlay) []plain {
	var missing []plain
	if prog.PkgRefs == nil {
		prog.PkgRefs = map[string]string{}
	}
	if prog.PkgRoots == nil {
		prog.PkgRoots = map[string]string{}
	}
	for _, imp := range f.Imports {
		if imp.Package != "" {
			newRoot, facade, err := pk.Resolve(prog, f.Path, imp.Path, root)
			if err != nil {
				missing = append(missing, plain{line: imp.PathPos.Line, col: imp.PathPos.Col, msg: err.Error()})
				continue
			}
			fKey := normDocKey(facade)
			imported[fKey] = struct{}{}
			if seen[fKey] {
				continue
			}
			if g, u, ok := parseFile(pk, facade, overlay); ok {
				g.Path = facade
				seen[fKey] = true
				prog.PkgRoots[facade] = newRoot
				units[facade] = u
				prog.Files = append(prog.Files, g)
				missing = append(missing, loadImports(prog, units, seen, imported, pk, g, newRoot, overlay)...)
			} else {
				seen[fKey] = true
			}
			continue
		}
		// This statement is not looked up on disk: a path that does not start with ./ or ../ is explained by the checker,
		// and adding a "cannot read" here would only cover up that more useful message.
		if !check.IsLocalImportPath(imp.Path) {
			continue
		}
		target := check.ResolveImportPath(f.Path, imp.Path)
		tKey := normDocKey(target)
		// Record the dependency edge before parseFile so syntax errors in an open imported file
		// still keep the reverse dependency subscription alive for recovery.
		imported[tKey] = struct{}{}
		if seen[tKey] {
			continue
		}
		seen[tKey] = true
		bad := plain{line: imp.PathPos.Line, col: imp.PathPos.Col, msg: "cannot read file " + imp.Path}

		g, u, ok := parseFile(pk, target, overlay)
		if !ok {
			missing = append(missing, bad)
			continue
		}
		// Only a file inside the same package belongs to it; files outside the package must not be registered as package files,
		// otherwise "a file in a package may import only files in the same package" cannot be drawn in the editor.
		next := root
		if root != "" && !strings.HasPrefix(target, root+"/") {
			next = ""
		}
		if next != "" {
			prog.PkgRoots[target] = next
		}
		units[target] = u
		prog.Files = append(prog.Files, g)
		missing = append(missing, loadImports(prog, units, seen, imported, pk, g, next, overlay)...)
	}
	return missing
}

// parseFile reads one source file and runs lex and parse. When overlay contains an open
// in-memory copy for path, it is always used and never falls back to disk even on syntax error.
func parseFile(pk *pkgload.Loader, path string, overlay sourceOverlay) (*ast.File, *unit, bool) {
	var src string
	if overlay != nil {
		if mem, ok := overlay[normDocKey(path)]; ok {
			src = mem
		} else if disk, ok := pk.ReadSource(path); ok {
			src = disk
		} else {
			return nil, nil, false
		}
	} else {
		disk, ok := pk.ReadSource(path)
		if !ok {
			return nil, nil, false
		}
		src = disk
	}
	toks, lerr := lexer.Lex(src)
	if lerr != nil {
		return nil, nil, false
	}
	g, perr := parser.Parse(path, toks)
	if perr != nil {
		return nil, nil, false
	}
	lines := splitLines(src)
	return g, &unit{lines: lines, widths: tokenWidths(lines, toks)}, true
}

// tokenWidths records how many bytes each token occupies in the source. Text and character literals hold decoded content in Text,
// tokenWidths records how many bytes each token occupies in the source. The Text of a
// string and of a character literal is the decoded content, whose length differs from the
// source form, so those two kinds are re-counted against the source including the quotes.
func tokenWidths(lines []string, toks []lexer.Tok) map[[2]int]int {
	w := map[[2]int]int{}
	for _, t := range toks {
		switch t.Kind {
		case lexer.NL, lexer.EOF:
			w[[2]int{t.Line, t.Col}] = 0
		case lexer.Num:
			w[[2]int{t.Line, t.Col}] = len(t.Digits)
		case lexer.Str, lexer.Char:
			w[[2]int{t.Line, t.Col}] = quotedLen(lineAt(lines, t.Line), t.Col-1)
		default:
			w[[2]int{t.Line, t.Col}] = len(t.Text)
		}
	}
	return w
}

// quotedLen counts from byte `from` of line (which should be a quote) to the matching
// quote, counting both ends; if no match is found it counts to the end of the line.
func quotedLen(line string, from int) int {
	if from < 0 || from >= len(line) {
		return 0
	}
	quote := line[from]
	for i := from + 1; i < len(line); i++ {
		if line[i] == '\\' {
			i++
			continue
		}
		if line[i] == quote {
			return i - from + 1
		}
	}
	return len(line) - from
}

func lineAt(lines []string, line int) string {
	if line < 1 || line > len(lines) {
		return ""
	}
	return lines[line-1]
}

// splitLines splits the way the lexer does: a line feed ends a line and the trailing \r
// does not count into the column.
func splitLines(text string) []string {
	var out []string
	for {
		i := indexByte(text, '\n')
		if i < 0 {
			return append(out, trimCR(text))
		}
		out = append(out, trimCR(text[:i]))
		text = text[i+1:]
	}
}

func trimCR(s string) string {
	for len(s) > 0 && s[len(s)-1] == '\r' {
		s = s[:len(s)-1]
	}
	return s
}

func indexByte(s string, c byte) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			return i
		}
	}
	return -1
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		n += len(utf16.Encode([]rune{r}))
	}
	return n
}

// prevRuneStart returns the starting byte of the character before pos, where pos is a
// 0-based byte offset greater than 0.
func prevRuneStart(s string, pos int) int {
	_, size := utf8.DecodeLastRuneInString(s[:pos])
	return pos - size
}

// errPos, errCol and errText take the line, column and original text from lexical and syntax errors;
// errPos, errCol and errText pull line, column and the original text out of the two kinds
// of lexer and parser errors; when they cannot, the fallback is line 1 column 1 with the error
// object's message as the reported text.
func errPos(err error) int {
	var le *lexer.Error
	if errors.As(err, &le) {
		return le.Line
	}
	var pe *parser.Error
	if errors.As(err, &pe) {
		return pe.Line
	}
	return 1
}

func errCol(err error) int {
	var le *lexer.Error
	if errors.As(err, &le) {
		return le.Col
	}
	var pe *parser.Error
	if errors.As(err, &pe) {
		return pe.Col
	}
	return 1
}

func errText(err error) string {
	var le *lexer.Error
	if errors.As(err, &le) {
		return le.Msg
	}
	var pe *parser.Error
	if errors.As(err, &pe) {
		return pe.Msg
	}
	return err.Error()
}
