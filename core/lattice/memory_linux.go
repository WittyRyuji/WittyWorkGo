package lattice

import (
	"os"
	"strconv"
	"strings"
)

// availableMemory clamps host availability to the container limit where present.
// availableMemory 结合宿主和容器限制取可用内存。
func availableMemory() (uint64, bool) {
	b, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return 0, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		v := strings.Fields(line)
		if len(v) < 2 || v[0] != "MemAvailable:" {
			continue
		}
		n, e := strconv.ParseUint(v[1], 10, 54)
		if e != nil {
			return 0, false
		}
		n *= 1024
		limit, _ := os.ReadFile("/sys/fs/cgroup/memory.max")
		used, _ := os.ReadFile("/sys/fs/cgroup/memory.current")
		l, le := strconv.ParseUint(strings.TrimSpace(string(limit)), 10, 64)
		u, ue := strconv.ParseUint(strings.TrimSpace(string(used)), 10, 64)
		if le == nil && ue == nil {
			n = min(n, max(1, l-min(l, u)))
		}
		return max(1, n), true
	}
	return 0, false
}
