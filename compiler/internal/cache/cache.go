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

// Package cache implements module/file-level incremental compilation caching
// stored under `<projectRoot>/.nf-cache/`.
package cache

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

const (
	// DirName is the cache directory created at the project root in project mode.
	DirName = ".nf-cache"
	// FormatVersion is bumped whenever the on-disk cache schema changes.
	FormatVersion = 1
)

// CachedRelated mirrors check.RelatedInfo in JSON-serializable form.
type CachedRelated struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Col  int    `json:"col"`
	Msg  string `json:"msg"`
}

// CachedDiag mirrors check.Error in JSON-serializable form.
type CachedDiag struct {
	File    string          `json:"file"`
	Line    int             `json:"line"`
	Col     int             `json:"col"`
	Msg     string          `json:"msg"`
	Related []CachedRelated `json:"related,omitempty"`
}

// ModuleEntry stores the cached validation state for a single source file/module.
type ModuleEntry struct {
	FormatVersion       int          `json:"format_version"`
	CompilerFingerprint string       `json:"compiler_fingerprint"`
	Path                string       `json:"path"`
	ContentHash         string       `json:"content_hash"`
	Deps                []string     `json:"deps"`
	TransitiveKey       string       `json:"transitive_key"`
	CheckErrors         []CachedDiag `json:"check_errors,omitempty"`
	CheckWarnings       []CachedDiag `json:"check_warnings,omitempty"`
	LintWarnings        []CachedDiag `json:"lint_warnings,omitempty"`
}

// BuildEntry stores metadata for a cached PE build artifact keyed by the entry
// module's transitive fingerprint and output filename.
type BuildEntry struct {
	FormatVersion       int    `json:"format_version"`
	CompilerFingerprint string `json:"compiler_fingerprint"`
	EntryKey            string `json:"entry_key"`
	OriginalFilename    string `json:"original_filename"`
	BinarySHA256        string `json:"binary_sha256"`
}

// ProbeResult summarizes which modules hit or missed the cache.
type ProbeResult struct {
	Hits   []string
	Misses []string
	AllHit bool
}

// Store manages `.nf-cache/` for one project root and compiler fingerprint.
type Store struct {
	Root        string
	Dir         string
	Fingerprint string
}

// New constructs a Store rooted at `<projectRoot>/.nf-cache`.
func New(projectRoot, compilerFingerprint string) *Store {
	cleanRoot := filepath.Clean(projectRoot)
	return &Store{
		Root:        cleanRoot,
		Dir:         filepath.Join(cleanRoot, DirName),
		Fingerprint: compilerFingerprint,
	}
}

// Clean removes `<projectRoot>/.nf-cache` if present.
func Clean(projectRoot string) error {
	return os.RemoveAll(filepath.Join(filepath.Clean(projectRoot), DirName))
}

// ContentHash computes the SHA-256 hex digest of src after normalizing CRLF to LF.
func ContentHash(src string) string {
	norm := strings.ReplaceAll(src, "\r\n", "\n")
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:])
}

// BuildFingerprint combines compiler version, target triple, and semantic options
// into a deterministic hex fingerprint.
func BuildFingerprint(version, target string, opts ...string) string {
	h := sha256.New()
	h.Write([]byte("v=" + version + "\nt=" + target + "\nf=" + strconv.Itoa(FormatVersion) + "\n"))
	for _, o := range opts {
		h.Write([]byte("o=" + o + "\n"))
	}
	return hex.EncodeToString(h.Sum(nil))
}

func sha256Hex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func (s *Store) moduleFile(modPath string) string {
	// Partition module cache entries by fingerprint so alternating between
	// `nf check`, `nf check --lint`, and `nf build` does not overwrite each other's files.
	return filepath.Join(s.Dir, "modules", s.Fingerprint, sha256Hex(filepath.ToSlash(modPath))+".json")
}

func (s *Store) buildMetaFile(entryKey, originalFilename string) string {
	return filepath.Join(s.Dir, "builds", sha256Hex(entryKey+"\x00"+originalFilename)+".json")
}

func (s *Store) buildBinFile(entryKey, originalFilename string) string {
	return filepath.Join(s.Dir, "builds", sha256Hex(entryKey+"\x00"+originalFilename)+".bin")
}

// ComputeTransitiveKeys computes a deterministic transitive dependency hash for every
// module in contentHashes, incorporating compilerFingerprint, each module's own
// contentHash, and the transitive keys of all direct/transitive dependencies.
// Cycles are handled deterministically without infinite recursion.
func ComputeTransitiveKeys(contentHashes map[string]string, deps map[string][]string, compilerFingerprint string) map[string]string {
	out := make(map[string]string, len(contentHashes))
	mods := make([]string, 0, len(contentHashes))
	for m := range contentHashes {
		mods = append(mods, m)
	}
	sort.Strings(mods)

	for _, m := range mods {
		visited := map[string]bool{}
		queue := []string{m}
		visited[m] = true
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			for _, d := range deps[cur] {
				if !visited[d] {
					visited[d] = true
					queue = append(queue, d)
				}
			}
		}
		sub := make([]string, 0, len(visited))
		for k := range visited {
			sub = append(sub, k)
		}
		sort.Strings(sub)

		h := sha256.New()
		h.Write([]byte("fmt=" + strconv.Itoa(FormatVersion) + "\n"))
		h.Write([]byte("fp=" + compilerFingerprint + "\n"))
		h.Write([]byte("root=" + m + "\n"))
		for _, k := range sub {
			h.Write([]byte("mod=" + k + ":" + contentHashes[k] + "\n"))
			dlist := append([]string(nil), deps[k]...)
			sort.Strings(dlist)
			for _, d := range dlist {
				h.Write([]byte("dep=" + k + "->" + d + "\n"))
			}
		}
		out[m] = hex.EncodeToString(h.Sum(nil))
	}
	return out
}

// LoadModule reads and validates the cached ModuleEntry for modPath.
// Returns (nil, false) on missing, unreadable, corrupted, or version-mismatched files.
func (s *Store) LoadModule(modPath string) (*ModuleEntry, bool) {
	raw, err := os.ReadFile(s.moduleFile(modPath))
	if err != nil {
		return nil, false
	}
	var e ModuleEntry
	if err := json.Unmarshal(raw, &e); err != nil {
		return nil, false
	}
	if e.FormatVersion != FormatVersion || e.CompilerFingerprint != s.Fingerprint || e.Path != filepath.ToSlash(modPath) {
		return nil, false
	}
	if e.ContentHash == "" || e.TransitiveKey == "" {
		return nil, false
	}
	return &e, true
}

// SaveModule atomically writes entry to `.nf-cache/modules/`.
func (s *Store) SaveModule(entry *ModuleEntry) error {
	if entry == nil {
		return nil
	}
	entry.FormatVersion = FormatVersion
	entry.CompilerFingerprint = s.Fingerprint
	entry.Path = filepath.ToSlash(entry.Path)
	raw, err := json.Marshal(entry)
	if err != nil {
		return err
	}
	return writeFileAtomic(s.moduleFile(entry.Path), raw)
}

// ProbeModules checks each module in contentHashes against the on-disk cache.
// A module hits iff its cached entry exists, is valid JSON, and matches both
// ContentHash and the computed TransitiveKey.
func (s *Store) ProbeModules(contentHashes map[string]string, deps map[string][]string) (ProbeResult, map[string]*ModuleEntry) {
	tkeys := ComputeTransitiveKeys(contentHashes, deps, s.Fingerprint)
	mods := make([]string, 0, len(contentHashes))
	for m := range contentHashes {
		mods = append(mods, m)
	}
	sort.Strings(mods)

	var res ProbeResult
	loaded := make(map[string]*ModuleEntry, len(mods))
	for _, m := range mods {
		ent, ok := s.LoadModule(m)
		if ok && ent.ContentHash == contentHashes[m] && ent.TransitiveKey == tkeys[m] {
			res.Hits = append(res.Hits, m)
			loaded[m] = ent
		} else {
			res.Misses = append(res.Misses, m)
		}
	}
	res.AllHit = len(res.Misses) == 0 && len(res.Hits) == len(mods)
	return res, loaded
}

// FastProbe traverses the cached module dependency graph starting from entryPath
// using readSource (which returns the raw file contents for a normalized path).
// If every reachable module exists on disk, has a valid cache entry, matches its
// ContentHash, and matches its recomputed TransitiveKey, FastProbe returns
// (entries, entryTransitiveKey, true) without invoking the lexer, parser, or checker.
// On any missing file, modified file, corrupted cache entry, or fingerprint mismatch,
// it safely returns (nil, "", false).
func (s *Store) FastProbe(entryPath string, readSource func(path string) (string, bool)) (map[string]*ModuleEntry, string, bool) {
	entry := filepath.ToSlash(entryPath)
	entries := map[string]*ModuleEntry{}
	contentHashes := map[string]string{}
	deps := map[string][]string{}
	queue := []string{entry}
	seen := map[string]bool{entry: true}

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		src, ok := readSource(cur)
		if !ok {
			return nil, "", false
		}
		ent, ok := s.LoadModule(cur)
		if !ok {
			return nil, "", false
		}
		ch := ContentHash(src)
		if ent.ContentHash != ch {
			return nil, "", false
		}
		entries[cur] = ent
		contentHashes[cur] = ch
		deps[cur] = ent.Deps
		for _, d := range ent.Deps {
			nd := filepath.ToSlash(d)
			if !seen[nd] {
				seen[nd] = true
				queue = append(queue, nd)
			}
		}
	}

	tkeys := ComputeTransitiveKeys(contentHashes, deps, s.Fingerprint)
	for m, ent := range entries {
		if ent.TransitiveKey != tkeys[m] {
			return nil, "", false
		}
	}
	return entries, tkeys[entry], true
}

// LoadBuild reads a cached build artifact and verifies its metadata and SHA-256 checksum.
// Returns (nil, false) on any missing, corrupted, or mismatched file.
func (s *Store) LoadBuild(entryKey, originalFilename string) ([]byte, bool) {
	rawMeta, err := os.ReadFile(s.buildMetaFile(entryKey, originalFilename))
	if err != nil {
		return nil, false
	}
	var meta BuildEntry
	if err := json.Unmarshal(rawMeta, &meta); err != nil {
		return nil, false
	}
	if meta.FormatVersion != FormatVersion ||
		meta.CompilerFingerprint != s.Fingerprint ||
		meta.EntryKey != entryKey ||
		meta.OriginalFilename != originalFilename ||
		meta.BinarySHA256 == "" {
		return nil, false
	}
	bin, err := os.ReadFile(s.buildBinFile(entryKey, originalFilename))
	if err != nil {
		return nil, false
	}
	sum := sha256.Sum256(bin)
	if hex.EncodeToString(sum[:]) != meta.BinarySHA256 {
		return nil, false
	}
	return bin, true
}

// SaveBuild atomically writes a build artifact and its verified metadata to `.nf-cache/builds/`.
func (s *Store) SaveBuild(entryKey, originalFilename string, bin []byte) error {
	sum := sha256.Sum256(bin)
	meta := BuildEntry{
		FormatVersion:       FormatVersion,
		CompilerFingerprint: s.Fingerprint,
		EntryKey:            entryKey,
		OriginalFilename:    originalFilename,
		BinarySHA256:        hex.EncodeToString(sum[:]),
	}
	rawMeta, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if err := writeFileAtomic(s.buildBinFile(entryKey, originalFilename), bin); err != nil {
		return err
	}
	return writeFileAtomic(s.buildMetaFile(entryKey, originalFilename), rawMeta)
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmpName)
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(path)
		if err2 := os.Rename(tmpName, path); err2 != nil {
			os.Remove(tmpName)
			return err2
		}
	}
	return nil
}
