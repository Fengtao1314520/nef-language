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

package pkgfmt

import (
	"archive/zip"
	"encoding/json"
	"fmt"
	"io"
	"path"
	"sort"
	"strings"
)

// CheckStatus is the audit result of one archived entry.
type CheckStatus string

const (
	// CheckOK means the archived entry matches its manifest record.
	CheckOK CheckStatus = "OK"
	// CheckMismatch means the entry is present but its size or SHA-256 differs from the manifest.
	CheckMismatch CheckStatus = "MISMATCH"
	// CheckMissing means the manifest records an entry that is absent from the archive.
	CheckMissing CheckStatus = "MISSING"
	// CheckUnlisted means the archive holds an entry that the manifest does not record.
	CheckUnlisted CheckStatus = "UNLISTED"
	// CheckCorrupt means the entry could not be read, for example because its ZIP CRC is wrong.
	CheckCorrupt CheckStatus = "CORRUPT"
	// CheckDuplicate means the same entry name occurs more than once in the archive.
	CheckDuplicate CheckStatus = "DUPLICATE"
)

// EntryCheck records one entry's integrity status together with the expected and actual values.
type EntryCheck struct {
	Name           string
	Status         CheckStatus
	Count          int
	ExpectedBytes  int
	ActualBytes    int
	ExpectedSHA256 string
	ActualSHA256   string
	Problems       []string
}

// DepNode is one node of the bundled dependency version tree. Path is the
// archive-relative directory that holds this layer, including every enclosing
// pkg/<name>/<version> prefix.
type DepNode struct {
	Name     string
	Version  string
	Path     string
	Children []DepNode
	Notes    []string
}

// Report is the complete, read-only audit result of one .nfpack archive.
type Report struct {
	Archive       string
	Meta          Meta
	ManifestFound bool
	Entries       []EntryCheck
	Dependencies  []DepNode
	Issues        []string
	Failures      int
}

// archiveEntry is one named entry after the whole ZIP has been read. count
// catches duplicate names, and err preserves a read failure so an audit can
// continue with the remaining entries.
type archiveEntry struct {
	rel   string
	text  string
	err   error
	count int
}

// archiveData is the parsed archive before integrity and dependency checks.
type archiveData struct {
	container  string
	entries    map[string]*archiveEntry
	order      []string
	meta       Meta
	manifestOK bool
}

// Inspect audits container without extracting or modifying it. Unlike Open it
// reads every entry first, then reports every integrity problem it finds; a
// checksum failure no longer hides later problems. The returned error is nil
// only when no problem was found.
func Inspect(container string) (Report, error) {
	r := Report{Archive: container}
	data, issues := readArchive(container)
	r.Issues = append(r.Issues, issues...)
	r.Failures = len(r.Issues)
	if data == nil {
		return r, fmt.Errorf("inspect found %d issue(s)", r.Failures)
	}
	r.Meta = data.meta
	r.ManifestFound = data.manifestOK

	checks, more := verifyEntries(data)
	r.Entries = checks
	r.Issues = append(r.Issues, more...)
	r.Failures += len(more)

	if r.ManifestFound {
		if err := r.Meta.CheckPackage(); err != nil {
			r.Issues = append(r.Issues, fmt.Sprintf("%s: %v", container, err))
			r.Failures++
		}
		deps, more := dependencyTree(data, r.Meta, "", map[string]bool{})
		r.Dependencies = deps
		r.Issues = append(r.Issues, more...)
		r.Failures += len(more)
	}
	if r.Failures == 0 {
		return r, nil
	}
	return r, fmt.Errorf("inspect found %d issue(s)", r.Failures)
}

// readArchive opens a ZIP and reads every entry, collecting read errors instead
// of returning at the first one. A nil archiveData means the archive itself
// could not be opened.
func readArchive(container string) (*archiveData, []string) {
	var issues []string
	add := func(format string, args ...any) {
		issues = append(issues, fmt.Sprintf(format, args...))
	}
	zr, err := zip.OpenReader(container)
	if err != nil {
		add("%s: cannot open package archive", container)
		return nil, issues
	}
	defer zr.Close()

	data := &archiveData{container: container, entries: map[string]*archiveEntry{}}
	for _, zf := range zr.File {
		name := path.Clean(zf.Name)
		if previous, ok := data.entries[name]; ok {
			previous.count++
			add("%s: duplicate archive entry %s", container, name)
			continue
		}
		e := &archiveEntry{rel: name}
		data.entries[name] = e
		data.order = append(data.order, name)

		rc, err := zf.Open()
		if err != nil {
			e.err = err
			add("%s: cannot open archive entry %s: %v", container, name, err)
			continue
		}
		body, readErr := io.ReadAll(rc)
		closeErr := rc.Close()
		if readErr == nil {
			readErr = closeErr
		}
		if readErr != nil {
			e.err = readErr
			add("%s: corrupted archive entry %s: %v", container, name, readErr)
			continue
		}
		e.text = string(body)
	}

	if mf, ok := data.entries[Manifest]; ok {
		if mf.err != nil {
			add("%s: cannot read %s", container, Manifest)
			return data, issues
		}
		if err := json.Unmarshal([]byte(mf.text), &data.meta); err != nil {
			add("%s: invalid JSON in %s: %s", container, Manifest, strings.TrimPrefix(err.Error(), "json: "))
			return data, issues
		}
		data.manifestOK = true
	} else {
		add("%s: missing %s in archive", container, Manifest)
	}
	return data, issues
}

// verifyEntries cross-checks archived entries against the manifest's Files
// list. It returns one status per archive entry plus one status per missing
// manifest entry, and every mismatch becomes a separate issue.
func verifyEntries(data *archiveData) ([]EntryCheck, []string) {
	var issues []string
	add := func(format string, args ...any) {
		issues = append(issues, fmt.Sprintf(format, args...))
	}
	var checks []EntryCheck
	if !data.manifestOK {
		// Without a readable manifest there is no trusted checksum list; keep
		// the entries visible but do not pretend they were verified.
		for _, name := range data.order {
			if name == Manifest {
				continue
			}
			e := data.entries[name]
			c := EntryCheck{Name: name, Status: CheckUnlisted, Count: e.count, ActualBytes: len(e.text)}
			if e.err != nil {
				c.Status, c.ActualBytes = CheckCorrupt, -1
			}
			if e.count > 1 {
				c.Status = CheckDuplicate
			}
			checks = append(checks, c)
		}
		return checks, issues
	}

	want := map[string]Entry{}
	for _, e := range data.meta.Files {
		if _, dup := want[e.Name]; dup {
			add("%s: duplicate manifest entry %s in 'files'", data.container, e.Name)
			continue
		}
		want[e.Name] = e
	}
	if len(data.meta.Files) == 0 {
		add("%s: manifest %s is missing 'files' checksums (repack with 'nf pack')", data.container, Manifest)
	}

	seen := map[string]bool{}
	for _, name := range data.order {
		if name == Manifest {
			continue
		}
		e := data.entries[name]
		seen[name] = true
		c := EntryCheck{Name: name, Count: e.count, ActualBytes: len(e.text), ActualSHA256: noteOf(name, e.text).SHA256}
		if e.err != nil {
			c.Status, c.ActualBytes, c.ActualSHA256 = CheckCorrupt, -1, ""
			checks = append(checks, c)
			continue
		}
		if e.count > 1 {
			c.Status = CheckDuplicate
			c.Problems = append(c.Problems, fmt.Sprintf("entry appears %d times in archive", e.count))
			checks = append(checks, c)
			continue
		}
		record, listed := want[name]
		if !listed {
			c.Status = CheckUnlisted
			problem := fmt.Sprintf("%s: entry %s is missing from manifest 'files'", data.container, name)
			c.Problems = append(c.Problems, problem)
			add("%s", problem)
			checks = append(checks, c)
			continue
		}
		c.Status = CheckOK
		c.ExpectedBytes, c.ExpectedSHA256 = record.Bytes, record.SHA256
		if record.Bytes != len(e.text) {
			problem := fmt.Sprintf("%s: size mismatch for %s: expected %d bytes, got %d", data.container, name, record.Bytes, len(e.text))
			c.Problems = append(c.Problems, problem)
			add("%s", problem)
			c.Status = CheckMismatch
		}
		if c.ActualSHA256 != record.SHA256 {
			problem := fmt.Sprintf("%s: checksum mismatch for %s: expected %s, got %s", data.container, name, record.SHA256, c.ActualSHA256)
			c.Problems = append(c.Problems, problem)
			add("%s", problem)
			c.Status = CheckMismatch
		}
		checks = append(checks, c)
	}

	var missing []string
	for _, record := range data.meta.Files {
		if !seen[record.Name] {
			missing = append(missing, record.Name)
		}
	}
	sort.Strings(missing)
	for _, name := range missing {
		record := want[name]
		c := EntryCheck{Name: name, Status: CheckMissing, ExpectedBytes: record.Bytes, ExpectedSHA256: record.SHA256, ActualBytes: -1}
		problem := fmt.Sprintf("%s: manifest entry %s not found in archive", data.container, name)
		c.Problems = append(c.Problems, problem)
		add("%s", problem)
		checks = append(checks, c)
	}
	return checks, issues
}

// dependencyTree walks every bundled dependency layer. The prefix is the
// enclosing layer's archive path, so a nested dependency of pkg/b/2.0 is
// reported at pkg/b/2.0/pkg/c/1.0 rather than only at the top level.
func dependencyTree(data *archiveData, m Meta, prefix string, stack map[string]bool) ([]DepNode, []string) {
	var issues []string
	add := func(format string, args ...any) {
		issues = append(issues, fmt.Sprintf(format, args...))
	}
	names := make([]string, 0, len(m.Deps))
	for name := range m.Deps {
		names = append(names, name)
	}
	sort.Strings(names)

	var out []DepNode
	for _, name := range names {
		version := m.Deps[name]
		node := DepNode{Name: name, Version: version}
		if name == "" || version == "" {
			node.Notes = append(node.Notes, "dependency name or version is empty")
			add("%s: dependency has an empty name or version", data.container)
			out = append(out, node)
			continue
		}
		node.Path = path.Join(prefix, DepDir, name, version)
		if stack[node.Path] {
			node.Notes = append(node.Notes, "cycle detected; subtree not expanded")
			out = append(out, node)
			continue
		}
		manifest := path.Join(node.Path, Manifest)
		e, ok := data.entries[manifest]
		if !ok || e.err != nil {
			node.Notes = append(node.Notes, "dependency manifest not readable")
			add("%s: dependency %s %s has no readable %s", data.container, name, version, manifest)
			out = append(out, node)
			continue
		}
		var dep Meta
		if err := json.Unmarshal([]byte(e.text), &dep); err != nil {
			node.Notes = append(node.Notes, "dependency manifest has invalid JSON")
			add("%s: invalid JSON in %s: %s", data.container, manifest, strings.TrimPrefix(err.Error(), "json: "))
			out = append(out, node)
			continue
		}
		if dep.Name != name || dep.Version != version {
			note := fmt.Sprintf("declares %s %s", dep.Name, dep.Version)
			node.Notes = append(node.Notes, note)
			add("%s: dependency %s %s at %s %s", data.container, name, version, manifest, note)
		}
		stack[node.Path] = true
		children, nested := dependencyTree(data, dep, node.Path, stack)
		node.Children = children
		issues = append(issues, nested...)
		delete(stack, node.Path)
		out = append(out, node)
	}
	return out, issues
}
