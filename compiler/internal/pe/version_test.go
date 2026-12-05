// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package pe

import (
	"encoding/binary"
	"strings"
	"testing"
)

type rawSection struct {
	name        string
	virtualSize uint32
	rva         uint32
	rawSize     uint32
	rawOffset   uint32
	chars       uint32
}

type rawPE struct {
	machine       uint16
	sectionCount  uint16
	optionalSize  uint16
	coffChars     uint16
	magic         uint16
	sizeOfImage   uint32
	sizeOfHeaders uint32
	dllChars      uint16
	dirCount      uint32
	resourceRVA   uint32
	resourceSize  uint32
	importRVA     uint32
	importSize    uint32
	sections      []rawSection
}

// readRawPE parses the DOS stub, COFF header, PE32+ optional header and section
// table directly, so a test never passes just because debug/pe also tolerates
// a malformed structure.
func readRawPE(t *testing.T, exe []byte) rawPE {
	t.Helper()
	var out rawPE
	if len(exe) < 0x40 || string(exe[:2]) != "MZ" {
		t.Fatalf("missing DOS signature")
	}
	lfa := int(binary.LittleEndian.Uint32(exe[0x3C:]))
	if err := requireRange(exe, lfa, 24); err != nil {
		t.Fatal(err)
	}
	if string(exe[lfa:lfa+4]) != "PE\x00\x00" {
		t.Fatalf("missing PE signature at %#x", lfa)
	}
	coff := lfa + 4
	out.machine = binary.LittleEndian.Uint16(exe[coff:])
	out.sectionCount = binary.LittleEndian.Uint16(exe[coff+2:])
	out.optionalSize = binary.LittleEndian.Uint16(exe[coff+16:])
	out.coffChars = binary.LittleEndian.Uint16(exe[coff+18:])
	opt := coff + 20
	if err := requireRange(exe, opt, int(out.optionalSize)); err != nil {
		t.Fatal(err)
	}
	out.magic = binary.LittleEndian.Uint16(exe[opt:])
	out.sizeOfImage = binary.LittleEndian.Uint32(exe[opt+56:])
	out.sizeOfHeaders = binary.LittleEndian.Uint32(exe[opt+60:])
	out.dllChars = binary.LittleEndian.Uint16(exe[opt+70:])
	out.dirCount = binary.LittleEndian.Uint32(exe[opt+108:])
	if out.optionalSize < 0x70+3*8 || out.dirCount < 3 {
		t.Fatalf("optional header has no resource data directory: size=%d count=%d", out.optionalSize, out.dirCount)
	}
	out.importRVA = binary.LittleEndian.Uint32(exe[opt+0x70+8:])
	out.importSize = binary.LittleEndian.Uint32(exe[opt+0x70+12:])
	out.resourceRVA = binary.LittleEndian.Uint32(exe[opt+0x70+16:])
	out.resourceSize = binary.LittleEndian.Uint32(exe[opt+0x70+20:])
	table := opt + int(out.optionalSize)
	for i := 0; i < int(out.sectionCount); i++ {
		at := table + i*40
		if err := requireRange(exe, at, 40); err != nil {
			t.Fatal(err)
		}
		out.sections = append(out.sections, rawSection{
			name:        strings.TrimRight(string(exe[at:at+8]), "\x00"),
			virtualSize: binary.LittleEndian.Uint32(exe[at+8:]),
			rva:         binary.LittleEndian.Uint32(exe[at+12:]),
			rawSize:     binary.LittleEndian.Uint32(exe[at+16:]),
			rawOffset:   binary.LittleEndian.Uint32(exe[at+20:]),
			chars:       binary.LittleEndian.Uint32(exe[at+36:]),
		})
	}
	return out
}

func (p rawPE) section(t *testing.T, name string) rawSection {
	t.Helper()
	for _, s := range p.sections {
		if s.name == name {
			return s
		}
	}
	t.Fatalf("section %q is missing", name)
	return rawSection{}
}

func (p rawPE) offset(t *testing.T, rva uint32) int {
	t.Helper()
	for _, s := range p.sections {
		span := s.virtualSize
		if s.rawSize > span {
			span = s.rawSize
		}
		if rva >= s.rva && rva-s.rva < span {
			return int(s.rawOffset) + int(rva-s.rva)
		}
	}
	t.Fatalf("RVA %#x is outside every section", rva)
	return -1
}

func versionTestExe(t *testing.T, version string) []byte {
	t.Helper()
	exe, err := Build(Layout{
		Code:    []byte{0xC3},
		Entry:   0,
		Imports: []Import{{DLL: "kernel32.dll", Name: "ExitProcess"}},
		VersionInfo: VersionInfo{
			Version:          version,
			OriginalFilename: "hello.exe",
		},
	})
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	return exe
}

func TestVersionResourceHeaders(t *testing.T) {
	exe := versionTestExe(t, "1.2.3.4")
	p := readRawPE(t, exe)
	if p.machine != 0x8664 || p.magic != 0x20B || p.optionalSize != 240 || p.coffChars&0x2 == 0 {
		t.Fatalf("unexpected COFF/optional header: machine=%#x magic=%#x size=%d chars=%#x",
			p.machine, p.magic, p.optionalSize, p.coffChars)
	}
	if p.sectionCount != 3 || len(p.sections) != 3 {
		t.Fatalf("expected three sections, got %d/%d", p.sectionCount, len(p.sections))
	}
	wantSection := []struct {
		name  string
		chars uint32
	}{
		{".text", 0x60000020},
		{".data", 0xC0000040},
		{".rsrc", 0x40000040},
	}
	for i, want := range wantSection {
		got := p.sections[i]
		if got.name != want.name || got.chars != want.chars {
			t.Errorf("section %d is %q/%#x, want %q/%#x", i, got.name, got.chars, want.name, want.chars)
		}
	}
	for _, s := range p.sections {
		if s.rva%memAlign != 0 || s.rawOffset%fileAlign != 0 || s.rawSize%fileAlign != 0 {
			t.Errorf("section %q is not aligned: rva=%#x raw=%#x size=%#x", s.name, s.rva, s.rawOffset, s.rawSize)
		}
		if s.rawOffset+s.rawSize > uint32(len(exe)) {
			t.Errorf("section %q raw range is outside the file", s.name)
		}
	}
	if p.dllChars&0x0100 == 0 || p.dllChars&0x0020 != 0 {
		t.Fatalf("DLL characteristics are %#x, want NX_COMPAT without DYNAMIC_BASE", p.dllChars)
	}
	for _, s := range p.sections {
		if s.name == ".reloc" {
			t.Fatal("ASLR is disabled; .reloc must not be emitted")
		}
	}
	rsrc := p.section(t, ".rsrc")
	if p.resourceRVA != rsrc.rva || p.resourceSize != rsrc.virtualSize {
		t.Fatalf("resource directory is %#x:%d, .rsrc is %#x:%d",
			p.resourceRVA, p.resourceSize, rsrc.rva, rsrc.virtualSize)
	}
	if got := uint32(p.offset(t, p.resourceRVA)); got != rsrc.rawOffset {
		t.Fatalf("resource RVA maps to file offset %#x, .rsrc starts at %#x", got, rsrc.rawOffset)
	}
	if p.importRVA == 0 || p.importSize == 0 {
		t.Fatal("import directory was lost while adding .rsrc")
	}
	if got := (p.resourceRVA + p.resourceSize + memAlign - 1) / memAlign * memAlign; got != p.sizeOfImage {
		t.Fatalf("SizeOfImage is %#x, want %#x", p.sizeOfImage, got)
	}
	if p.sizeOfHeaders != rsrc.rawOffset-rsrc.rawSize {
		t.Fatalf("SizeOfHeaders is %#x, .text starts at %#x", p.sizeOfHeaders, rsrc.rawOffset-rsrc.rawSize)
	}
}

func TestVersionResourceTreeAndFields(t *testing.T) {
	tests := []struct {
		version string
		nums    [4]uint16
	}{
		{"1.2.3.4", [4]uint16{1, 2, 3, 4}},
		{"dev", [4]uint16{}},
		{"v0.4.0", [4]uint16{0, 4, 0, 0}},
		{"v1.0.0", [4]uint16{1, 0, 0, 0}},
	}
	for _, tc := range tests {
		t.Run(tc.version, func(t *testing.T) {
			exe := versionTestExe(t, tc.version)
			p := readRawPE(t, exe)
			rsrc := p.section(t, ".rsrc")
			at := int(rsrc.rawOffset)
			if got := binary.LittleEndian.Uint32(exe[at+rsrcTypeDirOffset+16:]); got != rtVersion {
				t.Fatalf("root resource type is %d, want RT_VERSION", got)
			}
			if got := binary.LittleEndian.Uint32(exe[at+rsrcTypeDirOffset+20:]); got != 0x80000018 {
				t.Fatalf("root resource offset is %#x", got)
			}
			if got := binary.LittleEndian.Uint32(exe[at+rsrcNameDirOffset+16:]); got != 1 {
				t.Fatalf("resource name id is %d, want 1", got)
			}
			if got := binary.LittleEndian.Uint32(exe[at+rsrcNameDirOffset+20:]); got != 0x80000030 {
				t.Fatalf("name directory offset is %#x", got)
			}
			if got := binary.LittleEndian.Uint32(exe[at+rsrcLangDirOffset+16:]); got != resourceLangID {
				t.Fatalf("resource language id is %#x", got)
			}
			entry := at + rsrcDataOff
			wantRVA := p.resourceRVA + rsrcBlobOff
			if got := binary.LittleEndian.Uint32(exe[entry:]); got != wantRVA {
				t.Fatalf("resource data offset is %#x, want RVA %#x", got, wantRVA)
			}
			if got := rsrcBlobOff + int(binary.LittleEndian.Uint32(exe[entry+4:])); got != int(p.resourceSize) {
				t.Fatalf("resource data ends at %#x, directory size is %#x", got, p.resourceSize)
			}

			info, err := ParseVersionResource(exe)
			if err != nil {
				t.Fatalf("ParseVersionResource failed: %v", err)
			}
			if info.Version != tc.version {
				t.Errorf("FileVersion string is %q, want %q", info.Version, tc.version)
			}
			if info.ProductName != "NF Language" || info.FileDescription == "" ||
				info.CompanyName == "" || info.LegalCopyright == "" ||
				info.OriginalFilename != "hello.exe" {
				t.Errorf("string table is incomplete: %+v", info)
			}
			if info.FileVersion != tc.nums || info.ProductVersion != tc.nums {
				t.Errorf("numeric versions are %v/%v, want %v", info.FileVersion, info.ProductVersion, tc.nums)
			}
			blob := exe[at+rsrcBlobOff : at+int(p.resourceSize)]
			if got := binary.LittleEndian.Uint32(blob[align4(6+32):]); got != 0xFEEF04BD {
				t.Fatalf("VS_FIXEDFILEINFO signature is %#x", got)
			}
		})
	}
}

func TestVersionNumbersFillThreePartValues(t *testing.T) {
	for _, raw := range []string{"dev", "1.2.3.4.5", "1.2.3.x", "65536.0.0.0"} {
		if got := versionNumbers(raw); got != [4]uint16{} {
			t.Errorf("versionNumbers(%q) = %v, want 0.0.0.0", raw, got)
		}
	}
	for raw, want := range map[string][4]uint16{
		"1.2.3":   {1, 2, 3, 0},
		"v1.0.0":  {1, 0, 0, 0},
		"4.3.2.1": {4, 3, 2, 1},
	} {
		if got := versionNumbers(raw); got != want {
			t.Errorf("versionNumbers(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestHelloExeCarriesReadableVersionResource(t *testing.T) {
	exe := helloExe(t)
	info, err := ParseVersionResource(exe)
	if err != nil {
		t.Fatalf("runnable hello.exe has no parseable version resource: %v", err)
	}
	if info.Version != "0.0.0.0" {
		t.Fatalf("default version is %q, want 0.0.0.0", info.Version)
	}
}
