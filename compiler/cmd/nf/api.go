// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/pkgload"
)

type apiSnapshot struct {
	Version     string         `json:"version"`
	Entry       string         `json:"entry"`
	Functions   []apiFunc      `json:"functions"`
	Classes     []apiClass     `json:"classes"`
	Structs     []apiStruct    `json:"structs"`
	Interfaces  []apiInterface `json:"interfaces"`
	Enums       []apiEnum      `json:"enums"`
	TypeAliases []apiTypeAlias `json:"type_aliases"`
	Constants   []apiConst     `json:"constants"`
	Variables   []apiVar       `json:"variables"`
}

type apiTypeParam struct {
	Name  string `json:"name"`
	Bound string `json:"bound,omitempty"`
}

type apiParam struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Take       bool   `json:"take"`
	HasDefault bool   `json:"has_default"`
}

type apiFunc struct {
	Name       string         `json:"name"`
	TypeParams []apiTypeParam `json:"type_params"`
	Params     []apiParam     `json:"params"`
	ReturnType string         `json:"return_type"`
	Signature  string         `json:"signature"`
}

type apiField struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type apiClass struct {
	Name       string         `json:"name"`
	TypeParams []apiTypeParam `json:"type_params"`
	Base       string         `json:"base"`
	Fields     []apiField     `json:"fields"`
	Methods    []apiFunc      `json:"methods"`
}

type apiStruct struct {
	Name       string         `json:"name"`
	TypeParams []apiTypeParam `json:"type_params"`
	Fields     []apiField     `json:"fields"`
}

type apiInterface struct {
	Name    string     `json:"name"`
	Base    string     `json:"base"`
	Fields  []apiField `json:"fields"`
	Methods []apiFunc  `json:"methods"`
}

type apiEnum struct {
	Name       string           `json:"name"`
	TypeParams []apiTypeParam   `json:"type_params"`
	Tagged     bool             `json:"tagged"`
	Variants   []apiEnumVariant `json:"variants"`
}

type apiEnumVariant struct {
	Name   string     `json:"name"`
	Value  *int64     `json:"value,omitempty"`
	Fields []apiField `json:"fields"`
}

type apiTypeAlias struct {
	Name   string `json:"name"`
	Target string `json:"target"`
}

type apiConst struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type apiVar struct {
	Name   string `json:"name"`
	Type   string `json:"type"`
	Shared bool   `json:"shared"`
}

type apiDiffReport struct {
	Version          string      `json:"version"`
	Old              string      `json:"old"`
	New              string      `json:"new"`
	BreakingCount    int         `json:"breaking_count"`
	NonBreakingCount int         `json:"non_breaking_count"`
	Changes          []apiChange `json:"changes"`
}

type apiChange struct {
	Severity string `json:"severity"` // "breaking" | "non_breaking"
	Kind     string `json:"kind"`
	Symbol   string `json:"symbol"`
	Message  string `json:"message"`
	Before   string `json:"before,omitempty"`
	After    string `json:"after,omitempty"`
}

func cmdAPI(args []string) int {
	return runAPI(args, os.Stdout, os.Stderr)
}

func runAPI(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == "diff" {
		return runAPIDiff(args[1:], stdout, stderr)
	}
	p, err := parseCLI(args, []cliFlag{
		{Name: "--format", TakesVal: true},
	}, false)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if p.Help {
		fmt.Fprint(stdout, subHelps["api"])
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
	if len(p.Pos) != 1 {
		fmt.Fprintln(stderr, "usage: nf api [--format text|json] <file.nf|dir>")
		return 2
	}
	snap, code := loadAPISnapshotFromSource(p.Pos[0], stderr)
	if code != 0 {
		return code
	}
	if format == "json" {
		if err := writeJSONPretty(stdout, snap); err != nil {
			fmt.Fprintf(stderr, "cannot write JSON API snapshot: %v\n", err)
			return 1
		}
		return 0
	}
	writeAPIText(stdout, snap)
	return 0
}

func runAPIDiff(args []string, stdout, stderr io.Writer) int {
	p, err := parseCLI(args, []cliFlag{
		{Name: "--format", TakesVal: true},
	}, false)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if p.Help {
		fmt.Fprint(stdout, subHelps["api"])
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
	if len(p.Pos) != 2 {
		fmt.Fprintln(stderr, "usage: nf api diff [--format text|json] <old.json|old.nf|dir> <new.json|new.nf|dir>")
		return 2
	}
	oldSnap, code := loadAPIInput(p.Pos[0], stderr)
	if code != 0 {
		return code
	}
	newSnap, code := loadAPIInput(p.Pos[1], stderr)
	if code != 0 {
		return code
	}
	report := diffAPISnapshots(oldSnap, newSnap, filepath.ToSlash(p.Pos[0]), filepath.ToSlash(p.Pos[1]))
	if format == "json" {
		if err := writeJSONPretty(stdout, report); err != nil {
			fmt.Fprintf(stderr, "cannot write JSON diff report: %v\n", err)
			return 1
		}
	} else {
		writeAPIDiffText(stdout, report)
	}
	if report.BreakingCount > 0 {
		return 1
	}
	return 0
}

func loadAPIInput(target string, stderr io.Writer) (apiSnapshot, int) {
	if strings.HasSuffix(strings.ToLower(target), ".json") {
		raw, err := os.ReadFile(filepath.FromSlash(target))
		if err != nil {
			fmt.Fprintf(stderr, "cannot read API snapshot %s: %v\n", filepath.ToSlash(target), err)
			return apiSnapshot{}, 1
		}
		var snap apiSnapshot
		if err := json.Unmarshal(raw, &snap); err != nil {
			fmt.Fprintf(stderr, "invalid API snapshot JSON %s: %v\n", filepath.ToSlash(target), err)
			return apiSnapshot{}, 1
		}
		normalizeAPISnapshot(&snap)
		return snap, 0
	}
	return loadAPISnapshotFromSource(target, stderr)
}

func loadAPISnapshotFromSource(target string, stderr io.Writer) (apiSnapshot, int) {
	pk := pkgload.New()
	entry, _, rerr := resolveEntryTarget(target, pk)
	if rerr != nil {
		fmt.Fprintln(stderr, rerr)
		return apiSnapshot{}, 1
	}
	prog := &check.Program{Entry: entry}
	seen := map[string]bool{}
	if diag := loadProgram(prog, entry, seen, pk, ""); diag != nil {
		if diag.line > 0 {
			fmt.Fprintf(stderr, "%s:%d:%d: error: %s\n", filepath.ToSlash(diag.file), diag.line, diag.col, diag.msg)
		} else {
			fmt.Fprintf(stderr, "%s: %s\n", filepath.ToSlash(diag.file), diag.msg)
		}
		return apiSnapshot{}, 1
	}
	errs, facts := check.RunWithFacts(prog, true)
	if len(errs) > 0 {
		sort.SliceStable(errs, func(i, j int) bool { return errs[i].Error() < errs[j].Error() })
		for _, e := range errs {
			fmt.Fprintln(stderr, e.Error())
		}
		fmt.Fprintf(stderr, "found %d error(s)\n", len(errs))
		return apiSnapshot{}, 1
	}
	return extractAPISnapshot(prog, facts), 0
}

func normalizeAPISnapshot(s *apiSnapshot) {
	if s.Functions == nil {
		s.Functions = make([]apiFunc, 0)
	}
	if s.Classes == nil {
		s.Classes = make([]apiClass, 0)
	}
	if s.Structs == nil {
		s.Structs = make([]apiStruct, 0)
	}
	if s.Interfaces == nil {
		s.Interfaces = make([]apiInterface, 0)
	}
	if s.Enums == nil {
		s.Enums = make([]apiEnum, 0)
	}
	if s.TypeAliases == nil {
		s.TypeAliases = make([]apiTypeAlias, 0)
	}
	if s.Constants == nil {
		s.Constants = make([]apiConst, 0)
	}
	if s.Variables == nil {
		s.Variables = make([]apiVar, 0)
	}
}

func extractAPISnapshot(prog *check.Program, facts *check.Facts) apiSnapshot {
	snap := apiSnapshot{
		Version:     "1",
		Entry:       filepath.ToSlash(prog.Entry),
		Functions:   make([]apiFunc, 0),
		Classes:     make([]apiClass, 0),
		Structs:     make([]apiStruct, 0),
		Interfaces:  make([]apiInterface, 0),
		Enums:       make([]apiEnum, 0),
		TypeAliases: make([]apiTypeAlias, 0),
		Constants:   make([]apiConst, 0),
		Variables:   make([]apiVar, 0),
	}
	if len(prog.Files) == 0 {
		return snap
	}
	entryFile := prog.Files[0]
	pkgRoot := ""
	if prog.PkgRoots != nil {
		pkgRoot = prog.PkgRoots[entryFile.Path]
	}
	for _, d := range entryFile.Defs {
		if !d.Exported() {
			continue
		}
		switch x := d.(type) {
		case *ast.Func:
			snap.Functions = append(snap.Functions, extractAPIFunc(x))
		case *ast.Object:
			if x.Kind == "struct" {
				snap.Structs = append(snap.Structs, apiStruct{
					Name:       x.NameText,
					TypeParams: extractAPITypeParams(x.TypeParams),
					Fields:     extractAPIFields(x.Fields),
				})
			} else {
				methods := make([]apiFunc, 0, len(x.Methods))
				for _, m := range x.Methods {
					methods = append(methods, extractAPIFunc(m))
				}
				sort.Slice(methods, func(i, j int) bool { return methods[i].Name < methods[j].Name })
				snap.Classes = append(snap.Classes, apiClass{
					Name:       x.NameText,
					TypeParams: extractAPITypeParams(x.TypeParams),
					Base:       formatASTExprRef(x.Base),
					Fields:     extractAPIFields(x.Fields),
					Methods:    methods,
				})
			}
		case *ast.Interface:
			methods := make([]apiFunc, 0, len(x.Methods))
			for _, m := range x.Methods {
				methods = append(methods, extractAPIFunc(m))
			}
			sort.Slice(methods, func(i, j int) bool { return methods[i].Name < methods[j].Name })
			snap.Interfaces = append(snap.Interfaces, apiInterface{
				Name:    x.NameText,
				Base:    formatASTExprRef(x.Base),
				Fields:  extractAPIFields(x.Fields),
				Methods: methods,
			})
		case *ast.Enum:
			snap.Enums = append(snap.Enums, extractAPIEnum(x, pkgRoot, facts))
		case *ast.TypeAlias:
			snap.TypeAliases = append(snap.TypeAliases, apiTypeAlias{
				Name:   x.NameText,
				Target: formatASTType(x.Typ),
			})
		case *ast.Decl:
			if x.IsConst {
				snap.Constants = append(snap.Constants, apiConst{
					Name: x.NameText,
					Type: formatASTType(x.Typ),
				})
			} else {
				snap.Variables = append(snap.Variables, apiVar{
					Name:   x.NameText,
					Type:   formatASTType(x.Typ),
					Shared: x.Shared,
				})
			}
		}
	}

	sort.Slice(snap.Functions, func(i, j int) bool { return snap.Functions[i].Name < snap.Functions[j].Name })
	sort.Slice(snap.Classes, func(i, j int) bool { return snap.Classes[i].Name < snap.Classes[j].Name })
	sort.Slice(snap.Structs, func(i, j int) bool { return snap.Structs[i].Name < snap.Structs[j].Name })
	sort.Slice(snap.Interfaces, func(i, j int) bool { return snap.Interfaces[i].Name < snap.Interfaces[j].Name })
	sort.Slice(snap.Enums, func(i, j int) bool { return snap.Enums[i].Name < snap.Enums[j].Name })
	sort.Slice(snap.TypeAliases, func(i, j int) bool { return snap.TypeAliases[i].Name < snap.TypeAliases[j].Name })
	sort.Slice(snap.Constants, func(i, j int) bool { return snap.Constants[i].Name < snap.Constants[j].Name })
	sort.Slice(snap.Variables, func(i, j int) bool { return snap.Variables[i].Name < snap.Variables[j].Name })
	return snap
}

func extractAPITypeParams(tps []*ast.TypeParam) []apiTypeParam {
	out := make([]apiTypeParam, 0, len(tps))
	for _, tp := range tps {
		bound := ""
		if tp.Bound != nil {
			bound = formatASTType(tp.Bound)
		}
		out = append(out, apiTypeParam{Name: tp.Name, Bound: bound})
	}
	return out
}

func extractAPIFields(fields []*ast.Field) []apiField {
	out := make([]apiField, 0, len(fields))
	for _, f := range fields {
		out = append(out, apiField{Name: f.NameText, Type: formatASTType(f.Typ)})
	}
	return out
}

func extractAPIFunc(fn *ast.Func) apiFunc {
	tps := extractAPITypeParams(fn.TypeParams)
	params := make([]apiParam, 0, len(fn.Params))
	for _, p := range fn.Params {
		params = append(params, apiParam{
			Name:       p.NameText,
			Type:       formatASTType(p.Typ),
			Take:       p.Take,
			HasDefault: p.Default != nil,
		})
	}
	ret := "void"
	if fn.Ret != nil {
		ret = formatASTType(fn.Ret)
	}
	f := apiFunc{
		Name:       fn.NameText,
		TypeParams: tps,
		Params:     params,
		ReturnType: ret,
	}
	f.Signature = formatAPIFuncSig(f)
	return f
}

func extractAPIEnum(e *ast.Enum, pkgRoot string, facts *check.Facts) apiEnum {
	tagged := false
	for _, m := range e.Members {
		if len(m.Fields) > 0 {
			tagged = true
			break
		}
	}
	if len(e.TypeParams) > 0 {
		tagged = true
	}
	enumKey := e.NameText
	if pkgRoot != "" {
		enumKey = pkgRoot + "/" + e.NameText
	}
	variants := make([]apiEnumVariant, 0, len(e.Members))
	for _, m := range e.Members {
		v := apiEnumVariant{
			Name:   m.NameText,
			Fields: extractAPIFields(m.Fields),
		}
		if !tagged && facts != nil {
			if val, ok := facts.EnumVals[enumKey+"."+m.NameText]; ok {
				cp := val
				v.Value = &cp
			} else if val, ok := facts.EnumVals[e.NameText+"."+m.NameText]; ok {
				cp := val
				v.Value = &cp
			}
		}
		variants = append(variants, v)
	}
	return apiEnum{
		Name:       e.NameText,
		TypeParams: extractAPITypeParams(e.TypeParams),
		Tagged:     tagged,
		Variants:   variants,
	}
}

func formatASTType(t ast.Type) string {
	if t == nil {
		return "void"
	}
	switch x := t.(type) {
	case *ast.NamedType:
		if len(x.Args) == 0 {
			return x.Name
		}
		args := make([]string, len(x.Args))
		for i, a := range x.Args {
			args[i] = formatASTType(a)
		}
		return x.Name + "<" + strings.Join(args, ", ") + ">"
	case *ast.FuncType:
		params := make([]string, len(x.Params))
		for i, p := range x.Params {
			if p.Take {
				params[i] = "take " + formatASTType(p.Typ)
			} else {
				params[i] = formatASTType(p.Typ)
			}
		}
		out := "fn(" + strings.Join(params, ", ") + ")"
		if x.Ret != nil {
			out += ":" + formatASTType(x.Ret)
		}
		return out
	default:
		return "<unknown>"
	}
}

func formatASTExprRef(e ast.Expr) string {
	if e == nil {
		return ""
	}
	switch x := e.(type) {
	case *ast.Name:
		return x.Text
	case *ast.Member:
		return formatASTExprRef(x.What) + "." + x.NameText
	default:
		return ""
	}
}

func formatAPITypeParams(tps []apiTypeParam) string {
	if len(tps) == 0 {
		return ""
	}
	parts := make([]string, len(tps))
	for i, tp := range tps {
		if tp.Bound != "" {
			parts[i] = tp.Name + ":" + tp.Bound
		} else {
			parts[i] = tp.Name
		}
	}
	return "<" + strings.Join(parts, ", ") + ">"
}

func formatAPIFuncSig(f apiFunc) string {
	var b strings.Builder
	b.WriteString("method ")
	b.WriteString(f.Name)
	b.WriteString(formatAPITypeParams(f.TypeParams))
	b.WriteByte('(')
	for i, p := range f.Params {
		if i > 0 {
			b.WriteString(", ")
		}
		if p.Take {
			b.WriteString("take ")
		}
		b.WriteString(p.Name)
		b.WriteByte(':')
		b.WriteString(p.Type)
		if p.HasDefault {
			b.WriteString(" = ...")
		}
	}
	b.WriteByte(')')
	if f.ReturnType != "" && f.ReturnType != "void" {
		b.WriteByte(':')
		b.WriteString(f.ReturnType)
	}
	return b.String()
}

func writeJSONPretty(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func writeAPIText(w io.Writer, s apiSnapshot) {
	for _, c := range s.Constants {
		fmt.Fprintf(w, "export const %s:%s\n", c.Name, c.Type)
	}
	for _, v := range s.Variables {
		if v.Shared {
			fmt.Fprintf(w, "export shared %s:%s\n", v.Name, v.Type)
		} else {
			fmt.Fprintf(w, "export let %s:%s\n", v.Name, v.Type)
		}
	}
	for _, a := range s.TypeAliases {
		fmt.Fprintf(w, "export type %s = %s\n", a.Name, a.Target)
	}
	for _, e := range s.Enums {
		fmt.Fprintf(w, "export enum %s%s {\n", e.Name, formatAPITypeParams(e.TypeParams))
		for _, v := range e.Variants {
			if e.Tagged {
				if len(v.Fields) == 0 {
					fmt.Fprintf(w, "  %s\n", v.Name)
				} else {
					fs := make([]string, len(v.Fields))
					for i, f := range v.Fields {
						fs[i] = f.Name + ":" + f.Type
					}
					fmt.Fprintf(w, "  %s(%s)\n", v.Name, strings.Join(fs, ", "))
				}
			} else if v.Value != nil {
				fmt.Fprintf(w, "  %s = %d\n", v.Name, *v.Value)
			} else {
				fmt.Fprintf(w, "  %s\n", v.Name)
			}
		}
		fmt.Fprintln(w, "}")
	}
	for _, st := range s.Structs {
		fmt.Fprintf(w, "export struct %s%s {\n", st.Name, formatAPITypeParams(st.TypeParams))
		for _, f := range st.Fields {
			fmt.Fprintf(w, "  %s:%s\n", f.Name, f.Type)
		}
		fmt.Fprintln(w, "}")
	}
	for _, iface := range s.Interfaces {
		base := ""
		if iface.Base != "" {
			base = " base " + iface.Base
		}
		fmt.Fprintf(w, "export interface %s%s {\n", iface.Name, base)
		for _, f := range iface.Fields {
			fmt.Fprintf(w, "  %s:%s\n", f.Name, f.Type)
		}
		for _, m := range iface.Methods {
			fmt.Fprintf(w, "  %s\n", m.Signature)
		}
		fmt.Fprintln(w, "}")
	}
	for _, cl := range s.Classes {
		base := ""
		if cl.Base != "" {
			base = " base " + cl.Base
		}
		fmt.Fprintf(w, "export class %s%s%s {\n", cl.Name, formatAPITypeParams(cl.TypeParams), base)
		for _, f := range cl.Fields {
			fmt.Fprintf(w, "  %s:%s\n", f.Name, f.Type)
		}
		for _, m := range cl.Methods {
			fmt.Fprintf(w, "  %s\n", m.Signature)
		}
		fmt.Fprintln(w, "}")
	}
	for _, fn := range s.Functions {
		fmt.Fprintf(w, "export %s\n", fn.Signature)
	}
}

type apiDiffBuilder struct {
	changes []apiChange
}

func (b *apiDiffBuilder) add(severity, kind, symbol, msg, before, after string) {
	b.changes = append(b.changes, apiChange{
		Severity: severity,
		Kind:     kind,
		Symbol:   symbol,
		Message:  msg,
		Before:   before,
		After:    after,
	})
}

func (b *apiDiffBuilder) diffTypeParams(symbol string, oldTP, newTP []apiTypeParam) {
	if len(oldTP) != len(newTP) {
		b.add("breaking", "type_param_changed", symbol,
			fmt.Sprintf("generic type parameter count changed from %d to %d", len(oldTP), len(newTP)),
			formatAPITypeParams(oldTP), formatAPITypeParams(newTP))
		return
	}
	for i := range oldTP {
		if oldTP[i].Bound != newTP[i].Bound {
			sev := "breaking"
			if oldTP[i].Bound != "" && newTP[i].Bound == "" {
				sev = "non_breaking"
			}
			b.add(sev, "type_param_bound_changed", symbol,
				fmt.Sprintf("type parameter '%s' bound changed from %q to %q", newTP[i].Name, oldTP[i].Bound, newTP[i].Bound),
				formatAPITypeParams(oldTP), formatAPITypeParams(newTP))
		}
	}
}

func (b *apiDiffBuilder) diffFunc(symbol string, oldF, newF apiFunc) {
	b.diffTypeParams(symbol, oldF.TypeParams, newF.TypeParams)
	if oldF.ReturnType != newF.ReturnType {
		b.add("breaking", "return_type_changed", symbol,
			fmt.Sprintf("return type changed from %s to %s", oldF.ReturnType, newF.ReturnType),
			oldF.Signature, newF.Signature)
	}
	minN := len(oldF.Params)
	if len(newF.Params) < minN {
		minN = len(newF.Params)
	}
	for i := 0; i < minN; i++ {
		op, np := oldF.Params[i], newF.Params[i]
		if op.Take != np.Take {
			b.add("breaking", "param_take_changed", symbol,
				fmt.Sprintf("parameter #%d (%s) ownership changed (take: %v -> %v)", i+1, np.Name, op.Take, np.Take),
				oldF.Signature, newF.Signature)
		}
		if op.Name != np.Name {
			b.add("breaking", "param_name_changed", symbol,
				fmt.Sprintf("parameter #%d renamed from '%s' to '%s' (breaks named arguments)", i+1, op.Name, np.Name),
				oldF.Signature, newF.Signature)
		}
		if op.Type != np.Type {
			b.add("breaking", "param_type_changed", symbol,
				fmt.Sprintf("parameter '%s' type changed from %s to %s", np.Name, op.Type, np.Type),
				oldF.Signature, newF.Signature)
		}
		if op.HasDefault && !np.HasDefault {
			b.add("breaking", "param_default_removed", symbol,
				fmt.Sprintf("default value removed from parameter '%s'", np.Name),
				oldF.Signature, newF.Signature)
		} else if !op.HasDefault && np.HasDefault {
			b.add("non_breaking", "param_default_added", symbol,
				fmt.Sprintf("default value added to parameter '%s'", np.Name),
				oldF.Signature, newF.Signature)
		}
	}
	if len(newF.Params) < len(oldF.Params) {
		b.add("breaking", "param_removed", symbol,
			fmt.Sprintf("parameter count decreased from %d to %d", len(oldF.Params), len(newF.Params)),
			oldF.Signature, newF.Signature)
	} else if len(newF.Params) > len(oldF.Params) {
		allOptional := true
		for i := len(oldF.Params); i < len(newF.Params); i++ {
			if !newF.Params[i].HasDefault {
				allOptional = false
				break
			}
		}
		if allOptional {
			b.add("non_breaking", "param_added", symbol,
				fmt.Sprintf("added %d optional parameter(s) with default values", len(newF.Params)-len(oldF.Params)),
				oldF.Signature, newF.Signature)
		} else {
			b.add("breaking", "param_added", symbol,
				fmt.Sprintf("added required parameter(s) (count %d -> %d)", len(oldF.Params), len(newF.Params)),
				oldF.Signature, newF.Signature)
		}
	}
}

func (b *apiDiffBuilder) diffFields(owner string, addBreaking bool, oldFs, newFs []apiField) {
	oldMap := make(map[string]apiField, len(oldFs))
	for _, f := range oldFs {
		oldMap[f.Name] = f
	}
	newMap := make(map[string]apiField, len(newFs))
	for _, f := range newFs {
		newMap[f.Name] = f
	}
	for _, f := range oldFs {
		nf, ok := newMap[f.Name]
		if !ok {
			b.add("breaking", "field_removed", owner+"."+f.Name, fmt.Sprintf("field '%s:%s' removed", f.Name, f.Type), f.Type, "")
			continue
		}
		if f.Type != nf.Type {
			b.add("breaking", "field_type_changed", owner+"."+f.Name, fmt.Sprintf("field '%s' type changed from %s to %s", f.Name, f.Type, nf.Type), f.Type, nf.Type)
		}
	}
	for _, f := range newFs {
		if _, ok := oldMap[f.Name]; !ok {
			sev := "non_breaking"
			if addBreaking {
				sev = "breaking"
			}
			b.add(sev, "field_added", owner+"."+f.Name, fmt.Sprintf("field '%s:%s' added", f.Name, f.Type), "", f.Type)
		}
	}
}

func (b *apiDiffBuilder) diffMethods(owner string, addBreaking bool, oldMs, newMs []apiFunc) {
	oldMap := make(map[string]apiFunc, len(oldMs))
	for _, m := range oldMs {
		oldMap[m.Name] = m
	}
	newMap := make(map[string]apiFunc, len(newMs))
	for _, m := range newMs {
		newMap[m.Name] = m
	}
	for _, m := range oldMs {
		nm, ok := newMap[m.Name]
		if !ok {
			b.add("breaking", "method_removed", owner+"."+m.Name, fmt.Sprintf("method '%s' removed", m.Name), m.Signature, "")
			continue
		}
		b.diffFunc(owner+"."+m.Name, m, nm)
	}
	for _, m := range newMs {
		if _, ok := oldMap[m.Name]; !ok {
			sev := "non_breaking"
			if addBreaking {
				sev = "breaking"
			}
			b.add(sev, "method_added", owner+"."+m.Name, fmt.Sprintf("method '%s' added", m.Name), "", m.Signature)
		}
	}
}

func (b *apiDiffBuilder) diffFunctions(oldList, newList []apiFunc) {
	oldMap := make(map[string]apiFunc, len(oldList))
	for _, f := range oldList {
		oldMap[f.Name] = f
	}
	newMap := make(map[string]apiFunc, len(newList))
	for _, f := range newList {
		newMap[f.Name] = f
	}
	for _, f := range oldList {
		nf, ok := newMap[f.Name]
		if !ok {
			b.add("breaking", "removed", f.Name, fmt.Sprintf("exported function '%s' removed", f.Name), f.Signature, "")
			continue
		}
		b.diffFunc(f.Name, f, nf)
	}
	for _, f := range newList {
		if _, ok := oldMap[f.Name]; !ok {
			b.add("non_breaking", "added", f.Name, fmt.Sprintf("exported function '%s' added", f.Name), "", f.Signature)
		}
	}
}

func (b *apiDiffBuilder) diffClasses(oldList, newList []apiClass) {
	oldMap := make(map[string]apiClass, len(oldList))
	for _, c := range oldList {
		oldMap[c.Name] = c
	}
	newMap := make(map[string]apiClass, len(newList))
	for _, c := range newList {
		newMap[c.Name] = c
	}
	for _, c := range oldList {
		nc, ok := newMap[c.Name]
		if !ok {
			b.add("breaking", "removed", c.Name, fmt.Sprintf("exported class '%s' removed", c.Name), "", "")
			continue
		}
		b.diffTypeParams(c.Name, c.TypeParams, nc.TypeParams)
		if c.Base != nc.Base {
			if c.Base != "" {
				b.add("breaking", "base_changed", c.Name, fmt.Sprintf("class '%s' base interface changed from %q to %q", c.Name, c.Base, nc.Base), c.Base, nc.Base)
			} else {
				b.add("non_breaking", "base_added", c.Name, fmt.Sprintf("class '%s' now implements %q", c.Name, nc.Base), "", nc.Base)
			}
		}
		b.diffFields(c.Name, false, c.Fields, nc.Fields)
		b.diffMethods(c.Name, false, c.Methods, nc.Methods)
	}
	for _, c := range newList {
		if _, ok := oldMap[c.Name]; !ok {
			b.add("non_breaking", "added", c.Name, fmt.Sprintf("exported class '%s' added", c.Name), "", "")
		}
	}
}

func (b *apiDiffBuilder) diffStructs(oldList, newList []apiStruct) {
	oldMap := make(map[string]apiStruct, len(oldList))
	for _, s := range oldList {
		oldMap[s.Name] = s
	}
	newMap := make(map[string]apiStruct, len(newList))
	for _, s := range newList {
		newMap[s.Name] = s
	}
	for _, s := range oldList {
		ns, ok := newMap[s.Name]
		if !ok {
			b.add("breaking", "removed", s.Name, fmt.Sprintf("exported struct '%s' removed", s.Name), "", "")
			continue
		}
		b.diffTypeParams(s.Name, s.TypeParams, ns.TypeParams)
		b.diffFields(s.Name, false, s.Fields, ns.Fields)
	}
	for _, s := range newList {
		if _, ok := oldMap[s.Name]; !ok {
			b.add("non_breaking", "added", s.Name, fmt.Sprintf("exported struct '%s' added", s.Name), "", "")
		}
	}
}

func (b *apiDiffBuilder) diffInterfaces(oldList, newList []apiInterface) {
	oldMap := make(map[string]apiInterface, len(oldList))
	for _, iface := range oldList {
		oldMap[iface.Name] = iface
	}
	newMap := make(map[string]apiInterface, len(newList))
	for _, iface := range newList {
		newMap[iface.Name] = iface
	}
	for _, iface := range oldList {
		ni, ok := newMap[iface.Name]
		if !ok {
			b.add("breaking", "removed", iface.Name, fmt.Sprintf("exported interface '%s' removed", iface.Name), "", "")
			continue
		}
		if iface.Base != ni.Base {
			b.add("breaking", "base_changed", iface.Name, fmt.Sprintf("interface '%s' base changed from %q to %q", iface.Name, iface.Base, ni.Base), iface.Base, ni.Base)
		}
		b.diffFields(iface.Name, true, iface.Fields, ni.Fields)
		b.diffMethods(iface.Name, true, iface.Methods, ni.Methods)
	}
	for _, iface := range newList {
		if _, ok := oldMap[iface.Name]; !ok {
			b.add("non_breaking", "added", iface.Name, fmt.Sprintf("exported interface '%s' added", iface.Name), "", "")
		}
	}
}

func (b *apiDiffBuilder) diffEnums(oldList, newList []apiEnum) {
	oldMap := make(map[string]apiEnum, len(oldList))
	for _, e := range oldList {
		oldMap[e.Name] = e
	}
	newMap := make(map[string]apiEnum, len(newList))
	for _, e := range newList {
		newMap[e.Name] = e
	}
	for _, e := range oldList {
		ne, ok := newMap[e.Name]
		if !ok {
			b.add("breaking", "removed", e.Name, fmt.Sprintf("exported enum '%s' removed", e.Name), "", "")
			continue
		}
		b.diffTypeParams(e.Name, e.TypeParams, ne.TypeParams)
		if e.Tagged != ne.Tagged {
			b.add("breaking", "enum_kind_changed", e.Name,
				fmt.Sprintf("enum '%s' changed between plain integer enum and tagged data enum", e.Name), "", "")
			continue
		}
		oldVars := make(map[string]apiEnumVariant, len(e.Variants))
		for _, v := range e.Variants {
			oldVars[v.Name] = v
		}
		newVars := make(map[string]apiEnumVariant, len(ne.Variants))
		for _, v := range ne.Variants {
			newVars[v.Name] = v
		}
		for _, v := range e.Variants {
			nv, ok := newVars[v.Name]
			if !ok {
				b.add("breaking", "variant_removed", e.Name+"."+v.Name, fmt.Sprintf("enum variant '%s.%s' removed", e.Name, v.Name), "", "")
				continue
			}
			if !e.Tagged {
				if v.Value != nil && nv.Value != nil && *v.Value != *nv.Value {
					b.add("breaking", "variant_value_changed", e.Name+"."+v.Name,
						fmt.Sprintf("enum variant '%s.%s' value changed from %d to %d", e.Name, v.Name, *v.Value, *nv.Value),
						fmt.Sprintf("%d", *v.Value), fmt.Sprintf("%d", *nv.Value))
				}
				continue
			}
			if len(v.Fields) != len(nv.Fields) {
				b.add("breaking", "variant_payload_changed", e.Name+"."+v.Name,
					fmt.Sprintf("tagged variant '%s.%s' payload field count changed from %d to %d", e.Name, v.Name, len(v.Fields), len(nv.Fields)), "", "")
				continue
			}
			for i := range v.Fields {
				if v.Fields[i].Name != nv.Fields[i].Name || v.Fields[i].Type != nv.Fields[i].Type {
					b.add("breaking", "variant_payload_changed", e.Name+"."+v.Name,
						fmt.Sprintf("tagged variant '%s.%s' field #%d changed from '%s:%s' to '%s:%s'",
							e.Name, v.Name, i+1, v.Fields[i].Name, v.Fields[i].Type, nv.Fields[i].Name, nv.Fields[i].Type),
						v.Fields[i].Name+":"+v.Fields[i].Type, nv.Fields[i].Name+":"+nv.Fields[i].Type)
				}
			}
		}
		for _, v := range ne.Variants {
			if _, ok := oldVars[v.Name]; !ok {
				if ne.Tagged {
					b.add("breaking", "variant_added", e.Name+"."+v.Name,
						fmt.Sprintf("tagged enum variant '%s.%s' added (breaks exhaustive switch)", e.Name, v.Name), "", "")
				} else {
					b.add("non_breaking", "variant_added", e.Name+"."+v.Name,
						fmt.Sprintf("enum variant '%s.%s' added", e.Name, v.Name), "", "")
				}
			}
		}
	}
	for _, e := range newList {
		if _, ok := oldMap[e.Name]; !ok {
			b.add("non_breaking", "added", e.Name, fmt.Sprintf("exported enum '%s' added", e.Name), "", "")
		}
	}
}

func (b *apiDiffBuilder) diffAliases(oldList, newList []apiTypeAlias) {
	oldMap := make(map[string]apiTypeAlias, len(oldList))
	for _, a := range oldList {
		oldMap[a.Name] = a
	}
	newMap := make(map[string]apiTypeAlias, len(newList))
	for _, a := range newList {
		newMap[a.Name] = a
	}
	for _, a := range oldList {
		na, ok := newMap[a.Name]
		if !ok {
			b.add("breaking", "removed", a.Name, fmt.Sprintf("exported type alias '%s' removed", a.Name), a.Target, "")
			continue
		}
		if a.Target != na.Target {
			b.add("breaking", "alias_target_changed", a.Name, fmt.Sprintf("type alias '%s' target changed from %s to %s", a.Name, a.Target, na.Target), a.Target, na.Target)
		}
	}
	for _, a := range newList {
		if _, ok := oldMap[a.Name]; !ok {
			b.add("non_breaking", "added", a.Name, fmt.Sprintf("exported type alias '%s' added", a.Name), "", a.Target)
		}
	}
}

func (b *apiDiffBuilder) diffConsts(oldList, newList []apiConst) {
	oldMap := make(map[string]apiConst, len(oldList))
	for _, c := range oldList {
		oldMap[c.Name] = c
	}
	newMap := make(map[string]apiConst, len(newList))
	for _, c := range newList {
		newMap[c.Name] = c
	}
	for _, c := range oldList {
		nc, ok := newMap[c.Name]
		if !ok {
			b.add("breaking", "removed", c.Name, fmt.Sprintf("exported const '%s' removed", c.Name), c.Type, "")
			continue
		}
		if c.Type != nc.Type {
			b.add("breaking", "const_type_changed", c.Name, fmt.Sprintf("exported const '%s' type changed from %s to %s", c.Name, c.Type, nc.Type), c.Type, nc.Type)
		}
	}
	for _, c := range newList {
		if _, ok := oldMap[c.Name]; !ok {
			b.add("non_breaking", "added", c.Name, fmt.Sprintf("exported const '%s' added", c.Name), "", c.Type)
		}
	}
}

func (b *apiDiffBuilder) diffVars(oldList, newList []apiVar) {
	oldMap := make(map[string]apiVar, len(oldList))
	for _, v := range oldList {
		oldMap[v.Name] = v
	}
	newMap := make(map[string]apiVar, len(newList))
	for _, v := range newList {
		newMap[v.Name] = v
	}
	for _, v := range oldList {
		nv, ok := newMap[v.Name]
		if !ok {
			b.add("breaking", "removed", v.Name, fmt.Sprintf("exported variable '%s' removed", v.Name), v.Type, "")
			continue
		}
		if v.Type != nv.Type || v.Shared != nv.Shared {
			b.add("breaking", "var_changed", v.Name, fmt.Sprintf("exported variable '%s' declaration changed", v.Name), v.Type, nv.Type)
		}
	}
	for _, v := range newList {
		if _, ok := oldMap[v.Name]; !ok {
			b.add("non_breaking", "added", v.Name, fmt.Sprintf("exported variable '%s' added", v.Name), "", v.Type)
		}
	}
}

func diffAPISnapshots(oldSnap, newSnap apiSnapshot, oldLabel, newLabel string) apiDiffReport {
	var b apiDiffBuilder
	b.diffFunctions(oldSnap.Functions, newSnap.Functions)
	b.diffClasses(oldSnap.Classes, newSnap.Classes)
	b.diffStructs(oldSnap.Structs, newSnap.Structs)
	b.diffInterfaces(oldSnap.Interfaces, newSnap.Interfaces)
	b.diffEnums(oldSnap.Enums, newSnap.Enums)
	b.diffAliases(oldSnap.TypeAliases, newSnap.TypeAliases)
	b.diffConsts(oldSnap.Constants, newSnap.Constants)
	b.diffVars(oldSnap.Variables, newSnap.Variables)
	changes := b.changes

	sort.SliceStable(changes, func(i, j int) bool {
		if changes[i].Severity != changes[j].Severity {
			return changes[i].Severity == "breaking"
		}
		if changes[i].Symbol != changes[j].Symbol {
			return changes[i].Symbol < changes[j].Symbol
		}
		return changes[i].Kind < changes[j].Kind
	})
	if changes == nil {
		changes = make([]apiChange, 0)
	}
	breaking, nonBreaking := 0, 0
	for _, ch := range changes {
		if ch.Severity == "breaking" {
			breaking++
		} else {
			nonBreaking++
		}
	}
	return apiDiffReport{
		Version:          "1",
		Old:              oldLabel,
		New:              newLabel,
		BreakingCount:    breaking,
		NonBreakingCount: nonBreaking,
		Changes:          changes,
	}
}

func writeAPIDiffText(w io.Writer, r apiDiffReport) {
	if len(r.Changes) == 0 {
		fmt.Fprintln(w, "no API changes")
		return
	}
	for _, ch := range r.Changes {
		tag := "NON-BREAKING"
		if ch.Severity == "breaking" {
			tag = "BREAKING"
		}
		fmt.Fprintf(w, "[%s] %s (%s): %s\n", tag, ch.Symbol, ch.Kind, ch.Message)
	}
	fmt.Fprintf(w, "summary: %d breaking, %d non-breaking\n", r.BreakingCount, r.NonBreakingCount)
}
