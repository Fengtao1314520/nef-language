// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// repair.go handles half-typed text: with a parenthesis or brace still open, the parser stops,
// and then the outline, folding, semantic colours and parameter hints have nothing to show - which
// is the normal state while typing. The step is narrow: count the unmatched open brackets using the
// lexer's tokens and append the matching closers at the end, in reverse order, then run the front
// end again. The appended tokens sit after the original text, so every existing token keeps its
// line and column and all four answers stay aligned with what is on screen. This only gives the
// editor something to show; the compiler and `nf check` still read the real text and still report
// the missing bracket.
package ls

import (
	"strings"

	"neflang.org/nf/internal/lexer"
)

// closeOpenBrackets appends the unmatched closing brackets; text that balances comes back
// unchanged.
func closeOpenBrackets(text string) string {
	toks, err := lexer.Lex(text)
	if err != nil {
		// Lexing itself fails (an unterminated string): appending brackets cannot help, so the
		// text is handed to the front end as-is to report the error.
		return text
	}
	var open []string
	for _, t := range toks {
		if t.Kind != lexer.Op {
			continue
		}
		switch t.Text {
		case "(", "{", "[":
			open = append(open, t.Text)
		case ")", "}", "]":
			if n := len(open); n > 0 && pairs(open[n-1], t.Text) {
				open = open[:n-1]
			}
		}
	}
	if len(open) == 0 {
		return text
	}
	var b strings.Builder
	b.WriteString(text)
	if !strings.HasSuffix(text, "\n") {
		b.WriteByte('\n')
	}
	for i := len(open) - 1; i >= 0; i-- {
		b.WriteString(closerOf(open[i]))
		b.WriteByte('\n')
	}
	return b.String()
}

func pairs(open, closeWith string) bool {
	return closerOf(open) == closeWith
}

func closerOf(open string) string {
	switch open {
	case "(":
		return ")"
	case "{":
		return "}"
	case "[":
		return "]"
	}
	return ""
}
