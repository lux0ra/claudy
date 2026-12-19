package sysstats

import (
	"bufio"
	"os"
	"runtime"
	"runtime/metrics"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

type Stats struct {
	CPUPercent          float64 `json:"cpu_percent"`
	CPUAvailable        bool    `json:"cpu_available"`
	CPUCores            int     `json:"cpu_cores"`
	MemTotalBytes       uint64  `json:"mem_total_bytes"`
	MemUsedBytes        uint64  `json:"mem_used_bytes"`
	MemAvailBytes       uint64  `json:"mem_avail_bytes"`
	MemPercent          float64 `json:"mem_percent"`
	MemAvailable        bool    `json:"mem_available"`
	ProcessRSSBytes     uint64  `json:"process_rss_bytes"`
	ProcessRSSAvailable bool    `json:"process_rss_available"`
	GoAllocBytes        uint64  `json:"go_alloc_bytes"`
	DiskTotalBytes      uint64  `json:"disk_total_bytes"`
	DiskFreeBytes       uint64  `json:"disk_free_bytes"`
	DiskUsedBytes       uint64  `json:"disk_used_bytes"`
	UptimeSeconds       int64   `json:"uptime_seconds"`
}

type Collector struct {
	mu        sync.Mutex
	startedAt time.Time
	prevTotal uint64
	prevIdle  uint64
	lastCPU   float64
	lastSnap  Stats
	lastAt    time.Time
	diskPath  string
}

func NewCollector(diskPath string) *Collector {
	c := &Collector{
		startedAt: time.Now(),
		diskPath:  diskPath,
	}
	c.prevTotal, c.prevIdle = readLinuxCPU()
	return c
}

// Snapshot returns cached system stats with a 2-second TTL to avoid repeated /proc reads.
func (c *Collector) Snapshot() Stats {
	c.mu.Lock()
	defer c.mu.Unlock()

	if time.Since(c.lastAt) < 2*time.Second && !c.lastAt.IsZero() {
		return c.lastSnap
	}

	var s Stats
	s.CPUCores = runtime.NumCPU()
	s.UptimeSeconds = int64(time.Since(c.startedAt).Seconds())

	total, idle := readLinuxCPU()
	if total > 0 {
		s.CPUAvailable = true
		if total > c.prevTotal {
			dTotal := total - c.prevTotal
			dIdle := idle - c.prevIdle
			if dTotal > 0 {
				c.lastCPU = float64(dTotal-dIdle) / float64(dTotal) * 100.0
			}
			c.prevTotal = total
			c.prevIdle = idle
		}
		s.CPUPercent = round1(c.lastCPU)
	}

	var mSamples [1]metrics.Sample
	mSamples[0].Name = "/memory/classes/heap/objects:bytes"
	metrics.Read(mSamples[:])
	if mSamples[0].Value.Kind() == metrics.KindUint64 {
		s.GoAllocBytes = mSamples[0].Value.Uint64()
	}

	if rss, ok := readLinuxProcessRSS(); ok {
		s.ProcessRSSBytes = rss
		s.ProcessRSSAvailable = true
	}

	memTotal, memAvail := readLinuxMem()
	if memTotal > 0 {
		s.MemAvailable = true
		s.MemTotalBytes = memTotal
		s.MemAvailBytes = memAvail
		if memTotal >= memAvail {
			s.MemUsedBytes = memTotal - memAvail
		}
		s.MemPercent = round1(float64(s.MemUsedBytes) / float64(memTotal) * 100.0)
	}

	var st syscall.Statfs_t
	if err := syscall.Statfs(c.diskPath, &st); err == nil {
		bsize := uint64(st.Bsize)
		s.DiskTotalBytes = st.Blocks * bsize
		s.DiskFreeBytes = st.Bavail * bsize
		if s.DiskTotalBytes >= s.DiskFreeBytes {
			s.DiskUsedBytes = s.DiskTotalBytes - s.DiskFreeBytes
		}
	}

	c.lastSnap = s
	c.lastAt = time.Now()
	return s
}

func readLinuxCPU() (total uint64, idle uint64) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return 0, 0
	}
	fields := strings.Fields(sc.Text())
	if len(fields) < 5 || fields[0] != "cpu" {
		return 0, 0
	}
	for i := 1; i < len(fields); i++ {
		v, err := strconv.ParseUint(fields[i], 10, 64)
		if err != nil {
			continue
		}
		total += v
		if i == 4 || i == 5 {
			idle += v
		}
	}
	return total, idle
}

func readLinuxMem() (totalBytes uint64, availBytes uint64) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, 0
	}
	defer f.Close()

	var memFree, buffers, cached uint64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		v, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			continue
		}
		valBytes := v * 1024
		switch fields[0] {
		case "MemTotal:":
			totalBytes = valBytes
		case "MemAvailable:":
			availBytes = valBytes
		case "MemFree:":
			memFree = valBytes
		case "Buffers:":
			buffers = valBytes
		case "Cached:":
			cached = valBytes
		}
	}
	if availBytes == 0 && totalBytes > 0 {
		availBytes = memFree + buffers + cached
	}
	return totalBytes, availBytes
}

func readLinuxProcessRSS() (uint64, bool) {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return 0, false
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "VmRSS:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return 0, false
		}
		kb, err := strconv.ParseUint(fields[1], 10, 64)
		if err != nil {
			return 0, false
		}
		return kb * 1024, true
	}
	return 0, false
}

func round1(v float64) float64 {
	return float64(int(v*10+0.5)) / 10.0
}
