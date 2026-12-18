//go:build unix

package host

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// Lock takes a state directory for one host. A second host on the same
// directory would remove the first one's desks as it started and write over
// its images, so it is refused instead. The kernel lets go of the lock when
// the process ends, however it ends: nothing is ever left to clean up.
func Lock(dir string) (release func(), err error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		who := ""
		if data, _ := os.ReadFile(path); len(data) > 0 {
			who = " (pid " + strings.TrimSpace(string(data)) + ")"
		}
		f.Close()
		return nil, fmt.Errorf("another hollow%s is already running on %s; give this one a state directory of its own (--state, HOLLOW_HOME)", who, dir)
	}
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(fmt.Sprintf("%d\n", os.Getpid())), 0)
	return func() { f.Close() }, nil
}
