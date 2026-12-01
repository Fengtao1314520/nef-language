// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// bilingual_test.go pins the "bilingual comments" convention.
//
// Three places each check one thing:
//
//	In compiler/, the Chinese comment block above a top-level declaration or file header must be
//	followed by an English block starting with `// en: `;
//	In the two webtest/libs packages, exported declarations must have en: in their comments, and
//	the two facade files must also have an Example: section;
//	The ten sample programs in samples/ must have en: in their file headers (this file is itself
//	a usage example, so no separate example is required).
//
// The Go check is per-directory: a directory enters bilingualDone only when it is fully done,
// and once in, a single miss fails. Directories not yet in the table are counted but not judged,
// so progress is visible without hiding unfinished work.
package main

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// bilingualDone lists the Go directories (relative to compiler/) whose English sections are
// complete.
var bilingualDone = []string{
	"cmd/nf",
	"internal/ast",
	"internal/check",
	"internal/codegen",
	"internal/dap",
	"internal/debug",
	"internal/exetest",
	"internal/ir",
	"internal/lexer",
	"internal/lower",
	"internal/ls",
	"internal/parser",
	"internal/pe",
	"internal/pkgfmt",
	"internal/pkgload",
	"internal/rtfloat",
	"internal/rtjson",
	"internal/rtre",
	"internal/runtime",
	"internal/x64",
}

// All three markers are searched line by line: a comment is a run of lines, and the en: line is
// never the first. In Go regex, ^ matches only the start of the whole string by default; without
// (?m) it would look at the first line only.
var goEnMark = regexp.MustCompile(`(?m)^\s*//\s*en:`)
var nfEnMark = regexp.MustCompile(`(?m)^\s*//\s*en:`)
var nfEgMark = regexp.MustCompile(`(?m)^\s*//\s*(Example:)`)
var goDecl = regexp.MustCompile(`^(func|type|var|const|package)\b`)
var nfExport = regexp.MustCompile(`^export (class|method|const|type) (\w+)`)
var nfMember = regexp.MustCompile(`^    method (\w+)`)

func TestGoTopCommentsAreBilingual(t *testing.T) {
	root := filepath.Join(repoRoot(t), "compiler")
	done := map[string]bool{}
	for _, d := range bilingualDone {
		done[filepath.ToSlash(d)] = true
	}
	missing := map[string]int{}
	checked := map[string]int{}
	var walk func(dir string)
	walk = func(dir string) {
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("cannot read %s: %v", dir, err)
		}
		for _, e := range entries {
			p := filepath.Join(dir, e.Name())
			if e.IsDir() {
				if e.Name() != "testdata" {
					walk(p)
				}
				continue
			}
			if !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
				continue
			}
			rel := filepath.ToSlash(strings.TrimPrefix(p, root+string(os.PathSeparator)))
			rel = strings.TrimPrefix(rel, "compiler/")
			list := strings.Split(rel, "/")
			dirRel := strings.Join(list[:len(list)-1], "/")
			for _, b := range topBlocks(p) {
				if !done[dirRel] {
					continue
				}
				checked[dirRel] += 1
				if !b.hasEn {
					missing[dirRel]++
					t.Errorf("%s: %s has no English section (needs a // en: ... line): %s:%d", dirRel, b.decl, rel, b.line)
				}
			}
		}
	}
	walk(root)
	left := 0
	for _, d := range allGoDirs(t, root) {
		if !done[d] {
			left++
		}
	}
	t.Logf("%d blocks in opened directories, each verified; %d directories not yet opened", sum(checked), left)
}

func sum(m map[string]int) int {
	n := 0
	for _, v := range m {
		n += v
	}
	return n
}

type block struct {
	decl  string
	line  int
	hasEn bool
}

// topBlocks takes the comment blocks above top-level declarations and file headers in a .go
// file. The rule is the plainest go/ast reading: consecutive line comments immediately followed
// by func/type/var/const/package, with a blank line or the start of the file before the block
// (stray comments in the middle of code do not count; those are for a single line of code).
func topBlocks(path string) []block {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	lines := strings.Split(string(raw), "\n")
	var out []block
	for i := 0; i < len(lines); i++ {
		if !strings.HasPrefix(strings.TrimSpace(lines[i]), "//") {
			continue
		}
		j := i
		for j < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[j]), "//") {
			j++
		}
		if j >= len(lines) || !goDecl.MatchString(strings.TrimSpace(lines[j])) {
			i = j
			continue
		}
		if i > 0 && strings.TrimSpace(lines[i-1]) != "" && !strings.HasPrefix(strings.TrimSpace(lines[i-1]), "//") {
			i = j
			continue
		}
		seg := strings.Join(lines[i:j], "\n")
		out = append(out, block{
			decl:  strings.TrimSpace(lines[j]),
			line:  i + 1,
			hasEn: goEnMark.MatchString(seg),
		})
		i = j
	}
	return out
}

func allGoDirs(t *testing.T, root string) []string {
	seen := map[string]bool{}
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
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		rel := strings.TrimPrefix(filepath.ToSlash(p), filepath.ToSlash(root)+"/")
		rel = strings.TrimPrefix(rel, "compiler/")
		i := strings.LastIndex(rel, "/")
		if i > 0 {
			seen[rel[:i]] = true
		}
		return nil
	})
	if err != nil {
		t.Fatalf("cannot walk compiler/: %v", err)
	}
	out := make([]string, 0, len(seen))
	for d := range seen {
		out = append(out, d)
	}
	sort.Strings(out)
	return out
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

// TestWebTestExportsAreBilingual checks the two packages' facades: exported declarations must
// have English and examples.
func TestWebTestExportsAreBilingual(t *testing.T) {
	root := filepath.Join(repoRoot(t), "webtest", "libs")
	facades := map[string]bool{
		filepath.Join(root, "web_test", "web_test.nf"): true,
		filepath.Join(root, "test_run", "test_run.nf"): true,
	}
	var files []string
	for _, dir := range []string{"web_test", "test_run"} {
		fs, err := filepath.Glob(filepath.Join(root, dir, "*.nf"))
		if err != nil {
			t.Fatalf("cannot find package %s: %v", dir, err)
		}
		files = append(files, fs...)
	}
	sort.Strings(files)
	total := 0
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("cannot read %s: %v", f, err)
		}
		lines := strings.Split(string(raw), "\n")
		cls := ""
		for i, l := range lines {
			isExport := nfExport.MatchString(l)
			isMember := cls != "" && nfMember.MatchString(l)
			if m := nfExport.FindStringSubmatch(l); m != nil && m[1] == "class" {
				cls = m[2]
			} else if strings.HasPrefix(l, "}") {
				cls = ""
			}
			if !isExport && !isMember {
				continue
			}
			k := i - 1
			for k >= 0 && strings.HasPrefix(strings.TrimSpace(lines[k]), "//") {
				k--
			}
			seg := strings.Join(lines[k+1:i], "\n")
			if !nfEnMark.MatchString(seg) {
				t.Errorf("%s line %d: exported declaration has no English: %s", filepath.Base(f), i+1, strings.TrimSpace(l))
			}
			total++
			if !facades[f] {
				continue // internal helpers (frame.nf and wire.nf) need English only: they are not callable from outside, so an example would not be copyable
			}
			if !nfEgMark.MatchString(seg) {
				t.Errorf("%s line %d: facade declaration has no Example: section: %s", filepath.Base(f), i+1, strings.TrimSpace(l))
			}
		}
	}
	if total < 90 {
		t.Fatalf("only %d exported declarations found; the reading is probably wrong", total)
	}
	t.Logf("all %d exported declarations in the two webtest packages have English; the two facades also have examples", total)
}

// TestSampleHeadersAreBilingual checks the file headers of the ten sample programs.
func TestSampleHeadersAreBilingual(t *testing.T) {
	dir := filepath.Join(repoRoot(t), "samples")
	fs, err := filepath.Glob(filepath.Join(dir, "*.nf"))
	if err != nil || len(fs) == 0 {
		t.Fatalf("cannot find the sample programs in samples/: %v", err)
	}
	for _, f := range fs {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("cannot read %s: %v", f, err)
		}
		lines := strings.Split(string(raw), "\n")
		i := 0
		for i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "//") {
			i++
		}
		if i == 0 {
			t.Errorf("%s has no file header comment: every sample program must have a Chinese segment and a `// en:` segment at the top", filepath.Base(f))
			continue
		}
		if !strings.Contains(strings.Join(lines[:i], "\n"), "// en:") {
			t.Errorf("the file header of %s has no English segment", filepath.Base(f))
		}
	}
}
