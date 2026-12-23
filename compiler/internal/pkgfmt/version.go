// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package pkgfmt

import (
	"fmt"
	"strconv"
	"strings"
)

type semver struct {
	major int
	minor int
	patch int
}

func parseSemver(raw string) (semver, bool) {
	s := strings.TrimSpace(raw)
	s = strings.TrimPrefix(s, "v")
	if i := strings.IndexAny(s, "-+"); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return semver{}, false
	}
	parts := strings.Split(s, ".")
	if len(parts) > 3 {
		parts = parts[:3]
	}
	var nums [3]int
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return semver{}, false
		}
		nums[i] = n
	}
	return semver{major: nums[0], minor: nums[1], patch: nums[2]}, true
}

func cmpSemver(a, b semver) int {
	if a.major != b.major {
		if a.major < b.major {
			return -1
		}
		return 1
	}
	if a.minor != b.minor {
		if a.minor < b.minor {
			return -1
		}
		return 1
	}
	if a.patch != b.patch {
		if a.patch < b.patch {
			return -1
		}
		return 1
	}
	return 0
}

// CheckCompilerVersion verifies whether currentVersion satisfies constraint from nf.json.
// Supports exact ("1.0.0", "==1.0.0"), comparison (">=", "<=", ">", "<"), caret ("^1.0.0"),
// and tilde ("~1.2.0") clauses separated by spaces or commas.
// Uninjected "dev" compiler builds evaluate against baseline 1.0.0 so standard constraints
// such as ">=1.0.0" work locally while higher requirements like ">=2.0.0" still fail.
func CheckCompilerVersion(constraint, currentVersion string) error {
	c := strings.TrimSpace(constraint)
	if c == "" || c == "*" {
		return nil
	}
	if currentVersion == "dev" && c == "dev" {
		return nil
	}
	eff := currentVersion
	if eff == "dev" || eff == "" {
		eff = "1.0.0"
	}
	cur, ok := parseSemver(eff)
	if !ok {
		return fmt.Errorf("cannot parse compiler version %q for constraint %q", currentVersion, constraint)
	}
	clauses := strings.Fields(strings.ReplaceAll(c, ",", " "))
	for _, cl := range clauses {
		if !matchClause(cur, cl) {
			return fmt.Errorf("compiler version %s does not satisfy nf.json constraint %q", currentVersion, constraint)
		}
	}
	return nil
}

func matchClause(cur semver, cl string) bool {
	switch {
	case cl == "*":
		return true
	case strings.HasPrefix(cl, ">="):
		v, ok := parseSemver(cl[2:])
		return ok && cmpSemver(cur, v) >= 0
	case strings.HasPrefix(cl, "<="):
		v, ok := parseSemver(cl[2:])
		return ok && cmpSemver(cur, v) <= 0
	case strings.HasPrefix(cl, ">"):
		v, ok := parseSemver(cl[1:])
		return ok && cmpSemver(cur, v) > 0
	case strings.HasPrefix(cl, "<"):
		v, ok := parseSemver(cl[1:])
		return ok && cmpSemver(cur, v) < 0
	case strings.HasPrefix(cl, "=="):
		v, ok := parseSemver(cl[2:])
		return ok && cmpSemver(cur, v) == 0
	case strings.HasPrefix(cl, "="):
		v, ok := parseSemver(cl[1:])
		return ok && cmpSemver(cur, v) == 0
	case strings.HasPrefix(cl, "^"):
		v, ok := parseSemver(cl[1:])
		if !ok || cmpSemver(cur, v) < 0 {
			return false
		}
		if v.major > 0 {
			return cur.major == v.major
		}
		if v.minor > 0 {
			return cur.major == 0 && cur.minor == v.minor
		}
		return cur.major == 0 && cur.minor == 0 && cur.patch == v.patch
	case strings.HasPrefix(cl, "~"):
		v, ok := parseSemver(cl[1:])
		if !ok || cmpSemver(cur, v) < 0 {
			return false
		}
		return cur.major == v.major && cur.minor == v.minor
	default:
		v, ok := parseSemver(cl)
		return ok && cmpSemver(cur, v) == 0
	}
}
