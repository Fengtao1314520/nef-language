// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// bytes_e2e_test.go covers two things:
//
// One, the `file.read_bytes` and `file.write_bytes` pair still works normally after the type
// change - what is returned and received is no longer `list<byte>`, but the contiguous memory
// block of `bytes`.
// No error code changed: unreadable is still 10041, unwritable is still 10042, path not
// convertible is still 10051.
//
// Two, the `bytes` type itself: `bytes.allocate(capacity)`, `length`, index read/write,
// `slice(start, end)`, print shape, empty handle, out of bounds, and the "who releases the
// block" rule.

// TestFileReadBytes uses binary data: the `FF FE`-prefixed segment is not valid UTF-8, `file.read`
// throws 10044 on it, and this one still returns those ten bytes. 0 and 0x80 are preserved as-is,
// `\r\n` is not modified, a non-ASCII character is still three bytes, and the length is the byte count (`file.size`
// being equal to it is exactly this point).
func TestFileReadBytes(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "raw.bin")
	// Ten bytes: FF FE first (not valid UTF-8), `\r\n`, a three-byte character (E7 AC AC), 0, and 80
	raw := []byte{0xFF, 0xFE, 0x41, 0x0D, 0x0A, 0xE7, 0xAC, 0xAC, 0x00, 0x80}
	if err := os.WriteFile(p, raw, 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	pp := filepath.ToSlash(p)
	got, code := run(t, `
let buf:Bytes = file.read_bytes("`+pp+`")
console.print(length(buf))
console.print(buf[0], buf[1], buf[2])
console.print(buf[3], buf[4])
console.print(buf[5], buf[6], buf[7])
console.print(buf[8], buf[9])
console.print(file.size("`+pp+`") == length(buf))
`)
	want := "10\n255 254 65\n13 10\n231 172 172\n0 128\ntrue\n"
	if got != want || code != 0 {
		t.Fatalf("got %q code %d, want %q", got, code, want)
	}
}

// TestFileReadBytesNoUTF8Check verifies "the bytes path does not do encoding validation": the same
// bytes, the text path throws 10044, the bytes path returns the length.
func TestFileReadBytesNoUTF8Check(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "坏字节.bin")
	if err := os.WriteFile(p, []byte{0xFF, 0xFE, 0x41}, 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	pp := filepath.ToSlash(p)
	got, code := run(t, `
let p:string = "`+pp+`"
console.print(length(file.read_bytes(p)))
`)
	if got != "3\n" || code != 0 {
		t.Fatalf("bytes read should still return three bytes: got %q code %d", got, code)
	}
	if text, textCode := run(t, `console.print(file.read("`+pp+`"))`); textCode != 1 ||
		!strings.Contains(text, "10044): file is not valid UTF-8") {
		t.Fatalf("the same bytes going through the text path should hit 10044: %q code %d", text, textCode)
	}
}

// TestFileBytesRoundTrip writes out all 256 byte values and reads them back: not one more, not
// one less, order unchanged, the sum 0+1+...+255 = 32640 is the most direct evidence. Writing to
// that slot must be written as `i as byte` - the language rule is that both sides of arithmetic
// must be the same type, and `byte` itself does not sit on either side of an operation.
func TestFileBytesRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.ToSlash(filepath.Join(dir, "all.bin"))
	got, code := run(t, `
let p:string = "`+p+`"
let buf:Bytes = bytes.allocate(256)
for (i:int from 0 until 256) {
    buf[i] = i as byte
}
file.write_bytes(p, buf)
let back:Bytes = file.read_bytes(p)
let sum:int = 0
for (i:int from 0 until length(back)) {
    sum = sum + (back[i] as int)
}
console.print(length(buf), length(back))
console.print(sum)
console.print(back[0], back[255])
`)
	want := "256 256\n32640\n0 255\n"
	if got != want || code != 0 {
		t.Fatalf("往返不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, "all.bin")); err != nil || len(raw) != 256 {
		t.Fatalf("文件里应该是 256 个字节，得到 %d 个（%v）", len(raw), err)
	}
}

// block, and writing an empty block creates a zero-byte file.
func TestFileBytesEmpty(t *testing.T) {
	dir := t.TempDir()
	in := filepath.Join(dir, "空.bin")
	if err := os.WriteFile(in, nil, 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	out := filepath.ToSlash(filepath.Join(dir, "也空.bin"))
	got, code := run(t, `
console.print(length(file.read_bytes("`+filepath.ToSlash(in)+`")))
let none:Bytes = bytes.allocate(0)
file.write_bytes("`+out+`", none)
console.print(file.size("`+out+`"), length(file.read_bytes("`+out+`")))
`)
	want := "0\n0 0\n"
	if got != want || code != 0 {
		t.Fatalf("空的那两头不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestFileBytesOverwritesWhole checks the whole-file-write side: a nine-byte file written with four bytes
// becomes four bytes, matching file.write (it is not an overwrite from slot zero with the tail kept).
func TestFileBytesOverwritesWhole(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "old.txt")
	if err := os.WriteFile(p, []byte("甲乙丙"), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	pp := filepath.ToSlash(p)
	got, code := run(t, `
let p:string = "`+pp+`"
let src:Bytes = bytes.allocate(4)
src[0] = 1
src[1] = 2
src[2] = 3
src[3] = 4
file.write_bytes(p, src)
let back:Bytes = file.read_bytes(p)
console.print(length(back), file.size(p))
console.print(back[0], back[1], back[2], back[3])
`)
	want := "4 4\n1 2 3 4\n"
	if got != want || code != 0 {
		t.Fatalf("覆盖那一段不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestFileWriteBytesKeepsBlock checks the handing-over side: a bytes block can be handed in twice and
// the original holder. Reading it straight back confirms the three slots did not change.
func TestFileWriteBytesKeepsBlock(t *testing.T) {
	dir := t.TempDir()
	first := filepath.ToSlash(filepath.Join(dir, "甲.bin"))
	second := filepath.ToSlash(filepath.Join(dir, "乙.bin"))
	got, code := run(t, `
let buf:Bytes = bytes.allocate(3)
buf[0] = 10
buf[1] = 20
buf[2] = 30
file.write_bytes("`+first+`", buf)
file.write_bytes("`+second+`", buf)
console.print(length(buf), buf[0], buf[2])
let back:Bytes = file.read_bytes("`+second+`")
console.print(back[0], back[1], back[2])
`)
	want := "3 10 30\n10 20 30\n"
	if got != want || code != 0 {
		t.Fatalf("借用那一头不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestFileReadBytesSizes checks "as long as the file is": 1, 4, 5, and 9 bytes each.
// The old version of this case measured container capacity (`minCap` and doubling); with `bytes` there
// is no capacity slot, leaving the boundary at @alloc rounding the data area up to a multiple of eight:
// padding must not count toward length, nor displace read bytes (4 and 5 each cross a rounding boundary, 9 crosses eight).
func TestFileReadBytesSizes(t *testing.T) {
	dir := t.TempDir()
	sizes := []int{1, 4, 5, 9}
	for _, n := range sizes {
		raw := make([]byte, n)
		for i := range raw {
			raw[i] = byte(200 - i) // the first is 200, and each following slot is one less
		}
		if err := os.WriteFile(filepath.Join(dir, "s"+strconv.Itoa(n)+".bin"), raw, 0o644); err != nil {
			t.Fatalf("备料失败：%v", err)
		}
	}
	var src strings.Builder
	for _, n := range sizes {
		p := filepath.ToSlash(filepath.Join(dir, "s"+strconv.Itoa(n)+".bin"))
		fmt.Fprintf(&src, "let b%d:Bytes = file.read_bytes(%q)\n", n, p)
		fmt.Fprintf(&src, "console.print(length(b%d), b%d[0], b%d[%d])\n", n, n, n, n-1)
	}
	var want []string
	for _, n := range sizes {
		want = append(want, fmt.Sprintf("%d %d %d", n, 200, 200-(n-1)))
	}
	got, code := run(t, src.String())
	if got != strings.Join(want, "\n")+"\n" || code != 0 {
		t.Fatalf("那四个尺寸不对：\n got %q 码 %d\nwant %q", got, code, strings.Join(want, "\n")+"\n")
	}
}

// TestFileBytesCodes pins the two reused error codes: a missing file or a directory given to the read
// side both report 10041; writing into a nonexistent directory or writing a directory as a file both
// report 10042 (the same messages as file.read/file.write). A missing file itself is not an error on the write side, which uses createAlways (TestFileBytesRoundTrip works this way).
func TestFileBytesCodes(t *testing.T) {
	dir := t.TempDir()
	gone := filepath.ToSlash(filepath.Join(dir, "没有这个文件.bin"))
	in := filepath.Join(dir, "子目录")
	if err := os.Mkdir(in, 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	deep := filepath.ToSlash(filepath.Join(dir, "没有这一层", "落不下去.bin"))
	cases := []struct {
		src, want string
	}{
		{`console.print(length(file.read_bytes("` + gone + `")))`, "10041): cannot read this file"},
		{`console.print(length(file.read_bytes("` + filepath.ToSlash(in) + `")))`, "10041): cannot read this file"},
		{`file.write_bytes("` + deep + `", bytes.allocate(2))`, "10042): cannot write to this file"},
		{`file.write_bytes("` + filepath.ToSlash(in) + `", bytes.allocate(2))`, "10042): cannot write to this file"},
	}
	for _, c := range cases {
		got, code := run(t, c.src+"\n")
		if code != 1 || !strings.Contains(got, c.want) {
			t.Fatalf("%s 得到 %q 码 %d，要含 %q", c.src, got, code, c.want)
		}
	}
}

// TestBytesShape checks four visible things about this type: length when created, indexed reads and
// `[65, 255, 0]`, byte-for-byte the old `list<byte>` output (the type change altered memory layout, not that line).
func TestBytesShape(t *testing.T) {
	got, code := run(t, `
let b:Bytes = bytes.allocate(4)
console.print(length(b), b)
b[0] = 65
b[1] = 255
b[2] = 0
b[3] = 7
console.print(b)
console.print(b[1])
let mid:Bytes = b.slice(1, 3)
console.print(length(mid), mid)
console.print(b.slice(2, 2), b.slice(0, 4))
let same:list<byte> = [65, 255, 0, 7]
console.print(b == b, length(same))
`)
	want := "4 [0, 0, 0, 0]\n[65, 255, 0, 7]\n255\n2 [255, 0]\n[] [65, 255, 0, 7]\ntrue 4\n"
	if got != want || code != 0 {
		t.Fatalf("那一档的形状不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestBytesSamePrintAsList checks "both paths print identically": one path uses `bytes.allocate` plus
// indexed writes, the other a `list<byte>` literal. This repeats the element-type expectation cases on
// single-byte slots - a one-byte slot and an eight-byte slot must read back the same number.
func TestBytesSamePrintAsList(t *testing.T) {
	got, code := run(t, `
let b:Bytes = bytes.allocate(3)
b[0] = 255
b[1] = 0
b[2] = 65
let xs:list<byte> = [255, 0, 65]
console.print(b)
console.print(xs)
`)
	lines := strings.Split(strings.TrimRight(got, "\n"), "\n")
	if code != 0 || len(lines) != 2 {
		t.Fatalf("两条路都要跑得起来: got %q 码 %d", got, code)
	}
	if lines[0] != "[255, 0, 65]" || lines[1] != lines[0] {
		t.Fatalf("同一串字节两条路印得不一样：bytes 那条 %q，list 那条 %q", lines[0], lines[1])
	}
}

// TestBytesIndexOutOfBounds checks three out-of-range indexing forms each raising 10031 (the same rule
// as containers and text, now applying to bytes): reading past the last slot, reading a negative slot, and writing out of range.
func TestBytesIndexOutOfBounds(t *testing.T) {
	cases := []string{
		`let b:Bytes = bytes.allocate(3)
console.print(b[3])`,
		`let b:Bytes = bytes.allocate(3)
console.print(b[-1])`,
		`let b:Bytes = bytes.allocate(3)
b[3] = 1`,
	}
	for _, src := range cases {
		got, code := run(t, src+"\n")
		if code != 1 || !strings.Contains(got, "10031): index out of bounds") {
			t.Fatalf("%s 得到 %q 码 %d，要 10031 那一句", src, got, code)
		}
	}
}

// TestBytesSliceOutOfBounds checks that slice boundaries follow the same rule as list/string (start
// included, end excluded): an end out of range, a negative index, and a start past the end all raise 10031.
func TestBytesSliceOutOfBounds(t *testing.T) {
	cases := []string{
		`let b:Bytes = bytes.allocate(3)
console.print(b.slice(0, 4))`,
		`let b:Bytes = bytes.allocate(3)
console.print(b.slice(-1, 2))`,
		`let b:Bytes = bytes.allocate(3)
console.print(b.slice(2, 1))`,
	}
	for _, src := range cases {
		got, code := run(t, src+"\n")
		if code != 1 || !strings.Contains(got, "10031): index out of bounds") {
			t.Fatalf("%s 得到 %q 码 %d，要 10031 那一句", src, got, code)
		}
	}
}

// TestBytesNegativeSizeIsRefused checks `bytes.allocate` with a negative size: wrapping to a huge value
// would reach "cannot get memory" (10091), whose message says this machine cannot supply that much, not
// "the sign was wrong". The error code is 10030, the default for the container family.
func TestBytesNegativeSizeIsRefused(t *testing.T) {
	got, code := run(t, `let b:Bytes = bytes.allocate(0 - 4)
console.print(length(b))`)
	if code != 1 || !strings.Contains(got, "10030): the number of bytes requested by bytes.allocate cannot be negative") {
		t.Fatalf("负的那一头得到 %q 码 %d，要 10030 那一句", got, code)
	}
}

// TestBytesNullHandle checks member access on a null handle: all three paths raise 10092, matching container behavior.
func TestBytesNullHandle(t *testing.T) {
	cases := []string{
		`let none:Bytes = null
console.print(length(none))`,
		`let none:Bytes = null
console.print(none[0])`,
		`let none:Bytes = null
console.print(none.slice(0, 1))`,
	}
	for _, src := range cases {
		got, code := run(t, src+"\n")
		if code != 1 || !strings.Contains(got, "10092): null reference dereference") {
			t.Fatalf("%s 得到 %q 码 %d，要 10092 那一句", src, got, code)
		}
	}
	if out, code := run(t, "let none:Bytes = null\nconsole.print(none)\n"); code != 0 || out != "null\n" {
		t.Fatalf("空的句柄印出来要的是 null：%q 码 %d", out, code)
	}
}

// TestBytesReleases checks "who releases a block": one uncaught block per round, one block put in a
// container and destroyed with it, and one small file read per round must all leave cumulative usage
// near the first block after 20,000 rounds - anything more is a leak.
func TestBytesReleases(t *testing.T) {
	dir := t.TempDir()
	p := filepath.ToSlash(filepath.Join(dir, "六十四.bin"))
	if err := os.WriteFile(p, make([]byte, 64), 0o644); err != nil {
		t.Fatalf("备料失败：%v", err)
	}
	cases := []struct {
		name, src string
	}{
		{"每一圈造一块，句柄到名字作废那一处就散", `
for (i:int from 0 until 20000) {
    let b:Bytes = bytes.allocate(24)
    b[0] = 200
}`},
		{"每一圈造一块放进容器，容器自己散", `
let total:int = 0
for (i:int from 0 until 20000) {
    let xs:list<Bytes> = [bytes.allocate(24)]
    total = total + length(xs[0])
}`},
		{"每一圈读一个小文件进来", `
let p:string = "` + p + `"
let total:int = 0
for (i:int from 0 until 20000) {
    let b:Bytes = file.read_bytes(p)
    total = total + length(b)
}
console.print(total)`},
		{"每一圈把一块交给标准库（只读借用，不还别人的）", `
let p:string = "` + p + `"
for (i:int from 0 until 20000) {
    let b:Bytes = bytes.allocate(8)
    file.write_bytes(p, b)
}`},
		{"slice 造出来的那一片归接住它的名字", `
let head:Bytes = bytes.allocate(64)
let total:int = 0
for (i:int from 0 until 20000) {
    let cut:Bytes = head.slice(0, 8)
    total = total + length(cut)
}
console.print(total)`},
	}
	for _, c := range cases {
		_, code := run(t, c.src+"\nconsole.print(1)\n")
		if code != 0 {
			t.Fatalf("%s 跑不起来，码 %d", c.name, code)
		}
		if used := heapAt(t, c.src); used > 4000 {
			t.Errorf("%s：两万圈累计 %d 字节，那几块大概没拆", c.name, used)
		}
	}
}

// TestBytesKeptGrows is the control for the previous case: continuously storing created blocks in a
// top-level list must really grow the cumulative figure. Without it, "small cumulative" above could just mean nothing was created.
func TestBytesKeptGrows(t *testing.T) {
	used := heapAt(t, `
let keep:list<Bytes> = []
for (i:int from 0 until 20000) {
    keep.add(bytes.allocate(24))
}
console.print(length(keep))
`)
	if used < 400000 {
		t.Fatalf("两万圈各留一块 24 字节的，累计只 %d 字节：这一条要的就是真的涨", used)
	}
}

// TestBytesTextRoundTrip checks three text/bytes conversions: empty text, non-ASCII text, and "writing a
// returned `list<byte>`; the site examples and the expectations here are the same decimal numbers.
func TestBytesTextRoundTrip(t *testing.T) {
	dir := t.TempDir()
	p := filepath.ToSlash(filepath.Join(dir, "文本.bin"))
	got, code := run(t, `
let s:string = "甲a"
let bs:Bytes = s.to_bytes()
console.print(length(bs), bs[0], bs[1], bs[2], bs[3])
console.print(text.from_bytes(bs) == s)
console.print(length("".to_bytes()), "".to_bytes())
file.write_bytes("`+p+`", bs)
let back:Bytes = file.read_bytes("`+p+`")
console.print(back == bs)
console.print(text.from_bytes(back))
`)
	want := "4 231 148 178 97\ntrue\n0 []\nfalse\n甲a\n"
	if got != want || code != 0 {
		t.Fatalf("文本与那一档互换不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
}

// TestBytesBase64 checks conversion between bytes and base64 text. Expectations come from Go's
// `encoding/base64` and are compared, so there is no need to hand-write RFC 4648 order - a single wrong position fails a case.
//
// Three things are covered: first, `bytes` stores binary data, so the 0xFF decoded from `/w==` is not
// valid UTF-8, yet this path returns that byte (`text.from_base64` raises 10044 on the same bytes - that
// failure still reports 10014 rather than a new code.
func TestBytesBase64(t *testing.T) {
	cases := [][]byte{
		{},
		{0},
		{255},
		{255, 0, 128},
		{0xFF, 0xFE, 0x41, 0x0D, 0x0A, 0xE7, 0xAC, 0xAC, 0x00, 0x80},
		[]byte("甲a"),
	}
	for _, raw := range cases {
		enc := base64.StdEncoding.EncodeToString(raw)
		var src strings.Builder
		fmt.Fprintf(&src, "let b:Bytes = bytes.allocate(%d)\n", len(raw))
		for i, v := range raw {
			fmt.Fprintf(&src, "b[%d] = %d\n", i, v)
		}
		src.WriteString("console.print(b.to_base64())\n")
		fmt.Fprintf(&src, `let back:Bytes = bytes.from_base64("%s")`+"\n", enc)
		src.WriteString("console.print(length(back), back)\n")
		got, code := run(t, src.String())
		var want strings.Builder
		fmt.Fprintf(&want, "%s\n%d %s\n", enc, len(raw), listOf(raw))
		if got != want.String() || code != 0 {
			t.Fatalf("%v 那一串不对：\n got %q 码 %d\nwant %q", raw, got, code, want.String())
		}
	}

	// For the same bytes, the text side and the byte side produce the same base64 text
	got, code := run(t, `
let s:string = "甲a"
console.print(text.to_base64(s), s.to_bytes().to_base64())
console.print(text.to_base64("a"), text.to_base64("ab"), text.to_base64("abc"), text.to_base64(""))
`)
	want := "55SyYQ== 55SyYQ==\nYQ== YWI= YWJj \n"
	if got != want || code != 0 {
		t.Fatalf("两条路的答复对不上：\n got %q 码 %d\nwant %q", got, code, want)
	}

	// The 0xFF sequence raises 10044 on the text side; on this side it is just an ordinary data byte in a three-byte block
	got, code = run(t, `let b:Bytes = bytes.from_base64("/w==")
console.print(length(b), b[0])`)
	if got != "1 255\n" || code != 0 {
		t.Fatalf("非 UTF-8 的那一串要交回一个字节: got %q 码 %d", got, code)
	}

	for _, s := range []string{"YQ", "a=", "Y Q==", "YQ=A", "===="} {
		got, code = run(t, `console.print(bytes.from_base64("`+s+`"))`)
		if code != 1 || !strings.Contains(got, "10014): text does not parse as base64") {
			t.Fatalf("%q 得到 %q 码 %d，要 10014 那一句", s, got, code)
		}
	}

	// Release ledger: 20,000 rounds each write a base64 text and read back a bytes block; the two blocks
	// named in the source should both be released at end of statement. The name must be written inside the
	// release and count toward the cumulative figure (`s.trim()` measured the same 32 bytes per round), so using it as a control would mislead.
	if used := heapAt(t, `
let b:Bytes = "甲a".to_bytes()
let t:string = b.to_base64()
for (i:int from 0 until 20000) {
    let s:string = b.to_base64()
    let back:Bytes = bytes.from_base64(t)
    console.print(length(s), length(back))
}`); used > 4000 {
		t.Errorf("两万圈各写各读：累计 %d 字节，那两块接住的大概没拆", used)
	}
}

// TestBytesJoin checks joining blocks: several contiguous blocks become one new block, in list order
// and with nothing inserted. This is the basis of the web automated-test framework - WebSocket frames
// `bytes.allocate`, joining two blocks needs a dedicated operation.
func TestBytesJoin(t *testing.T) {
	got, code := run(t, `
let a:Bytes = "甲".to_bytes()
let b:Bytes = "a".to_bytes()
console.print(bytes.join([take a, take b]))
console.print(bytes.join([]))
let z1:Bytes = bytes.allocate(0)
let t1:Bytes = "ab".to_bytes()
console.print(bytes.join([take z1, take t1]))
let t2:Bytes = "ab".to_bytes()
let z2:Bytes = bytes.allocate(0)
console.print(bytes.join([take t2, take z2]))
let z3:Bytes = bytes.allocate(0)
let z4:Bytes = bytes.allocate(0)
console.print(bytes.join([take z3, take z4]))
let head:Bytes = bytes.allocate(2)
head[0] = 255
let m1:Bytes = "甲".to_bytes()
console.print(bytes.join([take head, take m1]))
let xs:list<Bytes> = [bytes.allocate(2), "甲".to_bytes()]
let all:Bytes = bytes.join(xs)
console.print(length(xs), length(all), xs[0], all)
`)
	want := "[231, 148, 178, 97]\n[]\n[97, 98]\n[97, 98]\n[]\n[255, 0, 231, 148, 178]\n2 5 [0, 0] [0, 0, 231, 148, 178]\n"
	if got != want || code != 0 {
		t.Fatalf("并块不对：\n got %q 码 %d\nwant %q", got, code, want)
	}

	// A slot in the list is a null handle: same rule as `text.join`, error 10092
	got, code = run(t, `let none:Bytes = null
let xs:list<Bytes> = [take none]
console.print(bytes.join(xs))`)
	if code != 1 || !strings.Contains(got, "10092): accessing a member or calling a method on an empty handle") {
		t.Fatalf("空句柄那一格得到 %q 码 %d，要 10092 那一句", got, code)
	}

	// and last blocks respectively.
	var many strings.Builder
	many.WriteString("let parts:list<Bytes> = []\n")
	many.WriteString("for (i:int from 0 until 250) {\n    let one:Bytes = bytes.allocate(3)\n    one[0] = 7\n    one[2] = i as byte\n    parts.add(take one)\n}\n")
	many.WriteString("let all:Bytes = bytes.join(parts)\nconsole.print(length(parts), length(all), all[0], all[747], all[749])\n")
	got, code = run(t, many.String())
	if got != "250 750 7 7 249\n" || code != 0 {
		t.Fatalf("二百五十块并一块: got %q 码 %d", got, code)
	}

	// Release ledger: the list stays put and an uncaught joined block should be released at end of statement.
	// retrieved after release and count toward the cumulative figure.
	if used := heapAt(t, `
let parts:list<Bytes> = ["甲".to_bytes(), "a".to_bytes()]
for (i:int from 0 until 20000) {
    let all:Bytes = bytes.join(parts)
    console.print(length(all))
}`); used > 4000 {
		t.Errorf("两万圈各并一块：累计 %d 字节，并出来的那一块大概没拆", used)
	}
}

// listOf writes a byte sequence the way `console.print` does: `[255, 0, 128]`, with `[]` for empty.
func listOf(raw []byte) string {
	parts := make([]string, len(raw))
	for i, v := range raw {
		parts[i] = strconv.Itoa(int(v))
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

// TestBytesInClassField checks that bytes can live in a `class` field: writing one hands over the
// not accept reference types, so they are outside this case.
func TestBytesInClassField(t *testing.T) {
	got, code := run(t, `
class Holder {
    data:Bytes
}
let h:Holder = new Holder(data: bytes.allocate(2))
h.data[0] = 7
console.print(length(h.data), h.data[0])
h.data = bytes.allocate(3)
console.print(h.data)
`)
	want := "2 7\n[0, 0, 0]\n"
	if got != want || code != 0 {
		t.Fatalf("字段那一头不对：\n got %q 码 %d\nwant %q", got, code, want)
	}
	if used := heapAt(t, `
class Holder {
    data:Bytes
}
let total:int = 0
for (i:int from 0 until 20000) {
    let h:Holder = new Holder(data: bytes.allocate(16))
    h.data = bytes.allocate(8)
    total = total + length(h.data)
}
console.print(total)`); used > 4000 {
		t.Errorf("两万圈各换一次字段：累计 %d 字节，换下来的那一块大概没拆", used)
	}
}
