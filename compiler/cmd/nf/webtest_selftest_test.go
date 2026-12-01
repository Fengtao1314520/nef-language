// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// The library README states how many checks each self-test runs. A number in a published
// document is only trustworthy if it can be verified, so this test ties the two sides together:
// the count of Chinese-numeral check labels in each self-test must equal both the table below and
// the figure printed in that README line.
package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// selftestCounts are the expected check counts for each self-test, and the original text of that
// README line.
var selftestCounts = []struct {
	file string
	n    int
	line string
}{
	{"frame_check.nf", 24, "`frame_check.nf`（24 项定值）"},
	{"socket_check.nf", 8, "`socket_check.nf`（8 项，用一对回环套接字）"},
	{"page_check.nf", 10, "`page_check.nf`（10 项，使用 `data/` 那四份真实答复原文）"},
	{"error_check.nf", 2, "`error_check.nf`（2 项，浏览器启动失败的两种情形）"},
	{"element_check.nf", 39, "`element_check.nf`（页面与元素部分，39 项"},
	{"site_check.nf", 8, "`site_check.nf`（8 项，打开真实站点"},
}

// caseLabel recognizes the start of a check: a Chinese-numeral ordinal plus a pause mark at the
// front of a string literal.
var caseLabel = regexp.MustCompile(`"([一二三四五六七八九十]+)、`)

func countCaseLabels(t *testing.T, path string) int {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s failed: %v", path, err)
	}
	return len(caseLabel.FindAllStringIndex(strings.ReplaceAll(string(data), "\r\n", "\n"), -1))
}

func TestWebTestSelftestCountsMatchReadme(t *testing.T) {
	root := repoRoot(t)
	dir := filepath.Join(root, "webtest", "selftest")
	readme, err := os.ReadFile(filepath.Join(root, "webtest", "README.md"))
	if err != nil {
		t.Fatalf("reading webtest/README.md failed: %v", err)
	}
	text := strings.ReplaceAll(string(readme), "\r\n", "\n")
	for _, want := range selftestCounts {
		got := countCaseLabels(t, filepath.Join(dir, want.file))
		if got != want.n {
			t.Errorf("%s has %d checks, table says %d: after changing this self-test, update the `webtest/README.md` line too",
				want.file, got, want.n)
			continue
		}
		if !strings.Contains(text, want.line) {
			t.Errorf("webtest/README.md does not contain %q: the count in that README (%d) is out of sync with this table",
				want.line, want.n)
		}
	}
}
