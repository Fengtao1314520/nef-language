// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// formatting_test.go pins format-document: indentation follows brace depth, whitespace
// between tokens is tidied by the rules, strings and comments keep their original text, blank
// runs collapse to one, and the file keeps a single final newline. What it cannot judge (around
// angle brackets, the space after a colon) stays. A text that fails lexing or needs no change
// answers nothing.
package ls

import "testing"

func formatOnce(t *testing.T, text string) string {
	t.Helper()
	edits := Formatting("p.nf", text, FormattingOptions{TabSize: 4, InsertSpaces: true})
	if len(edits) == 0 {
		return text
	}
	if len(edits) != 1 {
		t.Fatalf("formatting should hand over one whole-document edit: %d edits", len(edits))
	}
	return edits[0].NewText
}

func TestFormattingIndentAndSpacing(t *testing.T) {
	const text = "method run(n:int):int {\nlet sum:int=0\nif(n>0) {\nsum = sum+n\n}\nreturn sum\n}\n"
	const want = "method run(n:int):int {\n    let sum:int = 0\n    if (n>0) {\n        sum = sum + n\n    }\n    return sum\n}\n"
	if got := formatOnce(t, text); got != want {
		t.Fatalf("the formatted result is wrong:\n got %q\nwant %q", got, want)
	}
}

func TestFormattingLeadingBOM(t *testing.T) {
	const plain = "let a:int=1\n"
	const want = "let a:int = 1\n"
	if got := formatOnce(t, plain); got != want {
		t.Fatalf("plain source formatted wrong: %q", got)
	}
	// The BOM occupies three byte columns in the lexer, so the formatter must slice
	// from byte 3 rather than writing the marker into the first token.
	if got := formatOnce(t, "\ufeff"+plain); got != want {
		t.Fatalf("BOM source formatted wrong:\n got %q\nwant %q", got, want)
	}
}

func TestFormattingKeepsStringsAndComments(t *testing.T) {
	const text = "//  头上这一段照旧\nmethod run() {\nlet s:string = \"里面  的空格不动\\n\"\nconsole.print(s) //  行尾这一截也照旧\n}\n"
	const want = "//  头上这一段照旧\nmethod run() {\n    let s:string = \"里面  的空格不动\\n\"\n    console.print(s) //  行尾这一截也照旧\n}\n"
	if got := formatOnce(t, text); got != want {
		t.Fatalf("strings and comments should not change a single byte:\n got %q\nwant %q", got, want)
	}
}

func TestFormattingBlankLinesAndTail(t *testing.T) {
	const text = "let a:int = 1\n\n\n\nlet b:int = 2   \nconsole.print(a, b)\n\n\n"
	const want = "let a:int = 1\n\nlet b:int = 2\nconsole.print(a, b)\n"
	if got := formatOnce(t, text); got != want {
		t.Fatalf("blank lines and the tail are wrong:\n got %q\nwant %q", got, want)
	}
}

func TestFormattingUnaryAndCalls(t *testing.T) {
	const text = "method f(n:int):int {\nreturn -n\n}\nlet a:int = f(-3)\nlet b:boolean = !true\nlet c:int = 1 + -2\nconsole.print(a,b,c)\n"
	const want = "method f(n:int):int {\n    return -n\n}\nlet a:int = f(-3)\nlet b:boolean = !true\nlet c:int = 1 + -2\nconsole.print(a, b, c)\n"
	if got := formatOnce(t, text); got != want {
		t.Fatalf("unary and calls are wrong:\n got %q\nwant %q", got, want)
	}
}

func TestFormattingKeepsAnglesAndColons(t *testing.T) {
	const text = "let xs:list<int> = [1,2]\nlet p:Point = Point { x: 1,y: 2 }\nlet q:Point = Point {x:1, y:2}\nlet ok:boolean = 1<2\n"
	const want = "let xs:list<int> = [1, 2]\nlet p:Point = Point { x: 1, y: 2 }\nlet q:Point = Point { x:1, y:2 }\nlet ok:boolean = 1<2\n"
	if got := formatOnce(t, text); got != want {
		t.Fatalf("angle brackets and colons should stay as-is:\n got %q\nwant %q", got, want)
	}
}

func TestFormattingNoChangeAndBroken(t *testing.T) {
	const text = "let n:int = 7\nconsole.print(n)\n"
	if edits := Formatting("p.nf", text, FormattingOptions{TabSize: 4, InsertSpaces: true}); edits != nil {
		t.Fatalf("no change after formatting should return empty: %v", edits)
	}
	if edits := Formatting("p.nf", "let s:string = \"没写完\n", FormattingOptions{}); edits != nil {
		t.Fatalf("failing lexing should return empty: %v", edits)
	}
}

func TestFormattingCRLFAndTabs(t *testing.T) {
	const text = "method run() {\r\nlet n:int=0\r\n}\r\n"
	const want = "method run() {\r\n    let n:int = 0\r\n}\r\n"
	if got := formatOnce(t, text); got != want {
		t.Fatalf("CRLF 该照旧：\n got %q\nwant %q", got, want)
	}
	edits := Formatting("p.nf", "method run() {\nlet n:int=0\n}\n", FormattingOptions{TabSize: 4, InsertSpaces: false})
	if len(edits) != 1 || edits[0].NewText != "method run() {\n\tlet n:int = 0\n}\n" {
		t.Fatalf("制表符那一路不对：%v", edits)
	}
}

func TestFormattingIdempotent(t *testing.T) {
	const text = "method run(n:int):int {\nlet sum:int=0\nfor (i:int from 0 until n) {\nsum = sum+i\n}\nreturn sum\n}\n"
	once := formatOnce(t, text)
	if edits := Formatting("p.nf", once, FormattingOptions{TabSize: 4, InsertSpaces: true}); edits != nil {
		t.Fatalf("排过一遍再排该没有改动：%v", edits)
	}
}
