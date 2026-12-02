// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// webtest_examples_test.go compiles each comment example in the two packages under
// `webtest/libs/`.
//
// Examples are written in the comment block above a declaration (the paragraph starting with
// the example marker, shown as an nf fence on hover), and the sentences describe "how to use this in a
// script". They only need to pass the checker, not actually run: running needs a browser, and
// what is wanted here is only "the names and spellings in the examples match the library's
// current shape".
//
// Each example is checked on the same base: two imports plus four handles. The base lives in a
// temp directory, but those two imports must find the packages by the `libs/` path rule, so the
// temp directory holds copies of the `libs/web_test` and `libs/test_run` package directories
// (the packages are small: four .nf files and two nf.json).
package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// exampleProbe is that base layer. The names must match the handles used in the examples:
// renaming a handle means updating the examples too.
const exampleProbe = `import wt from "libs/web_test"
import tr from "libs/test_run"

type Browser = wt.Browser
type Page = wt.Page
type Element = wt.Element
type Wire = wt.Frame

let browser: Browser = wt.current_browser()
let page: Page = wt.page_at(0)
let element: Element = page.find_element_by_css("h1")
let run: tr.Run = tr.begin_run("示例这一组", "https://example.com/", "out")
let key: bytes = bytes.allocate(4)
let block: bytes = bytes.allocate(8)
let answer: string = "{}"

method probe() {
%s
}
`

// libExampleFiles are the .nf facades in these two packages; examples are collected only from
// these two (frame.nf and wire.nf are in-package plumbing, not callable from outside, and their
// comments carry English only, no examples).
var libExampleFiles = []string{
	"libs/web_test/web_test.nf",
	"libs/test_run/test_run.nf",
}

var egMark = regexp.MustCompile(`^\s*//\s*(例：|Example:)`)

func TestWebTestCommentExamplesCompile(t *testing.T) {
	nf := nfExe(t)
	root := webtestDir(t)
	dir := t.TempDir()
	copyDir(t, filepath.Join(root, "libs"), filepath.Join(dir, "libs"))
	for _, f := range []string{"libs/web_test/nf.json", "libs/web_test/frame.nf", "libs/web_test/wire.nf",
		"libs/web_test/web_test.nf", "libs/test_run/nf.json", "libs/test_run/test_run.nf"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(f))); err != nil {
			t.Fatalf("base package not fully copied (%s): %v", f, err)
		}
	}
	checked := 0
	for _, rel := range libExampleFiles {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("cannot read %s: %v", rel, err)
		}
		for _, eg := range examplesIn(string(raw)) {
			probe := filepath.Join(dir, "probe"+itoa(checked)+".nf")
			if err := os.WriteFile(probe, []byte(strings.Replace(exampleProbe, "%s", indent(eg.lines), 1)), 0o644); err != nil {
				t.Fatalf("cannot write that base: %v", err)
			}
			out, code := runNf(t, nf, "check", probe)
			checked++
			if code != 0 {
				t.Errorf("%s example %s does not compile: %s\nexample source:\n%s", rel, eg.name, tail(out), strings.Join(eg.lines, "\n"))
			}
		}
	}
	if checked < 60 {
		t.Fatalf("只收到 %d 条示例，收法大概错了（两个包的门面上贴了 80 来条）", checked)
	}
	t.Logf("%s 那两份门面里的 %d 条示例逐条过了检查", "webtest/libs", checked)
}

type namedExample struct {
	name  string
	lines []string
}

// examplesIn collects the example section from an .nf text: from that line on, consecutive line comments are examples,
// stopping at a blank line or the end of the comment block. The declaration name is the first method below the block.
func examplesIn(text string) []namedExample {
	lines := strings.Split(text, "\n")
	var out []namedExample
	for i, l := range lines {
		if !egMark.MatchString(l) {
			continue
		}
		var body []string
		for j := i + 1; j < len(lines); j++ {
			t := strings.TrimSpace(lines[j])
			if !strings.HasPrefix(t, "//") {
				break
			}
			body = append(body, strings.TrimSpace(strings.TrimPrefix(t, "//")))
		}
		if len(body) == 0 {
			continue
		}
		name := ""
		for j := i + len(body) + 1; j < len(lines) && j < i+12; j++ {
			if m := declName.FindStringSubmatch(lines[j]); m != nil {
				name = m[1] + "#" + itoa(len(out))
				break
			}
		}
		if name == "" {
			name = "#" + itoa(len(out))
		}
		out = append(out, namedExample{name: strings.TrimPrefix(name, "."), lines: body})
	}
	return out
}

var declName = regexp.MustCompile(`^\s*(?:export\s+)?(?:method|class|const|let|type|enum)\s+([A-Za-z_]*)`)

func indent(lines []string) string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		out = append(out, "    "+l)
	}
	return strings.Join(out, "\n")
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

// copyDir copies a whole directory (the packages are small: two .nf files and one nf.json, three files in all).
func copyDir(t *testing.T, from, to string) {
	t.Helper()
	entries, err := os.ReadDir(from)
	if err != nil {
		t.Fatalf("读不到 %s：%v", from, err)
	}
	if err := os.MkdirAll(to, 0o755); err != nil {
		t.Fatalf("开不了 %s：%v", to, err)
	}
	for _, e := range entries {
		if e.IsDir() {
			copyDir(t, filepath.Join(from, e.Name()), filepath.Join(to, e.Name()))
			continue
		}
		raw, err := os.ReadFile(filepath.Join(from, e.Name()))
		if err != nil {
			t.Fatalf("读不到 %s：%v", e.Name(), err)
		}
		if err := os.WriteFile(filepath.Join(to, e.Name()), raw, 0o644); err != nil {
			t.Fatalf("写不下 %s：%v", e.Name(), err)
		}
	}
}
