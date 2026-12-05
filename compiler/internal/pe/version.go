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

package pe

import (
	"bytes"
	debugpe "debug/pe"
	"encoding/binary"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf16"
)

// VersionInfo is the standard RT_VERSION payload written into the .rsrc section.
// Version is the human-readable string kept in the FileVersion and ProductVersion
// string values; the numeric VS_FIXEDFILEINFO fields are derived from it.
type VersionInfo struct {
	Version          string
	FileDescription  string
	ProductName      string
	CompanyName      string
	OriginalFilename string
	LegalCopyright   string
	FileVersion      [4]uint16
	ProductVersion   [4]uint16
}

// Resource layout: three directory levels (type, name, language), followed by one
// IMAGE_RESOURCE_DATA_ENTRY and the VS_VERSIONINFO blob. Offsets inside the resource
// directory are relative to the start of .rsrc; the data entry's OffsetToData is an
// image-wide RVA, which is what the Windows loader and the version APIs expect.
const (
	rsrcDirSize       = 16
	rsrcDirEntrySize  = 8
	rsrcDataEntrySize = 16

	rsrcTypeDirOffset = 0x00
	rsrcNameDirOffset = 0x18
	rsrcLangDirOffset = 0x30
	rsrcDataOff       = 0x48
	rsrcBlobOff       = 0x58

	rtVersion        = 16
	resourceNameID   = 1
	resourceLangID   = 0x0409
	resourceCodePage = 0x04B0
)

// VersionBlob returns the VS_VERSIONINFO payload for one VersionInfo, without the .rsrc
// directory around it. The release tool uses it to attach a version resource to the Go-built
// nf.exe; the compiler's own PE writer uses buildVersionResource, which wraps this blob.
func VersionBlob(info VersionInfo) []byte {
	return buildVSVersionInfo(normalizeVersionInfo(info))
}

// normalizeVersionInfo fills the defaults and derives the two numeric version
// tuples from the readable version string. Anything that is not exactly four
// decimal segments (each fitting in 16 bits) degrades to 0.0.0.0; the original
// readable spelling is still kept in the string values.
func normalizeVersionInfo(info VersionInfo) VersionInfo {
	if strings.TrimSpace(info.Version) == "" {
		info.Version = "0.0.0.0"
	}
	if info.FileDescription == "" {
		info.FileDescription = "NF Language Executable"
	}
	if info.ProductName == "" {
		info.ProductName = "NF Language"
	}
	if info.CompanyName == "" {
		info.CompanyName = "NF Language Project"
	}
	if info.OriginalFilename == "" {
		info.OriginalFilename = "app.exe"
	}
	if info.LegalCopyright == "" {
		info.LegalCopyright = "Copyright 2026 Feng Tao (Nate)"
	}
	nums := versionNumbers(info.Version)
	info.FileVersion = nums
	info.ProductVersion = nums
	return info
}

func versionNumbers(raw string) [4]uint16 {
	s := strings.TrimSpace(raw)
	if len(s) > 0 && (s[0] == 'v' || s[0] == 'V') {
		s = s[1:]
	}
	parts := strings.Split(s, ".")
	// The language versions are three parts (v1.0.0); the fourth numeric field is zero.
	if len(parts) == 3 {
		parts = append(parts, "0")
	}
	if len(parts) != 4 {
		return [4]uint16{}
	}
	var out [4]uint16
	for i, part := range parts {
		if part == "" {
			return [4]uint16{}
		}
		n, err := strconv.ParseUint(part, 10, 16)
		if err != nil {
			return [4]uint16{}
		}
		out[i] = uint16(n)
	}
	return out
}

// buildVersionResource emits the complete .rsrc blob with a single RT_VERSION
// resource in en-US. VS_FIXEDFILEINFO and the StringFileInfo/VarFileInfo trees
// use the UTF-16 and DWORD alignment rules the Windows loader expects.
func buildVersionResource(info VersionInfo, rsrcRVA uint32) []byte {
	blob := buildVSVersionInfo(normalizeVersionInfo(info))
	out := make([]byte, rsrcBlobOff+len(blob))
	writeResourceDir(out, rsrcTypeDirOffset, rtVersion, rsrcNameDirOffset|0x80000000)
	writeResourceDir(out, rsrcNameDirOffset, resourceNameID, rsrcLangDirOffset|0x80000000)
	writeResourceDir(out, rsrcLangDirOffset, resourceLangID, rsrcDataOff)
	writeResourceDataEntry(out[rsrcDataOff:], rsrcRVA+rsrcBlobOff, uint32(len(blob)))
	copy(out[rsrcBlobOff:], blob)
	return out
}

func writeResourceDir(b []byte, at int, id uint32, toData uint32) {
	binary.LittleEndian.PutUint16(b[at+12:], 0) // no named entries
	binary.LittleEndian.PutUint16(b[at+14:], 1) // one ID entry
	binary.LittleEndian.PutUint32(b[at+16:], id)
	binary.LittleEndian.PutUint32(b[at+20:], toData)
}

func writeResourceDataEntry(b []byte, offset, size uint32) {
	binary.LittleEndian.PutUint32(b[0:], offset)
	binary.LittleEndian.PutUint32(b[4:], size)
	binary.LittleEndian.PutUint32(b[8:], resourceCodePage)
	binary.LittleEndian.PutUint32(b[12:], 0)
}

// blobBuilder writes little-endian fields and keeps every nested version
// structure aligned to a 32-bit boundary.
type blobBuilder struct{ b []byte }

func (w *blobBuilder) u16(v uint16) {
	w.b = append(w.b, byte(v), byte(v>>8))
}

func (w *blobBuilder) u32(v uint32) {
	var tmp [4]byte
	binary.LittleEndian.PutUint32(tmp[:], v)
	w.b = append(w.b, tmp[:]...)
}

func (w *blobBuilder) wide(s string) {
	for _, u := range utf16.Encode([]rune(s)) {
		w.u16(u)
	}
	w.u16(0)
}

func (w *blobBuilder) pad4() {
	for len(w.b)%4 != 0 {
		w.b = append(w.b, 0)
	}
}

func (w *blobBuilder) patchLength(at int) {
	binary.LittleEndian.PutUint16(w.b[at:], uint16(len(w.b)-at))
}

func buildVSVersionInfo(info VersionInfo) []byte {
	w := &blobBuilder{}
	start := len(w.b)
	w.u16(0)  // wLength, patched below
	w.u16(52) // wValueLength: sizeof(VS_FIXEDFILEINFO)
	w.u16(0)  // wType: binary data
	w.wide("VS_VERSION_INFO")
	w.pad4()
	w.u32(0xFEEF04BD) // dwSignature
	w.u32(0x00010000) // dwStrucVersion
	w.u32(uint32(info.FileVersion[0])<<16 | uint32(info.FileVersion[1]))
	w.u32(uint32(info.FileVersion[2])<<16 | uint32(info.FileVersion[3]))
	w.u32(uint32(info.ProductVersion[0])<<16 | uint32(info.ProductVersion[1]))
	w.u32(uint32(info.ProductVersion[2])<<16 | uint32(info.ProductVersion[3]))
	w.u32(0x3F)       // dwFileFlagsMask
	w.u32(0)          // dwFileFlags
	w.u32(0x00040000) // VOS__WINDOWS32
	w.u32(0x00000001) // VFT_APP
	w.u32(0)          // dwFileSubtype
	w.u32(0)          // dwFileDateMS
	w.u32(0)          // dwFileDateLS
	w.pad4()

	writeStringFileInfo(w, info)
	writeVarFileInfo(w)
	w.patchLength(start)
	return w.b
}

func writeStringFileInfo(w *blobBuilder, info VersionInfo) {
	start := len(w.b)
	w.u16(0)
	w.u16(0)
	w.u16(1) // wType: text data
	w.wide("StringFileInfo")
	w.pad4()

	table := len(w.b)
	w.u16(0)
	w.u16(0)
	w.u16(1)
	w.wide(fmt.Sprintf("%04X%04X", resourceLangID, resourceCodePage))
	w.pad4()
	writeStringValue(w, "FileDescription", info.FileDescription)
	writeStringValue(w, "FileVersion", info.Version)
	writeStringValue(w, "InternalName", info.ProductName)
	writeStringValue(w, "LegalCopyright", info.LegalCopyright)
	writeStringValue(w, "OriginalFilename", info.OriginalFilename)
	writeStringValue(w, "ProductName", info.ProductName)
	writeStringValue(w, "ProductVersion", info.Version)
	writeStringValue(w, "CompanyName", info.CompanyName)
	w.patchLength(table)
	w.patchLength(start)
}

func writeStringValue(w *blobBuilder, key, value string) {
	start := len(w.b)
	w.u16(0)
	w.u16(uint16(len(utf16.Encode([]rune(value))) + 1)) // includes the terminating NUL
	w.u16(1)
	w.wide(key)
	w.pad4()
	w.wide(value)
	w.pad4()
	w.patchLength(start)
}

func writeVarFileInfo(w *blobBuilder) {
	start := len(w.b)
	w.u16(0)
	w.u16(0)
	w.u16(1)
	w.wide("VarFileInfo")
	w.pad4()

	variable := len(w.b)
	w.u16(0)
	w.u16(4)
	w.u16(0) // wType: binary data
	w.wide("Translation")
	w.pad4()
	w.u32(uint32(resourceCodePage)<<16 | resourceLangID)
	w.patchLength(variable)
	w.patchLength(start)
}

// ParseVersionResource reads the RT_VERSION blob back from a linked executable.
// It follows the same three-level resource tree the writer emits and returns
// both the fixed numeric fields and the printable string table.
func ParseVersionResource(exe []byte) (VersionInfo, error) {
	var zero VersionInfo
	f, err := debugpe.NewFile(bytes.NewReader(exe))
	if err != nil {
		return zero, err
	}
	oh, ok := f.OptionalHeader.(*debugpe.OptionalHeader64)
	if !ok {
		return zero, fmt.Errorf("resource parsing requires a PE32+ image")
	}
	dir := oh.DataDirectory[debugpe.IMAGE_DIRECTORY_ENTRY_RESOURCE]
	section := f.Section(".rsrc")
	if section == nil {
		return zero, fmt.Errorf("image has no .rsrc section")
	}
	sectionData, err := section.Data()
	if err != nil {
		return zero, err
	}
	if dir.VirtualAddress < section.VirtualAddress ||
		dir.VirtualAddress-section.VirtualAddress >= uint32(len(sectionData)) {
		return zero, fmt.Errorf("resource directory RVA %#x is outside .rsrc", dir.VirtualAddress)
	}
	base := int(section.Offset)
	if err := requireRange(exe, base+int(dir.VirtualAddress-section.VirtualAddress), rsrcDataOff+rsrcDataEntrySize); err != nil {
		return zero, err
	}
	resBase := base + int(dir.VirtualAddress-section.VirtualAddress)
	typeDir := followResourceDir(exe, resBase, resBase, rtVersion)
	if typeDir < 0 {
		return zero, fmt.Errorf("RT_VERSION directory is missing")
	}
	nameDir := followResourceDir(exe, resBase, typeDir, resourceNameID)
	if nameDir < 0 {
		return zero, fmt.Errorf("version resource name directory is missing")
	}
	dataEntry := followResourceDataEntry(exe, resBase, nameDir, resourceLangID)
	if dataEntry < 0 {
		return zero, fmt.Errorf("version resource data entry is missing")
	}
	offset := binary.LittleEndian.Uint32(exe[dataEntry:])
	size := int(binary.LittleEndian.Uint32(exe[dataEntry+4:]))
	if offset < section.VirtualAddress || offset-section.VirtualAddress >= uint32(len(sectionData)) {
		return zero, fmt.Errorf("version resource RVA %#x is outside .rsrc", offset)
	}
	blobOff := base + int(offset-section.VirtualAddress)
	if err := requireRange(exe, blobOff, size); err != nil {
		return zero, err
	}
	return parseVSVersionInfo(exe[blobOff : blobOff+size])
}

func followResourceDir(exe []byte, resBase, at int, wantID uint32) int {
	entry := at + rsrcDirSize
	if requireRange(exe, entry, rsrcDirEntrySize) != nil ||
		binary.LittleEndian.Uint32(exe[entry:]) != wantID {
		return -1
	}
	to := binary.LittleEndian.Uint32(exe[entry+4:])
	if to&0x80000000 == 0 {
		return -1
	}
	return resBase + int(to&0x7FFFFFFF)
}

func followResourceDataEntry(exe []byte, resBase, at int, wantID uint32) int {
	entry := at + rsrcDirSize
	if requireRange(exe, entry, rsrcDirEntrySize) != nil ||
		binary.LittleEndian.Uint32(exe[entry:]) != wantID {
		return -1
	}
	to := binary.LittleEndian.Uint32(exe[entry+4:])
	if to&0x80000000 != 0 {
		return -1
	}
	return resBase + int(to)
}

func requireRange(b []byte, at, size int) error {
	if at < 0 || size < 0 || at > len(b) || size > len(b)-at {
		return fmt.Errorf("resource range %#x+%d is outside the image", at, size)
	}
	return nil
}

func parseVSVersionInfo(blob []byte) (VersionInfo, error) {
	var info VersionInfo
	if len(blob) < 6 {
		return info, fmt.Errorf("VS_VERSIONINFO is too short")
	}
	length := int(binary.LittleEndian.Uint16(blob))
	valueLength := int(binary.LittleEndian.Uint16(blob[2:]))
	if length > len(blob) || valueLength != 52 {
		return info, fmt.Errorf("invalid VS_VERSIONINFO header: wLength=%d wValueLength=%d", length, valueLength)
	}
	key, used, err := readWideString(blob, 6)
	if err != nil || key != "VS_VERSION_INFO" {
		return info, fmt.Errorf("invalid VS_VERSIONINFO key %q", key)
	}
	fixed := align4(6 + used)
	if err := requireRange(blob, fixed, 52); err != nil {
		return info, err
	}
	if sig := binary.LittleEndian.Uint32(blob[fixed:]); sig != 0xFEEF04BD {
		return info, fmt.Errorf("VS_FIXEDFILEINFO signature is %#x", sig)
	}
	info.FileVersion = [4]uint16{
		uint16(binary.LittleEndian.Uint32(blob[fixed+8:]) >> 16),
		uint16(binary.LittleEndian.Uint32(blob[fixed+8:])),
		uint16(binary.LittleEndian.Uint32(blob[fixed+12:]) >> 16),
		uint16(binary.LittleEndian.Uint32(blob[fixed+12:])),
	}
	info.ProductVersion = [4]uint16{
		uint16(binary.LittleEndian.Uint32(blob[fixed+16:]) >> 16),
		uint16(binary.LittleEndian.Uint32(blob[fixed+16:])),
		uint16(binary.LittleEndian.Uint32(blob[fixed+20:]) >> 16),
		uint16(binary.LittleEndian.Uint32(blob[fixed+20:])),
	}
	strings := map[string]string{}
	var translation uint32
	for at := align4(fixed + 52); at < length; {
		if err := requireRange(blob, at, 6); err != nil {
			return info, err
		}
		childLen := int(binary.LittleEndian.Uint16(blob[at:]))
		if childLen < 6 || childLen > length-at {
			return info, fmt.Errorf("invalid version child length %d at %#x", childLen, at)
		}
		childKey, used, err := readWideString(blob, at+6)
		if err != nil {
			return info, err
		}
		childAt := align4(at + 6 + used)
		switch childKey {
		case "StringFileInfo":
			if err := parseStringFileInfo(blob[at:at+childLen], childAt-at, strings); err != nil {
				return info, err
			}
		case "VarFileInfo":
			translation, err = parseVarFileInfo(blob[at:at+childLen], childAt-at)
			if err != nil {
				return info, err
			}
		}
		at += childLen
	}
	info.Version = strings["FileVersion"]
	info.FileDescription = strings["FileDescription"]
	info.ProductName = strings["ProductName"]
	info.CompanyName = strings["CompanyName"]
	info.OriginalFilename = strings["OriginalFilename"]
	info.LegalCopyright = strings["LegalCopyright"]
	if translation != uint32(resourceCodePage)<<16|resourceLangID {
		return info, fmt.Errorf("unexpected translation %#x", translation)
	}
	return info, nil
}

func parseStringFileInfo(blob []byte, children int, out map[string]string) error {
	for at := children; at < len(blob); {
		if err := requireRange(blob, at, 6); err != nil {
			return err
		}
		length := int(binary.LittleEndian.Uint16(blob[at:]))
		if length < 6 || length > len(blob)-at {
			return fmt.Errorf("invalid StringTable length %d", length)
		}
		key, used, err := readWideString(blob, at+6)
		if err != nil {
			return err
		}
		if key != fmt.Sprintf("%04X%04X", resourceLangID, resourceCodePage) {
			return fmt.Errorf("unexpected StringTable key %q", key)
		}
		for entry := align4(at + 6 + used); entry < at+length; {
			if err := requireRange(blob, entry, 6); err != nil {
				return err
			}
			entryLen := int(binary.LittleEndian.Uint16(blob[entry:]))
			if entryLen < 6 || entryLen > at+length-entry {
				return fmt.Errorf("invalid String entry length %d", entryLen)
			}
			name, nameUsed, err := readWideString(blob, entry+6)
			if err != nil {
				return err
			}
			valueLen := int(binary.LittleEndian.Uint16(blob[entry+2:]))
			valueAt := align4(entry + 6 + nameUsed)
			value, _, err := readWideString(blob, valueAt)
			if err != nil {
				return err
			}
			if valueLen != len(utf16.Encode([]rune(value)))+1 {
				return fmt.Errorf("String entry %q value length is %d", name, valueLen)
			}
			out[name] = value
			entry += entryLen
		}
		at += length
	}
	return nil
}

func parseVarFileInfo(blob []byte, children int) (uint32, error) {
	if err := requireRange(blob, children, 6); err != nil {
		return 0, err
	}
	key, used, err := readWideString(blob, children+6)
	if err != nil || key != "Translation" {
		return 0, fmt.Errorf("invalid Translation variable key %q", key)
	}
	valueAt := align4(children + 6 + used)
	if err := requireRange(blob, valueAt, 4); err != nil {
		return 0, err
	}
	return binary.LittleEndian.Uint32(blob[valueAt:]), nil
}

func readWideString(b []byte, at int) (string, int, error) {
	for i := at; i+1 < len(b); i += 2 {
		u := binary.LittleEndian.Uint16(b[i:])
		if u == 0 {
			units := make([]uint16, 0, (i-at)/2)
			for j := at; j < i; j += 2 {
				units = append(units, binary.LittleEndian.Uint16(b[j:]))
			}
			return string(utf16.Decode(units)), i + 2 - at, nil
		}
	}
	return "", 0, fmt.Errorf("unterminated UTF-16 string at %#x", at)
}

func align4(v int) int { return (v + 3) &^ 3 }
