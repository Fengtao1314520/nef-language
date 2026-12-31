// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// tokens.go is semantic highlighting. A TextMate grammar colours by appearance and cannot tell
// whether this `half` is a declaration or a call, or whether this `n` is a parameter or a local.
// This hands the editor what the checker already worked out, so each name gets the colour it
// should have. Everything comes from tables that already exist: top-level definitions from the
// parsed AST, what a name refers to from Facts.Binds, and keywords plus built-in names from the
// lexer's two tables - those are skipped here and left to the grammar. Text with a bracket still
// open gets its closers appended first (see repair.go); when that cannot recover it, nothing is
// sent and the grammar's colours still paint the screen.
package ls

import (
	"sort"
	"strings"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/lexer"
)

// The token kinds of the protocol; their order is the order of the legend sent to the editor,
// so changing it here means changing the legend too.
var tokType = struct {
	typ, class, structKind, intf, enum, enumMember, parameter, variable, constant, property, function, method,
	keyword, builtinType, groupName, globalVar int
}{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15}

// The token modifiers: declaration marks where a name was written, readonly marks the two
// forms that cannot be assigned again.
const (
	modDeclaration = 1 << iota
	modReadonly
)

// mark is the colour one token is sent with.
type mark struct {
	kind      int
	modifiers int
}

// SemanticLegend is the key for the numbers below; the editor turns them into theme colours.
type SemanticLegend struct {
	TokenTypes     []string `json:"tokenTypes"`
	TokenModifiers []string `json:"tokenModifiers"`
}

// semanticLegend hands over the table itself: the order of kinds and modifiers, the same
// convention the emitted numbers are written against.
func semanticLegend() SemanticLegend {
	return SemanticLegend{
		TokenTypes: []string{
			"type", "class", "struct", "interface", "enum", "enumMember",
			"parameter", "variable", "constant", "property", "function", "method",
			"keyword", "builtinType", "namespace", "globalVariable",
		},
		TokenModifiers: []string{"declaration", "readonly"},
	}
}

// SemanticTokens is the protocol's whole-document list: five integers per token (delta line,
// delta start, length, type, modifiers), in order, each relative to the previous one, with
// UTF-16 columns counted from 0.
func SemanticTokens(path, text string) []int {
	src := newChecked(path, text)
	if src.prog == nil {
		return nil
	}
	found := map[int]mark{}

	// 1. Top-level definitions and their members: these positions are where the name was written.
	for _, f := range src.files() {
		if f.Path != path {
			continue
		}
		for _, d := range f.Defs {
			src.markDef(found, d)
		}
		for _, st := range f.Stmts {
			if d, ok := st.(*ast.Decl); ok {
				src.markDecl(found, d)
			}
		}
	}

	// 2. What a name written elsewhere binds to: parameters, locals, fields and the two top-level
	// kinds are all in this one table. A position that does not match a token in this file is
	// dropped - it is the same line number in another file of this compile.
	if src.facts != nil {
		for n, b := range src.facts.Binds {
			p := n.Where()
			idx, ok := src.tokenIndexOf(p.Line, p.Col)
			if !ok || src.toks[idx].Text != n.Text {
				continue
			}
			if _, taken := found[idx]; taken {
				continue
			}
			found[idx] = markOfBind(b)
		}
	}

	// 3. Keywords and built-in names: report them so themes can colour them independently
	// of the TextMate grammar. This is what makes the screen look as varied as TypeScript or C#.
	for i, t := range src.toks {
		if t.Kind == lexer.EOF {
			break
		}
		if t.Kind != lexer.Name {
			continue
		}
		if _, taken := found[i]; taken {
			continue
		}
		if lexer.Keywords[t.Text] {
			found[i] = mark{kind: tokType.keyword}
			continue
		}
		if lexer.Reserved[t.Text] {
			if isGroupName(t.Text) {
				found[i] = mark{kind: tokType.groupName}
			} else {
				found[i] = mark{kind: tokType.builtinType}
			}
		}
	}

	// 4. The rest goes to the checker: for the name after a dot it already worked out whether it
	// is a field or a method, so that answer paints the token; only what the table misses (the
	// stretch checking never reached) falls back on appearance - a bracket after it means method,
	// none means field. Remaining names are type types declared here or elsewhere.
	notes := src.memberOwnerNotes()
	for i, t := range src.toks {
		if t.Kind == lexer.EOF {
			break
		}
		if t.Kind != lexer.Name || lexer.Keywords[t.Text] || lexer.Reserved[t.Text] {
			continue
		}
		if _, taken := found[i]; taken {
			continue
		}
		afterDot := i > 0 && src.toks[i-1].Kind == lexer.Op && src.toks[i-1].Text == "."
		callOpen := i+1 < len(src.toks) && src.toks[i+1].Kind == lexer.Op && src.toks[i+1].Text == "("
		switch {
		case afterDot && callOpen:
			if note, ok := notes[i]; ok {
				found[i] = markOfMember(note)
			} else {
				found[i] = mark{kind: tokType.method}
			}
		case afterDot:
			if note, ok := notes[i]; ok {
				found[i] = markOfMember(note)
			} else {
				found[i] = mark{kind: tokType.property}
			}
		case callOpen:
			found[i] = mark{kind: tokType.function}
		default:
			if k, ok := declaredTypeOf(src.facts, t.Text); ok {
				found[i] = mark{kind: k}
			}
		}
	}

	return encodeTokens(src, found)
}

// memberOwnerNotes lays the checker's resolved `.name` answers out by token position.
func (s source) memberOwnerNotes() map[int]check.MemberNote {
	out := map[int]check.MemberNote{}
	if s.facts == nil {
		return out
	}
	for m, note := range s.facts.Members {
		idx, ok := s.tokenIndexOf(m.Pos.Line, m.Pos.Col)
		if !ok || s.toks[idx].Text != m.NameText {
			continue
		}
		out[idx] = note
	}
	return out
}

// markOfMember turns one kind the checker named into the protocol's colour.
func markOfMember(note check.MemberNote) mark {
	switch note.Kind {
	case check.MemberMethod, check.MemberStd, check.MemberPkgFunc:
		return mark{kind: tokType.method}
	case check.MemberEnumValue:
		return mark{kind: tokType.enumMember}
	case check.MemberPkgConst:
		return mark{kind: tokType.constant}
	}
	return mark{kind: tokType.property}
}

// markOfBind turns one binding the checker recorded into a protocol kind.
func markOfBind(b check.Bind) mark {
	switch b.By {
	case check.BindParam:
		return mark{kind: tokType.parameter}
	case check.BindField, check.BindThis:
		return mark{kind: tokType.property}
	case check.BindGlobalConst, check.BindShared:
		return mark{kind: tokType.constant}
	case check.BindGlobalLet, check.BindArgs:
		return mark{kind: tokType.globalVar}
	}
	return mark{kind: tokType.variable}
}

// declaredTypeOf turns a type name written in the source into the matching protocol kind.
func declaredTypeOf(facts *check.Facts, name string) (int, bool) {
	if facts == nil {
		return 0, false
	}
	d, ok := facts.Declared[name]
	if !ok {
		return 0, false
	}
	switch d.Kind {
	case "class":
		return tokType.class, true
	case "struct":
		return tokType.structKind, true
	case "interface":
		return tokType.intf, true
	case "enum":
		return tokType.enum, true
	}
	return tokType.typ, true
}

// markDef records a top-level definition's name and, along the way, its fields, methods and
// parameters.
func (s source) markDef(found map[int]mark, d ast.Def) {
	switch x := d.(type) {
	case *ast.Object:
		s.markName(found, x.Pos.Line, x.Pos.Col, x.NameText, kindOfObject(x.Kind))
		for _, f := range x.Fields {
			s.markName(found, f.Pos.Line, f.Pos.Col, f.NameText, tokType.property)
		}
		for _, m := range x.Methods {
			s.markFunc(found, m)
		}
	case *ast.Interface:
		s.markName(found, x.Pos.Line, x.Pos.Col, x.NameText, tokType.intf)
		for _, f := range x.Fields {
			s.markName(found, f.Pos.Line, f.Pos.Col, f.NameText, tokType.property)
		}
		for _, m := range x.Methods {
			s.markFunc(found, m)
		}
	case *ast.Enum:
		s.markName(found, x.Pos.Line, x.Pos.Col, x.NameText, tokType.enum)
		for _, m := range x.Members {
			s.markName(found, m.Pos.Line, m.Pos.Col, m.NameText, tokType.enumMember)
		}
	case *ast.TypeAlias:
		s.markName(found, x.Pos.Line, x.Pos.Col, x.NameText, tokType.typ)
	case *ast.Func:
		s.markFunc(found, x)
	case *ast.Decl:
		s.markDecl(found, x)
	}
}

func (s source) markFunc(found map[int]mark, f *ast.Func) {
	kind := tokType.function
	if f.IsMethod {
		kind = tokType.method
	}
	s.markName(found, f.Pos.Line, f.Pos.Col, f.NameText, kind)
	for _, p := range f.Params {
		s.markName(found, p.Pos.Line, p.Pos.Col, p.NameText, tokType.parameter)
	}
}

func (s source) markDecl(found map[int]mark, d *ast.Decl) {
	kind, mods := tokType.globalVar, 0
	if d.IsConst || d.Shared {
		kind, mods = tokType.constant, modReadonly
	}
	s.markName(found, d.Pos.Line, d.Pos.Col, d.NameText, kind, mods)
}

func kindOfObject(kind string) int {
	if kind == "struct" {
		return tokType.structKind
	}
	return tokType.class
}

// markName walks forward from where a declaration starts to the token that is the name: the
// keyword comes first, the name after it.
func (s source) markName(found map[int]mark, line, col int, name string, kind int, mods ...int) {
	idx, ok := s.nameTokenOf(line, col, name)
	if !ok {
		return
	}
	all := modDeclaration
	for _, extra := range mods {
		all |= extra
	}
	found[idx] = mark{kind: kind, modifiers: all}
}

// tokenIndexOf finds a token by line and column; no match means that position belongs to
// another file in this run and must not be coloured here.
func (s source) tokenIndexOf(line, col int) (int, bool) {
	for i := range s.toks {
		t := s.toks[i]
		if t.Kind == lexer.EOF {
			break
		}
		if t.Line == line && t.Col == col {
			return i, true
		}
	}
	return 0, false
}

// encodeTokens sorts that table and writes it as the protocol's delta list.
func encodeTokens(s source, found map[int]mark) []int {
	list := make([]int, 0, len(found))
	for idx := range found {
		list = append(list, idx)
	}
	sort.Slice(list, func(i, j int) bool {
		a, b := s.toks[list[i]], s.toks[list[j]]
		if a.Line != b.Line {
			return a.Line < b.Line
		}
		return s.u16Col(a.Line, a.Col) < s.u16Col(b.Line, b.Col)
	})
	out := make([]int, 0, len(list)*5)
	prevLine, prevChar := 0, 0
	for _, idx := range list {
		t := s.toks[idx]
		line, char := t.Line-1, s.u16Col(t.Line, t.Col)
		dChar := char - prevChar
		if line != prevLine {
			dChar = char // after a line change the column is absolute, as the protocol requires
		}
		out = append(out, line-prevLine, dChar, utf16Len(t.Text), found[idx].kind, found[idx].modifiers)
		prevLine, prevChar = line, char
	}
	return out
}

// u16Col converts the lexer's 1-based character column into the protocol's 0-based UTF-16
// column. Names are ASCII, so this only matters when the same line holds a non-ASCII string or
// comment before the name.
func (s source) u16Col(line, col int) int {
	text := s.lineAt(line)
	runes := []rune(text)
	n := minInt(col-1, len(runes))
	// The lexer skips a leading UTF-8 BOM but keeps its three bytes in the column
	// count. The BOM is a single code point, so remove the two extra byte columns.
	if strings.HasPrefix(text, "\ufeff") {
		n -= 2
	}
	if n < 0 {
		n = 0
	}
	return utf16Len(string(runes[:n]))
}

// u16LenOfToken is how many UTF-16 units one token spans.
func (s source) u16LenOfToken(t lexer.Tok) int {
	if t.Kind != lexer.Name {
		return utf16Len(t.Text)
	}
	return utf16Len(t.Text)
}

func (s source) lineAt(line int) string {
	if line-1 < 0 || line-1 >= len(s.lines) {
		return ""
	}
	return s.lines[line-1]
}

// isBuiltinType reports whether a reserved name is a built-in type, handle, or built-in function.
// The list mirrors the lexer's Reserved table minus the group names (see isGroupName).
func isBuiltinType(name string) bool {
	switch name {
	case "boolean", "int", "float", "byte", "unicode", "string", "object",
		"list", "dict", "hashset", "Calendar", "Json", "Bytes", "bytes",
		"Socket", "Listener", "Process", "Response", "Thread", "Channel",
		"ProcessResult", "HttpStream",
		"length", "exit", "args":
		return true
	}
	return false
}

// isGroupName reports whether a reserved name is a standard-library group name.
// The list mirrors the group names in the lexer's Reserved table.
func isGroupName(name string) bool {
	switch name {
	case "console", "text", "number", "math", "time", "file", "path",
		"environment", "regular_expression", "json", "net", "http",
		"process", "thread", "channel":
		return true
	}
	return false
}
