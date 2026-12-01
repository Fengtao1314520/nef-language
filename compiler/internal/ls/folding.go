// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// folding.go feeds the gutter's fold arrows: which lines collapse and which line stays visible.
// Code blocks reuse the ranges the outline already computed - one tree, not two - while comments
// go by line shape: two or more consecutive line comments, or a /* ... */ run. This looks only at
// the start of a line instead of re-lexing: a wrong arrow is cosmetic and cannot change what the
// program means.
package ls

import (
	"strings"
)

// FoldingRange is one collapsible run of lines (both ends included, 0-based); Kind tells the
// editor whether to treat it as a comment or an import block.
type FoldingRange struct {
	StartLine int    `json:"startLine"`
	EndLine   int    `json:"endLine"`
	Kind      string `json:"kind,omitempty"`
}

// The three FoldingRangeKind values of the protocol; this file uses the last two.
const (
	foldComment = "comment"
	foldImports = "imports"
)

// FoldingRanges returns every collapsible run in one file.
func FoldingRanges(path, text string) []FoldingRange {
	src := newChecked(path, text)
	var out []FoldingRange
	out = append(out, blockFolds(src.outline())...)
	out = append(out, src.commentFolds()...)
	out = append(out, src.importFold()...)
	return out
}

// blockFolds turns every outline entry into a fold: anything spanning two or more lines,
// children included, so the editor draws the arrows nested.
func blockFolds(syms []DocumentSymbol) []FoldingRange {
	var out []FoldingRange
	for _, s := range syms {
		if s.Range.End.Line > s.Range.Start.Line {
			out = append(out, FoldingRange{StartLine: s.Range.Start.Line, EndLine: s.Range.End.Line})
		}
		out = append(out, blockFolds(s.Children)...)
	}
	return out
}

// commentFolds 找两种注释形状：连着两行以上的行注释，以及跨行的块注释。
//
// en: commentFolds finds the two comment shapes: two or more consecutive line comments, and a
// block comment spanning lines.
func (s source) commentFolds() []FoldingRange {
	var out []FoldingRange
	run := -1
	for i, line := range s.lines {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "//") {
			if run < 0 {
				run = i
			}
			continue
		}
		if run >= 0 {
			if i-1 > run {
				out = append(out, FoldingRange{StartLine: run, EndLine: i - 1, Kind: foldComment})
			}
			run = -1
		}
		if strings.HasPrefix(t, "/*") && !strings.Contains(t, "*/") {
			for j := i + 1; j < len(s.lines); j++ {
				if strings.Contains(s.lines[j], "*/") {
					out = append(out, FoldingRange{StartLine: i, EndLine: j, Kind: foldComment})
					break
				}
			}
		}
	}
	if run >= 0 && len(s.lines)-1 > run {
		out = append(out, FoldingRange{StartLine: run, EndLine: len(s.lines) - 1, Kind: foldComment})
	}
	return out
}

// importFold 把开头那一串 import 合成一段折叠：文件读到一半想找引了谁，折掉正文只看这一串。
//
// en: importFold collapses the run of imports at the top: when a reader is halfway through a file
// and wants to know what it pulls in, the body folds away and that list stays.
func (s source) importFold() []FoldingRange {
	for _, f := range s.files() {
		if f.Path != s.path || len(f.Imports) < 2 {
			continue
		}
		first, last := f.Imports[0].Pos.Line-1, f.Imports[len(f.Imports)-1].Pos.Line-1
		if f.Imports[len(f.Imports)-1].PathPos.Line-1 > last {
			last = f.Imports[len(f.Imports)-1].PathPos.Line - 1
		}
		if last > first {
			return []FoldingRange{{StartLine: first, EndLine: last, Kind: foldImports}}
		}
	}
	return nil
}
