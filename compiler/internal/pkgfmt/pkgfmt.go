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

// Package pkgfmt implements the .nfpack package archive format.
//
// An .nfpack archive is an uncompressed (store-only) ZIP file containing an
// nf.json manifest—recording package name, version, dependencies, and per-file
// byte counts and SHA-256 checksums—followed by the package's source files
// stored under slash-separated package-relative paths. The package entry file
// is `<name>.nf` by convention.
package pkgfmt

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"strings"
)

// Manifest is the manifest filename used both at project roots (for deps) and inside package archives.
const Manifest = "nf.json"

// Suffix is the file extension of a packed Nef package archive.
const Suffix = ".nfpack"

// Meta represents a parsed nf.json manifest. Project-root manifests populate Deps,
// whereas manifests inside .nfpack archives also carry Name, Version, and Files checksums.
type Meta struct {
	Name    string            `json:"name"`
	Version string            `json:"version"`
	Deps    map[string]string `json:"deps"` // exact package name -> version mapping
	// Files lists byte counts and SHA-256 checksums for every source file in an archive.
	// Written by `nf pack` and verified on load; omitted in project-root manifests.
	Files []Entry `json:"files,omitempty"`
}

// Entry records integrity metadata for a single archived source file.
type Entry struct {
	Name   string `json:"name"`
	Bytes  int    `json:"bytes"`
	SHA256 string `json:"sha256"`
}

// File represents a source file stored in an archive, keyed by its forward-slash relative path.
type File struct {
	Rel  string
	Text string
}

// DepDir is the archive subdirectory under which bundled transitive dependencies are stored.
const DepDir = "pkg"

// DepPrefix returns the trailing-slash archive path prefix for a bundled dependency version.
func DepPrefix(name, version string) string {
	return DepDir + "/" + name + "/" + version + "/"
}

// ReadMeta reads and parses an nf.json manifest from disk. Required package fields
// are validated separately via CheckPackage because project-root manifests omit Name and Version.
func ReadMeta(file string) (Meta, error) {
	src, err := os.ReadFile(file)
	if err != nil {
		return Meta{}, fmt.Errorf("%s: cannot read manifest", file)
	}
	var m Meta
	if err := json.Unmarshal(src, &m); err != nil {
		return Meta{}, fmt.Errorf("%s: invalid JSON in manifest: %s", file, strings.TrimPrefix(err.Error(), "json: "))
	}
	return m, nil
}

// CheckPackage validates that m contains the required 'name' and 'version' fields for a package manifest.
func (m Meta) CheckPackage() error {
	if m.Name == "" {
		return errors.New("manifest missing required field 'name'")
	}
	if m.Version == "" {
		return errors.New("manifest missing required field 'version'")
	}
	return nil
}

// Pack writes m and files into a store-only .nfpack archive at out, computing
// and recording per-file byte counts and SHA-256 checksums in the manifest.
func Pack(out string, m Meta, files []File) error {
	if err := os.MkdirAll(dirOf(out), 0o755); err != nil {
		return err
	}
	f, err := os.Create(out)
	if err != nil {
		return err
	}
	defer f.Close()
	zw := zip.NewWriter(f)
	seen := map[string]bool{}

	entries := make([]Entry, 0, len(files))
	for _, src := range files {
		entries = append(entries, noteOf(src.Rel, src.Text))
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name < entries[j].Name })
	m.Files = entries

	head, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := put(zw, Manifest, string(head)+"\n", seen); err != nil {
		return err
	}
	for _, src := range files {
		if err := put(zw, src.Rel, src.Text, seen); err != nil {
			return err
		}
	}
	if err := zw.Close(); err != nil {
		return err
	}
	return f.Close()
}

// noteOf computes the manifest checksum entry for a single source file.
func noteOf(rel, text string) Entry {
	sum := sha256.Sum256([]byte(text))
	return Entry{Name: entryName(rel), Bytes: len(text), SHA256: hex.EncodeToString(sum[:])}
}

// entryName normalizes a relative path into its canonical archive entry name.
func entryName(rel string) string {
	return path.Clean(strings.TrimPrefix(rel, "/"))
}

// put writes an uncompressed archive entry and rejects duplicate entry names.
func put(zw *zip.Writer, name, text string, seen map[string]bool) error {
	name = path.Clean(strings.TrimPrefix(name, "/"))
	if seen[name] {
		return fmt.Errorf("duplicate archive entry %s", name)
	}
	seen[name] = true
	w, err := zw.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
	if err != nil {
		return err
	}
	_, err = io.WriteString(w, text)
	return err
}

// Open reads and verifies an .nfpack archive, returning its parsed manifest and source files.
func Open(container string) (Meta, []File, error) {
	zr, err := zip.OpenReader(container)
	if err != nil {
		return Meta{}, nil, fmt.Errorf("%s: cannot open package archive", container)
	}
	defer zr.Close()
	var m Meta
	var out []File
	for _, zf := range zr.File {
		rc, err := zf.Open()
		if err != nil {
			return Meta{}, nil, fmt.Errorf("%s: cannot open archive entry %s: %v", container, path.Clean(zf.Name), err)
		}
		data, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			// ZIP CRC verification fails before manifest SHA-256 checks; include the entry name in the diagnostic.
			return Meta{}, nil, fmt.Errorf("%s: corrupted archive entry %s: %v", container, path.Clean(zf.Name), err)
		}
		name := path.Clean(zf.Name)
		if name == Manifest {
			if err := json.Unmarshal(data, &m); err != nil {
				return Meta{}, nil, fmt.Errorf("%s: invalid JSON in %s", container, Manifest)
			}
			continue
		}
		out = append(out, File{Rel: name, Text: string(data)})
	}
	if m.Name == "" {
		return Meta{}, nil, fmt.Errorf("%s: missing %s in archive", container, Manifest)
	}
	if err := verify(container, m, out); err != nil {
		return Meta{}, nil, err
	}
	return m, out, nil
}

// verify cross-checks archived source files against the manifest's Files list,
// reporting unlisted entries, missing entries, size mismatches, and SHA-256 mismatches.
func verify(container string, m Meta, files []File) error {
	if len(m.Files) == 0 {
		return fmt.Errorf("%s: manifest %s is missing 'files' checksums (repack with 'nf pack')", container, Manifest)
	}
	want := make(map[string]Entry, len(m.Files))
	for _, e := range m.Files {
		want[e.Name] = e
	}
	seen := make(map[string]bool, len(files))
	for _, f := range files {
		seen[f.Rel] = true
		e, ok := want[f.Rel]
		if !ok {
			return fmt.Errorf("%s: entry %s is missing from manifest 'files'", container, f.Rel)
		}
		if e.Bytes != len(f.Text) {
			return fmt.Errorf("%s: size mismatch for %s: expected %d bytes, got %d", container, f.Rel, e.Bytes, len(f.Text))
		}
		if got := noteOf(f.Rel, f.Text).SHA256; got != e.SHA256 {
			return fmt.Errorf("%s: checksum mismatch for %s: expected %s, got %s", container, f.Rel, e.SHA256, got)
		}
	}
	for _, e := range m.Files {
		if !seen[e.Name] {
			return fmt.Errorf("%s: manifest entry %s not found in archive", container, e.Name)
		}
	}
	return nil
}

// Facade returns the conventional package entry filename `<name>.nf`.
func (m Meta) Facade() string {
	return m.Name + ".nf"
}

// Find looks up a source file in files by its normalized package-relative path.
func Find(files []File, rel string) (string, bool) {
	want := path.Clean(strings.TrimPrefix(strings.ReplaceAll(rel, `\`, "/"), "/"))
	for _, f := range files {
		if f.Rel == want {
			return f.Text, true
		}
	}
	return "", false
}

func dirOf(p string) string {
	p = strings.ReplaceAll(p, `\`, "/")
	i := strings.LastIndex(p, "/")
	if i <= 0 {
		return "."
	}
	return p[:i]
}
