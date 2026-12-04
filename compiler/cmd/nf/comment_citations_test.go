// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// comment_citations_test.go pins a rule: code comments must not cite spec sections, ruling
// numbers, or internal document paths.
//
// Comments should say what this code does, why it does it that way, and when it does not hold.
// The spec and decision records are a different layer of material: they are not in the public
// repository, readers cannot click to them; writing them into comments is neither verifiable nor
// will they become false references after rules change. So this rule rejects them uniformly;
// one occurrence fails, printing file and line.
//
// The scan scope is this batch of code files with changed comments: compiler/ .go (excluding
// testdata, those are compiler input samples), samples/ and webtest/ .nf, vscode .ts and .mjs,
// site/tools-site .mjs.
// Only the comment part is looked at: whole-line comments (// at line start) and the trailing
// comment after a code line. String literals do not participate - error messages and test
// expectations are part of the interface and assertions, this rule does not reach them, and
// should not touch them.
//
// Glossary terms (hand over, read away, take away, owner, handle, borrow) are not in the
// rejection list: they are the terms this project has settled on, and comments must use the same
// vocabulary as other material.
package main

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// citationPatterns are the spellings rejected in comments. Both the Chinese and English
// forms are listed so legacy sources are still caught.
var citationPatterns = []*regexp.Regexp{
	regexp.MustCompile(`§`),
	regexp.MustCompile(`\bSPEC\b`),
	regexp.MustCompile(`\bthe spec\b`),
	regexp.MustCompile(`决定记录`),
	regexp.MustCompile(`裁定记录`),
	regexp.MustCompile(`开发日志`),
	regexp.MustCompile(`里程碑`),
	regexp.MustCompile(`性能基线`),
	regexp.MustCompile(`中间码文档`),
	regexp.MustCompile(`编译器文档`),
	regexp.MustCompile(`文法文档`),
	regexp.MustCompile(`运行期例程文档`),
	regexp.MustCompile(`示例程序文档`),
	regexp.MustCompile(`测试与检查文档`),
	regexp.MustCompile(`internaldocs`),
	regexp.MustCompile(`docs/0\d\d`),
	regexp.MustCompile(`第 \d+ 条`),
	regexp.MustCompile(`第 \d+ 判`),
	regexp.MustCompile(`ruling \d+`),
	regexp.MustCompile(`decision log`),
	regexp.MustCompile(`development journal`),
	regexp.MustCompile(`performance baseline`),
	regexp.MustCompile(`intermediate-code document`),
	regexp.MustCompile(`release procedure document`),
	regexp.MustCompile(`compiler document`),
	regexp.MustCompile(`grammar document`),
	regexp.MustCompile(`testing document`),
	regexp.MustCompile(`sample program document`),
}

// commentPart takes the part of a line that belongs to a comment: a whole-line comment returns
// the full line, a code line returns the content after the first `//` not inside quotes, or an
// empty string if none.
func commentPart(line string) string {
	t := strings.TrimSpace(line)
	if strings.HasPrefix(t, "//") {
		return t
	}
	var quote byte
	for i := 0; i < len(line)-1; i++ {
		c := line[i]
		if quote != 0 {
			if c == '\\' {
				i++
				continue
			}
			if c == quote {
				quote = 0
			}
			continue
		}
		if c == '"' || c == '\'' || c == '`' {
			quote = c
			continue
		}
		if c == '/' && line[i+1] == '/' {
			return strings.TrimSpace(line[i:])
		}
	}
	return ""
}

func TestCommentsDoNotCiteSpecOrInternalDocs(t *testing.T) {
	root := repoRoot(t)
	var files []string

	compilerDir := filepath.Join(root, "compiler")
	if err := filepath.Walk(compilerDir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(p, ".go") {
			files = append(files, p)
		}
		return nil
	}); err != nil {
		t.Fatalf("走不动 compiler/：%v", err)
	}

	for _, dir := range []string{"samples", "webtest", filepath.Join("vscode", "src"), filepath.Join("vscode", "tools"), filepath.Join("site", "tools-site")} {
		if err := filepath.Walk(filepath.Join(root, dir), func(p string, info os.FileInfo, err error) error {
			if err != nil {
				return err
			}
			if info.IsDir() {
				return nil
			}
			if strings.HasSuffix(p, ".nf") || strings.HasSuffix(p, ".ts") || strings.HasSuffix(p, ".mjs") {
				files = append(files, p)
			}
			return nil
		}); err != nil {
			t.Fatalf("走不动 %s：%v", dir, err)
		}
	}

	seen := map[string]bool{}
	var uniq []string
	for _, p := range files {
		// This file itself contains the banned spellings (it uses them to perform the check), so it is excluded from the scan.
		if filepath.Base(p) == "comment_citations_test.go" {
			continue
		}
		if seen[p] {
			continue
		}
		seen[p] = true
		uniq = append(uniq, p)
	}
	sort.Strings(uniq)

	hits := 0
	perFile := map[string]int{}
	for _, p := range uniq {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("读不到 %s：%v", p, err)
		}
		rel := strings.TrimPrefix(filepath.ToSlash(p), filepath.ToSlash(root)+"/")
		for i, line := range strings.Split(string(raw), "\n") {
			comment := commentPart(line)
			if comment == "" {
				continue
			}
			for _, re := range citationPatterns {
				if re.MatchString(comment) {
					hits++
					perFile[rel]++
					t.Errorf("%s:%d 注释里引用了规范或内部文档（%s）：%s", rel, i+1, re.String(), comment)
					break
				}
			}
		}
	}
	t.Logf("扫了 %d 个文件，命中 %d 处，分布在 %d 个文件里", len(uniq), hits, len(perFile))
}
