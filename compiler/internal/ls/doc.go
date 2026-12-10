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

// doc.go takes the comment written above a declaration and hands it to hover and the
// completion detail column. Comments carry no meaning in the language: the lexer discards both
// // and /* */ entirely, and the checker and backend never see them. All this needs is
// "the few lines a person wrote above this declaration", so the front end is not changed - that
// would make comments part of the language - and the text is re-read by line and column
// instead. The reading rule is the mainstream editor's: the block that sits directly above the
// declaration with no blank line between is its doc comment. All four forms are accepted - /**
// ... */, /* ... */, //, /// - with a leading * on each line and the surrounding markers
// stripped. Inside the block a line starting with `Example:` (or a legacy Chinese marker) begins
// a usage example; the earlier lines are the English description. The retired `en:` marker is
// tolerated but never displayed. Tags such as `@param` and `@return` have no meaning defined
// by the language, and a tool inventing one is more wrong than showing the text as written, so
// they are displayed verbatim. The hover layer adds the signature block and the horizontal
// rule; this file renders only the description, the error contract and the example.
package ls

import (
	"strings"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/pkgload"
)

// declPos finds which line of which file a node was written on. Only top-level things are
// recognised: functions, class/struct/interface/enum/type alias, and top-level
// let/const/shared. A method hangs on the class it belongs to, and the caller passes the method
// node itself in - it is reached while walking Object.Defs alongside the class.
func declPos(prog *check.Program, node any) (file string, at ast.Pos, ok bool) {
	if prog == nil || node == nil {
		return "", ast.Pos{}, false
	}
	for _, f := range prog.Files {
		for _, d := range f.Defs {
			if sameNode(d, node) {
				return f.Path, d.Where(), true
			}
			if o, isObj := d.(*ast.Object); isObj {
				for _, m := range o.Methods {
					if sameNode(m, node) {
						return f.Path, m.Where(), true
					}
				}
				for _, fl := range o.Fields {
					if sameNode(fl, node) {
						return f.Path, fl.Pos, true
					}
				}
			}
			if i, isIface := d.(*ast.Interface); isIface {
				for _, m := range i.Methods {
					if sameNode(m, node) {
						return f.Path, m.Where(), true
					}
				}
			}
		}
		for _, s := range f.Stmts {
			if dd, isDecl := s.(*ast.Decl); isDecl && sameNode(dd, node) {
				return f.Path, dd.Where(), true
			}
		}
	}
	return "", ast.Pos{}, false
}

// sameNode compares node pointers: within one syntax tree, the same node is the same thing.
func sameNode(node, want any) bool {
	return node != nil && node == want
}

// docAbove returns the comment written above line `line` (1-based), or an empty string when
// there is none.
func docAbove(lines []string, line int) string {
	i := line - 2 // line is the 1-based declaration line; subtract one for 0-based, then one more for the comment above
	if i < 0 {
		return ""
	}
	if strings.TrimSpace(lines[i]) == "" {
		return "" // a blank line intervenes: that block belongs to something else, or is a stray note
	}
	var out []string
	if strings.HasSuffix(strings.TrimSpace(lines[i]), "*/") {
		start := i
		for start >= 0 && !strings.Contains(lines[start], "/*") {
			start--
		}
		if start < 0 {
			return ""
		}
		out = append(out, cleanDoc(lines[start:i+1])...)
		i = start - 1
	}
	for i >= 0 {
		t := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(t, "//") {
			break
		}
		out = append([]string{strings.TrimSpace(strings.TrimPrefix(t, "//"))}, out...)
		i--
	}
	return strings.Join(trimBlankEdges(out), "\n")
}

// cleanDoc removes the shell of a block comment: the opening /* and closing */, plus a
// leading * on every line.
func cleanDoc(block []string) []string {
	out := make([]string, 0, len(block))
	for _, l := range block {
		l = strings.TrimSpace(l)
		l = strings.TrimPrefix(l, "/*")
		l = strings.TrimSuffix(l, "*/")
		l = strings.TrimSpace(l)
		l = strings.TrimPrefix(l, "*")
		out = append(out, strings.TrimSpace(l))
	}
	return out
}

func trimBlankEdges(in []string) []string {
	out := in
	for len(out) > 0 && strings.TrimSpace(out[0]) == "" {
		out = out[1:]
	}
	for len(out) > 0 && strings.TrimSpace(out[len(out)-1]) == "" {
		out = out[:len(out)-1]
	}
	return out
}

// docFor asks what comment is written above this node. The kinds with nothing to find
// (locals, parameters, built-in actions) return an empty string. What comes back is laid-out
// markdown: an English description and an example in a fence (see renderDoc).
func docFor(prog *check.Program, entry, text string, node any) string {
	file, at, ok := declPos(prog, node)
	if !ok {
		return ""
	}
	lines := fileLines(prog, entry, text, file)
	if lines == nil || at.Line < 1 || at.Line > len(lines)+1 {
		return ""
	}
	return renderDoc(docAbove(lines, at.Line))
}

// The example marker recognised inside a comment (an editor convention, not part of the language):
//
//	// Records a step; a passed case prints nothing.
//	// Example:
//	// run.step("open login")
//
// The retired `en:` marker and the legacy Chinese example marker are accepted in old sources,
// but no prefix reaches the screen: only the description and one example inside an nf fence.
const (
	markEn  = "en:"
	markEg  = "例："
	markEg2 = "例:"
	markEg3 = "example:"
)

// docParts splits one comment into a description and an example. Plain lines before the
// example marker are the description; lines after it keep their indentation as code. A retired
// `en:` marker is stripped and its text joins the description, so older comments still render.
// Doc tags such as `@param` and `@return` are kept on their own lines so hover can show them
// one per line instead of collapsing the whole block into one paragraph.
func docParts(block string) (desc, eg string) {
	var bDesc, bEg []string
	inExample := false
	for _, l := range strings.Split(block, "\n") {
		t := strings.TrimSpace(l)
		if hasPrefixFold(t, markEn) {
			rest := strings.TrimSpace(t[len(markEn):])
			if rest != "" && !inExample {
				bDesc = append(bDesc, rest)
			}
			continue
		}
		if strings.HasPrefix(t, markEg) || strings.HasPrefix(t, markEg2) || hasPrefixFold(t, markEg3) {
			inExample = true
			bEg = append(bEg, trimExampleMark(t))
			continue
		}
		if inExample {
			bEg = append(bEg, l)
			continue
		}
		if isDocTag(t) {
			if len(bDesc) > 0 && bDesc[len(bDesc)-1] != "" && !isDocTag(bDesc[len(bDesc)-1]) {
				bDesc = append(bDesc, "")
			}
			bDesc = append(bDesc, t)
			continue
		}
		bDesc = append(bDesc, t)
	}
	return joinEdge(bDesc), joinEdge(bEg)
}

// isDocTag reports whether a trimmed comment line starts a documentation tag.
func isDocTag(t string) bool {
	if !strings.HasPrefix(t, "@") {
		return false
	}
	rest := strings.TrimSpace(t[1:])
	if rest == "" {
		return false
	}
	name := rest
	if i := strings.IndexAny(rest, " \t"); i >= 0 {
		name = rest[:i]
	}
	switch name {
	case "param", "return", "returns", "throws", "throw", "example", "deprecated", "see", "author", "version":
		return true
	}
	return false
}

// trimExampleMark removes the example marker prefix while keeping any code that may follow it on the
// same line.
func trimExampleMark(t string) string {
	for _, m := range []string{markEg, markEg2, markEg3} {
		if len(t) >= len(m) && strings.EqualFold(t[:len(m)], m) {
			return strings.TrimSpace(t[len(m):])
		}
	}
	return t
}

func hasPrefixFold(s, prefix string) bool {
	return len(s) >= len(prefix) && strings.EqualFold(s[:len(prefix)], prefix)
}

func joinEdge(in []string) string {
	return strings.Join(trimBlankEdges(in), "\n")
}

// renderDoc lays out the English body of a hover card: the description, then the example as
// its own nf fence. The hover layer adds the signature block and the horizontal rule, and the
// check package's own bodies already carry their Throws contract. If both parts are empty it
// returns an empty string - the screen keeps just the signature rather than manufacturing prose.
// Doc tags are rendered as separate Markdown lines so the editor does not fold them into one
// paragraph.
func renderDoc(block string) string {
	desc, eg := docParts(block)
	var parts []string
	if desc != "" {
		parts = append(parts, renderDocDesc(desc))
	}
	if eg != "" {
		parts = append(parts, "**Example**\n\n```nf\n"+strings.TrimRight(eg, "\n")+"\n```")
	}
	return strings.Join(parts, "\n\n")
}

// renderDocDesc keeps doc tags on their own Markdown lines and bolds the tag name
// so it stands out, similar to how TypeScript renders @param and @returns.
func renderDocDesc(desc string) string {
	lines := strings.Split(desc, "\n")
	for i, l := range lines {
		if isDocTag(l) {
			// Split "@param name description" into "**@param** name description".
			rest := strings.TrimSpace(l[1:])
			if j := strings.IndexAny(rest, " \t"); j >= 0 {
				tag := l[:j+1]
				after := strings.TrimSpace(l[j+1:])
				lines[i] = "**" + tag + "** " + after + "  "
			} else {
				lines[i] = "**" + l + "**  "
			}
		}
	}
	return strings.Join(lines, "\n")
}

// fileLines returns the lines of a file: the one in hand uses the text the editor pushed,
// other names are read from disk (the files behind `import` are on disk anyway, and the check
// runs over the same content).
func fileLines(prog *check.Program, entry, text, path string) []string {
	if path == entry {
		return splitLines(text)
	}
	for _, f := range prog.Files {
		if f.Path != path {
			continue
		}
		src, ok := pkgload.New().ReadSource(path)
		if !ok {
			return nil
		}
		return splitLines(src)
	}
	return nil
}
