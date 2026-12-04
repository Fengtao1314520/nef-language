// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// The compression e2e group checks four things that unit tests cannot:
// round trips through the whole compiler and PE, interoperability with Go's
// standard deflate/gzip in both directions, a real compression ratio (so a
// stored-block passthrough would fail), and code 10119 on malformed input.

// writeCase puts one payload in a temporary file and returns its slash path.
func writeCase(t *testing.T, dir, name string, data []byte) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatalf("prepare %s: %v", name, err)
	}
	return filepath.ToSlash(p)
}

func compressionCases() []struct {
	name string
	data []byte
} {
	long := make([]byte, 10*1024)
	for i := range long {
		long[i] = "abc"[i%3]
	}
	rnd := make([]byte, 4096)
	for i := range rnd {
		rnd[i] = byte((i*37 + 91) & 0xFF)
	}
	return []struct {
		name string
		data []byte
	}{
		{"empty", nil},
		{"short", []byte("hello deflate")},
		{"repeat", long},
		{"random", rnd},
		{"utf8", []byte("中文 UTF-8 压缩测试：你好，世界！你好，世界！")},
		{"allbytes", func() []byte {
			b := make([]byte, 256)
			for i := range b {
				b[i] = byte(i)
			}
			return b
		}()},
	}
}

// TestDeflateRoundTrip drives compress then decompress inside one program.
func TestDeflateRoundTrip(t *testing.T) {
	dir := t.TempDir()
	for _, c := range compressionCases() {
		t.Run(c.name, func(t *testing.T) {
			in := writeCase(t, dir, "in-"+c.name+".bin", c.data)
			out := filepath.ToSlash(filepath.Join(dir, "out-"+c.name+".bin"))
			src := fmt.Sprintf(`
let raw: bytes = file.read_bytes("%s")
let packed: bytes = bytes.deflate_compress(raw)
let back: bytes = bytes.deflate_decompress(packed)
file.write_bytes("%s", back)
console.print(length(packed))
`, in, out)
			_, code := run(t, src)
			if code != 0 {
				t.Fatalf("exit code %d", code)
			}
			got, err := os.ReadFile(out)
			if err != nil {
				t.Fatalf("read output: %v", err)
			}
			if !bytes.Equal(got, c.data) {
				t.Fatalf("round trip differs: got %d bytes, want %d", len(got), len(c.data))
			}
		})
	}
}

// TestGzipRoundTrip does the same for the container API.
func TestGzipRoundTrip(t *testing.T) {
	dir := t.TempDir()
	for _, c := range compressionCases() {
		t.Run(c.name, func(t *testing.T) {
			in := writeCase(t, dir, "in-"+c.name+".bin", c.data)
			out := filepath.ToSlash(filepath.Join(dir, "out-"+c.name+".bin"))
			src := fmt.Sprintf(`
let raw: bytes = file.read_bytes("%s")
let packed: bytes = bytes.gzip_compress(raw)
let back: bytes = bytes.gzip_decompress(packed)
file.write_bytes("%s", back)
`, in, out)
			_, code := run(t, src)
			if code != 0 {
				t.Fatalf("exit code %d", code)
			}
			got, err := os.ReadFile(out)
			if err != nil {
				t.Fatalf("read output: %v", err)
			}
			if !bytes.Equal(got, c.data) {
				t.Fatalf("gzip round trip differs: got %d bytes, want %d", len(got), len(c.data))
			}
		})
	}
}

// TestInteropGoReadsNef checks our encoder with an independent implementation:
// the nf program writes compressed bytes, Go's flate/gzip readers unpack them.
func TestInteropGoReadsNef(t *testing.T) {
	dir := t.TempDir()
	payload := []byte(strings.Repeat("interop abc ", 300) + "尾巴")
	in := writeCase(t, dir, "plain.bin", payload)
	rawOut := filepath.ToSlash(filepath.Join(dir, "raw.deflate"))
	gzOut := filepath.ToSlash(filepath.Join(dir, "wrapped.gz"))
	_, code := run(t, fmt.Sprintf(`
let raw: bytes = file.read_bytes("%s")
file.write_bytes("%s", bytes.deflate_compress(raw))
file.write_bytes("%s", bytes.gzip_compress(raw))
`, in, rawOut, gzOut))
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}

	raw, err := os.ReadFile(rawOut)
	if err != nil {
		t.Fatal(err)
	}
	zr := flate.NewReader(bytes.NewReader(raw))
	var plain bytes.Buffer
	if _, err := plain.ReadFrom(zr); err != nil {
		t.Fatalf("Go flate cannot read our stream: %v", err)
	}
	zr.Close()
	if !bytes.Equal(plain.Bytes(), payload) {
		t.Fatalf("Go flate decoded %d bytes, want %d", plain.Len(), len(payload))
	}

	gz, err := os.ReadFile(gzOut)
	if err != nil {
		t.Fatal(err)
	}
	gr, err := gzip.NewReader(bytes.NewReader(gz))
	if err != nil {
		t.Fatalf("Go gzip cannot open our header: %v", err)
	}
	var gplain bytes.Buffer
	if _, err := gplain.ReadFrom(gr); err != nil {
		t.Fatalf("Go gzip cannot read our stream: %v", err)
	}
	gr.Close()
	if !bytes.Equal(gplain.Bytes(), payload) {
		t.Fatalf("Go gzip decoded %d bytes, want %d", gplain.Len(), len(payload))
	}
}

// TestInteropNefReadsGo checks the other direction: Go writes standard
// streams, the nf program decodes them and writes the plain bytes back.
func TestInteropNefReadsGo(t *testing.T) {
	dir := t.TempDir()
	payload := []byte(strings.Repeat("标准库互操作 xyz ", 200))

	var rawBuf bytes.Buffer
	fw, err := flate.NewWriter(&rawBuf, flate.DefaultCompression)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := fw.Close(); err != nil {
		t.Fatal(err)
	}
	rawIn := writeCase(t, dir, "go.deflate", rawBuf.Bytes())

	var gzBuf bytes.Buffer
	gw := gzip.NewWriter(&gzBuf)
	if _, err := gw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	gzIn := writeCase(t, dir, "go.gz", gzBuf.Bytes())

	rawOut := filepath.ToSlash(filepath.Join(dir, "raw.out"))
	gzOut := filepath.ToSlash(filepath.Join(dir, "gz.out"))
	_, code := run(t, fmt.Sprintf(`
file.write_bytes("%s", bytes.deflate_decompress(file.read_bytes("%s")))
file.write_bytes("%s", bytes.gzip_decompress(file.read_bytes("%s")))
`, rawOut, rawIn, gzOut, gzIn))
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	for _, out := range []string{rawOut, gzOut} {
		got, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, payload) {
			t.Fatalf("%s decoded %d bytes, want %d", out, len(got), len(payload))
		}
	}
}

// TestCompressionRatio would fail a stored-block implementation: ten
// kilobytes of a three-byte cycle must shrink to well under a third.
func TestCompressionRatio(t *testing.T) {
	dir := t.TempDir()
	payload := make([]byte, 10*1024)
	for i := range payload {
		payload[i] = "abc"[i%3]
	}
	in := writeCase(t, dir, "cycle.bin", payload)
	out := filepath.ToSlash(filepath.Join(dir, "cycle.deflate"))
	got, code := run(t, fmt.Sprintf(`
let raw: bytes = file.read_bytes("%s")
let packed: bytes = bytes.deflate_compress(raw)
file.write_bytes("%s", packed)
console.print(length(packed))
`, in, out))
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	n, err := strconv.Atoi(strings.TrimSpace(got))
	if err != nil {
		t.Fatalf("bad size output %q: %v", got, err)
	}
	if n >= len(payload)/3 {
		t.Fatalf("compression ratio too weak: %d bytes from %d", n, len(payload))
	}
	// And the compressed bytes must still be genuine deflate for Go.
	packed, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	zr := flate.NewReader(bytes.NewReader(packed))
	var plain bytes.Buffer
	if _, err := plain.ReadFrom(zr); err != nil {
		t.Fatalf("Go flate cannot read compressed output: %v", err)
	}
	zr.Close()
	if !bytes.Equal(plain.Bytes(), payload) {
		t.Fatalf("decoded payload differs")
	}
}

// TestGzipBadInput covers both rejection paths: a wrong magic number and a
// valid container whose CRC32 trailer was flipped. Both must throw 10119.
func TestGzipBadInput(t *testing.T) {
	dir := t.TempDir()
	good := filepath.ToSlash(filepath.Join(dir, "good.gz"))
	_, code := run(t, fmt.Sprintf(`file.write_bytes("%s", bytes.gzip_compress(bytes.allocate(1)))`, good))
	if code != 0 {
		t.Fatalf("prepare good gzip: exit %d", code)
	}
	raw, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	badMagic := append([]byte(nil), raw...)
	badMagic[0] = 0x00
	badCRC := append([]byte(nil), raw...)
	badCRC[len(badCRC)-8] ^= 0x40
	badSize := append([]byte(nil), raw...)
	badSize[len(badSize)-1] ^= 0x40
	p1 := writeCase(t, dir, "badmagic.gz", badMagic)
	p2 := writeCase(t, dir, "badcrc.gz", badCRC)
	p3 := writeCase(t, dir, "badsize.gz", badSize)
	p4 := writeCase(t, dir, "short.gz", []byte{0x1F, 0x8B})
	// Valid header, one reserved deflate block type, zero trailer: the header checks pass and
	// the inflate step fails. The failure exit used to free the output slot before it was
	// written, handing @free a stale stack value.
	p5 := writeCase(t, dir, "badbody.gz", []byte{
		0x1F, 0x8B, 0x08, 0x00, 0x00, 0x00, 0x00, 0x00, 0x00, 0xFF,
		0x07,
		0, 0, 0, 0, 0, 0, 0, 0,
	})

	for _, p := range []string{p1, p2, p3, p4, p5} {
		got, code := run(t, fmt.Sprintf(`
try {
    let x: bytes = bytes.gzip_decompress(file.read_bytes("%s"))
    console.print("no error")
} catch (code, msg, at) {
    console.print(code)
}
`, p))
		if code != 0 {
			t.Fatalf("program crashed on %s: code %d, output %q", p, code, got)
		}
		if strings.TrimSpace(got) != "10119" {
			t.Fatalf("%s: got %q, want 10119", p, got)
		}
	}
}

// TestDeflateBadInput rejects a stream with a truncated final block.
func TestDeflateBadInput(t *testing.T) {
	dir := t.TempDir()
	p := writeCase(t, dir, "truncated.deflate", []byte{0x03})
	got, code := run(t, fmt.Sprintf(`
try {
    let x: bytes = bytes.deflate_decompress(file.read_bytes("%s"))
    console.print("no error")
} catch (code, msg, at) {
    console.print(code)
}
`, p))
	if code != 0 {
		t.Fatalf("program crashed: code %d, output %q", code, got)
	}
	if strings.TrimSpace(got) != "10119" {
		t.Fatalf("got %q, want 10119", got)
	}
}

// TestGzipOptionalHeader builds a Go gzip stream with a name and an extra
// field, so the header-skipping path is exercised with a real container.
func TestGzipOptionalHeader(t *testing.T) {
	dir := t.TempDir()
	payload := []byte("optional header fields")
	var buf bytes.Buffer
	gw := gzip.NewWriter(&buf)
	gw.Name = "payload.txt"
	gw.Comment = "made by Go"
	gw.Extra = []byte{0x04, 0x00, 'a', 'b', 'c', 'd'}
	if _, err := gw.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := gw.Close(); err != nil {
		t.Fatal(err)
	}
	in := writeCase(t, dir, "named.gz", buf.Bytes())
	out := filepath.ToSlash(filepath.Join(dir, "named.out"))
	_, code := run(t, fmt.Sprintf(`file.write_bytes("%s", bytes.gzip_decompress(file.read_bytes("%s")))`, out, in))
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, payload) {
		t.Fatalf("optional-header decode differs: %q", got)
	}
}

// TestCompressionHeap measures both the cumulative arena growth and Gate-1's
// exact live counters across many compress/decompress rounds.
func TestCompressionHeap(t *testing.T) {
	t.Setenv("NEF_HEAP", "1")
	// Each API is measured on its own: every workspace and output buffer is
	// released on both paths, so neither adds bytes per extra round.
	compress := `
let total:int = 0
for (i:int from 0 until @N@) {
    let raw:bytes = bytes.allocate(512)
    let packed:bytes = bytes.deflate_compress(raw)
    total = total + length(packed)
}
console.print(total)
`
	decompress := `
let seed:bytes = bytes.deflate_compress(bytes.allocate(512))
let total:int = 0
for (i:int from 0 until @N@) {
    let back:bytes = bytes.deflate_decompress(seed)
    total = total + length(back)
}
console.print(total)
`
	for _, tc := range []struct {
		name string
		tmpl string
	}{{"compress", compress}, {"decompress", decompress}} {
		if slope := heapSlope(t, tc.tmpl); slope > 64 {
			t.Errorf("%s: heap grows %.1f bytes per round", tc.name, slope)
		}
	}

	// Combined workload: every block handed out by @alloc must be back on
	// the free chain, so the exact live-block counter returns to zero.
	tmpl := `
let total:int = 0
for (i:int from 0 until 20) {
    let raw:bytes = bytes.allocate(512)
    let packed:bytes = bytes.deflate_compress(raw)
    let back:bytes = bytes.deflate_decompress(packed)
    let gz:bytes = bytes.gzip_compress(raw)
    let gback:bytes = bytes.gzip_decompress(gz)
    total = total + length(packed) + length(back) + length(gz) + length(gback)
}
console.print(total)
`
	out, code := run(t, tmpl)
	if code != 0 {
		t.Fatalf("heap probe exit code %d:\n%s", code, out)
	}
	_, _, _, blocks, _ := heapGates(t, out)
	if blocks != 0 {
		t.Fatalf("compression left %d live blocks", blocks)
	}
}

// TestGzipTrailerBytes pins the container layout itself: magic, method,
// flags, mtime/XFL/OS, then CRC32 and ISIZE in little-endian order.
func TestGzipTrailerBytes(t *testing.T) {
	dir := t.TempDir()
	out := filepath.ToSlash(filepath.Join(dir, "layout.gz"))
	payload := []byte("abcd")
	in := writeCase(t, dir, "layout.bin", payload)
	_, code := run(t, fmt.Sprintf(`file.write_bytes("%s", bytes.gzip_compress(file.read_bytes("%s")))`, out, in))
	if code != 0 {
		t.Fatalf("exit code %d", code)
	}
	raw, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	wantHead := []byte{0x1F, 0x8B, 8, 0, 0, 0, 0, 0, 0, 0xFF}
	if !bytes.Equal(raw[:10], wantHead) {
		t.Fatalf("gzip header: % x, want % x", raw[:10], wantHead)
	}
	// CRC32("abcd") = 0xED82CD11 and ISIZE = 4, both little-endian.
	if got := binary.LittleEndian.Uint32(raw[len(raw)-8:]); got != 0xED82CD11 {
		t.Fatalf("CRC32 word = %08X, want ED82CD11", got)
	}
	if got := binary.LittleEndian.Uint32(raw[len(raw)-4:]); got != uint32(len(payload)) {
		t.Fatalf("ISIZE = %d, want %d", got, len(payload))
	}
}
