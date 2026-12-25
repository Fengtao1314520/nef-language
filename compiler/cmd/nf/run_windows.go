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

// run_windows.go is the `nf hello.nf arg1 arg2` path: compilation finishes in memory and
// the code runs right there, with no intermediate file written. The arrangement is
// exactly the one inside an exe - code first, data after, with the same distance between the
// two sections as in the PE file, so no rip-relative displacement has to be recomputed. Only
// three things differ: no loader fills the import table for us, so every slot is filled with a
// real address from GetProcAddress; the program's command line is not the machine's own (that
// one still says `nf hello.nf`), so this program's own arguments are joined into a
// wide-character command line the Windows way and written into the slot the runtime reserved,
// cmdW; and writing into that memory goes through WriteProcessMemory - the operating system
// owns it, outside Go's jurisdiction. The exit code needs no hand-over from the host: the
// product's tail already calls ExitProcess, and that number is the process's exit code.
package main

import (
	"encoding/binary"
	"fmt"
	"os"
	"syscall"
	"unsafe"

	"neflang.org/nf/internal/check"
	"neflang.org/nf/internal/pe"
	"neflang.org/nf/internal/pkgload"
)

// System calls and a handful of flags, all taken from the kernel32 already loaded on this
// machine - nothing else is loaded.
const (
	memCommitReserve     = 0x3000 // MEM_COMMIT | MEM_RESERVE
	pageExecuteReadWrite = 0x40   // PAGE_EXECUTE_READWRITE
	waitInfinite         = 0xFFFFFFFF
	currentProcess       = ^uintptr(0) // the pseudo-handle returned by GetCurrentProcess
	hostSpare            = 1 << 20     // space reserved after the image for the argument string
	createSuspended      = 0x4         // CREATE_SUSPENDED: start stopped at the entry point, resume once the thread id is known
)

var (
	kernel32             = syscall.NewLazyDLL("kernel32.dll")
	procVirtualAlloc     = kernel32.NewProc("VirtualAlloc")
	procLoadLibrary      = kernel32.NewProc("LoadLibraryW")
	procGetProcAddress   = kernel32.NewProc("GetProcAddress")
	procCreateThread     = kernel32.NewProc("CreateThread")
	procResumeThread     = kernel32.NewProc("ResumeThread")
	procWaitForSingle    = kernel32.NewProc("WaitForSingleObject")
	procWriteProcessMemo = kernel32.NewProc("WriteProcessMemory")
)

// cmdRun compiles the .nf file (or project dir) named by args[0] and executes it directly;
// everything after it counts as the program's arguments.
func cmdRun(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "expected a .nf file or project directory")
		return 2
	}
	return execRunTarget(args[0], args[1:])
}

// cmdRunSub handles the explicit `nf run [flags] <file.nf|dir> [--] [script args...]`.
func cmdRunSub(args []string) int {
	p, err := parseCLI(args, []cliFlag{
		{Name: "--no-cache"},
	}, true)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 2
	}
	if p.Help {
		return printSubHelp("run")
	}
	var target string
	var scriptArgs []string
	if len(p.Pos) > 0 {
		target = p.Pos[0]
		scriptArgs = p.AfterDD
	} else if p.HasDD && len(p.AfterDD) > 0 {
		target = p.AfterDD[0]
		scriptArgs = p.AfterDD[1:]
	} else {
		fmt.Fprintln(os.Stderr, "expected a .nf file or project directory")
		return 2
	}
	return execRunTarget(target, scriptArgs)
}

func execRunTarget(target string, scriptArgs []string) int {
	pk := pkgload.New()
	entry, _, rerr := resolveEntryTarget(target, pk)
	if rerr != nil {
		fmt.Fprintln(os.Stderr, rerr)
		return 1
	}
	prog := &check.Program{Entry: entry}
	seen := map[string]bool{}
	if !load(prog, entry, seen, pk, "") {
		return 1
	}
	l, d, ent, ok := compileChain(prog)
	if !ok {
		return 1
	}
	ji, err := l.Jit(d.User, ent, hostSpare)
	if err != nil {
		fmt.Fprintln(os.Stderr, "cannot create in-memory image:", err)
		return 1
	}
	total := len(ji.Img.Bytes) + hostSpare
	base, _, errno := syscall.SyscallN(procVirtualAlloc.Addr(), 0, uintptr(total), memCommitReserve, pageExecuteReadWrite)
	if base == 0 {
		fmt.Fprintln(os.Stderr, "VirtualAlloc failed:", errno)
		return 1
	}
	if !poke(base, 0, ji.Img.Bytes) {
		fmt.Fprintln(os.Stderr, "cannot copy code into memory")
		return 1
	}
	if code := fillImports(base, ji.Img.Iat); code != 0 {
		return code
	}
	// Put the argument string in the spare area after the image and write its starting address into cmdW: @args then reads only this program's arguments.
	cmd := commandLine(entry, scriptArgs)
	if len(cmd) > hostSpare {
		fmt.Fprintln(os.Stderr, "too many arguments for this build")
		return 1
	}
	at := len(ji.Img.Bytes)
	if !poke(base, at, cmd) || !poke64(base, ji.CmdW, uint64(base)+uint64(at)) {
		fmt.Fprintln(os.Stderr, "cannot write arguments into memory")
		return 1
	}

	// The second field is the stack size for this thread: writing 0 would make it read the value from nf.exe's own header (Go uses 2 MiB),
	// so running the same code directly would exhaust the stack sooner than running the built binary. The language fixes the value in `pe.StackReserve`,
	// which is also what the binary header records; both paths request that much stack so the "stack exhausted" check lands on the same boundary.
	th, _, errno := syscall.SyscallN(procCreateThread.Addr(), 0, uintptr(pe.StackReserve), base+uintptr(ent), 0, 0, 0)
	if th == 0 {
		fmt.Fprintln(os.Stderr, "CreateThread failed:", errno)
		return 1
	}
	// A normal program termination calls ExitProcess itself, so the two lines below are unreachable; reaching them means the program returned without ExitProcess.
	syscall.SyscallN(procWaitForSingle.Addr(), uintptr(th), waitInfinite)
	fmt.Fprintln(os.Stderr, "program returned without calling exit; using exit code 1")
	return 1
}

// poke writes a run of bytes into that memory block, avoiding the step of converting a
// uintptr back into a pointer: the operating system owns that memory, so Go neither knows it
// exists nor can watch over it for us.
func poke(base uintptr, at int, b []byte) bool {
	if len(b) == 0 {
		return true
	}
	var written uintptr
	r, _, _ := syscall.SyscallN(procWriteProcessMemo.Addr(), currentProcess, base+uintptr(at),
		uintptr(unsafe.Pointer(&b[0])), uintptr(len(b)), uintptr(unsafe.Pointer(&written)))
	return r != 0
}

// poke64 writes one 8-byte location - both the import table and cmdW are read in that
// format.
func poke64(base uintptr, at int, v uint64) bool {
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], v)
	return poke(base, at, b[:])
}

// fillImports writes the real address of each system function, slot by slot. A module is
// asked for its handle only once, and after that each symbol only asks for its name. A missing
// name on this machine is a fatal error: the emitted code really does call it, so better to say
// so plainly than let control flow jump into a null address.
func fillImports(base uintptr, iat []pe.IatSlot) int {
	// Use LoadLibraryW rather than GetModuleHandleW: the latter only recognises modules already loaded into this process,
	// and winsock is typically not loaded yet in a process that has never touched the network (both DLLs used here ship with the system).
	// For an already loaded DLL (kernel32) this simply returns its handle again and increments the reference count;
	// the host never returns those references to the OS - they disappear when the process ends, so no unreturned count is left here.
	handles := map[string]uintptr{}
	for _, slot := range iat {
		h, asked := handles[slot.DLL]
		if !asked {
			h, _, _ = syscall.SyscallN(procLoadLibrary.Addr(),
				uintptr(unsafe.Pointer(syscall.StringToUTF16Ptr(slot.DLL))))
			handles[slot.DLL] = h
		}
		if h == 0 {
			fmt.Fprintf(os.Stderr, "system library %s not found\n", slot.DLL)
			return 1
		}
		name := append([]byte(slot.Name), 0)
		addr, _, _ := syscall.SyscallN(procGetProcAddress.Addr(), h, uintptr(unsafe.Pointer(&name[0])))
		if addr == 0 {
			fmt.Fprintf(os.Stderr, "system library %s does not export %s\n", slot.DLL, slot.Name)
			return 1
		}
		if !poke64(base, slot.At, uint64(addr)) {
			fmt.Fprintf(os.Stderr, "cannot patch address of %s\n", slot.Name)
			return 1
		}
	}
	return 0
}

// commandLine joins "script name + arguments" into one Windows-style wide-character command
// line, terminated by a zero. The joining pairs with how @args splits it: the first segment is
// the script name (which @args skips as the program name), every segment is wrapped in
// quotes, a quote inside a segment is preceded by a backslash, and a run of backslashes is
// doubled per the Windows rules. StringToUTF16 appends its own terminating zero to every
// segment, which here would read as "end of command line", so each one is removed and only the
// very last is kept.
func commandLine(script string, program []string) []byte {
	var out []uint16
	push := func(s string) {
		w := syscall.StringToUTF16(s)
		out = append(out, w[:len(w)-1]...)
	}
	push(quoteArg(script))
	for _, a := range program {
		out = append(out, ' ')
		push(quoteArg(a))
	}
	out = append(out, 0)
	bs := make([]byte, len(out)*2)
	for i, u := range out {
		binary.LittleEndian.PutUint16(bs[i*2:], u)
	}
	return bs
}

// quoteArg wraps one argument in the Windows quoting. Without the quotes, an argument
// containing a space would be split into two.
func quoteArg(s string) string {
	var buf []rune
	var bs int
	flush := func(doubled bool) {
		n := bs
		if doubled {
			n *= 2
		}
		for i := 0; i < n; i++ {
			buf = append(buf, '\\')
		}
		bs = 0
	}
	buf = append(buf, '"')
	for _, r := range s {
		switch r {
		case '\\':
			bs++
		case '"':
			flush(true)
			buf = append(buf, '\\', '"')
		default:
			flush(false)
			buf = append(buf, r)
		}
	}
	flush(true) // double trailing backslashes, otherwise the closing quote would be escaped as well
	buf = append(buf, '"')
	return string(buf)
}
