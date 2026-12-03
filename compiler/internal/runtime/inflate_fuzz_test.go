// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// Gate-1: continuous fuzzing of @http_inflate. The decompressor consumes bytes straight from
// an untrusted HTTP response, so malformed streams are its normal input. Each iteration packs
// one arbitrary payload into a real bytes block, runs the machine-code routine in a child
// process, and requires a clean exit; a timeout is reported as a hang rather than swallowed.
package runtime_test

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"neflang.org/nf/internal/x64"
)

func fuzzDeflateSeed(payload string) []byte {
	var buf bytes.Buffer
	w, err := flate.NewWriter(&buf, flate.DefaultCompression)
	if err != nil {
		panic(err)
	}
	_, _ = w.Write([]byte(payload))
	_ = w.Close()
	return buf.Bytes()
}

func fuzzZlibSeed(payload string) []byte {
	var buf bytes.Buffer
	w := zlib.NewWriter(&buf)
	_, _ = w.Write([]byte(payload))
	_ = w.Close()
	return buf.Bytes()
}

func FuzzInflate(f *testing.F) {
	f.Add(fuzzDeflateSeed("hello hello hello"))
	f.Add(fuzzZlibSeed(`{"key":"value"}`))
	f.Add([]byte{0x00, 0x00, 0x00, 0xff, 0xff}) // stored-block header, deliberately truncated
	f.Add([]byte{0x78, 0x9c, 0x03, 0x00})       // zlib header, no body
	f.Add([]byte{0xff})

	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) == 0 || len(data) > 1024 {
			return
		}
		d := newDrv(t)
		d.a.MovImm(x64.RCX, int64(len(data)))
		d.call("@bytes_new")
		d.save(0)
		for i, c := range data {
			d.a.MovLoad(x64.RSI, x64.RBP, -8)
			d.a.MovImm(x64.RDX, int64(c))
			d.a.MovStore8(x64.RSI, int32(8+i), x64.RDX)
		}
		d.a.MovLoad(x64.RCX, x64.RBP, -8)
		d.call("@http_inflate")
		d.save(1)

		path := filepath.Join(t.TempDir(), "fuzz-inflate.exe")
		if err := os.WriteFile(path, d.finish(t, 0), 0o755); err != nil {
			t.Fatalf("cannot write fuzz child: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, path).CombinedOutput()
		if ctx.Err() == context.DeadlineExceeded {
			t.Fatalf("@http_inflate hung for over 2s on %d input bytes", len(data))
		}
		if err != nil {
			ee, ok := err.(*exec.ExitError)
			if !ok {
				t.Fatalf("cannot start fuzz child: %v", err)
			}
			t.Fatalf("@http_inflate crashed (exit %d) on %d input bytes: %q", ee.ExitCode(), len(data), out)
		}
	})
}
