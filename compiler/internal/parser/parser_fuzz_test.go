// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// Gate-1: continuous fuzzing of the parser. The lexer runs first so the fuzzer reaches real
// token streams, including malformed ones; a rejected source is fine, a panic is not.
package parser

import (
	"testing"

	"neflang.org/nf/internal/lexer"
)

func FuzzParser(f *testing.F) {
	for _, seed := range []string{
		"let n:int = 3 + 4\n",
		"method add(a:int, b:int):int { return a + b }\n",
		"class A { n:int }\nfor (i:int from 0 until 3) { console.print(i) }\n",
		"let s:string = \"abc\"\n",
		"if (true) { } else { }\n",
		"",
		"let = ( ] } \"\n",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			return
		}
		toks, err := lexer.Lex(string(data))
		if err != nil {
			return // the lexer has its own fuzz target
		}
		_, _ = Parse("fuzz.nf", toks)
	})
}
