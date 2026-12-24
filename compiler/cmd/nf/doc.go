// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/parser"
)

type docReport struct {
	Version      string           `json:"version"`
	FilesScanned int              `json:"files_scanned"`
	TotalBlocks  int              `json:"total_blocks"`
	Passed       int              `json:"passed"`
	Failed       int              `json:"failed"`
	Skipped      int              `json:"skipped"`
	Results      []docBlockResult `json:"results"`
}

type docBlockResult struct {
	File        string            `json:"file"`
	Line        int               `json:"line"` // 1-based line of opening fence in the Markdown file
	Fence       string            `json:"fence"`
	Mode        string            `json:"mode"`   // "check" | "expect_fail" | "skip"
	Status      string            `json:"status"` // "pass" | "fail" | "skip"
	Diagnostics []checkDiagnostic `json:"diagnostics"`
}

type docBlock struct {
	File      string
	FenceLine int // 1-based line of opening fence
	CodeLine  int // 1-based line of first code line
	Fence     string
	Mode      string
	Code      string
}

func cmdDoc(args []string) int {
	return runDoc(args, os.Stdout, os.Stderr)
}

func runDoc(args []string, stdout, stderr io.Writer) int {
	p, err := parseCLI(args, []cliFlag{
		{Name: "--format", TakesVal: true},
	}, false)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	if p.Help {
		fmt.Fprint(stdout, subHelps["doc"])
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
	if len(p.Pos) == 0 {
		fmt.Fprintln(stderr, "usage: nf doc [--format text|json] <file.md|dir>...")
		return 2
	}

	files, err := collectDocFiles(p.Pos)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}

	rep := docReport{
		Version:      "1",
		FilesScanned: len(files),
		Results:      make([]docBlockResult, 0),
	}

	for _, file := range files {
		raw, rerr := os.ReadFile(filepath.FromSlash(file))
		if rerr != nil {
			fmt.Fprintf(stderr, "cannot read %s: %v\n", file, rerr)
			return 1
		}
		blocks := extractDocBlocks(file, string(raw))
		for idx, blk := range blocks {
			res := checkDocBlock(blk, idx+1)
			rep.TotalBlocks++
			switch res.Status {
			case "pass":
				rep.Passed++
			case "fail":
				rep.Failed++
			case "skip":
				rep.Skipped++
			}
			rep.Results = append(rep.Results, res)
		}
	}

	if format == "json" {
		if err := writeJSONPretty(stdout, rep); err != nil {
			fmt.Fprintf(stderr, "cannot write JSON doc report: %v\n", err)
			return 1
		}
	} else {
		writeDocText(stdout, rep)
	}
	if rep.Failed > 0 {
		return 1
	}
	return 0
}

func collectDocFiles(targets []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, target := range targets {
		cleaned := filepath.FromSlash(target)
		info, err := os.Stat(cleaned)
		if err != nil {
			return nil, fmt.Errorf("cannot access %s: %w", filepath.ToSlash(target), err)
		}
		if !info.IsDir() {
			p := filepath.ToSlash(cleaned)
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
			continue
		}
		err = filepath.WalkDir(cleaned, func(p string, d os.DirEntry, werr error) error {
			if werr != nil {
				return werr
			}
			if d.IsDir() {
				switch d.Name() {
				case ".git", "node_modules", ".vitepress", "dist", "cache":
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(strings.ToLower(d.Name()), ".md") {
				sp := filepath.ToSlash(p)
				if !seen[sp] {
					seen[sp] = true
					out = append(out, sp)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	sort.Strings(out)
	return out, nil
}

func classifyDocFence(info string) (string, bool) {
	trimmed := strings.TrimSpace(info)
	if trimmed == "" {
		return "", false
	}
	fields := strings.Fields(trimmed)
	lang := strings.ToLower(fields[0])
	rest := ""
	if len(fields) > 1 {
		rest = strings.ToLower(strings.Join(fields[1:], " "))
	}
	switch lang {
	case "nf", "nef":
		if strings.Contains(rest, "ignore") || strings.Contains(rest, "skip") || strings.Contains(rest, "frag") {
			return "skip", true
		}
		if strings.Contains(rest, "compile_fail") || strings.Contains(rest, "bad") {
			return "expect_fail", true
		}
		return "check", true
	case "nf-bad", "nef-bad":
		return "expect_fail", true
	case "nf-frag", "nef-frag", "nf-skip", "nef-skip":
		return "skip", true
	default:
		return "", false
	}
}

func extractDocBlocks(file, content string) []docBlock {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	lines := strings.Split(normalized, "\n")
	var out []docBlock

	inFence := false
	fenceTicks := 0
	var cur docBlock
	var buf []string

	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if !inFence {
			if strings.HasPrefix(trimmed, "```") {
				ticks := 0
				for ticks < len(trimmed) && trimmed[ticks] == '`' {
					ticks++
				}
				info := strings.TrimSpace(trimmed[ticks:])
				if mode, ok := classifyDocFence(info); ok {
					inFence = true
					fenceTicks = ticks
					cur = docBlock{
						File:      filepath.ToSlash(file),
						FenceLine: i + 1,
						CodeLine:  i + 2,
						Fence:     info,
						Mode:      mode,
					}
					buf = buf[:0]
				}
			}
			continue
		}
		if strings.HasPrefix(trimmed, strings.Repeat("`", fenceTicks)) && strings.Trim(trimmed, "`") == "" {
			cur.Code = strings.Join(buf, "\n") + "\n"
			if cur.Mode == "check" && shouldSkipDraftBlock(cur.Code) {
				cur.Mode = "skip"
			}
			out = append(out, cur)
			inFence = false
			continue
		}
		buf = append(buf, line)
	}
	return out
}

func shouldSkipDraftBlock(code string) bool {
	for _, line := range strings.Split(code, "\n") {
		t := strings.TrimSpace(line)
		if t == "" {
			continue
		}
		if strings.HasPrefix(t, "//") {
			if strings.Contains(t, "语法草案") || strings.Contains(t, "命令草案") || strings.Contains(strings.ToLower(t), "nf:ignore") {
				return true
			}
			continue
		}
		break
	}
	return false
}

func checkDocBlock(blk docBlock, index int) docBlockResult {
	res := docBlockResult{
		File:        blk.File,
		Line:        blk.FenceLine,
		Fence:       blk.Fence,
		Mode:        blk.Mode,
		Diagnostics: make([]checkDiagnostic, 0),
	}
	if blk.Mode == "skip" {
		res.Status = "skip"
		return res
	}
	virtualFile := fmt.Sprintf("%s#block%d.nf", blk.File, index)
	var diags []checkDiagnostic

	toks, lerr := lexer.Lex(blk.Code)
	if lerr != nil {
		line, col, msg := blk.CodeLine, 1, lerr.Error()
		if le, ok := lerr.(*lexer.Error); ok {
			line = blk.CodeLine + le.Line - 1
			col = le.Col
			msg = le.Msg
		}
		diags = append(diags, newCheckDiagnostic("lex", blk.File, line, col, msg))
	} else {
		f, perr := parser.Parse(virtualFile, toks)
		if perr != nil {
			line, col, msg := blk.CodeLine, 1, perr.Error()
			if pe, ok := perr.(*parser.Error); ok {
				line = blk.CodeLine + pe.Line - 1
				col = pe.Col
				msg = pe.Msg
			}
			diags = append(diags, newCheckDiagnostic("parse", blk.File, line, col, msg))
		} else {
			prog := &check.Program{Entry: virtualFile, Files: []*ast.File{f}}
			errs, _ := check.RunWithFacts(prog, false)
			sort.SliceStable(errs, func(i, j int) bool { return errs[i].Error() < errs[j].Error() })
			for _, e := range errs {
				diags = append(diags, newCheckDiagnostic("check", blk.File, blk.CodeLine+e.Line-1, e.Col, e.Msg))
			}
		}
	}

	if blk.Mode == "expect_fail" {
		if len(diags) > 0 {
			res.Status = "pass"
			return res
		}
		res.Status = "fail"
		res.Diagnostics = append(res.Diagnostics, newCheckDiagnostic("doc", blk.File, blk.FenceLine, 1,
			"expected nf-bad example to fail static checking, but it compiled without errors"))
		return res
	}

	if len(diags) == 0 {
		res.Status = "pass"
		return res
	}
	res.Status = "fail"
	res.Diagnostics = diags
	return res
}

func writeDocText(w io.Writer, rep docReport) {
	for _, r := range rep.Results {
		if r.Status != "fail" {
			continue
		}
		fmt.Fprintf(w, "FAIL %s:%d (```%s)\n", r.File, r.Line, r.Fence)
		for _, d := range r.Diagnostics {
			fmt.Fprintf(w, "  %s:%d:%d: [%s] %s\n", d.File, d.Line, d.Col, d.Stage, d.Message)
		}
	}
	fmt.Fprintf(w, "checked %d block(s) across %d file(s): %d passed, %d failed, %d skipped\n",
		rep.TotalBlocks, rep.FilesScanned, rep.Passed, rep.Failed, rep.Skipped)
}
