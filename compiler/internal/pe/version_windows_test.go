// Copyright 2026 Feng Tao (Nate). Apache-2.0. See LICENSE.

package pe

import (
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"unsafe"
)

// The version resource is read by the system, not by this package. ParseVersionResource
// checks the same bytes the writer produced, so a wrong OffsetToData basis stayed green
// while Explorer showed no version. This test asks version.dll directly.
func TestWindowsVersionAPIReadsTheResource(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("version.dll is a Windows API")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "versioned.exe")
	if err := os.WriteFile(path, versionTestExe(t, "1.2.3.4"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := windowsFileVersion(t, path)
	if got != "1.2.3.4" {
		t.Fatalf("GetFileVersionInfo reports %q, want 1.2.3.4", got)
	}
}

func windowsFileVersion(t *testing.T, path string) string {
	t.Helper()
	version := syscall.NewLazyDLL("version.dll")
	sizeOf := version.NewProc("GetFileVersionInfoSizeW")
	query := version.NewProc("GetFileVersionInfoW")
	value := version.NewProc("VerQueryValueW")

	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	size, _, callErr := sizeOf.Call(uintptr(unsafe.Pointer(name)), 0)
	if size == 0 {
		t.Fatalf("GetFileVersionInfoSizeW failed: %v", callErr)
	}
	block := make([]byte, size)
	if ok, _, callErr := query.Call(uintptr(unsafe.Pointer(name)), 0, size, uintptr(unsafe.Pointer(&block[0]))); ok == 0 {
		t.Fatalf("GetFileVersionInfoW failed: %v", callErr)
	}

	key, err := syscall.UTF16PtrFromString(`\StringFileInfo\040904B0\FileVersion`)
	if err != nil {
		t.Fatal(err)
	}
	var ptr unsafe.Pointer
	var length uint32
	if ok, _, _ := value.Call(uintptr(unsafe.Pointer(&block[0])), uintptr(unsafe.Pointer(key)), uintptr(unsafe.Pointer(&ptr)), uintptr(unsafe.Pointer(&length))); ok == 0 {
		t.Fatal("VerQueryValueW did not find \\StringFileInfo\\040904B0\\FileVersion")
	}
	// VerQueryValueW returns the character count for a string value, not bytes.
	return syscall.UTF16ToString(unsafe.Slice((*uint16)(ptr), length))
}
