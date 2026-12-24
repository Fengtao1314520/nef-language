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

// complete.go covers the two things an editor asks for: what can be completed after a name
// being typed, and what the mouse sees when it rests on a name. One rule: this file does not
// recompute language rules. Every name it can offer is asked of internal/check - which members
// a container or a piece of text has is written in the stdMember and stdFuncs tables, and
// hand-written classes, enums and packages are read from the tables the checking pass returns
// (Facts.Sigs, Facts.Declared, Facts.Fields, Facts.Packages). Completion and squiggles
// therefore read the same check results, so completion can never offer a name that fails to
// compile. One case cannot be avoided: the line under the cursor is half-written, and handing
// `page.` straight to the checker makes the parser treat it as incomplete. So a placeholder name
// is inserted at the cursor and the front end runs again - inserted AFTER the cursor, none of
// the names before it change line or column, and the checker has to reach the left side of the
// dot in order to type it. The placeholder exists only for this one round trip; the text the
// editor sees is always the original.
package ls

import (
	"sort"
	"strings"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/lexer"
)

// probe is the placeholder name inserted at the cursor. No name in the language looks like
// this, so a name collision needs no handling.
const probe = "nfEditorProbe"

// The icon shown to the right of a completion entry, using the CompletionItemKind numbers
// from the protocol.
const (
	kindMethod = 2
	kindFunc   = 3
	kindField  = 5
	kindVar    = 6
	kindClass  = 7
	kindIface  = 8
	kindModule = 9
	kindEnum   = 13
	kindKeyw   = 14
)

// Completion returns everything that can be completed at the cursor position. Filtering
// against what has already been typed does not happen here: the editor filters by prefix
// itself, and one less filter is one less way to disagree with the editor.
func Completion(path, text string, at Position) []CompletionItem {
	edge, ok := edgeOf(text, at)
	if !ok {
		return nil
	}
	if edge.dot >= 0 {
		return memberCompletion(path, text, at, edge)
	}
	return nameCompletion(path, text, at)
}

// hoverEdge is the position of the name under the cursor plus the dot before it (-1 when
// there is no dot).
type hoverEdge struct {
	// word is the start of the whole name under the cursor (0-based byte offset).
	word int
	// dot is the byte offset of the dot immediately before that name, or -1 if there is none.
	dot int
	// recv is the name before the dot (in `wt.begin_run(`, hovering `begin_run` gives recv `wt`).
	recv string
	// recvCol is recv's byte offset within the line (0-based): it is used to look up the type in this pass's fact table.
	recvCol int
}

// edgeOf finds the context of the cursor position. An out-of-range line number returns a
// false ok.
func edgeOf(text string, at Position) (hoverEdge, bool) {
	lines := splitLines(text)
	if at.Line < 0 || at.Line >= len(lines) {
		return hoverEdge{}, false
	}
	line := lines[at.Line]
	col := byteColOf(line, at.Character)
	if col > len(line) {
		col = len(line)
	}
	from := col
	for from > 0 && isNameByte(line[from-1]) {
		from--
	}
	e := hoverEdge{word: from, dot: -1}
	if from > 0 && line[from-1] == '.' {
		e.dot = from - 1
		end := e.dot
		start := end
		for start > 0 && isNameByte(line[start-1]) {
			start--
		}
		e.recv = line[start:end]
		e.recvCol = start
	}
	return e, true
}

// memberCompletion completes what follows a dot.
func memberCompletion(path, text string, at Position, e hoverEdge) []CompletionItem {
	if e.recv == "" {
		return nil
	}
	patched := insertAtLine(text, at.Line, byteColOf(lineOf(text, at.Line), at.Character), probe)
	prog, facts := inspect(path, patched)
	if facts == nil {
		return nil
	}
	var list []check.Member
	kind := kindMethod
	prefix := "" // key prefix for the action's definition node in the table; built-ins have no definition node
	shape := check.Type{}
	if root, isPkg := check.ReceiverIsPackage(path, e.recv, facts); isPkg {
		kind = kindFunc
		prefix = root + "/"
		list = check.PackageMembers(root, facts)
	} else {
		shape = receiverType(facts, at.Line+1, e.recvCol+1, e.recv)
		if check.IsGroup(e.recv) {
			kind = kindFunc
		} else {
			prefix = shape.Name + "."
		}
		if shape.Kind == check.Enum || shape.Kind == check.TaggedEnum {
			kind = kindEnum
		}
		list = check.MembersOn(e.recv, shape, facts)
	}
	out := make([]CompletionItem, 0, len(list))
	for _, m := range list {
		k := kind
		if m.Field && kind != kindEnum {
			k = kindField
		}
		doc := ""
		if fn := facts.Funcs[prefix+m.Name]; fn != nil {
			doc = docFor(prog, path, text, fn) // use the editor's text: the placeholder sits at the cursor, the declaration above it, line and column unchanged
		} else if m.Doc != nil {
			// An exported package member: its comment is above the declaration in the package file, and the node comes from the check table.
			doc = docFor(prog, path, text, m.Doc)
		} else {
			// A built-in has no definition node: its English description and example live in the check doc table.
			doc = renderDoc(check.StdDocFor(e.recv, shape, m.Name))
		}
		out = append(out, CompletionItem{Label: m.Name, Detail: m.Detail, Kind: k, Documentation: doc})
	}
	return out
}

// nameCompletion completes a name that is not fully typed yet: names written in this file,
// names imported, type names known to this pass, standard-library group names, plus keywords
// and built-in names.
func nameCompletion(path, text string, at Position) []CompletionItem {
	prog, facts := inspect(path, text)
	byName := map[string]CompletionItem{}
	add := func(name, detail string, kind int, doc ...string) {
		if name == "" {
			return
		}
		old, seen := byName[name]
		if seen && (old.Detail != "" || detail == "") {
			return // an item with documentation already exists; a later empty one must not replace it
		}
		extra := ""
		if len(doc) > 0 {
			extra = doc[0]
		}
		byName[name] = CompletionItem{Label: name, Detail: detail, Kind: kind, Documentation: extra}
	}
	for _, it := range callParamCompletions(path, text, at) {
		add(it.Label, it.Detail, it.Kind, it.Documentation)
	}
	if facts != nil {
		// Register the three sourced categories first: imported names (with their source file), signatures of functions and methods, and known type names.
		for key, nm := range facts.Imported {
			file, local, ok := splitNameKey(key)
			if !ok || file != path {
				continue
			}
			add(local, importedDetail(nm, facts), importedKind(nm.Kind), docFor(prog, path, text, nm.Decl))
		}
		// A package alias (the `tr` in `import tr from "libs/web_test"`): neither a function nor a type,
		// so the right-hand column shows the path written in that import. Do not put the loader-computed absolute path there -
		// packages in tests live in temporary directories and the absolute path is too long for one line.
		for pkgName, impPath := range importPaths(prog, path) {
			add(pkgName, "package "+impPath, kindModule)
		}
		for key, sg := range facts.Sigs {
			if _, isInstance := facts.InstFuncs[key]; isInstance {
				// Generated instances are not listed separately: the name column shows the template's signature
				// (`twice(v: Element): Element`), and the type argument is decided by each call site.
				// An instance is not listed on its own: the name column carries the template's
				// signature (twice(v: Element): Element); which argument applies is this call's
				// business.
				continue
			}
			kind := kindFunc
			if sg.Method {
				kind = kindMethod
			}
			doc := ""
			if fn := facts.Funcs[key]; fn != nil {
				doc = docFor(prog, path, text, fn)
			}
			add(check.SealedName(key), facts.Signature(key), kind, doc)
		}
		for key, d := range facts.Declared {
			name := check.SealedName(key)
			add(name, check.Declaration(name, d), importedKindOfDeclared(d.Kind), docFor(prog, path, text, declNode(prog, name)))
		}
		// Only then add names seen in this file: they match what has been typed, but carry a type and no source.
		// Package items and items in other files can only be referenced through imports, so no prefiltering for the checker here -
		// if a completed name cannot be resolved, the diagnostics will say so at once.
		for _, tok := range nameTokens(text) {
			d := ""
			if b, ok := bindAt(facts, tok.Line, tok.Col); ok {
				d = bindLine(tok.Text, b)
			}
			add(tok.Text, d, kindVar)
		}
	}
	// Register group names first: they are also in `lexer.Reserved`, and registering them later would leave only "built-in name" in the detail column,
	// while "this is a standard-library group" is more useful than "this is a built-in name".
	for _, g := range check.GroupNames() {
		add(g, "standard library group", kindModule)
	}
	for name := range lexer.Keywords {
		add(name, "keyword", kindKeyw)
	}
	for name := range lexer.Reserved {
		add(name, "built-in name", kindKeyw)
	}
	out := make([]CompletionItem, 0, len(byName))
	for _, it := range byName {
		out = append(out, it)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out
}

// callParamCompletions returns named-argument completion candidates (`param: `) when the cursor
// sits at the start of an argument inside a function, method, or `new C(...)` call.
func callParamCompletions(path, text string, at Position) []CompletionItem {
	src := newChecked(path, text)
	if src.facts == nil {
		return nil
	}
	ctx, ok := src.callContext(at)
	if !ok || !ctx.atArgStart || ctx.activeName != "" {
		return nil
	}
	_, params := src.calleeSignature(ctx.open)
	if len(params) == 0 && ctx.open >= 2 && src.toks[ctx.open-1].Kind == lexer.Name &&
		src.toks[ctx.open-2].Kind == lexer.Name && src.toks[ctx.open-2].Text == "new" {
		typeName := src.toks[ctx.open-1].Text
		for key, fields := range src.facts.Fields {
			if check.SealedName(key) == typeName {
				for _, fl := range fields {
					params = append(params, fl.Name+": "+fl.Typ.String())
				}
				break
			}
		}
	}
	var out []CompletionItem
	for i, p := range params {
		if i < ctx.posCount {
			continue
		}
		nm := paramNameOfLabel(p)
		if nm == "" || ctx.usedNamed[nm] {
			continue
		}
		out = append(out, CompletionItem{
			Label:  nm + ": ",
			Detail: p,
			Kind:   kindField,
		})
	}
	return out
}

// Hover returns the sentence shown at the cursor position. When nothing is recognised it
// returns nil: showing nothing is better than showing a sentence misread from somewhere else.
func Hover(path, text string, at Position) *HoverResult {
	e, ok := edgeOf(text, at)
	if !ok {
		return nil
	}
	lines := splitLines(text)
	line := lines[at.Line]
	col := byteColOf(line, at.Character)
	to := col
	for to < len(line) && isNameByte(line[to]) {
		to++
	}
	name := line[e.word:to]
	if name == "" {
		return nil
	}
	prog, facts := inspect(path, text)
	if facts == nil {
		return nil
	}
	ln, bc := at.Line+1, e.word+1
	// The type of the expression before the dot: members on a runtime type descriptor (`xs.add(3)`) need it to resolve the element type,
	// otherwise the signature can only say `list.add(value: T)`.
	var recvT check.Type
	if e.dot >= 0 && e.recv != "" {
		recvT = receiverType(facts, ln, e.recvCol+1, e.recv)
	}
	doc := func(node any) string { return docFor(prog, path, text, node) }
	// The name after the dot: the checker's member resolution already knows which type, group or package it belongs to,
	// so hover appends that sentence after the signature. No suffix when the cursor is not after a dot - `twice(3)` has no owner.
	owner := ""
	if e.dot >= 0 {
		owner = memberOwner(facts, ln, bc)
	}
	if sig, node, extraDoc := callHover(facts, recvT, ln, bc, name); sig != "" {
		return markHover(withOwner(sig, owner), joinHoverDocs(doc(node), extraDoc))
	}
	if e.dot >= 0 {
		if sig, node, extraDoc := memberHover(path, facts, ln, e.recvCol+1, e.recv, name); sig != "" {
			return markHover(withOwner(sig, owner), joinHoverDocs(doc(node), extraDoc))
		}
	}
	if b, ok := bindAt(facts, ln, bc); ok {
		return markHover(bindLine(name, b), doc(b.Decl))
	}
	if sig, node, extraDoc := funcHoverWithNote(prog, facts, path, ln, bc, name); sig != "" {
		return markHover(sig, joinHoverDocs(doc(node), extraDoc))
	}
	for key, d := range facts.Declared {
		if check.SealedName(key) == name {
			return markHover(facts.DeclaredHover(key, d), doc(declNode(prog, name)))
		}
	}
	for key, nm := range facts.Imported {
		if file, local, isOk := splitNameKey(key); isOk && local == name && file == path {
			return markHover(importedDetail(nm, facts), doc(nm.Decl))
		}
	}
	if check.IsGroup(name) {
		sig, body := groupHover(name)
		return markHover(sig, body)
	}
	return nil
}

// groupHover answers the two lines shown when the mouse rests on a standard-library group
// name: the group itself plus the signatures of the actions under it. A group name is not a
// declaration - the language has no line that writes it, so no signature can be assembled;
// listing what it contains is the useful answer.
func groupHover(name string) (string, string) {
	var parts []string
	for _, m := range check.MembersOn(name, check.Type{}, nil) {
		parts = append(parts, "`"+name+"."+m.Detail+"`")
	}
	zh, en := check.GroupDoc(name)
	var body []string
	if zh != "" {
		body = append(body, zh)
	}
	if en != "" {
		body = append(body, en)
	}
	if len(parts) > 0 {
		body = append(body, "Members: "+strings.Join(parts, ", "))
	}
	if len(body) == 0 {
		return name, ""
	}
	return name, strings.Join(body, "\n\n")
}

// importPaths returns every whole-module import in this file: the alias -> the path as
// written. The completion column "package ..." needs it, because the package root the checker
// records is the absolute path computed while loading, which is far too long for one line of
// screen.
func importPaths(prog *check.Program, path string) map[string]string {
	out := map[string]string{}
	if prog == nil {
		return out
	}
	for _, f := range prog.Files {
		if f.Path != path {
			continue
		}
		for _, imp := range f.Imports {
			if imp.Package != "" {
				out[imp.Package] = imp.Path
			}
		}
	}
	return out
}

// funcHover recognises the name on a definition line: when the cursor rests on the very name
// a function or method was written with, it answers that declaration's signature and the comment
// above it. Only the file the cursor is in counts - what sits on the same line and column in
// another file is a different matter. A declaration with type parameters answers with the
// template: an instance's node is a copy carrying the same positions, so matching by position
// alone would answer the definition line with whichever instance some call in the file reached.
func funcHoverWithNote(prog *check.Program, facts *check.Facts, path string, line, col int, name string) (string, any, string) {
	sig, node := funcHover(prog, facts, path, line, col, name)
	if sig == "" {
		return "", nil, ""
	}
	fn, ok := node.(*ast.Func)
	if !ok {
		return sig, node, ""
	}
	for key, fnode := range facts.Funcs {
		if fnode == fn {
			return sig, node, paramMutationNote(facts, key)
		}
	}
	return sig, node, ""
}

func joinHoverDocs(parts ...string) string {
	var out []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, "\n\n")
}

func paramMutationNote(facts *check.Facts, key string) string {
	mutated, hasMutable := facts.ParamWriteSummary(key)
	if !hasMutable {
		return ""
	}
	if len(mutated) > 0 {
		return "mutates parameters: " + strings.Join(mutated, ", ")
	}
	return "does not mutate parameters"
}

func funcHover(prog *check.Program, facts *check.Facts, path string, line, col int, name string) (string, any) {
	if prog == nil {
		return "", nil
	}
	for _, f := range prog.Files {
		if f.Path != path {
			continue
		}
		for _, d := range f.Defs {
			switch n := d.(type) {
			case *ast.Func:
				if !n.IsMethod && defNameAt(n, line, col, name) {
					return funcSig(facts, n, ""), n
				}
			case *ast.Object:
				for _, m := range n.Methods {
					if defNameAt(m, line, col, name) {
						return funcSig(facts, m, n.NameText), m
					}
				}
			case *ast.Interface:
				for _, m := range n.Methods {
					if defNameAt(m, line, col, name) {
						return funcSig(facts, m, n.NameText), m
					}
				}
			}
		}
	}
	return "", nil
}

// defNameAt decides whether the cursor rests on this declaration's name: the name's own
// position is recorded by the parser, while the declaration node's position points at the
// `method` keyword - the two are not the same column.
func defNameAt(fn *ast.Func, line, col int, name string) bool {
	return fn.NameText == name && fn.NamePos.Line == line && fn.NamePos.Col == col
}

// funcSig returns the signature for the line a declaration was written on. A method inside a
// template and one carrying its own type parameters first ask the table keyed by node (Sigs holds
// no flattened line for them); the rest look the node up in the facts table (top-level functions
// and methods without their own layer of type parameters both register a node); an interface's
// method declaration has no node entry, so its signature is found on the table keyed by
// "type.method" through the owner's name - an instance's owner carries angle brackets and does
// not match.
func funcSig(facts *check.Facts, fn *ast.Func, owner string) string {
	if sig := facts.TmplSignature(fn, owner); sig != "" {
		return sig
	}
	for key, node := range facts.Funcs {
		if node == fn {
			if sig := facts.Signature(key); sig != "" {
				return sig
			}
		}
	}
	if owner == "" {
		return ""
	}
	var keys []string
	for key := range facts.Sigs {
		i := strings.LastIndexByte(key, '.')
		if i < 0 || key[i+1:] != fn.NameText || check.SealedName(key[:i]) != owner {
			continue
		}
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		if sig := facts.Signature(key); sig != "" {
			return sig
		}
	}
	return ""
}

// declNode finds the node of a given top-level definition by name: the comment being looked
// for is written above the definition, and only the definition node carries line and column.
func declNode(prog *check.Program, name string) any {
	if prog == nil {
		return nil
	}
	for _, f := range prog.Files {
		for _, d := range f.Defs {
			if d.Name() == name {
				return d
			}
		}
	}
	return nil
}

// callHover recognises the case where the name is exactly the callee of a call site:
// `console.print(...)`, `p.open(...)`, `twice(...)` - all three spellings are answered here,
// because the checker records every call in Facts.Calls and the name position on the key
// landing right at the cursor is a match.
func callHover(facts *check.Facts, recv check.Type, line, col int, name string) (string, any, string) {
	for call, ref := range facts.Calls {
		at := ast.Pos{}
		switch n := call.Callee.(type) {
		case *ast.Name:
			at = n.Pos
		case *ast.Member:
			at = n.Pos
		default:
			continue
		}
		if at.Line != line || at.Col != col {
			continue
		}
		if ref.Std != "" {
			// A member on a runtime type descriptor (`xs.add(3)`) is computed from this container first: the element type must resolve
			// to the concrete type, not stay T. A member on a group name (`console.print`, `file.read`) has only one target name.
			if s := check.MemberSignature(recv, afterDot(ref.Std)); s != "" {
				return s, nil, renderDoc(check.StdDocFor("", recv, afterDot(ref.Std)))
			}
			if s := check.StdSignature(ref.Std); s != "" {
				return s, nil, renderDoc(check.StdDocRaw(ref.Std))
			}
		}
		if ref.Func != "" {
			if s := facts.Signature(ref.Func); s != "" {
				return s, facts.Funcs[ref.Func], paramMutationNote(facts, ref.Func)
			}
		}
	}
	return "", nil, ""
}

// memberHover handles the name after a dot: first ask what the left side is, then ask how
// this member is signed on that thing. The second answer is the definition node of that action,
// which hover uses to find the comment written above it; built-ins have no definition node and
// return nil.
func memberHover(path string, facts *check.Facts, line, recvCol int, recv, name string) (string, any, string) {
	if root, isPkg := check.ReceiverIsPackage(path, recv, facts); isPkg {
		for _, m := range check.PackageMembers(root, facts) {
			if m.Name == name {
				if fn := facts.Funcs[root+"/"+name]; fn != nil {
					return recv + "." + m.Detail, fn, paramMutationNote(facts, root+"/"+name)
				}
				// An exported package member: the definition node comes from the check table and its comment is above it.
				return recv + "." + m.Detail, m.Doc, ""
			}
		}
		return "", nil, ""
	}
	t := receiverType(facts, line, recvCol, recv)
	for _, m := range check.MembersOn(recv, t, facts) {
		if m.Name == name {
			// A member of a user-defined class has a definition node with its comment above it; built-ins live in the doc table.
			if fn := facts.Funcs[t.Name+"."+name]; fn != nil {
				return recv + "." + m.Detail, fn, paramMutationNote(facts, t.Name+"."+name)
			}
			return recv + "." + m.Detail, nil, renderDoc(check.StdDocFor(recv, t, name))
		}
	}
	return "", nil, ""
}

// memberOwner asks the checker whose name sits after the dot: a type the program wrote, a
// standard-library group, or a package. The table filled while recognising the member is the
// answer, and it applies only when the cursor rests on that name.
func memberOwner(facts *check.Facts, line, col int) string {
	if facts == nil {
		return ""
	}
	for m, note := range facts.Members {
		if m.Pos.Line == line && m.Pos.Col == col {
			return note.OwnerName
		}
	}
	return ""
}

// withOwner appends the owner to the signature line, skipping it when the line already starts
// with that prefix.
func withOwner(sig, owner string) string {
	if owner == "" || strings.HasPrefix(sig, owner+".") {
		return sig
	}
	return sig + "\n\nof `" + owner + "`"
}

// typeAtLineCol asks what type is written at this line and column: first ask where the name
// is bound (that answer is more accurate - the `page` of a top-level `let page: Page` lives on
// that side), then fall back to the expression type table.
func typeAtLineCol(facts *check.Facts, line, col int) check.Type {
	if b, ok := bindAt(facts, line, col); ok {
		return b.Typ
	}
	for e, t := range facts.Types {
		if p := e.Where(); p.Line == line && p.Col == col {
			return t
		}
	}
	return check.Type{}
}

// receiverType asks what the left side of a dot is. The three routes are ordered by
// accuracy: if it is a value (variable, parameter, field, the result of a call), ask the
// checker for the type computed at that position; if it is a type name (the `Kind.add`,
// `Page.new` spelling), read the type table; if neither, return the zero value - completion
// then lists nothing instead of guessing.
func receiverType(facts *check.Facts, line, col int, name string) check.Type {
	if t := typeAtLineCol(facts, line, col); t.Kind != 0 {
		return t
	}
	for key, d := range facts.Declared {
		if check.SealedName(key) != name {
			continue
		}
		switch d.Kind {
		case "enum":
			if _, ok := facts.TaggedEnums[key]; ok {
				return check.Type{Kind: check.TaggedEnum, Name: key}
			}
			return check.Type{Kind: check.Enum, Name: key}
		case "class":
			return check.Type{Kind: check.Class, Name: key}
		case "struct":
			return check.Type{Kind: check.Struct, Name: key}
		case "interface":
			return check.Type{Kind: check.Iface, Name: key}
		}
	}
	return check.Type{}
}

func bindAt(facts *check.Facts, line, col int) (check.Bind, bool) {
	for n, b := range facts.Binds {
		if p := n.Where(); p.Line == line && p.Col == col {
			return b, true
		}
	}
	return check.Bind{}, false
}

// bindLine writes where a name comes from as a line a person recognises: `let page: Page`,
// `n: int`, `const limit: int`. It follows the programming-language spelling and does not add
// identity labels such as "top level" or "parameter": the more the line looks like a
// declaration, the less it needs explaining. Parameters and fields are written as "name: type"
// only - which identity they are is already visible from where the line sits on screen and from
// the function signature.
func bindLine(name string, b check.Bind) string {
	switch b.By {
	case check.BindParam, check.BindField:
		return name + ": " + b.Typ.String()
	case check.BindThis:
		return "this: " + b.Typ.String()
	case check.BindGlobalConst:
		return "const " + name + ": " + b.Typ.String()
	case check.BindShared:
		return "shared " + name + ": " + b.Typ.String()
	case check.BindArgs:
		return "args: " + b.Typ.String()
	}
	return "let " + name + ": " + b.Typ.String()
}

// declarationOf writes an imported value as one declaration line: `const limit: int`,
// `shared counter: int`.
func declarationOf(nm check.ImportedName) string {
	head := "let"
	switch nm.By {
	case check.BindGlobalConst:
		head = "const"
	case check.BindShared:
		head = "shared"
	}
	return head + " " + nm.Name + ": " + nm.Val.String()
}

func importedDetail(nm check.ImportedName, f *check.Facts) string {
	switch nm.Kind {
	case check.FuncT:
		if nm.FuncNm == "" {
			if nm.Val.Kind != 0 {
				return declarationOf(nm)
			}
			return ""
		}
		// Signature-table keys are "package root/name" or just a name (files in a project have no package root), while an imported item
		// records the file it came from. Try the root that defines it first, then the uniquely named item if that fails.
		if sg := sigFrom(f, nm.FuncNm, nm.From); sg != "" {
			return sg
		}
		return nm.FuncNm
	case check.Class, check.Struct, check.Iface, check.Enum, check.TaggedEnum, check.Alias:
		if d, ok := declaredFor(f, nm.TypeNm, nm.From); ok {
			return check.Declaration(nm.TypeNm, d)
		}
		return kindWord(nm.Kind) + " " + nm.TypeNm
	}
	if nm.Val.Kind != 0 {
		return declarationOf(nm)
	}
	return "imported from " + nm.From
}

// sigFrom and declaredFor look up one imported item in the two tables. Keys have two
// spellings: inside a package it is "package root/name", in a project's own file just the name,
// so when nm.From (the full path of that file) is in hand the package-root form is tried first.
// When more than one thing under that name matches, nothing is guessed - it is better for the
// detail column to carry only the name.
func sigFrom(f *check.Facts, name, from string) string {
	key := sigKeyFrom(f, name, from)
	if key == "" {
		return ""
	}
	return f.Signature(key)
}

// sigKeyFrom finds the table key of the declared function or method with that name: the one
// reachable from this position wins (a method on the same owner first), and when the name sits on
// several owners all reachable it returns nothing rather than guessing.
func sigKeyFrom(f *check.Facts, name, from string) string {
	if f.Signature(name) != "" {
		return name
	}
	var hitKey string
	n := 0
	for key := range f.Sigs {
		if check.SealedName(key) != name {
			continue
		}
		if f.Signature(key) == "" {
			continue
		}
		if sameOwner(key, from) {
			return key
		}
		hitKey, n = key, n+1
	}
	if n == 1 {
		return hitKey
	}
	return ""
}

func declaredFor(f *check.Facts, name, from string) (check.Declared, bool) {
	if d, ok := f.Declared[name]; ok {
		return d, true
	}
	var hit check.Declared
	n := 0
	for key, d := range f.Declared {
		if check.SealedName(key) != name {
			continue
		}
		if sameOwner(key, from) {
			return d, true
		}
		hit, n = d, n+1
	}
	if n == 1 {
		return hit, true
	}
	return check.Declared{}, false
}

// sameOwner asks whether this key comes from that file: the package root matching the
// beginning of the file path counts.
func sameOwner(key, from string) bool {
	i := strings.LastIndex(key, "/")
	if i < 0 {
		return false
	}
	return strings.Contains(from, key[:i]+"/")
}

func importedKind(k check.Kind) int {
	switch k {
	case check.FuncT:
		return kindFunc
	case check.Iface:
		return kindIface
	case check.Enum, check.TaggedEnum:
		return kindEnum
	}
	return kindClass
}

func importedKindOfDeclared(kind string) int {
	switch kind {
	case "interface":
		return kindIface
	case "enum":
		return kindEnum
	}
	return kindClass
}

func kindWord(k check.Kind) string {
	switch k {
	case check.Class:
		return "class"
	case check.Struct:
		return "struct"
	case check.Iface:
		return "interface"
	case check.Enum, check.TaggedEnum:
		return "enum"
	case check.Alias:
		return "type alias"
	}
	return "name"
}

// nameTokens returns every name-like token in this text. Completion uses it as "names that
// appear in this file": walking the whole syntax tree just to count names is not worth it when
// the token stream already separates them.
func nameTokens(text string) []lexer.Tok {
	toks, err := lexer.Lex(text)
	if err != nil {
		return nil
	}
	var out []lexer.Tok
	for _, t := range toks {
		if t.Kind == lexer.Name && t.Text != "" {
			out = append(out, t)
		}
	}
	return out
}

// insertAtLine inserts text at the given byte column of line `line` (0-based); out of
// range, it is appended to the end of the text.
func insertAtLine(text string, line, col int, insert string) string {
	if line < 0 || line >= len(splitLines(text)) {
		return text + insert
	}
	off := lineOffset(text, line)
	if col < 0 {
		col = 0
	}
	if off+col > len(text) {
		return text[:len(text)] + insert
	}
	return text[:off+col] + insert + text[off+col:]
}

// lineOf returns the text of line n (0-based); out of range it returns an empty line.
func lineOf(text string, n int) string {
	lines := splitLines(text)
	if n < 0 || n >= len(lines) {
		return ""
	}
	return lines[n]
}

// lineOffset is the byte offset at which line n (0-based) starts in this text.
func lineOffset(text string, n int) int {
	off := 0
	for i := 0; i < n; i++ {
		j := strings.IndexByte(text[off:], '\n')
		if j < 0 {
			return len(text)
		}
		off += j + 1
	}
	return off
}

// byteColOf converts the UTF-16 column the editor sends into a byte column within that
// line; out of range it lands at the end of the line. The diagnostics path converts the other
// way (byte column -> UTF-16 column); this is its counterpart.
func byteColOf(line string, u16 int) int {
	if u16 <= 0 {
		return 0
	}
	n := 0
	for i, r := range line {
		if n >= u16 {
			return i
		}
		n += utf16Len(string(r))
	}
	return len(line)
}

// firstOf returns the first non-empty answer: a built-in action's doc and a declaration's
// own comment are never both present.
func firstOf(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func isNameByte(c byte) bool {
	return c == '_' || c == '$' ||
		c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// splitNameKey unpacks a check.NameKey spelling back into (which file, which name).
func splitNameKey(key string) (file, name string, ok bool) {
	i := strings.IndexByte(key, '\x00')
	if i < 0 {
		return "", "", false
	}
	return key[:i], key[i+1:], true
}

// markHover assembles the hover markdown: the first block is the signature line (inside a
// code fence, so the editor highlights it as code), and only after it comes the comment written
// above the declaration - verbatim, neither translated nor reflowed.
func markHover(sig, doc string) *HoverResult {
	v := "```nf\n" + sig + "\n```"
	if doc != "" {
		v += "\n\n---\n\n" + doc
	}
	return &HoverResult{Contents: markup{Kind: "markdown", Value: v}}
}

// afterDot takes the member part of a dotted name: `list.add` -> `add`.
func afterDot(name string) string {
	if i := strings.LastIndexByte(name, '.'); i >= 0 {
		return name[i+1:]
	}
	return name
}
