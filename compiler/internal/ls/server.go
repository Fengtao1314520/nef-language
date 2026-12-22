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

// server.go is the loop: read one message, answer what needs answering, push diagnostics
// when they changed, until the editor says exit or closes that end (`nf lsp`).
// Only the methods this slice uses are handled: an unrecognised request gets JSON-RPC -32601,
// an unrecognised notification is dropped outright. Editors send a long list of methods this
// server does not have (code actions, code lenses, drag and drop), and one "no such method"
// reply is better than killing the conversation.
package ls

import (
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"strings"
)

// serverVersion is the version reported in the initialize reply. The compiler injects it at
// start-up through SetVersion; tests that do not inject keep "dev". The ls package cannot import
// cmd/nf back, so this one global is the wiring.
var serverVersion = "dev"

// SetVersion sets the version reported by initialize. Called once at start-up.
func SetVersion(v string) { serverVersion = v }

// Serve reads messages from r and writes replies to w, returning when exit arrives or r
// reaches its end.
func Serve(r io.Reader, w io.Writer) error {
	s := &server{
		conn:      NewConn(r, w),
		docs:      map[string]string{},
		openByKey: map[string]string{},
		checked:   map[string][]string{},
		deps:      map[string]map[string]struct{}{},
		revDeps:   map[string]map[string]struct{}{},
	}
	for {
		body, err := s.conn.Read()
		if err != nil {
			if isEOF(err) {
				return nil
			}
			return err
		}
		var m request
		if err := json.Unmarshal(body, &m); err != nil {
			// The message is not even JSON: reply with a JSON-RPC parse error; when the id is
			// unknown, write null. Previously this just continued, and the editor assumed the
			// request was lost with no clue to go on.
			s.conn.ReplyError(json.RawMessage("null"), ErrParseError,
				"the message is not a valid JSON-RPC request: "+err.Error())
			continue
		}
		if s.handle(m) {
			return nil
		}
	}
}

type request struct {
	ID     json.RawMessage `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
}

type server struct {
	conn *Conn
	// docs: raw LSP URI -> current unsaved text in editor.
	docs map[string]string
	// openByKey: normDocKey(pathFromURI(uri)) -> raw LSP URI (for reverse lookup during propagation).
	openByKey map[string]string
	// checked: entry raw URI -> involved file raw URIs from the last check pass.
	checked map[string][]string
	// deps: importer normDocKey -> set of imported normDocKeys (direct and transitive).
	deps map[string]map[string]struct{}
	// revDeps: imported normDocKey -> set of open importer normDocKeys.
	revDeps map[string]map[string]struct{}
	// roots: workspace root directories reported by initialize (slash paths).
	roots []string
}

// handle returns true to say this conversation is over (exit). Every message is wrapped in
// a recover: when a half-written program hits a position the checker cannot compute, the
// collapsing stack must not kill the conversation - an editor that stops showing squiggles is
// far worse than one extra error message.
func (s *server) handle(m request) (stop bool) {
	defer func() {
		if r := recover(); r != nil {
			// Standard output carries protocol frames; not a single byte may go there. Logs go to standard error only.
			fmt.Fprintf(os.Stderr, "nf LSP panicked while handling %s: %v\n%s\n", m.Method, r, debug.Stack())
			if m.ID != nil {
				s.conn.ReplyError(m.ID, ErrInternal, "nf server hit an unexpected error while handling this request: "+fmt.Sprint(r))
			}
		}
	}()

	switch m.Method {
	case "initialize":
		var ip initParams
		if json.Unmarshal(m.Params, &ip) == nil {
			seenRoot := map[string]bool{}
			addRoot := func(uri string) {
				if uri == "" {
					return
				}
				p := pathFromURI(uri)
				k := normDocKey(p)
				if !seenRoot[k] {
					seenRoot[k] = true
					s.roots = append(s.roots, p)
				}
			}
			for _, wf := range ip.WorkspaceFolders {
				addRoot(wf.URI)
			}
			if len(s.roots) == 0 && ip.RootURI != "" {
				addRoot(ip.RootURI)
			}
			if len(s.roots) == 0 && ip.RootPath != "" {
				p := filepath.ToSlash(filepath.Clean(ip.RootPath))
				s.roots = append(s.roots, p)
			}
		}
		s.conn.Reply(m.ID, initResult{
			Capabilities: capabilities{
				TextDocumentSync:           syncOptions{OpenClose: true, Change: syncFull},
				CompletionProvider:         &completionOptions{TriggerCharacters: []string{"."}},
				HoverProvider:              true,
				DefinitionProvider:         true,
				DocumentSymbolProvider:     true,
				FoldingRangeProvider:       true,
				SemanticTokensProvider:     &semanticTokensOptions{Legend: semanticLegend(), Full: true},
				SignatureHelpProvider:      &signatureHelpOptions{TriggerCharacters: []string{"(", ","}},
				ReferencesProvider:         true,
				RenameProvider:             &renameOptions{PrepareProvider: true},
				DocumentFormattingProvider: true,
				WorkspaceSymbolProvider:    true,
			},
			ServerInfo: serverInfo{Name: "nf", Version: serverVersion},
		})
	case "initialized", "workspace/didChangeConfiguration":
		// Nothing to do: configuration changes do not alter front-end rules.
	case "textDocument/didSave":
		var p saveParams
		if json.Unmarshal(m.Params, &p) != nil {
			return false
		}
		uri := p.TextDocument.URI
		if p.Text != nil {
			s.docs[uri] = *p.Text
			s.openByKey[normDocKey(pathFromURI(uri))] = uri
		}
		if _, ok := s.docs[uri]; ok {
			s.publishWithDependents(uri)
		}
	case "shutdown":
		s.conn.Reply(m.ID, nil)
	case "exit":
		return true
	case "textDocument/didOpen":
		var p openParams
		if json.Unmarshal(m.Params, &p) != nil {
			s.badParams(m)
			return false
		}
		uri := p.TextDocument.URI
		s.docs[uri] = p.TextDocument.Text
		s.openByKey[normDocKey(pathFromURI(uri))] = uri
		s.publishWithDependents(uri)
	case "textDocument/didChange":
		var p changeParams
		if json.Unmarshal(m.Params, &p) != nil {
			s.badParams(m)
			return false
		}
		if len(p.ContentChanges) == 0 {
			return false
		}
		// Synchronisation is declared as full text in initialize (change=1), so the last message holds the new full text.
		uri := p.TextDocument.URI
		text := p.ContentChanges[len(p.ContentChanges)-1].Text
		s.docs[uri] = text
		s.openByKey[normDocKey(pathFromURI(uri))] = uri
		s.publishWithDependents(uri)
	case "textDocument/didClose":
		var p closeParams
		if json.Unmarshal(m.Params, &p) != nil {
			s.badParams(m)
			return false
		}
		uri := p.TextDocument.URI
		key := normDocKey(pathFromURI(uri))
		delete(s.docs, uri)
		delete(s.openByKey, key)
		s.removeDeps(key)
		s.publishTo(uri, []Diagnostic{})
		for _, other := range s.checked[uri] {
			if other == uri {
				continue
			}
			otherKey := normDocKey(pathFromURI(other))
			if _, stillOpen := s.openByKey[otherKey]; stillOpen {
				continue
			}
			if len(s.revDeps[otherKey]) == 0 {
				s.publishTo(other, []Diagnostic{})
			}
		}
		delete(s.checked, uri)
		if len(s.revDeps[key]) > 0 {
			s.refreshDependents(key)
		}
	case "textDocument/completion":
		var p positionParams
		if json.Unmarshal(m.Params, &p) != nil {
			s.badParams(m)
			return false
		}
		text, ok := s.docs[p.TextDocument.URI]
		if !ok {
			s.conn.Reply(m.ID, []CompletionItem{})
			return false
		}
		items := Completion(pathFromURI(p.TextDocument.URI), text, p.Position)
		if items == nil {
			items = []CompletionItem{}
		}
		s.conn.Reply(m.ID, items)
	case "textDocument/hover":
		var p positionParams
		if json.Unmarshal(m.Params, &p) != nil {
			s.badParams(m)
			return false
		}
		text, ok := s.docs[p.TextDocument.URI]
		if !ok {
			s.conn.Reply(m.ID, nil)
			return false
		}
		s.conn.Reply(m.ID, Hover(pathFromURI(p.TextDocument.URI), text, p.Position))
	case "textDocument/definition":
		var p positionParams
		if json.Unmarshal(m.Params, &p) != nil {
			s.badParams(m)
			return false
		}
		text, ok := s.docs[p.TextDocument.URI]
		if !ok {
			s.conn.Reply(m.ID, nil)
			return false
		}
		locs := Definition(pathFromURI(p.TextDocument.URI), text, p.Position)
		if len(locs) == 0 {
			// Return null when nothing is recognised: an empty array would make the editor say "no definition found" instead of staying quiet.
			s.conn.Reply(m.ID, nil)
			return false
		}
		s.conn.Reply(m.ID, locs)
	case "textDocument/documentSymbol":
		path, text, _, ok := s.docOf(m)
		if !ok {
			s.conn.Reply(m.ID, []DocumentSymbol{})
			return false
		}
		syms := Outline(path, text)
		if syms == nil {
			syms = []DocumentSymbol{}
		}
		s.conn.Reply(m.ID, syms)
	case "textDocument/foldingRange":
		path, text, _, ok := s.docOf(m)
		if !ok {
			s.conn.Reply(m.ID, []FoldingRange{})
			return false
		}
		ranges := FoldingRanges(path, text)
		if ranges == nil {
			ranges = []FoldingRange{}
		}
		s.conn.Reply(m.ID, ranges)
	case "textDocument/semanticTokens/full":
		path, text, _, ok := s.docOf(m)
		if !ok {
			s.conn.Reply(m.ID, SemanticTokensResult{Data: []int{}})
			return false
		}
		data := SemanticTokens(path, text)
		if data == nil {
			data = []int{}
		}
		s.conn.Reply(m.ID, SemanticTokensResult{Data: data})
	case "textDocument/signatureHelp":
		var p positionParams
		if json.Unmarshal(m.Params, &p) != nil {
			s.badParams(m)
			return false
		}
		text, ok := s.docs[p.TextDocument.URI]
		if !ok {
			s.conn.Reply(m.ID, nil)
			return false
		}
		s.conn.Reply(m.ID, SignatureHelpInfo(pathFromURI(p.TextDocument.URI), text, p.Position))
	case "textDocument/references":
		var p referenceParams
		if json.Unmarshal(m.Params, &p) != nil {
			s.badParams(m)
			return false
		}
		text, ok := s.docs[p.TextDocument.URI]
		if !ok {
			s.conn.Reply(m.ID, nil)
			return false
		}
		s.conn.Reply(m.ID, referencesWithWorkspace(pathFromURI(p.TextDocument.URI), text, p.Position, p.Context.IncludeDeclaration, s.buildOverlay(), s.workspaceFiles()))
	case "textDocument/prepareRename":
		path, text, _, ok := s.docOf(m)
		if !ok {
			s.conn.Reply(m.ID, nil)
			return false
		}
		var p positionParams
		json.Unmarshal(m.Params, &p)
		s.conn.Reply(m.ID, PrepareRename(path, text, p.Position))
	case "textDocument/rename":
		var p renameParams
		if json.Unmarshal(m.Params, &p) != nil {
			s.badParams(m)
			return false
		}
		text, ok := s.docs[p.TextDocument.URI]
		if !ok {
			s.conn.ReplyError(m.ID, ErrRequestFailed, "document is not open")
			return false
		}
		edit, msg := renameWithWorkspace(pathFromURI(p.TextDocument.URI), text, p.Position, p.NewName, s.buildOverlay(), s.workspaceFiles())
		if msg != "" {
			s.conn.ReplyError(m.ID, ErrRequestFailed, msg)
			return false
		}
		s.conn.Reply(m.ID, edit)
	case "textDocument/formatting":
		var p formattingParams
		if json.Unmarshal(m.Params, &p) != nil {
			s.badParams(m)
			return false
		}
		text, ok := s.docs[p.TextDocument.URI]
		if !ok {
			s.conn.Reply(m.ID, []TextEdit{})
			return false
		}
		edits := Formatting(pathFromURI(p.TextDocument.URI), text, p.Options)
		if edits == nil {
			edits = []TextEdit{}
		}
		s.conn.Reply(m.ID, edits)
	case "workspace/symbol":
		s.workspaceSymbol(m)
	default:
		if m.ID != nil {
			s.conn.ReplyError(m.ID, ErrMethodNotFound, "nf server has no method: "+m.Method)
		}
	}
	return false
}

// workspaceSymbol finds symbols by name across open documents and workspace .nf files (Ctrl+T),
// capped at 100 entries. Open unsaved documents override disk copies.
func (s *server) workspaceSymbol(m request) {
	var p workspaceSymbolParams
	if json.Unmarshal(m.Params, &p) != nil {
		s.badParams(m)
		return
	}
	q := strings.ToLower(p.Query)
	files := s.workspaceFiles()
	paths := make([]string, 0, len(files))
	for pth := range files {
		paths = append(paths, pth)
	}
	sort.Strings(paths)
	out := []SymbolInformation{}
	for _, pth := range paths {
		text := files[pth]
		uri := uriFromPath(pth)
		if openURI, ok := s.openByKey[normDocKey(pth)]; ok {
			uri = openURI
		}
		for _, sym := range Outline(pth, text) {
			if q != "" && !strings.Contains(strings.ToLower(sym.Name), q) {
				continue
			}
			out = append(out, SymbolInformation{
				Name: sym.Name, Kind: sym.Kind,
				Location: Location{URI: uri, Range: sym.SelectionRange},
			})
			if len(out) >= 100 {
				s.conn.Reply(m.ID, out)
				return
			}
		}
	}
	s.conn.Reply(m.ID, out)
}

// workspaceFiles returns a map of slash path -> source text covering all .nf files under
// workspace roots (falling back to directories of open files if initialize provided no root),
// with open editor buffers overriding disk copies.
func (s *server) workspaceFiles() map[string]string {
	out := map[string]string{}
	seenKey := map[string]bool{}
	roots := s.roots
	if len(roots) == 0 {
		dirSet := map[string]bool{}
		for uri := range s.docs {
			dir := filepath.ToSlash(filepath.Dir(pathFromURI(uri)))
			dk := normDocKey(dir)
			if !dirSet[dk] {
				dirSet[dk] = true
				roots = append(roots, dir)
			}
		}
	}
	const maxWorkspaceFiles = 500
	for _, root := range roots {
		if len(out) >= maxWorkspaceFiles {
			break
		}
		_ = filepath.WalkDir(filepath.FromSlash(root), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				name := d.Name()
				if strings.HasPrefix(name, ".") || name == "node_modules" || name == "release" {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(strings.ToLower(d.Name()), ".nf") {
				return nil
			}
			if len(out) >= maxWorkspaceFiles {
				return fs.SkipAll
			}
			sp := filepath.ToSlash(p)
			k := normDocKey(sp)
			if seenKey[k] {
				return nil
			}
			if raw, rerr := os.ReadFile(p); rerr == nil {
				seenKey[k] = true
				out[sp] = string(raw)
			}
			return nil
		})
	}
	for uri, text := range s.docs {
		sp := pathFromURI(uri)
		k := normDocKey(sp)
		for existing := range out {
			if normDocKey(existing) == k && existing != sp {
				delete(out, existing)
				break
			}
		}
		out[sp] = text
	}
	return out
}

func (s *server) buildOverlay() sourceOverlay {
	ov := make(sourceOverlay, len(s.docs))
	for uri, text := range s.docs {
		ov[normDocKey(pathFromURI(uri))] = text
	}
	return ov
}

func (s *server) updateDeps(importerKey string, newDeps map[string]struct{}) {
	for target := range s.deps[importerKey] {
		if _, keep := newDeps[target]; !keep {
			delete(s.revDeps[target], importerKey)
			if len(s.revDeps[target]) == 0 {
				delete(s.revDeps, target)
			}
		}
	}
	clean := make(map[string]struct{}, len(newDeps))
	for target := range newDeps {
		if target == importerKey {
			continue
		}
		clean[target] = struct{}{}
		if s.revDeps[target] == nil {
			s.revDeps[target] = map[string]struct{}{}
		}
		s.revDeps[target][importerKey] = struct{}{}
	}
	s.deps[importerKey] = clean
}

func (s *server) removeDeps(importerKey string) {
	for target := range s.deps[importerKey] {
		delete(s.revDeps[target], importerKey)
		if len(s.revDeps[target]) == 0 {
			delete(s.revDeps, target)
		}
	}
	delete(s.deps, importerKey)
}

func (s *server) publishOne(uri string) {
	text, ok := s.docs[uri]
	if !ok {
		return
	}
	entryPath := pathFromURI(uri)
	entryKey := normDocKey(entryPath)
	diags, imported, early := diagnosticsWithOverlay(entryPath, text, s.buildOverlay())
	if !early {
		s.updateDeps(entryKey, imported)
	}

	involvedSet := map[string]struct{}{uri: {}}
	entryList := diags[entryPath]
	if entryList == nil {
		entryList = []Diagnostic{}
	}
	s.publishTo(uri, entryList)

	for file, list := range diags {
		otherURI := uriFromPath(file)
		otherKey := normDocKey(file)
		if otherKey == entryKey {
			continue
		}
		involvedSet[otherURI] = struct{}{}
		if _, isOpen := s.openByKey[otherKey]; isOpen {
			continue
		}
		if list == nil {
			list = []Diagnostic{}
		}
		s.publishTo(otherURI, list)
	}

	for _, oldURI := range s.checked[uri] {
		if _, stillInvolved := involvedSet[oldURI]; stillInvolved {
			continue
		}
		oldKey := normDocKey(pathFromURI(oldURI))
		if _, isOpen := s.openByKey[oldKey]; isOpen {
			continue
		}
		if len(s.revDeps[oldKey]) == 0 {
			s.publishTo(oldURI, []Diagnostic{})
		}
	}

	involved := make([]string, 0, len(involvedSet))
	for u := range involvedSet {
		involved = append(involved, u)
	}
	sort.Strings(involved)
	s.checked[uri] = involved
}

func (s *server) publishWithDependents(uri string) {
	s.publishOne(uri)
	startKey := normDocKey(pathFromURI(uri))
	s.refreshDependents(startKey)
}

func (s *server) refreshDependents(startKey string) {
	visited := map[string]bool{startKey: true}
	queue := []string{startKey}
	var targets []string

	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		importers := s.revDeps[cur]
		keys := make([]string, 0, len(importers))
		for k := range importers {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, impKey := range keys {
			if visited[impKey] {
				continue
			}
			visited[impKey] = true
			if impURI, ok := s.openByKey[impKey]; ok {
				targets = append(targets, impURI)
			}
			queue = append(queue, impKey)
		}
	}

	for _, impURI := range targets {
		s.publishOne(impURI)
	}
}

func (s *server) badParams(m request) {
	if m.ID != nil {
		s.conn.ReplyError(m.ID, ErrInvalidParams, "cannot read parameters for "+m.Method)
	}
}

// docOf returns which file a request is about and the current text the editor holds for it. A
// tab that was never opened has no current text: like completion and hover, answer "nothing"
// rather than reading the file from disk, which may be the version from the last save.
func (s *server) docOf(m request) (string, string, string, bool) {
	var p positionParams
	if json.Unmarshal(m.Params, &p) != nil {
		s.badParams(m)
		return "", "", "", false
	}
	uri := p.TextDocument.URI
	text, ok := s.docs[uri]
	if !ok {
		return "", "", uri, false
	}
	return pathFromURI(uri), text, uri, true
}

// publish runs the front end and pushes each file's squiggles to that file's own URI. On
// the way it records which files were involved, so closing a tab knows which entries to clear.
func (s *server) publish(path, text string) {
	diags := Diagnostics(path, text)
	var involved []string
	for file, list := range diags {
		uri := uriFromPath(file)
		if list == nil {
			list = []Diagnostic{}
		}
		s.publishTo(uri, list)
		involved = append(involved, uri)
	}
	s.checked[uriFromPath(path)] = involved
}

func (s *server) publishTo(uri string, list []Diagnostic) {
	s.conn.Notify("textDocument/publishDiagnostics", diagParams{URI: uri, Diagnostics: list})
}

type openParams struct {
	TextDocument struct {
		URI  string `json:"uri"`
		Text string `json:"text"`
	} `json:"textDocument"`
}

type changeParams struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	ContentChanges []struct {
		Text string `json:"text"`
	} `json:"contentChanges"`
}

type initParams struct {
	RootURI          string `json:"rootUri"`
	RootPath         string `json:"rootPath"`
	WorkspaceFolders []struct {
		URI string `json:"uri"`
	} `json:"workspaceFolders"`
}

type saveParams struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Text *string `json:"text,omitempty"`
}

type closeParams struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
}
