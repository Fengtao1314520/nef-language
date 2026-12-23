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

// protocol.go defines only the protocol types this slice needs (LSP 3.17). Writing the full
// schema would mean importing an external definition; like the compiler, this package depends
// on nothing, so the parts used are handwritten.
package ls

// Position is a line and column, both counted from 0, where the column counts UTF-16 units
// rather than bytes.
type Position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}

type Range struct {
	Start Position `json:"start"`
	End   Position `json:"end"`
}

// DiagnosticRelatedInformation is the LSP secondary position shown as an extra clue next to a
// diagnostic. Ownership errors use it for the handover site.
type DiagnosticRelatedInformation struct {
	Location Location `json:"location"`
	Message  string   `json:"message"`
}

// Diagnostic is one squiggle. Severity uses the protocol's own numbers: 1 is an error.
type Diagnostic struct {
	Range              Range                          `json:"range"`
	Severity           int                            `json:"severity,omitempty"`
	Message            string                         `json:"message"`
	Source             string                         `json:"source,omitempty"`
	RelatedInformation []DiagnosticRelatedInformation `json:"relatedInformation,omitempty"`
}

const (
	SeverityError   = 1
	SeverityWarning = 2
)

// The parameters of publishDiagnostics.
type diagParams struct {
	URI         string       `json:"uri"`
	Diagnostics []Diagnostic `json:"diagnostics"`
}

// The three things in the initialize reply: how documents sync, plus the server's name and
// version.
type serverInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`
}

type syncOptions struct {
	OpenClose bool `json:"openClose"`
	Change    int  `json:"change"`
}

type capabilities struct {
	TextDocumentSync syncOptions `json:"textDocumentSync"`
	// CompletionProvider and HoverProvider: the editor sends those two requests only when they
	// are declared.
	CompletionProvider *completionOptions `json:"completionProvider,omitempty"`
	HoverProvider      bool               `json:"hoverProvider,omitempty"`
	// DefinitionProvider: the editor sends "go to definition" (F12) only when this is declared.
	DefinitionProvider bool `json:"definitionProvider,omitempty"`
	// DocumentSymbolProvider and FoldingRangeProvider: the outline (Ctrl+Shift+O) and the fold
	// arrows in the gutter,
	// Declaring these is also what makes the editor send those two request kinds.
	DocumentSymbolProvider bool `json:"documentSymbolProvider,omitempty"`
	FoldingRangeProvider   bool `json:"foldingRangeProvider,omitempty"`
	// SemanticTokensProvider carries a legend: the editor maps indices in the reply to theme colours using it.
	// Only whole-document synchronisation is answered (full); there is no incremental support.
	SemanticTokensProvider *semanticTokensOptions `json:"semanticTokensProvider,omitempty"`
	// SignatureHelpProvider lists trigger keys: typing a left parenthesis or a comma asks "what goes in this slot?".
	SignatureHelpProvider *signatureHelpOptions `json:"signatureHelpProvider,omitempty"`
	// ReferencesProvider, RenameProvider and DocumentFormattingProvider: find-references
	// (Shift+F12), rename (F2) and format-document (Shift+Alt+F); the editor sends those requests
	// only once they are declared. Rename carries prepareProvider: the editor first asks whether
	// the name can be renamed and opens the input box only when it can.
	ReferencesProvider         bool           `json:"referencesProvider,omitempty"`
	RenameProvider             *renameOptions `json:"renameProvider,omitempty"`
	DocumentFormattingProvider bool           `json:"documentFormattingProvider,omitempty"`
	// WorkspaceSymbolProvider: find a symbol by name across the workspace (Ctrl+T). Only open documents are scanned.
	WorkspaceSymbolProvider bool `json:"workspaceSymbolProvider,omitempty"`
}

// SymbolInformation is one entry of a workspace/symbol reply: a name, its kind, and where it
// sits in which file.
type SymbolInformation struct {
	Name     string   `json:"name"`
	Kind     int      `json:"kind"`
	Location Location `json:"location"`
}

type workspaceSymbolParams struct {
	Query string `json:"query"`
}

// renameOptions declares the rename capability.
type renameOptions struct {
	PrepareProvider bool `json:"prepareProvider"`
}

// TextEdit is one edit replacing a range with new text.
type TextEdit struct {
	Range   Range  `json:"range"`
	NewText string `json:"newText"`
}

// WorkspaceEdit is one change across several files: keys are file URIs.
type WorkspaceEdit struct {
	Changes map[string][]TextEdit `json:"changes"`
}

// referenceParams are find-references parameters: the file and position under the cursor,
// plus whether the declaration itself counts.
type referenceParams struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Position Position `json:"position"`
	Context  struct {
		IncludeDeclaration bool `json:"includeDeclaration"`
	} `json:"context"`
}

// renameParams are rename parameters: the file and position under the cursor, plus the new
// name to change to.
type renameParams struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Position Position `json:"position"`
	NewName  string   `json:"newName"`
}

// formattingParams are format-document parameters: which file, plus the two indentation
// options.
type formattingParams struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Options FormattingOptions `json:"options"`
}

// semanticTokensOptions declares semantic highlighting. The legend must be complete already in
// initialize: every number sent later is read against this table, so reordering here means
// reordering what gets sent.
type semanticTokensOptions struct {
	Legend SemanticLegend `json:"legend"`
	Full   bool           `json:"full"`
}

// signatureHelpOptions declares parameter help; both trigger characters are tokens that appear
// at a call site.
type signatureHelpOptions struct {
	TriggerCharacters []string `json:"triggerCharacters,omitempty"`
}

// completionOptions declares the completion capability: `.` is a trigger character - after
// a dot the members must be listed immediately, because the editor's own "word boundary"
// judgement cannot be relied on (it misses Chinese names and numeric suffixes).
type completionOptions struct {
	TriggerCharacters []string `json:"triggerCharacters,omitempty"`
	ResolveProvider   bool     `json:"resolveProvider"`
}

// SemanticTokensResult is the whole-document semantic colouring reply: five numbers per token,
// each relative to the previous one.
type SemanticTokensResult struct {
	Data []int `json:"data"`
}

// CompletionItem is one completion entry. Kind uses the protocol's numbers: 2 method, 3
// function, 5 field, 6 variable, 7 class, 8 interface, 13 enum member, 14 keyword.
type CompletionItem struct {
	Label  string `json:"label"`
	Detail string `json:"detail,omitempty"`
	Kind   int    `json:"kind,omitempty"`
	// Documentation is the comment above the declaration being completed; the editor shows it on the right of the popup list.
	Documentation string `json:"documentation,omitempty"`
}

// markup is a formatted string: when kind is "markdown" the editor renders it as Markdown.
type markup struct {
	Kind  string `json:"kind"`
	Value string `json:"value"`
}

// HoverResult is the reply for the popup shown when the mouse rests on a name.
type HoverResult struct {
	Contents markup `json:"contents"`
}

// positionParams is the parameter shape shared by completion and hover: which file, and
// where the cursor is.
type positionParams struct {
	TextDocument struct {
		URI string `json:"uri"`
	} `json:"textDocument"`
	Position Position `json:"position"`
}

type initResult struct {
	Capabilities capabilities `json:"capabilities"`
	ServerInfo   serverInfo   `json:"serverInfo"`
}

// Document sync takes the full-text option (change=1 in the protocol): the editor pushes
// the whole text on every edit. Incremental merging would need a line/column buffer editor, and
// that cost is not worth paying for a program of a few dozen lines.
const syncFull = 1
