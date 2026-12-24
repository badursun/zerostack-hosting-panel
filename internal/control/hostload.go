package control

import (
	"os"
	"strconv"
	"strings"
)

// hostLoad is one look at the machine. In a container /proc shows the machine, not the container.
type hostLoad struct {
	CPU       float64 // percent of all processors, -1 when unknown
	MemUsed   int64
	MemTotal  int64 // 0 when unknown
	DiskUsed  int64
	DiskTotal int64
}

// cpuTimes are the idle and all processor ticks since the machine started.
type cpuTimes struct{ idle, total uint64 }

func parseCPU(stat string) (cpuTimes, bool) {
	line, _, _ := strings.Cut(stat, "\n")
	f := strings.Fields(line)
	if len(f) < 6 || f[0] != "cpu" {
		return cpuTimes{}, false
	}
	var t cpuTimes
	for i, v := range f[1:] {
		if i >= 8 { // guest time is already part of user time
			break
		}
		n, err := strconv.ParseUint(v, 10, 64)
		if err != nil {
			return cpuTimes{}, false
		}
		t.total += n
		if i == 3 || i == 4 { // idle and waiting for the disk
			t.idle += n
		}
	}
	return t, true
}

// minCPUTicks is one second of one processor at the usual 100 ticks a second. Over fewer ticks
// a share means nothing: two readings a moment apart while the panel starts give 100%.
const minCPUTicks = 100

func (t cpuTimes) percentSince(prev cpuTimes) float64 {
	if prev.total == 0 || t.total < prev.total+minCPUTicks || t.idle < prev.idle {
		return -1
	}
	all := float64(t.total - prev.total)
	return min(100, max(0, 100*(all-float64(t.idle-prev.idle))/all))
}

func parseMem(info string) (used, total int64) {
	var avail int64
	for line := range strings.SplitSeq(info, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		kb, _ := strconv.ParseInt(f[1], 10, 64)
		switch f[0] {
		case "MemTotal:":
			total = kb << 10
		case "MemAvailable:":
			avail = kb << 10
		}
	}
	if total == 0 || avail == 0 {
		return 0, 0
	}
	return total - avail, total
}

// readHostLoad also returns the processor ticks for the next call.
func readHostLoad(dir string, prev cpuTimes) (hostLoad, cpuTimes) {
	l := hostLoad{CPU: -1}
	now := prev
	if b, err := os.ReadFile("/proc/stat"); err == nil {
		if t, ok := parseCPU(string(b)); ok {
			l.CPU, now = t.percentSince(prev), t
		}
	}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		l.MemUsed, l.MemTotal = parseMem(string(b))
	}
	l.DiskUsed, l.DiskTotal = diskUse(dir)
	return l, now
}
