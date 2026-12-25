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

// Package parser parses a Nef token stream into an abstract syntax tree.
//
// Statements terminate at line endings with optional semicolons, so both NL
// tokens and ';' operators act as statement terminators.
package parser

import (
	"fmt"
	"strconv"
	"strings"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/lexer"
)

// Error is a parser diagnostic with a source location. File may be empty when
// the caller supplies no path; the rendered form still uses a placeholder file
// name so it stays in the standard file:line:col format.
type Error struct {
	File string
	Line int
	Col  int
	Msg  string
}

func (e *Error) Error() string {
	file := e.File
	if file == "" {
		file = "<input>"
	}
	return fmt.Sprintf("%s:%d:%d: error: %s", file, e.Line, e.Col, e.Msg)
}

type parser struct {
	toks []lexer.Tok
	i    int
	file string
}

// Parse parses the token stream of a single .nf file into an AST.
func Parse(path string, toks []lexer.Tok) (*ast.File, error) {
	p := &parser{toks: toks, file: path}
	f := &ast.File{Path: path}
	p.skipTerminators()
	for !p.atEOF() {
		switch {
		case p.isName("import"):
			imp, err := p.parseImport()
			if err != nil {
				return nil, err
			}
			f.Imports = append(f.Imports, imp)
		case p.atDefStart():
			d, err := p.parseDef()
			if err != nil {
				return nil, err
			}
			f.Defs = append(f.Defs, d)
			// Top-level let/const declarations also enter the statement stream
			// so file-scope initializers execute in source order.
			if dc, ok := d.(*ast.Decl); ok {
				f.Stmts = append(f.Stmts, dc)
			}
		default:
			s, err := p.parseStmt()
			if err != nil {
				return nil, err
			}
			f.Stmts = append(f.Stmts, s)
		}
		if err := p.endOfStmt(); err != nil {
			return nil, err
		}
		p.skipTerminators()
	}
	return f, nil
}

// ---- Token stream helpers ----

func (p *parser) cur() lexer.Tok { return p.toks[p.i] }
func (p *parser) atEOF() bool    { return p.cur().Kind == lexer.EOF }
func (p *parser) advance() lexer.Tok {
	t := p.toks[p.i]
	if t.Kind != lexer.EOF {
		p.i++
	}
	return t
}

func (p *parser) peek(off int) lexer.Tok {
	if p.i+off >= len(p.toks) {
		return p.toks[len(p.toks)-1]
	}
	return p.toks[p.i+off]
}

func (p *parser) isName(w string) bool {
	t := p.cur()
	return t.Kind == lexer.Name && t.Text == w
}

// nameAhead looks past newline tokens to check whether the next non-newline
// token matches w (for example, a `finally` clause placed on the line after `}`).
func (p *parser) nameAhead(w string) bool {
	for k := 0; ; k++ {
		t := p.peek(k)
		if t.Kind == lexer.NL {
			continue
		}
		return t.Kind == lexer.Name && t.Text == w
	}
}

func (p *parser) opIs(op string) bool {
	t := p.cur()
	return t.Kind == lexer.Op && t.Text == op
}

func (p *parser) eatOp(op string) bool {
	if p.opIs(op) {
		p.advance()
		return true
	}
	return false
}

func (p *parser) eatName(w string) bool {
	if p.isName(w) {
		p.advance()
		return true
	}
	return false
}

func (p *parser) expectOp(op string) error {
	if p.eatOp(op) {
		return nil
	}
	return p.err("expected %q, found %s", op, p.describe(p.cur()))
}

func (p *parser) expectName() (lexer.Tok, error) {
	t := p.cur()
	if t.Kind != lexer.Name {
		return t, p.err("expected identifier, found %s", p.describe(t))
	}
	p.advance()
	return t, nil
}

func (p *parser) err(format string, args ...any) error {
	return &Error{File: p.file, Line: p.cur().Line, Col: p.cur().Col, Msg: fmt.Sprintf(format, args...)}
}

func (p *parser) describe(t lexer.Tok) string {
	switch t.Kind {
	case lexer.EOF:
		return "EOF"
	case lexer.NL:
		return "newline"
	default:
		return fmt.Sprintf("%s %q", t.Kind, t.Text)
	}
}

// isTerminator reports whether the current token is a newline or semicolon.
func (p *parser) isTerminator() bool {
	return p.opIs(";") || p.cur().Kind == lexer.NL
}

func (p *parser) skipTerminators() {
	for !p.atEOF() && (p.cur().Kind == lexer.NL || p.opIs(";")) {
		p.advance()
	}
}

// skipLines skips newline tokens inside unclosed delimiters or after `=`,
// allowing collection literals, struct literals, `new(...)` arguments, and call
// argument lists to span multiple lines without treating `;` as whitespace.
func (p *parser) skipLines() {
	for p.cur().Kind == lexer.NL {
		p.advance()
	}
}

// endOfStmt requires the current statement to end at EOF, a statement terminator, or `}`.
func (p *parser) endOfStmt() error {
	if p.atEOF() || p.cur().Kind == lexer.NL || p.opIs(";") || p.opIs("}") {
		for p.eatOp(";") {
			p.skipTerminators()
			if p.atEOF() || p.opIs("}") {
				return nil
			}
		}
		p.skipTerminators()
		return nil
	}
	return p.err("unexpected token %s at end of statement", p.describe(p.cur()))
}

// ---- Top-level declarations ----

func (p *parser) atDefStart() bool {
	if p.opIs("@") || p.isName("export") || p.isName("import") {
		return true
	}
	for _, w := range []string{"method", "struct", "class", "interface", "enum", "type", "let", "const", "shared"} {
		if p.isName(w) {
			return true
		}
	}
	return false
}

// parseAttrs parses zero or more compile-time annotations (`@name` or `@name(args...)`)
// separated by optional newlines.
func (p *parser) parseAttrs() ([]*ast.Attr, error) {
	var attrs []*ast.Attr
	for p.opIs("@") {
		a, err := p.parseAttr()
		if err != nil {
			return nil, err
		}
		attrs = append(attrs, a)
		p.skipLines()
	}
	return attrs, nil
}

func (p *parser) parseAttr() (*ast.Attr, error) {
	atTok := p.advance() // @
	nameTok, err := p.expectName()
	if err != nil {
		return nil, err
	}
	attr := &ast.Attr{Pos: posOf(atTok), Name: nameTok.Text}
	if !p.eatOp("(") {
		return attr, nil
	}
	p.skipLines()
	for !p.opIs(")") {
		cur := p.cur()
		switch cur.Kind {
		case lexer.Str:
			p.advance()
			attr.Args = append(attr.Args, ast.AttrArg{Pos: posOf(cur), Value: cur.Text, IsString: true})
		case lexer.Name:
			p.advance()
			if p.eatOp("=") {
				val := p.cur()
				switch val.Kind {
				case lexer.Str:
					p.advance()
					attr.Args = append(attr.Args, ast.AttrArg{Pos: posOf(cur), Key: cur.Text, Value: val.Text, IsString: true})
				case lexer.Name:
					p.advance()
					attr.Args = append(attr.Args, ast.AttrArg{Pos: posOf(cur), Key: cur.Text, Value: val.Text, IsString: false})
				default:
					return nil, p.err("expected string literal or identifier after '=' in annotation, found %s", p.describe(val))
				}
			} else {
				attr.Args = append(attr.Args, ast.AttrArg{Pos: posOf(cur), Value: cur.Text, IsString: false})
			}
		default:
			return nil, p.err("expected string literal or identifier in annotation, found %s", p.describe(cur))
		}
		p.skipLines()
		if !p.eatOp(",") {
			break
		}
		p.skipLines()
	}
	if err := p.expectOp(")"); err != nil {
		return nil, err
	}
	return attr, nil
}

func (p *parser) parseImport() (*ast.Import, error) {
	tok := p.advance() // import
	imp := &ast.Import{Pos: posOf(tok), PathPos: posOf(tok)}
	if !p.opIs("{") {
		// Package import form: `import a from "libs/a"`.
		nameTok, err := p.expectName()
		if err != nil {
			return nil, err
		}
		imp.Package = nameTok.Text
		if !p.eatName("from") {
			return nil, p.err("expected 'from' after package alias")
		}
	} else {
		p.advance() // {
		for !p.opIs("}") {
			nameTok, err := p.expectName()
			if err != nil {
				return nil, err
			}
			nm := ast.ImportName{Name: nameTok.Text, Pos: posOf(nameTok)}
			if p.eatName("as") {
				alias, err := p.expectName()
				if err != nil {
					return nil, err
				}
				nm.Alias = alias.Text
			}
			imp.Names = append(imp.Names, nm)
			if !p.eatOp(",") {
				break
			}
		}
		if err := p.expectOp("}"); err != nil {
			return nil, err
		}
		if !p.eatName("from") {
			return nil, p.err("expected 'from' after '}'")
		}
	}
	strTok := p.cur()
	if strTok.Kind != lexer.Str {
		return nil, p.err("expected quoted import path after 'from'")
	}
	p.advance()
	imp.Path = strTok.Text
	imp.PathPos = posOf(strTok)
	return imp, nil
}

func (p *parser) parseDef() (ast.Def, error) {
	attrs, err := p.parseAttrs()
	if err != nil {
		return nil, err
	}
	export := false
	if p.eatName("export") {
		export = true
		if p.opIs("@") {
			more, err := p.parseAttrs()
			if err != nil {
				return nil, err
			}
			attrs = append(attrs, more...)
		}
	}
	switch {
	case p.isName("struct"), p.isName("class"):
		obj, err := p.parseObject(export)
		if err != nil {
			return nil, err
		}
		obj.Attrs = attrs
		return obj, nil
	case p.isName("enum"):
		e, err := p.parseEnum(export)
		if err != nil {
			return nil, err
		}
		e.Attrs = attrs
		return e, nil
	case len(attrs) > 0:
		return nil, &Error{File: p.file, Line: attrs[0].Pos.Line, Col: attrs[0].Pos.Col,
			Msg: "annotations are only allowed on struct, class, enum, and field declarations"}
	case p.isName("method"):
		return p.parseFunc(export, false)
	case p.isName("interface"):
		return p.parseInterface(export)
	case p.isName("type"):
		return p.parseTypeAlias(export)
	case p.isName("let"), p.isName("const"), p.isName("shared"):
		return p.parseDecl(export)
	}
	return nil, p.err("expected declaration (method, struct, class, interface, enum, type, let, or const) after 'export'")
}

// parseTypeAlias parses a top-level `type Name = ExistingType` declaration.
func (p *parser) parseTypeAlias(export bool) (*ast.TypeAlias, error) {
	kw := p.advance() // type
	a := &ast.TypeAlias{Pos: posOf(kw), Export: export}
	nameTok, err := p.expectName()
	if err != nil {
		return nil, err
	}
	a.NameText = nameTok.Text
	if err := p.expectOp("="); err != nil {
		return nil, err
	}
	if a.Typ, err = p.parseType(); err != nil {
		return nil, err
	}
	return a, nil
}

func (p *parser) parseFunc(export, isMethod bool) (*ast.Func, error) {
	kw := p.advance() // method
	fn := &ast.Func{Pos: posOf(kw), Export: export, IsMethod: isMethod}
	nameTok, err := p.expectName()
	if err != nil {
		return nil, err
	}
	fn.NameText = nameTok.Text
	fn.NamePos = posOf(nameTok)
	// Top-level functions and class methods accept optional type parameters `<...>`;
	// interface method signatures are parsed by parseSignature and reject type parameters.
	tps, err := p.parseTypeParams()
	if err != nil {
		return nil, err
	}
	fn.TypeParams = tps
	if err := p.expectOp("("); err != nil {
		return nil, err
	}
	for !p.opIs(")") {
		param, err := p.parseParam()
		if err != nil {
			return nil, err
		}
		fn.Params = append(fn.Params, param)
		if !p.eatOp(",") {
			break
		}
	}
	if err := p.expectOp(")"); err != nil {
		return nil, err
	}
	if p.eatOp(":") {
		fn.Ret, err = p.parseType()
		if err != nil {
			return nil, err
		}
	}
	body, err := p.parseBraceStmts()
	if err != nil {
		return nil, err
	}
	for _, s := range body {
		fn.Body = append(fn.Body, s)
	}
	return fn, nil
}

func (p *parser) parseParam() (*ast.Param, error) {
	take := false
	if p.isName("take") && p.peek(1).Kind == lexer.Name {
		p.advance()
		take = true
	}
	nameTok, err := p.expectName()
	if err != nil {
		return nil, err
	}
	pm := &ast.Param{Pos: posOf(nameTok), Take: take, NameText: nameTok.Text}
	if err := p.expectOp(":"); err != nil {
		return nil, err
	}
	if pm.Typ, err = p.parseType(); err != nil {
		return nil, err
	}
	if p.eatOp("=") {
		if pm.Default, err = p.parseExpr(); err != nil {
			return nil, err
		}
	}
	return pm, nil
}

func (p *parser) parseObject(export bool) (*ast.Object, error) {
	kw := p.advance()
	obj := &ast.Object{Pos: posOf(kw), Export: export, Kind: kw.Text}
	nameTok, err := p.expectName()
	if err != nil {
		return nil, err
	}
	obj.NameText = nameTok.Text
	// Optional type parameters appear after the type name and before `base`
	// (e.g., `class Box<Content>`, `struct Pair<First, Second>`).
	tps, err := p.parseTypeParams()
	if err != nil {
		return nil, err
	}
	obj.TypeParams = tps
	if p.eatName("base") {
		b, err := p.parseType()
		if err != nil {
			return nil, err
		}
		obj.Base = typeAsExpr(b)
	}
	if err := p.expectOp("{"); err != nil {
		return nil, err
	}
	p.skipTerminators()
	for !p.opIs("}") {
		attrs, err := p.parseAttrs()
		if err != nil {
			return nil, err
		}
		switch {
		case p.isName("method"):
			if len(attrs) > 0 {
				return nil, &Error{File: p.file, Line: attrs[0].Pos.Line, Col: attrs[0].Pos.Col,
					Msg: "annotations are not allowed on method declarations"}
			}
			m, err := p.parseFunc(false, true)
			if err != nil {
				return nil, err
			}
			obj.Methods = append(obj.Methods, m)
		default:
			f, err := p.parseField()
			if err != nil {
				return nil, err
			}
			f.Attrs = attrs
			obj.Fields = append(obj.Fields, f)
		}
		if err := p.endOfStmt(); err != nil {
			return nil, err
		}
		p.skipTerminators()
	}
	if err := p.expectOp("}"); err != nil {
		return nil, err
	}
	return obj, nil
}

func (p *parser) parseInterface(export bool) (*ast.Interface, error) {
	kw := p.advance()
	iface := &ast.Interface{Pos: posOf(kw), Export: export, NameText: ""}
	nameTok, err := p.expectName()
	if err != nil {
		return nil, err
	}
	iface.NameText = nameTok.Text
	if p.eatName("base") {
		b, err := p.parseType()
		if err != nil {
			return nil, err
		}
		iface.Base = typeAsExpr(b)
	}
	if err := p.expectOp("{"); err != nil {
		return nil, err
	}
	p.skipTerminators()
	for !p.opIs("}") {
		switch {
		case p.isName("method"):
			m, err := p.parseSignature()
			if err != nil {
				return nil, err
			}
			iface.Methods = append(iface.Methods, m)
		case p.cur().Kind == lexer.Name && p.peek(1).Kind == lexer.Op && p.peek(1).Text == "<":
			tok := p.cur()
			return nil, &Error{File: p.file, Line: tok.Line, Col: tok.Col,
				Msg: "interface method declaration must begin with 'method'"}
		case p.isSignatureAhead():
			tok := p.cur()
			return nil, &Error{File: p.file, Line: tok.Line, Col: tok.Col,
				Msg: "interface method declaration must begin with 'method'"}
		default:
			f, err := p.parseField()
			if err != nil {
				return nil, err
			}
			iface.Fields = append(iface.Fields, f)
		}
		if err := p.endOfStmt(); err != nil {
			return nil, err
		}
		p.skipTerminators()
	}
	if err := p.expectOp("}"); err != nil {
		return nil, err
	}
	return iface, nil
}

// isSignatureAhead distinguishes an omitted-'method' interface method signature (`add(v:float):float`)
// from a field declaration (`name:type`).
func (p *parser) isSignatureAhead() bool {
	return p.cur().Kind == lexer.Name && p.peek(1).Kind == lexer.Op && p.peek(1).Text == "("
}

// parseSignature parses an interface method signature (`method name(params):Ret`, without a body).
func (p *parser) parseSignature() (*ast.Func, error) {
	kw := p.advance() // method
	fn := &ast.Func{Pos: posOf(kw), IsMethod: true}
	nameTok, err := p.expectName()
	if err != nil {
		return nil, err
	}
	fn.NameText = nameTok.Text
	fn.NamePos = posOf(nameTok)
	if p.opIs("<") {
		return nil, &Error{File: p.file, Line: nameTok.Line, Col: nameTok.Col,
			Msg: "interface method declaration cannot have type parameters"}
	}
	if err := p.expectOp("("); err != nil {
		return nil, err
	}
	for !p.opIs(")") {
		pm, err := p.parseParam()
		if err != nil {
			return nil, err
		}
		if pm.Default != nil {
			return nil, &Error{File: p.file, Line: pm.Pos.Line, Col: pm.Pos.Col, Msg: "interface method parameter cannot have a default value"}
		}
		fn.Params = append(fn.Params, pm)
		if !p.eatOp(",") {
			break
		}
	}
	if err := p.expectOp(")"); err != nil {
		return nil, err
	}
	if p.eatOp(":") {
		if fn.Ret, err = p.parseType(); err != nil {
			return nil, err
		}
	}
	if p.opIs("{") {
		return nil, &Error{File: p.file, Line: kw.Line, Col: kw.Col, Msg: "interface methods cannot have a body"}
	}
	return fn, nil
}

func (p *parser) parseField() (*ast.Field, error) {
	nameTok, err := p.expectName()
	if err != nil {
		return nil, err
	}
	f := &ast.Field{Pos: posOf(nameTok), NameText: nameTok.Text}
	if err := p.expectOp(":"); err != nil {
		return nil, err
	}
	if f.Typ, err = p.parseType(); err != nil {
		return nil, err
	}
	return f, nil
}

func (p *parser) parseEnum(export bool) (*ast.Enum, error) {
	kw := p.advance()
	e := &ast.Enum{Pos: posOf(kw), Export: export}
	nameTok, err := p.expectName()
	if err != nil {
		return nil, err
	}
	e.NameText = nameTok.Text
	tps, err := p.parseTypeParams()
	if err != nil {
		return nil, err
	}
	e.TypeParams = tps
	if err := p.expectOp("{"); err != nil {
		return nil, err
	}
	p.skipTerminators()
	for !p.opIs("}") {
		mTok, err := p.expectName()
		if err != nil {
			return nil, err
		}
		m := ast.EnumMember{Pos: posOf(mTok), NameText: mTok.Text}
		if p.eatOp("(") {
			p.skipLines()
			for !p.opIs(")") {
				attrs, err := p.parseAttrs()
				if err != nil {
					return nil, err
				}
				f, err := p.parseField()
				if err != nil {
					return nil, err
				}
				f.Attrs = attrs
				m.Fields = append(m.Fields, f)
				p.skipLines()
				if !p.eatOp(",") {
					break
				}
				p.skipLines()
			}
			if err := p.expectOp(")"); err != nil {
				return nil, err
			}
			if len(m.Fields) == 0 {
				return nil, &Error{File: p.file, Line: mTok.Line, Col: mTok.Col,
					Msg: "enum variant payload must declare at least one field; omit parentheses for unit variants"}
			}
			if p.opIs("=") {
				return nil, &Error{File: p.file, Line: p.cur().Line, Col: p.cur().Col,
					Msg: "tagged enum variants cannot specify an explicit integer value"}
			}
		} else if p.eatOp("=") {
			v, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			m.Value = v
		}
		e.Members = append(e.Members, m)
		if p.eatOp(",") {
			p.skipTerminators()
			continue
		}
		if p.isTerminator() {
			p.skipTerminators()
			continue
		}
		break
	}
	p.skipTerminators()
	if err := p.expectOp("}"); err != nil {
		return nil, err
	}
	return e, nil
}

func (p *parser) parseDecl(export bool) (*ast.Decl, error) {
	if p.isName("shared") { // `export shared name:Type = value` (without `let` or `const`)
		sh := p.advance()
		if !export {
			return nil, &Error{File: p.file, Line: sh.Line, Col: sh.Col, Msg: "'shared' declaration must also be marked 'export'"}
		}
		nameTok, err := p.expectName()
		if err != nil {
			return nil, err
		}
		d := &ast.Decl{Pos: posOf(sh), Export: true, Shared: true, NameText: nameTok.Text}
		if err := p.expectOp(":"); err != nil {
			return nil, err
		}
		if d.Typ, err = p.parseType(); err != nil {
			return nil, err
		}
		if err := p.expectOp("="); err != nil {
			return nil, err
		}
		p.skipLines() // allow line continuation immediately after `=`
		if d.Value, err = p.parseExpr(); err != nil {
			return nil, err
		}
		return d, nil
	}
	kw := p.advance() // let / const
	d := &ast.Decl{Pos: posOf(kw), Export: export, IsConst: kw.Text == "const"}
	nameTok, err := p.expectName()
	if err != nil {
		return nil, err
	}
	d.NameText = nameTok.Text
	if err := p.expectOp(":"); err != nil {
		return nil, &Error{File: p.file, Line: nameTok.Line, Col: nameTok.Col,
			Msg: fmt.Sprintf("declaration of %s requires an explicit type annotation", nameTok.Text)}
	}
	if d.Typ, err = p.parseType(); err != nil {
		return nil, err
	}
	if err := p.expectOp("="); err != nil {
		return nil, err
	}
	p.skipLines() // allow line continuation immediately after `=`
	if d.Value, err = p.parseExpr(); err != nil {
		return nil, err
	}
	return d, nil
}

// ---- Types ----

// parseTypeParams parses an optional `<T1, T2:Interface>` type parameter list after a declaration name.
// Collisions with built-in or reserved names and non-interface bounds are diagnosed during type checking.
func (p *parser) parseTypeParams() ([]*ast.TypeParam, error) {
	if !p.opIs("<") {
		return nil, nil
	}
	p.advance()
	var out []*ast.TypeParam
	for {
		tok, err := p.expectName()
		if err != nil {
			return out, err
		}
		tp := &ast.TypeParam{Pos: posOf(tok), Name: tok.Text}
		if p.eatOp(":") {
			bt, err := p.parseType()
			if err != nil {
				return out, err
			}
			tp.Bound = bt
		}
		out = append(out, tp)
		if p.eatOp(",") {
			continue
		}
		break
	}
	if err := p.expectCloseAngle(); err != nil {
		return out, err
	}
	return out, nil
}

func (p *parser) parseType() (ast.Type, error) {
	// `fn(T1, T2):Ret` denotes a function type; omitting `:Ret` indicates no return value.
	if p.isName("fn") && p.peek(1).Kind == lexer.Op && p.peek(1).Text == "(" {
		return p.parseFuncType()
	}
	tok, err := p.expectName()
	if err != nil {
		return nil, err
	}
	t := &ast.NamedType{Pos: posOf(tok), Name: tok.Text}
	// Accept package-qualified type names (`pkg.Type`); multi-dot chains are
	// consumed here so the type checker can report a precise diagnostic on the type name.
	for p.opIs(".") && p.peek(1).Kind == lexer.Name {
		p.advance() // .
		inner := p.advance()
		t.Name = t.Name + "." + inner.Text
	}
	if p.opIs("<") {
		p.advance()
		for {
			arg, err := p.parseType()
			if err != nil {
				return nil, err
			}
			t.Args = append(t.Args, arg)
			if p.eatOp(",") {
				continue
			}
			break
		}
		if err := p.expectCloseAngle(); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// parseFuncType parses `fn(paramTypes...):returnType`.
func (p *parser) parseFuncType() (ast.Type, error) {
	t := p.advance() // fn
	p.advance()      // (
	ft := &ast.FuncType{Pos: posOf(t)}
	p.skipLines()
	for !p.opIs(")") {
		take := false
		if p.isName("take") && p.peek(1).Kind == lexer.Name {
			p.advance()
			take = true
		}
		pt, err := p.parseType()
		if err != nil {
			return nil, err
		}
		ft.Params = append(ft.Params, ast.FuncParam{Take: take, Typ: pt})
		p.skipLines()
		if !p.eatOp(",") {
			break
		}
		p.skipLines()
	}
	if err := p.expectOp(")"); err != nil {
		return nil, err
	}
	if !p.eatOp(":") {
		return ft, nil
	}
	p.skipLines()
	rt, err := p.parseType()
	if err != nil {
		return nil, err
	}
	ft.Ret = rt
	return ft, nil
}

// expectCloseAngle consumes a closing `>` in a type parameter or type argument list,
// splitting a lexed `>>` shift token into two `>` tokens for nested generics such as `list<dict<string, int>>`.
func (p *parser) expectCloseAngle() error {
	if p.opIs(">>") {
		t := p.cur()
		p.toks[p.i] = lexer.Tok{Kind: lexer.Op, Text: ">", Line: t.Line, Col: t.Col}
		rest := append([]lexer.Tok{{Kind: lexer.Op, Text: ">", Line: t.Line, Col: t.Col + 1}}, p.toks[p.i+1:]...)
		p.toks = append(p.toks[:p.i+1], rest...)
		p.advance() // consume one `>` and leave the second for the enclosing type list
		return nil
	}
	if p.opIs(">") {
		p.advance()
		return nil
	}
	return p.err("unclosed type argument list '<...>', found %s", p.describe(p.cur()))
}

func typeAsExpr(t ast.Type) ast.Expr {
	if nt, ok := t.(*ast.NamedType); ok {
		return &ast.Name{Pos: nt.Pos, Text: nt.Name}
	}
	return nil
}

func posOf(t lexer.Tok) ast.Pos { return ast.Pos{Line: t.Line, Col: t.Col} }

// ---- Statements ----

func (p *parser) parseBraceStmts() ([]ast.Stmt, error) {
	if err := p.expectOp("{"); err != nil {
		return nil, err
	}
	var out []ast.Stmt
	p.skipTerminators()
	for !p.opIs("}") {
		if p.atEOF() {
			return nil, p.err("unclosed '{'")
		}
		s, err := p.parseStmt()
		if err != nil {
			return nil, err
		}
		out = append(out, s)
		if err := p.endOfStmt(); err != nil {
			return nil, err
		}
		p.skipTerminators()
	}
	p.advance() // }
	return out, nil
}

func (p *parser) parseStmt() (ast.Stmt, error) {
	tok := p.cur()
	switch {
	case p.isName("let"), p.isName("const"):
		d, err := p.parseDecl(false)
		return d, err
	case p.isName("if"):
		return p.parseIf()
	case p.isName("while"):
		return p.parseWhile()
	case p.isName("for"):
		return p.parseFor()
	case p.isName("switch"):
		return p.parseSwitch()
	case p.isName("try"):
		return p.parseTry()
	case p.isName("break"):
		p.advance()
		return &ast.Break{Pos: posOf(tok)}, nil
	case p.isName("continue"):
		p.advance()
		return &ast.Continue{Pos: posOf(tok)}, nil
	case p.isName("return"):
		p.advance()
		r := &ast.Return{Pos: posOf(tok)}
		if !p.isTerminator() && !p.opIs("}") && !p.atEOF() {
			v, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			r.Val = v
		}
		return r, nil
	case p.isName("throw"), p.isName("exit"):
		return p.parseThrowExit()
	}

	// The remaining forms are expression-led statements: assignment, increment/decrement, and call.
	first, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	switch {
	case p.opIs("="):
		p.advance()
		p.skipLines() // Same rule as declarations: a value must follow `=`, so a newline does not end the statement.
		v, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		return &ast.Assign{Pos: first.Where(), Target: first, Value: v}, nil
	case p.opIs("++"), p.opIs("--"):
		op := p.advance()
		return &ast.Incdec{Pos: first.Where(), What: first, Up: op.Text == "++"}, nil
	}
	return &ast.ExprStmt{Pos: first.Where(), E: first}, nil
}

func (p *parser) parseIf() (ast.Stmt, error) {
	tok := p.advance() // if
	n := &ast.If{Pos: posOf(tok)}
	for {
		if err := p.expectOp("("); err != nil {
			return nil, err
		}
		cond, err := p.parseExpr()
		if err != nil {
			return nil, err
		}
		if err := p.expectOp(")"); err != nil {
			return nil, err
		}
		body, err := p.parseBraceStmts()
		if err != nil {
			return nil, err
		}
		n.Conds = append(n.Conds, cond)
		n.Bodies = append(n.Bodies, body)
		switch {
		case p.isName("else"):
			p.advance()
			if p.isName("if") {
				// else if: the remaining chain is parsed by the next if level
				inner, err := p.parseIf()
				if err != nil {
					return nil, err
				}
				if next, ok := inner.(*ast.If); ok {
					n.Conds = append(n.Conds, next.Conds...)
					n.Bodies = append(n.Bodies, next.Bodies...)
					n.Else = next.Else
					n.HasElse = next.HasElse
				}
				return n, nil
			}
			els, err := p.parseBraceStmts()
			if err != nil {
				return nil, err
			}
			n.Else = els
			n.HasElse = true
			return n, nil
		default:
			return n, nil
		}
	}
}

func (p *parser) parseWhile() (ast.Stmt, error) {
	tok := p.advance()
	if err := p.expectOp("("); err != nil {
		return nil, err
	}
	cond, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if err := p.expectOp(")"); err != nil {
		return nil, err
	}
	body, err := p.parseBraceStmts()
	if err != nil {
		return nil, err
	}
	return &ast.While{Pos: posOf(tok), Cond: cond, Body: body}, nil
}

func (p *parser) parseFor() (ast.Stmt, error) {
	tok := p.advance() // for
	f := &ast.For{Pos: posOf(tok)}
	if err := p.expectOp("("); err != nil {
		return nil, err
	}
	nameTok, err := p.expectName()
	if err != nil {
		return nil, err
	}
	d := &ast.Decl{Pos: posOf(nameTok), NameText: nameTok.Text}
	if err := p.expectOp(":"); err != nil {
		return nil, &Error{File: p.file, Line: nameTok.Line, Col: nameTok.Col, Msg: "loop variable requires an explicit type annotation"}
	}
	if d.Typ, err = p.parseType(); err != nil {
		return nil, err
	}
	f.Var = d
	// The counting form uses `from` and the iteration form uses `in`; `in` is still accepted in
	// the counting form so existing programs remain valid.
	if !p.eatName("in") && !p.eatName("from") {
		return nil, p.err("for loop variable must be followed by 'in' or 'from'")
	}
	start := p.cur()
	first, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if p.eatName("until") {
		f.Ranged = false
		f.From = first
		f.Until, err = p.parseExpr()
		if err != nil {
			return nil, err
		}
	} else {
		f.Ranged = true
		f.Iter = first
	}
	if err := p.expectOp(")"); err != nil {
		return nil, err
	}
	_ = start
	f.Body, err = p.parseBraceStmts()
	if err != nil {
		return nil, err
	}
	return f, nil
}

func (p *parser) parseSwitch() (ast.Stmt, error) {
	tok := p.advance() // switch
	s := &ast.Switch{Pos: posOf(tok)}
	if err := p.expectOp("("); err != nil {
		return nil, err
	}
	head, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	s.Head = head
	if err := p.expectOp(")"); err != nil {
		return nil, err
	}
	if err := p.expectOp("{"); err != nil {
		return nil, err
	}
	p.skipTerminators()
	for !p.opIs("}") {
		if p.atEOF() {
			return nil, p.err("unclosed '{'")
		}
		c := &ast.Case{}
		if p.isName("default") {
			dt := p.advance()
			c.Pos = posOf(dt)
			c.Labels = nil
			s.HasDefault = true
		} else {
			// Accept optional contextual `case` keyword before a label or variant pattern,
			// unless `case` is used directly as a bare label (`case { ... }` or `case, ...`).
			if p.isSwitchCaseHeader() {
				ct := p.advance()
				c.Pos = posOf(ct)
			}
			if p.isCasePatternAhead() {
				pat, err := p.parseCasePattern()
				if err != nil {
					return nil, err
				}
				if c.Pos.Line == 0 {
					c.Pos = pat.Pos
				}
				c.Pattern = pat
			} else {
				for {
					label, err := p.parseExpr()
					if err != nil {
						return nil, err
					}
					if c.Pos.Line == 0 {
						c.Pos = label.Where()
					}
					c.Labels = append(c.Labels, label)
					if !p.eatOp(",") {
						break
					}
				}
			}
		}
		body, err := p.parseSwitchBody()
		if err != nil {
			return nil, err
		}
		c.Body = body
		s.Cases = append(s.Cases, c)
		p.skipTerminators()
	}
	p.advance() // }
	return s, nil
}

// isSwitchCaseHeader reports whether the current `case` token begins a switch branch rather than
// an identifier used as a bare label or assignment target.
func (p *parser) isSwitchCaseHeader() bool {
	if !p.isName("case") {
		return false
	}
	next := p.peek(1)
	if next.Kind == lexer.EOF || next.Kind == lexer.NL {
		return false
	}
	if next.Kind == lexer.Op {
		switch next.Text {
		case "{", ",", ":", ";", "=", "++", "--", "(", ".", "[":
			return false
		}
	}
	return true
}

// isCasePatternAhead reports whether the upcoming tokens form `Variant(...)` or `Enum.Variant(...)`.
func (p *parser) isCasePatternAhead() bool {
	if p.cur().Kind != lexer.Name {
		return false
	}
	if p.peek(1).Kind == lexer.Op && p.peek(1).Text == "(" {
		return true
	}
	return p.peek(1).Kind == lexer.Op && p.peek(1).Text == "." &&
		p.peek(2).Kind == lexer.Name &&
		p.peek(3).Kind == lexer.Op && p.peek(3).Text == "("
}

// parseCasePattern parses a tagged-enum destructuring arm such as `Failed(code, msg)` or
// `TaskState.Success(take out)`.
func (p *parser) parseCasePattern() (*ast.CasePattern, error) {
	first, err := p.expectName()
	if err != nil {
		return nil, err
	}
	pat := &ast.CasePattern{Pos: posOf(first), Variant: first.Text}
	if p.eatOp(".") {
		second, err := p.expectName()
		if err != nil {
			return nil, err
		}
		pat.EnumName = first.Text
		pat.Variant = second.Text
	}
	if err := p.expectOp("("); err != nil {
		return nil, err
	}
	p.skipLines()
	for !p.opIs(")") {
		take := false
		if p.isName("take") && p.peek(1).Kind == lexer.Name {
			p.advance()
			take = true
		}
		bt, err := p.expectName()
		if err != nil {
			return nil, err
		}
		pat.Bindings = append(pat.Bindings, ast.CaseBinding{
			Pos:      posOf(bt),
			Take:     take,
			NameText: bt.Text,
		})
		p.skipLines()
		if !p.eatOp(",") {
			break
		}
		p.skipLines()
	}
	if err := p.expectOp(")"); err != nil {
		return nil, err
	}
	return pat, nil
}

// parseSwitchBody reads either a `{ ... }` block (with optional leading `:`) or a colon-delimited
// statement list ending at the next `case`, `default`, or closing `}`.
func (p *parser) parseSwitchBody() ([]ast.Stmt, error) {
	if p.eatOp(":") {
		if p.opIs("{") {
			return p.parseBraceStmts()
		}
		var out []ast.Stmt
		p.skipTerminators()
		for !p.opIs("}") && !p.atEOF() && !p.isName("default") && !p.isSwitchCaseHeader() {
			s, err := p.parseStmt()
			if err != nil {
				return nil, err
			}
			out = append(out, s)
			if err := p.endOfStmt(); err != nil {
				return nil, err
			}
			p.skipTerminators()
		}
		return out, nil
	}
	return p.parseBraceStmts()
}

func (p *parser) parseTry() (ast.Stmt, error) {
	tok := p.advance() // try
	tr := &ast.Try{Pos: posOf(tok)}
	body, err := p.parseBraceStmts()
	if err != nil {
		return nil, err
	}
	tr.Body = body
	p.skipTerminators()
	if p.isName("catch") {
		if err := p.parseCatchInto(tr); err != nil {
			return nil, err
		}
	}
	// A `finally { ... }` on the line after `}` still belongs to this statement; without the
	// keyword the line ending closes the previous statement so the next `try` is not swallowed.
	if p.nameAhead("finally") {
		p.skipTerminators()
		p.advance()
		tr.HasFinally = true
		if tr.Finally, err = p.parseBraceStmts(); err != nil {
			return nil, err
		}
		return tr, nil
	}
	if !tr.HasCatch {
		return nil, p.err("try must be followed by catch or finally")
	}
	return tr, nil
}

// parseCatchInto reads the `catch (code, msg, at, trace) { ... }` clause into the try node
// built so far. The first three names are required; the fourth (the call-chain trace text) is
// optional - a closing parenthesis right after the third name is a complete list.
func (p *parser) parseCatchInto(tr *ast.Try) error {
	p.advance() // catch
	tr.HasCatch = true
	if err := p.expectOp("("); err != nil {
		return err
	}
	codeTok, err := p.expectName()
	if err != nil {
		return err
	}
	if err := p.expectOp(","); err != nil {
		return err
	}
	msgTok, err := p.expectName()
	if err != nil {
		return err
	}
	if err := p.expectOp(","); err != nil {
		return err
	}
	atTok, err := p.expectName()
	if err != nil {
		return err
	}
	tr.CodeName = codeTok.Text
	tr.MsgName = msgTok.Text
	tr.AtName = atTok.Text
	if p.opIs(",") {
		p.advance()
		traceTok, err := p.expectName()
		if err != nil {
			return err
		}
		tr.TraceName = traceTok.Text
	}
	if err := p.expectOp(")"); err != nil {
		return err
	}
	var bodyErr error
	if tr.Catch, bodyErr = p.parseBraceStmts(); bodyErr != nil {
		return bodyErr
	}
	return nil
}

// ---- Expressions: operators are parsed in precedence layers; `is` shares a layer with == and != ----

func (p *parser) parseExpr() (ast.Expr, error) { return p.parseOr() }

func (p *parser) parseOr() (ast.Expr, error) {
	left, err := p.parseAnd()
	if err != nil {
		return nil, err
	}
	for p.opIs("||") {
		op := p.advance()
		right, err := p.parseAnd()
		if err != nil {
			return nil, err
		}
		left = &ast.Binary{Pos: posOf(op), Op: op.Text, Left: left, Right: right}
	}
	return left, nil
}

func (p *parser) parseAnd() (ast.Expr, error) {
	left, err := p.parseEquality()
	if err != nil {
		return nil, err
	}
	for p.opIs("&&") {
		op := p.advance()
		right, err := p.parseEquality()
		if err != nil {
			return nil, err
		}
		left = &ast.Binary{Pos: posOf(op), Op: op.Text, Left: left, Right: right}
	}
	return left, nil
}

func (p *parser) parseEquality() (ast.Expr, error) {
	left, err := p.parseCompare()
	if err != nil {
		return nil, err
	}
	for p.opIs("==") || p.opIs("!=") || p.isName("is") {
		op := p.advance()
		var right ast.Expr
		if op.Kind == lexer.Name { // `is` is followed by a type
			t, err := p.parseType()
			if err != nil {
				return nil, err
			}
			left = &ast.Test{Pos: posOf(op), What: left, Typ: t}
			continue
		}
		if right, err = p.parseCompare(); err != nil {
			return nil, err
		}
		left = &ast.Binary{Pos: posOf(op), Op: op.Text, Left: left, Right: right}
	}
	return left, nil
}

func (p *parser) parseCompare() (ast.Expr, error) {
	left, err := p.parseBitOr()
	if err != nil {
		return nil, err
	}
	for p.opIs("<") || p.opIs("<=") || p.opIs(">") || p.opIs(">=") {
		op := p.advance()
		right, err := p.parseBitOr()
		if err != nil {
			return nil, err
		}
		left = &ast.Binary{Pos: posOf(op), Op: op.Text, Left: left, Right: right}
	}
	return left, nil
}

func (p *parser) parseBitOr() (ast.Expr, error)  { return p.parseBitLeft(p.parseBitXor, "|") }
func (p *parser) parseBitXor() (ast.Expr, error) { return p.parseBitLeft(p.parseBitAnd, "^") }
func (p *parser) parseBitAnd() (ast.Expr, error) { return p.parseBitLeft(p.parseShift, "&") }

func (p *parser) parseBitLeft(next func() (ast.Expr, error), ops ...string) (ast.Expr, error) {
	left, err := next()
	if err != nil {
		return nil, err
	}
	for {
		matched := false
		for _, op := range ops {
			if p.opIs(op) {
				t := p.advance()
				right, err := next()
				if err != nil {
					return nil, err
				}
				left = &ast.Binary{Pos: posOf(t), Op: t.Text, Left: left, Right: right}
				matched = true
				break
			}
		}
		if !matched {
			return left, nil
		}
	}
}

func (p *parser) parseShift() (ast.Expr, error) {
	left, err := p.parseAdd()
	if err != nil {
		return nil, err
	}
	for p.opIs("<<") || p.opIs(">>") {
		op := p.advance()
		right, err := p.parseAdd()
		if err != nil {
			return nil, err
		}
		left = &ast.Binary{Pos: posOf(op), Op: op.Text, Left: left, Right: right}
	}
	return left, nil
}

func (p *parser) parseAdd() (ast.Expr, error) {
	left, err := p.parseMul()
	if err != nil {
		return nil, err
	}
	for p.opIs("+") || p.opIs("-") {
		op := p.advance()
		right, err := p.parseMul()
		if err != nil {
			return nil, err
		}
		left = &ast.Binary{Pos: posOf(op), Op: op.Text, Left: left, Right: right}
	}
	return left, nil
}

func (p *parser) parseMul() (ast.Expr, error) {
	left, err := p.parseUnary()
	if err != nil {
		return nil, err
	}
	for p.opIs("*") || p.opIs("/") || p.opIs("%") {
		op := p.advance()
		right, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		left = &ast.Binary{Pos: posOf(op), Op: op.Text, Left: left, Right: right}
	}
	return left, nil
}

func (p *parser) parseUnary() (ast.Expr, error) {
	if p.opIs("-") || p.opIs("!") || p.opIs("~") {
		op := p.advance()
		what, err := p.parseUnary()
		if err != nil {
			return nil, err
		}
		return &ast.Unary{Pos: posOf(op), Op: op.Text, What: what}, nil
	}
	return p.parsePostfix()
}

// isTakeExprAhead reports whether the current `take` token starts a contextual
// ownership-transfer expression (`take expr`) rather than an identifier named `take`.
func (p *parser) isTakeExprAhead() bool {
	if !p.isName("take") {
		return false
	}
	next := p.peek(1)
	switch next.Kind {
	case lexer.Name:
		// Infix keywords that can directly follow an expression (`take as T`,
		// `take is T`, `for (i:int from take until n)`) keep `take` as an identifier.
		return next.Text != "as" && next.Text != "is" && next.Text != "until"
	case lexer.Num, lexer.Str, lexer.Char:
		return true
	default:
		return false
	}
}

func (p *parser) parsePostfix() (ast.Expr, error) {
	if p.isTakeExprAhead() {
		tok := p.advance() // take
		what, err := p.parsePrimary()
		if err != nil {
			return nil, err
		}
		what, err = p.parsePostfixOps(what, false)
		if err != nil {
			return nil, err
		}
		return p.parsePostfixOps(&ast.Take{Pos: posOf(tok), What: what}, true)
	}
	left, err := p.parsePrimary()
	if err != nil {
		return nil, err
	}
	return p.parsePostfixOps(left, true)
}

func (p *parser) parsePostfixOps(left ast.Expr, allowAs bool) (ast.Expr, error) {
	for {
		switch {
		case p.opIs("."):
			p.advance()
			nameTok, err := p.expectName()
			if err != nil {
				return nil, err
			}
			m := &ast.Member{Pos: posOf(nameTok), What: left, NameText: nameTok.Text}
			if p.opIs("(") {
				args, argNames, argNamePos, err := p.parseArgs()
				if err != nil {
					return nil, err
				}
				left = &ast.Call{Pos: m.Pos, Callee: m, Args: args, ArgNames: argNames, ArgNamePos: argNamePos}
				continue
			}
			// A method with its own type parameters uses the same spelling as a top-level
			// function: `cell.take<string>(v)`, and only when the brackets close and a `(` follows.
			if p.opIs("<") {
				if targs, ok := p.tryTypeArgsAhead(); ok && p.opIs("(") {
					args, argNames, argNamePos, err := p.parseArgs()
					if err != nil {
						return nil, err
					}
					left = &ast.Call{Pos: m.Pos, Callee: m, TypeArgs: targs, Args: args, ArgNames: argNames, ArgNamePos: argNamePos}
					continue
				}
			}
			left = m
		case p.opIs("["):
			op := p.advance()
			at, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			if err := p.expectOp("]"); err != nil {
				return nil, err
			}
			left = &ast.Index{Pos: posOf(op), What: left, At: at}
		case p.opIs("("):
			args, argNames, argNamePos, err := p.parseArgs()
			if err != nil {
				return nil, err
			}
			left = &ast.Call{Pos: left.Where(), Callee: left, Args: args, ArgNames: argNames, ArgNamePos: argNamePos}
		case allowAs && p.isName("as"):
			op := p.advance()
			t, err := p.parseType()
			if err != nil {
				return nil, err
			}
			left = &ast.Convert{Pos: posOf(op), What: left, Typ: t}
		default:
			return left, nil
		}
	}
}

func (p *parser) parseArgs() ([]ast.Expr, []string, []ast.Pos, error) {
	if err := p.expectOp("("); err != nil {
		return nil, nil, nil, err
	}
	p.skipLines()
	var args []ast.Expr
	var names []string
	var namePos []ast.Pos
	seenNamed := false
	for !p.opIs(")") {
		if p.isName("take") && p.peek(1).Kind == lexer.Name && p.peek(2).Kind == lexer.Op && p.peek(2).Text == ":" {
			return nil, nil, nil, p.err("named argument with 'take' must be written 'name: take expr', not 'take name: expr'")
		}
		if p.cur().Kind == lexer.Name && p.peek(1).Kind == lexer.Op && p.peek(1).Text == ":" {
			seenNamed = true
			nt := p.advance()
			p.advance() // :
			p.skipLines()
			a, err := p.parseExpr()
			if err != nil {
				return nil, nil, nil, err
			}
			if names == nil && len(args) > 0 {
				names = make([]string, len(args))
				namePos = make([]ast.Pos, len(args))
			}
			args = append(args, a)
			names = append(names, nt.Text)
			namePos = append(namePos, posOf(nt))
		} else {
			if seenNamed {
				return nil, nil, nil, p.err("positional argument cannot follow a named argument")
			}
			a, err := p.parseExpr()
			if err != nil {
				return nil, nil, nil, err
			}
			args = append(args, a)
		}
		p.skipLines()
		if !p.eatOp(",") {
			break
		}
		p.skipLines()
	}
	if err := p.expectOp(")"); err != nil {
		return nil, nil, nil, err
	}
	return args, names, namePos, nil
}

// parseInterp splits a raw lexer.Interp token into literal segments and parsed `{expr}` nodes.
func (p *parser) parseInterp(t lexer.Tok) (*ast.Interp, error) {
	raw := t.Text
	out := &ast.Interp{Pos: posOf(t)}
	var lit strings.Builder
	flushLit := func() {
		if lit.Len() > 0 {
			out.Parts = append(out.Parts, ast.InterpPart{Text: lit.String()})
			lit.Reset()
		}
	}
	for i := 0; i < len(raw); {
		c := raw[i]
		if c == '\\' {
			if i+1 >= len(raw) {
				return nil, &Error{File: p.file, Line: t.Line, Col: t.Col, Msg: "unterminated escape sequence"}
			}
			switch raw[i+1] {
			case 'n':
				lit.WriteByte('\n')
			case 'r':
				lit.WriteByte('\r')
			case 't':
				lit.WriteByte('\t')
			case '"':
				lit.WriteByte('"')
			case '\\':
				lit.WriteByte('\\')
			case 'u':
				if i+6 > len(raw) {
					return nil, &Error{File: p.file, Line: t.Line, Col: t.Col, Msg: "expected four hexadecimal digits after '\\u'"}
				}
				v := 0
				for k := 0; k < 4; k++ {
					h := raw[i+2+k]
					switch {
					case h >= '0' && h <= '9':
						v = v*16 + int(h-'0')
					case h >= 'a' && h <= 'f':
						v = v*16 + int(h-'a'+10)
					case h >= 'A' && h <= 'F':
						v = v*16 + int(h-'A'+10)
					default:
						return nil, &Error{File: p.file, Line: t.Line, Col: t.Col, Msg: "expected four hexadecimal digits after '\\u'"}
					}
				}
				lit.WriteRune(rune(v))
				i += 6
				continue
			default:
				return nil, &Error{File: p.file, Line: t.Line, Col: t.Col, Msg: fmt.Sprintf("unknown escape sequence '\\%c'", raw[i+1])}
			}
			i += 2
			continue
		}
		if c == '{' {
			if i+1 < len(raw) && raw[i+1] == '{' {
				lit.WriteByte('{')
				i += 2
				continue
			}
			flushLit()
			start := i + 1
			depth := 1
			j := start
			for j < len(raw) && depth > 0 {
				sc := raw[j]
				if sc == '"' || sc == '\'' {
					q := sc
					j++
					for j < len(raw) {
						if raw[j] == '\\' {
							j += 2
							continue
						}
						if raw[j] == q {
							j++
							break
						}
						j++
					}
					continue
				}
				if sc == '{' {
					depth++
				} else if sc == '}' {
					depth--
				}
				j++
			}
			if depth != 0 {
				return nil, &Error{File: p.file, Line: t.Line, Col: t.Col, Msg: "unterminated '{' in interpolated string literal"}
			}
			exprSrc := strings.TrimSpace(raw[start : j-1])
			if exprSrc == "" {
				return nil, &Error{File: p.file, Line: t.Line, Col: t.Col, Msg: "empty '{}' in interpolated string literal"}
			}
			toks, err := lexer.Lex(exprSrc)
			if err != nil {
				return nil, &Error{File: p.file, Line: t.Line, Col: t.Col, Msg: err.Error()}
			}
			sub := &parser{file: p.file, toks: toks}
			e, err := sub.parseExpr()
			if err != nil {
				return nil, &Error{File: p.file, Line: t.Line, Col: t.Col, Msg: err.Error()}
			}
			sub.skipLines()
			if sub.cur().Kind != lexer.EOF {
				return nil, &Error{File: p.file, Line: t.Line, Col: t.Col, Msg: fmt.Sprintf("unexpected token %s in interpolated expression", sub.describe(sub.cur()))}
			}
			out.Parts = append(out.Parts, ast.InterpPart{Expr: e})
			i = j
			continue
		}
		if c == '}' {
			if i+1 < len(raw) && raw[i+1] == '}' {
				lit.WriteByte('}')
				i += 2
				continue
			}
			return nil, &Error{File: p.file, Line: t.Line, Col: t.Col, Msg: "unmatched '}' in interpolated string literal; write '}}' for a literal brace"}
		}
		lit.WriteByte(c)
		i++
	}
	flushLit()
	return out, nil
}

func (p *parser) parsePrimary() (ast.Expr, error) {
	t := p.cur()
	switch t.Kind {
	case lexer.Num:
		p.advance()
		v, err := parseNumeral(t.Text, t.IsFloat)
		if err != nil {
			return nil, &Error{File: p.file, Line: t.Line, Col: t.Col, Msg: err.Error()}
		}
		kind := "int"
		if t.IsFloat {
			kind = "float"
		}
		return &ast.Lit{Pos: posOf(t), Kind: kind, Text: t.Text, Value: v}, nil
	case lexer.Str:
		p.advance()
		return &ast.Lit{Pos: posOf(t), Kind: "string", Text: t.Text}, nil
	case lexer.Interp:
		p.advance()
		return p.parseInterp(t)
	case lexer.Char:
		p.advance()
		return &ast.Lit{Pos: posOf(t), Kind: "char", Text: t.Text}, nil
	case lexer.Op:
		switch t.Text {
		case "(":
			p.advance()
			e, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			if err := p.expectOp(")"); err != nil {
				return nil, err
			}
			return e, nil
		case "{":
			// An empty `{}` is disambiguated by type annotation (dict vs hashset);
			// `{"a": 1}` is a dict; `{1, 2}` is a hashset.
			p.advance()
			p.skipLines()
			if p.eatOp("}") {
				return &ast.MapLit{Pos: posOf(t)}, nil
			}
			first, err := p.parseExpr()
			if err != nil {
				return nil, err
			}
			p.skipLines()
			if p.eatOp(":") {
				p.skipLines()
				m := &ast.MapLit{Pos: posOf(t), Pairs: []ast.MapPair{{Pos: first.Where(), Key: first}}}
				if m.Pairs[0].Value, err = p.parseExpr(); err != nil {
					return nil, err
				}
				p.skipLines()
				for p.eatOp(",") {
					p.skipLines()
					if p.opIs("}") {
						break
					}
					k, err := p.parseExpr()
					if err != nil {
						return nil, err
					}
					p.skipLines()
					pair := ast.MapPair{Pos: k.Where(), Key: k}
					if err := p.expectOp(":"); err != nil {
						return nil, err
					}
					p.skipLines()
					if pair.Value, err = p.parseExpr(); err != nil {
						return nil, err
					}
					m.Pairs = append(m.Pairs, pair)
					p.skipLines()
				}
				if err := p.expectOp("}"); err != nil {
					return nil, err
				}
				return m, nil
			}
			set := &ast.SetLit{Pos: posOf(t), Items: []ast.Expr{first}}
			for p.eatOp(",") {
				p.skipLines()
				if p.opIs("}") {
					break
				}
				item, err := p.parseExpr()
				if err != nil {
					return nil, err
				}
				set.Items = append(set.Items, item)
				p.skipLines()
			}
			if err := p.expectOp("}"); err != nil {
				return nil, err
			}
			return set, nil
		case "[":
			// `[1, 2]` is a list; `[]` is an empty list.
			p.advance()
			p.skipLines()
			lit := &ast.ListLit{Pos: posOf(t)}
			for !p.opIs("]") {
				item, err := p.parseExpr()
				if err != nil {
					return nil, err
				}
				lit.Items = append(lit.Items, item)
				p.skipLines()
				if !p.eatOp(",") {
					break
				}
				p.skipLines()
			}
			if err := p.expectOp("]"); err != nil {
				return nil, err
			}
			return lit, nil
		case "-":
			p.advance()
			what, err := p.parseUnary()
			if err != nil {
				return nil, err
			}
			return &ast.Unary{Pos: posOf(t), Op: "-", What: what}, nil
		}
		return nil, p.err("unexpected %q in expression", t.Text)
	case lexer.Name:
		return p.parseNameStart()
	}
	return nil, p.err("expected an expression, found %s", p.describe(t))
}

// parseNameStart handles expressions that begin with a name: an ordinary name,
// true/false/null, `new C`, and `C { fields }`.
func (p *parser) parseNameStart() (ast.Expr, error) {
	t := p.advance()
	switch t.Text {
	case "true", "false", "null":
		return &ast.Lit{Pos: posOf(t), Kind: t.Text}, nil
	case "new":
		nameTok, err := p.expectName()
		if err != nil {
			return nil, err
		}
		n := &ast.New{Pos: posOf(t), Type: nameTok.Text}
		// `new Box<int>(v: 3)`: the angle brackets after the name hold the instance's argument
		// types, using the same syntax parseType uses for `list<int>`, with `>>` split the same way.
		if p.opIs("<") {
			p.advance()
			for {
				arg, err := p.parseType()
				if err != nil {
					return nil, err
				}
				n.TypeArgs = append(n.TypeArgs, arg)
				if p.eatOp(",") {
					continue
				}
				break
			}
			if err := p.expectCloseAngle(); err != nil {
				return nil, err
			}
		}
		// `new C` is always followed by parentheses; a newline between the name (or brackets) and `(` does not end the statement.
		p.skipLines()
		if err := p.expectOp("("); err != nil {
			return nil, err
		}
		p.skipLines()
		for !p.opIs(")") {
			f, err := p.parseNamedValue()
			if err != nil {
				return nil, err
			}
			n.Fields = append(n.Fields, f)
			p.skipLines()
			if !p.eatOp(",") {
				break
			}
			p.skipLines()
		}
		if err := p.expectOp(")"); err != nil {
			return nil, err
		}
		return n, nil
	case "throw", "exit":
		return nil, &Error{File: p.file, Line: t.Line, Col: t.Col,
			Msg: fmt.Sprintf("%s is a statement and cannot appear in an expression position", t.Text)}
	}

	// A `{` immediately after a named type is a struct literal. The test: the braces must hold
	// `}` or `name: value`; otherwise the `{` opens a statement block (this is how switch
	// branches are distinguished). A newline between the name and the braces is allowed: the
	// braces must still satisfy the test, or the cursor rewinds and the name stands alone.
	braceSave := p.i
	p.skipLines()
	if !(p.opIs("{") && p.structLitAhead()) {
		p.i = braceSave
	}
	if p.opIs("{") && p.structLitAhead() {
		return p.parseStructLit(posOf(t), t.Text, nil)
	}
	// A `<` right after a name is a type-argument list at a call or literal site
	// (`twice<int>(1)`, `Pnt<int>{x: 1}`). Only a complete pair of brackets followed by `(` or
	// `{` counts; otherwise the `<` stays the comparison operator and the token position is
	// restored so `a < b` is unaffected.
	if p.opIs("<") {
		if args, ok := p.tryTypeArgsAhead(); ok {
			if p.opIs("(") {
				callArgs, argNames, argNamePos, err := p.parseArgs()
				if err != nil {
					return nil, err
				}
				return &ast.Call{Pos: posOf(t), Callee: &ast.Name{Pos: posOf(t), Text: t.Text},
					TypeArgs: args, Args: callArgs, ArgNames: argNames, ArgNamePos: argNamePos}, nil
			}
			if p.opIs(".") {
				return &ast.Name{Pos: posOf(t), Text: t.Text, TypeArgs: args}, nil
			}
			return p.parseStructLit(posOf(t), t.Text, args)
		}
	}
	return &ast.Name{Pos: posOf(t), Text: t.Text}, nil
}

// parseStructLit reads the braces of `Point{x: 1, y: 2}` and `Pnt<int>{x: 1}`. The types
// inside the brackets come from the caller; without them it is an ordinary struct.
func (p *parser) parseStructLit(at ast.Pos, typeName string, args []ast.Type) (ast.Expr, error) {
	lit := &ast.StructLit{Pos: at, Type: typeName, TypeArgs: args}
	p.advance()
	p.skipTerminators()
	for !p.opIs("}") {
		f, err := p.parseNamedValue()
		if err != nil {
			return nil, err
		}
		lit.Fields = append(lit.Fields, f)
		p.skipLines()
		if !p.eatOp(",") {
			break
		}
		p.skipTerminators()
	}
	if err := p.expectOp("}"); err != nil {
		return nil, err
	}
	return lit, nil
}

// tryTypeArgsAhead attempts to read a bracketed type list. Only a complete pair followed by
// `(` or `{` counts - then the position stops after the brackets; otherwise it rewinds to the
// `<` token, which belongs to the comparison operator.
func (p *parser) tryTypeArgsAhead() ([]ast.Type, bool) {
	save := p.i
	p.advance() // <
	var out []ast.Type
	for {
		t, err := p.parseType()
		if err != nil {
			p.i = save
			return nil, false
		}
		out = append(out, t)
		if p.eatOp(",") {
			continue
		}
		break
	}
	if err := p.expectCloseAngle(); err != nil {
		p.i = save
		return nil, false
	}
	if !p.opIs("(") && !p.opIs("{") && !(p.opIs(".") && p.peek(1).Kind == lexer.Name) {
		p.i = save
		return nil, false
	}
	return out, true
}

// structLitAhead checks whether the braces hold `}` or `name: value` - only then is it a
// struct literal, otherwise the `{` opens a statement block (this is how switch branches are
// distinguished). Newlines are stepped over: a `Point {` whose fields start on the next line
// is still a struct literal.
func (p *parser) structLitAhead() bool {
	t := p.peekPastLines(1)
	if t.Kind == lexer.Op && t.Text == "}" {
		return true
	}
	if t.Kind != lexer.Name {
		return false
	}
	return p.peekPastLines(2).Kind == lexer.Op && p.peekPastLines(2).Text == ":"
}

// peekPastLines looks at the off-th non-newline token ahead; off=1 is the first real content
// inside the brace.
func (p *parser) peekPastLines(off int) lexer.Tok {
	seen := 0
	for i := p.i + 1; i < len(p.toks); i++ {
		if p.toks[i].Kind == lexer.NL {
			continue
		}
		seen++
		if seen == off {
			return p.toks[i]
		}
	}
	return p.toks[len(p.toks)-1]
}

func (p *parser) parseNamedValue() (*ast.StructLitField, error) {
	if p.isName("take") && p.peek(1).Kind == lexer.Name && p.peek(2).Kind == lexer.Op && p.peek(2).Text == ":" {
		return nil, p.err("named field with 'take' must be written 'name: take expr', not 'take name: expr'")
	}
	nameTok, err := p.expectName()
	if err != nil {
		return nil, err
	}
	f := &ast.StructLitField{Pos: posOf(nameTok), NameText: nameTok.Text}
	if err := p.expectOp(":"); err != nil {
		return nil, err
	}
	p.skipLines()
	if f.Value, err = p.parseExpr(); err != nil {
		return nil, err
	}
	return f, nil
}

// parseNumeral turns the text of a literal into an integer, supporting `_` digit groups and
// `0x`. Decimals keep their original text and are handled as float by the static checker,
// because the value may lie outside the integer range of int64.
func parseNumeral(text string, isFloat bool) (int64, error) {
	clean := strings.ReplaceAll(text, "_", "")
	if isFloat || strings.Contains(clean, ".") {
		f, err := strconv.ParseFloat(clean, 64)
		if err != nil {
			return 0, err
		}
		return int64(f), nil
	}
	base := 10
	if strings.HasPrefix(strings.ToLower(clean), "0x") {
		base, clean = 16, clean[2:]
	}
	v, err := strconv.ParseInt(clean, base, 64)
	if err != nil {
		return 0, fmt.Errorf("integer literal %s overflows int64", text)
	}
	return v, nil
}

// parseThrowExit reads `throw (code, msg)` and `exit (code, msg)`. Both are statements,
// so only parseStmt calls this at the start of a statement; appearing in a value position
// they are rejected by parseNameStart.
func (p *parser) parseThrowExit() (ast.Stmt, error) {
	t := p.advance()
	if err := p.expectOp("("); err != nil {
		return nil, err
	}
	code, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if err := p.expectOp(","); err != nil {
		return nil, err
	}
	msg, err := p.parseExpr()
	if err != nil {
		return nil, err
	}
	if err := p.expectOp(")"); err != nil {
		return nil, err
	}
	at := posOf(t)
	if t.Text == "throw" {
		return &ast.ExprStmt{Pos: at, E: &ast.Throw{Pos: at, Code: code, Msg: msg}}, nil
	}
	return &ast.ExprStmt{Pos: at, E: &ast.Exit{Pos: at, Code: code, Msg: msg}}, nil
}
