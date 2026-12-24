// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// complete_test.go pins the things that completion and hover ask: after a dot, specific members
// can be listed; when the mouse stops on a name, the signature is recognized; when Chinese is
// mixed into a line, the column is still counted accurately.
//
// This group of samples deliberately uses "half-written" source: nothing after `p.`, exactly the
// state of a user typing halfway.
package ls

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"neflang.org/nf/internal/check"
)

// sampleSrc uses all three: an enum, a class with fields and methods, and a container.
const sampleSrc = "enum Kind {\n    add,\n    sub,\n    mul\n}\n\nclass Page {\n    url: string\n    width: int\n\n    method open(to: string): boolean {\n        url = to\n        return true\n    }\n\n    method close(): int {\n        return 0\n    }\n}\n\nlet p: Page = new Page(url: \"甲\", width: 2)\nlet xs: list<int> = [1, 2]\n"

// cursorAfter stops after that anchor has been written: completion asks "keep typing from this
// point".
// The column is counted in UTF-16 units - that is what the editor gives; when a line has had
// Chinese, it differs from the byte count.
func cursorAfter(text, anchor string) Position {
	i := strings.LastIndex(text, anchor)
	if i < 0 {
		panic("that segment is not in the sample: " + anchor)
	}
	nl := strings.LastIndexByte(text[:i], '\n')
	return Position{Line: strings.Count(text[:i], "\n"), Character: utf16Len(text[nl+1 : i+len(anchor)])}
}

// cursorOn stops on the starting character of the **whole word** first occurrence of that name
// that does not appear elsewhere: hover asks "what is at this mouse point"; searching by whole
// word avoids stopping on the n in `return`.
func cursorOn(text, token string) Position {
	i := -1
	for j := strings.LastIndex(text, token); j >= 0; j = strings.LastIndex(text[:j], token) {
		after := j + len(token)
		if j > 0 && isNameByte(text[j-1]) {
			continue
		}
		if after < len(text) && isNameByte(text[after]) {
			continue
		}
		i = j
		break
	}
	if i < 0 {
		panic("that independent name is not in the sample: " + token)
	}
	nl := strings.LastIndexByte(text[:i], '\n')
	return Position{Line: strings.Count(text[:i], "\n"), Character: utf16Len(text[nl+1 : i])}
}

func TestCompletionAfterADotListsMembers(t *testing.T) {
	text := sampleSrc + "p.\n"
	got := labels(Completion("/p/sample.nf", text, cursorAfter(text, "p.")))
	for _, w := range []string{"url", "width", "open", "close"} {
		if !hasLabel(got, w) {
			t.Errorf("cannot complete %s after p.: %v", w, got)
		}
	}
	for _, w := range []string{"add", "trim", "print"} {
		if hasLabel(got, w) {
			t.Errorf("Page does not have %s, but it was completed: %v", w, got)
		}
	}
}

func TestCompletionByShapeGroupEnumAndPackage(t *testing.T) {
	text := sampleSrc + "xs.\n"
	got := labels(Completion("/p/sample.nf", text, cursorAfter(text, "xs.")))
	if !hasLabel(got, "add") || !hasLabel(got, "insert_at") {
		t.Errorf("cannot complete the container members after list<int>: %v", got)
	}
	if hasLabel(got, "union") || hasLabel(got, "keys") {
		t.Errorf("union and keys are not on list: %v", got)
	}

	text = sampleSrc + "Kind.\n"
	got = labels(Completion("/p/sample.nf", text, cursorAfter(text, "Kind.")))
	if strings.Join(got, " ") != "add mul sub" {
		t.Errorf("Kind. 后面该是那三个枚举值，得到 %v", got)
	}

	text = "console.\n"
	got = labels(Completion("/p/sample.nf", text, cursorAfter(text, "console.")))
	for _, w := range []string{"print", "print_error", "read"} {
		if !hasLabel(got, w) {
			t.Errorf("console 组里补不出 %s：%v", w, got)
		}
	}

	// A whole-module package import: after `import tr from "libs/test_run"`, `tr.` completes what the package exports,
	// and `run.` completes that class's methods - the two most common lines in real test cases.
	dir := t.TempDir()
	writeIn(t, dir, filepath.Join("libs", "test_run", "nf.json"), `{"name":"test_run","version":"1.0.0"}`)
	writeIn(t, dir, filepath.Join("libs", "test_run", "test_run.nf"),
		"export class Run {\n    name: string\n\n    method step(title: string): int {\n        return 0\n    }\n}\n\nexport method begin_run(exe: string, profile: string, out_dir: string): Run {\n    return new Run(name: \"甲\")\n}\n\nmethod hidden(): int {\n    return 0\n}\n")
	entry := filepath.ToSlash(filepath.Join(dir, "case.nf"))

	text = "import tr from \"libs/test_run\"\n\nlet run: tr.Run = tr.begin_run(\"a\", \"b\", \"c\")\nrun.\n"
	got = labels(Completion(entry, text, cursorAfter(text, "run.")))
	if !hasLabel(got, "step") || !hasLabel(got, "name") {
		t.Errorf("包里的类身上补不出成员：%v", got)
	}

	text = "import tr from \"libs/test_run\"\n\ntr.\n"
	got = labels(Completion(entry, text, cursorAfter(text, "tr.")))
	if !hasLabel(got, "begin_run") || !hasLabel(got, "Run") {
		t.Errorf("tr. 后面该补出包里交出的函数与类型名：%v", got)
	}
	if hasLabel(got, "hidden") {
		t.Errorf("没 export 的 hidden 不该出现在包里那一段：%v", got)
	}
}

// An exported package member appears after `greet.`, and both the completion detail and hover can read the doc comment above it.
func TestPackageConstInEditor(t *testing.T) {
	dir := t.TempDir()
	writeIn(t, dir, filepath.Join("libs", "greet", "nf.json"), `{"name":"greet","version":"1.0.0"}`)
	writeIn(t, dir, filepath.Join("libs", "greet", "greet.nf"),
		"// The largest run one read takes.\n"+
			"// Example:\n"+
			"// let n: int = greet.LIMIT\n"+
			"export const LIMIT: int = 4096\n\n"+
			"const priv: int = 1\n\n"+
			"export method twice(n: int): int {\n    return n * 2\n}\n")
	entry := filepath.ToSlash(filepath.Join(dir, "case.nf"))

	text := "import greet from \"libs/greet\"\n\ngreet.\n"
	items := Completion(entry, text, cursorAfter(text, "greet."))
	got := labels(items)
	if !hasLabel(got, "LIMIT") {
		t.Fatalf("greet. 后面补不出包里交出的数：%v", got)
	}
	if hasLabel(got, "priv") {
		t.Errorf("没写 export 的 priv 不该出现在那一段里：%v", got)
	}
	if d := detailOf(items, "LIMIT"); d != "LIMIT: int" {
		t.Errorf("那一条右边那一栏写成 %q，要 LIMIT: int", d)
	}
	doc := documentationOf(items, "LIMIT")
	if !strings.Contains(doc, "The largest run one read takes.") || !strings.Contains(doc, "**Example**\n\n```nf\nlet n: int = greet.LIMIT\n```") {
		t.Errorf("补全的说明栏没带上英文段或示例：%q", doc)
	}

	read := "import greet from \"libs/greet\"\n\nlet n: int = greet.LIMIT + 1\nconsole.print(n)\n"
	h := Hover(entry, read, cursorOn(read, "LIMIT"))
	if h == nil {
		t.Fatal("悬停在 greet.LIMIT 上什么都没有")
	}
	want := "greet.LIMIT: int\n---\nThe largest run one read takes.\n\n**Example**\n\n```nf\nlet n: int = greet.LIMIT\n```"
	if got := hoverText(h); got != want {
		t.Errorf("悬停那一段不对\n得到：%q\n要  ：%q", got, want)
	}
}

// The right-hand column in completion and the hover view show the same human-readable line: containers carry the element type,
// and user-written methods carry their parameter names.
func TestCompletionCarriesSignatures(t *testing.T) {
	text := sampleSrc + "xs.\n"
	items := Completion("/p/sample.nf", text, cursorAfter(text, "xs."))
	if d := detailOf(items, "add"); d != "add(take value: int)" {
		t.Errorf("list<int>.add detail was %q, want add(take value: int)", d)
	}
	if d := detailOf(items, "first"); d != "first(): int" {
		t.Errorf("list<int>.first 那一行写成 %q", d)
	}

	text = sampleSrc + "p.\n"
	items = Completion("/p/sample.nf", text, cursorAfter(text, "p."))
	if d := detailOf(items, "open"); d != "open(to: string): boolean" {
		t.Errorf("自己写的方法那一行写成 %q，参数名要带上", d)
	}
	if d := detailOf(items, "width"); d != "width: int" {
		t.Errorf("字段那一行写成 %q", d)
	}
}

// Type a partial name at the start of a line: names in this file, imported names, type names, group names and keywords are all candidates.
func TestCompletionOfAPlainName(t *testing.T) {
	text := sampleSrc + "\nmet\nmethod main(): int {\n    return 0\n}\n"
	got := labels(Completion("/p/sample.nf", text, cursorAfter(text, "met")))
	for _, w := range []string{"method", "xs", "p", "Page", "Kind", "console"} {
		if !hasLabel(got, w) {
			t.Errorf("%s 补不出来：%v", w, got)
		}
	}

	// For imported names the right-hand column describes the item itself: a signature for a function, a declaration for a type,
	// one declaration line for a constant; no "function X" prefix and no absolute source path in that column.
	dir := t.TempDir()
	writeIn(t, dir, "util.nf", "export const limit: int = 8\nexport method twice(n:int):int { return n * 2 }\nexport struct Pair { left:int }\nexport method read_aloud(s:string) { console.print(s) }\n")
	entry := filepath.ToSlash(filepath.Join(dir, "main.nf"))
	text = "import { limit, twice, read_aloud, Pair } from \"./util.nf\"\n\nmet\nmethod main(): int {\n    return twice(limit)\n}\n"
	items := Completion(entry, text, cursorAfter(text, "met"))
	for _, c := range []struct{ label, want string }{
		{"limit", "const limit: int"},
		{"twice", "twice(n: int): int"},
		{"read_aloud", "read_aloud(s: string)"},
		{"Pair", "struct Pair"},
	} {
		if d := detailOf(items, c.label); d != c.want {
			t.Errorf("%s 那一栏应是 %q，得到 %q", c.label, c.want, d)
		}
	}
	// The group column must say it is a standard-library group (it is also in the built-in name table, so registering it later would leave only "built-in name").
	if d := detailOf(items, "console"); d != "standard library group" {
		t.Errorf("组名那一栏要说它是标准库的组，得到 %q", d)
	}

	// A package alias (the `tr` in `import tr from "libs/greet"`): neither a function nor a signature,
	// so the right-hand column says which package it refers to.
	pkgDir := t.TempDir()
	writeIn(t, pkgDir, filepath.Join("libs", "greet", "nf.json"), `{"name":"greet","version":"1.0.0"}`)
	writeIn(t, pkgDir, filepath.Join("libs", "greet", "greet.nf"), "export method hello(): int {\n    return 1\n}\n")
	pkgEntry := filepath.ToSlash(filepath.Join(pkgDir, "main.nf"))
	pkgText := "import tr from \"libs/greet\"\n\ntr\n"
	pkgItems := Completion(pkgEntry, pkgText, cursorAfter(pkgText, "tr"))
	if d := detailOf(pkgItems, "tr"); d != "package libs/greet" {
		t.Errorf("包的挂名那一栏要说它指到哪一个包，得到 %q", d)
	}
}

func TestHoverOnNamesAndMembers(t *testing.T) {
	for _, c := range []struct {
		text, token, want string
		std               bool
	}{
		{sampleSrc + "p.close()\n", "close", "Page.close(): int", false},
		{sampleSrc + "p.width\n", "width", "p.width: int\n\nof `Page`", false},
		{sampleSrc + "console.print(p.url)\n", "print", "console.print(...values)", true},
		{sampleSrc + "xs.add(3)\n", "add", "list.add(take value: int)", true},
		{sampleSrc + "\nmethod twice(n: int): int {\n    return n * 2\n}\n\nlet m: int = twice(3)\n", "twice", "twice(n: int): int", false},
	} {
		h := Hover("/p/sample.nf", c.text, cursorOn(c.text, c.token))
		if h == nil {
			t.Errorf("悬停在 %s 上什么都没有", c.token)
			continue
		}
		sig, body, _ := strings.Cut(hoverText(h), "\n---\n")
		if sig != c.want {
			t.Errorf("悬停在 %s 上得到 %q，要 %q", c.token, sig, c.want)
		}
		if !c.std {
			continue
		}
		// A built-in has no declaration to attach a comment to, so its doc lives in the check table: the
		// description, an optional Throws line, and an example in an nf fence all appear.
		// The nf fence is example source: Chinese string literals there are input data, not prose.
		if !strings.Contains(body, "**Example**\n\n```nf\n") || strings.Contains(body, "\n--\n") || hasHan(strings.SplitN(body, "**Example**", 2)[0]) {
			t.Errorf("%s body should have a description and an example: %q", c.token, body)
		}
	}
}

// A variable's own line differs in three cases: a top-level let, a field written directly in a method, and a parameter.
func TestHoverOnBindings(t *testing.T) {
	for _, c := range []struct{ text, token, want string }{
		{"method twice(n: int): int {\n    return n\n}\n", "n", "n: int"},
		{"class Box {\n    n: int\n\n    method show(): int {\n        return n\n    }\n}\n", "n", "n: int"},
		{"class Box {\n    n: int\n}\n\nlet p: Box = new Box(n: 1)\nconsole.print(p)\n", "p", "let p: Box"},
		{"method twice(n: int): int {\n    return n * 2\n}\n\nlet m: int = twice(3)\n", "twice", "twice(n: int): int"},
		{"class Box {\n    n: int\n}\n\nlet p: Box = new Box(n: 1)\nconsole.print(p)\n", "Box", "class Box\n\nnew Box(n: int)"},
	} {
		h := Hover("/p/sample.nf", c.text, cursorOn(c.text, c.token))
		if h == nil {
			t.Errorf("悬停在 %q 那一段上什么都没有", c.token)
			continue
		}
		if got := hoverText(h); got != c.want {
			t.Errorf("悬停在 %q 上得到 %q，要 %q", c.token, got, c.want)
		}
	}
}

// Once a line has contained Chinese text, the column the editor sends is a UTF-16 count while placeholder insertion and name lookup use bytes:
// being off by one completes a different name or produces nothing at all.
func TestCompletionAndHoverPastWideText(t *testing.T) {
	text := sampleSrc + "console.print(\"ab\", p.o)\n"
	items := Completion("/p/sample.nf", text, cursorAfter(text, "p.o"))
	if !hasLabel(labels(items), "open") {
		t.Errorf("同一行前面有过中文，p.o 后面就补不出 open：%v", labels(items))
	}

	hoverLine := sampleSrc + "console.print(\"abc\", p.width)\n"
	h := Hover("/p/sample.nf", hoverLine, cursorOn(hoverLine, "width"))
	if h == nil {
		t.Fatal("同一行前面有过中文，悬停 p.width 什么都没显示")
	}
	if got := hoverText(h); got != "p.width: int\n\nof `Page`" {
		t.Errorf("hover should show p.width with an owner line: %q", got)
	}
}

// Check whether the checker's tables were actually filled in this pass: if a table is missed, completion silently loses items,
// so these tests query the tables directly instead of only looking at what appears on screen.
func TestFactsCarryWhatTheEditorNeeds(t *testing.T) {
	dir := t.TempDir()
	writeIn(t, dir, filepath.Join("libs", "greet", "nf.json"), `{"name":"greet","version":"1.0.0"}`)
	writeIn(t, dir, filepath.Join("libs", "greet", "greet.nf"), "export method twice(n: int): int {\n    return n * 2\n}\n")
	writeIn(t, dir, "util.nf", "export const one: int = 1\n")
	entry := filepath.ToSlash(filepath.Join(dir, "main.nf"))
	text := "import greet from \"libs/greet\"\nimport { one } from \"./util.nf\"\n\nmethod main(): int {\n    return greet.twice(one)\n}\n"

	_, facts := inspect(entry, text)
	if facts == nil {
		t.Fatal("inspect 没返回结论表")
	}
	if root, ok := check.ReceiverIsPackage(entry, "greet", facts); !ok || !strings.HasSuffix(root, "greet") {
		t.Errorf("包的挂名没记下来：%q %v", root, ok)
	}
	if _, ok := facts.Imported[check.NameKey(entry, "one")]; !ok {
		t.Errorf("花括号引进来的名字不在结论表里：%+v", keysOf(facts.Imported))
	}
	// Package functions are keyed by a canonical name carrying the package's **absolute path** (computed by the loader),
	// so the test does not rebuild that directory and just matches the suffix - finding it is enough; the key spelling is not under test.
	key := ""
	for k := range facts.Sigs {
		if strings.HasSuffix(k, "libs/greet/twice") {
			key = k
		}
	}
	if key == "" {
		t.Fatalf("包里的函数没进签名表：%v", sigKeys(facts))
	}
	if s := facts.Signature(key); s != "twice(n: int): int" {
		t.Errorf("包里的函数签名写成 %q", s)
	}
	if s := facts.Signature("main"); s != "main(): int" {
		t.Errorf("自己写的函数签名写成 %q", s)
	}
}

// A single completion request must be answered according to the protocol: this pins the conversation itself
// (whether capabilities are declared and the reply shape), not the names computed inside it.
func TestServeAnswersCompletion(t *testing.T) {
	const uri = "file:///p/nf/sample.nf"
	const text = "let xs: list<int> = [1, 2]\\nxs.\\n"
	msgs := exchange(t,
		frame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{}}}`),
		frame(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"`+uri+`","languageId":"nf","version":1,"text":"`+text+`"}}}`),
		frame(`{"jsonrpc":"2.0","id":2,"method":"textDocument/completion","params":{"textDocument":{"uri":"`+uri+`"},"position":{"line":1,"character":3}}}`),
		frame(`{"jsonrpc":"2.0","id":9,"method":"shutdown"}`),
		frame(`{"jsonrpc":"2.0","method":"exit"}`))

	init := replyOf(t, msgs, "1")
	var res initResult
	if err := json.Unmarshal(init.Result, &res); err != nil {
		t.Fatalf("initialize 的答复形状不对：%v", err)
	}
	caps := res.Capabilities
	if caps.CompletionProvider == nil {
		t.Fatal("initialize 没答出 completionProvider：编辑器就不会来问补全")
	}
	if len(caps.CompletionProvider.TriggerCharacters) != 1 || caps.CompletionProvider.TriggerCharacters[0] != "." {
		t.Errorf("补全的触发键该只有点号，得到 %v", caps.CompletionProvider.TriggerCharacters)
	}
	if !caps.HoverProvider {
		t.Error("initialize 没答应 hoverProvider")
	}

	var items []CompletionItem
	if err := json.Unmarshal(replyOf(t, msgs, "2").Result, &items); err != nil {
		t.Fatalf("补全的答复形状不对：%v", err)
	}
	if !hasLabel(labels(items), "add") {
		t.Errorf("xs. 的补全里没有 add：%v", labels(items))
	}
}

// Hover is tested separately against text with **no half-written name**: if the statement at the cursor does not parse,
// the checker never runs and nothing is shown (better nothing than a misrecognised line from an earlier pass).
func TestServeAnswersHover(t *testing.T) {
	const uri = "file:///p/nf/sample.nf"
	const text = "let xs: list<int> = [1, 2]\\nconsole.print(xs)\\n"
	msgs := exchange(t,
		frame(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{}}}`),
		frame(`{"jsonrpc":"2.0","method":"textDocument/didOpen","params":{"textDocument":{"uri":"`+uri+`","languageId":"nf","version":1,"text":"`+text+`"}}}`),
		frame(`{"jsonrpc":"2.0","id":3,"method":"textDocument/hover","params":{"textDocument":{"uri":"`+uri+`"},"position":{"line":1,"character":15}}}`),
		frame(`{"jsonrpc":"2.0","id":9,"method":"shutdown"}`),
		frame(`{"jsonrpc":"2.0","method":"exit"}`))

	var hover HoverResult
	if err := json.Unmarshal(replyOf(t, msgs, "3").Result, &hover); err != nil {
		t.Fatalf("悬停的答复形状不对：%v", err)
	}
	if !strings.Contains(hover.Contents.Value, "list<int>") {
		t.Errorf("悬停在 xs 上得到 %q，要带它的类型", hover.Contents.Value)
	}
	if hover.Contents.Kind != "markdown" {
		t.Errorf("悬停那一段该按 Markdown 返回，得到 %q", hover.Contents.Kind)
	}
}

// replyOf finds a reply by id: replies carry no method, so only the sequence number can match.
func replyOf(t *testing.T, msgs []got, id string) got {
	t.Helper()
	for _, m := range msgs {
		if string(m.ID) == id {
			return m
		}
	}
	t.Fatalf("id %s 的答复没返回：%+v", id, msgs)
	return got{}
}

// hoverText splits the hover markdown: the first fenced block is the signature, the rest is the doc comment.
// The assertions compare those two parts, not the fence spelling.
func hoverText(h *HoverResult) string {
	v := h.Contents.Value
	v = strings.TrimPrefix(v, "```nf\n")
	if i := strings.Index(v, "\n```"); i >= 0 {
		sig := v[:i]
		body := strings.TrimSpace(v[i+len("\n```"):])
		body = strings.TrimSpace(strings.TrimPrefix(body, "---\n"))
		if body == "" {
			return sig
		}
		return sig + "\n---\n" + body
	}
	return strings.TrimSuffix(v, "\n```")
}

// A doc comment above a declaration must appear together with the signature: authors write it to be visible at call sites.
// Comments have no semantics in the language (the lexer drops them), so this side reads them back from the text by line and column.
func TestHoverCarriesTheDocComment(t *testing.T) {
	const src = "/**\n * Adds two integers together.\n *\n * @param x The first integer.\n * @param y The second integer.\n * @return The sum of x and y.\n */\nmethod add(x: int, y: int): int {\n    return x + y\n}\n\nlet c: int = add(1, 2)\n"
	h := Hover("/p/doc.nf", src, cursorOn(src, "add(1"))
	if h == nil {
		t.Fatal("悬停在 add 上什么都没有")
	}
	got := hoverText(h)
	want := "add(x: int, y: int): int\n---\nAdds two integers together.\n\n**@param** x The first integer.  \n**@param** y The second integer.  \n**@return** The sum of x and y."
	if got != want {
		t.Errorf("悬停带出的注释不对\n得到：%q\n要  ：%q", got, want)
	}

	// Line comments are recognised too; a block separated by a blank line is not part of this declaration.
	const lines = "// A note for another declaration; this block belongs to the next method.\n\nmethod take(n: int): int {\n    return n\n}\n\nlet q: int = take(1)\n"
	h = Hover("/p/doc.nf", lines, cursorOn(lines, "take(1"))
	if h == nil {
		t.Fatal("悬停在 take 上什么都没有")
	}
	if got := hoverText(h); strings.Contains(got, "---") {
		t.Errorf("空行隔开的注释不该跟过来：%q", got)
	}

	const rightAbove = "// Line comment directly above the method.\nmethod keep(n: int): int {\n    return n\n}\n\nlet r: int = keep(1)\n"
	h = Hover("/p/doc.nf", rightAbove, cursorOn(rightAbove, "keep(1"))
	if h == nil {
		t.Fatal("悬停在 keep 上什么都没有")
	}
	if got := hoverText(h); got != "keep(n: int): int\n---\nLine comment directly above the method." {
		t.Errorf("行注释没跟着进来：%q", got)
	}

	// The completion detail column carries the same doc comment.
	partial := "method use(): int {\n    ke\n    return 0\n}\n"
	items := Completion("/p/doc.nf", rightAbove+partial, cursorAfter(rightAbove+partial, "ke"))
	if d := documentationOf(items, "keep"); d != "Line comment directly above the method." {
		t.Errorf("补全里 keep 那条没带注释，得到 %q", d)
	}
}

// A plain English doc comment plus an Example marker renders as a description and an nf code fence.
func TestHoverRendersEnglishDocAndExample(t *testing.T) {
	const src = "// Records a step; a passed case prints nothing, a failed one lists the trail.\n" +
		"// Example:\n" +
		"// run.step(\"open login\")\n" +
		"method step(label: string) {\n    return\n}\n\nmethod use() {\n    step(\"a\")\n}\n"
	h := Hover("/p/doc.nf", src, cursorOn(src, "step(\"a\""))
	if h == nil {
		t.Fatal("悬停在 step 上什么都没有")
	}
	want := "step(label: string)\n---\nRecords a step; a passed case prints nothing, a failed one lists the trail.\n\n" +
		"**Example**\n\n```nf\nrun.step(\"open login\")\n```"
	if got := hoverText(h); got != want {
		t.Errorf("English doc and example layout is wrong\ngot:  %q\nwant: %q", got, want)
	}

	// Block comments are split the same way; the completion detail uses the same formatting.
	const block = "/**\n * Counts the code points in a text.\n * Example:\n * length(\"ab\")\n */\nmethod count(t: string): int {\n    return 0\n}\n\nlet n: int = count(\"a\")\n"
	h = Hover("/p/doc.nf", block, cursorOn(block, "count(\"a\""))
	if h == nil {
		t.Fatal("悬停在 count 上什么都没有")
	}
	if got := hoverText(h); !strings.Contains(got, "Counts the code points") || strings.Contains(got, "en:") {
		t.Errorf("block comment description or example prefix is wrong: %q", got)
	}
	text := src + "method again() {\n    st\n}\n"
	items := Completion("/p/doc.nf", text, cursorAfter(text, "st"))
	d := documentationOf(items, "step")
	if !strings.Contains(d, "Records a step") || !strings.Contains(d, "**Example**\n\n```nf\nrun.step(\"open login\")\n```") || strings.Contains(d, "en:") {
		t.Errorf("completion doc missing description or example fence: %q", d)
	}
}

func TestCompletionOffersNamedArguments(t *testing.T) {
	const src = `method connect(host:string, port:int = 443, timeout:int = 5000, secure:boolean = false) {
}
connect("example.com", timeout: 10000, )
`
	// Cursor right after `, ` before `)`
	items := Completion("/p/named.nf", src, Position{Line: 2, Character: 39})
	got := labels(items)
	if !hasLabel(got, "port: ") || !hasLabel(got, "secure: ") {
		t.Errorf("expected remaining named parameter completions (port:, secure:), got %v", got)
	}
	if hasLabel(got, "host: ") || hasLabel(got, "timeout: ") {
		t.Errorf("already supplied parameters (host, timeout) should not be suggested again: %v", got)
	}
}

func TestHoverShowsParamWriteSummary(t *testing.T) {
	const src = `
method count(xs:list<int>):int {
    return length(xs)
}
method push(xs:list<int>, v:int) {
    xs.add(v)
}
let nums:list<int> = [1]
console.print(count(nums))
push(nums, 2)
`
	hCount := Hover("/p/w.nf", src, cursorOn(src, "count(nums)"))
	if hCount == nil || !strings.Contains(hCount.Contents.Value, "does not mutate parameters") {
		t.Fatalf("expected hover on pure-read count to report non-mutating parameters, got %+v", hCount)
	}
	hPush := Hover("/p/w.nf", src, cursorOn(src, "push(nums"))
	if hPush == nil || !strings.Contains(hPush.Contents.Value, "mutates parameters: xs") {
		t.Fatalf("expected hover on mutating push to list mutated parameter xs, got %+v", hPush)
	}
}

// A standard-library group is not a declaration, so no signature line can be built: hover lists the actions it offers instead of saying "console: standard library group".
func TestHoverOnAStdGroupListsItsActions(t *testing.T) {
	const src = "console.read()\n"
	h := Hover("/p/doc.nf", src, cursorOn(src, "console"))
	if h == nil {
		t.Fatal("悬停在 console 上什么都没有")
	}
	got := hoverText(h)
	if !strings.HasPrefix(got, "console\n---\n") {
		t.Fatalf("第一行该只有组名，得到 %q", got)
	}
	if strings.Contains(got, "standard library group") {
		t.Errorf("答复还是一句说明：%q", got)
	}
	for _, want := range []string{"console.read(): string", "console.print(...values)"} {
		if !strings.Contains(got, want) {
			t.Errorf("那一段里少了 %s：%q", want, got)
		}
	}
}

func labels(items []CompletionItem) []string {
	out := make([]string, 0, len(items))
	for _, it := range items {
		out = append(out, it.Label)
	}
	return out
}

func detailOf(items []CompletionItem, name string) string {
	for _, it := range items {
		if it.Label == name {
			return it.Detail
		}
	}
	return ""
}

func documentationOf(items []CompletionItem, name string) string {
	for _, it := range items {
		if it.Label == name {
			return it.Documentation
		}
	}
	return ""
}

// hasHan reports whether a section contains Han characters; kept for tests that inspect mixed text.
func hasHan(s string) bool {
	for _, r := range s {
		if r >= 0x4E00 && r <= 0x9FFF {
			return true
		}
	}
	return false
}

func hasLabel(in []string, want string) bool {
	for _, s := range in {
		if s == want {
			return true
		}
	}
	return false
}

func keysOf(m map[string]check.ImportedName) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func sigKeys(facts *check.Facts) []string {
	var out []string
	for k := range facts.Sigs {
		out = append(out, k)
	}
	return out
}
