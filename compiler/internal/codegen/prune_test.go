// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package codegen_test

import (
	"bytes"
	debugpe "debug/pe"
	"encoding/binary"
	"strings"
	"testing"

	"neflang.org/nf/internal/ast"
	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/codegen"
	"neflang.org/nf/internal/lexer"
	"neflang.org/nf/internal/lower"
	"neflang.org/nf/internal/parser"
	"neflang.org/nf/internal/pe"
	"neflang.org/nf/internal/runtime"
	"neflang.org/nf/internal/x64"
)

// compileOfflinePE compiles NEF source code all the way to PE executable bytes in memory
// without writing or executing any .exe file on disk.
func compileOfflinePE(t *testing.T, src string) ([]byte, *codegen.Linker) {
	t.Helper()
	toks, err := lexer.Lex(src)
	if err != nil {
		t.Fatalf("lex failed: %v", err)
	}
	f, err := parser.Parse("sample.nf", toks)
	if err != nil {
		t.Fatalf("parse failed: %v", err)
	}
	prog := &check.Program{Entry: "sample.nf", Files: []*ast.File{f}}
	errs, facts := check.RunWithFacts(prog, true)
	if len(errs) > 0 {
		t.Fatalf("check failed: %v", errs)
	}
	irProg, err := lower.Run(prog, facts)
	if err != nil {
		t.Fatalf("lower failed: %v", err)
	}
	dataLayout := codegen.BuildData(irProg)
	l := codegen.NewLinker()
	entry, err := codegen.Emit(irProg, l, dataLayout)
	if err != nil {
		t.Fatalf("emit failed: %v", err)
	}
	exe, err := l.Build(dataLayout.User, entry)
	if err != nil {
		t.Fatalf("PE build failed: %v", err)
	}
	return exe, l
}

// parsePEImports parses the PE32+ import directory offline from in-memory PE bytes,
// returning DLL names and `dll!symbol` entries without relying on OS loaders.
func parsePEImports(t *testing.T, exe []byte) (*debugpe.File, map[string]bool, map[string]bool) {
	t.Helper()
	pf, err := debugpe.NewFile(bytes.NewReader(exe))
	if err != nil {
		t.Fatalf("debug/pe failed to parse PE: %v", err)
	}
	oh, ok := pf.OptionalHeader.(*debugpe.OptionalHeader64)
	if !ok {
		t.Fatalf("expected PE32+ OptionalHeader64")
	}
	if oh.Magic != 0x20b {
		t.Fatalf("expected PE32+ magic 0x20b, got 0x%x", oh.Magic)
	}
	if len(pf.Sections) != 3 {
		t.Fatalf("expected 3 sections (.text, .data, .rsrc), got %d", len(pf.Sections))
	}
	dlls := map[string]bool{}
	syms := map[string]bool{}

	// Read .data section bytes and walk IMAGE_IMPORT_DESCRIPTOR entries directly.
	impDir := oh.DataDirectory[debugpe.IMAGE_DIRECTORY_ENTRY_IMPORT]
	if impDir.VirtualAddress == 0 || impDir.Size == 0 {
		t.Fatalf("missing PE import directory")
	}
	var dataSec *debugpe.Section
	for _, s := range pf.Sections {
		if impDir.VirtualAddress >= s.VirtualAddress && impDir.VirtualAddress < s.VirtualAddress+s.VirtualSize {
			dataSec = s
			break
		}
	}
	if dataSec == nil {
		t.Fatalf("import directory RVA 0x%x not inside any section", impDir.VirtualAddress)
	}
	raw, err := dataSec.Data()
	if err != nil {
		t.Fatalf("cannot read .data section: %v", err)
	}
	rvaToOff := func(rva uint32) int {
		return int(rva - dataSec.VirtualAddress)
	}
	readCStr := func(rva uint32) string {
		off := rvaToOff(rva)
		end := off
		for end < len(raw) && raw[end] != 0 {
			end++
		}
		return string(raw[off:end])
	}

	off := rvaToOff(impDir.VirtualAddress)
	for off+20 <= len(raw) {
		origFirstThunk := binary.LittleEndian.Uint32(raw[off:])
		nameRVA := binary.LittleEndian.Uint32(raw[off+12:])
		firstThunk := binary.LittleEndian.Uint32(raw[off+16:])
		if origFirstThunk == 0 && nameRVA == 0 && firstThunk == 0 {
			break
		}
		dllName := strings.ToLower(readCStr(nameRVA))
		dlls[dllName] = true
		thunkRVA := origFirstThunk
		if thunkRVA == 0 {
			thunkRVA = firstThunk
		}
		tOff := rvaToOff(thunkRVA)
		for tOff+8 <= len(raw) {
			entry := binary.LittleEndian.Uint64(raw[tOff:])
			if entry == 0 {
				break
			}
			// Hint/Name entry: 2-byte hint followed by NUL-terminated ASCII symbol name.
			symName := readCStr(uint32(entry) + 2)
			syms[dllName+"!"+symName] = true
			tOff += 8
		}
		off += 20
	}
	return pf, dlls, syms
}

// TestRuntimeRefRoutineExactness verifies that every RefRoutine entry in runtime.Build()
// points to a known Part and matches the pre-pruned signed rel32 displacement in Blob.Code.
func TestRuntimeRefRoutineExactness(t *testing.T) {
	blob := runtime.Build()
	partOff := make(map[string]int, len(blob.Parts))
	for _, p := range blob.Parts {
		partOff[p.Name] = p.Off
	}
	refCount := 0
	for i, p := range blob.Parts {
		end := len(blob.Code)
		if i+1 < len(blob.Parts) {
			end = blob.Parts[i+1].Off
		}
		for _, r := range p.Refs {
			if r.Kind != runtime.RefRoutine {
				continue
			}
			refCount++
			if r.At < p.Off || r.At+4 > end {
				t.Fatalf("routine %s RefRoutine site %d outside [%d, %d)", p.Name, r.At, p.Off, end)
			}
			target, ok := partOff[r.Name]
			if !ok {
				t.Fatalf("routine %s references unknown routine %q", p.Name, r.Name)
			}
			gotDisp := int32(binary.LittleEndian.Uint32(blob.Code[r.At : r.At+4]))
			wantDisp := int32(target - (r.At + 4))
			if gotDisp != wantDisp {
				t.Fatalf("routine %s -> %s at %d: displacement mismatch got %d, want %d", p.Name, r.Name, r.At, gotDisp, wantDisp)
			}
		}
	}
	if refCount == 0 {
		t.Fatalf("expected non-zero RefRoutine entries in runtime.Build()")
	}
}

// TestRuntimePruneOfflinePE validates on-demand routine pruning across minimal, HTTP,
// process, and bare-linker PE images strictly via offline PE parsing (no .exe written or run).
func TestRuntimePruneOfflinePE(t *testing.T) {
	fullBlob := runtime.Build()
	fullCodeBytes := len(fullBlob.Code)

	// 1. Minimal program: `console.print("hello")`
	helloExe, helloLinker := compileOfflinePE(t, `console.print("hello")`)
	pfHello, helloDLLs, helloSyms := parsePEImports(t, helloExe)
	defer pfHello.Close()

	textSec := pfHello.Section(".text")
	if textSec == nil {
		t.Fatalf("missing .text section")
	}
	// Pruned .text must be dramatically smaller than the unpruned full runtime blob.
	if int(textSec.VirtualSize) >= fullCodeBytes/2 {
		t.Fatalf("expected pruned hello .text (%d bytes) to be < 50%% of full runtime code (%d bytes)",
			textSec.VirtualSize, fullCodeBytes)
	}
	t.Logf("hello-world pruning: full runtime code=%d B, pruned .text=%d B, total PE=%d B, kept routines=%d/%d",
		fullCodeBytes, textSec.VirtualSize, len(helloExe), len(helloLinker.KeptRoutines()), len(fullBlob.Parts))

	keptSet := map[string]bool{}
	for _, name := range helloLinker.KeptRoutines() {
		keptSet[name] = true
	}
	for _, want := range []string{"@put_str", "@put_nl", "@write", "@exit", "@state_init", "@die_stack"} {
		if !keptSet[want] {
			t.Errorf("hello-world missing required routine %s", want)
		}
	}
	for _, unwanted := range []string{"@http_begin", "@net_connect", "@bytes_gzip_compress", "@proc_exec", "@thread_start", "@file_read"} {
		if keptSet[unwanted] {
			t.Errorf("hello-world should have pruned unused routine %s", unwanted)
		}
	}
	if !helloDLLs["kernel32.dll"] {
		t.Fatalf("hello-world must import kernel32.dll")
	}
	if helloDLLs["winhttp.dll"] {
		t.Fatalf("hello-world should not import winhttp.dll, got DLLs: %v", helloDLLs)
	}
	for _, unwantedSym := range []string{
		"winhttp.dll!WinHttpOpen",
		"ws2_32.dll!socket",
		"ws2_32.dll!connect",
		"kernel32.dll!CreateProcessW",
		"kernel32.dll!CreateThread",
		"kernel32.dll!CreatePipe",
	} {
		if helloSyms[unwantedSym] {
			t.Errorf("hello-world should have pruned unused import %s", unwantedSym)
		}
	}

	// 2. HTTP program retains winhttp.dll and @http_begin
	httpExe, httpLinker := compileOfflinePE(t, `
let r:Response = http.get("https://example.com")
console.print(r.status)
`)
	pfHTTP, httpDLLs, httpSyms := parsePEImports(t, httpExe)
	defer pfHTTP.Close()
	if !httpDLLs["winhttp.dll"] || !httpSyms["winhttp.dll!WinHttpOpen"] {
		t.Fatalf("HTTP program must retain winhttp.dll!WinHttpOpen, got DLLs=%v", httpDLLs)
	}
	httpKept := map[string]bool{}
	for _, name := range httpLinker.KeptRoutines() {
		httpKept[name] = true
	}
	if !httpKept["@http_begin"] {
		t.Fatalf("HTTP program missing @http_begin")
	}
	if len(httpExe) <= len(helloExe) {
		t.Fatalf("expected HTTP PE (%d B) to be larger than pruned hello PE (%d B)", len(httpExe), len(helloExe))
	}

	// 3. Process program retains @proc_exec, @proc_drain (via leaRoutine), CreateProcessW, CreatePipe, without winhttp.dll
	procExe, procLinker := compileOfflinePE(t, `
let r:ProcessResult = process.exec("cmd.exe", ["/c", "echo", "hi"], 1000)
console.print(r.exit_code)
`)
	pfProc, procDLLs, procSyms := parsePEImports(t, procExe)
	defer pfProc.Close()
	if procDLLs["winhttp.dll"] {
		t.Fatalf("process program should not import winhttp.dll")
	}
	if !procSyms["kernel32.dll!CreateProcessW"] || !procSyms["kernel32.dll!CreatePipe"] {
		t.Fatalf("process program missing CreateProcessW/CreatePipe in kernel32.dll imports")
	}
	procKept := map[string]bool{}
	for _, name := range procLinker.KeptRoutines() {
		procKept[name] = true
	}
	if !procKept["@proc_exec"] || !procKept["@proc_drain"] {
		t.Fatalf("process program missing @proc_exec or @proc_drain (via leaRoutine)")
	}

	// 4. Class program invoking `nef.destroy` still prunes unused OS-handle/HTTP/JSON arms
	classExe, classLinker := compileOfflinePE(t, `
class Box {
    n:int
}
let b:Box = new Box(n: 7)
console.print(b.n)
`)
	pfClass, classDLLs, classSyms := parsePEImports(t, classExe)
	defer pfClass.Close()
	if classDLLs["winhttp.dll"] {
		t.Fatalf("plain class program should not import winhttp.dll")
	}
	if classSyms["kernel32.dll!CreateProcessW"] || classSyms["ws2_32.dll!closesocket"] {
		t.Fatalf("plain class program should not pull process/socket teardown into nef.destroy")
	}
	_ = classLinker

	// 5. Bare linker program calling only @put_int + @out_flush imports ONLY kernel32.dll (no ws2_32.dll, no winhttp.dll)
	bare := codegen.NewLinker()
	a := bare.Asm()
	entry := a.PC()
	a.Push(x64.RBP)
	a.Mov(x64.RBP, x64.RSP)
	a.AddImm(x64.RSP, -0x20)
	bare.StateInit()
	a.MovImm(x64.RCX, 42)
	bare.CallRt("@put_int")
	bare.CallRt("@out_flush")
	a.AddImm(x64.RSP, 0x20)
	a.Pop(x64.RBP)
	a.Ret()
	bareExe, err := bare.BuildWithVersion(nil, entry, pe.VersionInfo{})
	if err != nil {
		t.Fatalf("bare linker PE build failed: %v", err)
	}
	pfBare, bareDLLs, _ := parsePEImports(t, bareExe)
	defer pfBare.Close()
	if len(bareDLLs) != 1 || !bareDLLs["kernel32.dll"] {
		t.Fatalf("expected bare @put_int/@out_flush PE to import only kernel32.dll, got %v", bareDLLs)
	}
}
