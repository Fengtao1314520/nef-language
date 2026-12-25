// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import "testing"

func TestParseAndDiffLeakSnapshots(t *testing.T) {
	baseLine := "ok\nleak live_blocks=1 live_bytes=512 oversize_blocks=0 oversize_bytes=0 file_readers=0 sockets=0 procs=0 threads=0 http_streams=0 os_handles=42\n"
	base, ok, err := parseLeakLine(baseLine)
	if err != nil || !ok {
		t.Fatalf("expected valid leak line, got ok=%v err=%v", ok, err)
	}
	if base.LiveBlocks != 1 || base.LiveBytes != 512 || base.OSHandles != 42 {
		t.Fatalf("unexpected base snapshot: %+v", base)
	}

	// Clean run: only R1 (512B trace buffer) present in both baseline and workload -> delta 0, Passed.
	clean, ok, err := parseLeakLine("leak live_blocks=1 live_bytes=512 oversize_blocks=0 oversize_bytes=0 file_readers=0 sockets=0 procs=0 threads=0 http_streams=0 os_handles=42\n")
	if err != nil || !ok {
		t.Fatalf("parse clean failed: ok=%v err=%v", ok, err)
	}
	if d := diffLeakSnapshots(base, clean); !d.Passed {
		t.Fatalf("expected clean differential gate to pass, got %+v", d)
	}

	// Intentional handle leak: file_readers=2, sockets=1 -> must fail.
	leaked, ok, err := parseLeakLine("leak live_blocks=3 live_bytes=600 oversize_blocks=0 oversize_bytes=0 file_readers=2 sockets=1 procs=0 threads=0 http_streams=0 os_handles=45\n")
	if err != nil || !ok {
		t.Fatalf("parse leaked failed: ok=%v err=%v", ok, err)
	}
	d := diffLeakSnapshots(base, leaked)
	if d.Passed || d.DeltaFileReaders != 2 || d.DeltaSockets != 1 || d.DeltaLiveBlocks != 2 {
		t.Fatalf("expected intentional leak to be caught, got %+v", d)
	}
}
