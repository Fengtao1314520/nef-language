// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDocChecksValidBadAndSkippedBlocks(t *testing.T) {
	dir := t.TempDir()
	md := filepath.Join(dir, "guide.md")
	content := strings.Join([]string{
		"# NEF Guide",
		"",
		"Valid take and generic constraint example:",
		"```nf",
		"interface Printable {",
		"    method format():string",
		"}",
		"class Note base Printable {",
		"    msg:string",
		"    method format():string {",
		"        return this.msg",
		"    }",
		"}",
		"method show<T:Printable>(item:T):string {",
		"    return item.format()",
		"}",
		"let n:Note = new Note(msg: \"ok\")",
		"console.print(show(n))",
		"```",
		"",
		"Expected compile failure:",
		"```nf-bad",
		"let x:int = \"wrong\"",
		"```",
		"",
		"Incomplete fragment:",
		"```nf-frag",
		"item.format()",
		"```",
		"",
		"Draft block skipped:",
		"```nf",
		"// 语法草案: future syntax",
		"this is not valid syntax ???",
		"```",
		"",
	}, "\n")
	if err := os.WriteFile(md, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	var out, errBuf bytes.Buffer
	code := runDoc([]string{"--format", "json", md}, &out, &errBuf)
	if code != 0 || errBuf.Len() != 0 {
		t.Fatalf("nf doc failed unexpectedly: code=%d err=%q out=%s", code, errBuf.String(), out.String())
	}
	var rep docReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out.String())
	}
	if rep.FilesScanned != 1 || rep.TotalBlocks != 4 || rep.Passed != 2 || rep.Failed != 0 || rep.Skipped != 2 {
		t.Fatalf("unexpected doc report counts: %+v", rep)
	}

	// Failing examples: broken `nf` block + unexpectedly valid `nf-bad` block
	badMD := filepath.Join(dir, "broken.md")
	badContent := strings.Join([]string{
		"# Broken Examples",
		"```nf",
		"let a:int = \"bad\"",
		"```",
		"```nf-bad",
		"let ok:int = 1",
		"```",
	}, "\n") + "\n"
	if err := os.WriteFile(badMD, []byte(badContent), 0o644); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	errBuf.Reset()
	code = runDoc([]string{badMD}, &out, &errBuf)
	if code != 1 {
		t.Fatalf("expected exit 1 on broken doc, got %d out=%s err=%s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "2 failed") || !strings.Contains(out.String(), "expected nf-bad example to fail") {
		t.Fatalf("unexpected failure text:\n%s", out.String())
	}
}

func TestDocOnRealSiteReferencePages(t *testing.T) {
	root := repoRoot(t)
	pages := []string{
		filepath.Join(root, "site", "learn", "023_values.md"),
		filepath.Join(root, "site", "reference", "036_statements.md"),
		filepath.Join(root, "site", "reference", "040_definitions.md"),
	}
	var out, errBuf bytes.Buffer
	args := append([]string{"--format", "json"}, pages...)
	code := runDoc(args, &out, &errBuf)
	if code != 0 || errBuf.Len() != 0 {
		t.Fatalf("nf doc on real site pages failed: code=%d err=%q out=%s", code, errBuf.String(), out.String())
	}
	var rep docReport
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if rep.FilesScanned != len(pages) || rep.Passed < 15 || rep.Failed != 0 {
		t.Fatalf("unexpected real site doc check result: %+v", rep)
	}
}
