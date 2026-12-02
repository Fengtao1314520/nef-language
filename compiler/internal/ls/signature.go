// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// signature.go is parameter help: inside `console.print(` or `twice(` the editor asks what this
// slot takes, and gets one signature line plus which slot the cursor is on. The signatures come
// from the same tables as hover and completion - Facts.Sigs for the functions and methods the
// program declares, StdSignature/StdParameters for the standard-library groups and built-ins,
// MemberSignature/MemberParameters for a member on a particular container. Nothing is copied here,
// so one change moves all three. Half-typed arguments count too: the text is completed per
// repair.go before the checker is asked. Only when the callee cannot be worked out is the answer
// "no help" - a guessed line on screen is worse than none.
package ls

import (
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/lexer"
)

// ParameterInformation is one slot in a signature: the text shown for it.
type ParameterInformation struct {
	Label string `json:"label"`
}

// SignatureInformation is one signature line: the whole line plus each slot.
type SignatureInformation struct {
	Label      string                 `json:"label"`
	Parameters []ParameterInformation `json:"parameters,omitempty"`
}

// SignatureHelp is the reply: the candidate signatures, which one is active, and which
// parameter the cursor sits on.
type SignatureHelp struct {
	Signatures      []SignatureInformation `json:"signatures"`
	ActiveSignature int                    `json:"activeSignature"`
	ActiveParameter int                    `json:"activeParameter"`
}

// SignatureHelpInfo answers the parameter help for the call the cursor is inside; nil when the
// callee cannot be worked out.
func SignatureHelpInfo(path, text string, at Position) *SignatureHelp {
	src := newChecked(path, text)
	if src.facts == nil {
		return nil
	}
	open, commas, ok := src.enclosingCall(at)
	if !ok {
		return nil
	}
	label, params := src.calleeSignature(open)
	if label == "" {
		return nil
	}
	sig := SignatureInformation{Label: label}
	for _, p := range params {
		sig.Parameters = append(sig.Parameters, ParameterInformation{Label: p})
	}
	active := commas
	if len(params) == 0 {
		active = 0
	} else if active > len(params)-1 {
		active = len(params) - 1
	}
	return &SignatureHelp{Signatures: []SignatureInformation{sig}, ActiveParameter: active}
}

// enclosingCall walks back from the cursor to the left parenthesis around it, counting the
// same-level commas on the way. It returns that parenthesis's index in the token list.
func (s source) enclosingCall(at Position) (int, int, bool) {
	depth, commas := 0, 0
	for i := len(s.toks) - 1; i >= 0; i-- {
		t := s.toks[i]
		if t.Kind == lexer.EOF {
			continue
		}
		if !s.tokenBefore(t, at) {
			continue
		}
		if t.Kind != lexer.Op {
			continue
		}
		switch t.Text {
		case ")", "]", "}":
			depth++
		case "(":
			if depth == 0 {
				return i, commas, true
			}
			depth--
		case ",":
			if depth == 0 {
				commas++
			}
		}
	}
	return 0, 0, false
}

// tokenBefore says a token lies wholly to the left of the cursor. The protocol counts columns
// in UTF-16 units and the lexer in characters, so this converts once on that line. A token starting
// at the cursor's own column does not count: the editor closes a parenthesis it inserted, leaving
// the cursor in between, and treating that right parenthesis as already passed would make the walk
// back miss the opening parenthesis around the cursor - parameter help would vanish.
func (s source) tokenBefore(t lexer.Tok, at Position) bool {
	if t.Line-1 != at.Line {
		return t.Line-1 < at.Line
	}
	return s.u16Col(t.Line, t.Col) < at.Character
}

// calleeSignature reads the name in front of that parenthesis and returns its signature line
// plus each slot. All three spellings land here: `twice(`, `console.print(`, and `xs.add(` - the
// last being a member on a particular container.
func (s source) calleeSignature(open int) (string, []string) {
	if open <= 0 || open >= len(s.toks) {
		return "", nil
	}
	name := s.toks[open-1]
	if name.Kind != lexer.Name {
		return "", nil
	}
	// `group.action(` and `value.method(`: the name before the dot decides which route to take.
	if open >= 3 && s.toks[open-2].Kind == lexer.Op && s.toks[open-2].Text == "." {
		recv := s.toks[open-3]
		if recv.Kind != lexer.Name {
			return "", nil
		}
		if check.IsGroup(recv.Text) {
			dot := recv.Text + "." + name.Text
			return check.StdSignature(dot), check.StdParameters(dot)
		}
		t := receiverType(s.facts, recv.Line, recv.Col, recv.Text)
		if t.Kind == check.ErrT {
			return "", nil
		}
		if label := check.MemberSignature(t, name.Text); label != "" {
			return label, check.MemberParameters(t, name.Text)
		}
		// Which instance a generic method call landed on is recorded by position during checking (`Cell<int>.take<string>`):
		// the hint needs that instance's signature, not the template's.
		// The checker recorded which instance this generic method call lands on, by position
		// (`Cell<int>.take<string>`): parameter help wants that signature, not the template's.
		if key, ok := s.facts.CallAt(name.Line, name.Col); ok {
			if label := s.facts.Signature(key); label != "" {
				return label, s.facts.SignatureParams(key)
			}
		}
		// A method on a concrete type (`p.open(`): the signature table keys on "Type.method", with the package root for package items.
		key := s.methodKey(t, name.Text)
		if key == "" {
			return "", nil
		}
		return s.facts.Signature(key), s.facts.SignatureParams(key)
	}
	if key, ok := s.facts.CallAt(name.Line, name.Col); ok {
		// The same applies to top-level functions: `twice(1)` should hint `twice(v: int): int`.
		// Top-level functions follow the same rule: twice(1) should read twice(v: int): int.
		if label := s.facts.Signature(key); label != "" {
			return label, s.facts.SignatureParams(key)
		}
	}
	key := sigKeyFrom(s.facts, name.Text, s.path)
	if key == "" {
		return "", nil
	}
	return s.facts.Signature(key), s.facts.SignatureParams(key)
}

// methodKey looks a method up by its receiver's type name and the method name, trying both
// spellings when the type carries a package root.
func (s source) methodKey(t check.Type, name string) string {
	for _, owner := range []string{t.Name, check.BareName(t.Name)} {
		if owner == "" {
			continue
		}
		key := owner + "." + name
		if s.facts.Signature(key) != "" {
			return key
		}
	}
	return ""
}
