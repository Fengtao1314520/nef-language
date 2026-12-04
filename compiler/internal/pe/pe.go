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

// Package pe seals the code and data emitted by the backend into a Windows x64 executable.
// It depends on one import library, kernel32.dll, and does not link a C runtime. ASLR is
// switched off (DYNAMIC_BASE is not set in DllCharacteristics), so the file carries no .reloc
// section either - the product runs on its own and needs nothing installed on this machine.
package pe

import (
	"encoding/binary"
	"fmt"
)

// Section numbers: where a RIP-relative displacement is meant to point.
const (
	SecCode = 0
	SecData = 1
	SecIAT  = 2 // import address table slot; Off is the import index
)

// Patch is one RIP-relative displacement still waiting to be filled in: At is its place
// inside Code, Sec+Off point at the target.
type Patch struct {
	At  int
	Sec int
	Off int
}

// Import is one imported symbol: the function name being asked for and the module it lives
// in. There used to be only a name array here, with the module name hardcoded to kernel32; the
// network layer added ws2_32.dll and winhttp.dll, so the module name now travels
// with every symbol. Names from the same DLL have to stay adjacent - the PE import table uses
// one descriptor per DLL, so assembly cuts the table run by run (see runsOf).
type Import struct {
	DLL  string
	Name string
}

// Layout is the input of one link.
type Layout struct {
	Code        []byte
	Data        []byte
	Entry       int      // entry point offset within Code
	Imports     []Import // each entry is "which function in which module", ordered by code reference
	Patches     []Patch
	VersionInfo VersionInfo // version data for the RT_VERSION resource emitted in .rsrc
}

const (
	fileAlign = 0x200
	memAlign  = 0x1000
	imageBase = 0x140000000
	textRVA   = 0x1000

	// One import descriptor is 20 bytes, followed by an all-zero terminator; one thunk slot is 8 bytes.
	descSize  = 20
	thunkSize = 8

	// StackReserve is the call stack available to the program, 8 MiB. Two places read it: the
	// product header writes this number, and the thread started by `nf file.nf` requests the
	// same amount - so the same code faces the same boundary whether run directly or as a
	// product, and both report "call stack too deep".
	StackReserve = 0x800000
)

// Build returns the bytes of the whole .exe.
func Build(l Layout) ([]byte, error) {
	if len(l.Imports) == 0 {
		return nil, fmt.Errorf("no imports: cannot build a PE file")
	}
	runs, err := runsOf(l.Imports)
	if err != nil {
		return nil, err
	}
	plan, tailSize := planImports(l.Imports, runs)
	data := make([]byte, len(l.Data)+tailSize)
	copy(data, l.Data)
	tail := data[len(l.Data):]
	writeImportTail(tail, l.Imports, plan)

	codeRVA := uint32(textRVA)
	dataRVA := uint32(align(uint64(textRVA)+uint64(len(l.Code)), memAlign))
	rsrcRVA := uint32(align(uint64(dataRVA)+uint64(len(data)), memAlign))
	rsrc := buildVersionResource(l.VersionInfo, rsrcRVA)
	sizeOfImage := uint32(align(uint64(rsrcRVA)+uint64(len(rsrc)), memAlign))
	iatRVA := dataRVA + uint32(len(l.Data))

	patchImports(tail, l.Imports, plan, iatRVA)

	for _, p := range l.Patches {
		var target uint32
		switch p.Sec {
		case SecCode:
			target = codeRVA + uint32(p.Off)
		case SecData:
			target = dataRVA + uint32(p.Off)
		case SecIAT:
			if p.Off < 0 || p.Off >= len(l.Imports) {
				return nil, fmt.Errorf("code references IAT slot %d but the table has only %d slots", p.Off, len(l.Imports))
			}
			target = iatRVA + uint32(plan.at[p.Off])
		default:
			return nil, fmt.Errorf("unknown section number %d", p.Sec)
		}
		if p.At+4 > len(l.Code) {
			return nil, fmt.Errorf("patch site %d is outside the code section", p.At+4)
		}
		rel := int64(target) - int64(codeRVA+uint32(p.At)+4)
		binary.LittleEndian.PutUint32(l.Code[p.At:], uint32(int32(rel)))
	}

	hdrSize := uint32(align(64+4+20+240+3*40, fileAlign))
	textRaw := uint32(align(uint64(len(l.Code)), fileAlign))
	dataRaw := uint32(align(uint64(len(data)), fileAlign))
	rsrcRaw := uint32(align(uint64(len(rsrc)), fileAlign))
	dataOff := hdrSize + textRaw
	rsrcOff := dataOff + dataRaw
	out := make([]byte, hdrSize)

	copy(out, "MZ")
	binary.LittleEndian.PutUint32(out[0x3C:], 64)

	o := 64
	copy(out[o:], "PE\x00\x00")
	o += 4
	binary.LittleEndian.PutUint16(out[o:], 0x8664)    // AMD64
	binary.LittleEndian.PutUint16(out[o+2:], 3)       // .text, .data and .rsrc
	binary.LittleEndian.PutUint16(out[o+16:], 240)    // optional header size
	binary.LittleEndian.PutUint16(out[o+18:], 0x0022) // executable image | 32-bit machine
	o += 20

	oh := o
	binary.LittleEndian.PutUint16(out[oh:], 0x020B) // PE32+; 0x10b is the 32-bit magic, which the loader rejects
	binary.LittleEndian.PutUint16(out[oh+2:], 14)
	binary.LittleEndian.PutUint32(out[oh+4:], uint32(align(uint64(len(l.Code)), fileAlign)))
	binary.LittleEndian.PutUint32(out[oh+8:], dataRaw+rsrcRaw)
	binary.LittleEndian.PutUint32(out[oh+16:], codeRVA+uint32(l.Entry))
	binary.LittleEndian.PutUint32(out[oh+20:], codeRVA)
	binary.LittleEndian.PutUint64(out[oh+24:], imageBase)
	binary.LittleEndian.PutUint32(out[oh+32:], memAlign)
	binary.LittleEndian.PutUint32(out[oh+36:], fileAlign)
	binary.LittleEndian.PutUint16(out[oh+40:], 6) // minimum OS version
	binary.LittleEndian.PutUint16(out[oh+48:], 6) // minimum subsystem version
	binary.LittleEndian.PutUint32(out[oh+56:], sizeOfImage)
	binary.LittleEndian.PutUint32(out[oh+60:], hdrSize)
	binary.LittleEndian.PutUint16(out[oh+68:], 3)            // console subsystem
	binary.LittleEndian.PutUint16(out[oh+70:], 0x0100)       // NX_COMPAT; DYNAMIC_BASE not set, so no .reloc needed
	binary.LittleEndian.PutUint64(out[oh+72:], StackReserve) // call stack: see the constant above
	binary.LittleEndian.PutUint64(out[oh+80:], 0x1000)
	binary.LittleEndian.PutUint64(out[oh+88:], 0x100000)
	binary.LittleEndian.PutUint64(out[oh+96:], 0x1000)
	binary.LittleEndian.PutUint32(out[oh+108:], 16)
	// Data directory 1 = import table, pointing at the descriptor array: one per DLL, with an all-zero terminator
	binary.LittleEndian.PutUint32(out[oh+0x70+8:], iatRVA+uint32(plan.descBase))
	binary.LittleEndian.PutUint32(out[oh+0x70+12:], uint32((len(plan.runs)+1)*descSize))
	// Data directory 2 = resource table, pointing at the RT_VERSION tree in .rsrc
	binary.LittleEndian.PutUint32(out[oh+0x70+16:], rsrcRVA)
	binary.LittleEndian.PutUint32(out[oh+0x70+20:], uint32(len(rsrc)))

	putSection(out, oh+240, ".text", uint32(len(l.Code)), codeRVA, textRaw, hdrSize, 0x60000020)
	putSection(out, oh+280, ".data", uint32(len(data)), dataRVA, dataRaw, dataOff, 0xC0000040)
	putSection(out, oh+320, ".rsrc", uint32(len(rsrc)), rsrcRVA, rsrcRaw, rsrcOff, 0x40000040)

	out = append(out, l.Code...)
	out = pad(out, int(dataOff))
	out = append(out, data...)
	out = pad(out, int(rsrcOff))
	out = append(out, rsrc...)
	return pad(out, int(rsrcOff+rsrcRaw)), nil
}

// IatSlot is one place in the import table of an image that runs directly in memory: At is
// that place, and DLL plus Name say which module the system function to be filled in belongs to
// and what it is called. No loader fills these in for us, so the host asks each module for the
// address itself.
type IatSlot struct {
	At   int
	DLL  string
	Name string
}

// Image is a layout that can run straight out of memory: Bytes is the whole block, Entry
// the offset of the entry point inside it, Iat who each import slot should be filled with, and
// DataAt the start of the data section - which the host needs when it wants to write into
// static data.
type Image struct {
	Bytes  []byte
	Entry  int
	Iat    []IatSlot
	DataAt int
}

// Jit arranges the same code and data into an image that runs directly in memory:
// no PE header, and no import name table or descriptors. Code still starts at 0 and data still
// at align(len(code)), the same distance between the two sections as in the PE file, so every
// rip-relative displacement is computed by Build's algorithm and no second rule is needed.
func Jit(l Layout) (Image, error) {
	var out Image
	if len(l.Imports) == 0 {
		return out, fmt.Errorf("no imports: cannot build an image")
	}
	dataOff := int(align(uint64(len(l.Code)), memAlign))
	iatOff := dataOff + len(l.Data)
	// The in-memory path has no loader to read descriptors, so the import table is a flat run of
	// slots; the "same DLL names must be adjacent" constraint is still checked so the same code
	// that runs in memory can also be written out as a file.
	if _, err := runsOf(l.Imports); err != nil {
		return out, err
	}
	img := make([]byte, align(uint64(iatOff+len(l.Imports)*8), memAlign))
	copy(img, l.Code)
	copy(img[dataOff:], l.Data)
	for _, p := range l.Patches {
		var target int
		switch p.Sec {
		case SecCode:
			target = p.Off
		case SecData:
			target = dataOff + p.Off
		case SecIAT:
			if p.Off < 0 || p.Off >= len(l.Imports) {
				return out, fmt.Errorf("code references IAT slot %d but the table has only %d slots", p.Off, len(l.Imports))
			}
			target = iatOff + p.Off*8
		default:
			return out, fmt.Errorf("unknown section number %d", p.Sec)
		}
		if p.At+4 > len(l.Code) {
			return out, fmt.Errorf("patch site %d is outside the code section", p.At+4)
		}
		rel := int64(target) - int64(p.At+4)
		binary.LittleEndian.PutUint32(img[p.At:], uint32(int32(rel)))
	}
	var iat []IatSlot
	for i, imp := range l.Imports {
		iat = append(iat, IatSlot{At: iatOff + i*8, DLL: imp.DLL, Name: imp.Name})
	}
	return Image{Bytes: img, Entry: l.Entry, Iat: iat, DataAt: dataOff}, nil
}

func putSection(out []byte, at int, name string, virtSize, rva, rawSize, rawPtr, chars uint32) {
	copy(out[at:at+8], name)
	binary.LittleEndian.PutUint32(out[at+8:], virtSize)
	binary.LittleEndian.PutUint32(out[at+12:], rva)
	binary.LittleEndian.PutUint32(out[at+16:], rawSize)
	binary.LittleEndian.PutUint32(out[at+20:], rawPtr)
	binary.LittleEndian.PutUint32(out[at+36:], chars)
}

// importRun is the tail layout of one run of imports belonging to the same DLL.
type importRun struct {
	dll        string
	first      int // index of this run's first name in Imports
	n          int // number of names in this run
	iatOff     int // this run's import address table: n slots plus one zero terminator
	iptOff     int // this run's name table (OriginalFirstThunk), same length
	descOff    int // this run's single descriptor
	dllNameOff int // this run's single module name
}

// importPlan is the layout of the import structure at the tail of .data. Laying it out once
// and recording the offsets lets both writing and patching follow the same plan; otherwise two
// places compute separately, one byte apart, and the whole PE fails to load. at and names are
// indexed by the position in Imports: the code patches by "which slot", and where that slot
// lands at the tail is computed here. Once the names are split into runs, the two are no longer
// the same number, so this mapping has to be crossed.
type importPlan struct {
	runs     []importRun
	at       []int
	names    []int
	descBase int
	size     int
}

// runsOf cuts the imports so that names from the same DLL stay in one run. If a name from
// another module is interleaved and the run is cut in two, the same module gets two descriptors
// - the loader does not merge them for us, it only reads the one module name written in each
// descriptor, so the checker reports it on the spot.
func runsOf(imports []Import) ([]importRun, error) {
	var runs []importRun
	for i, imp := range imports {
		if imp.DLL == "" {
			return nil, fmt.Errorf("import %s has no DLL name", imp.Name)
		}
		if n := len(runs); n > 0 && runs[n-1].dll == imp.DLL {
			runs[n-1].n++
			continue
		}
		for _, r := range runs {
			if r.dll == imp.DLL {
				return nil, fmt.Errorf("import names for %s are split into two runs: names from the same DLL must be adjacent", imp.DLL)
			}
		}
		runs = append(runs, importRun{dll: imp.DLL, first: i, n: 1})
	}
	return runs, nil
}

func planImports(imports []Import, runs []importRun) (importPlan, int) {
	p := importPlan{runs: runs, at: make([]int, len(imports)), names: make([]int, len(imports))}
	cur := 0
	for k := range p.runs {
		p.runs[k].iatOff = cur
		cur += (p.runs[k].n + 1) * thunkSize
	}
	for k := range p.runs {
		p.runs[k].iptOff = cur
		cur += (p.runs[k].n + 1) * thunkSize
	}
	p.descBase = cur
	for k := range p.runs {
		p.runs[k].descOff = cur
		cur += descSize
	}
	cur += descSize // all-zero terminator after the descriptor array
	for k := range p.runs {
		r := &p.runs[k]
		for j := 0; j < r.n; j++ {
			i := r.first + j
			p.at[i] = r.iatOff + j*thunkSize
			p.names[i] = cur
			cur += int(align(uint64(2+len(imports[i].Name)+1), 2))
		}
	}
	for k := range p.runs {
		p.runs[k].dllNameOff = cur
		cur += int(align(uint64(len(p.runs[k].dll)+1), 2))
	}
	p.size = cur
	return p, cur
}

func writeImportTail(b []byte, funcs []Import, p importPlan) []byte {
	// The two hint bytes stay 0: for name-based imports they are only a hint
	for i, f := range funcs {
		copy(b[p.names[i]+2:], f.Name)
	}
	for _, r := range p.runs {
		copy(b[r.dllNameOff:], r.dll)
	}
	return b
}

func patchImports(tail []byte, funcs []Import, p importPlan, iatRVA uint32) {
	for _, r := range p.runs {
		for j := 0; j < r.n; j++ {
			thunk := iatRVA + uint32(p.names[r.first+j])
			binary.LittleEndian.PutUint64(tail[r.iatOff+j*thunkSize:], uint64(thunk))
			binary.LittleEndian.PutUint64(tail[r.iptOff+j*thunkSize:], uint64(thunk))
		}
		// Each table needs a zero terminator: the loader reads 0 and considers the run finished
		binary.LittleEndian.PutUint64(tail[r.iatOff+r.n*thunkSize:], 0)
		binary.LittleEndian.PutUint64(tail[r.iptOff+r.n*thunkSize:], 0)

		d := r.descOff
		binary.LittleEndian.PutUint32(tail[d:], iatRVA+uint32(r.iptOff))        // OriginalFirstThunk
		binary.LittleEndian.PutUint32(tail[d+12:], iatRVA+uint32(r.dllNameOff)) // Name
		binary.LittleEndian.PutUint32(tail[d+16:], iatRVA+uint32(r.iatOff))     // FirstThunk
	}
}

func align(v, a uint64) uint64 { return (v + a - 1) / a * a }

func pad(b []byte, n int) []byte {
	for len(b) < n {
		b = append(b, 0)
	}
	return b
}
