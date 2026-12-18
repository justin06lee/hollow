//go:build !unix

package image

import "os"

// onDisk is the space a file takes; here, its length.
func onDisk(path string) int64 {
	st, err := os.Stat(path)
	if err != nil {
		return 0
	}
	return st.Size()
}
