// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import (
	"fmt"
	"strconv"
	"strings"

	"neflang.org/nf/internal/ast"
)

type constValKey struct {
	typ string
	val string
}

type constOrigin struct {
	name string
	file string
	line int
	col  int
}

// Lint runs non-blocking static style and hygiene checks on a parsed program.
// Warnings returned by Lint must never cause a non-zero exit code on valid 1.x code.
func Lint(p *Program) []*Error {
	if p == nil {
		return nil
	}
	var warns []*Error
	for _, f := range p.Files {
		seen := make(map[constValKey]constOrigin)
		for _, def := range f.Defs {
			d, ok := def.(*ast.Decl)
			if !ok || !d.IsConst || d.Value == nil {
				continue
			}
			typName := constTypeName(d.Typ)
			val, ok := evalNumericConst(d.Value, typName)
			if !ok {
				continue
			}
			key := constValKey{typ: typName, val: val}
			pos := d.Where()
			if prev, dup := seen[key]; dup {
				warns = append(warns, &Error{
					File: f.Path,
					Line: pos.Line,
					Col:  pos.Col,
					Msg:  fmt.Sprintf("duplicate const value %s (same as '%s')", val, prev.name),
					Related: []RelatedInfo{{
						File: prev.file,
						Line: prev.line,
						Col:  prev.col,
						Msg:  fmt.Sprintf("previous const '%s' declared here", prev.name),
					}},
				})
				continue
			}
			seen[key] = constOrigin{
				name: d.NameText,
				file: f.Path,
				line: pos.Line,
				col:  pos.Col,
			}
		}
	}
	return warns
}

func constTypeName(t ast.Type) string {
	if nt, ok := t.(*ast.NamedType); ok {
		return nt.Name
	}
	return ""
}

func evalNumericConst(e ast.Expr, typName string) (string, bool) {
	sign := 1
	for {
		if u, ok := e.(*ast.Unary); ok {
			if u.Op == "-" {
				sign = -sign
				e = u.What
				continue
			}
			if u.Op == "+" {
				e = u.What
				continue
			}
		}
		break
	}
	lit, ok := e.(*ast.Lit)
	if !ok {
		return "", false
	}
	switch lit.Kind {
	case "int":
		n, err := parseIntLiteral(lit.Text)
		if err != nil {
			return "", false
		}
		if sign < 0 {
			n = -n
		}
		return strconv.FormatInt(n, 10), true
	case "float":
		f, err := strconv.ParseFloat(strings.ReplaceAll(lit.Text, "_", ""), 64)
		if err != nil {
			return "", false
		}
		if sign < 0 {
			f = -f
		}
		if f == 0 {
			f = 0 // Normalize -0.0 and 0.0 to the same canonical value.
		}
		return strconv.FormatFloat(f, 'g', -1, 64), true
	default:
		_ = typName
		return "", false
	}
}

func parseIntLiteral(text string) (int64, error) {
	clean := strings.ReplaceAll(text, "_", "")
	return strconv.ParseInt(clean, 0, 64)
}
