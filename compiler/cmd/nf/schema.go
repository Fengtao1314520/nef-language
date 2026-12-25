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

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/pkgload"
)

func cmdSchema(args []string) int {
	p, err := parseCLI(args, nil, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if p.Help {
		return printSubHelp("schema")
	}
	if len(p.Pos) == 0 || len(p.Pos) > 2 {
		fmt.Fprintln(os.Stderr, "usage: nf schema <file.nf|dir> [TypeName]")
		return 2
	}
	typeName := ""
	if len(p.Pos) == 2 {
		typeName = p.Pos[1]
	}
	out, err := exportSchema(p.Pos[0], typeName)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	fmt.Println(out)
	return 0
}

// exportSchema runs the front end on target (a .nf file or project directory) and generates
// a Draft 2020-12 JSON Schema for typeName (or a `$defs` bundle for all concrete types in
// the entry file when typeName is empty).
func exportSchema(target, typeName string) (string, error) {
	pk := pkgload.New()
	entryPath, _, err := resolveEntryTarget(target, pk)
	if err != nil {
		return "", err
	}
	prog := &check.Program{Entry: entryPath}
	seen := map[string]bool{}
	if diag := loadProgram(prog, entryPath, seen, pk, ""); diag != nil {
		if diag.line > 0 {
			return "", fmt.Errorf("%s:%d:%d: error: %s", diag.file, diag.line, diag.col, diag.msg)
		}
		return "", fmt.Errorf("%s: %s", diag.file, diag.msg)
	}
	errs, facts := check.RunWithFacts(prog, true)
	if len(errs) > 0 {
		for _, e := range errs {
			fmt.Fprintln(os.Stderr, e.Error())
		}
		return "", fmt.Errorf("schema export aborted: %d check error(s)", len(errs))
	}
	types := collectSchemaTypes(prog, facts)
	if typeName != "" {
		t, ok := types[typeName]
		if !ok {
			return "", fmt.Errorf("type %q not found in %s (only concrete struct, class, and enum declarations are supported)", typeName, entryPath)
		}
		return facts.JsonSchemaPretty(t)
	}
	return facts.JsonSchemaBundle(types)
}

// collectSchemaTypes gathers all concrete (non-generic) struct, class, and enum types
// declared in the entry file of prog.
func collectSchemaTypes(prog *check.Program, facts *check.Facts) map[string]check.Type {
	out := map[string]check.Type{}
	if len(prog.Files) == 0 {
		return out
	}
	entry := prog.Files[0]
	pkgRoot := ""
	if prog.PkgRoots != nil {
		pkgRoot = prog.PkgRoots[entry.Path]
	}
	canon := func(name string) string {
		if pkgRoot != "" {
			return pkgRoot + "/" + name
		}
		return name
	}
	for _, d := range entry.Defs {
		switch x := d.(type) {
		case *ast.Object:
			if len(x.TypeParams) > 0 {
				continue
			}
			k := check.Class
			if x.Kind == "struct" {
				k = check.Struct
			}
			out[x.NameText] = check.Type{Kind: k, Name: canon(x.NameText)}
		case *ast.Enum:
			if len(x.TypeParams) > 0 {
				continue
			}
			cn := canon(x.NameText)
			if _, isTagged := facts.TaggedEnums[cn]; isTagged {
				out[x.NameText] = check.Type{Kind: check.TaggedEnum, Name: cn}
			} else {
				out[x.NameText] = check.Type{Kind: check.Enum, Name: cn}
			}
		}
	}
	return out
}
