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
	"os"
	"runtime/debug"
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
	s := &server{conn: NewConn(r, w), docs: map[string]string{}, checked: map[string][]string{}}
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
	// docs holds the texts of the files currently open in the editor: keys are slash paths, values the full text.
	// The current file is not read from disk - the disk copy may be an older saved version.
	docs map[string]string
	// checked records the files read in along with each check, so closing a tab can clear their diagnostics too.
	checked map[string][]string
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
	case "initialized", "textDocument/didSave", "workspace/didChangeConfiguration":
		// Nothing to do: this version has no indexing or background warm-up; a change simply recomputes.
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
		s.docs[p.TextDocument.URI] = p.TextDocument.Text
		s.publish(pathFromURI(p.TextDocument.URI), p.TextDocument.Text)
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
		text := p.ContentChanges[len(p.ContentChanges)-1].Text
		s.docs[p.TextDocument.URI] = text
		s.publish(pathFromURI(p.TextDocument.URI), text)
	case "textDocument/didClose":
		var p closeParams
		if json.Unmarshal(m.Params, &p) != nil {
			s.badParams(m)
			return false
		}
		uri := p.TextDocument.URI
		delete(s.docs, uri)
		s.publishTo(uri, []Diagnostic{})
		for _, other := range s.checked[uri] {
			if other == uri {
				continue // the previous line just cleared this file
			}
			if _, stillOpen := s.docs[other]; !stillOpen {
				s.publishTo(other, []Diagnostic{})
			}
		}
		delete(s.checked, uri)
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
		s.conn.Reply(m.ID, References(pathFromURI(p.TextDocument.URI), text, p.Position, p.Context.IncludeDeclaration))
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
		edit, msg := Rename(pathFromURI(p.TextDocument.URI), text, p.Position, p.NewName)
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

// workspaceSymbol finds a symbol by name in open documents (Ctrl+T). There is no whole-disk index:
// workspaceSymbol finds symbols by name among the open documents (Ctrl+T). There is no
// whole-workspace index: files the editor has not opened are not in s.docs. Each file reuses the
// outline algorithm so both views show the same shape; an empty query lists everything, capped
// at 100 entries.
func (s *server) workspaceSymbol(m request) {
	var p workspaceSymbolParams
	if json.Unmarshal(m.Params, &p) != nil {
		s.badParams(m)
		return
	}
	q := strings.ToLower(p.Query)
	out := []SymbolInformation{}
	for uri, text := range s.docs {
		for _, sym := range Outline(pathFromURI(uri), text) {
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

type closeParams struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
}
