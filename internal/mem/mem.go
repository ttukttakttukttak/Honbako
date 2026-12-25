package mem

import (
	"bufio"
	"os"
	"runtime"
	"runtime/debug"
	"strconv"
	"strings"
)

type Stats struct {
	RSSBytes int64 `json:"rss_bytes"`
	HWMBytes int64 `json:"hwm_bytes"`
}

// ReleaseMemory runs Go GC and aggressively returns freed heap pages to the OS.
func ReleaseMemory() map[string]any {
	runtime.GC()
	debug.FreeOSMemory()
	return map[string]any{
		"gc_collected":   1,
		"malloc_trimmed": true,
	}
}

// GetStats reads VmRSS and VmHWM from /proc/self/status on Linux,
// falling back to runtime.MemStats on non-Linux systems.
func GetStats() Stats {
	if runtime.GOOS == "linux" {
		if f, err := os.Open("/proc/self/status"); err == nil {
			defer f.Close()
			var rss, hwm int64
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				line := sc.Text()
				if strings.HasPrefix(line, "VmRSS:") {
					fields := strings.Fields(line)
					if len(fields) >= 2 {
						if kb, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
							rss = kb * 1024
						}
					}
				} else if strings.HasPrefix(line, "VmHWM:") {
					fields := strings.Fields(line)
					if len(fields) >= 2 {
						if kb, err := strconv.ParseInt(fields[1], 10, 64); err == nil {
							hwm = kb * 1024
						}
					}
				}
			}
			if rss > 0 || hwm > 0 {
				return Stats{RSSBytes: rss, HWMBytes: hwm}
			}
		}
	}
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return Stats{
		RSSBytes: int64(ms.Sys),
		HWMBytes: int64(ms.Sys),
	}
}
