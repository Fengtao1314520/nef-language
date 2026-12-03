// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// Gate-1: continuous fuzzing of the lexer. Every NF source file enters through Lex, so a
// panic here stops the compiler before any other layer runs. Errors are the expected
// outcome for arbitrary bytes; a panic is not.
package lexer

import "testing"

func FuzzLexer(f *testing.F) {
	for _, seed := range []string{
		"let n:int = 3 + 4\n",
		"let s:string = \"a\\nb\" // tail\n",
		"class A { n:int }\nconsole.print(1)\n",
		"",
		"0xFF 1.25e-3 '中' ~ &\n",
		"\xff\xfe\x00\"unterminated\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			return // keep each iteration cheap; long inputs add no new token shapes here
		}
		_, _ = Lex(string(data))
	})
}
