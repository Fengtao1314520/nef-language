// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"fmt"
	"os"
	"path/filepath"

	"neflang.org/nf/internal/pkgfmt"
	"neflang.org/nf/internal/pkgload"
)

func cmdLock(args []string) int {
	p, err := parseCLI(args, []cliFlag{
		{Name: "--check"},
	}, false)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if p.Help {
		return printSubHelp("lock")
	}
	dir := "."
	if len(p.Pos) > 1 {
		fmt.Fprintln(os.Stderr, "nf lock accepts at most one directory path")
		return 2
	}
	if len(p.Pos) == 1 {
		dir = p.Pos[0]
	}

	pk := pkgload.New()
	if p.Bools["--check"] {
		lockPath := filepath.Join(filepath.FromSlash(dir), pkgfmt.LockManifest)
		if _, err := os.Stat(lockPath); err != nil {
			fmt.Fprintf(os.Stderr, "%s: lockfile not found\n", filepath.ToSlash(lockPath))
			return 1
		}
		if err := pk.VerifyProjectLock(dir); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		fmt.Printf("verified %s\n", filepath.ToSlash(lockPath))
		return 0
	}

	lf, err := pk.GenerateLock(dir)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	lockPath := filepath.ToSlash(filepath.Join(filepath.FromSlash(dir), pkgfmt.LockManifest))
	if err := pkgfmt.WriteLock(lockPath, lf); err != nil {
		fmt.Fprintf(os.Stderr, "cannot write %s: %v\n", lockPath, err)
		return 1
	}
	fmt.Printf("wrote %s (%d package(s))\n", lockPath, len(lf.Packages))
	return 0
}
