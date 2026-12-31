// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package check

// params_site_test.go verifies that the "spelling" column in the fourteen pages under
// `site/stdlib/` matches the table in params.go: parameter names always follow stdParamNames in
// `params.go`, and the site does not write a separate set of Chinese placeholders.
//
// This test covers: `params.go` is the single source of signatures; the line on screen (completion
// and hover) is assembled from it, and if the web page line is written differently, someone
// following the web page will not match the editor.
// The site originally had 149 Chinese placeholders (`json.parse(text)`, `bytes.allocate(capacity)`,
// `console.print(value, value, …)`), all replaced according to this table; this test pins the
// post-replacement result.
//
// The site writes members in the shape `s.trim()`, `Socket.send(data)`, `xs.add(value)`: what the
// receiver is called does not count, which table it lands on does. So each page carries the
// prefixes it manages (siteParamShapes below), and looks up this table by "prefix + action name".
// examples and do not participate in comparison.
// examples and do not participate in comparison.

import (
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// siteParamShapes are the prefixes each page manages. `044_index.md` and `049_containers.md` are
// not here: the former is an overview, and the latter's table is laid out in four columns
// "action | list | dict | hashset", with docs_site_test.go assembling landing point names by
// column to compare that description sentence.
var siteParamShapes = map[string][]string{
	"045_console.md":            {"console"},
	"046_text.md":               {"text", "string", "number", "length"},
	"047_bytes.md":              {"bytes"},
	"048_number.md":             {"number", "math"},
	"050_file.md":               {"file"},
	"051_path.md":               {"path"},
	"052_environment.md":        {"environment"},
	"053_process.md":            {"process"},
	"054_time.md":               {"time"},
	"055_regular_expression.md": {"regular_expression"},
	"056_json.md":               {"json", "dict"},
	"057_net.md":                {"net", "socket", "listener", "bytes"},
	"058_http.md":               {"http"},
	"067_thread.md":             {"thread"},
	"069_channel.md":            {"channel"},
}

// siteArgNames recognizes whether the segment in parentheses looks like "parameter names":
// lowercase letters, digits, and underscores, optionally with a default value
// (`timeout_ms = 3000`), variadic written as `...values`.
func siteArgNames(s string) ([]string, bool) {
	if strings.TrimSpace(s) == "" {
		return nil, false
	}
	var out []string
	for _, piece := range strings.Split(s, ",") {
		piece = strings.TrimSpace(piece)
		if i := strings.IndexByte(piece, '='); i >= 0 {
			piece = strings.TrimSpace(piece[:i])
		}
		piece = strings.TrimPrefix(piece, "...")
		if piece == "" {
			return nil, false
		}
		for _, r := range piece {
			if r != '_' && (r < 'a' || r > 'z') && (r < '0' || r > '9') {
				return nil, false
			}
		}
		out = append(out, piece)
	}
	return out, true
}

// siteParamKey converts a call shape on the site into a landing point name in this table.
func siteParamKey(prefixes []string, shape string) (string, bool) {
	// The explicit type argument in json.to_value<T>(doc) is not a parameter name.
	if i := strings.IndexByte(shape, '<'); i >= 0 {
		shape = shape[:i]
	}
	if _, ok := stdParamNames[shape]; ok && strings.IndexByte(shape, '.') < 0 {
		return shape, true // `length` - a single-name kind
	}
	_, tail, hasDot := strings.Cut(shape, ".")
	if !hasDot {
		return "", false
	}
	for _, p := range prefixes {
		if k := p + "." + tail; stdParamNames[k] != nil {
			return k, true
		}
	}
	return "", false
}

func TestSiteSignaturesUseTheParamNames(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "site", "stdlib")
	files, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		t.Fatalf("列出站上标准库那十五页失败：%v", err)
	}
	sort.Strings(files)
	written := 0
	total := 0
	for _, f := range files {
		base := filepath.Base(f)
		prefixes, ok := siteParamShapes[base]
		if !ok {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("reading %s failed: %v", base, err)
		}
		for i, line := range strings.Split(string(raw), "\n") {
			if !strings.HasPrefix(line, "|") {
				continue
			}
			// Only compare the first cell: that cell says "write it this way"; the example spellings
			// in the description cell do not count as signatures
			cells := splitRow(line)
			if len(cells) == 0 {
				continue
			}
			for _, cell := range cells[:1] {
				for _, piece := range strings.Split(cell, "、") {
					piece = strings.TrimSpace(piece)
					open := strings.IndexByte(piece, '(')
					if open <= 0 || !strings.HasSuffix(piece, ")") {
						continue
					}
					shape, args := piece[:open], piece[open+1:len(piece)-1]
					key, ok := siteParamKey(prefixes, shape)
					if !ok {
						continue
					}
					total++
					got, ident := siteArgNames(args)
					if !ident {
						continue // example arguments, not a signature
					}
					want := stdParamNames[key]
					written++
					if strings.Join(got, ",") != strings.Join(want, ",") {
						t.Errorf("%s line %d %s(%s): the parameter names in params.go are (%s)",
							base, i+1, key, args, strings.Join(want, ", "))
					}
				}
			}
		}
	}
	if written < 80 {
		t.Fatalf("only compared %d signatures, the thirteen site pages were probably not read in (recognized %d shapes)", written, total)
	}

	// Conversely: every action in this table must be written at least once in the fifteen group
	// pages
	all, err := filepath.Glob(filepath.Join(dir, "*.md"))
	if err != nil {
		t.Fatalf("列出站上标准库那十五页失败：%v", err)
	}
	var text strings.Builder
	for _, f := range all {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatalf("reading %s failed: %v", f, err)
		}
		text.Write(raw)
	}
	body := text.String()
	for key, want := range stdParamNames {
		// json.to_value carries an explicit type argument, so its site row is json.to_value<T>(doc).
		if strings.Contains(body, key+"(") || strings.Contains(body, key+"<") {
			continue
		}
		_, tail, _ := strings.Cut(key, ".")
		if strings.Contains(body, "."+tail+"(") {
			continue
		}
		t.Errorf("params.go 上的 %s（参数 (%s)）在站上那十五页里一处都没写到", key, strings.Join(want, ", "))
	}
	t.Logf("站上认到 %d 处调用形状，逐字比对 %d 处；params.go 的 %d 条动作在站上都有对应的一行", total, written, len(stdParamNames))
}
