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

// Package pkgload resolves package imports (`import a from "libs/a"`) to
// readable source files.
//
// It supports both packed `.nfpack` archives (`libs/a.nfpack`) and unpacked
// source directories (`libs/a/`). Transitive dependencies bundled inside an
// archive live under `pkg/<name>/<version>/`, with exact versions selected by
// the importing package's nf.json manifest. All filesystem and archive I/O is
// isolated here so `internal/check` operates purely on canonical paths and symbol tables.
package pkgload

import (
	"encoding/json"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/pkgfmt"
)

// container caches the opened manifest, entries, and any load error for a single
// .nfpack archive so repeated imports never reopen or re-verify the same file.
type container struct {
	meta  pkgfmt.Meta
	files []pkgfmt.File
	err   error
}

type cachedLock struct {
	lock  pkgfmt.Lockfile
	found bool
	err   error
}

// Loader caches opened package archives and parsed directory manifests for a
// single compilation or language-server analysis pass.
type Loader struct {
	containers map[string]*container
	dirMetas   map[string]cachedMeta
	dirLocks   map[string]cachedLock
	verified   map[string]error
}

func New() *Loader {
	return &Loader{
		containers: map[string]*container{},
		dirMetas:   map[string]cachedMeta{},
		dirLocks:   map[string]cachedLock{},
		verified:   map[string]error{},
	}
}

func (l *Loader) open(containerPath string) *container {
	// Canonicalize on-disk casing before indexing so case-variant imports
	// ("greeting" vs. "Greeting") share one package identity and top-level init pass.
	containerPath = RealCase(containerPath)
	if c, ok := l.containers[containerPath]; ok {
		return c
	}
	meta, files, err := pkgfmt.Open(filepath.FromSlash(containerPath))
	c := &container{meta: meta, files: files, err: err}
	l.containers[containerPath] = c
	return c
}

// rootMeta reads the nf.json manifest for a package or project root (an .nfpack
// archive, a source directory, or a bundled dependency layer inside an archive).
// A false return indicates that no readable manifest exists at root.
func (l *Loader) rootMeta(root string) (pkgfmt.Meta, bool) {
	// Normalize on-disk casing so directory manifest lookups match archive caching.
	root = RealCase(root)
	if strings.HasSuffix(root, pkgfmt.Suffix) {
		c := l.open(root)
		return c.meta, c.err == nil && c.meta.Name != ""
	}
	if got, ok := l.dirMetas[root]; ok {
		return got.meta, got.found
	}
	text, ok := l.ReadSource(root + "/" + pkgfmt.Manifest)
	var m pkgfmt.Meta
	if ok {
		// Notepad and several editors put a UTF-8 BOM in front of a freshly saved nf.json;
		// the encoding marker is not part of the JSON text.
		text = strings.TrimPrefix(text, "\uFEFF")
		if json.Unmarshal([]byte(text), &m) != nil {
			ok = false
		}
	} else {
		m = pkgfmt.Meta{}
	}
	l.dirMetas[root] = cachedMeta{meta: m, found: ok}
	return m, ok
}

// RootMeta reads the nf.json manifest for a package or project root.
func (l *Loader) RootMeta(root string) (pkgfmt.Meta, bool) {
	return l.rootMeta(root)
}

func (l *Loader) readLock(dir string) (pkgfmt.Lockfile, bool, error) {
	dir = RealCase(dir)
	if got, ok := l.dirLocks[dir]; ok {
		return got.lock, got.found, got.err
	}
	lockPath := path.Join(dir, pkgfmt.LockManifest)
	if !l.exists(lockPath) {
		l.dirLocks[dir] = cachedLock{found: false}
		return pkgfmt.Lockfile{}, false, nil
	}
	lf, err := pkgfmt.ReadLock(lockPath)
	l.dirLocks[dir] = cachedLock{lock: lf, found: true, err: err}
	return lf, true, err
}

func (l *Loader) verifyLocked(ownerDir, name, kind, pkgPath string) error {
	cacheKey := ownerDir + "\x00" + name + "\x00" + pkgPath
	if err, done := l.verified[cacheKey]; done {
		return err
	}
	lf, hasLock, err := l.readLock(ownerDir)
	if err != nil {
		l.verified[cacheKey] = err
		return err
	}
	if !hasLock {
		l.verified[cacheKey] = nil
		return nil
	}
	locked, ok := lf.Packages[name]
	if !ok {
		err := fmt.Errorf("lockfile verification failed: package %s is missing from %s", name, path.Join(ownerDir, pkgfmt.LockManifest))
		l.verified[cacheKey] = err
		return err
	}
	if locked.Kind != "" && locked.Kind != kind {
		err := fmt.Errorf("lockfile verification failed for package %s: expected %s, found %s", name, locked.Kind, kind)
		l.verified[cacheKey] = err
		return err
	}
	var actual pkgfmt.LockedPackage
	if kind == "nfpack" {
		actual, err = pkgfmt.HashArchive(pkgPath)
	} else {
		actual, err = pkgfmt.HashDir(pkgPath)
	}
	if err != nil {
		l.verified[cacheKey] = err
		return err
	}
	if locked.Version != "" && actual.Version != locked.Version {
		err = fmt.Errorf("lockfile verification failed for package %s: version mismatch (locked %s, found %s)", name, locked.Version, actual.Version)
		l.verified[cacheKey] = err
		return err
	}
	if actual.SHA256 != locked.SHA256 {
		err = fmt.Errorf("lockfile verification failed for package %s: content hash mismatch (expected %s, got %s)", name, locked.SHA256, actual.SHA256)
		l.verified[cacheKey] = err
		return err
	}
	l.verified[cacheKey] = nil
	return nil
}

// GenerateLock computes a Lockfile for all dependencies declared in projectDir/nf.json
// (or all packages present under projectDir/libs/ when deps is empty).
func (l *Loader) GenerateLock(projectDir string) (pkgfmt.Lockfile, error) {
	dir := filepath.ToSlash(projectDir)
	meta, hasMeta := l.rootMeta(dir)
	lf := pkgfmt.Lockfile{Version: "1", Packages: map[string]pkgfmt.LockedPackage{}}
	names := make([]string, 0, len(meta.Deps))
	if hasMeta && len(meta.Deps) > 0 {
		for n := range meta.Deps {
			names = append(names, n)
		}
	} else {
		entries, err := os.ReadDir(filepath.Join(filepath.FromSlash(dir), "libs"))
		if err == nil {
			for _, e := range entries {
				nm := e.Name()
				if !e.IsDir() && strings.HasSuffix(nm, pkgfmt.Suffix) {
					names = append(names, strings.TrimSuffix(nm, pkgfmt.Suffix))
				} else if e.IsDir() && l.exists(path.Join(dir, "libs", nm, nm+".nf")) {
					names = append(names, nm)
				}
			}
		}
	}
	for _, name := range names {
		want := ""
		if hasMeta {
			want = meta.Deps[name]
		}
		if cp := RealCase(path.Join(dir, "libs", name+pkgfmt.Suffix)); l.exists(cp) {
			lp, err := pkgfmt.HashArchive(cp)
			if err != nil {
				return pkgfmt.Lockfile{}, err
			}
			if want != "" && lp.Version != want {
				return pkgfmt.Lockfile{}, fmt.Errorf("version mismatch for package %s: required %s, found %s in %s", name, want, lp.Version, cp)
			}
			lf.Packages[name] = lp
			continue
		}
		if dp := RealCase(path.Join(dir, "libs", name)); l.exists(path.Join(dp, name+".nf")) {
			lp, err := pkgfmt.HashDir(dp)
			if err != nil {
				return pkgfmt.Lockfile{}, err
			}
			if want != "" && lp.Version != want {
				return pkgfmt.Lockfile{}, fmt.Errorf("version mismatch for package %s: required %s, found %s in %s", name, want, lp.Version, dp)
			}
			lf.Packages[name] = lp
			continue
		}
		return pkgfmt.Lockfile{}, fmt.Errorf("%s: cannot resolve package %q (looked for libs/%s%s and libs/%s)", dir, name, name, pkgfmt.Suffix, name)
	}
	return lf, nil
}

// VerifyProjectLock verifies projectDir/nf.lock.json (when present) against libs/ and nf.json.
func (l *Loader) VerifyProjectLock(projectDir string) error {
	dir := filepath.ToSlash(projectDir)
	lf, hasLock, err := l.readLock(dir)
	if err != nil {
		return err
	}
	if !hasLock {
		return nil
	}
	if meta, hasMeta := l.rootMeta(dir); hasMeta {
		for name, want := range meta.Deps {
			lp, ok := lf.Packages[name]
			if !ok {
				return fmt.Errorf("lockfile verification failed: package %s is missing from %s", name, path.Join(dir, pkgfmt.LockManifest))
			}
			if want != "" && lp.Version != want {
				return fmt.Errorf("lockfile verification failed for package %s: manifest requires %s, lockfile has %s", name, want, lp.Version)
			}
		}
	}
	for name, lp := range lf.Packages {
		kind := lp.Kind
		var pkgPath string
		if kind == "nfpack" || (kind == "" && l.exists(RealCase(path.Join(dir, "libs", name+pkgfmt.Suffix)))) {
			kind = "nfpack"
			pkgPath = RealCase(path.Join(dir, "libs", name+pkgfmt.Suffix))
			if !l.exists(pkgPath) {
				return fmt.Errorf("lockfile verification failed: missing archive %s", pkgPath)
			}
		} else {
			kind = "dir"
			pkgPath = RealCase(path.Join(dir, "libs", name))
			if !l.exists(path.Join(pkgPath, name+".nf")) {
				return fmt.Errorf("lockfile verification failed: missing package directory %s", pkgPath)
			}
		}
		if err := l.verifyLocked(dir, name, kind, pkgPath); err != nil {
			return err
		}
	}
	return nil
}

// inContainer reports whether root refers to an .nfpack archive or a bundled
// dependency layer inside one (`libs/a.nfpack/pkg/b/1.0`). Imports originating
// inside an archive must resolve strictly within that archive rather than
// falling back to the outer project's `libs/` directory.
func inContainer(root string) bool {
	return strings.HasSuffix(root, pkgfmt.Suffix) || strings.Contains(root, pkgfmt.Suffix+"/")
}

type cachedMeta struct {
	meta  pkgfmt.Meta
	found bool
}

// ReadSource reads a source file either from an .nfpack archive or directly from disk.
func (l *Loader) ReadSource(path string) (string, bool) {
	if i := strings.Index(path, pkgfmt.Suffix+"/"); i >= 0 {
		c := l.open(path[:i+len(pkgfmt.Suffix)])
		if c.err != nil {
			return "", false
		}
		return pkgfmt.Find(c.files, path[i+len(pkgfmt.Suffix)+1:])
	}
	src, err := os.ReadFile(filepath.FromSlash(path))
	if err != nil {
		return "", false
	}
	return string(src), true
}

func (l *Loader) exists(path string) bool {
	_, err := os.Stat(filepath.FromSlash(path))
	return err == nil
}

// probeCaseInsensitiveFS detects case-insensitive filesystems on first use by
// writing two files differing only in ASCII case inside a temporary directory.
// Any I/O failure falls back to an OS default without aborting compilation.
// Read-only commands such as `nf inspect` never call RealCase, so this probe
// does not write to disk for them.
func probeCaseInsensitiveFS() bool {
	fallback := runtime.GOOS == "windows"
	dir, err := os.MkdirTemp("", "nf-case-")
	if err != nil {
		return fallback
	}
	defer os.RemoveAll(dir)
	if os.WriteFile(filepath.Join(dir, "nFProbe"), []byte("a"), 0o600) != nil {
		return fallback
	}
	if os.WriteFile(filepath.Join(dir, "nFPROBE"), []byte("b"), 0o600) != nil {
		return false // distinct files were created; filesystem is case-sensitive
	}
	data, err := os.ReadFile(filepath.Join(dir, "nFProbe"))
	if err != nil {
		return fallback
	}
	return string(data) == "b"
}

// caseInsensitiveFS caches whether the host filesystem is case-insensitive.
// The probe is lazy so importing this package has no filesystem side effect.
var (
	caseOnce          sync.Once
	caseInsensitiveFS bool
)

// isCaseInsensitiveFS runs the probe once, on the first path normalization that
// actually needs it. Package initialization stays read-only.
func isCaseInsensitiveFS() bool {
	caseOnce.Do(func() { caseInsensitiveFS = probeCaseInsensitiveFS() })
	return caseInsensitiveFS
}

// RealCase normalizes each path segment to its actual on-disk casing on
// case-insensitive filesystems.
//
// Package and file identities are keyed by path strings; without canonicalizing
// segment casing, `import greet from "libs/greet"` and `import Greet from "libs/Greet"`
// on a case-insensitive filesystem would load the same package twice with duplicate
// type identities and duplicate top-level initialization. Relative/absolute path
// structure and drive prefixes are preserved, and missing segments remain unchanged.
func RealCase(p string) string {
	if !isCaseInsensitiveFS() {
		return p
	}
	given := filepath.ToSlash(p)
	if !strings.Contains(given, "/") {
		return given
	}
	var out []string
	for i, seg := range strings.Split(given, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.HasSuffix(seg, ":") {
			out = append(out, seg)
			continue
		}
		parent := strings.Join(out, "/")
		if parent == "" && i > 0 {
			parent = "/" // leading slash: resolve first segment against root directory
		}
		if strings.HasSuffix(parent, ":") {
			parent += "/" // resolve against the Windows drive root rather than drive-relative cwd
		}
		out = append(out, matchFold(parent, seg))
	}
	return strings.Join(out, "/")
}

// matchFold resolves seg within parent: an exact match wins immediately; otherwise,
// if a single directory entry matches case-insensitively, its on-disk name is returned.
func matchFold(parent, seg string) string {
	dir := parent
	if dir == "" {
		dir = "."
	}
	entries, err := os.ReadDir(filepath.FromSlash(dir))
	if err != nil {
		return seg
	}
	var one string
	n := 0
	for _, e := range entries {
		if e.Name() == seg {
			return seg
		}
		if strings.EqualFold(e.Name(), seg) {
			one, n = e.Name(), n+1
		}
	}
	if n == 1 {
		return one
	}
	return seg
}

// OwnerDir walks upward from fromFile to the nearest ancestor directory containing
// an nf.json manifest, falling back to fromFile's immediate directory.
func (l *Loader) OwnerDir(fromFile string) string {
	dir := filepath.ToSlash(filepath.Dir(fromFile))
	for d := dir; ; {
		if l.exists(d + "/" + pkgfmt.Manifest) {
			return d
		}
		if !strings.Contains(d, "/") || d == "" || d == "." {
			break
		}
		d = d[:strings.LastIndex(d, "/")]
	}
	return dir
}

// Resolve maps a package import path ref from fromFile into (packageRoot, entryFile)
// and records the resolution in prog.PkgRefs. root is the enclosing package root
// when fromFile belongs to an imported package, or empty for project files.
func (l *Loader) Resolve(prog *check.Program, fromFile, ref, root string) (string, string, error) {
	name := ref
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	// Bare `import name from "..."` is reserved for packages under `libs/`; local relative paths must use `{ ... }`.
	if strings.HasPrefix(ref, "./") || strings.HasPrefix(ref, "../") {
		return "", "", fmt.Errorf("%s: relative import %q requires braces (use 'import { name } from ...')", fromFile, ref)
	}
	if name == "" || name == "." {
		return "", "", fmt.Errorf("%s: invalid package import path (expected 'libs/<pkg>' or '<pkg>')", ref)
	}
	who := root
	if who == "" {
		who = l.OwnerDir(fromFile)
	}
	meta, hasMeta := l.rootMeta(who)
	want, hasWant := "", false
	if hasMeta {
		want, hasWant = meta.Deps[name]
	}

	// Inside an .nfpack archive (including nested bundled layers under pkg/<name>/<ver>/),
	// dependencies must be declared in deps and resolved from the enclosing layer's pkg/ subtree.
	if inContainer(root) {
		if !hasWant {
			return "", "", fmt.Errorf("%s: missing dependency %q in 'deps'", root+"/"+pkgfmt.Manifest, name)
		}
		layer := path.Clean(root + "/" + pkgfmt.DepPrefix(name, want))
		facade := layer + "/" + name + ".nf"
		if _, ok := l.ReadSource(facade); !ok {
			return "", "", fmt.Errorf("%s: dependency %s %s not found in archive at %s", root, name, want, layer)
		}
		prog.SetPkgRef(fromFile, ref, layer, facade)
		return layer, facade, nil
	}

	for dir := l.OwnerDir(fromFile); ; {
		// Use path.Join so a "." owner directory produces "libs/..." rather than "./libs/...",
		// matching check.ResolveImportPath and avoiding duplicate file identities.
		if cp := RealCase(path.Join(dir, "libs", name+pkgfmt.Suffix)); l.exists(cp) {
			c := l.open(cp)
			if c.err != nil {
				return "", "", fmt.Errorf("%s: %v", cp, c.err)
			}
			if hasWant && c.meta.Version != want {
				return "", "", fmt.Errorf("version mismatch for package %s: required %s, found %s in %s", name, want, c.meta.Version, cp)
			}
			if root == "" {
				if err := l.verifyLocked(dir, name, "nfpack", cp); err != nil {
					return "", "", err
				}
			}
			facade := RealCase(path.Join(cp, name+".nf"))
			if _, ok := l.ReadSource(facade); !ok {
				return "", "", fmt.Errorf("%s: package entry file %s not found in archive", cp, name+".nf")
			}
			prog.SetPkgRef(fromFile, ref, cp, facade)
			return cp, facade, nil
		}
		if dirPkg := RealCase(path.Join(dir, "libs", name)); l.exists(dirPkg + "/" + name + ".nf") {
			pmeta, _ := l.rootMeta(dirPkg)
			if hasWant && pmeta.Version != "" && pmeta.Version != want {
				return "", "", fmt.Errorf("version mismatch for package %s: required %s, found %s in %s", name, want, pmeta.Version, dirPkg)
			}
			if root == "" {
				if err := l.verifyLocked(dir, name, "dir", dirPkg); err != nil {
					return "", "", err
				}
			}
			facade := RealCase(path.Join(dirPkg, name+".nf"))
			prog.SetPkgRef(fromFile, ref, dirPkg, facade)
			return dirPkg, facade, nil
		}
		up, more := parentDir(dir)
		if !more {
			break
		}
		dir = up
	}
	return "", "", fmt.Errorf("%s: cannot resolve package %q (looked for %s and %s)", fromFile, ref, "libs/"+name+pkgfmt.Suffix, "libs/"+name)
}

// parentDir steps one directory level up while searching for `libs/`, stopping
// at filesystem roots (`/` or Windows drive roots) and allowing relative paths
// to check the working directory's `libs/` folder before terminating.
func parentDir(d string) (string, bool) {
	if d == "" || d == "." {
		return "", false
	}
	i := strings.LastIndex(d, "/")
	switch {
	case i < 0:
		if strings.HasSuffix(d, ":") { // bare Windows drive designator ("C:") has no parent directory
			return "", false
		}
		return "", true
	case i == 0:
		if d == "/" {
			return "", false
		}
		return "/", true
	}
	return d[:i], true
}
