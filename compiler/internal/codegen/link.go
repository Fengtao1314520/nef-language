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
	"sort"

	"neflang.org/nf/internal/pe"
	"neflang.org/nf/internal/runtime"
	"neflang.org/nf/internal/x64"
)

// Linker combines emitted user machine code, reachable prebuilt runtime routines, and
// static data into a standalone Windows x64 PE executable or in-memory JIT image.
//
// User code is emitted first, followed by only the transitively reachable runtime routines;
// cross-references between routines, .data, and the PE Import Address Table (IAT) are
// resolved via x64 labels and RIP-relative patch records passed to `pe.Build` or `pe.Jit`.
type Linker struct {
	a       *x64.Asm
	rt      runtime.Blob
	rtLabel map[string]x64.Label
	usedRt  map[string]bool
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
	l := &Linker{
		a:       x64.New(),
		rt:      rt,
		rtLabel: map[string]x64.Label{},
		usedRt:  map[string]bool{},
		next:    1,
	}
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
	l.usedRt[name] = true
	l.a.Call(l.rtLabel[name])
}

// RtLabel returns the label assigned to a named runtime routine and marks it as referenced.
func (l *Linker) RtLabel(name string) x64.Label {
	l.usedRt[name] = true
	return l.rtLabel[name]
}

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
	l.usedRt["@state_init"] = true
	l.a.Call(l.rtLabel["@state_init"])
}

// StoreState writes reg into `[r12 + off]` in the current thread's runtime state block.
func (l *Linker) StoreState(reg int, off int32) {
	l.a.MovStore(x64.R12, off, reg)
}

// StackGuard emits the per-frame stack overflow check (`cmp rsp, [r12 + StStackFloor]; jb @die_stack`)
// immediately after `sub rsp` before any memory write occurs in the new frame.
func (l *Linker) StackGuard() {
	l.usedRt["@die_stack"] = true
	l.a.CmpRspMem(x64.R12, runtime.StStackFloor)
	l.a.Jcc(x64.B, l.rtLabel["@die_stack"])
}

// reachableRoutines computes the transitive closure of runtime routines reachable from
// user-referenced roots (`l.usedRt`) through `runtime.RefRoutine` edges.
func (l *Linker) reachableRoutines() map[string]bool {
	byName := make(map[string]runtime.Part, len(l.rt.Parts))
	for _, p := range l.rt.Parts {
		byName[p.Name] = p
	}
	kept := make(map[string]bool, len(l.usedRt))
	queue := make([]string, 0, len(l.usedRt))
	for name := range l.usedRt {
		if _, ok := byName[name]; ok && !kept[name] {
			kept[name] = true
			queue = append(queue, name)
		}
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		part := byName[cur]
		for _, r := range part.Refs {
			if r.Kind != runtime.RefRoutine {
				continue
			}
			if _, ok := byName[r.Name]; ok && !kept[r.Name] {
				kept[r.Name] = true
				queue = append(queue, r.Name)
			}
		}
	}
	return kept
}

// KeptRoutines returns the ordered list of runtime routine names retained after
// reachability pruning for this linker instance.
func (l *Linker) KeptRoutines() []string {
	kept := l.reachableRoutines()
	out := make([]string, 0, len(kept))
	for _, p := range l.rt.Parts {
		if kept[p.Name] {
			out = append(out, p.Name)
		}
	}
	return out
}

// assemble appends only reachable runtime routines, compacts the PE import table to
// referenced IAT entries, relocates inter-routine/data/IAT fixups, and produces a
// `pe.Layout` shared by both PE executable and JIT image builders.
func (l *Linker) assemble(userData []byte, entry int, info pe.VersionInfo) (pe.Layout, error) {
	kept := l.reachableRoutines()
	partBase := make(map[string]int, len(kept))
	usedIAT := map[int]bool{}

	for i, p := range l.rt.Parts {
		if !kept[p.Name] {
			continue
		}
		partBase[p.Name] = l.a.PC()
		l.a.Mark(l.rtLabel[p.Name])
		end := len(l.rt.Code)
		if i+1 < len(l.rt.Parts) {
			end = l.rt.Parts[i+1].Off
		}
		l.a.Append(l.rt.Code[p.Off:end])
		for _, r := range p.Refs {
			if r.Kind == runtime.RefIAT {
				usedIAT[r.Off] = true
			}
		}
	}

	// Compact IAT slots while preserving ascending original index order so imports from the
	// same DLL remain contiguous as required by `pe.Build`.
	iatOrder := make([]int, 0, len(usedIAT))
	for slot := range usedIAT {
		iatOrder = append(iatOrder, slot)
	}
	sort.Ints(iatOrder)
	iatRemap := make(map[int]int, len(iatOrder))
	imports := make([]pe.Import, 0, len(iatOrder))
	for _, slot := range iatOrder {
		if slot < 0 || slot >= len(l.rt.Imports) {
			return pe.Layout{}, fmt.Errorf("invalid runtime IAT slot %d", slot)
		}
		iatRemap[slot] = len(imports)
		imp := l.rt.Imports[slot]
		imports = append(imports, pe.Import{DLL: imp.DLL, Name: imp.Name})
	}
	if len(imports) == 0 && len(l.rt.Imports) > 0 {
		imp := l.rt.Imports[0]
		imports = append(imports, pe.Import{DLL: imp.DLL, Name: imp.Name})
	}

	for _, p := range l.rt.Parts {
		if !kept[p.Name] {
			continue
		}
		base := partBase[p.Name]
		for _, r := range p.Refs {
			site := base + (r.At - p.Off)
			patch := pe.Patch{At: site}
			switch r.Kind {
			case runtime.RefData:
				off, ok := l.rt.DataAt[r.Name]
				if !ok {
					return pe.Layout{}, fmt.Errorf("missing runtime data symbol %q", r.Name)
				}
				patch.Sec = pe.SecData
				patch.Off = len(userData) + off
			case runtime.RefIAT:
				newSlot, ok := iatRemap[r.Off]
				if !ok {
					return pe.Layout{}, fmt.Errorf("missing remapped IAT slot %d", r.Off)
				}
				patch.Sec = pe.SecIAT
				patch.Off = newSlot
			case runtime.RefRoutine:
				targetOff, ok := partBase[r.Name]
				if !ok {
					return pe.Layout{}, fmt.Errorf("missing reachable runtime routine %q referenced by %q", r.Name, p.Name)
				}
				patch.Sec = pe.SecCode
				patch.Off = targetOff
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
