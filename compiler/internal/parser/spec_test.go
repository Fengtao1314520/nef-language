// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package parser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"neflang.org/nf/internal/lexer"
)

// TestSpecCodeBlocks takes every ```nef code block in the local spec text and runs it through
// the lexer and parser. The shapes written in the spec must be notations the compiler
// recognizes; this test pins the constraint between the spec and the implementation.
//
// This test reads the local spec text; a public checkout does not carry this copy. The same
// thing on the site is done by `site/tools-site/check-site.mjs` - it sends every ```nf block on
// the site through the compiler for real. So here two situations are distinguished: if the
// directory containing the spec text does not exist at all, it is a public repository checkout,
// skip and explain; if the directory is there but the file cannot be read, something is wrong
// locally, and the test must fail - once this constraint quietly breaks, it cannot be found.
func TestSpecCodeBlocks(t *testing.T) {
	specPath := filepath.Join("..", "..", "..", "internaldocs", "001_SPEC.md")
	src, err := os.ReadFile(specPath)
	if err != nil {
		if os.IsNotExist(err) {
			if _, dirErr := os.Stat(filepath.Join("..", "..", "..", "internaldocs")); os.IsNotExist(dirErr) {
				t.Skip("this checkout does not have the full spec text (the public repository does not carry it): the ```nf blocks on the site are run through the compiler segment by segment by site/tools-site/check-site.mjs, which is the same thing done on the public side")
			}
		}
		t.Fatalf("cannot read the spec file, so this test is not testing anything: %v", err)
	}
	blocks := specBlocks(string(src))
	if len(blocks) < 20 {
		t.Fatalf("only %d nef code blocks were cut from %s, the cutting is probably wrong", len(blocks), specPath)
	}
	seenFragment := 0
	for i, b := range blocks {
		if isFragment(b) {
			seenFragment++
			continue
		}
		toks, lerr := lexer.Lex(b)
		if lerr != nil {
			t.Errorf("block %d has a lexer error: %v\n%s", i+1, lerr, head(b))
			continue
		}
		if _, perr := Parse("spec.nf", toks); perr != nil {
			t.Errorf("block %d has a parser error: %v\n%s", i+1, perr, head(b))
		}
	}
	t.Logf("%d blocks in total, of which %d are fragments (skipped)", len(blocks), seenFragment)
}

func filepath_(parts ...string) ([]byte, error) {
	return os.ReadFile(strings.Join(cleanParts(parts), "/"))
}

func cleanParts(parts []string) []string {
	var out []string
	for _, p := range parts {
		out = append(out, p)
	}
	return out
}

// specBlocks 切出所有 ```nef 围栏里的内容。
func specBlocks(md string) []string {
	var out []string
	lines := strings.Split(md, "\n")
	var cur []string
	in := false
	for _, ln := range lines {
		t := strings.TrimSpace(ln)
		switch {
		case !in && t == "```nef":
			in, cur = true, nil
		case in && t == "```":
			in = false
			out = append(out, strings.Join(cur, "\n"))
		case in:
			cur = append(cur, ln)
		}
	}
	return out
}

// isFragment 识别那些只写了半句的代码块：规范里用来说明形状的片段。
func isFragment(b string) bool {
	s := strings.TrimSpace(b)
	if s == "" {
		return true
	}
	// 以赋值或表达式开头、没有语句结构的，算片段
	if strings.Contains(s, "\u0000占位") {
		return true
	}
	// 带中文"一类的"、`...` 省略号说明是形状示意
	if strings.Contains(s, "...") || strings.Contains(s, "一类") {
		return true
	}
	// 括号明显配不平
	if strings.Count(s, "{") != strings.Count(s, "}") {
		return true
	}
	return false
}

func head(s string) string {
	if len(s) > 160 {
		return s[:160] + "…"
	}
	return s
}
