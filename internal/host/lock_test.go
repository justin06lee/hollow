//go:build unix

package host

import (
	"strings"
	"testing"
)

func TestLockRefusesASecondHost(t *testing.T) {
	dir := t.TempDir()
	release, err := Lock(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(dir); err == nil || !strings.Contains(err.Error(), "already running") {
		t.Fatalf("a second lock on the same directory: %v", err)
	}
	release()
	again, err := Lock(dir)
	if err != nil {
		t.Fatalf("after the first let go: %v", err)
	}
	again()
}
