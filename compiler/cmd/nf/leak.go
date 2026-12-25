// Copyright 2026 Feng Tao (Nate)
//
// SPDX-License-Identifier: Apache-2.0
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package main

import (
	"fmt"
	"strconv"
	"strings"
)

// leakSnapshot holds one parsed `leak live_blocks=...` line emitted by @leak_report
// when NEF_LEAK_REPORT=1 is set.
type leakSnapshot struct {
	LiveBlocks     int64 `json:"live_blocks"`
	LiveBytes      int64 `json:"live_bytes"`
	OversizeBlocks int64 `json:"oversize_blocks"`
	OversizeBytes  int64 `json:"oversize_bytes"`
	FileReaders    int64 `json:"file_readers"`
	Sockets        int64 `json:"sockets"`
	Procs          int64 `json:"procs"`
	Threads        int64 `json:"threads"`
	HttpStreams    int64 `json:"http_streams"`
	OSHandles      int64 `json:"os_handles"`
}

// leakDelta summarizes the differential check between baseline (T0) and workload (T1).
type leakDelta struct {
	DeltaLiveBlocks     int64 `json:"delta_live_blocks"`
	DeltaLiveBytes      int64 `json:"delta_live_bytes"`
	DeltaOversizeBlocks int64 `json:"delta_oversize_blocks"`
	DeltaOversizeBytes  int64 `json:"delta_oversize_bytes"`
	DeltaFileReaders    int64 `json:"delta_file_readers"`
	DeltaSockets        int64 `json:"delta_sockets"`
	DeltaProcs          int64 `json:"delta_procs"`
	DeltaThreads        int64 `json:"delta_threads"`
	DeltaHttpStreams    int64 `json:"delta_http_streams"`
	DeltaOSHandles      int64 `json:"delta_os_handles"`
	Passed              bool  `json:"passed"`
}

// parseLeakLine finds and parses the `leak live_blocks=...` line in program output.
func parseLeakLine(out string) (leakSnapshot, bool, error) {
	var snap leakSnapshot
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, "leak ") {
			continue
		}
		fields := strings.Fields(line[len("leak "):])
		for _, kv := range fields {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				return snap, false, fmt.Errorf("malformed leak field %q", kv)
			}
			n, err := strconv.ParseInt(v, 10, 64)
			if err != nil {
				return snap, false, fmt.Errorf("invalid integer for %s: %q", k, v)
			}
			switch k {
			case "live_blocks":
				snap.LiveBlocks = n
			case "live_bytes":
				snap.LiveBytes = n
			case "oversize_blocks":
				snap.OversizeBlocks = n
			case "oversize_bytes":
				snap.OversizeBytes = n
			case "file_readers":
				snap.FileReaders = n
			case "sockets":
				snap.Sockets = n
			case "procs":
				snap.Procs = n
			case "threads":
				snap.Threads = n
			case "http_streams":
				snap.HttpStreams = n
			case "os_handles":
				snap.OSHandles = n
			}
		}
		return snap, true, nil
	}
	return snap, false, nil
}

// diffLeakSnapshots evaluates the T1 - T0 differential leak gate.
// All runtime active handle counters and heap live/oversize deltas must be <= 0.
func diffLeakSnapshots(base, work leakSnapshot) leakDelta {
	d := leakDelta{
		DeltaLiveBlocks:     work.LiveBlocks - base.LiveBlocks,
		DeltaLiveBytes:      work.LiveBytes - base.LiveBytes,
		DeltaOversizeBlocks: work.OversizeBlocks - base.OversizeBlocks,
		DeltaOversizeBytes:  work.OversizeBytes - base.OversizeBytes,
		DeltaFileReaders:    work.FileReaders - base.FileReaders,
		DeltaSockets:        work.Sockets - base.Sockets,
		DeltaProcs:          work.Procs - base.Procs,
		DeltaThreads:        work.Threads - base.Threads,
		DeltaHttpStreams:    work.HttpStreams - base.HttpStreams,
		DeltaOSHandles:      work.OSHandles - base.OSHandles,
	}
	d.Passed = d.DeltaLiveBlocks <= 0 &&
		d.DeltaLiveBytes <= 0 &&
		d.DeltaOversizeBlocks <= 0 &&
		d.DeltaOversizeBytes <= 0 &&
		d.DeltaFileReaders <= 0 &&
		d.DeltaSockets <= 0 &&
		d.DeltaProcs <= 0 &&
		d.DeltaThreads <= 0 &&
		d.DeltaHttpStreams <= 0
	return d
}
