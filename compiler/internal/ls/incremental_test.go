// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package ls

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func lspJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return frame(string(b))
}

func msgInitialize(t *testing.T, id int, rootURI string) string {
	return lspJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"id":      id,
		"method":  "initialize",
		"params":  map[string]any{"rootUri": rootURI},
	})
}

func msgDidOpen(t *testing.T, uri, text string) string {
	return lspJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didOpen",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": uri, "text": text},
		},
	})
}

func msgDidChange(t *testing.T, uri, text string) string {
	return lspJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didChange",
		"params": map[string]any{
			"textDocument":   map[string]any{"uri": uri},
			"contentChanges": []map[string]any{{"text": text}},
		},
	})
}

func msgDidClose(t *testing.T, uri string) string {
	return lspJSON(t, map[string]any{
		"jsonrpc": "2.0",
		"method":  "textDocument/didClose",
		"params": map[string]any{
			"textDocument": map[string]any{"uri": uri},
		},
	})
}

func writeLSFile(t *testing.T, dir, name, text string) (string, string) {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(p), uriFromPath(filepath.ToSlash(p))
}

func diagNotifications(t *testing.T, msgs []got) []diagParams {
	t.Helper()
	var out []diagParams
	for _, m := range msgs {
		if m.Method != "textDocument/publishDiagnostics" {
			continue
		}
		var dp diagParams
		if err := json.Unmarshal(m.Params, &dp); err != nil {
			t.Fatalf("invalid publishDiagnostics params: %v", err)
		}
		out = append(out, dp)
	}
	return out
}

func diagsForURI(notes []diagParams, uri string) []diagParams {
	var out []diagParams
	key := normDocKey(pathFromURI(uri))
	for _, n := range notes {
		if normDocKey(pathFromURI(n.URI)) == key {
			out = append(out, n)
		}
	}
	return out
}

func TestIncrementalRefreshOnImportedChange(t *testing.T) {
	dir := t.TempDir()
	libV1 := "export method add(a:int, b:int):int {\n    return a + b\n}\n"
	libV2 := "export method add(a:int, b:int, c:int):int {\n    return a + b + c\n}\n"
	mainSrc := "import { add } from \"./lib.nf\"\nlet x:int = add(1, 2)\n"

	_, libURI := writeLSFile(t, dir, "lib.nf", libV1)
	_, mainURI := writeLSFile(t, dir, "main.nf", mainSrc)

	msgs := exchange(t,
		msgDidOpen(t, libURI, libV1),
		msgDidOpen(t, mainURI, mainSrc),
		msgDidChange(t, libURI, libV2),
		msgDidChange(t, libURI, libV1),
	)
	mainNotes := diagsForURI(diagNotifications(t, msgs), mainURI)
	if len(mainNotes) < 3 {
		t.Fatalf("expected at least 3 diagnostics updates for main.nf (open, break, recover), got %d: %+v", len(mainNotes), mainNotes)
	}
	if len(mainNotes[0].Diagnostics) != 0 {
		t.Fatalf("initial main.nf diagnostics should be empty, got %+v", mainNotes[0].Diagnostics)
	}
	if len(mainNotes[1].Diagnostics) == 0 {
		t.Fatalf("expected main.nf error after in-memory lib.nf signature change")
	}
	if len(mainNotes[len(mainNotes)-1].Diagnostics) != 0 {
		t.Fatalf("expected main.nf diagnostics to clear after lib.nf recovery, got %+v", mainNotes[len(mainNotes)-1].Diagnostics)
	}
}

func TestIncrementalRefreshTransitiveChain(t *testing.T) {
	dir := t.TempDir()
	cV1 := "export struct Item {\n    val:int\n}\n"
	cV2 := "export struct Item {\n    num:int\n}\n"
	bSrc := "import { Item } from \"./c.nf\"\nexport method make():Item {\n    return Item { val: 1 }\n}\n"
	aSrc := "import { make } from \"./b.nf\"\nlet x:int = make().val\n"

	_, cURI := writeLSFile(t, dir, "c.nf", cV1)
	_, bURI := writeLSFile(t, dir, "b.nf", bSrc)
	_, aURI := writeLSFile(t, dir, "a.nf", aSrc)

	msgs := exchange(t,
		msgDidOpen(t, cURI, cV1),
		msgDidOpen(t, bURI, bSrc),
		msgDidOpen(t, aURI, aSrc),
		msgDidChange(t, cURI, cV2),
	)
	notes := diagNotifications(t, msgs)
	aNotes := diagsForURI(notes, aURI)
	if len(aNotes) != 2 {
		t.Fatalf("expected exactly 2 diagnostics publishes for a.nf (open + 1 change), got %d", len(aNotes))
	}
	if len(aNotes[0].Diagnostics) != 0 {
		t.Fatalf("initial a.nf should be clean, got %+v", aNotes[0].Diagnostics)
	}
	if len(aNotes[1].Diagnostics) == 0 {
		t.Fatalf("expected a.nf to report error after transitive change in c.nf")
	}
}

func TestIncrementalRefreshImportCycle(t *testing.T) {
	dir := t.TempDir()
	aSrc := "import { b } from \"./b.nf\"\nexport const a:int = 1\n"
	bSrc := "import { a } from \"./a.nf\"\nexport const b:int = 2\n"

	_, aURI := writeLSFile(t, dir, "a.nf", aSrc)
	_, bURI := writeLSFile(t, dir, "b.nf", bSrc)

	msgs := exchange(t,
		msgDidOpen(t, aURI, aSrc),
		msgDidOpen(t, bURI, bSrc),
		msgDidChange(t, aURI, "import { b } from \"./b.nf\"\nexport const a:int = 3\n"),
	)
	aNotes := diagsForURI(diagNotifications(t, msgs), aURI)
	bNotes := diagsForURI(diagNotifications(t, msgs), bURI)
	if len(aNotes) == 0 || len(bNotes) == 0 || len(aNotes) > 4 || len(bNotes) > 4 {
		t.Fatalf("cycle refresh should terminate cleanly with bounded notifications: a=%d b=%d", len(aNotes), len(bNotes))
	}
}

func TestIncrementalRefreshSyntaxErrorRecovery(t *testing.T) {
	dir := t.TempDir()
	libGood := "export const n:int = 1\n"
	libBad := "export const n:int =\n"
	mainSrc := "import { n } from \"./lib.nf\"\nconsole.print(n)\n"

	_, libURI := writeLSFile(t, dir, "lib.nf", libGood)
	_, mainURI := writeLSFile(t, dir, "main.nf", mainSrc)

	msgs := exchange(t,
		msgDidOpen(t, libURI, libGood),
		msgDidOpen(t, mainURI, mainSrc),
		msgDidChange(t, libURI, libBad),
		msgDidChange(t, libURI, libGood),
	)
	notes := diagNotifications(t, msgs)
	mainNotes := diagsForURI(notes, mainURI)
	if len(mainNotes) < 3 {
		t.Fatalf("expected 3+ updates for main.nf, got %d", len(mainNotes))
	}
	if len(mainNotes[0].Diagnostics) != 0 {
		t.Fatalf("initial main.nf should be clean, got %+v", mainNotes[0].Diagnostics)
	}
	if len(mainNotes[1].Diagnostics) == 0 {
		t.Fatalf("main.nf must report error when open lib.nf has syntax error (must not fall back to disk)")
	}
	if len(mainNotes[len(mainNotes)-1].Diagnostics) != 0 {
		t.Fatalf("main.nf should recover once lib.nf syntax is fixed, got %+v", mainNotes[len(mainNotes)-1].Diagnostics)
	}
}

func TestDidCloseDiskFallbackAndSharedDepRetention(t *testing.T) {
	t.Run("disk fallback on close", func(t *testing.T) {
		dir := t.TempDir()
		libGood := "export method f(x:int):int {\n    return x\n}\n"
		libBroken := "export method f(x:int, y:int):int {\n    return x + y\n}\n"
		mainSrc := "import { f } from \"./lib.nf\"\nlet v:int = f(1)\n"

		_, libURI := writeLSFile(t, dir, "lib.nf", libGood)
		_, mainURI := writeLSFile(t, dir, "main.nf", mainSrc)

		msgs := exchange(t,
			msgDidOpen(t, libURI, libGood),
			msgDidOpen(t, mainURI, mainSrc),
			msgDidChange(t, libURI, libBroken),
			msgDidClose(t, libURI),
		)
		mainNotes := diagsForURI(diagNotifications(t, msgs), mainURI)
		if len(mainNotes) < 3 {
			t.Fatalf("expected 3+ updates for main.nf, got %d", len(mainNotes))
		}
		if len(mainNotes[1].Diagnostics) == 0 {
			t.Fatalf("expected error while lib.nf has unsaved breaking edit")
		}
		if len(mainNotes[len(mainNotes)-1].Diagnostics) != 0 {
			t.Fatalf("expected main.nf to clear after closing lib.nf (disk fallback), got %+v", mainNotes[len(mainNotes)-1].Diagnostics)
		}
	})

	t.Run("shared unopened dep retention", func(t *testing.T) {
		dir := t.TempDir()
		brokenSrc := "export const bad:int = \"oops\"\n"
		aSrc := "import { bad } from \"./broken.nf\"\nconsole.print(bad)\n"
		bSrc := "import { bad } from \"./broken.nf\"\nconsole.print(bad)\n"

		_, brokenURI := writeLSFile(t, dir, "broken.nf", brokenSrc)
		_, aURI := writeLSFile(t, dir, "a.nf", aSrc)
		_, bURI := writeLSFile(t, dir, "b.nf", bSrc)

		// Closing a.nf while b.nf is still open must not clear broken.nf diagnostics.
		msgs1 := exchange(t,
			msgDidOpen(t, aURI, aSrc),
			msgDidOpen(t, bURI, bSrc),
			msgDidClose(t, aURI),
		)
		brokenNotes1 := diagsForURI(diagNotifications(t, msgs1), brokenURI)
		if len(brokenNotes1) == 0 || len(brokenNotes1[len(brokenNotes1)-1].Diagnostics) == 0 {
			t.Fatalf("closing a.nf must not clear shared unopened broken.nf diagnostics: %+v", brokenNotes1)
		}

		// Closing both a.nf and b.nf must clear broken.nf diagnostics.
		msgs2 := exchange(t,
			msgDidOpen(t, aURI, aSrc),
			msgDidOpen(t, bURI, bSrc),
			msgDidClose(t, aURI),
			msgDidClose(t, bURI),
		)
		brokenNotes2 := diagsForURI(diagNotifications(t, msgs2), brokenURI)
		if len(brokenNotes2) == 0 || len(brokenNotes2[len(brokenNotes2)-1].Diagnostics) != 0 {
			t.Fatalf("closing last importer b.nf must clear unopened broken.nf diagnostics: %+v", brokenNotes2)
		}
	})
}

func TestWorkspaceSymbolIncludesUnopenedFiles(t *testing.T) {
	dir := t.TempDir()
	writeLSFile(t, dir, "unopened.nf", "export method hidden_helper():int {\n    return 7\n}\n")
	_, mainURI := writeLSFile(t, dir, "main.nf", "console.print(1)\n")
	rootURI := uriFromPath(filepath.ToSlash(dir))

	msgs := exchange(t,
		msgInitialize(t, 1, rootURI),
		msgDidOpen(t, mainURI, "console.print(1)\n"),
		lspJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      2,
			"method":  "workspace/symbol",
			"params":  map[string]any{"query": "hidden_helper"},
		}),
	)
	var found bool
	for _, m := range msgs {
		if string(m.ID) == "2" {
			var syms []SymbolInformation
			if err := json.Unmarshal(m.Result, &syms); err != nil {
				t.Fatal(err)
			}
			for _, s := range syms {
				if s.Name == "hidden_helper" {
					found = true
				}
			}
		}
	}
	if !found {
		t.Fatalf("workspace/symbol did not find symbol in unopened workspace file")
	}
}

func TestReverseReferencesAndRenameFromImportedFile(t *testing.T) {
	dir := t.TempDir()
	libSrc := "export method helper(x:int):int {\n    return x + 1\n}\n"
	mainSrc := "import { helper } from \"./lib.nf\"\nlet v:int = helper(5)\n"
	_, libURI := writeLSFile(t, dir, "lib.nf", libSrc)
	_, mainURI := writeLSFile(t, dir, "main.nf", mainSrc)
	rootURI := uriFromPath(filepath.ToSlash(dir))

	// Open only lib.nf (main.nf is unopened on disk). Cursor on "helper" at line 0, col 14.
	msgs := exchange(t,
		msgInitialize(t, 1, rootURI),
		msgDidOpen(t, libURI, libSrc),
		lspJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      2,
			"method":  "textDocument/references",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": libURI},
				"position":     map[string]any{"line": 0, "character": 14},
				"context":      map[string]any{"includeDeclaration": true},
			},
		}),
		lspJSON(t, map[string]any{
			"jsonrpc": "2.0",
			"id":      3,
			"method":  "textDocument/rename",
			"params": map[string]any{
				"textDocument": map[string]any{"uri": libURI},
				"position":     map[string]any{"line": 0, "character": 14},
				"newName":      "assist",
			},
		}),
	)

	mainKey := normDocKey(pathFromURI(mainURI))
	var refInMain, editInMain bool
	for _, m := range msgs {
		if string(m.ID) == "2" {
			var locs []Location
			if err := json.Unmarshal(m.Result, &locs); err != nil {
				t.Fatal(err)
			}
			for _, l := range locs {
				if normDocKey(pathFromURI(l.URI)) == mainKey {
					refInMain = true
				}
			}
		}
		if string(m.ID) == "3" {
			if m.Error != nil {
				t.Fatalf("rename failed: %+v", m.Error)
			}
			var edit WorkspaceEdit
			if err := json.Unmarshal(m.Result, &edit); err != nil {
				t.Fatal(err)
			}
			for u, edits := range edit.Changes {
				if normDocKey(pathFromURI(u)) == mainKey && len(edits) >= 2 {
					editInMain = true
				}
			}
		}
	}
	if !refInMain {
		t.Fatalf("expected textDocument/references from lib.nf to find usages in unopened main.nf")
	}
	if !editInMain {
		t.Fatalf("expected textDocument/rename from lib.nf to include edits in unopened main.nf")
	}
}
