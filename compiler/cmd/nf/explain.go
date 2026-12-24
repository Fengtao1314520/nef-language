// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/pkgload"
)

type explainReport struct {
	Version     string            `json:"version"`
	Entry       string            `json:"entry"`
	Symbols     []explainSymbol   `json:"symbols"`
	FieldTakes  []explainEvent    `json:"field_takes"`
	Diagnostics []checkDiagnostic `json:"diagnostics"`
}

type explainSymbol struct {
	Name        string         `json:"name"`
	Kind        string         `json:"kind"`      // "local" | "param" | "global" | "const" | "shared"
	Scope       string         `json:"scope"`     // "<top-level>" or function/method name
	Type        string         `json:"type"`
	Ownership   string         `json:"ownership"` // "exclusive" | "system_handle" | "shared_string" | "value"
	File        string         `json:"file"`
	Line        int            `json:"line"`
	Col         int            `json:"col"`
	TakeParam   bool           `json:"take_param"`
	Moved       bool           `json:"moved"`
	Transfers   int            `json:"transfers"`
	Consumed    bool           `json:"consumed"`
	Returned    bool           `json:"returned_unchanged"`
	ParamBorrow bool           `json:"runtime_borrow_table"`
	BorrowNote  string         `json:"borrow_note,omitempty"`
	Release     string         `json:"release"`
	Events      []explainEvent `json:"events"`
}

type explainEvent struct {
	Kind   string `json:"kind"` // "created" | "handoff" | "reassigned" | "invalidated" | "field_take"
	File   string `json:"file"`
	Line   int    `json:"line"`
	Col    int    `json:"col"`
	Target string `json:"target,omitempty"`
	Reason string `json:"reason"`
}

func cmdExplain(args []string) int {
	return runExplain(args, os.Stdout, os.Stderr)
}

func runExplain(args []string, stdout, stderr io.Writer) int {
	p, err := parseCLI(args, []cliFlag{
		{Name: "--format", TakesVal: true},
		{Name: "--symbol", TakesVal: true},
		{Name: "--line", TakesVal: true},
	}, false)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if p.Help {
		fmt.Fprint(stdout, subHelps["explain"])
		return 0
	}
	format := "text"
	if v, ok := p.Values["--format"]; ok {
		format = v
	}
	if format != "text" && format != "json" {
		fmt.Fprintf(stderr, "unknown format %q (expected text or json)\n", format)
		return 2
	}
	symbolFilter := p.Values["--symbol"]
	lineFilter := 0
	if rawLine, ok := p.Values["--line"]; ok {
		n, perr := strconv.Atoi(rawLine)
		if perr != nil || n <= 0 {
			fmt.Fprintf(stderr, "invalid --line value %q (expected positive integer)\n", rawLine)
			return 2
		}
		lineFilter = n
	}
	if len(p.Pos) != 1 {
		fmt.Fprintln(stderr, "usage: nf explain [--symbol <name>] [--line <n>] [--format text|json] <file.nf|dir>")
		return 2
	}

	pk := pkgload.New()
	entry, _, rerr := resolveEntryTarget(p.Pos[0], pk)
	if rerr != nil {
		fmt.Fprintln(stderr, rerr)
		return 1
	}
	prog := &check.Program{Entry: entry}
	seen := map[string]bool{}
	if diag := loadProgram(prog, entry, seen, pk, ""); diag != nil {
		if diag.line > 0 {
			fmt.Fprintf(stderr, "%s:%d:%d: error: %s\n", filepath.ToSlash(diag.file), diag.line, diag.col, diag.msg)
		} else {
			fmt.Fprintf(stderr, "%s: %s\n", filepath.ToSlash(diag.file), diag.msg)
		}
		return 1
	}
	errs, facts := check.RunWithFacts(prog, true)
	sort.SliceStable(errs, func(i, j int) bool { return errs[i].Error() < errs[j].Error() })

	report := buildExplainReport(prog, facts, errs, symbolFilter, lineFilter)
	if format == "json" {
		if err := writeJSONPretty(stdout, report); err != nil {
			fmt.Fprintf(stderr, "cannot write JSON explain report: %v\n", err)
			return 1
		}
		return 0
	}
	writeExplainText(stdout, report)
	return 0
}

func buildExplainReport(prog *check.Program, facts *check.Facts, errs []check.Error, symbolFilter string, lineFilter int) explainReport {
	rep := explainReport{
		Version:     "1",
		Entry:       filepath.ToSlash(prog.Entry),
		Symbols:     make([]explainSymbol, 0),
		FieldTakes:  make([]explainEvent, 0),
		Diagnostics: make([]checkDiagnostic, 0, len(errs)),
	}
	for _, e := range errs {
		rel := make([]checkRelated, 0, len(e.Related))
		for _, r := range e.Related {
			rel = append(rel, checkRelated{
				File:    filepath.ToSlash(r.File),
				Line:    r.Line,
				Col:     r.Col,
				Message: r.Msg,
			})
		}
		rep.Diagnostics = append(rep.Diagnostics, checkDiagnostic{
			Stage:    "check",
			Severity: "error",
			Code:     extractDiagCode(e.Msg),
			File:     filepath.ToSlash(e.File),
			Line:     e.Line,
			Col:      e.Col,
			Message:  e.Msg,
			Related:  rel,
		})
	}
	if facts == nil || len(prog.Files) == 0 {
		return rep
	}

	// Collect symbols from the entry file first (and project files).
	entryFile := prog.Files[0]
	var syms []explainSymbol
	collectFileSymbols(entryFile, facts, &syms)

	// Filter symbols if --symbol or --line was supplied.
	for _, s := range syms {
		if symbolFilter != "" && s.Name != symbolFilter {
			continue
		}
		if lineFilter > 0 && !symbolMatchesLine(s, lineFilter) {
			continue
		}
		rep.Symbols = append(rep.Symbols, s)
	}

	for _, ft := range facts.Ownership.FieldTakes {
		if filepath.ToSlash(ft.File) != filepath.ToSlash(entryFile.Path) {
			continue
		}
		if symbolFilter != "" && ft.Target != symbolFilter && !strings.HasSuffix(ft.Target, "."+symbolFilter) {
			continue
		}
		if lineFilter > 0 && ft.Line != lineFilter {
			continue
		}
		rep.FieldTakes = append(rep.FieldTakes, explainEvent{
			Kind:   ft.Kind,
			File:   filepath.ToSlash(ft.File),
			Line:   ft.Line,
			Col:    ft.Col,
			Target: ft.Target,
			Reason: ft.Reason,
		})
	}
	return rep
}

func symbolMatchesLine(s explainSymbol, line int) bool {
	if s.Line == line {
		return true
	}
	for _, ev := range s.Events {
		if ev.Line == line {
			return true
		}
	}
	return false
}

func collectFileSymbols(file *ast.File, facts *check.Facts, out *[]explainSymbol) {
	filePath := filepath.ToSlash(file.Path)
	// Top-level declarations (from Defs and Stmts, deduplicated by pointer).
	seenDecl := map[any]bool{}
	addDecl := func(d *ast.Decl, scope, kind string) {
		if d == nil || seenDecl[d] {
			return
		}
		seenDecl[d] = true
		typStr, cat := resolveDeclTypeAndCategory(d, facts)
		sym := buildSymbolRecord(d, d.NameText, kind, scope, typStr, cat, filePath, d.Pos, facts, false, "")
		*out = append(*out, sym)
	}

	for _, def := range file.Defs {
		switch x := def.(type) {
		case *ast.Decl:
			kind := "global"
			if x.IsConst {
				kind = "const"
			} else if x.Shared {
				kind = "shared"
			}
			addDecl(x, "<top-level>", kind)
		case *ast.Func:
			collectFuncSymbols(x, x.NameText, x.NameText, filePath, facts, seenDecl, out)
		case *ast.Object:
			if x.Kind == "class" {
				for _, m := range x.Methods {
					scope := x.NameText + "." + m.NameText
					collectFuncSymbols(m, scope, scope, filePath, facts, seenDecl, out)
				}
			}
		}
	}
	for _, st := range file.Stmts {
		collectStmtSymbols(st, "<top-level>", filePath, facts, seenDecl, out)
	}
}

func collectFuncSymbols(fn *ast.Func, scope, fnKey, filePath string, facts *check.Facts, seen map[any]bool, out *[]explainSymbol) {
	if len(fn.TypeParams) > 0 {
		// Still inspect uninstantiated parameter declarations for signature ownership intent.
	}
	sig, hasSig := facts.Sigs[fnKey]
	writes := facts.Writes[fnKey]
	for i, p := range fn.Params {
		if seen[p] {
			continue
		}
		seen[p] = true
		typStr := formatASTType(p.Typ)
		cat := categoryFromASTType(p.Typ)
		if hasSig && i < len(sig.Params) {
			typStr = sig.Params[i].Typ.String()
			cat = ownershipCategory(sig.Params[i].Typ)
		}
		borrowNote := ""
		if p.Take {
			borrowNote = "explicit take parameter: caller transfers ownership; callee owns and releases on exit"
		} else if cat == "exclusive" || cat == "system_handle" {
			mutated := i < len(writes) && writes[i]
			if facts.IsParamBorrow(p) {
				if mutated {
					borrowNote = "borrowed parameter (mutates receiver/argument); registered in runtime borrow table"
				} else {
					borrowNote = "borrowed parameter; registered in runtime borrow table"
				}
			} else if !mutated {
				borrowNote = "borrowed parameter (pure-read leaf); runtime borrow-table registration pruned by Writes analysis"
			} else {
				borrowNote = "borrowed parameter"
			}
		}
		sym := buildSymbolRecord(p, p.NameText, "param", scope, typStr, cat, filePath, p.Pos, facts, p.Take, borrowNote)
		*out = append(*out, sym)
	}
	for _, st := range fn.Body {
		collectStmtSymbols(st, scope, filePath, facts, seen, out)
	}
}

func collectStmtSymbols(st ast.Stmt, scope, filePath string, facts *check.Facts, seen map[any]bool, out *[]explainSymbol) {
	if st == nil {
		return
	}
	switch s := st.(type) {
	case *ast.Decl:
		if !seen[s] {
			seen[s] = true
			kind := "local"
			if scope == "<top-level>" {
				kind = "global"
			}
			if s.IsConst {
				kind = "const"
			} else if s.Shared {
				kind = "shared"
			}
			typStr, cat := resolveDeclTypeAndCategory(s, facts)
			sym := buildSymbolRecord(s, s.NameText, kind, scope, typStr, cat, filePath, s.Pos, facts, false, "")
			*out = append(*out, sym)
		}
	case *ast.If:
		for _, body := range s.Bodies {
			for _, inner := range body {
				collectStmtSymbols(inner, scope, filePath, facts, seen, out)
			}
		}
		for _, inner := range s.Else {
			collectStmtSymbols(inner, scope, filePath, facts, seen, out)
		}
	case *ast.While:
		for _, inner := range s.Body {
			collectStmtSymbols(inner, scope, filePath, facts, seen, out)
		}
	case *ast.For:
		for _, inner := range s.Body {
			collectStmtSymbols(inner, scope, filePath, facts, seen, out)
		}
	case *ast.Switch:
		for _, cs := range s.Cases {
			if pat, ok := facts.CasePatterns[cs]; ok {
				for _, b := range pat.Bindings {
					if b.Decl != nil && !seen[b.Decl] {
						seen[b.Decl] = true
						cat := ownershipCategory(b.Typ)
						kind := "case_borrow"
						if b.Take {
							kind = "case_take"
						}
						sym := buildSymbolRecord(b.Decl, b.Decl.NameText, kind, scope, b.Typ.String(), cat, filePath, b.Decl.Pos, facts, b.Take, "")
						*out = append(*out, sym)
					}
				}
			}
			for _, inner := range cs.Body {
				collectStmtSymbols(inner, scope, filePath, facts, seen, out)
			}
		}
	case *ast.Try:
		for _, inner := range s.Body {
			collectStmtSymbols(inner, scope, filePath, facts, seen, out)
		}
		for _, inner := range s.Catch {
			collectStmtSymbols(inner, scope, filePath, facts, seen, out)
		}
		for _, inner := range s.Finally {
			collectStmtSymbols(inner, scope, filePath, facts, seen, out)
		}
	}
}

func resolveDeclTypeAndCategory(d *ast.Decl, facts *check.Facts) (string, string) {
	if d.Value != nil {
		if t, ok := facts.Types[d.Value]; ok && t.Kind != check.ErrT && t.Kind != check.Null {
			return t.String(), ownershipCategory(t)
		}
	}
	for _, b := range facts.Binds {
		if b.Decl == d && b.Typ.Kind != check.ErrT {
			return b.Typ.String(), ownershipCategory(b.Typ)
		}
	}
	return formatASTType(d.Typ), categoryFromASTType(d.Typ)
}

func ownershipCategory(t check.Type) string {
	if check.IsSystemHandle(t.Kind) {
		return "system_handle"
	}
	if t.Kind == check.Str {
		return "shared_string"
	}
	if t.ByValue() || t.Kind == check.NoRet || t.Kind == check.ErrT || t.Kind == check.Null {
		return "value"
	}
	return "exclusive"
}

func categoryFromASTType(t ast.Type) string {
	nt, ok := t.(*ast.NamedType)
	if !ok {
		return "value"
	}
	switch nt.Name {
	case "int", "float", "boolean", "byte", "unicode":
		return "value"
	case "string":
		return "shared_string"
	case "Socket", "Listener", "Process", "Thread", "HttpStream", "FileReader":
		return "system_handle"
	default:
		return "exclusive"
	}
}

func buildSymbolRecord(node any, name, kind, scope, typStr, cat, filePath string, pos ast.Pos, facts *check.Facts, isTake bool, borrowNote string) explainSymbol {
	ow := facts.Ownership.Decls[node]
	events := make([]explainEvent, 0, 4)

	createdReason := fmt.Sprintf("declared %s '%s:%s' (%s)", kind, name, typStr, cat)
	switch kind {
	case "param":
		if isTake {
			createdReason = fmt.Sprintf("received ownership via take parameter '%s:%s'", name, typStr)
		} else {
			createdReason = fmt.Sprintf("received borrowed parameter '%s:%s'", name, typStr)
		}
	case "case_take":
		createdReason = fmt.Sprintf("extracted payload ownership via switch destructuring 'take %s:%s'", name, typStr)
	case "case_borrow":
		createdReason = fmt.Sprintf("borrowed variant payload '%s:%s' inside switch case", name, typStr)
	}
	events = append(events, explainEvent{
		Kind:   "created",
		File:   filePath,
		Line:   pos.Line,
		Col:    pos.Col,
		Reason: createdReason,
	})

	lastStateMoved := false
	for _, ev := range facts.Ownership.Events[node] {
		events = append(events, explainEvent{
			Kind:   ev.Kind,
			File:   filepath.ToSlash(ev.File),
			Line:   ev.Line,
			Col:    ev.Col,
			Target: ev.Target,
			Reason: ev.Reason,
		})
		switch ev.Kind {
		case "handoff":
			lastStateMoved = true
		case "reassigned":
			lastStateMoved = false
		}
	}

	sym := explainSymbol{
		Name:       name,
		Kind:       kind,
		Scope:      scope,
		Type:       typStr,
		Ownership:  cat,
		File:       filePath,
		Line:       pos.Line,
		Col:        pos.Col,
		TakeParam:  isTake,
		BorrowNote: borrowNote,
		Events:     events,
	}
	if ow != nil {
		sym.TakeParam = sym.TakeParam || ow.Take
		sym.Moved = ow.Moved
		sym.Transfers = ow.Outs
		sym.Consumed = ow.Consumed
		sym.Returned = ow.Back
		sym.ParamBorrow = ow.ParamBorrow
	}

	// Determine final release responsibility summary.
	switch {
	case kind == "param" && !sym.TakeParam:
		sym.Release = "owned by caller; not freed by this function"
	case kind == "case_borrow":
		sym.Release = "borrowed from switch scrutinee; owned by enclosing enum value"
	case kind == "shared":
		sym.Release = "process-lifetime export shared value (deprecated)"
	case cat == "value":
		sym.Release = "value type; copied by value with no heap ownership tracking"
	case cat == "shared_string":
		sym.Release = "immutable string; atomic reference count decremented on scope exit"
	case sym.Returned:
		sym.Release = "returned unchanged to caller on every value-returning path"
	case lastStateMoved:
		if sym.Consumed {
			sym.Release = "ownership transferred to callee (transiently consumed); no double-free at local scope exit"
		} else {
			sym.Release = "ownership transferred out; released by new owner (local slot cleared)"
		}
	case sym.Moved:
		sym.Release = "transferred on an earlier path and restored via reassignment; released automatically on scope exit"
	case cat == "system_handle":
		sym.Release = "closed automatically at scope exit (deterministic handle cleanup)"
	default:
		sym.Release = "released automatically at scope exit (single owner)"
	}

	return sym
}

func writeExplainText(w io.Writer, rep explainReport) {
	if len(rep.Symbols) == 0 && len(rep.FieldTakes) == 0 {
		fmt.Fprintln(w, "no matching symbols found")
	}
	for _, s := range rep.Symbols {
		fmt.Fprintf(w, "symbol %s (%s in %s) : %s [%s]\n", s.Name, s.Kind, s.Scope, s.Type, s.Ownership)
		fmt.Fprintf(w, "  defined: %s:%d:%d\n", s.File, s.Line, s.Col)
		if s.BorrowNote != "" {
			fmt.Fprintf(w, "  borrow:  %s\n", s.BorrowNote)
		}
		fmt.Fprintf(w, "  plan:    take=%v moved=%v transfers=%d consumed=%v returned=%v borrow_table=%v\n",
			s.TakeParam, s.Moved, s.Transfers, s.Consumed, s.Returned, s.ParamBorrow)
		fmt.Fprintf(w, "  release: %s\n", s.Release)
		for _, ev := range s.Events {
			fmt.Fprintf(w, "  - %-11s %s:%d:%d  %s\n", ev.Kind, ev.File, ev.Line, ev.Col, ev.Reason)
		}
	}
	if len(rep.FieldTakes) > 0 {
		fmt.Fprintln(w, "field extractions:")
		for _, ft := range rep.FieldTakes {
			fmt.Fprintf(w, "  - %-11s %s:%d:%d  [%s] %s\n", ft.Kind, ft.File, ft.Line, ft.Col, ft.Target, ft.Reason)
		}
	}
	if len(rep.Diagnostics) > 0 {
		fmt.Fprintf(w, "diagnostics (%d):\n", len(rep.Diagnostics))
		for _, d := range rep.Diagnostics {
			fmt.Fprintf(w, "  %s:%d:%d: %s\n", d.File, d.Line, d.Col, d.Message)
		}
	}
}
