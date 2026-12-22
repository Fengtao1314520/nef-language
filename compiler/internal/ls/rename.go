// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// rename.go is the rename request: every place the name under the cursor is written changes
// to the new name together. Which places count comes from the same collection as find-references
// (references.go); this file does three things: refuse what cannot be renamed, lay each site out
// as an edit the editor understands, and compile the result in memory first - nothing is handed
// over if it does not compile.
package ls

import (
	"fmt"
	"sort"
	"strings"

	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/parser"
	"neflang.org/nf/internal/pkgload"
)

// PrepareRename answers whether this name can be renamed: if it can, the range of the name
// under the cursor is returned for the editor's input box; if it cannot (standard library,
// built-in, unrecognised), nil.
func PrepareRename(path, text string, at Position) *Range {
	if _, _, _, ok := symbolUnderCursor(path, text, at); !ok {
		return nil
	}
	e, ok := edgeOf(text, at)
	if !ok {
		return nil
	}
	line := lineOf(text, at.Line)
	col := byteColOf(line, at.Character)
	to := col
	for to < len(line) && isNameByte(line[to]) {
		to++
	}
	if e.word >= to {
		return nil
	}
	return &Range{
		Start: Position{Line: at.Line, Character: utf16Len(line[:e.word])},
		End:   Position{Line: at.Line, Character: utf16Len(line[:to])},
	}
}

// Rename changes the name under the cursor to newName. When no edit can be handed over the
// second return value says why: an invalid name, one written in a read-only package container,
// or a result that does not compile. A program that already does not compile gets no after-check
// (there is no clean baseline to compare against); only the first two refusals apply.
func Rename(path, text string, at Position, newName string) (*WorkspaceEdit, string) {
	return renameWithWorkspace(path, text, at, newName, nil, nil)
}

func renameWithWorkspace(path, text string, at Position, newName string, overlay sourceOverlay, workspace map[string]string) (*WorkspaceEdit, string) {
	sym, prog, facts, ok := symbolUnderCursorWithOverlay(path, text, at, overlay)
	if !ok {
		return nil, "no source declaration for this name; rename refused"
	}
	if newName == sym.name {
		return &WorkspaceEdit{Changes: map[string][]TextEdit{}}, ""
	}
	if msg := checkNewName(newName); msg != "" {
		return nil, msg
	}
	sites, texts := collectWorkspaceSites(path, text, sym, prog, facts, true, overlay, workspace)
	if len(sites) == 0 {
		return nil, "this name has no declaration in source and cannot be renamed"
	}
	for _, site := range sites {
		if strings.Contains(site.file, ".nfpack/") {
			return nil, "this name is written in a package container, which is read-only: replace the package with a source directory and rename again"
		}
	}

	changes := map[string][]TextEdit{}
	for _, site := range sites {
		src, have := texts[site.file]
		if !have && overlay != nil {
			if mem, ok := overlay[normDocKey(site.file)]; ok {
				texts[site.file] = mem
				src = mem
				have = true
			}
		}
		if !have {
			s, ok := pkgload.New().ReadSource(site.file)
			if !ok {
				return nil, "cannot read " + site.file + "; nothing renamed"
			}
			texts[site.file] = s
			src = s
		}
		lines := splitLines(src)
		if site.line < 1 || site.line > len(lines) {
			continue
		}
		line := lines[site.line-1]
		if site.col < 1 || site.col-1 > len(line) {
			continue
		}
		start := utf16Len(line[:site.col-1])
		uri := uriFromPath(site.file)
		changes[uri] = append(changes[uri], TextEdit{
			Range: Range{
				Start: Position{Line: site.line - 1, Character: start},
				End:   Position{Line: site.line - 1, Character: start + utf16Len(site.name)},
			},
			NewText: newName,
		})
	}
	if msg := renameCompiles(prog, path, text, texts, sites, newName); msg != "" {
		return nil, msg
	}
	for _, edits := range changes {
		sort.Slice(edits, func(i, j int) bool {
			if edits[i].Range.Start.Line != edits[j].Range.Start.Line {
				return edits[i].Range.Start.Line < edits[j].Range.Start.Line
			}
			return edits[i].Range.Start.Character < edits[j].Range.Start.Character
		})
	}
	return &WorkspaceEdit{Changes: changes}, ""
}

// checkNewName rejects invalid new names: three gates for shape, keywords and built-in names. Duplicate names and code that
// checkNewName rejects an invalid new name at three gates: shape, keywords, built-in names.
// Clashes and other compile breakage are caught by the after-check, not by a second set of
// scope rules here.
func checkNewName(name string) string {
	if name == "" {
		return "new name is empty"
	}
	for i := 0; i < len(name); i++ {
		if !isNameByte(name[i]) || (i == 0 && name[i] >= '0' && name[i] <= '9') {
			return fmt.Sprintf("%s is not a valid name: use letters, digits, underscores and $; the first character cannot be a digit", name)
		}
	}
	if lexer.Keywords[name] {
		return name + " is a keyword and cannot be used as a name"
	}
	if lexer.Reserved[name] {
		return name + " is a built-in name and cannot be used as a name"
	}
	return ""
}

// renameCompiles applies the edits in memory and compiles again: if the program compiled
// before and does not after, nothing is handed over. Renaming an interface method already
// carries the implementing classes (the find-references family); this is the safety net - a
// missed site or a clashed name shows up here.
func renameCompiles(prog *check.Program, entry, text string, texts map[string]string, sites []refSite, newName string) string {
	if errs, _ := check.RunWithFacts(prog, false); len(errs) > 0 {
		return "" // the file already fails to compile: no clean baseline, so skip the post-rename check
	}
	edits := map[string][]refSite{}
	for _, site := range sites {
		edits[site.file] = append(edits[site.file], site)
	}
	next := &check.Program{
		Entry: prog.Entry, PkgRefs: prog.PkgRefs, PkgRoots: prog.PkgRoots,
		Facades: prog.Facades, PkgFacades: prog.PkgFacades,
	}
	for _, f := range prog.Files {
		src := texts[f.Path]
		if src == "" && f.Path != entry {
			s, ok := pkgload.New().ReadSource(f.Path)
			if !ok {
				return "cannot read " + f.Path + "; nothing renamed"
			}
			src = s
		}
		if f.Path == entry {
			src = text
		}
		list := edits[f.Path]
		if len(list) == 0 {
			next.Files = append(next.Files, f)
			continue
		}
		renamed := applySiteEdits(src, list, newName)
		toks, err := lexer.Lex(renamed)
		if err != nil {
			return "renaming to " + newName + " would not compile; nothing renamed"
		}
		nf, err := parser.Parse(f.Path, toks)
		if err != nil {
			return "renaming to " + newName + " would not compile; nothing renamed"
		}
		next.Files = append(next.Files, nf)
	}
	if errs, _ := check.RunWithFacts(next, false); len(errs) > 0 {
		return "renaming to " + newName + " would not compile: " + errs[0].Error()
	}
	return ""
}

// applySiteEdits replaces the name sites in one file with the new name: splicing back to
// front by byte offset keeps the earlier positions still.
func applySiteEdits(src string, sites []refSite, newName string) string {
	sort.Slice(sites, func(i, j int) bool {
		if sites[i].line != sites[j].line {
			return sites[i].line > sites[j].line
		}
		return sites[i].col > sites[j].col
	})
	for _, site := range sites {
		off := lineOffset(src, site.line-1) + site.col - 1
		if off < 0 || off+len(site.name) > len(src) {
			continue
		}
		src = src[:off] + newName + src[off+len(site.name):]
	}
	return src
}
