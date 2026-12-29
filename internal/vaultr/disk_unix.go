//go:build !windows

package vaultr

import "syscall"

// FreeDiskBytes returns available bytes for non-root callers on the filesystem containing dir.
func FreeDiskBytes(dir string) (uint64, error) {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return 0, err
	}
	return st.Bavail * uint64(st.Bsize), nil
}
