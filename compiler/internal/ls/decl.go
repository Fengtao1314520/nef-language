// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// decl.go is the other door for the tooling side: given only a name, find where it was written
// and the comment above it. The editor's hover comes in by cursor position (complete.go); the
// debug adapter holds a name and the file it lives in - the variables view, hover-while-paused and
// watch expressions all look like that. Both doors read the same books: the parsed program and the
// checker's tables.
package ls

import (
	"os"

	"neflang.org/nf/internal/ast"
)

// DocForName returns the comment written above where that name was declared, laid out as the
// three sections (Chinese, English, example). The path is the file the debug adapter names: it reads
// what is on disk, the source the running artifact was built from. A name it cannot find, a file it
// cannot read, or a declaration with nothing above it all give an empty string.
func DocForName(path, name string) string {
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	text := string(data)
	s := newChecked(path, text)
	if s.facts == nil {
		return ""
	}
	node := s.declNamed(name)
	if node == nil {
		return ""
	}
	file, at, ok := declPos(s.prog, node)
	if !ok {
		return ""
	}
	lines := fileLines(s.prog, path, text, file)
	if lines == nil || at.Line < 1 || at.Line > len(lines)+1 {
		return ""
	}
	return renderDoc(docAbove(lines, at.Line))
}

// declNamed asks the checker's bindings first (locals, parameters and fields are recorded
// there), then the top-level definitions and the members on them.
func (s source) declNamed(name string) any {
	for n, b := range s.facts.Binds {
		if n.Text != name {
			continue
		}
		if b.Param != nil {
			return b.Param
		}
		if b.Decl != nil {
			return b.Decl
		}
	}
	for _, f := range s.files() {
		for _, d := range f.Defs {
			if d.Name() == name {
				return d
			}
			switch x := d.(type) {
			case *ast.Object:
				if node := memberNamed(x.Fields, x.Methods, name); node != nil {
					return node
				}
			case *ast.Interface:
				if node := memberNamed(x.Fields, x.Methods, name); node != nil {
					return node
				}
			case *ast.Enum:
				for _, m := range x.Members {
					if m.NameText == name {
						return m
					}
				}
			}
		}
	}
	return nil
}

// memberNamed 在一个类型身上的字段与方法里按名字找那一个节点。
//
// en: memberNamed looks for that name among the fields and methods on one type.
func memberNamed(fields []*ast.Field, methods []*ast.Func, name string) any {
	for _, f := range fields {
		if f.NameText == name {
			return f
		}
	}
	for _, m := range methods {
		if m.NameText == name {
			return m
		}
	}
	return nil
}
