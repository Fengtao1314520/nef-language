// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"math"
	"strings"
	"testing"

	"neflang.org/nf/internal/rtfloat"
)

// TestFloatToStringMatchesPrint pins the easiest correspondence to get wrong: `number.to_string(x)`
// and `console.print(x)` must produce byte-for-byte identical output. They share one algorithm (the
// two destinations of putFloat), differing only at the end: one writes stdout, the other wraps the
// same bytes as a text object.
// So no expected string is hardcoded here; instead there are three cross-checks: to_string's line
// equals print's line, and both equal rtfloat.Shortest checked value by value on the Go side. Special
// values (±0, ±Inf, NaN) are in the cases too; they take the separate fixedOut exit, the easiest fork to change on only one side.
func TestFloatToStringMatchesPrint(t *testing.T) {
	var one, zero = 1.0, 0.0
	vals := []float64{
		0, math.Copysign(0, -1), 1, -1, 0.5, 0.1 + 0.2, one / 3, 1e22, 1e23,
		9007199254740992.0, math.MaxFloat64, math.SmallestNonzeroFloat64, math.Sqrt(2),
		one / zero, -one / zero, zero / zero,
	}
	var src strings.Builder
	for _, v := range vals {
		lit := literal(v)
		src.WriteString("console.print(number.to_string(" + lit + "))\n")
		src.WriteString("console.print(" + lit + ")\n")
	}
	got, code := run(t, src.String())
	if code != 0 {
		t.Fatalf("退出码 %d，要 0：\n%s", code, got)
	}
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 2*len(vals) {
		t.Fatalf("印了 %d 行，要 %d 行：\n%s", len(lines), 2*len(vals), got)
	}
	for i, v := range vals {
		asText, asPrint := lines[2*i], lines[2*i+1]
		ref := rtfloat.Shortest(v)
		if asText != ref {
			t.Errorf("第 %d 个值 to_string 与参考实现对不上: got %s want %s", i, trim(asText), trim(ref))
		}
		if asText != asPrint {
			t.Errorf("第 %d 个值两条路不一样：to_string=%s print=%s", i, trim(asText), trim(asPrint))
		}
	}
}

// TestNumberToStringBasicTypes covers conversion of the remaining types to text: integers (including
// the minimum int), byte, booleans, code points (text length counts code points), and enum members.
func TestNumberToStringBasicTypes(t *testing.T) {
	got, code := run(t, `let n:int = 42
console.print(number.to_string(n) + "，" + number.to_string(-7))
console.print(number.to_string(0), number.to_string(-1))
let b:byte = 200
console.print(number.to_string(b))
console.print(number.to_string(true), number.to_string(false))
console.print(number.to_string('中'), length(number.to_string('中')))
console.print(number.to_string('A'), length(number.to_string('A')))
enum Level { low, mid, high }
console.print(number.to_string(Level.mid))
console.print(length(number.to_string(9223372036854775807)))
`)
	want := "42，-7\n0 -1\n200\ntrue false\n中 1\nA 1\n1\n19\n"
	if got != want || code != 0 {
		t.Fatalf("number.to_string 不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestToStringResultIsAString checks that the result is real text: it can be concatenated, sliced,
// indexed by code point, and assigned to a name for later use - not just a temporary buffer good for one line.
func TestToStringResultIsAString(t *testing.T) {
	got, code := run(t, `let s:string = number.to_string(12024)
console.print(s + "/" + s)
let parts:list<string> = s.split("2")
console.print(length(parts), parts[0], parts[1], parts[2])
console.print(s[1], length(s))
let t:string = s        // text is shared: s hands over a copy and can still be read
console.print(t, length(t), s)
`)
	want := "12024/12024\n3 1 0 4\n2 5\n12024 5 12024\n"
	if got != want || code != 0 {
		t.Fatalf("to_string 的结果当文本用不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
	// The result is real text, not a temporary buffer: after handing it over the original name still reads it
	if err := compileErr("let s:string = number.to_string(1)\nlet t:string = s\nconsole.print(s)\n"); err != nil {
		t.Fatalf("to_string 的结果共用后该留着原名: err=%v", err)
	}
}

// TestToStringNamesWhatItCannotDo pins that text into `number.to_string` is refused by **checking**,
// not by "backend not yet implemented" - previously checking let it through and only code emission
// reported an error, turning a language rule into an implementation gap. Containers, boxes, `struct`,
// are accepted in every branch and tested individually, without hitting the code-emission guard.
func TestToStringNamesWhatItCannotDo(t *testing.T) {
	err := compileErr(`console.print(number.to_string("甲"))` + "\n")
	if err == nil || !strings.Contains(err.Error(), "number.to_string does not accept string") {
		t.Fatalf("text into to_string should be rejected: err=%v", err)
	}
	if strings.Contains(err.Error(), "后端还没做到这些") {
		t.Fatalf("这一条已改成前端规则，不该再进后端那一组：%v", err)
	}
}

// TestStructToString covers "printing according to the registered shape": a `struct` returns `Name {
// field: value, ... }`, using the same shape as its literal with no new notation.
//
// Three points matter: a nested struct is recursively joined in; fractions and booleans in fields
// second spelling); text fields are quoted, otherwise empty text has no visible form.
func TestStructToString(t *testing.T) {
	got, code := run(t, `struct Point { x:int
  y:float
  tag:string
  ok:boolean }
struct Line { a:Point
  b:Point }

let p:Point = Point { x: 3, y: 1.5, tag: "起点", ok: true }
console.print(number.to_string(p))
let l:Line = Line { a: p, b: Point { x: 7, y: 0.0, tag: "", ok: false } }
console.print(number.to_string(l))
let back:string = number.to_string(p)
console.print(back.contains("x: 3"), back.contains("1.5"), length(back) > 0)
`)
	want := "Point { x: 3, y: 1.5, tag: \"起点\", ok: true }\n" +
		"Line { a: Point { x: 3, y: 1.5, tag: \"起点\", ok: true }, b: Point { x: 7, y: 0.0, tag: \"\", ok: false } }\n" +
		"true true true\n"
	if got != want || code != 0 {
		t.Fatalf("struct 的 to_string 不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestClassToString covers the `class` half, focusing on defaults: the `struct` field and text field
// in `new Hold()` are both null handles and must be checked before concatenation - the null check
// of a null handle means adding an offset to zero).
func TestClassToString(t *testing.T) {
	got, code := run(t, `struct Point { x:int
  y:int }
class Hold { p:Point
  n:int
  label:string }

let h:Hold = new Hold()
console.print(number.to_string(h))
h.p = Point { x: 1, y: 2 }
h.label = "带上了"
console.print(number.to_string(h))
h.n = 7
console.print(number.to_string(h))
`)
	want := "Hold { p: null, n: 0, label: null }\n" +
		"Hold { p: Point { x: 1, y: 2 }, n: 0, label: \"带上了\" }\n" +
		"Hold { p: Point { x: 1, y: 2 }, n: 7, label: \"带上了\" }\n"
	if got != want || code != 0 {
		t.Fatalf("class 的 to_string 不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
	// Reading the same slot directly is 10092 - the same rule as `null.x`, not a new to_string rule
	g2, c2 := run(t, "struct Point { x:int\n  y:int }\nclass Hold { p:Point\n  n:int }\nlet h:Hold = new Hold()\nconsole.print(h.p.x)\n")
	if c2 != 1 || !strings.Contains(g2, "error (10092)") {
		t.Fatalf("空句柄读字段该 10092 号: got %q 码 %d", g2, c2)
	}
}
