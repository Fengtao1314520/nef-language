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

package codegen

import (
	"fmt"

	"neflang.org/nf/internal/pe"
	"neflang.org/nf/internal/runtime"
	"neflang.org/nf/internal/x64"
)

// Linker combines emitted user machine code, prebuilt runtime routines, and
// static data into a standalone Windows x64 PE executable or in-memory JIT image.
//
// User code is emitted first, followed by the runtime code blob; cross-references
// between code, .data, and the PE Import Address Table (IAT) are resolved via
// x64 labels and RIP-relative patch records passed to `pe.Build` or `pe.Jit`.
type Linker struct {
	a       *x64.Asm
	rt      runtime.Blob
	rtLabel map[string]x64.Label
	patches []pe.Patch
	next    x64.Label
	// userRefs records RIP-relative references from user code into runtime-owned .data slots.
	userRefs []runtime.Ref
	// sites records debug checkpoint code offsets in emission order (populated only when Debug is enabled).
	sites []Site
}

// Site maps a lowered `ir.Dbg` checkpoint ID and source location to its byte
// offset in the `.text` section for breakpoints and source-level stepping.
type Site struct {
	ID     int // unique ir.Dbg checkpoint ID
	Func   string
	Offset int // byte offset of the checkpoint's first instruction in .text
	File   string
	Line   int
	Col    int
}

func (l *Linker) noteSite(s Site) { l.sites = append(l.sites, s) }

// Sites returns the recorded debug checkpoint table (empty when debug mode is disabled).
func (l *Linker) Sites() []Site { return l.sites }

// NewLinker constructs a Linker and pre-allocates labels for all runtime routines.
func NewLinker() *Linker {
	rt := runtime.Build()
	l := &Linker{a: x64.New(), rt: rt, rtLabel: map[string]x64.Label{}, next: 1}
	for _, p := range rt.Parts {
		l.rtLabel[p.Name] = l.take()
	}
	return l
}

// Asm returns the underlying x86-64 assembler.
func (l *Linker) Asm() *x64.Asm { return l.a }

// Label allocates a fresh x86-64 branch or function label.
func (l *Linker) Label() x64.Label { return l.take() }

func (l *Linker) take() x64.Label {
	n := l.next
	l.next++
	return n
}

// StoreRtData emits a RIP-relative store of reg into a named runtime .data cell,
// deferring displacement resolution until runtime data offsets are finalized in assemble.
func (l *Linker) StoreRtData(name string, reg int) {
	at := l.a.MovStoreRIP(reg)
	l.userRefs = append(l.userRefs, runtime.Ref{At: at, Kind: runtime.RefData, Name: name})
}

// CallRt emits a direct call to a named runtime routine (such as `@put_int`).
func (l *Linker) CallRt(name string) {
	l.a.Call(l.rtLabel[name])
}

// RtLabel returns the label assigned to a named runtime routine.
func (l *Linker) RtLabel(name string) x64.Label { return l.rtLabel[name] }

// LeaData emits `lea reg, [rip + disp32]` targeting offset `off` in user static data.
func (l *Linker) LeaData(reg, off int) {
	at := l.a.LeaRIP(reg)
	l.patches = append(l.patches, pe.Patch{At: at, Sec: pe.SecData, Off: off})
}

// LoadGlobal emits `mov reg, [rip + disp32]` loading static global slot at `off`.
func (l *Linker) LoadGlobal(reg, off int) {
	at := l.a.MovLoadRIP(reg)
	l.patches = append(l.patches, pe.Patch{At: at, Sec: pe.SecData, Off: off})
}

// StoreGlobal emits `mov [rip + disp32], reg` storing into static global slot at `off`.
func (l *Linker) StoreGlobal(off, reg int) {
	at := l.a.MovStoreRIP(reg)
	l.patches = append(l.patches, pe.Patch{At: at, Sec: pe.SecData, Off: off})
}

// LeaGlobal emits `lea reg, [rip + disp32]` taking the address of static global slot at `off`.
func (l *Linker) LeaGlobal(reg, off int) {
	l.LeaData(reg, off)
}

// StackFloorSet computes the current thread's usable stack floor (`TEB.StackBase - (StackReserve - stackSlack)`)
// and stores it in `[r12 + StStackFloor]` for per-frame stack overflow checks.
func (l *Linker) StackFloorSet() {
	l.a.MovFromTeb(x64.RAX, tebStackBase)
	l.a.AddImm(x64.RAX, -(pe.StackReserve - stackSlack))
	l.a.MovStore(x64.R12, runtime.StStackFloor, x64.RAX)
}

// StateInit calls `@state_init` to allocate and bind the current thread's state block in R12.
func (l *Linker) StateInit() {
	l.a.Call(l.rtLabel["@state_init"])
}

// StoreState writes reg into `[r12 + off]` in the current thread's runtime state block.
func (l *Linker) StoreState(reg int, off int32) {
	l.a.MovStore(x64.R12, off, reg)
}

// StackGuard emits the per-frame stack overflow check (`cmp rsp, [r12 + StStackFloor]; jb @die_stack`)
// immediately after `sub rsp` before any memory write occurs in the new frame.
func (l *Linker) StackGuard() {
	l.a.CmpRspMem(x64.R12, runtime.StStackFloor)
	l.a.Jcc(x64.B, l.rtLabel["@die_stack"])
}

// assemble appends the runtime code and data blobs, collects all RIP-relative
// patches, and produces a `pe.Layout` shared by both PE executable and JIT image builders.
func (l *Linker) assemble(userData []byte, entry int, info pe.VersionInfo) (pe.Layout, error) {
	base := l.a.PC()
	for i, p := range l.rt.Parts {
		l.a.Mark(l.rtLabel[p.Name])
		end := len(l.rt.Code)
		if i+1 < len(l.rt.Parts) {
			end = l.rt.Parts[i+1].Off
		}
		l.a.Append(l.rt.Code[p.Off:end])
	}
	for _, p := range l.rt.Parts {
		for _, r := range p.Refs {
			patch := pe.Patch{At: base + r.At}
			switch r.Kind {
			case runtime.RefData:
				off, ok := l.rt.DataAt[r.Name]
				if !ok {
					return pe.Layout{}, fmt.Errorf("missing runtime data symbol %q", r.Name)
				}
				patch.Sec = pe.SecData
				patch.Off = len(userData) + off
			case runtime.RefIAT:
				patch.Sec = pe.SecIAT
				patch.Off = r.Off
			default:
				return pe.Layout{}, fmt.Errorf("unknown runtime reference kind %d", r.Kind)
			}
			l.patches = append(l.patches, patch)
		}
	}
	for _, r := range l.userRefs {
		if r.Kind != runtime.RefData {
			return pe.Layout{}, fmt.Errorf("unsupported runtime reference kind %d in user code (expected data reference)", r.Kind)
		}
		off, ok := l.rt.DataAt[r.Name]
		if !ok {
			return pe.Layout{}, fmt.Errorf("missing runtime data symbol %q", r.Name)
		}
		l.patches = append(l.patches, pe.Patch{At: r.At, Sec: pe.SecData, Off: len(userData) + off})
	}
	code, err := l.a.Finish()
	if err != nil {
		return pe.Layout{}, err
	}
	data := append(append([]byte{}, userData...), l.rt.Data...)
	imports := make([]pe.Import, 0, len(l.rt.Imports))
	for _, imp := range l.rt.Imports {
		imports = append(imports, pe.Import{DLL: imp.DLL, Name: imp.Name})
	}
	return pe.Layout{
		Code:        code,
		Data:        data,
		Entry:       entry,
		Imports:     imports,
		Patches:     l.patches,
		VersionInfo: info,
	}, nil
}

// Build links userData and emitted code into a standalone Windows x64 PE executable.
func (l *Linker) Build(userData []byte, entry int) ([]byte, error) {
	return l.BuildWithVersion(userData, entry, pe.VersionInfo{})
}

// BuildWithVersion is Build with the version data passed in by the caller, so
// the embedded resource reflects the compiler that produced the executable.
func (l *Linker) BuildWithVersion(userData []byte, entry int, info pe.VersionInfo) ([]byte, error) {
	lay, err := l.assemble(userData, entry, info)
	if err != nil {
		return nil, err
	}
	return pe.Build(lay)
}

// JitImage describes an in-memory executable image, including its entry offset,
// IAT slots to populate with Win32 procedure addresses, and the `cmdW` slot offset
// where the host writes the target program's UTF-16 command line.
type JitImage struct {
	Img   pe.Image
	CmdW  int // byte offset of the `cmdW` pointer cell inside Img.Bytes
	Spare int // trailing bytes reserved for host-side buffers
}

// Jit links userData and emitted code into an in-memory executable image.
func (l *Linker) Jit(userData []byte, entry, spare int) (JitImage, error) {
	lay, err := l.assemble(userData, entry, pe.VersionInfo{})
	if err != nil {
		return JitImage{}, err
	}
	img, err := pe.Jit(lay)
	if err != nil {
		return JitImage{}, err
	}
	cmdW, ok := l.rt.DataAt["cmdW"]
	if !ok {
		return JitImage{}, fmt.Errorf("missing runtime data symbol \"cmdW\"")
	}
	return JitImage{
		Img:   img,
		CmdW:  img.DataAt + len(userData) + cmdW,
		Spare: spare,
	}, nil
}
