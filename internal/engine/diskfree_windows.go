//go:build windows

package engine

import (
	"os"
	"path/filepath"
	"syscall"
	"unsafe"
)

var (
	kernel32Disk          = syscall.NewLazyDLL("kernel32.dll")
	procGetDiskFreeSpaceW = kernel32Disk.NewProc("GetDiskFreeSpaceExW")
)

func DiskFreeBytes(dir string) uint64 {
	return diskFreeBytes(dir)
}

func diskFreeBytes(dir string) uint64 {
	target := nearestExistingDir(dir)
	if target == "" {
		return 0
	}
	ptr, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return 0
	}
	var freeAvail, totalBytes, totalFree uint64
	r1, _, _ := procGetDiskFreeSpaceW.Call(
		uintptr(unsafe.Pointer(ptr)),
		uintptr(unsafe.Pointer(&freeAvail)),
		uintptr(unsafe.Pointer(&totalBytes)),
		uintptr(unsafe.Pointer(&totalFree)),
	)
	if r1 == 0 {
		return 0
	}
	return freeAvail
}

func nearestExistingDir(p string) string {
	if p == "" {
		return ""
	}
	cur := filepath.Clean(p)
	for {
		if info, err := os.Stat(cur); err == nil && info.IsDir() {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return ""
		}
		cur = parent
	}
}
