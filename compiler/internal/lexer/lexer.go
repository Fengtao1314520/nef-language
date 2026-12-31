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

// Package lexer tokenizes .nf source files.
//
// Token kinds are nl (newline), name (identifiers and keywords), num, str,
// char, op, and eof. Because statements terminate at line endings, nl is
// emitted as a distinct token for the parser to treat as a statement terminator.
package lexer

import (
	"bytes"
	"fmt"
	"strings"
	"unicode/utf8"
)

type Kind int

const (
	NL Kind = iota
	Name
	Num
	Str
	Interp
	Char
	Op
	EOF
)

func (k Kind) String() string {
	switch k {
	case NL:
		return "nl"
	case Name:
		return "name"
	case Num:
		return "num"
	case Str:
		return "str"
	case Interp:
		return "interp"
	case Char:
		return "char"
	case Op:
		return "op"
	case EOF:
		return "eof"
	}
	return "?"
}

// Tok represents a lexical token. Text holds the identifier for Name, the
// operator lexeme for Op, and the unescaped value for Str and Char.
type Tok struct {
	Kind Kind
	Text string
	Line int
	Col  int

	// IsFloat is set on Num tokens that contain a decimal point or scientific exponent.
	IsFloat bool
	// Digits holds the raw numeric literal for Num tokens, preserving '_' separators and any '0x' prefix.
	Digits string
}

// Keywords lists language keywords that cannot be used as identifiers.
var Keywords = map[string]bool{}

// Reserved lists built-in type names, collection names, built-in functions,
// standard library module names, and predefined globals that cannot be used as identifiers.
var Reserved = map[string]bool{}

func init() {
	for _, w := range strings.Fields("let const method struct class interface enum type fn " +
		"import export shared base this new return " +
		"as is throw try catch finally " +
		"if else while for in until switch default break continue " +
		"true false null") {
		Keywords[w] = true
	}
	for _, w := range strings.Fields("boolean int float byte unicode string object " +
		"list dict hashset Calendar Json Bytes bytes Socket Listener Process Response Thread Channel " +
		"ProcessResult HttpStream FileReader " +
		"length exit " +
		"console text number math time file path environment regular_expression json net http process thread channel " +
		"args") {
		Reserved[w] = true
	}
}

// operators is ordered longest-first to guarantee maximal-munch matching.
var operators = []string{
	"++", "--", "==", "!=", "<=", ">=", "&&", "||", "<<", ">>",
	"+", "-", "*", "/", "%", "!", "=", "<", ">", "&", "|", "^", "~",
	"(", ")", "{", "}", "[", "]", ":", ",", ";", ".", "@",
}

// opBytes pre-converts operators to byte slices so prefix matching against the
// remaining []byte input avoids per-token string allocations and quadratic copying.
var opBytes = func() [][]byte {
	v := make([][]byte, len(operators))
	for i, op := range operators {
		v[i] = []byte(op)
	}
	return v
}()

// Error is a lexer diagnostic with a source location. File may be empty when
// the caller has no path; the rendered form still uses a placeholder file name
// so it stays in the standard file:line:col format.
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

type Lexer struct {
	file string
	src  []byte
	pos  int
	line int
	col  int
}

// Lex tokenizes src without attaching a file name to diagnostics.
func Lex(src string) ([]Tok, error) { return LexFile("", src) }

// LexFile tokenizes src and records path in every diagnostic.
func LexFile(path, src string) ([]Tok, error) {
	l := &Lexer{file: path, src: []byte(src), line: 1, col: 1}
	// A UTF-8 BOM at the very start is an encoding marker, not a source character.
	// Advance over its three bytes without emitting a token: the column stays byte-counted
	// from the line start, so source slices, formatter offsets and LSP conversions all
	// point at the first real character instead of the middle of the marker.
	if len(l.src) >= 3 && l.src[0] == 0xEF && l.src[1] == 0xBB && l.src[2] == 0xBF {
		l.advance()
		l.advance()
		l.advance()
	}
	var out []Tok
	for {
		t, err := l.next()
		if err != nil {
			return nil, err
		}
		out = append(out, t)
		if t.Kind == EOF {
			return out, nil
		}
	}
}

func (l *Lexer) at(off int) byte {
	if l.pos+off >= len(l.src) {
		return 0
	}
	return l.src[l.pos+off]
}

func (l *Lexer) advance() byte {
	c := l.src[l.pos]
	l.pos++
	if c == '\n' {
		l.line++
		l.col = 1
	} else {
		l.col++
	}
	return c
}

func (l *Lexer) err(format string, args ...any) error {
	return &Error{File: l.file, Line: l.line, Col: l.col, Msg: fmt.Sprintf(format, args...)}
}

func (l *Lexer) next() (Tok, error) {
	// Skip horizontal whitespace and '\r' (for CRLF line endings).
	for l.pos < len(l.src) {
		c := l.src[l.pos]
		if c == ' ' || c == '\t' || c == '\r' {
			l.advance()
			continue
		}
		break
	}
	if l.pos >= len(l.src) {
		return Tok{Kind: EOF, Line: l.line, Col: l.col}, nil
	}

	c := l.src[l.pos]
	line, col := l.line, l.col

	if c == '\n' {
		l.advance()
		return Tok{Kind: NL, Text: "\n", Line: line, Col: col}, nil
	}

	// Comments: '//' runs to end of line; '/* ... */' is non-nesting.
	if c == '/' && l.at(1) == '/' {
		for l.pos < len(l.src) && l.src[l.pos] != '\n' {
			l.advance()
		}
		return l.next()
	}
	if c == '/' && l.at(1) == '*' {
		l.advance()
		l.advance()
		for {
			if l.pos >= len(l.src) {
				return Tok{}, l.err("unterminated block comment")
			}
			if l.src[l.pos] == '*' && l.at(1) == '/' {
				l.advance()
				l.advance()
				return l.next()
			}
			l.advance()
		}
	}

	if c == '$' && l.at(1) == '"' {
		s, err := l.interpString()
		if err != nil {
			return Tok{}, err
		}
		return Tok{Kind: Interp, Text: s, Line: line, Col: col}, nil
	}

	if isNameStart(c) {
		var b strings.Builder
		for l.pos < len(l.src) && isNamePart(l.src[l.pos]) {
			b.WriteByte(l.advance())
		}
		word := b.String()
		if l.pos < len(l.src) && l.src[l.pos] >= 0x80 {
			r, _ := utf8.DecodeRune(l.src[l.pos:])
			if isLetterRune(r) {
				return Tok{}, l.err("non-ASCII character in identifier: %s", word+string(r))
			}
		}
		return Tok{Kind: Name, Text: word, Line: line, Col: col}, nil
	}

	if isDigit(c) {
		return l.number(line, col)
	}

	if c == '"' {
		s, err := l.quoted('"')
		if err != nil {
			return Tok{}, err
		}
		return Tok{Kind: Str, Text: s, Line: line, Col: col}, nil
	}
	if c == '\'' {
		s, err := l.quoted('\'')
		if err != nil {
			return Tok{}, err
		}
		rs := []rune(s)
		if len(rs) != 1 {
			return Tok{}, &Error{File: l.file, Line: line, Col: col, Msg: fmt.Sprintf("character literal must contain exactly one character, got %q", s)}
		}
		r := rs[0]
		if r >= 0xD800 && r <= 0xDFFF {
			return Tok{}, &Error{File: l.file, Line: line, Col: col, Msg: "surrogate code point is not a valid character literal"}
		}
		return Tok{Kind: Char, Text: s, Line: line, Col: col}, nil
	}

	rest := l.src[l.pos:]
	for i, op := range operators {
		if bytes.HasPrefix(rest, opBytes[i]) {
			for range op {
				l.advance()
			}
			return Tok{Kind: Op, Text: op, Line: line, Col: col}, nil
		}
	}
	if c >= 0x80 {
		r, _ := utf8.DecodeRune(l.src[l.pos:])
		if isLetterRune(r) {
			return Tok{}, l.err("non-ASCII character in identifier: %q", string(r))
		}
		return Tok{}, l.err("unexpected character %q", string(r))
	}
	return Tok{}, l.err("unexpected character %q", string(c))
}

// number scans a numeric literal: decimal digits, '_' separators, '0x' hexadecimal,
// an optional fractional part, and an optional scientific exponent (`e`/`E`). Binary and octal
// prefixes are not supported.
func (l *Lexer) number(line, col int) (Tok, error) {
	start := l.pos
	isHex := false
	if l.at(0) == '0' && (l.at(1) == 'x' || l.at(1) == 'X') {
		isHex = true
		l.advance()
		l.advance()
		// The prefix may be the last two bytes of the file: there is no digit to look at then,
		// and reading l.src[l.pos] would walk one past the end.
		if l.pos >= len(l.src) || !isHexDigit(l.src[l.pos]) {
			return Tok{}, l.err("expected hexadecimal digits after '0x'")
		}
		for l.pos < len(l.src) && (isHexDigit(l.src[l.pos]) || l.src[l.pos] == '_') {
			l.advance()
		}
	} else {
		intStart := l.pos
		for l.pos < len(l.src) && (isDigit(l.src[l.pos]) || l.src[l.pos] == '_') {
			l.advance()
		}
		// Reject multi-digit integer literals with a leading '0' (such as 0644) rather than silently treating them as decimal.
		raw := strings.ReplaceAll(string(l.src[intStart:l.pos]), "_", "")
		if len(raw) > 1 && raw[0] == '0' {
			return Tok{}, l.err("leading zero in integer literal %s is not allowed (octal literals are not supported)", string(l.src[intStart:l.pos]))
		}
	}
	isFloat := false
	if !isHex && l.pos < len(l.src) && l.src[l.pos] == '.' {
		// A trailing '.' not followed by a digit belongs to a member access rather than a float literal.
		if l.pos+1 < len(l.src) && isDigit(l.src[l.pos+1]) {
			isFloat = true
			l.advance()
			for l.pos < len(l.src) && (isDigit(l.src[l.pos]) || l.src[l.pos] == '_') {
				l.advance()
			}
		}
	}
	if !isHex && l.pos < len(l.src) && (l.src[l.pos] == 'e' || l.src[l.pos] == 'E') {
		isFloat = true
		l.advance()
		if l.pos < len(l.src) && (l.src[l.pos] == '+' || l.src[l.pos] == '-') {
			l.advance()
		}
		if l.pos >= len(l.src) || !isDigit(l.src[l.pos]) {
			return Tok{}, l.err("expected exponent digits in float literal")
		}
		for l.pos < len(l.src) && (isDigit(l.src[l.pos]) || l.src[l.pos] == '_') {
			l.advance()
		}
	}
	digits := string(l.src[start:l.pos])
	if l.pos < len(l.src) && (isNameStart(l.src[l.pos])) {
		r := l.src[l.pos]
		return Tok{}, l.err("invalid identifier suffix on numeric literal %s", digits+string(r))
	}
	return Tok{Kind: Num, Text: digits, Digits: digits, IsFloat: isFloat, Line: line, Col: col}, nil
}

// interpString scans a raw `$"..."` interpolated string literal, preserving literal escapes
// and nested `{...}` expressions (including quoted strings inside `{...}`).
func (l *Lexer) interpString() (string, error) {
	l.advance() // '$'
	l.advance() // opening '"'
	var b strings.Builder
	depth := 0
	for {
		if l.pos >= len(l.src) {
			return "", l.err("unterminated interpolated string literal")
		}
		c := l.advance()
		if depth == 0 {
			if c == '\n' {
				return "", l.err("unterminated interpolated string literal")
			}
			if c == '"' {
				return b.String(), nil
			}
			if c == '\\' {
				b.WriteByte(c)
				if l.pos >= len(l.src) {
					return "", l.err("unterminated escape sequence")
				}
				b.WriteByte(l.advance())
				continue
			}
			if c == '{' {
				if l.pos < len(l.src) && l.src[l.pos] == '{' {
					b.WriteByte('{')
					b.WriteByte(l.advance())
					continue
				}
				depth = 1
				b.WriteByte('{')
				continue
			}
			if c == '}' {
				if l.pos < len(l.src) && l.src[l.pos] == '}' {
					b.WriteByte('}')
					b.WriteByte(l.advance())
					continue
				}
				return "", l.err("unmatched '}' in interpolated string literal; write '}}' for a literal brace")
			}
			b.WriteByte(c)
			continue
		}
		// Inside `{...}` expression: track nested braces and string/char literals.
		if c == '"' || c == '\'' {
			q := c
			b.WriteByte(c)
			for {
				if l.pos >= len(l.src) || l.src[l.pos] == '\n' {
					return "", l.err("unterminated string literal inside interpolated expression")
				}
				sc := l.advance()
				b.WriteByte(sc)
				if sc == '\\' {
					if l.pos >= len(l.src) {
						return "", l.err("unterminated escape sequence")
					}
					b.WriteByte(l.advance())
					continue
				}
				if sc == q {
					break
				}
			}
			continue
		}
		if c == '{' {
			depth++
		} else if c == '}' {
			depth--
		}
		b.WriteByte(c)
	}
}

// quoted scans a string or character literal and decodes the supported escape sequences.
func (l *Lexer) quoted(quote byte) (string, error) {
	l.advance() // opening quote
	var b strings.Builder
	for {
		if l.pos >= len(l.src) || l.src[l.pos] == '\n' {
			return "", l.err("unterminated string literal")
		}
		c := l.advance()
		if c == quote {
			return b.String(), nil
		}
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if l.pos >= len(l.src) {
			return "", l.err("unterminated escape sequence")
		}
		switch n := l.advance(); n {
		case 'n':
			b.WriteByte('\n')
		case 'r':
			b.WriteByte('\r')
		case 't':
			b.WriteByte('\t')
		case '"':
			b.WriteByte('"')
		case '\\':
			b.WriteByte('\\')
		case 'u':
			if l.pos+4 > len(l.src) {
				return "", l.err("expected four hexadecimal digits after '\\u'")
			}
			var v int
			for i := 0; i < 4; i++ {
				h := l.src[l.pos+i]
				if !isHexDigit(h) {
					return "", l.err("expected four hexadecimal digits after '\\u'")
				}
				v = v*16 + hexVal(h)
			}
			l.pos += 4
			l.col += 4
			b.WriteRune(rune(v))
		default:
			return "", l.err("unknown escape sequence '\\%s'", string(n))
		}
	}
}

func isDigit(c byte) bool    { return c >= '0' && c <= '9' }
func isHexDigit(c byte) bool { return isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F') }
func isNameStart(c byte) bool {
	return c == '_' || c == '$' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
}
func isNamePart(c byte) bool { return isNameStart(c) || isDigit(c) }

// isLetterRune reports whether a non-ASCII rune falls in common Unicode letter
// or ideograph blocks so the lexer can diagnose non-ASCII identifiers without
// importing the full unicode tables.
func isLetterRune(r rune) bool {
	switch {
	case r >= 0x00C0 && r <= 0x024F: // Latin Extended
		return true
	case r >= 0x0400 && r <= 0x04FF: // Cyrillic
		return true
	case r >= 0x3040 && r <= 0x30FF: // Hiragana and Katakana
		return true
	case r >= 0x4E00 && r <= 0x9FFF: // CJK Unified Ideographs
		return true
	case r >= 0xAC00 && r <= 0xD7AF: // Hangul Syllables
		return true
	}
	return false
}

func hexVal(c byte) int {
	switch {
	case c <= '9':
		return int(c - '0')
	case c <= 'F':
		return int(c-'A') + 10
	default:
		return int(c-'a') + 10
	}
}
