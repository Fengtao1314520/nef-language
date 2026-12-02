// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// comment_terms_test.go guards the pure-English comment vocabulary.
//
// Two kinds of text are rejected in comments: Han characters (a comment must stand on its own
// as technical English) and the Chinglish / AI-jargon phrases listed below. Quoted spans inside
// a comment are exempt, because they quote program output or an identifier and changing them is
// a language-visible decision handled by other checks. The same exemption applies to compiler
// input samples and test data, which are not source comments.
package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// bannedInComments maps a Chinglish or AI-jargon phrase to the standard engineering term that
// should replace it. Every entry comes from the audit of translated metaphors; none of them is
// a normal technical expression.
var bannedInComments = map[string]string{
	"answer boolean":      "returns a boolean value",
	"top level's ledger":  "the top-level exception handler",
	"turns the other red": "makes the other check fail",
	"nobody to catch":     "with no matching handler",
	"shape table":         "runtime type descriptor table",
	"type word":           "runtime type tag",
}

var quotedSpan = regexp.MustCompile(`"[^"]*"|'[^']*'|` + "`[^`]*`")

func commentTermsExemptPaths(rel string) bool {
	// Compiler input samples and test data: the text there is input to other checks and does not
	// participate in comment unification. This matches the sibling guard, which skips every
	// testdata directory regardless of file extension; .nf samples are compiler input just as
	// much as .go samples are.
	parts := strings.Split(filepath.ToSlash(rel), "/")
	for _, part := range parts {
		if part == "testdata" || part == ".workbuddy" {
			return true
		}
	}
	return false
}

func truncateCommentForReport(comment string) string {
	text := []rune(strings.TrimSpace(comment))
	if len(text) > 80 {
		text = append(text[:80], []rune("…")...)
	}
	return string(text)
}

func TestCommentsUseTheAgreedTerms(t *testing.T) {
	root := repoRoot(t)
	exts := map[string]bool{".go": true, ".nf": true, ".ts": true, ".mts": true, ".mjs": true}
	skipDirs := map[string]bool{"node_modules": true, ".git": true, "out": true, "dist": true,
		"cache": true, "profiles": true, "release": true}
	var hits []string
	scanned := 0
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		ext := filepath.Ext(p)
		if ext == ".go" && strings.Contains(p, "testdata") {
			return nil // compiler input samples; comments are fed to the compiler with the samples
		}
		if !exts[ext] {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		if commentTermsExemptPaths(rel) {
			return nil
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		scanned++
		for i, line := range strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n") {
			comment := quotedSpan.ReplaceAllString(commentPart(line), "")
			if comment == "" {
				continue
			}
			where := filepath.ToSlash(rel) + ":" + strconv.Itoa(i+1)
			if hanRe.MatchString(comment) {
				hits = append(hits, where+" Chinese comment  "+truncateCommentForReport(comment))
			}
			for word, want := range bannedInComments {
				if strings.Contains(comment, word) {
					hits = append(hits, where+" '"+word+"' should be '"+want+"'  "+truncateCommentForReport(comment))
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("cannot walk the repository: %v", err)
	}
	reportFindings(t, "non-English comment wording", hits, 100)
	t.Logf("scanned comments in %d source files", scanned)
}
