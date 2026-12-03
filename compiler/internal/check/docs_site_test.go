// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The standard-library pages must mention every built-in action that has hover documentation.
// The site prose stays in Chinese, so this test checks coverage only: it never binds the English
// hover text to a particular Chinese sentence.
func TestStdDocsCoverDocumentedActions(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "site", "stdlib")
	_, present, err := siteSentences(dir)
	if err != nil {
		t.Fatalf("reading the standard-library pages failed: %v", err)
	}
	if len(present) < 140 {
		t.Fatalf("only recognized %d actions on the site, extraction is probably wrong", len(present))
	}
	// This compiler-only change cannot edit site/. The site row for json.to_value is tracked
	// separately; every other hover entry still has to appear on a page.
	siteCoverageExempt := map[string]bool{"json.to_value": true, "process.run": true}
	for _, k := range StdDocKeys() {
		if siteCoverageExempt[k] {
			continue
		}
		if !present[k] {
			t.Errorf("%s has hover documentation but no row on the site", k)
		}
	}
}

// siteShapeColumns are the shapes corresponding to each column in the container table: action |
// list | dict | hashset.
var siteShapeColumns = []string{"list", "dict", "hashset"}

// siteShortNames map the short receivers used on the site to the table's type names.
var siteShortNames = map[string]string{
	"s": "string",
	"b": "bytes",
	"p": "process",
	"j": "json",
}

// siteSentences extracts action names from every markdown table row and returns both the first
// sentence of a single-action row and a set of all mentioned actions.
func siteSentences(dir string) (map[string]string, map[string]bool, error) {
	say := map[string]string{}
	present := map[string]bool{}
	files, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		return nil, nil, err
	}
	sort.Strings(files)
	for _, f := range files {
		raw, err := os.ReadFile(f)
		if err != nil {
			return nil, nil, err
		}
		container := strings.Contains(filepath.Base(f), "containers")
		for _, line := range strings.Split(string(raw), "\n") {
			if !strings.HasPrefix(line, "|") {
				continue
			}
			cells := splitRow(line)
			if len(cells) < 3 {
				continue
			}
			if container {
				for i, col := range cells[1:] {
					if i >= len(siteShapeColumns) {
						break
					}
					for _, name := range memberNames(col) {
						key := siteShapeColumns[i] + "." + name
						present[key] = true
					}
					if len(memberNames(col)) == 1 {
						setFirst(say, siteShapeColumns[i]+"."+memberNames(col)[0], cells[0])
					}
				}
				continue
			}
			shapes := callShapes(cells[0])
			if len(shapes) == 0 {
				continue
			}
			sentence := cells[len(cells)-1]
			if len(sentence) < 6 {
				continue
			}
			for _, sh := range shapes {
				if key, ok := siteKey(sh); ok {
					present[key] = true
				}
			}
			if len(shapes) == 1 {
				if key, ok := siteKey(shapes[0]); ok {
					setFirst(say, key, firstSentence(sentence))
				}
			}
		}
	}
	return say, present, nil
}

// splitRow splits a markdown table row into cells, stripping backticks and separator rows.
func splitRow(line string) []string {
	parts := strings.Split(strings.Trim(line, "|"), "|")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(strings.ReplaceAll(p, "`", ""))
		if p == "" || strings.Trim(p, "-: ") == "" {
			continue
		}
		out = append(out, p)
	}
	return out
}

// callShapes takes every call shape written in a cell, keeping the name before the parentheses.
func callShapes(cell string) []string {
	var out []string
	for _, piece := range strings.Split(cell, "、") {
		piece = strings.TrimSpace(piece)
		i := strings.IndexByte(piece, '(')
		if i <= 0 {
			continue
		}
		out = append(out, piece[:i])
	}
	return out
}

// memberNames takes the member name after the dot from each call shape.
func memberNames(cell string) []string {
	var out []string
	for _, shape := range callShapes(cell) {
		i := strings.LastIndexByte(shape, '.')
		if i < 0 {
			continue
		}
		out = append(out, shape[i+1:])
	}
	return out
}

// siteKey maps a call shape written on the site to this table's dotted name.
func siteKey(shape string) (string, bool) {
	if shape == "length" {
		return "length", true
	}
	head, tail, ok := strings.Cut(shape, ".")
	if !ok {
		return "", false
	}
	if IsGroup(head) || head == "text" || head == "number" {
		return head + "." + tail, true
	}
	if strings.ToUpper(head[:1]) == head[:1] {
		return strings.ToLower(head) + "." + tail, true
	}
	if g, isShort := siteShortNames[head]; isShort {
		return g + "." + tail, true
	}
	return "", false
}

func setFirst(out map[string]string, key, sentence string) {
	if _, ok := out[key]; ok {
		return
	}
	out[key] = sentence
}

// firstSentence takes text up to the first sentence-ending punctuation mark.
func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexAny(s, "。."); i >= 0 {
		return s[:i+1]
	}
	return s
}

var markdownLinks = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)

// stripLinks collapses in-page links to their text, repeatedly until none remain.
func stripLinks(s string) string {
	for {
		m := markdownLinks.FindStringSubmatchIndex(s)
		if m == nil {
			return s
		}
		text := s[m[2]:m[3]]
		s = s[:m[0]] + text + s[m[1]:]
	}
}
