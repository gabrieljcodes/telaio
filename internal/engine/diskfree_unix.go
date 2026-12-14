//go:build !windows

package engine

import (
	"os"
	"path/filepath"
	"syscall"
)

func DiskFreeBytes(dir string) uint64 {
	return diskFreeBytes(dir)
}

func diskFreeBytes(dir string) uint64 {
	target := nearestExistingDir(dir)
	if target == "" {
		return 0
	}
	var st syscall.Statfs_t
	if err := syscall.Statfs(target, &st); err != nil {
		return 0
	}
	return uint64(st.Bavail) * uint64(st.Bsize)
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
