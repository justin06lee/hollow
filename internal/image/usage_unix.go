//go:build unix

package image

import (
	"os"
	"syscall"
)

// onDisk is the space a file takes, which for a sparse disk image is far
// less than its length: a raw golden disk is ten gigabytes long and holds
// about one.
func onDisk(path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); ok && sys.Blocks > 0 {
		return int64(sys.Blocks) * 512
	}
	return st.Size()
}
