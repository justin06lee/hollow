package host

import (
	"bufio"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
)

// meminfo reads total and available memory in MB from /proc/meminfo. Zero
// when there is no such file, which means "unknown", not "none".
func meminfo() (total, avail int) {
	if runtime.GOOS == "darwin" {
		return meminfoMac()
	}
	if runtime.GOOS != "linux" {
		return 0, 0
	}
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		kb, err := strconv.Atoi(fields[1])
		if err != nil {
			continue
		}
		switch fields[0] {
		case "MemTotal:":
			total = kb / 1024
		case "MemAvailable:":
			avail = kb / 1024
		}
	}
	return total, avail
}

// meminfoMac is the same from macOS's own tools: the machine's memory, and
// what is free or can be had back at once (free, inactive, speculative and
// purgeable pages) — what a new VM could take without pushing others out.
func meminfoMac() (total, avail int) {
	out, err := exec.Command("sysctl", "-n", "hw.memsize").Output()
	if err != nil {
		return 0, 0
	}
	bytes, err := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return 0, 0
	}
	total = int(bytes >> 20)
	out, err = exec.Command("vm_stat").Output()
	if err != nil {
		return total, 0
	}
	page := int64(16384)
	var pages int64
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "page size of") {
			for _, f := range strings.Fields(line) {
				if n, err := strconv.ParseInt(f, 10, 64); err == nil && n > 0 {
					page = n
				}
			}
			continue
		}
		name, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		switch strings.TrimSpace(name) {
		case "Pages free", "Pages inactive", "Pages speculative", "Pages purgeable":
			n, err := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(value), "."), 10, 64)
			if err == nil {
				pages += n
			}
		}
	}
	return total, int(pages * page >> 20)
}
