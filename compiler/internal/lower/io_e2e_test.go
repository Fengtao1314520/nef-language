// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"strings"
	"testing"
)

// TestFileWriteRoundTrip: an actual run of the four write-out members: write, read back, append,
// read back again, overwrite, delete.
// The file is under %TMP%, deleted before the test ends, leaving no residue.
//
// These three behaviors are easily masked by "looks right"; this test covers them one by one:
// `file.write` is overwrite not append (after overwriting, only the new content line is read),
// `file.append` continues at the end of the file (creates it first if it does not exist),
// `length` counts code points not bytes (the appended copy is 8 code points, not 16 bytes).
// The last segment verifies "line endings are not translated": the written `\r\n` reads back as
// two characters.
func TestFileWriteRoundTrip(t *testing.T) {
	got, code := run(t, `let where:string = path.join(environment.get("TMP"), "nef_io_demo.txt")
file.write(where, "第一行\n")
console.print(file.exists(where), path.exists(where))
console.print(file.read(where))
file.append(where, "第二行\n")
console.print(file.read(where))
console.print(length(file.read(where)))
file.write(where, "覆盖了\n")
console.print(file.read(where))
file.remove(where)
console.print(file.exists(where))

let fresh:string = path.join(environment.get("TMP"), "nef_io_fresh.txt")
file.append(fresh, "头一遍就建\n")
console.print(file.read(fresh))
file.remove(fresh)
console.print(file.exists(fresh))

let crlf:string = path.join(environment.get("TMP"), "nef_io_crlf.txt")
file.write(crlf, "甲\u000D\n乙\n")
console.print(length(file.read(crlf)))
file.remove(crlf)
`)
	want := "true true\n第一行\n\n第一行\n第二行\n\n8\n覆盖了\n\nfalse\n头一遍就建\n\nfalse\n5\n"
	if got != want || code != 0 {
		t.Fatalf("the four write-out members are wrong:\n got %q code %d\nwant %q", got, code, want)
	}
}

// TestFileWriteThrows: pins error codes: cannot write 10042, cannot delete 10041,
// path cannot be passed 10051, empty handle 10092 - consistent with `file.read`'s 10041 division
// of labor, each one fixed and unchanging.
func TestFileWriteThrows(t *testing.T) {
	cases := []struct {
		name string
		src  string
		want string
	}{
		{"no such directory level below", `file.write(path.join(environment.get("TMP"), "nef_io_none/sub.txt"), "一行")` + "\n", "error (10042): cannot write to this file"},
		{"append to a directory", `file.append(environment.current_directory(), "一行")` + "\n", "error (10042): cannot write to this file"},
		{"delete one that does not exist", `file.remove(path.join(environment.get("TMP"), "nef_io_gone.txt"))` + "\n", "error (10041): cannot delete this file"},
		{"delete a directory", "file.remove(environment.current_directory())\n", "error (10041): cannot delete this file"},
		{"empty path cannot write out", `file.write("", "一行")` + "\n", "error (10051): this path is not usable on this machine"},
		{"empty path as a query", `console.print(file.exists(""))` + "\n", "error (10051): this path is not usable on this machine"},
		{"content is an empty handle", "let z:string = null\nfile.write(\"a.txt\", z)\n", "error (10092)"},
		{"path is an empty handle", "let z:string = null\nfile.remove(z)\n", "error (10092)"},
	}
	for _, one := range cases {
		got, c := run(t, one.src)
		if c != 1 || !strings.Contains(got, one.want) {
			t.Fatalf("%s: got %q code %d, want to contain %q code 1", one.name, got, c, one.want)
		}
	}
}

// TestFileWriteBorrow: verifies that the content and path written out are both read-only borrows:
// after the call, the original two names are still there and can still be used for appending -
// writing a file should not take away the text handed in.
func TestFileWriteBorrow(t *testing.T) {
	got, code := run(t, `let where:string = path.join(environment.get("TMP"), "nef_io_borrow.txt")
let body:string = "借一下\n"
file.write(where, body)
file.append(where, body)
console.print(file.read(where), length(body), length(where) > 0)
file.remove(where)
`)
	want := "借一下\n借一下\n 4 true\n" // the read-back value carries two newlines, and `body` is four characters (three characters plus one newline)
	if got != want || code != 0 {
		t.Fatalf("借用不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}
