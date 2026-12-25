// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

// references.go answers find-references: the editor rests the cursor on a name and asks
// everywhere that name is written. Recognising names and declarations reads the checker's own
// conclusions (Facts) instead of a second set of rules: Binds for what a name binds to, Calls for
// where a call lands, Members for what follows a dot, FuncRefs for a function handed over as a
// value. A name on a declaration line is recognised by the syntax node's position.
//
// A generic's template and its instances count as one symbol: an instance's nodes are copies
// carrying the template's positions, and its canonical name without the bracket section
// (check.CallableBase) equals the template's, so both sides merge under that rule.
package ls

import (
	"sort"
	"strings"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/pkgload"
)

// The kind of symbol: which thing was recognised decides which table collection reads and
// what it compares.
const (
	symLocal      = iota // locals, parameters, catch names: recognised by declaration position within the same file
	symGlobal            // top-level let/const/shared and package exports: recognised by declaration node, across files
	symFunc              // top-level functions (including package exports): recognised by canonical name
	symMethod            // methods of classes and interfaces: recognised by owning type plus method name; same name on the base chain counts as one family
	symField             // fields: dotted access recognised by owning type, bare access in a method body by declaration position
	symType              // class/struct/interface/enum/type alias: recognised by canonical name
	symEnumMember        // enum members: recognised by enum canonical name plus member name
)

// symbol answers which thing the name under the cursor refers to. file and at are used only
// by the two kinds matched by declaration position; key is the canonical name of a function or
// type; owner is the type a method, field or enum member belongs to.
type symbol struct {
	kind  int
	name  string
	file  string
	at    ast.Pos
	key   string
	owner string
	node  *ast.Decl // symGlobal: the declaring node; cross-file uses are matched by pointer
}

// refSite is one reference: which file, where the name token sits (1-based line and column),
// and how long the written name is. Names are ASCII-only (the lexer rejects anything else), so
// the byte length is also the character count.
type refSite struct {
	file string
	line int
	col  int
	name string
}

// References returns everywhere the name under the cursor is written. includeDeclaration
// counts the declaration itself. An unrecognised name, or a standard-library or built-in name
// (no declaration written in source), returns nothing.
func References(path, text string, at Position, includeDecl bool) []Location {
	return referencesWithWorkspace(path, text, at, includeDecl, nil, nil)
}

func referencesWithWorkspace(path, text string, at Position, includeDecl bool, overlay sourceOverlay, workspace map[string]string) []Location {
	sym, prog, facts, ok := symbolUnderCursorWithOverlay(path, text, at, overlay)
	if !ok {
		return nil
	}
	sites, texts := collectWorkspaceSites(path, text, sym, prog, facts, includeDecl, overlay, workspace)
	return sitesToLocationsWithTexts(sites, texts)
}

func collectWorkspaceSites(path, text string, sym symbol, prog *check.Program, facts *check.Facts, includeDecl bool, overlay sourceOverlay, workspace map[string]string) ([]refSite, map[string]string) {
	texts := map[string]string{path: text}
	for k, v := range workspace {
		texts[k] = v
	}
	type siteKey struct {
		file string
		line int
		col  int
		name string
	}
	seen := map[siteKey]bool{}
	var out []refSite
	addAll := func(list []refSite) {
		for _, s := range list {
			sk := siteKey{file: normDocKey(s.file), line: s.line, col: s.col, name: s.name}
			if seen[sk] {
				continue
			}
			seen[sk] = true
			out = append(out, s)
		}
	}
	addAll(collectSites(prog, facts, path, text, sym, includeDecl))

	if sym.kind == symLocal || len(workspace) == 0 {
		return out, texts
	}
	curKey := normDocKey(path)
	declKey := ""
	if sym.file != "" {
		declKey = normDocKey(sym.file)
	}
	wPaths := make([]string, 0, len(workspace))
	for wp := range workspace {
		wPaths = append(wPaths, wp)
	}
	sort.Strings(wPaths)
	for _, wp := range wPaths {
		if normDocKey(wp) == curKey {
			continue
		}
		wt := workspace[wp]
		if !strings.Contains(wt, "import") {
			continue
		}
		fe := frontEndWithOverlay(wp, wt, overlay)
		if fe.early != nil || fe.prog == nil || fe.facts == nil {
			continue
		}
		_, importsCur := fe.imported[curKey]
		importsDecl := declKey != "" && func() bool { _, ok := fe.imported[declKey]; return ok }()
		if !importsCur && !importsDecl {
			continue
		}
		addAll(collectSites(fe.prog, fe.facts, wp, wt, sym, includeDecl))
	}
	return out, texts
}

func sameGlobalDecl(sym symbol, declFile string, decl *ast.Decl) bool {
	if decl == nil {
		return false
	}
	if decl == sym.node {
		return true
	}
	return sym.file != "" && normDocKey(declFile) == normDocKey(sym.file) && decl.Where() == sym.at
}

// symbolUnderCursor recognises the name under the cursor as a symbol, also returning this
// run's program and conclusion tables.
func symbolUnderCursor(path, text string, at Position) (symbol, *check.Program, *check.Facts, bool) {
	return symbolUnderCursorWithOverlay(path, text, at, nil)
}

func symbolUnderCursorWithOverlay(path, text string, at Position, overlay sourceOverlay) (symbol, *check.Program, *check.Facts, bool) {
	e, ok := edgeOf(text, at)
	if !ok {
		return symbol{}, nil, nil, false
	}
	line := lineOf(text, at.Line)
	col := byteColOf(line, at.Character)
	to := col
	for to < len(line) && isNameByte(line[to]) {
		to++
	}
	name := line[e.word:to]
	if name == "" {
		return symbol{}, nil, nil, false
	}
	fe := frontEndWithOverlay(path, text, overlay)
	if fe.early != nil || fe.facts == nil {
		return symbol{}, nil, nil, false
	}
	prog, facts := fe.prog, fe.facts
	ln, bc := at.Line+1, e.word+1
	if sym, ok := declSymbolAt(prog, facts, path, text, ln, bc, name); ok {
		return sym, prog, facts, true
	}
	sym, ok := useSymbolAt(prog, facts, path, ln, bc, name)
	return sym, prog, facts, ok
}

// declSymbolAt recognises a name on its declaration line: the cursor rests right on the
// written name of a function, method, type, field, parameter, local, catch name, enum member or
// imported name. Only the file the cursor is in counts.
func declSymbolAt(prog *check.Program, facts *check.Facts, path, text string, ln, bc int, name string) (symbol, bool) {
	var file *ast.File
	for _, f := range prog.Files {
		if f.Path == path {
			file = f
			break
		}
	}
	if file == nil {
		return symbol{}, false
	}
	s := newSource(text)
	root := prog.PkgRoots[path]
	nameAt := func(pos ast.Pos) bool {
		np, ok := namePosAfter(s.toks, pos)
		return ok && np.Line == ln && np.Col == bc
	}
	for _, imp := range file.Imports {
		for _, in := range imp.Names {
			if in.Pos.Line == ln && in.Pos.Col == bc {
				local := in.Alias
				if local == "" {
					local = in.Name
				}
				if nm, ok := facts.Imported[check.NameKey(path, local)]; ok {
					return importedSymbol(nm, name), true
				}
			}
		}
	}
	for _, d := range file.Defs {
		switch n := d.(type) {
		case *ast.Func:
			if defNameAt(n, ln, bc, name) {
				return funcSymbol(root, "", n), true
			}
			if sym, ok := paramOrBodySym(s.toks, path, root, "", n, ln, bc, name); ok {
				return sym, true
			}
		case *ast.Object:
			key := qualKeyLocal(root, n.NameText)
			if nameAt(n.Pos) {
				return symbol{kind: symType, name: name, key: key}, true
			}
			if sym, ok := fieldSymAt(key, path, n.Fields, ln, bc, name); ok {
				return sym, true
			}
			for _, m := range n.Methods {
				if defNameAt(m, ln, bc, name) {
					return funcSymbol(root, key, m), true
				}
				if sym, ok := paramOrBodySym(s.toks, path, root, key, m, ln, bc, name); ok {
					return sym, true
				}
			}
		case *ast.Interface:
			key := qualKeyLocal(root, n.NameText)
			if nameAt(n.Pos) {
				return symbol{kind: symType, name: name, key: key}, true
			}
			if sym, ok := fieldSymAt(key, path, n.Fields, ln, bc, name); ok {
				return sym, true
			}
			for _, m := range n.Methods {
				if defNameAt(m, ln, bc, name) {
					return funcSymbol(root, key, m), true
				}
				if sym, ok := paramOrBodySym(s.toks, path, root, key, m, ln, bc, name); ok {
					return sym, true
				}
			}
		case *ast.Enum:
			key := qualKeyLocal(root, n.NameText)
			if nameAt(n.Pos) {
				return symbol{kind: symType, name: name, key: key}, true
			}
			for _, m := range n.Members {
				if m.Pos.Line == ln && m.Pos.Col == bc && m.NameText == name {
					return symbol{kind: symEnumMember, name: name, owner: key}, true
				}
			}
		case *ast.TypeAlias:
			if nameAt(n.Pos) {
				return symbol{kind: symType, name: name, key: qualKeyLocal(root, n.NameText)}, true
			}
		case *ast.Decl:
			if nameAt(n.Pos) {
				return symbol{kind: symGlobal, name: name, file: path, at: n.Where(), node: n}, true
			}
		}
	}
	// Blocks in the top-level statement flow also declare locals (those in a top-level if
	// body), recognised the same way as in a function body.
	var found symbol
	hit := false
	walkStmts(file.Stmts, func(st ast.Stmt) bool {
		if sym, ok := localSymInStmt(s.toks, path, st, ln, bc, name); ok {
			found, hit = sym, true
			return false
		}
		return true
	})
	return found, hit
}

// paramOrBodySym recognises a function or method's parameters and the declarations in its
// body: parameters, local let/const, loop variables, catch names. A parameter's or catch name's
// registered position is the function's or try's keyword position (what declareKind received);
// names within one group differ, so position plus name is the identity.
func paramOrBodySym(toks []lexer.Tok, path, root, owner string, fn *ast.Func, ln, bc int, name string) (symbol, bool) {
	for _, p := range fn.Params {
		if p.Pos.Line == ln && p.Pos.Col == bc && p.NameText == name {
			return symbol{kind: symLocal, name: name, file: path, at: fn.Where()}, true
		}
	}
	var found symbol
	ok := false
	walkStmts(fn.Body, func(st ast.Stmt) bool {
		if sym, hit := localSymInStmt(toks, path, st, ln, bc, name); hit {
			found, ok = sym, true
			return false
		}
		return true
	})
	return found, ok
}

// localSymInStmt recognises a name declared in one statement: a local let/const, a loop
// variable, or one of the catch names.
func localSymInStmt(toks []lexer.Tok, path string, st ast.Stmt, ln, bc int, name string) (symbol, bool) {
	switch n := st.(type) {
	case *ast.Decl:
		np, valid := namePosAfter(toks, n.Pos)
		if valid && np.Line == ln && np.Col == bc && n.NameText == name {
			return symbol{kind: symLocal, name: name, file: path, at: n.Where()}, true
		}
	case *ast.For:
		np, valid := namePosAfter(toks, n.Var.Pos)
		if valid && np.Line == ln && np.Col == bc && n.Var.NameText == name {
			return symbol{kind: symLocal, name: name, file: path, at: n.Var.Where()}, true
		}
	case *ast.Try:
		for _, cn := range catchNames(toks, n) {
			if cn.pos.Line == ln && cn.pos.Col == bc && cn.name == name {
				return symbol{kind: symLocal, name: name, file: path, at: n.Where()}, true
			}
		}
	}
	return symbol{}, false
}

// fieldSymAt recognises the cursor resting on a field's written name.
func fieldSymAt(owner, path string, fields []*ast.Field, ln, bc int, name string) (symbol, bool) {
	for _, f := range fields {
		if f.Pos.Line == ln && f.Pos.Col == bc && f.NameText == name {
			return symbol{kind: symField, name: name, owner: owner, file: path, at: f.Pos}, true
		}
	}
	return symbol{}, false
}

// useSymbolAt recognises a name at a use site: a call, after a dot, bound to a declaration, a type name, or an imported name.
// useSymbolAt recognises a name at a use site: a call, after a dot, a name bound to a
// declaration, a type name, an imported name. The order matches hover: the more precise routes
// come first.
func useSymbolAt(prog *check.Program, facts *check.Facts, path string, ln, bc int, name string) (symbol, bool) {
	for call, ref := range facts.Calls {
		var at ast.Pos
		switch n := call.Callee.(type) {
		case *ast.Name:
			at = n.Pos
		case *ast.Member:
			at = n.Pos
		default:
			continue
		}
		if at.Line != ln || at.Col != bc {
			continue
		}
		if ref.Func == "" {
			return symbol{}, false // a standard-library action has no declaration written in the source
		}
		return symbol{kind: funcOrMethodKind(ref.Func), name: name, key: check.CallableBase(ref.Func), owner: ownerOfKey(ref.Func)}, true
	}
	for m, note := range facts.Members {
		if m.Pos.Line != ln || m.Pos.Col != bc || m.NameText != name {
			continue
		}
		switch note.Kind {
		case check.MemberMethod:
			return symbol{kind: symMethod, name: name, owner: check.CallableBase(note.OwnerName)}, true
		case check.MemberField:
			sym := symbol{kind: symField, name: name, owner: check.CallableBase(note.OwnerName)}
			sym.file, sym.at = fieldDeclPos(prog, sym.owner, name)
			return sym, true
		case check.MemberEnumValue:
			return symbol{kind: symEnumMember, name: name, owner: note.OwnerName}, true
		case check.MemberPkgFunc:
			if root, isPkg := check.ReceiverIsPackage(path, note.OwnerName, facts); isPkg {
				return symbol{kind: symFunc, name: name, key: root + "/" + name}, true
			}
		case check.MemberPkgConst:
			if root, isPkg := check.ReceiverIsPackage(path, note.OwnerName, facts); isPkg {
				if tv, ok := facts.TopValues[root+"/"+name]; ok {
					return symbol{kind: symGlobal, name: name, file: tv.File, at: tv.At, node: tv.Decl}, true
				}
			}
		}
		return symbol{}, false
	}
	// A function name handed over as a value: the checker records it in FuncRefs, not in
	// the name-binding table.
	for e, ref := range facts.FuncRefs {
		if n, ok := e.(*ast.Name); ok && n.Pos.Line == ln && n.Pos.Col == bc && n.Text == name {
			return symbol{kind: symFunc, name: name, key: check.CallableBase(ref)}, true
		}
	}
	if b, ok := bindAt(facts, ln, bc); ok {
		switch {
		case b.By == check.BindThis || b.By == check.BindArgs:
			return symbol{}, false // this and args are language-provided names with no declaration to rename
		case b.By == check.BindField:
			sym := symbol{kind: symField, name: name, file: path, at: b.At}
			sym.owner = fieldOwnerAt(prog, path, b.At)
			return sym, sym.owner != ""
		case b.Param != nil:
			return symbol{kind: symLocal, name: name, file: path, at: b.At}, true
		case b.Decl != nil && b.Global:
			if file, at, ok := locate(prog, b.Decl); ok {
				return symbol{kind: symGlobal, name: b.Decl.NameText, file: file, at: at, node: b.Decl}, true
			}
		case b.Decl != nil:
			return symbol{kind: symLocal, name: name, file: path, at: b.At}, true
		case b.Global:
			if nm, ok := facts.Imported[check.NameKey(path, name)]; ok {
				return importedSymbol(nm, name), true
			}
		default:
			return symbol{kind: symLocal, name: name, file: path, at: b.At}, true // a catch name
		}
	}
	if key := resolveTypeKey(prog, facts, path, name); key != "" {
		return symbol{kind: symType, name: name, key: key}, true
	}
	if nm, ok := facts.Imported[check.NameKey(path, name)]; ok {
		return importedSymbol(nm, name), true
	}
	return symbol{}, false
}

// importedSymbol traces an imported name back to its original symbol: a function, a type,
// or a top-level value.
func importedSymbol(nm check.ImportedName, name string) symbol {
	switch {
	case nm.FuncNm != "":
		return symbol{kind: symFunc, name: name, key: check.CallableBase(nm.FuncNm)}
	case nm.TypeNm != "":
		return symbol{kind: symType, name: name, key: nm.TypeNm}
	default:
		original := name
		if nm.Decl != nil {
			original = nm.Decl.NameText
		}
		return symbol{kind: symGlobal, name: original, file: nm.From, at: nm.At, node: nm.Decl}
	}
}

// funcOrMethodKind and ownerOfKey split a function key: one with a final dot is a method
// (the type comes before the dot), one without is a top-level function. Package roots contain
// slashes but no dots, so splitting at the last dot is exact.
func funcOrMethodKind(key string) int {
	if strings.LastIndexByte(key, '.') >= 0 {
		return symMethod
	}
	return symFunc
}

func ownerOfKey(key string) string {
	if i := strings.LastIndexByte(key, '.'); i >= 0 {
		return check.CallableBase(key[:i])
	}
	return ""
}

// qualKeyLocal builds the canonical name of a definition in a file: package definitions
// carry the package root, the project's own files use the bare name. Same shape as the
// checker's qualKey.
func qualKeyLocal(root, name string) string {
	if root == "" {
		return name
	}
	return root + "/" + name
}

// funcSymbol recognises a function or method declaration: an empty owner means a top-level
// function, otherwise a method.
func funcSymbol(root, owner string, fn *ast.Func) symbol {
	if owner == "" {
		return symbol{kind: symFunc, name: fn.NameText, key: qualKeyLocal(root, fn.NameText)}
	}
	return symbol{kind: symMethod, name: fn.NameText, owner: check.CallableBase(owner)}
}

// resolveTypeKey recognises a type name written in a file as a canonical name: brace
// imports first, then whole-module dot access, then the file's own package root. Built-in types
// and containers are not in Declared and answer the empty string.
func resolveTypeKey(prog *check.Program, facts *check.Facts, file, name string) string {
	if nm, ok := facts.Imported[check.NameKey(file, name)]; ok && nm.TypeNm != "" {
		return nm.TypeNm
	}
	if i := strings.IndexByte(name, '.'); i > 0 {
		if root, ok := facts.Packages[check.NameKey(file, name[:i])]; ok {
			return root + "/" + name[i+1:]
		}
		return ""
	}
	key := qualKeyLocal(prog.PkgRoots[file], name)
	if _, ok := facts.Declared[key]; ok {
		return key
	}
	return ""
}

// fieldDeclPos finds where a field declaration is written: a bare field name in a method
// body is recognised by this position.
func fieldDeclPos(prog *check.Program, owner, name string) (string, ast.Pos) {
	for _, f := range prog.Files {
		root := prog.PkgRoots[f.Path]
		for _, d := range f.Defs {
			var fields []*ast.Field
			switch n := d.(type) {
			case *ast.Object:
				fields = n.Fields
			case *ast.Interface:
				fields = n.Fields
			default:
				continue
			}
			if check.CallableBase(qualKeyLocal(root, d.Name())) != owner {
				continue
			}
			for _, fl := range fields {
				if fl.NameText == name {
					return f.Path, fl.Pos
				}
			}
		}
	}
	return "", ast.Pos{}
}

// fieldOwnerAt asks the reverse: which type owns the field registered at this position in
// this file.
func fieldOwnerAt(prog *check.Program, path string, at ast.Pos) string {
	for _, f := range prog.Files {
		if f.Path != path {
			continue
		}
		root := prog.PkgRoots[path]
		for _, d := range f.Defs {
			var fields []*ast.Field
			switch n := d.(type) {
			case *ast.Object:
				fields = n.Fields
			case *ast.Interface:
				fields = n.Fields
			default:
				continue
			}
			for _, fl := range fields {
				if fl.Pos == at {
					return qualKeyLocal(root, d.Name())
				}
			}
		}
	}
	return ""
}

// methodFamily finds a method's family: every type on a base chain declaring the same
// method name counts. Renaming a method in an interface must also rename the same-named methods
// on the classes implementing it, or the program stops compiling.
func methodFamily(prog *check.Program, facts *check.Facts, owner, name string) map[string]bool {
	type edge struct{ child, parent string }
	var edges []edge
	declares := map[string]bool{}
	for _, f := range prog.Files {
		root := prog.PkgRoots[f.Path]
		for _, d := range f.Defs {
			var base ast.Expr
			var methods []*ast.Func
			switch n := d.(type) {
			case *ast.Object:
				base, methods = n.Base, n.Methods
			case *ast.Interface:
				base, methods = n.Base, n.Methods
			default:
				continue
			}
			key := check.CallableBase(qualKeyLocal(root, d.Name()))
			for _, m := range methods {
				if m.NameText == name {
					declares[key] = true
					break
				}
			}
			if bn, ok := base.(*ast.Name); ok {
				if pk := resolveTypeKey(prog, facts, f.Path, bn.Text); pk != "" {
					edges = append(edges, edge{key, check.CallableBase(pk)})
				}
			}
		}
	}
	family := map[string]bool{owner: true}
	for changed := true; changed; {
		changed = false
		for _, e := range edges {
			if family[e.child] && declares[e.parent] && !family[e.parent] {
				family[e.parent], changed = true, true
			}
			if family[e.parent] && declares[e.child] && !family[e.child] {
				family[e.child], changed = true, true
			}
		}
	}
	return family
}

// namePosAfter finds the name token from a declaration node's position: the node points at
// a keyword (let, class, method, shared), and the name is the first non-keyword name token after
// it; one pointing at the name itself (a loop variable) hits on the first token.
func namePosAfter(toks []lexer.Tok, at ast.Pos) (ast.Pos, bool) {
	for i, t := range toks {
		if t.Line < at.Line || (t.Line == at.Line && t.Col < at.Col) {
			continue
		}
		if t.Line != at.Line || t.Col != at.Col {
			return ast.Pos{}, false
		}
		for j := i; j < len(toks); j++ {
			if toks[j].Kind == lexer.Name && !lexer.Keywords[toks[j].Text] {
				return ast.Pos{Line: toks[j].Line, Col: toks[j].Col}, true
			}
			if toks[j].Kind == lexer.NL || toks[j].Kind == lexer.EOF {
				return ast.Pos{}, false
			}
		}
		return ast.Pos{}, false
	}
	return ast.Pos{}, false
}

// catchName is one of the catch group: the written name and its position.
type catchName struct {
	name string
	pos  ast.Pos
}

// catchNames reads this try's catch names from the tokens. The syntax node records the names'
// text but not their positions, so this skips the try body's brace pair (a nested try inside does
// not count) and finds the parenthesis pair after catch.
func catchNames(toks []lexer.Tok, st *ast.Try) []catchName {
	depth := 0
	started := false
	for i, t := range toks {
		if t.Line < st.Pos.Line || (t.Line == st.Pos.Line && t.Col < st.Pos.Col) {
			continue
		}
		if t.Kind == lexer.EOF {
			return nil
		}
		if t.Kind == lexer.Op {
			switch t.Text {
			case "{":
				depth++
				started = true
			case "}":
				depth--
			}
			continue
		}
		if !started || depth != 0 || t.Kind != lexer.Name || t.Text != "catch" {
			continue
		}
		var out []catchName
		open := -1
		for j := i + 1; j < len(toks); j++ {
			if toks[j].Kind == lexer.Op && toks[j].Text == "(" {
				open = j
				break
			}
		}
		if open < 0 {
			return nil
		}
		for j := open + 1; j < len(toks); j++ {
			if toks[j].Kind == lexer.Op && toks[j].Text == ")" {
				break
			}
			if toks[j].Kind == lexer.Name && !lexer.Keywords[toks[j].Text] {
				out = append(out, catchName{toks[j].Text, ast.Pos{Line: toks[j].Line, Col: toks[j].Col}})
			}
		}
		return out
	}
	return nil
}

// collectSites gathers everywhere a symbol is written. Every file involved is walked once,
// compared against the checker's conclusions; whether the declaration itself counts is up to
// withDecl.
func collectSites(prog *check.Program, facts *check.Facts, entry, text string, sym symbol, withDecl bool) []refSite {
	w := &refWalk{
		prog: prog, facts: facts, sym: sym, withDecl: withDecl,
		sites: map[refSite]bool{},
	}
	if sym.kind == symMethod {
		w.family = methodFamily(prog, facts, sym.owner, sym.name)
	}
	for _, f := range prog.Files {
		src := text
		if f.Path != entry {
			s, ok := pkgload.New().ReadSource(f.Path)
			if !ok {
				continue
			}
			src = s
		}
		toks, err := lexer.Lex(src)
		if err != nil {
			continue
		}
		w.file, w.toks = f.Path, toks
		w.walkFile(f)
	}
	out := make([]refSite, 0, len(w.sites))
	for site := range w.sites {
		out = append(out, site)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].file != out[j].file {
			return out[i].file < out[j].file
		}
		if out[i].line != out[j].line {
			return out[i].line < out[j].line
		}
		return out[i].col < out[j].col
	})
	return out
}

// sitesToLocations sorts the collected sites into protocol locations. Names contain only ASCII, so the end column is the start plus the length;
// sitesToLocations lays the collected positions out as the protocol's reply. Names are
// ASCII-only, so the end column is the start plus the length; Chinese elsewhere on the line does
// not matter, columns are converted to UTF-16 against that file's line text. The file in hand
// uses the text the editor pushed; the copy on disk may be the version from the last save.
func sitesToLocations(sites []refSite, entry, text string) []Location {
	return sitesToLocationsWithTexts(sites, map[string]string{entry: text})
}

func sitesToLocationsWithTexts(sites []refSite, texts map[string]string) []Location {
	if len(sites) == 0 {
		return nil
	}
	lines := map[string][]string{}
	for p, src := range texts {
		lines[normDocKey(p)] = splitLines(src)
	}
	out := make([]Location, 0, len(sites))
	for _, site := range sites {
		k := normDocKey(site.file)
		ls, ok := lines[k]
		if !ok {
			src, _ := pkgload.New().ReadSource(site.file)
			ls = splitLines(src)
			lines[k] = ls
		}
		if site.line < 1 || site.line > len(ls) {
			continue
		}
		line := ls[site.line-1]
		if site.col < 1 || site.col-1 > len(line) {
			continue
		}
		start := utf16Len(line[:site.col-1])
		out = append(out, Location{
			URI: uriFromPath(site.file),
			Range: Range{
				Start: Position{Line: site.line - 1, Character: start},
				End:   Position{Line: site.line - 1, Character: start + len(site.name)},
			},
		})
	}
	return out
}

// refWalk carries what a reference-collecting walk needs: which symbol is sought, which file
// the walk is in, and which type the current method belongs to.
type refWalk struct {
	prog     *check.Program
	facts    *check.Facts
	sym      symbol
	family   map[string]bool // symMethod: the family of same-named methods along the base chain
	withDecl bool
	sites    map[refSite]bool
	file     string
	toks     []lexer.Tok
	owner    string
	generic  bool // currently inside a declaration with type parameters: facts are recorded on copied nodes and matched back by position
}

// bindOf, noteOf, callRefOf and funcRefOf first query the fact table by node pointer; inside a generic body the pointer does not match,
// bindOf, noteOf, callRefOf and funcRefOf ask the conclusion tables by node pointer first;
// inside a generic body the pointer misses (the checker examined the copied nodes), so a second
// lookup matches by position and name - a copy carries the template's positions.
func (w *refWalk) bindOf(n *ast.Name) (check.Bind, bool) {
	if b, ok := w.facts.Binds[n]; ok {
		return b, true
	}
	if w.generic {
		for k, b := range w.facts.Binds {
			if k.Pos == n.Pos && k.Text == n.Text {
				return b, true
			}
		}
	}
	return check.Bind{}, false
}

func (w *refWalk) noteOf(m *ast.Member) (check.MemberNote, bool) {
	if note, ok := w.facts.Members[m]; ok {
		return note, true
	}
	if w.generic {
		for k, note := range w.facts.Members {
			if k.Pos == m.Pos && k.NameText == m.NameText {
				return note, true
			}
		}
	}
	return check.MemberNote{}, false
}

func (w *refWalk) callRefOf(c *ast.Call) (check.CallRef, bool) {
	if ref, ok := w.facts.Calls[c]; ok {
		return ref, true
	}
	if w.generic {
		for k, ref := range w.facts.Calls {
			if k.Pos == c.Pos {
				return ref, true
			}
		}
	}
	return check.CallRef{}, false
}

func (w *refWalk) funcRefOf(n *ast.Name) (string, bool) {
	if ref, ok := w.facts.FuncRefs[n]; ok {
		return ref, true
	}
	if w.generic {
		for k, ref := range w.facts.FuncRefs {
			if kn, ok := k.(*ast.Name); ok && kn.Pos == n.Pos && kn.Text == n.Text {
				return ref, true
			}
		}
	}
	return "", false
}

func (w *refWalk) add(line, col int, name string) {
	w.sites[refSite{file: w.file, line: line, col: col, name: name}] = true
}

func (w *refWalk) addAt(p ast.Pos, name string) { w.add(p.Line, p.Col, name) }

// walkFile walks one file: imported names, top-level definitions and their bodies.
func (w *refWalk) walkFile(f *ast.File) {
	sym := w.sym
	for _, imp := range f.Imports {
		for _, in := range imp.Names {
			local := in.Alias
			if local == "" {
				local = in.Name
			}
			nm, ok := w.facts.Imported[check.NameKey(w.file, local)]
			if !ok {
				continue
			}
			match := false
			switch sym.kind {
			case symFunc:
				match = nm.FuncNm != "" && check.CallableBase(nm.FuncNm) == sym.key
			case symType:
				match = nm.TypeNm == sym.key
			case symGlobal:
				match = sameGlobalDecl(sym, nm.From, nm.Decl)
			}
			if match {
				w.addAt(in.Pos, in.Name)
			}
		}
	}
	root := w.prog.PkgRoots[w.file]
	for _, d := range f.Defs {
		w.owner = ""
		w.generic = false
		switch n := d.(type) {
		case *ast.Func:
			if w.withDecl && sym.kind == symFunc && !n.IsMethod && qualKeyLocal(root, n.NameText) == sym.key {
				w.addAt(n.NamePos, n.NameText)
			}
			w.generic = len(n.TypeParams) > 0
			w.walkFunc(n)
		case *ast.Object:
			key := qualKeyLocal(root, n.NameText)
			w.declTypeSym(n.Pos, n.NameText, key)
			w.walkFields(key, n.Fields)
			if bn, ok := n.Base.(*ast.Name); ok {
				w.typeNameUse(bn.Pos, bn.Text)
			}
			for _, m := range n.Methods {
				w.owner = key
				w.generic = len(n.TypeParams) > 0 || len(m.TypeParams) > 0
				if w.withDecl && sym.kind == symMethod && m.NameText == sym.name && w.family[check.CallableBase(key)] {
					w.addAt(m.NamePos, m.NameText)
				}
				w.walkFunc(m)
			}
		case *ast.Interface:
			key := qualKeyLocal(root, n.NameText)
			w.declTypeSym(n.Pos, n.NameText, key)
			w.walkFields(key, n.Fields)
			if bn, ok := n.Base.(*ast.Name); ok {
				w.typeNameUse(bn.Pos, bn.Text)
			}
			for _, m := range n.Methods {
				w.owner = key
				w.generic = len(m.TypeParams) > 0
				if w.withDecl && sym.kind == symMethod && m.NameText == sym.name && w.family[check.CallableBase(key)] {
					w.addAt(m.NamePos, m.NameText)
				}
				w.walkFunc(m)
			}
		case *ast.Enum:
			key := qualKeyLocal(root, n.NameText)
			w.declTypeSym(n.Pos, n.NameText, key)
			if w.withDecl && sym.kind == symEnumMember && sym.owner == key {
				for _, m := range n.Members {
					if m.NameText == sym.name {
						w.addAt(m.Pos, m.NameText)
					}
				}
			}
			for _, m := range n.Members {
				w.walkExpr(m.Value)
				for _, fl := range m.Fields {
					w.walkType(fl.Typ)
				}
			}
		case *ast.TypeAlias:
			key := qualKeyLocal(root, n.NameText)
			w.declTypeSym(n.Pos, n.NameText, key)
			w.walkType(n.Typ)
		case *ast.Decl:
			if w.withDecl && sym.kind == symGlobal && sameGlobalDecl(sym, w.file, n) {
				if np, ok := namePosAfter(w.toks, n.Pos); ok {
					w.addAt(np, n.NameText)
				}
			}
			w.walkType(n.Typ)
			w.walkExpr(n.Value)
		}
	}
	// The top-level statement flow also needs a walk: calls and reads/writes like
	// console.print are written at this layer.
	w.owner = ""
	w.generic = false
	w.walkStmts(f.Stmts)
}

// declTypeSym records a type's own declaration site (when this type is sought and the
// declaration counts).
func (w *refWalk) declTypeSym(pos ast.Pos, name, key string) {
	if w.withDecl && w.sym.kind == symType && w.sym.key == key {
		if np, ok := namePosAfter(w.toks, pos); ok {
			w.addAt(np, name)
		}
	}
}

// walkFields walks the fields on a type: declaration sites and written types.
func (w *refWalk) walkFields(owner string, fields []*ast.Field) {
	for _, f := range fields {
		if w.withDecl && w.sym.kind == symField && w.sym.name == f.NameText && check.CallableBase(w.sym.owner) == check.CallableBase(owner) {
			w.addAt(f.Pos, f.NameText)
		}
		w.walkType(f.Typ)
	}
}

// walkFunc walks one function or method: parameters, return type, body. Parameter and local
// declarations are matched by registered position.
func (w *refWalk) walkFunc(fn *ast.Func) {
	sym := w.sym
	for _, p := range fn.Params {
		if w.withDecl && sym.kind == symLocal && sym.file == w.file && sym.at == fn.Where() && sym.name == p.NameText {
			w.addAt(p.Pos, p.NameText)
		}
		w.walkType(p.Typ)
		w.walkExpr(p.Default)
	}
	w.walkType(fn.Ret)
	w.walkStmts(fn.Body)
}

// walkStmts walks a statement list. visit serves the declaration-recognising side: returning
// false stops the descent.
func walkStmts(ss []ast.Stmt, visit func(ast.Stmt) bool) {
	for _, st := range ss {
		if visit != nil && !visit(st) {
			return
		}
		switch n := st.(type) {
		case *ast.If:
			for _, b := range n.Bodies {
				walkStmts(b, visit)
			}
			walkStmts(n.Else, visit)
		case *ast.While:
			walkStmts(n.Body, visit)
		case *ast.For:
			walkStmts(n.Body, visit)
		case *ast.Switch:
			for _, c := range n.Cases {
				walkStmts(c.Body, visit)
			}
		case *ast.Try:
			walkStmts(n.Body, visit)
			walkStmts(n.Catch, visit)
			walkStmts(n.Finally, visit)
		}
	}
}

func (w *refWalk) walkStmts(ss []ast.Stmt) {
	for _, st := range ss {
		switch n := st.(type) {
		case *ast.Assign:
			w.walkExpr(n.Target)
			w.walkExpr(n.Value)
		case *ast.Incdec:
			w.walkExpr(n.What)
		case *ast.ExprStmt:
			w.walkExpr(n.E)
		case *ast.Decl:
			if w.withDecl && w.sym.kind == symLocal && w.sym.file == w.file && w.sym.at == n.Where() && w.sym.name == n.NameText {
				if np, ok := namePosAfter(w.toks, n.Pos); ok {
					w.addAt(np, n.NameText)
				}
			}
			w.walkType(n.Typ)
			w.walkExpr(n.Value)
		case *ast.If:
			for i, cond := range n.Conds {
				w.walkExpr(cond)
				w.walkStmts(n.Bodies[i])
			}
			w.walkStmts(n.Else)
		case *ast.While:
			w.walkExpr(n.Cond)
			w.walkStmts(n.Body)
		case *ast.For:
			if w.withDecl && w.sym.kind == symLocal && w.sym.file == w.file && w.sym.at == n.Var.Where() && w.sym.name == n.Var.NameText {
				if np, ok := namePosAfter(w.toks, n.Var.Pos); ok {
					w.addAt(np, n.Var.NameText)
				}
			}
			w.walkType(n.Var.Typ)
			w.walkExpr(n.From)
			w.walkExpr(n.Until)
			w.walkExpr(n.Iter)
			w.walkStmts(n.Body)
		case *ast.Switch:
			w.walkExpr(n.Head)
			for _, c := range n.Cases {
				if c.Pattern != nil && w.withDecl && w.sym.kind == symLocal && w.sym.file == w.file {
					for _, b := range c.Pattern.Bindings {
						if b.Pos == w.sym.at && b.NameText == w.sym.name {
							w.addAt(b.Pos, b.NameText)
						}
					}
				}
				for _, l := range c.Labels {
					w.walkExpr(l)
				}
				w.walkStmts(c.Body)
			}
		case *ast.Return:
			w.walkExpr(n.Val)
		case *ast.Try:
			if w.withDecl && w.sym.kind == symLocal && w.sym.file == w.file && w.sym.at == n.Where() {
				for _, cn := range catchNames(w.toks, n) {
					if cn.name == w.sym.name {
						w.addAt(cn.pos, cn.name)
					}
				}
			}
			w.walkStmts(n.Body)
			w.walkStmts(n.Catch)
			w.walkStmts(n.Finally)
		}
	}
}

// walkExpr walks one expression: names, dots, calls and written types are matched against
// the conclusion tables here.
func (w *refWalk) walkExpr(e ast.Expr) {
	if e == nil {
		return
	}
	sym := w.sym
	switch n := e.(type) {
	case *ast.Name:
		if b, ok := w.bindOf(n); ok {
			switch sym.kind {
			case symLocal:
				if (b.By == check.BindLocal || b.By == check.BindParam) && w.file == sym.file && b.At == sym.at && n.Text == sym.name {
					w.addAt(n.Pos, n.Text)
				}
			case symField:
				if b.By == check.BindField && w.file == sym.file && b.At == sym.at && n.Text == sym.name {
					w.addAt(n.Pos, n.Text)
				}
			case symGlobal:
				if b.Global && w.globalUseMatch(n, b) {
					w.addAt(n.Pos, n.Text)
				}
			}
		}
		if sym.kind == symFunc {
			if ref, ok := w.funcRefOf(n); ok && check.CallableBase(ref) == sym.key {
				w.addAt(n.Pos, n.Text)
			}
		}
	case *ast.Member:
		if note, ok := w.noteOf(n); ok {
			switch sym.kind {
			case symMethod:
				if note.Kind == check.MemberMethod && n.NameText == sym.name && w.family[check.CallableBase(note.OwnerName)] {
					w.addAt(n.Pos, n.NameText)
				}
			case symField:
				if note.Kind == check.MemberField && n.NameText == sym.name && check.CallableBase(note.OwnerName) == check.CallableBase(sym.owner) {
					w.addAt(n.Pos, n.NameText)
				}
			case symEnumMember:
				if note.Kind == check.MemberEnumValue && n.NameText == sym.name && note.OwnerName == sym.owner {
					w.addAt(n.Pos, n.NameText)
				}
			case symFunc:
				if note.Kind == check.MemberPkgFunc && n.NameText == sym.name {
					if root, isPkg := check.ReceiverIsPackage(w.file, note.OwnerName, w.facts); isPkg && root+"/"+n.NameText == sym.key {
						w.addAt(n.Pos, n.NameText)
					}
				}
			case symGlobal:
				if note.Kind == check.MemberPkgConst && n.NameText == sym.name {
					if root, isPkg := check.ReceiverIsPackage(w.file, note.OwnerName, w.facts); isPkg && w.prog.PkgRoots[sym.file] == root {
						w.addAt(n.Pos, n.NameText)
					}
				}
			case symType:
				if note.Kind == check.MemberEnumValue && note.OwnerName == sym.key {
					if recv, ok := n.What.(*ast.Name); ok {
						w.addAt(recv.Pos, recv.Text)
					}
				}
			}
		}
		w.walkExpr(n.What)
	case *ast.Call:
		if sym.kind == symFunc || sym.kind == symMethod {
			if ref, ok := w.callRefOf(n); ok && ref.Func != "" {
				match := false
				if sym.kind == symFunc {
					match = funcOrMethodKind(ref.Func) == symFunc && check.CallableBase(ref.Func) == sym.key
				} else {
					match = ownerOfKey(ref.Func) != "" && w.family[ownerOfKey(ref.Func)] && check.SealedName(ref.Func) == sym.name
				}
				if match {
					switch c := n.Callee.(type) {
					case *ast.Name:
						w.addAt(c.Pos, c.Text)
					case *ast.Member:
						w.addAt(c.Pos, c.NameText)
					}
				}
			}
		}
		w.walkExpr(n.Callee)
		for _, a := range n.Args {
			w.walkExpr(a)
		}
		for _, t := range n.TypeArgs {
			w.walkType(t)
		}
	case *ast.Binary:
		w.walkExpr(n.Left)
		w.walkExpr(n.Right)
	case *ast.Unary:
		w.walkExpr(n.What)
	case *ast.Take:
		w.walkExpr(n.What)
	case *ast.Convert:
		w.walkExpr(n.What)
		w.walkType(n.Typ)
	case *ast.Test:
		w.walkExpr(n.What)
		w.walkType(n.Typ)
	case *ast.Index:
		w.walkExpr(n.What)
		w.walkExpr(n.At)
	case *ast.StructLit:
		w.typeNameUse(n.Pos, n.Type)
		w.structFieldUses(n.Type, n.Fields)
		for _, t := range n.TypeArgs {
			w.walkType(t)
		}
		for _, f := range n.Fields {
			w.walkExpr(f.Value)
		}
	case *ast.New:
		if np, ok := namePosAfter(w.toks, n.Pos); ok {
			w.typeNameUse(np, n.Type)
		}
		w.structFieldUses(n.Type, n.Fields)
		for _, t := range n.TypeArgs {
			w.walkType(t)
		}
		for _, f := range n.Fields {
			w.walkExpr(f.Value)
		}
	case *ast.ListLit:
		for _, it := range n.Items {
			w.walkExpr(it)
		}
	case *ast.Interp:
		for _, pt := range n.Parts {
			if pt.Expr != nil {
				w.walkExpr(pt.Expr)
			}
		}
	case *ast.MapLit:
		for _, p := range n.Pairs {
			w.walkExpr(p.Key)
			w.walkExpr(p.Value)
		}
	case *ast.SetLit:
		for _, it := range n.Items {
			w.walkExpr(it)
		}
	case *ast.Throw:
		w.walkExpr(n.Code)
		w.walkExpr(n.Msg)
	case *ast.Exit:
		w.walkExpr(n.Code)
		w.walkExpr(n.Msg)
	}
}

// globalUseMatch decides whether a top-level name use seeks this one: declarations in this
// program match by node pointer; an imported value has no node and matches by the original
// declaration's file and position recorded in the import table.
func (w *refWalk) globalUseMatch(n *ast.Name, b check.Bind) bool {
	if b.Decl != nil {
		return sameGlobalDecl(w.sym, w.file, b.Decl)
	}
	nm, ok := w.facts.Imported[check.NameKey(w.file, n.Text)]
	return ok && normDocKey(nm.From) == normDocKey(w.sym.file) && nm.At == w.sym.at
}

// typeNameUse records one written type name (the one after a struct literal or new, the one
// after base).
func (w *refWalk) typeNameUse(pos ast.Pos, name string) {
	if w.sym.kind == symType && resolveTypeKey(w.prog, w.facts, w.file, name) == w.sym.key {
		w.addAt(pos, name)
	}
}

// structFieldUses records field names written in struct-literal and new field initialisers:
// those are not dots and the checker's member table does not collect them, so the owner is
// recognised from the written type name and the name compared.
func (w *refWalk) structFieldUses(typeName string, fields []*ast.StructLitField) {
	if w.sym.kind != symField {
		return
	}
	owner := resolveTypeKey(w.prog, w.facts, w.file, typeName)
	if owner == "" || check.CallableBase(owner) != check.CallableBase(w.sym.owner) {
		return
	}
	for _, f := range fields {
		if f.NameText == w.sym.name {
			w.addAt(f.Pos, f.NameText)
		}
	}
}

// walkType walks a written type: the name site and the arguments in angle brackets.
func (w *refWalk) walkType(t ast.Type) {
	if t == nil {
		return
	}
	switch n := t.(type) {
	case *ast.NamedType:
		w.typeNameUse(n.Pos, n.Name)
		for _, a := range n.Args {
			w.walkType(a)
		}
	case *ast.FuncType:
		for _, p := range n.Params {
			w.walkType(p.Typ)
		}
		w.walkType(n.Ret)
	}
}
