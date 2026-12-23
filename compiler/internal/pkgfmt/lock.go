// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package pkgfmt

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// LockManifest is the filename of the lightweight dependency lockfile alongside nf.json.
const LockManifest = "nf.lock.json"

// Lockfile records exact versions and content SHA-256 checksums for resolved project dependencies.
type Lockfile struct {
	Version  string                   `json:"version"`
	Packages map[string]LockedPackage `json:"packages"`
}

// LockedPackage records the locked version, storage kind ("nfpack" or "dir"), aggregate SHA-256,
// and per-file checksums for a single dependency.
type LockedPackage struct {
	Version string  `json:"version"`
	Kind    string  `json:"kind"` // "nfpack" or "dir"
	SHA256  string  `json:"sha256"`
	Files   []Entry `json:"files,omitempty"`
}

// ReadLock reads and parses an nf.lock.json lockfile from disk.
func ReadLock(file string) (Lockfile, error) {
	src, err := os.ReadFile(filepath.FromSlash(file))
	if err != nil {
		return Lockfile{}, fmt.Errorf("%s: cannot read lockfile", file)
	}
	src = []byte(strings.TrimPrefix(string(src), "\xEF\xBB\xBF"))
	var lf Lockfile
	if err := json.Unmarshal(src, &lf); err != nil {
		return Lockfile{}, fmt.Errorf("%s: invalid JSON in lockfile: %s", file, strings.TrimPrefix(err.Error(), "json: "))
	}
	if lf.Packages == nil {
		lf.Packages = map[string]LockedPackage{}
	}
	return lf, nil
}

// WriteLock writes lf formatted deterministically to disk.
func WriteLock(file string, lf Lockfile) error {
	if lf.Version == "" {
		lf.Version = "1"
	}
	if lf.Packages == nil {
		lf.Packages = map[string]LockedPackage{}
	}
	data, err := json.MarshalIndent(lf, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.FromSlash(file), append(data, '\n'), 0o644)
}

// HashArchive computes a LockedPackage record for a packed .nfpack archive.
func HashArchive(archivePath string) (LockedPackage, error) {
	raw, err := os.ReadFile(filepath.FromSlash(archivePath))
	if err != nil {
		return LockedPackage{}, fmt.Errorf("%s: cannot read archive", archivePath)
	}
	meta, files, err := Open(archivePath)
	if err != nil {
		return LockedPackage{}, err
	}
	sum := sha256.Sum256(raw)
	entries := make([]Entry, 0, len(files))
	for _, f := range files {
		entries = append(entries, noteOf(f.Rel, f.Text))
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	return LockedPackage{
		Version: meta.Version,
		Kind:    "nfpack",
		SHA256:  hex.EncodeToString(sum[:]),
		Files:   entries,
	}, nil
}

// HashDir computes a deterministic LockedPackage record over all .nf and nf.json files in a package directory.
func HashDir(pkgDir string) (LockedPackage, error) {
	meta, err := ReadMeta(filepath.ToSlash(filepath.Join(filepath.FromSlash(pkgDir), Manifest)))
	if err != nil {
		return LockedPackage{}, err
	}
	var entries []Entry
	base := filepath.FromSlash(pkgDir)
	err = filepath.WalkDir(base, func(p string, d os.DirEntry, werr error) error {
		if werr != nil {
			return werr
		}
		if d.IsDir() {
			if d.Name() == "libs" || d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		name := d.Name()
		if !strings.HasSuffix(name, ".nf") && name != Manifest {
			return nil
		}
		rel, rerr := filepath.Rel(base, p)
		if rerr != nil {
			return rerr
		}
		raw, rerr := os.ReadFile(p)
		if rerr != nil {
			return rerr
		}
		sum := sha256.Sum256(raw)
		entries = append(entries, Entry{
			Name:   filepath.ToSlash(rel),
			Bytes:  len(raw),
			SHA256: hex.EncodeToString(sum[:]),
		})
		return nil
	})
	if err != nil {
		return LockedPackage{}, err
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	h := sha256.New()
	for _, e := range entries {
		fmt.Fprintf(h, "%s:%d:%s\n", e.Name, e.Bytes, e.SHA256)
	}
	return LockedPackage{
		Version: meta.Version,
		Kind:    "dir",
		SHA256:  hex.EncodeToString(h.Sum(nil)),
		Files:   entries,
	}, nil
}
