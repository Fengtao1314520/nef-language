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
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestIncrementalCacheColdVsWarmTiming measures cold vs warm cache timings for a
// synthetic multi-module project (check + build) and asserts byte-for-byte parity
// with `--no-cache`. It intentionally does not assert fixed millisecond thresholds
// so results stay stable on shared CI runners.
func TestIncrementalCacheColdVsWarmTiming(t *testing.T) {
	const numMods = 20
	projDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(projDir, "nf.json"), []byte(`{"name":"bench","version":"0.1.0","entry":"main.nf"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	var imports strings.Builder
	var sumExpr strings.Builder
	for i := 0; i < numMods; i++ {
		modName := fmt.Sprintf("mod_%02d.nf", i)
		fnName := fmt.Sprintf("val_%02d", i)
		src := fmt.Sprintf("export method %s(x:int):int { return x + %d }\n", fnName, i+1)
		if err := os.WriteFile(filepath.Join(projDir, modName), []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		fmt.Fprintf(&imports, "import { %s } from \"./%s\"\n", fnName, modName)
		if i > 0 {
			sumExpr.WriteString(" + ")
		}
		fmt.Fprintf(&sumExpr, "%s(%d)", fnName, i)
	}
	mainSrc := fmt.Sprintf("%s\nconsole.print(%s)\n", imports.String(), sumExpr.String())
	if err := os.WriteFile(filepath.Join(projDir, "main.nf"), []byte(mainSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	t0 := time.Now()
	if code := cmdCheck([]string{projDir}); code != 0 {
		t.Fatalf("cold cmdCheck failed: %d", code)
	}
	coldCheck := time.Since(t0)

	t1 := time.Now()
	if code := cmdCheck([]string{projDir}); code != 0 {
		t.Fatalf("warm cmdCheck failed: %d", code)
	}
	warmCheck := time.Since(t1)

	outExe := filepath.Join(projDir, "bench.exe")
	t2 := time.Now()
	if code := cmdBuild([]string{"-o", outExe, projDir}); code != 0 {
		t.Fatalf("cold cmdBuild failed: %d", code)
	}
	coldBuild := time.Since(t2)
	coldBytes, err := os.ReadFile(outExe)
	if err != nil {
		t.Fatal(err)
	}

	t3 := time.Now()
	if code := cmdBuild([]string{"-o", outExe, projDir}); code != 0 {
		t.Fatalf("warm cmdBuild failed: %d", code)
	}
	warmBuild := time.Since(t3)
	warmBytes, err := os.ReadFile(outExe)
	if err != nil {
		t.Fatal(err)
	}

	t4 := time.Now()
	if code := cmdBuild([]string{"--no-cache", "-o", outExe, projDir}); code != 0 {
		t.Fatalf("no-cache cmdBuild failed: %d", code)
	}
	noCacheBuild := time.Since(t4)
	noCacheBytes, err := os.ReadFile(outExe)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(coldBytes, warmBytes) || !bytes.Equal(coldBytes, noCacheBytes) {
		t.Fatalf("build outputs differ between cold, warm, and --no-cache runs")
	}

	t.Logf("modules=%d check: cold=%v warm=%v (%.2fx)", numMods+1, coldCheck, warmCheck, speedup(coldCheck, warmCheck))
	t.Logf("modules=%d build: cold=%v warm=%v (%.2fx) no-cache=%v", numMods+1, coldBuild, warmBuild, speedup(coldBuild, warmBuild), noCacheBuild)
}

func speedup(cold, warm time.Duration) float64 {
	if warm <= 0 {
		return 0
	}
	return float64(cold) / float64(warm)
}
