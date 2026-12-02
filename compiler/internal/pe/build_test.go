// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package pe

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"neflang.org/nf/internal/x64"
)

const helloMsg = "nef backend is up\n"

// helloExe hand-writes a snippet of machine code, going through kernel32's GetStdHandle/
// WriteFile/ExitProcess to print one line and then exit. It does not touch any layer of nef;
// it only verifies three things: the instruction encoder lands correctly, the PE header is
// assembled correctly, and the import table is read correctly. If any of these three is wrong,
// all the lowering above is written in vain.
func helloExe(t *testing.T) []byte {
	t.Helper()

	a := x64.New()
	var patches []Patch
	mark := func(at, sec, off int) { patches = append(patches, Patch{At: at, Sec: sec, Off: off}) }

	a.Push(x64.RBP)
	a.Mov(x64.RBP, x64.RSP)
	a.AddImm(x64.RSP, -0x40)

	// h = GetStdHandle(-11)
	a.MovImm(x64.RCX, -11)
	mark(a.MovLoadRIP(x64.RAX), SecIAT, 0)
	a.CallReg(x64.RAX)

	// WriteFile(h, msg, len, NULL, NULL)
	a.Mov(x64.RCX, x64.RAX)
	mark(a.LeaRIP(x64.RDX), SecData, 0)
	a.MovImm(x64.R8, int64(len(helloMsg)))
	a.Xor(x64.R9, x64.R9)
	a.Xor(x64.RAX, x64.RAX)
	a.MovStore(x64.RBP, -0x20, x64.RAX)
	mark(a.MovLoadRIP(x64.RAX), SecIAT, 1)
	a.CallReg(x64.RAX)

	// ExitProcess(0)
	a.MovImm(x64.RCX, 0)
	mark(a.MovLoadRIP(x64.RAX), SecIAT, 2)
	a.CallReg(x64.RAX)
	a.Ret()

	code, err := a.Finish()
	if err != nil {
		t.Fatalf("代码没落出来：%v", err)
	}
	exe, err := Build(Layout{
		Code:  code,
		Data:  []byte(helloMsg),
		Entry: 0,
		Imports: []Import{
			{DLL: "kernel32.dll", Name: "GetStdHandle"},
			{DLL: "kernel32.dll", Name: "WriteFile"},
			{DLL: "kernel32.dll", Name: "ExitProcess"},
		},
		Patches: patches,
	})
	if err != nil {
		t.Fatalf("the PE did not assemble: %v", err)
	}
	return exe
}

func TestSmokeHello(t *testing.T) {
	path := filepath.Join(t.TempDir(), "smoke.exe")
	if err := os.WriteFile(path, helloExe(t), 0o755); err != nil {
		t.Fatalf("写文件失败：%v", err)
	}
	out, err := exec.Command(path).CombinedOutput()
	if err != nil {
		t.Fatalf("the product cannot run: %v, output %q", err, out)
	}
	if string(out) != helloMsg {
		t.Fatalf("the output is wrong: got %q, want %q", out, helloMsg)
	}
}

// twoDllImports is an import table that "asks two modules at the same time". ntdll is placed
// first to see real segmentation: previously this table had only one module, and whether or not
// to segment made no difference. ntdll and kernel32 are both modules already loaded in every
// process on every Windows machine, so this one does not rely on runtime preconditions like
// WSAStartup.
var twoDllImports = []Import{
	{DLL: "ntdll.dll", Name: "RtlGetVersion"},
	{DLL: "kernel32.dll", Name: "ExitProcess"},
}

// twoDllCode hand-writes two imports: the first position reads the address of that ntdll
// function into rax (no call - it wants a struct pointer as an argument; giving one at random
// would crash on the spot, and what this one proves is not whether it can be called); the second
// position exits with kernel32's ExitProcess(0). If the process starts, it proves the loader
// filled every slot in both descriptors with an address:
// to start (0xC0000139), so the exit code never reaches 0.
func twoDllCode(t *testing.T) ([]byte, []Patch) {
	t.Helper()

	a := x64.New()
	var patches []Patch
	a.Push(x64.RBP)
	a.Mov(x64.RBP, x64.RSP)
	a.AddImm(x64.RSP, -0x40)

	at := a.MovLoadRIP(x64.RAX)
	patches = append(patches, Patch{At: at, Sec: SecIAT, Off: 0})

	a.MovImm(x64.RCX, 0)
	at = a.MovLoadRIP(x64.RAX)
	patches = append(patches, Patch{At: at, Sec: SecIAT, Off: 1})
	a.CallReg(x64.RAX)
	a.Ret()

	code, err := a.Finish()
	if err != nil {
		t.Fatalf("代码没落出来：%v", err)
	}
	return code, patches
}

// TestTwoDllsMakeTwoDescriptors covers the multi-module import shape: the import table used to hold
// only one DLL (`dllName` was hardcoded and one descriptor emitted), so for winsock to be included
// the executable (an actual run), and debug/pe reads two modules with one function each.
func TestTwoDllsMakeTwoDescriptors(t *testing.T) {
	code, patches := twoDllCode(t)
	exe, err := Build(Layout{
		Code:    code,
		Data:    []byte("两个模块\n"),
		Entry:   0,
		Imports: twoDllImports,
		Patches: patches,
	})
	if err != nil {
		t.Fatalf("两个 DLL 的导入没装起来：%v", err)
	}

	path := filepath.Join(t.TempDir(), "two_dll.exe")
	if err := os.WriteFile(path, exe, 0o755); err != nil {
		t.Fatalf("写文件失败：%v", err)
	}
	out, err := exec.Command(path).CombinedOutput()
	if err != nil {
		t.Fatalf("两个 DLL 的产物跑不起来：%v，输出 %q", err, out)
	}
	if len(out) != 0 {
		t.Fatalf("这一条不该印任何东西，实际 %q", out)
	}

	got := walkImports(t, exe)
	want := []struct {
		dll   string
		names []string
	}{
		{"ntdll.dll", []string{"RtlGetVersion"}},
		{"kernel32.dll", []string{"ExitProcess"}},
	}
	if len(got) != len(want) {
		t.Fatalf("导入表应该有几个模块就写几个描述符：要 %d，实际 %d", len(want), len(got))
	}
	for i, w := range want {
		if got[i].dll != w.dll {
			t.Fatalf("第 %d 个描述符指的是 %s，要的是 %s", i, got[i].dll, w.dll)
		}
		if strings.Join(got[i].names, ",") != strings.Join(w.names, ",") {
			t.Fatalf("%s 那一串函数是 %v，要的是 %v", w.dll, got[i].names, w.names)
		}
	}
	f, err := pe.NewFile(bytes.NewReader(exe))
	if err != nil {
		t.Fatalf("debug/pe 不认这份产物：%v", err)
	}
	oh, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok {
		t.Fatal("可选头没被认成 PE32+")
	}
	// One descriptor per module, followed by an all-zero terminator: two modules mean 3×20 bytes
	if d := oh.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_IMPORT]; d.Size != uint32((len(want)+1)*descSize) {
		t.Fatalf("导入表目录的长度是 %d 字节，两个模块该是 %d", d.Size, (len(want)+1)*descSize)
	}
}

// walkImports reads the import table the way the loader does: data directory 1 points to the
// descriptor array, one per module with a zero terminator; +12 in a descriptor is the module name
// and +0 is the RVA of the "one function name per slot" string list (each slot has a two-byte hint first).
//
// Correctness at this layer can only be judged on bytes, and Go's debug/pe does not export the
// import table (it has no such field), so this walks it directly.
func walkImports(t *testing.T, exe []byte) []struct {
	dll   string
	names []string
} {
	t.Helper()
	type entry = struct {
		dll   string
		names []string
	}
	f, err := pe.NewFile(bytes.NewReader(exe))
	if err != nil {
		t.Fatalf("debug/pe 不认这份产物：%v", err)
	}
	oh, ok := f.OptionalHeader.(*pe.OptionalHeader64)
	if !ok {
		t.Fatal("可选头没被认成 PE32+")
	}
	dir := oh.DataDirectory[pe.IMAGE_DIRECTORY_ENTRY_IMPORT]
	if dir.VirtualAddress == 0 || dir.Size == 0 {
		t.Fatal("导入表目录没指东西")
	}
	rva := func(at uint32) int {
		for _, s := range f.Sections {
			h := s.SectionHeader
			if at >= h.VirtualAddress && at-h.VirtualAddress < h.Size {
				return int(h.Offset) + int(at-h.VirtualAddress)
			}
		}
		t.Fatalf("RVA %x 落在哪个段里没找到", at)
		return -1
	}
	z := func(at int) string {
		end := bytes.IndexByte(exe[at:], 0)
		if end < 0 {
			t.Fatalf("%d 往后读不到结尾的 0", at)
		}
		return string(exe[at : at+end])
	}

	var out []entry
	for i := 0; i*descSize < int(dir.Size); i++ {
		base := rva(dir.VirtualAddress) + i*descSize
		ipt := binary.LittleEndian.Uint32(exe[base:])
		nameAt := binary.LittleEndian.Uint32(exe[base+12:])
		if ipt == 0 && nameAt == 0 {
			break // the all-zero terminator
		}
		e := entry{dll: z(rva(nameAt))}
		for k := 0; ; k++ {
			thunk := binary.LittleEndian.Uint32(exe[rva(ipt)+k*thunkSize:])
			if thunk == 0 {
				break
			}
			e.names = append(e.names, z(rva(thunk)+2)) // the name comes after the two-byte hint
		}
		out = append(out, e)
	}
	return out
}

// TestJitSlotsCarryTheirModule covers the "run directly in memory" path: no loader patches imports
// for us, so the host (fillImports in cmd/nf) must ask the right DLL using each slot's own module name.
func TestJitSlotsCarryTheirModule(t *testing.T) {
	code, patches := twoDllCode(t)
	img, err := Jit(Layout{Code: code, Data: []byte("两个模块\n"), Entry: 0, Imports: twoDllImports, Patches: patches})
	if err != nil {
		t.Fatalf("两个 DLL 的映像摆不出来：%v", err)
	}
	if len(img.Iat) != 2 {
		t.Fatalf("导入表应该有 %d 格，实际 %d", len(twoDllImports), len(img.Iat))
	}
	for i, want := range twoDllImports {
		if img.Iat[i].DLL != want.DLL || img.Iat[i].Name != want.Name {
			t.Fatalf("第 %d 格是 %s!%s，要的是 %s!%s", i, img.Iat[i].DLL, img.Iat[i].Name, want.DLL, want.Name)
		}
	}
}

// table is written as given.
func layoutWith(imports ...Import) Layout {
	return Layout{Code: []byte{0xC3}, Entry: 0, Imports: imports}
}

// TestSameDllSplitIntoTwoRunsIsRefused covers "names from the same DLL must stay consecutive".
// Inserting another module's name in between would produce two descriptors pointing at the same
// executable - this must be reported when generating the import table, not left for run time.
func TestSameDllSplitIntoTwoRunsIsRefused(t *testing.T) {
	const want = "import names for kernel32.dll are split into two runs: names from the same DLL must be adjacent"
	split := layoutWith(
		Import{DLL: "kernel32.dll", Name: "WriteFile"},
		Import{DLL: "ntdll.dll", Name: "NtCurrentTeb"},
		Import{DLL: "kernel32.dll", Name: "ExitProcess"},
	)
	if _, err := Build(split); err == nil || err.Error() != want {
		t.Fatalf("Build 交回的是 %v，要的是整句 %q", err, want)
	}
	// The direct-execution path checks the same constraint: the same code should not run but fail to produce a file
	if _, err := Jit(split); err == nil || err.Error() != want {
		t.Fatalf("Jit 交回的是 %v，要的是整句 %q", err, want)
	}
}

// TestImportWithoutModuleIsRefused covers the other end: an omitted module name must not default to kernel32.
func TestImportWithoutModuleIsRefused(t *testing.T) {
	const want = "import WriteFile has no DLL name"
	_, err := Build(layoutWith(Import{Name: "WriteFile"}))
	if err == nil || err.Error() != want {
		t.Fatalf("Build 交回的是 %v，要的是整句 %q", err, want)
	}
}

// TestPatchOutsideTheImportTableIsRefused covers bounds checking of import-table indices:
// table" and carried on, producing an invalid patched address.
func TestPatchOutsideTheImportTableIsRefused(t *testing.T) {
	const want = "code references IAT slot 3 but the table has only 2 slots"
	lay := layoutWith(Import{DLL: "kernel32.dll", Name: "WriteFile"}, Import{DLL: "kernel32.dll", Name: "ExitProcess"})
	lay.Code = []byte{0xC3, 0, 0, 0, 0}
	lay.Patches = []Patch{{At: 1, Sec: SecIAT, Off: 3}}
	if _, err := Build(lay); err == nil || err.Error() != want {
		t.Fatalf("Build 交回的是 %v，要的是整句 %q", err, want)
	}
	if _, err := Jit(lay); err == nil || err.Error() != want {
		t.Fatalf("Jit 交回的是 %v，要的是整句 %q", err, want)
	}
}
