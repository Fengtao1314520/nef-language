// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// Published files must not cite material that stays local. The repository's ignore list keeps
// the process records and the internal technical documents out of the public tree, so a section
// number, a ruling number or a path into those directories, written in a README or a site page,
// is a reference nobody who clones the repository can follow. Each hit prints its file and line.
// The one exemption is a clause number of an external license text: on a line naming Apache or a
// license, that number refers to a clause of that text.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// localOnlyCitations are the spellings that must not appear in published files; each is followed
// by what is wrong with it.
var localOnlyCitations = []*regexp.Regexp{
	regexp.MustCompile(`§`),
	regexp.MustCompile(`\bSPEC\b`),
	regexp.MustCompile(`internaldocs`),
	regexp.MustCompile(`docs/0\d\d`),
	regexp.MustCompile(`决定记录`),
	regexp.MustCompile(`开发日志`),
	regexp.MustCompile(`里程碑`),
	regexp.MustCompile(`测试与检查\.md`),
	regexp.MustCompile(`核对清单`),
	regexp.MustCompile(`第 ?\d+ ?条`),
}

// externalClauseLine recognizes a line that talks about an external license text's own clauses.
var externalClauseLine = regexp.MustCompile(`(?i)apache|许可证|许可条款|条款`)

func collectPublicDocs(t *testing.T) []string {
	t.Helper()
	root := repoRoot(t)
	out := []string{
		filepath.Join(root, "README.md"),
		filepath.Join(root, "README.zh-CN.md"),
		filepath.Join(root, "CHANGELOG.md"),
		filepath.Join(root, "CHANGELOG.zh-CN.md"),
		filepath.Join(root, "webtest", "README.md"),
		filepath.Join(root, "vscode", "README.md"),
	}
	site := filepath.Join(root, "site")
	err := filepath.WalkDir(site, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		name := d.Name()
		if d.IsDir() {
			if name == "node_modules" || name == ".vitepress" || name == "dist" || name == "cache" {
				return filepath.SkipDir
			}
			return nil
		}
		// site/README.md is a readme for people browsing this directory in the repo, not a
		// published page.
		if strings.HasSuffix(name, ".md") && name != "README.md" {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking site directory failed: %v", err)
	}
	sort.Strings(out)
	return out
}

func TestPublicDocsDoNotCiteLocalOnlyMaterial(t *testing.T) {
	files := collectPublicDocs(t)
	if len(files) < 50 {
		t.Fatalf("公开文件只收到 %d 份：站点目录没走全？", len(files))
	}
	root := repoRoot(t)
	var hits []string
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("读 %s 失败：%v", f, err)
		}
		rel, _ := filepath.Rel(root, f)
		for i, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
			for _, re := range localOnlyCitations {
				m := re.FindString(line)
				if m == "" {
					continue
				}
				if re.String() == `第 ?\d+ ?条` && externalClauseLine.MatchString(line) {
					continue
				}
				hits = append(hits, fmt.Sprintf("%s:%d  「%s」  %s",
					filepath.ToSlash(rel), i+1, m, clip(line, 88)))
			}
		}
	}
	if len(hits) > 0 {
		t.Errorf("公开文件里有 %d 处引用了只在本地留存的材料（别人克隆下来点不到）：\n%s",
			len(hits), strings.Join(hits, "\n"))
		return
	}
	t.Logf("扫了 %d 份公开文件，没有一处引用只在本地留存的材料", len(files))
}

// clip truncates a line to a number of runes so reports do not flood the terminal.
func clip(s string, n int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n]) + "…"
}
