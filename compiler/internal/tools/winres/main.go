// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

//go:build windows

// winres attaches an icon and a version resource to the released nf.exe. Go's linker has no
// resource support, and the compiler's own PE writer only builds programs from scratch, so the
// release step patches the finished executable through the Windows resource API.
//
// Run from compiler/:
//
//	go run ./internal/tools/winres -exe ../release/v1.0.0/nf.exe -ico ../vscode/images/icon.ico \
//	    -version 1.0.0.0 -desc "Nef compiler" -original nf.exe
package main

import (
	"encoding/binary"
	"flag"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"unsafe"

	"neflang.org/nf/internal/pe"
)

const (
	rtIcon      = 3
	rtGroupIcon = 14
	rtVersion   = 16
	langENUS    = 0x0409
)

func main() {
	exe := flag.String("exe", "", "executable to patch")
	ico := flag.String("ico", "", "multi-size .ico file")
	version := flag.String("version", "1.0.0.0", "four-part file version")
	desc := flag.String("desc", "Nef compiler", "FileDescription")
	product := flag.String("product", "Nef Language", "ProductName")
	company := flag.String("company", "NF Language Project", "CompanyName")
	copyright := flag.String("copyright", "Copyright 2026 Feng Tao (Nate)", "LegalCopyright")
	original := flag.String("original", "nf.exe", "OriginalFilename")
	flag.Parse()
	if *exe == "" || *ico == "" {
		fmt.Fprintln(os.Stderr, "winres: -exe and -ico are required")
		os.Exit(2)
	}

	if err := attach(*exe, *ico, pe.VersionInfo{
		Version:          *version,
		FileDescription:  *desc,
		ProductName:      *product,
		CompanyName:      *company,
		LegalCopyright:   *copyright,
		OriginalFilename: *original,
	}); err != nil {
		fmt.Fprintln(os.Stderr, "winres:", err)
		os.Exit(1)
	}
	fmt.Printf("resources attached: %s\n", *exe)
}

func attach(exePath, icoPath string, info pe.VersionInfo) error {
	exeW, err := syscall.UTF16PtrFromString(exePath)
	if err != nil {
		return err
	}
	ico, err := os.ReadFile(icoPath)
	if err != nil {
		return err
	}
	images, group, err := splitIcon(ico)
	if err != nil {
		return err
	}

	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	begin := kernel32.NewProc("BeginUpdateResourceW")
	update := kernel32.NewProc("UpdateResourceW")
	end := kernel32.NewProc("EndUpdateResourceW")

	handle, _, callErr := begin.Call(uintptr(unsafe.Pointer(exeW)), 0)
	if handle == 0 {
		return fmt.Errorf("BeginUpdateResourceW: %v", callErr)
	}
	discard := func(err error) error {
		end.Call(handle, 1) // discard whatever was written so far
		return err
	}
	set := func(kind, name uintptr, data []byte) error {
		var ptr uintptr
		if len(data) > 0 {
			ptr = uintptr(unsafe.Pointer(&data[0]))
		}
		ok, _, callErr := update.Call(handle, kind, name, langENUS, ptr, uintptr(len(data)))
		if ok == 0 {
			return fmt.Errorf("UpdateResourceW(%d,%d): %v", kind, name, callErr)
		}
		runtime.KeepAlive(data)
		return nil
	}
	for i, image := range images {
		if err := set(rtIcon, uintptr(i+1), image); err != nil {
			return discard(err)
		}
	}
	if err := set(rtGroupIcon, 1, group); err != nil {
		return discard(err)
	}
	if err := set(rtVersion, 1, pe.VersionBlob(info)); err != nil {
		return discard(err)
	}
	if ok, _, callErr := end.Call(handle, 0); ok == 0 {
		return fmt.Errorf("EndUpdateResourceW: %v", callErr)
	}
	return nil
}

// splitIcon turns an .ico into its image payloads and the RT_GROUP_ICON directory that names
// them 1..N. Both PNG-compressed and DIB entries are passed through unchanged.
func splitIcon(ico []byte) ([][]byte, []byte, error) {
	if len(ico) < 6 || binary.LittleEndian.Uint16(ico[0:]) != 0 || binary.LittleEndian.Uint16(ico[2:]) != 1 {
		return nil, nil, fmt.Errorf("not an .ico file")
	}
	count := int(binary.LittleEndian.Uint16(ico[4:]))
	if count == 0 || len(ico) < 6+16*count {
		return nil, nil, fmt.Errorf("empty or truncated .ico")
	}
	images := make([][]byte, 0, count)
	group := make([]byte, 6+14*count)
	binary.LittleEndian.PutUint16(group[2:], 1)
	binary.LittleEndian.PutUint16(group[4:], uint16(count))
	for i := 0; i < count; i++ {
		entry := ico[6+16*i:]
		size := int(binary.LittleEndian.Uint32(entry[8:]))
		off := int(binary.LittleEndian.Uint32(entry[12:]))
		if size <= 0 || off < 0 || off+size > len(ico) {
			return nil, nil, fmt.Errorf("icon entry %d is outside the file", i)
		}
		images = append(images, ico[off:off+size])
		out := group[6+14*i:]
		copy(out[0:], entry[0:8]) // width, height, colors, reserved, planes, bit count
		binary.LittleEndian.PutUint32(out[8:], uint32(size))
		binary.LittleEndian.PutUint16(out[12:], uint16(i+1))
	}
	return images, group, nil
}
