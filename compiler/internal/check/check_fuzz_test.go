// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// Gate-1: continuous fuzzing of the semantic checker. Sources that fail to lex or parse are
// already covered by the two upstream targets; here only a successfully parsed tree reaches
// the checker. Type errors and other diagnostics are the expected result, panics are not.
package check

import (
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/parser"
)

func FuzzChecker(f *testing.F) {
	for _, seed := range []string{
		"let n:int = 3 + 4\nconsole.print(n)\n",
		"class A { n:int }\nlet a:A = new A(n: 1)\nconsole.print(a.n)\n",
		"method f(x:int):int { return x * 2 }\nlet n:int = f(3)\n",
		"let xs:list<int> = [1, 2]\nxs.add(3)\n",
		"let d:dict<string,int> = {\"a\": 1}\nconsole.print(d[\"a\"])\n",
		"",
	} {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 4096 {
			return
		}
		toks, err := lexer.Lex(string(data))
		if err != nil {
			return
		}
		file, err := parser.Parse("fuzz.nf", toks)
		if err != nil {
			return
		}
		_ = Run(&Program{Files: []*ast.File{file}, Entry: "fuzz.nf"})
	})
}
