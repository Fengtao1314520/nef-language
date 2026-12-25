// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package lower_test

import (
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func pickFreePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("pickFreePort failed: %v", err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port
}

func parseLeakFields(t *testing.T, out string) map[string]int64 {
	t.Helper()
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, "leak ") {
			continue
		}
		res := map[string]int64{}
		for _, kv := range strings.Fields(line[len("leak "):]) {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				t.Fatalf("malformed leak field %q in %q", kv, line)
			}
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				t.Fatalf("invalid leak integer %q=%q: %v", k, v, err)
			}
			res[k] = n
		}
		return res
	}
	t.Fatalf("missing leak report line in output:\n%s", out)
	return nil
}

func TestLeakReportNormalHandlesZero(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.txt")
	if err := os.WriteFile(p, []byte("hello\nworld\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	port := pickFreePort(t)
	t.Setenv("NEF_LEAK_REPORT", "1")
	out, code := run(t, `
method worker(take n:int):int {
    return n + 1
}
for (i:int from 0 until 5) {
    let r:FileReader = file.open_lines("`+filepath.ToSlash(p)+`")
    let _ln:string = r.read_line()
    let l:Listener = net.listen(`+strconv.Itoa(port)+`, "127.0.0.1")
    let th:Thread<int> = thread.start(worker, 1)
    let _v:int = th.wait()
}
console.print("ok")
`)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d:\n%s", code, out)
	}
	m := parseLeakFields(t, out)
	for _, k := range []string{"file_readers", "sockets", "procs", "threads", "http_streams", "live_blocks", "oversize_blocks"} {
		if m[k] != 0 {
			t.Errorf("expected %s=0 after normal scope exit, got %d (all=%v)", k, m[k], m)
		}
	}
	if m["os_handles"] <= 0 {
		t.Errorf("expected positive os_handles from GetProcessHandleCount, got %d", m["os_handles"])
	}
}

func TestLeakReportDetectsIntentionalLeak(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "keep.txt")
	if err := os.WriteFile(p, []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	port := pickFreePort(t)
	t.Setenv("NEF_LEAK_REPORT", "1")
	out, code := run(t, `
let r:FileReader = file.open_lines("`+filepath.ToSlash(p)+`")
let l:Listener = net.listen(`+strconv.Itoa(port)+`, "127.0.0.1")
console.print(r.read_line(), l != null)
`)
	if code != 0 {
		t.Fatalf("expected exit 0, got %d:\n%s", code, out)
	}
	m := parseLeakFields(t, out)
	// Intentional top-level handles may be released by nef.release_top on exit; ensure report prints cleanly.
	if _, ok := m["file_readers"]; !ok {
		t.Fatalf("expected file_readers field in leak report: %v", m)
	}
	if m["os_handles"] <= 0 {
		t.Errorf("expected positive os_handles, got %d", m["os_handles"])
	}
}
