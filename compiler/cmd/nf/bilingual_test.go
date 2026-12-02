// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// bilingual_test.go guards the pure-English source comment convention.
//
// The old regime required a translated line beneath every Chinese comment. That regime is
// retired: comments now stand on their own as plain technical English. These checks reject
// Han characters and leftover bilingual markers inside comments, in three areas:
//
//   - Go sources under compiler/ (testdata is compiler input, not source, and is excluded);
//   - the Nef sources of the two webtest/libs packages;
//   - the sample programs.
//
// The license-header check is an independent compliance guard and stays as it was. String
// literals are out of scope everywhere: diagnostics and test fixtures belong to other checks.
package main

import (
	"go/scanner"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

var (
	// hanRe matches CJK ideographs; any of them in a source comment is a violation.
	hanRe = regexp.MustCompile(`\p{Han}`)
	// bilingualMark matches the retired translation line, case-insensitively.
	bilingualMark = regexp.MustCompile(`(?mi)^\s*//\s*en\s*:`)
)

type commentLine struct {
	line int
	text string
}

// goComments returns every comment in a Go source file with its 1-based line number. Using
// go/scanner keeps string literals out of the result; only real comment tokens are inspected.
func goComments(path string, src []byte) []commentLine {
	var out []commentLine
	fset := token.NewFileSet()
	file := fset.AddFile(path, fset.Base(), len(src))
	var s scanner.Scanner
	s.Init(file, src, nil, scanner.ScanComments)
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		if tok == token.COMMENT {
			out = append(out, commentLine{line: fset.Position(pos).Line, text: lit})
		}
	}
	return out
}

// commentReasons describes why a comment fails the pure-English rule.
func commentReasons(text string) []string {
	var reasons []string
	if hanRe.MatchString(text) {
		reasons = append(reasons, "contains Han characters")
	}
	if bilingualMark.MatchString(text) {
		reasons = append(reasons, "contains a retired translation marker")
	}
	return reasons
}

// reportFindings prints at most max findings and always reports the total count.
func reportFindings(t *testing.T, label string, findings []string, max int) {
	if len(findings) == 0 {
		return
	}
	shown := findings
	if len(shown) > max {
		shown = shown[:max]
	}
	t.Errorf("%s: %d non-English comment findings (showing %d):\n%s",
		label, len(findings), len(shown), strings.Join(shown, "\n"))
}

// TestGoTopCommentsAreBilingual is now the pure-English Go comment guard. The historical name is
// kept so existing CI invocations continue to select it.
func TestGoTopCommentsAreBilingual(t *testing.T) {
	root := filepath.Join(repoRoot(t), "compiler")
	var findings []string
	files := 0
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		rel, err := filepath.Rel(root, p)
		if err != nil {
			return err
		}
		src, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files++
		for _, c := range goComments(p, src) {
			text := strings.ReplaceAll(c.text, "\r\n", "\n")
			for _, reason := range commentReasons(text) {
				where := filepath.ToSlash(rel) + ":" + strconv.Itoa(c.line)
				findings = append(findings, where+" comment "+reason)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("cannot walk compiler/: %v", err)
	}
	reportFindings(t, "Go source comments", findings, 80)
	t.Logf("scanned comments in %d Go files", files)
}

// TestGoFilesCarryLicenseHeaders checks the first line of every .go file in compiler/.
// All .go files in compiler/ already carry the license header per the template in
// nef-licensing/templates/FILE_HEADER.txt; this check guards new files going forward: a single
// miss fails, without waiting for an external compliance scanner. Contents of testdata/ are
// compiler input samples and are excluded.
func TestGoFilesCarryLicenseHeaders(t *testing.T) {
	root := filepath.Join(repoRoot(t), "compiler")
	mark := "// Copyright 2026 Feng Tao (Nate)"
	var missing []string
	seen := 0
	err := filepath.Walk(root, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		if info.IsDir() {
			if info.Name() == "testdata" {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".go") {
			return nil
		}
		seen++
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if !strings.HasPrefix(string(raw), mark) {
			missing = append(missing, strings.TrimPrefix(filepath.ToSlash(p), filepath.ToSlash(root)+"/"))
		}
		return nil
	})
	if err != nil {
		t.Fatalf("cannot walk compiler/: %v", err)
	}
	if len(missing) > 0 {
		t.Errorf("%d .go files missing the license header line: %s", len(missing), strings.Join(missing, " "))
	}
	t.Logf("all %d .go files in compiler/ carry the license header", seen)
}

// TestWebTestExportsAreBilingual is now the pure-English guard for the two webtest/libs
// packages. The historical name is kept for CI continuity.
func TestWebTestExportsAreBilingual(t *testing.T) {
	root := filepath.Join(repoRoot(t), "webtest", "libs")
	var files []string
	for _, dir := range []string{"web_test", "test_run"} {
		fs, err := filepath.Glob(filepath.Join(root, dir, "*.nf"))
		if err != nil {
			t.Fatalf("cannot find package %s: %v", dir, err)
		}
		files = append(files, fs...)
	}
	if len(files) == 0 {
		t.Fatal("no .nf files found under webtest/libs")
	}
	sort.Strings(files)
	var findings []string
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("cannot read %s: %v", f, err)
		}
		for i, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			comment := strings.TrimSpace(line)
			if !strings.HasPrefix(comment, "//") {
				continue
			}
			for _, reason := range commentReasons(comment) {
				where := filepath.Base(f) + ":" + strconv.Itoa(i+1)
				findings = append(findings, where+" comment "+reason)
			}
		}
	}
	reportFindings(t, "webtest comment", findings, 80)
	t.Logf("scanned comments in %d webtest/library files", len(files))
}

// TestSampleHeadersAreBilingual is now the pure-English guard for sample programs. The
// historical name is kept for CI continuity.
func TestSampleHeadersAreBilingual(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "samples")
	fs, err := filepath.Glob(filepath.Join(dir, "*.nf"))
	if err != nil || len(fs) == 0 {
		t.Fatalf("cannot find the sample programs in samples/: %v", err)
	}
	var findings []string
	for _, f := range fs {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("cannot read %s: %v", f, err)
		}
		for i, line := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
			comment := strings.TrimSpace(line)
			if !strings.HasPrefix(comment, "//") {
				continue
			}
			for _, reason := range commentReasons(comment) {
				where := filepath.Base(f) + ":" + strconv.Itoa(i+1)
				findings = append(findings, where+" comment "+reason)
			}
		}
	}
	reportFindings(t, "sample comment", findings, 80)
	t.Logf("scanned comments in %d sample programs", len(fs))
}
