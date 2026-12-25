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
	"os"
	"path/filepath"
	"sort"
	"strings"

	"neflang.org/nf/internal/cache"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/pkgfmt"
	"neflang.org/nf/internal/pkgload"
)

// isProjectCacheTarget reports whether target should use project-level `.nf-cache/`.
// Project mode is active when target is a directory or when a `nf.json` manifest
// exists in projectDir. Standalone single-file invocations never write `.nf-cache/`.
func isProjectCacheTarget(target, projectDir string) bool {
	if projectDir == "" {
		return false
	}
	if fi, err := os.Stat(filepath.FromSlash(target)); err == nil && fi.IsDir() {
		return true
	}
	manifest := filepath.Join(filepath.FromSlash(projectDir), pkgfmt.Manifest)
	if _, err := os.Stat(manifest); err == nil {
		return true
	}
	return false
}

// collectProgramGraph extracts normalized content hashes and direct dependency edges
// for every file loaded into prog.
func collectProgramGraph(prog *check.Program, pk *pkgload.Loader) (map[string]string, map[string][]string) {
	hashes := make(map[string]string, len(prog.Files))
	deps := make(map[string][]string, len(prog.Files))
	for _, f := range prog.Files {
		given := filepath.ToSlash(f.Path)
		abs, err := filepath.Abs(given)
		if err != nil {
			continue
		}
		key := filepath.ToSlash(pkgload.RealCase(abs))
		if src, ok := pk.ReadSource(key); ok {
			hashes[given] = cache.ContentHash(src)
		}
		var direct []string
		seenDep := map[string]bool{}
		root := ""
		if prog.PkgRoots != nil {
			root = prog.PkgRoots[given]
		}
		for _, imp := range f.Imports {
			var depPath string
			if imp.Package != "" {
				if _, facade, rerr := pk.Resolve(prog, given, imp.Path, root); rerr == nil {
					depPath = filepath.ToSlash(facade)
				}
			} else if check.IsLocalImportPath(imp.Path) {
				depPath = check.ResolveImportPath(given, imp.Path)
			}
			if depPath != "" && !seenDep[depPath] {
				seenDep[depPath] = true
				direct = append(direct, depPath)
			}
		}
		sort.Strings(direct)
		deps[given] = direct
	}
	return hashes, deps
}

func toCachedDiags(list []check.Error) []cache.CachedDiag {
	if len(list) == 0 {
		return nil
	}
	out := make([]cache.CachedDiag, 0, len(list))
	for _, e := range list {
		var rel []cache.CachedRelated
		for _, r := range e.Related {
			rel = append(rel, cache.CachedRelated{
				File: filepath.ToSlash(r.File),
				Line: r.Line,
				Col:  r.Col,
				Msg:  r.Msg,
			})
		}
		out = append(out, cache.CachedDiag{
			File:    filepath.ToSlash(e.File),
			Line:    e.Line,
			Col:     e.Col,
			Msg:     e.Msg,
			Related: rel,
		})
	}
	return out
}

func fromCachedDiags(list []cache.CachedDiag) []check.Error {
	if len(list) == 0 {
		return nil
	}
	out := make([]check.Error, 0, len(list))
	for _, e := range list {
		var rel []check.RelatedInfo
		for _, r := range e.Related {
			rel = append(rel, check.RelatedInfo{
				File: r.File,
				Line: r.Line,
				Col:  r.Col,
				Msg:  r.Msg,
			})
		}
		out = append(out, check.Error{
			File:    e.File,
			Line:    e.Line,
			Col:     e.Col,
			Msg:     e.Msg,
			Related: rel,
		})
	}
	return out
}

func toCachedPtrDiags(list []*check.Error) []cache.CachedDiag {
	if len(list) == 0 {
		return nil
	}
	flat := make([]check.Error, 0, len(list))
	for _, e := range list {
		if e != nil {
			flat = append(flat, *e)
		}
	}
	return toCachedDiags(flat)
}

func fromCachedPtrDiags(list []cache.CachedDiag) []*check.Error {
	flat := fromCachedDiags(list)
	if len(flat) == 0 {
		return nil
	}
	out := make([]*check.Error, len(flat))
	for i := range flat {
		cp := flat[i]
		out[i] = &cp
	}
	return out
}

// saveProgramModules persists per-module cache entries for missed modules.
// Entry-level check diagnostics are stored on the entry module; untouched hit
// modules keep their existing on-disk entries intact.
func saveProgramModules(store *cache.Store, entry string, hashes map[string]string, deps map[string][]string,
	errs, checkWarns []check.Error, lintWarns []*check.Error) string {
	tkeys := cache.ComputeTransitiveKeys(hashes, deps, store.Fingerprint)
	entryNorm := filepath.ToSlash(entry)
	mods := make([]string, 0, len(hashes))
	for m := range hashes {
		mods = append(mods, m)
	}
	sort.Strings(mods)

	for _, m := range mods {
		ent, ok := store.LoadModule(m)
		hit := ok && ent.ContentHash == hashes[m] && ent.TransitiveKey == tkeys[m]
		if hit && m != entryNorm {
			continue
		}
		if !hit || m == entryNorm {
			out := &cache.ModuleEntry{
				Path:          m,
				ContentHash:   hashes[m],
				Deps:          deps[m],
				TransitiveKey: tkeys[m],
			}
			if m == entryNorm {
				out.CheckErrors = toCachedDiags(errs)
				out.CheckWarnings = toCachedDiags(checkWarns)
				out.LintWarnings = toCachedPtrDiags(lintWarns)
			}
			// Best-effort cache write: failing to persist must not fail compilation.
			_ = store.SaveModule(out)
		}
	}
	return tkeys[entryNorm]
}

// fastProbeSource returns a readSource callback backed by pk.ReadSource.
func fastProbeSource(pk *pkgload.Loader) func(string) (string, bool) {
	return func(p string) (string, bool) {
		abs, err := filepath.Abs(filepath.FromSlash(p))
		if err != nil {
			return "", false
		}
		key := filepath.ToSlash(pkgload.RealCase(abs))
		return pk.ReadSource(key)
	}
}

// cmdClean removes `<dir>/.nf-cache/` (defaulting to `.` when no directory is passed).
func cmdClean(args []string) int {
	p, err := parseCLI(args, nil, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if p.Help {
		return printSubHelp("clean")
	}
	if len(p.Pos) > 1 {
		fmt.Fprintln(os.Stderr, "usage: nf clean [dir]")
		return 2
	}
	dir := "."
	if len(p.Pos) == 1 {
		dir = p.Pos[0]
	}
	cacheDir := filepath.Join(filepath.FromSlash(dir), cache.DirName)
	if err := cache.Clean(dir); err != nil {
		fmt.Fprintf(os.Stderr, "cannot clean %s: %v\n", filepath.ToSlash(cacheDir), err)
		return 1
	}
	fmt.Printf("cleaned %s\n", strings.TrimPrefix(filepath.ToSlash(cacheDir), "./"))
	return 0
}
