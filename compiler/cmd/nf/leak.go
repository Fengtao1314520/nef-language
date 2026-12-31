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

// leakSnapshot holds one parsed `leak ...` / `leak_pre ...` line emitted by @leak_report
// or @leak_sample when NEF_LEAK_REPORT=1 / NEF_LEAK_SAMPLE=1 is set.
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
	Channels       int64 `json:"channels"`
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
	DeltaChannels       int64 `json:"delta_channels"`
	Passed              bool  `json:"passed"`
}

// leakCheckResult is the `leak` field of a JSON test case when --leak-check is active.
type leakCheckResult struct {
	Checked             bool             `json:"checked"`
	T0                  *leakSnapshot    `json:"t0,omitempty"`
	T1                  *leakSnapshot    `json:"t1,omitempty"`
	T2                  *leakSnapshot    `json:"t2,omitempty"`
	DeltaLiveBlocks     int64            `json:"delta_live_blocks"`
	DeltaLiveBytes      int64            `json:"delta_live_bytes"`
	DeltaOversizeBlocks int64            `json:"delta_oversize_blocks"`
	DeltaOversizeBytes  int64            `json:"delta_oversize_bytes"`
	DeltaHandles        map[string]int64 `json:"delta_handles"`
	RetainedAllowances  []string         `json:"retained_allowances"`
	Passed              bool             `json:"passed"`
	Error               string           `json:"error,omitempty"`
}

// parseLeakLine finds and parses the `leak live_blocks=...` line emitted by @leak_report.
func parseLeakLine(out string) (leakSnapshot, bool, error) {
	return parseLeakLinePrefix(out, "leak ")
}

// parseLeakSampleLine finds and parses the `leak_pre live_blocks=...` line emitted by @leak_sample.
func parseLeakSampleLine(out string) (leakSnapshot, bool, error) {
	return parseLeakLinePrefix(out, "leak_pre ")
}

func parseLeakLinePrefix(out, prefix string) (leakSnapshot, bool, error) {
	var snap leakSnapshot
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		if !strings.HasPrefix(line, prefix) {
			continue
		}
		fields := strings.Fields(line[len(prefix):])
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
			case "channels":
				snap.Channels = n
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
		DeltaChannels:       work.Channels - base.Channels,
	}
	d.Passed = d.DeltaLiveBlocks <= 0 &&
		d.DeltaLiveBytes <= 0 &&
		d.DeltaOversizeBlocks <= 0 &&
		d.DeltaOversizeBytes <= 0 &&
		d.DeltaFileReaders <= 0 &&
		d.DeltaSockets <= 0 &&
		d.DeltaProcs <= 0 &&
		d.DeltaThreads <= 0 &&
		d.DeltaHttpStreams <= 0 &&
		d.DeltaChannels <= 0
	return d
}

// R1/R2 are the only heap blocks a clean program may retain at T2 (after nef.release_top).
// Both are fixed-size runtime caches: 512 B trace buffer per thread that threw, plus at most
// one dynamically built catch message. They never grow with workload rounds; the T1-T0 gate
// catches any per-round growth even inside these two allowances.
const (
	allowedRetainedBlocks = 2
	allowedRetainedBytes  = 1024
)

// evaluateLeakCheck combines the three-point sampling gate:
// T1-T0 must add no live heap blocks, oversize blocks or runtime handles, and T2 (after
// nef.release_top) must leave no runtime handles and no heap beyond R1/R2 allowances.
func evaluateLeakCheck(t0, t1, t2 leakSnapshot, t0OK, t1OK, t2OK bool) leakCheckResult {
	res := leakCheckResult{
		Checked: true,
		T0:      &t0,
		T1:      &t1,
		T2:      &t2,
		DeltaHandles: map[string]int64{
			"file_readers": t1.FileReaders - t0.FileReaders,
			"sockets":      t1.Sockets - t0.Sockets,
			"procs":        t1.Procs - t0.Procs,
			"threads":      t1.Threads - t0.Threads,
			"http_streams": t1.HttpStreams - t0.HttpStreams,
			"os_handles":   t1.OSHandles - t0.OSHandles,
			"channels":     t1.Channels - t0.Channels,
		},
		RetainedAllowances: make([]string, 0, 2),
	}
	if !t0OK || !t1OK || !t2OK {
		res.Error = "missing leak sample line in program output"
		return res
	}
	d := diffLeakSnapshots(t0, t1)
	res.DeltaLiveBlocks = d.DeltaLiveBlocks
	res.DeltaLiveBytes = d.DeltaLiveBytes
	res.DeltaOversizeBlocks = d.DeltaOversizeBlocks
	res.DeltaOversizeBytes = d.DeltaOversizeBytes
	if t2.LiveBytes >= 512 {
		res.RetainedAllowances = append(res.RetainedAllowances, "R1:trace_buf")
	}
	if t2.LiveBytes > 512 {
		res.RetainedAllowances = append(res.RetainedAllowances, "R2:catch_msg")
	}
	t2Clean := t2.FileReaders == 0 && t2.Sockets == 0 && t2.Procs == 0 &&
		t2.Threads == 0 && t2.HttpStreams == 0 && t2.Channels == 0 &&
		t2.OversizeBlocks == 0 && t2.OversizeBytes == 0 &&
		t2.LiveBlocks <= allowedRetainedBlocks && t2.LiveBytes <= allowedRetainedBytes
	res.Passed = d.Passed && t2Clean
	return res
}
