// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// definition.go is the "go to definition" answer: the editor rests the cursor on a name and
// asks where that name is defined. The ways of recognising a name are shared with hover (a call
// site, the member after a dot, the declaration a name binds to, a type name in this file, an
// imported name); the only difference is that hover returns text while this returns a position.
package ls

import (
	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
)

// Location is the protocol's answer: which file, and from which line and column to which.
type Location struct {
	URI   string `json:"uri"`
	Range Range  `json:"range"`
}

// Definition returns where the name under the cursor is defined. When it cannot tell, it
// returns nothing - the standard-library actions, the built-in types and the group names are
// not written on a line of source, so there is nothing to point at.
func Definition(path, text string, at Position) []Location {
	e, ok := edgeOf(text, at)
	if !ok {
		return nil
	}
	lines := splitLines(text)
	line := lines[at.Line]
	col := byteColOf(line, at.Character)
	to := col
	for to < len(line) && isNameByte(line[to]) {
		to++
	}
	name := line[e.word:to]
	if name == "" {
		return nil
	}
	prog, facts := inspect(path, text)
	if facts == nil {
		return nil
	}
	ln, bc := at.Line+1, e.word+1
	var recvT check.Type
	if e.dot >= 0 && e.recv != "" {
		recvT = receiverType(facts, ln, e.recvCol+1, e.recv)
	}
	var node any
	if sig, n, _ := callHover(facts, recvT, ln, bc, name); sig != "" {
		node = n
	}
	if node == nil && e.dot >= 0 {
		if sig, n, _ := memberHover(path, facts, ln, e.recvCol+1, e.recv, name); sig != "" {
			node = n
		}
	}
	if node == nil && e.dot >= 0 && (recvT.Kind == check.Enum || recvT.Kind == check.TaggedEnum) {
		wantEnum := check.SealedName(recvT.Name)
		if i := len(wantEnum); i > 0 {
			for k := 0; k < len(wantEnum); k++ {
				if wantEnum[k] == '<' {
					wantEnum = wantEnum[:k]
					break
				}
			}
		}
		for _, f := range prog.Files {
			for _, d := range f.Defs {
				en, ok := d.(*ast.Enum)
				if !ok || en.NameText != wantEnum {
					continue
				}
				for _, m := range en.Members {
					if m.NameText == name {
						return []Location{{
							URI: uriFromPath(f.Path),
							Range: Range{
								Start: Position{Line: m.Pos.Line - 1, Character: 0},
								End:   Position{Line: m.Pos.Line - 1, Character: 0},
							},
						}}
					}
				}
			}
		}
	}
	if node == nil {
		if b, isOk := bindAt(facts, ln, bc); isOk {
			node = b.Decl
		}
	}
	if node == nil {
		for key := range facts.Declared {
			if check.SealedName(key) == name {
				node = declNode(prog, name)
				break
			}
		}
	}
	if node == nil {
		for key, nm := range facts.Imported {
			if file, local, isOk := splitNameKey(key); isOk && local == name && file == path {
				node = nm.Decl
			}
		}
	}
	if node == nil {
		return nil
	}
	file, start, found := locate(prog, node)
	if !found {
		return nil
	}
	// The range lands at the start of the definition line: the position the node carries is its
	// own keyword (`method`, `let`, `class`), and which column the name is at on that line can
	// only be known by reading the line's text, which is not available for definitions in a
	// package. "Go to that line" is enough; column 0 suffices. Protocol lines and columns are
	// 0-based; the language's are 1-based.
	return []Location{{
		URI: uriFromPath(file),
		Range: Range{
			Start: Position{Line: start.Line - 1, Character: 0},
			End:   Position{Line: start.Line - 1, Character: 0},
		},
	}}
}

// locate finds which file holds that node and where: it compares pointers through the files
// this compile touched, counting a top-level definition, the fields and methods on it and a
// method's parameters. A node carries its own position but a position does not say which file it
// came from, so this step cannot be skipped - a definition in a package and one in the project
// are two different files in this run.
func locate(prog *check.Program, node any) (string, ast.Pos, bool) {
	if prog == nil {
		return "", ast.Pos{}, false
	}
	for _, f := range prog.Files {
		for _, d := range f.Defs {
			if p, ok := matchDef(d, node); ok {
				return f.Path, p, true
			}
		}
	}
	return "", ast.Pos{}, false
}

// matchDef compares one top-level definition: the definition itself, the fields and methods
// on it, and a method's parameters can all be the node hover pointed at. Enum members are values
// rather than pointers, so the name-by-name step happens at the call site; here only the pointer
// kinds are compared.
func matchDef(d ast.Def, node any) (ast.Pos, bool) {
	if d == node {
		return d.Where(), true
	}
	switch x := d.(type) {
	case *ast.Func:
		for _, p := range x.Params {
			if p == node {
				return p.Where(), true
			}
		}
	case *ast.Object:
		for _, fl := range x.Fields {
			if fl == node {
				return fl.Where(), true
			}
		}
		for _, m := range x.Methods {
			if p, ok := matchDef(m, node); ok {
				return p, true
			}
		}
	case *ast.Interface:
		for _, fl := range x.Fields {
			if fl == node {
				return fl.Where(), true
			}
		}
		for _, m := range x.Methods {
			if p, ok := matchDef(m, node); ok {
				return p, true
			}
		}
	}
	return ast.Pos{}, false
}
