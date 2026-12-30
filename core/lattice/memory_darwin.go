package lattice

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// availableMemory samples reclaimable Darwin pages with a bounded system utility.
// availableMemory 通过限时系统工具采集可回收页面，不依赖图形宿主。
func availableMemory() (uint64, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "/usr/bin/vm_stat").Output()
	if err != nil {
		return 0, false
	}
	var size, pages uint64
	for _, line := range strings.Split(string(out), "\n") {
		if _, s, ok := strings.Cut(line, "page size of "); ok {
			n, _, _ := strings.Cut(s, " ")
			size, _ = strconv.ParseUint(n, 10, 32)
		}
		key, value, _ := strings.Cut(line, ":")
		switch key {
		case "Pages free", "Pages inactive", "Pages speculative":
			n, _ := strconv.ParseUint(strings.Trim(strings.TrimSpace(value), "."), 10, 40)
			pages += n
		}
	}
	return max(1, size*pages), size > 0
}
