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

	"neflang.org/nf/internal/pkgfmt"
)

// cmdInspect audits one .nfpack archive without extracting it. It uses only
// pkgfmt's archive reader, so no package loader or source file is involved and
// the archive is never modified. Every problem is printed before the summary,
// and any problem makes the command exit non-zero.
func cmdInspect(args []string) int {
	p, err := parseCLI(args, nil, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if p.Help {
		return printSubHelp("inspect")
	}
	if len(p.Pos) != 1 {
		fmt.Fprintln(os.Stderr, "usage: nf inspect package.nfpack")
		return 2
	}
	archive := filepath.ToSlash(p.Pos[0])
	if !strings.HasSuffix(strings.ToLower(archive), pkgfmt.Suffix) {
		fmt.Fprintf(os.Stderr, "expected a %s archive\n", pkgfmt.Suffix)
		return 2
	}

	report, _ := pkgfmt.Inspect(archive)
	fmt.Printf("archive: %s\n", report.Archive)
	fmt.Println("manifest:")
	fmt.Printf("  name: %s\n", report.Meta.Name)
	fmt.Printf("  version: %s\n", report.Meta.Version)
	fmt.Println("  deps:")
	if len(report.Meta.Deps) == 0 {
		fmt.Println("    (none)")
	} else {
		names := make([]string, 0, len(report.Meta.Deps))
		for name := range report.Meta.Deps {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			fmt.Printf("    %s: %s\n", name, report.Meta.Deps[name])
		}
	}

	fmt.Println("dependency tree:")
	fmt.Printf("  %s %s (root)\n", report.Meta.Name, report.Meta.Version)
	printDepTree(report.Dependencies, "    ")

	fmt.Println("files:")
	for _, check := range report.Entries {
		fmt.Printf("  %-9s %s", check.Status, check.Name)
		switch check.Status {
		case pkgfmt.CheckOK:
			fmt.Printf(" sha256=%s", check.ActualSHA256)
		case pkgfmt.CheckMismatch:
			fmt.Printf(" expected %d bytes/%s, got %d bytes/%s", check.ExpectedBytes, check.ExpectedSHA256, check.ActualBytes, check.ActualSHA256)
		case pkgfmt.CheckMissing:
			fmt.Printf(" expected %d bytes/%s", check.ExpectedBytes, check.ExpectedSHA256)
		case pkgfmt.CheckUnlisted:
			fmt.Printf(" actual %d bytes/%s", check.ActualBytes, check.ActualSHA256)
		case pkgfmt.CheckCorrupt:
			fmt.Print(" cannot read archive entry")
		case pkgfmt.CheckDuplicate:
			fmt.Printf(" seen %d times", check.Count)
		}
		fmt.Println()
	}
	if len(report.Entries) == 0 {
		fmt.Println("  (none)")
	}

	if len(report.Issues) > 0 {
		fmt.Println("issues:")
		for _, issue := range report.Issues {
			fmt.Printf("  %s\n", issue)
		}
	}
	fmt.Printf("summary: %d failure(s)\n", report.Failures)
	if report.Failures > 0 {
		return 1
	}
	return 0
}

// printDepTree prints one dependency layer and all of its bundled children.
// The path is printed at every level so nested pkg/<name>/<version> prefixes
// stay visible instead of collapsing into a one-level list.
func printDepTree(nodes []pkgfmt.DepNode, indent string) {
	for _, node := range nodes {
		fmt.Printf("%s%s %s [%s]\n", indent, node.Name, node.Version, node.Path)
		for _, note := range node.Notes {
			fmt.Printf("%s  note: %s\n", indent, note)
		}
		printDepTree(node.Children, indent+"  ")
	}
}
