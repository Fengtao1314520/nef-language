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

// The "description" sentence on the fourteen pages under `site/stdlib/` must be the same sentence
// as the Zh in this table: the site sentence must appear verbatim in the table sentence. The table
// may carry an extra layer of detail, but must not rephrase - rephrasing means the screen and the
// web page disagree, and this table is now the source of built-in action description text.
//
// Both table kinds on the site must be recognized: one action per line (045-048, 050-058) and the
// three containers compared on one table (049). A cell that lists two actions side by side
// (`s.to_upper()`, `s.to_lower()` sharing one "convert case" sentence) does not enter sentence-by-
// sentence comparison: that sentence says two things at once and does not hold for a single action
// alone. Such actions only require that the site page has mentioned them.
func TestStdDocZhCarriesTheSiteSentence(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "site", "stdlib")
	say, present, err := siteSentences(dir)
	if err != nil {
		t.Fatalf("reading the fourteen site pages failed: %v", err)
	}
	if len(say) < 90 || len(present) < 140 {
		t.Fatalf("only extracted %d sentences and recognized %d actions from the site, extraction is probably wrong", len(say), len(present))
	}
	merged := 0
	for _, k := range StdDocKeys() {
		if k == "length" {
			// The length spelling is written as one sentence per shape on the site (code point count,
			// how many bytes...), and the table sentence is a combined statement, not entering
			// sentence-by-sentence comparison
			continue
		}
		s, ok := say[k]
		if !ok {
			if !present[k] {
				t.Errorf("%s has no row in the site table", k)
			}
			merged++
			continue
		}
		if !strings.Contains(cleanCell(stdDocs[k].Zh), cleanCell(s)) {
			t.Errorf("%s is not the same sentence on both sides\nsite: %q\ntable: %q", k, s, stdDocs[k].Zh)
		}
	}
	if merged > 0 {
		t.Logf("%d sentences comparable, %d listed side by side with another action on the same line, only registered as mentioned", len(say), merged)
	}
}

// siteShapeColumns are the shapes corresponding to each column in the container table: action |
// list | dict | hashset.
var siteShapeColumns = []string{"list", "dict", "hashset"}

// siteShortNames are the shapes corresponding to short receivers in the "one action per line"
// table: the site writes `s.trim()`, `b.slice()`, `p.wait()`, `j.kind()` (`j` is the JSON tree,
// its reads are also written as members).
var siteShortNames = map[string]string{
	"s": "string",
	"b": "bytes",
	"p": "process",
	"j": "json",
}

// siteSentences extracts the description sentence for each landing point name, and also provides
// a table of "this action has been mentioned on the site".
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
					setFirst(say, key, sentence)
				}
			}
		}
	}
	return say, present, nil
}

// splitRow splits a markdown table row into its cells: strips the leading and trailing pipes,
// strips the backticks of inline code, and drops empty cells and separator rows.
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

// callShapes takes every call shape written in a cell, keeping only the name segment before the
// parentheses.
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

// memberNames takes only the member name (the segment after the dot), for assembling the landing
// point names column by column for the container table.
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

// siteKey 把站上写的调用形状换成这张表的落点名：组名打全的那种直接用（`console.print`、`text.join`），
// 类型名打全的那种换成小写形状名（`Socket.close()` 换成 `socket.close`），`length` 本来就只有一个名字，
// 剩下的短接收者按 siteShortNames 映射。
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
	out[key] = firstSentence(sentence)
}

// firstSentence 取到第一个句号为止；站上有些说明写得很长，这里只比那第一句。
// 句号是三个字节的一个汉字标点，切的时候要把整个切进来，不然抽出的句子尾上是断开的半个字节。
func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.Index(s, "。"); i >= 0 {
		return s[:i+len("。")]
	}
	return s
}

// cleanCell 去掉比对时不该参与比对的内容：反引号、空白、粗体记号，页内链接
// （`[字节块](/stdlib/047_bytes)` 在屏幕上只会是一串无用的路径，表里写的是"字节块"三个字），
// 以及"（见下文某一节）"这种只有站在那一页上才成立的指路。
func cleanCell(s string) string {
	s = stripLinks(s)
	s = pagePointers.ReplaceAllString(s, "")
	r := strings.NewReplacer("`", "", " ", "", "\t", "", "　", "", "**", "")
	return r.Replace(s)
}

// markdownLinks 匹配 [文字](地址) 这一种链接写法。
var markdownLinks = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)

// pagePointers 匹配"（见下文“随机数”一节）"这一种页内指路：屏幕上的悬停没有"下文"可看。
var pagePointers = regexp.MustCompile(`（见[^）]*）`)

// stripLinks 把页内链接收成那个文字本身，反复做直到没有链接为止（一个单元格里可能有两个）。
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
