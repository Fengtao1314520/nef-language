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

// nf pack: put a package's source files into one container. The command takes the facade
// file and by default writes `<package name>.nfpack` beside it. The nf.json in that same
// directory records this package's name, version and direct dependencies. Inside the facade, an
// import starting with ./ counts as another file of the same package and is collected
// transitively until none is left; a whole-module named import (`import c from "libs/c"`) counts
// as a dependency, taken from the `libs/` beside the package directory, together with everything
// that dependency already swallowed, stored under the `pkg/<dependency name>/<version>/` layer.
// A brace-form path must start with ./ or ../; it cannot reach into a package and must not be
// collected as a dependency - a container that swallowed one would fail to compile at the user's
// end, so it is reported here at packing time. This step only collects, it judges nothing:
// whether names inside a package collide, and whether the facade leaks package-internal types,
// are the checker's business.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/parser"
	"neflang.org/nf/internal/pkgfmt"
)

// cmdPack handles `nf pack facade.nf [-o container.nfpack]`.
func cmdPack(args []string) int {
	out := ""
	var rest []string
	for i := 0; i < len(args); i++ {
		if args[i] == "-o" {
			if i+1 >= len(args) {
				fmt.Fprintln(os.Stderr, "an output file name is required after -o")
				return 2
			}
			out = filepath.ToSlash(args[i+1])
			i++
			continue
		}
		rest = append(rest, args[i])
	}
	if len(rest) == 0 {
		fmt.Fprintln(os.Stderr, "a facade file is required")
		return 2
	}
	entry := filepath.ToSlash(rest[0])
	if !strings.HasSuffix(entry, ".nf") {
		fmt.Fprintf(os.Stderr, "%s: facade file name must be <package name>.nf\n", rest[0])
		return 2
	}
	abs, err := filepath.Abs(entry)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	facade := filepath.ToSlash(abs)
	pkgDir := facade[:strings.LastIndex(facade, "/")]
	name := strings.TrimSuffix(filepath.Base(facade), ".nf")
	if out == "" {
		out = pkgDir + "/" + name + pkgfmt.Suffix
	}

	meta, err := pkgfmt.ReadMeta(pkgDir + "/" + pkgfmt.Manifest)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := meta.CheckPackage(); err != nil {
		fmt.Fprintf(os.Stderr, "%s：%s\n", pkgDir+"/"+pkgfmt.Manifest, err)
		return 1
	}
	if meta.Name != name {
		fmt.Fprintf(os.Stderr, "%s: name in nf.json is %s, expected %s\n", pkgfmt.Manifest, meta.Name, filepath.Base(facade))
		return 1
	}

	files, err := packPackage(pkgDir, meta, map[string]bool{})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if err := pkgfmt.Pack(out, meta, files); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Printf("packed %s (%d source files, each recorded with a SHA-256 checksum)\n", out, len(files))
	return 0
}

// packPackage collects every entry of one package: its own source files plus the entries of
// each dependency, prefixed with the pkg/ layer. seen keys on "package name plus version", so
// two dependencies that lead back to the same package are collected once.
func packPackage(pkgDir string, meta pkgfmt.Meta, seen map[string]bool) ([]pkgfmt.File, error) {
	facade := pkgDir + "/" + meta.Facade()
	if _, err := os.Stat(filepath.FromSlash(facade)); err != nil {
		return nil, fmt.Errorf("%s: missing facade file %s", pkgDir, meta.Facade())
	}

	var own []pkgfmt.File
	var deps []string
	inOwn := map[string]bool{}
	queue := []string{facade}
	for len(queue) > 0 {
		file := queue[0]
		queue = queue[1:]
		rel := path.Clean(strings.TrimPrefix(filepath.ToSlash(file), pkgDir+"/"))
		if inOwn[rel] {
			continue
		}
		text, err := os.ReadFile(filepath.FromSlash(file))
		if err != nil {
			return nil, fmt.Errorf("%s: cannot read file", file)
		}
		inOwn[rel] = true
		own = append(own, pkgfmt.File{Rel: rel, Text: string(text)})

		imports, err := fileImports(file, string(text))
		if err != nil {
			return nil, err
		}
		for _, imp := range imports {
			if !check.IsLocalImportPath(imp.Path) {
				// Without ./ the whole-module import is the way to import a dependency. The braced form is collected here,
				// but the container then fails to compile for its consumer (the checker does not accept that path form),
				// so it must be reported at packing time - the package author has nf.json at hand and the diagnostic points to the right place.
				if imp.Package == "" {
					return nil, fmt.Errorf("%s:%d:%d: error: package dependency requires import <name> from \"libs/<name>\"; brace-form imports refer to local project files only",
						filepath.ToSlash(file), imp.PathPos.Line, imp.PathPos.Col)
				}
				if !seen["#"+imp.Path] {
					seen["#"+imp.Path] = true
					deps = append(deps, imp.Path)
				}
				continue
			}
			target := check.ResolveImportPath(filepath.ToSlash(file), imp.Path)
			if !strings.HasPrefix(target, pkgDir+"/") {
				return nil, fmt.Errorf("%s: import %q points outside the package directory; a package can only include its own files", rel, imp.Path)
			}
			if _, err := os.Stat(filepath.FromSlash(target)); err != nil {
				return nil, fmt.Errorf("%s: cannot read imported file %q", rel, imp.Path)
			}
			queue = append(queue, target)
		}
	}

	out := append([]pkgfmt.File(nil), own...)
	placed := map[string]string{}
	for _, f := range own {
		placed[f.Rel] = f.Text
	}
	for _, imp := range deps {
		name, ok := depName(imp)
		if !ok {
			return nil, fmt.Errorf("%s: cannot determine package name from %q; expected libs/<name>", pkgfmt.Manifest, imp)
		}
		version, ok := meta.Deps[name]
		if !ok {
			return nil, fmt.Errorf("%s: import %q has no version for %s in the deps of %s", pkgfmt.Manifest, imp, name, pkgfmt.Manifest)
		}
		key := name + "/" + version
		if seen[key] {
			continue
		}
		seen[key] = true
		sub, subMeta, err := loadDep(pkgDir, name, version)
		if err != nil {
			return nil, err
		}
		prefix := pkgfmt.DepPrefix(name, version)
		// A dependency's own manifest goes into its layer too: its deps say "which version of c does this version need";
		// without it, the second level (a → b → c) cannot tell which version of c is meant and only says "unrecognised package".
		head, err := json.MarshalIndent(subMeta, "", "  ")
		if err != nil {
			return nil, err
		}
		manifest := pkgfmt.File{Rel: prefix + pkgfmt.Manifest, Text: string(head) + "\n"}
		for _, f := range sub {
			rel := prefix + f.Rel
			if old, ok := placed[rel]; ok {
				if old != f.Text {
					return nil, fmt.Errorf("%s: conflicting content from %s %s", rel, name, version)
				}
				continue // two dependencies absorbed the same file of the same package; do not collect it twice
			}
			if rel == manifest.Rel {
				continue // this layer's manifest is written by the entry below; only one entry is allowed
			}
			placed[rel] = f.Text
			out = append(out, pkgfmt.File{Rel: rel, Text: f.Text})
		}
		out = append(out, manifest)
		placed[manifest.Rel] = manifest.Text
	}
	return out, nil
}

// loadDep takes one dependency's entries. Both a container and a source directory are
// accepted, so a package author does not have to pack first after editing one line. The second
// returned value is that package's own manifest, which the packing side writes into its layer.
func loadDep(pkgDir, name, version string) ([]pkgfmt.File, pkgfmt.Meta, error) {
	container := pkgDir + "/libs/" + name + pkgfmt.Suffix
	if _, err := os.Stat(filepath.FromSlash(container)); err == nil {
		meta, files, err := pkgfmt.Open(container)
		if err != nil {
			return nil, pkgfmt.Meta{}, err
		}
		if meta.Version != version {
			return nil, pkgfmt.Meta{}, fmt.Errorf("required %s %s, but %s contains version %s", name, version, container, meta.Version)
		}
		return files, meta, nil
	}

	dir := pkgDir + "/libs/" + name
	meta, err := pkgfmt.ReadMeta(dir + "/" + pkgfmt.Manifest)
	if err != nil {
		return nil, pkgfmt.Meta{}, fmt.Errorf("%s: no container %s and no source directory with nf.json %s", name, container, dir)
	}
	if err := meta.CheckPackage(); err != nil {
		return nil, pkgfmt.Meta{}, fmt.Errorf("%s：%s", dir+"/"+pkgfmt.Manifest, err)
	}
	if meta.Name != name {
		return nil, pkgfmt.Meta{}, fmt.Errorf("%s: name in nf.json is %s, expected %s", dir+"/"+pkgfmt.Manifest, meta.Name, name)
	}
	if meta.Version != version {
		return nil, pkgfmt.Meta{}, fmt.Errorf("required %s %s, but %s contains version %s", name, version, dir, meta.Version)
	}
	files, err := packPackage(dir, meta, map[string]bool{})
	if err != nil {
		return nil, pkgfmt.Meta{}, err
	}
	return files, meta, nil
}

// fileImports reads one source file and returns every import line in it - both the path as
// written and which form it is: a named whole-module import is a dependency, a brace form is
// another file of the same package.
func fileImports(file, text string) ([]*ast.Import, error) {
	toks, err := lexer.Lex(text)
	if err != nil {
		var le *lexer.Error
		if errors.As(err, &le) {
			return nil, fmt.Errorf("%s:%d:%d: error: %s", filepath.ToSlash(file), le.Line, le.Col, le.Msg)
		}
		return nil, fmt.Errorf("%s: %v", filepath.ToSlash(file), err)
	}
	f, perr := parser.Parse(filepath.ToSlash(file), toks)
	if perr != nil {
		var pe *parser.Error
		if errors.As(perr, &pe) {
			return nil, fmt.Errorf("%s:%d:%d: error: %s", filepath.ToSlash(file), pe.Line, pe.Col, pe.Msg)
		}
		return nil, fmt.Errorf("%s: %v", filepath.ToSlash(file), perr)
	}
	return f.Imports, nil
}

// depName takes the package name out of an import that does not start with ./: both
// `libs/c` and `c` mean c.
func depName(p string) (string, bool) {
	name := path.Base(strings.ReplaceAll(p, `\`, "/"))
	if name == "" || name == "." || name == "/" {
		return "", false
	}
	return name, true
}
