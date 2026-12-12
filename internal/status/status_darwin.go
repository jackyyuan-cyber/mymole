//go:build darwin

package status

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

// ProcInfo holds CPU and memory stats for a top process.
type ProcInfo struct {
	PID     int
	Name    string
	CPUPct  float64
	MemPct  float64
	HighCPU bool
}

// ZombieParent summarizes zombie processes attributed to a parent process.
type ZombieParent struct {
	PID   int
	Name  string
	Count int
}

// Snapshot is a single point-in-time macOS system health capture (matching mo status).
type Snapshot struct {
	CollectedAt time.Time
	HostName    string
	Chip        string
	OSVersion   string
	Uptime      string
	HealthScore int

	LogicalCPU int
	CPUPct     float64
	LoadAvg    [3]float64

	MemTotal      uint64
	MemUsed       uint64
	MemActive     uint64
	MemWired      uint64
	MemCompressed uint64
	MemFree       uint64
	MemUsedPct    float64
	SwapUsed      uint64
	SwapTotal     uint64

	DiskTotal     uint64
	DiskFree      uint64
	DiskUsedPct   float64
	DiskReadRate  float64 // bytes/sec
	DiskWriteRate float64 // bytes/sec
	DiskSMART     string

	GPUAvailable  bool
	GPUUtilPct    float64
	ThermalStatus string

	NetRxBytes uint64
	NetTxBytes uint64
	NetRxRate  float64 // bytes/sec
	NetTxRate  float64 // bytes/sec

	BatteryPresent  bool
	BatteryPct      int
	BatteryState    string
	BatteryCharging bool
	BatteryCycles   int

	TopProcs      []ProcInfo
	ZombieCount   int
	ZombieParents []ZombieParent
	HighCPUAlerts []ProcInfo
}

// Collector caches immutable host properties and tracks delta rates across polls
// so 2-second UI refreshes spawn minimal subprocesses.
type Collector struct {
	mu          sync.Mutex
	hostName    string
	chip        string
	osVersion   string
	memTotal    uint64
	bootTime    time.Time
	diskSMART   string
	hasBattery  *bool
	cycleCount  int
	cycleAt     time.Time
	prevAt      time.Time
	prevRx      uint64
	prevTx      uint64
	prevDiskR   uint64
	prevDiskW   uint64
}

func NewCollector() *Collector {
	host, _ := os.Hostname()
	host = strings.TrimSuffix(host, ".local")
	chip, _ := unix.Sysctl("machdep.cpu.brand_string")
	if chip == "" {
		chip = runtime.GOARCH
	}
	osVer := runTrim(context.Background(), "/usr/bin/sw_vers", "-productVersion")
	if osVer != "" {
		osVer = "macOS " + osVer
	}
	memTotal, _ := unix.SysctlUint64("hw.memsize")
	var bootTime time.Time
	if tv, err := unix.SysctlTimeval("kern.boottime"); err == nil && tv.Sec > 0 {
		bootTime = time.Unix(tv.Sec, 0)
	}
	return &Collector{
		hostName:  host,
		chip:      chip,
		osVersion: osVer,
		memTotal:  memTotal,
		bootTime:  bootTime,
		diskSMART: readDiskSMART(context.Background()),
	}
}

// Collect gathers a complete real-time system health snapshot while honoring ctx cancellation.
func (c *Collector) Collect(ctx context.Context, home string) Snapshot {
	now := time.Now()
	s := Snapshot{
		CollectedAt:   now,
		HostName:      c.hostName,
		Chip:          c.chip,
		OSVersion:     c.osVersion,
		LogicalCPU:    runtime.NumCPU(),
		Uptime:        formatUptime(c.bootTime),
		MemTotal:      c.memTotal,
		DiskSMART:     c.diskSMART,
		ThermalStatus: readThermalStatus(),
	}

	var st syscall.Statfs_t
	if syscall.Statfs(home, &st) == nil && st.Blocks > 0 {
		s.DiskTotal = uint64(st.Blocks) * uint64(st.Bsize)
		s.DiskFree = uint64(st.Bavail) * uint64(st.Bsize)
		if s.DiskTotal > 0 {
			s.DiskUsedPct = 100 * float64(s.DiskTotal-s.DiskFree) / float64(s.DiskTotal)
		}
	}

	// Collect independent telemetry probes concurrently (~3-4x faster!)
	var (
		loadAvg      [3]float64
		vmSnap       Snapshot
		swapSnap     Snapshot
		procSnap     Snapshot
		battSnap     Snapshot
		gpuUtil      float64
		gpuOK        bool
		rx, tx       uint64
		diskR, diskW uint64
		wg           sync.WaitGroup
	)
	vmSnap.MemTotal = c.memTotal
	procSnap.LogicalCPU = s.LogicalCPU

	wg.Add(7)
	go func() { defer wg.Done(); loadAvg = readLoadAvg(ctx) }()
	go func() { defer wg.Done(); readVMStat(ctx, &vmSnap) }()
	go func() { defer wg.Done(); readSwap(ctx, &swapSnap) }()
	go func() { defer wg.Done(); readProcesses(ctx, &procSnap) }()
	go func() { defer wg.Done(); gpuUtil, gpuOK = readGPUUtil(ctx) }()
	go func() { defer wg.Done(); rx, tx = readNetCounters(ctx); diskR, diskW = readDiskIOCounters(ctx) }()
	go func() { defer wg.Done(); c.readBatteryCached(ctx, &battSnap, now) }()
	wg.Wait()

	s.LoadAvg = loadAvg
	s.MemActive, s.MemWired, s.MemCompressed, s.MemFree, s.MemUsed, s.MemUsedPct =
		vmSnap.MemActive, vmSnap.MemWired, vmSnap.MemCompressed, vmSnap.MemFree, vmSnap.MemUsed, vmSnap.MemUsedPct
	s.SwapTotal, s.SwapUsed = swapSnap.SwapTotal, swapSnap.SwapUsed
	s.CPUPct, s.TopProcs, s.ZombieCount, s.ZombieParents, s.HighCPUAlerts =
		procSnap.CPUPct, procSnap.TopProcs, procSnap.ZombieCount, procSnap.ZombieParents, procSnap.HighCPUAlerts
	s.GPUUtilPct, s.GPUAvailable = gpuUtil, gpuOK
	s.NetRxBytes, s.NetTxBytes = rx, tx
	s.BatteryPresent, s.BatteryPct, s.BatteryState, s.BatteryCharging, s.BatteryCycles =
		battSnap.BatteryPresent, battSnap.BatteryPct, battSnap.BatteryState, battSnap.BatteryCharging, battSnap.BatteryCycles

	c.mu.Lock()
	if !c.prevAt.IsZero() {
		dt := now.Sub(c.prevAt).Seconds()
		if dt > 0.2 {
			if rx >= c.prevRx {
				s.NetRxRate = float64(rx-c.prevRx) / dt
			}
			if tx >= c.prevTx {
				s.NetTxRate = float64(tx-c.prevTx) / dt
			}
			if diskR >= c.prevDiskR {
				s.DiskReadRate = float64(diskR-c.prevDiskR) / dt
			}
			if diskW >= c.prevDiskW {
				s.DiskWriteRate = float64(diskW-c.prevDiskW) / dt
			}
		}
	}
	c.prevAt, c.prevRx, c.prevTx, c.prevDiskR, c.prevDiskW = now, rx, tx, diskR, diskW
	c.mu.Unlock()

	s.HealthScore = ComputeHealthScore(&s)
	return s
}

// ComputeHealthScore calculates a 0-100 composite system health score.
func ComputeHealthScore(s *Snapshot) int {
	score := 100.0
	if s.CPUPct > 50 {
		score -= (s.CPUPct - 50) * 0.45
	}
	if s.MemUsedPct > 70 {
		score -= (s.MemUsedPct - 70) * 0.8
	}
	if s.DiskUsedPct > 80 {
		score -= (s.DiskUsedPct - 80) * 1.4
	}
	if s.SwapUsed > 4*1024*1024*1024 {
		score -= 6
	}
	if s.BatteryPresent && !s.BatteryCharging && s.BatteryPct < 20 {
		score -= 5
	}
	// A runaway process is shown as an alert right below the score, so the score
	// must not read as a perfect 100 next to it (same weighting as the Windows formula).
	if n := len(s.HighCPUAlerts); n > 0 {
		score -= min(10, float64(n)*3)
	}
	if score < 0 {
		return 0
	}
	if score > 100 {
		return 100
	}
	return int(score + 0.5)
}

func runTrim(ctx context.Context, name string, args ...string) string {
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func formatUptime(boot time.Time) string {
	if boot.IsZero() {
		return "—"
	}
	d := time.Since(boot)
	days := int(d.Hours()) / 24
	hours := int(d.Hours()) % 24
	mins := int(d.Minutes()) % 60
	if days > 0 {
		return fmt.Sprintf("%d 天 %d 小时", days, hours)
	}
	if hours > 0 {
		return fmt.Sprintf("%d 小时 %d 分", hours, mins)
	}
	return fmt.Sprintf("%d 分钟", max(1, mins))
}

func readLoadAvg(ctx context.Context) [3]float64 {
	raw := strings.Trim(runTrim(ctx, "/usr/sbin/sysctl", "-n", "vm.loadavg"), "{ }")
	fields := strings.Fields(raw)
	var out [3]float64
	for i := 0; i < 3 && i < len(fields); i++ {
		out[i], _ = strconv.ParseFloat(fields[i], 64)
	}
	return out
}

func readVMStat(ctx context.Context, s *Snapshot) {
	out, err := exec.CommandContext(ctx, "/usr/bin/vm_stat").Output()
	if err != nil {
		return
	}
	var pageSize uint64 = 16384
	counts := make(map[string]uint64)
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "page size of ") {
			parts := strings.Split(line, "page size of ")
			if len(parts) == 2 {
				num := strings.Fields(parts[1])[0]
				if ps, e := strconv.ParseUint(num, 10, 64); e == nil && ps > 0 {
					pageSize = ps
				}
			}
			continue
		}
		k, v, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		v = strings.TrimSuffix(strings.TrimSpace(v), ".")
		n, err := strconv.ParseUint(v, 10, 64)
		if err == nil {
			counts[strings.TrimSpace(k)] = n
		}
	}
	s.MemActive = counts["Pages active"] * pageSize
	s.MemWired = counts["Pages wired down"] * pageSize
	s.MemCompressed = counts["Pages occupied by compressor"] * pageSize
	s.MemFree = (counts["Pages free"] + counts["Pages speculative"] + counts["Pages inactive"]) * pageSize
	s.MemUsed = s.MemActive + s.MemWired + s.MemCompressed
	if s.MemTotal > 0 {
		if s.MemUsed > s.MemTotal {
			s.MemUsed = s.MemTotal
		}
		s.MemUsedPct = 100 * float64(s.MemUsed) / float64(s.MemTotal)
	}
}

func readSwap(ctx context.Context, s *Snapshot) {
	raw := runTrim(ctx, "/usr/sbin/sysctl", "-n", "vm.swapusage")
	for _, part := range strings.Split(raw, "  ") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "total = ") {
			s.SwapTotal = parseSizeString(strings.TrimPrefix(part, "total = "))
		} else if strings.HasPrefix(part, "used = ") {
			s.SwapUsed = parseSizeString(strings.TrimPrefix(part, "used = "))
		}
	}
}

func parseSizeString(v string) uint64 {
	v = strings.TrimSpace(v)
	mult := float64(1)
	switch {
	case strings.HasSuffix(v, "G"):
		mult = 1024 * 1024 * 1024
		v = strings.TrimSuffix(v, "G")
	case strings.HasSuffix(v, "M"):
		mult = 1024 * 1024
		v = strings.TrimSuffix(v, "M")
	case strings.HasSuffix(v, "K"):
		mult = 1024
		v = strings.TrimSuffix(v, "K")
	}
	f, _ := strconv.ParseFloat(strings.TrimSpace(v), 64)
	if f < 0 {
		return 0
	}
	return uint64(f * mult)
}

func readProcesses(ctx context.Context, s *Snapshot) {
	out, err := exec.CommandContext(ctx, "/bin/ps", "-axo", "pid=,ppid=,stat=,%cpu=,%mem=,comm=").Output()
	if err != nil {
		return
	}
	namesByPID := make(map[int]string, 256)
	zombieParents := make(map[int]int)
	var procs []ProcInfo
	var totalCPU float64

	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 {
			continue
		}
		pid, _ := strconv.Atoi(fields[0])
		ppid, _ := strconv.Atoi(fields[1])
		stat := fields[2]
		cpuPct, _ := strconv.ParseFloat(fields[3], 64)
		memPct, _ := strconv.ParseFloat(fields[4], 64)
		comm := filepath.Base(strings.Join(fields[5:], " "))
		namesByPID[pid] = comm

		if strings.HasPrefix(stat, "Z") {
			s.ZombieCount++
			zombieParents[ppid]++
		}
		totalCPU += cpuPct
		if cpuPct >= 0.5 || memPct >= 0.5 {
			p := ProcInfo{
				PID:     pid,
				Name:    comm,
				CPUPct:  cpuPct,
				MemPct:  memPct,
				HighCPU: cpuPct >= 80,
			}
			procs = append(procs, p)
			if p.HighCPU {
				s.HighCPUAlerts = append(s.HighCPUAlerts, p)
			}
		}
	}

	if s.LogicalCPU > 0 {
		s.CPUPct = min(100, totalCPU/float64(s.LogicalCPU))
	}
	sort.Slice(procs, func(i, j int) bool {
		return procs[i].CPUPct > procs[j].CPUPct
	})
	if len(procs) > 8 {
		procs = procs[:8]
	}
	s.TopProcs = procs

	for ppid, cnt := range zombieParents {
		name := namesByPID[ppid]
		if name == "" {
			name = fmt.Sprintf("PID %d", ppid)
		}
		s.ZombieParents = append(s.ZombieParents, ZombieParent{PID: ppid, Name: name, Count: cnt})
	}
	sort.Slice(s.ZombieParents, func(i, j int) bool {
		return s.ZombieParents[i].Count > s.ZombieParents[j].Count
	})
	if len(s.ZombieParents) > 3 {
		s.ZombieParents = s.ZombieParents[:3]
	}
}

func readNetCounters(ctx context.Context) (rx, tx uint64) {
	out, err := exec.CommandContext(ctx, "/usr/sbin/netstat", "-ibn").Output()
	if err != nil {
		return 0, 0
	}
	seen := make(map[string]bool)
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 10 {
			continue
		}
		iface := fields[0]
		if !strings.HasPrefix(iface, "en") || seen[iface] {
			continue
		}
		if !strings.HasPrefix(fields[2], "<Link#") {
			continue
		}
		seen[iface] = true
		ib, err1 := strconv.ParseUint(fields[6], 10, 64)
		ob, err2 := strconv.ParseUint(fields[9], 10, 64)
		if err1 == nil && err2 == nil {
			rx += ib
			tx += ob
		}
	}
	return rx, tx
}

// readBatteryCached avoids spawning pmset/ioreg on desktop Macs (Mac mini / Mac Studio / iMac)
// and caches battery CycleCount for 5 minutes on MacBooks.
func (c *Collector) readBatteryCached(ctx context.Context, s *Snapshot, now time.Time) {
	c.mu.Lock()
	known := c.hasBattery
	c.mu.Unlock()
	if known != nil && !*known {
		return
	}

	out, err := exec.CommandContext(ctx, "/usr/bin/pmset", "-g", "batt").Output()
	if err != nil {
		return
	}
	text := string(out)
	present := strings.Contains(text, "InternalBattery")
	c.mu.Lock()
	c.hasBattery = &present
	c.mu.Unlock()
	if !present {
		return
	}

	s.BatteryPresent = true
	for _, line := range strings.Split(text, "\n") {
		if !strings.Contains(line, "InternalBattery") {
			continue
		}
		if idx := strings.Index(line, "%"); idx > 0 {
			start := idx - 1
			for start >= 0 && line[start] >= '0' && line[start] <= '9' {
				start--
			}
			s.BatteryPct, _ = strconv.Atoi(line[start+1 : idx])
		}
		low := strings.ToLower(line)
		switch {
		case strings.Contains(low, "charged"):
			s.BatteryState = "已充满"
			s.BatteryCharging = true
		case strings.Contains(low, "charging") && !strings.Contains(low, "discharging"):
			s.BatteryState = "充电中"
			s.BatteryCharging = true
		default:
			s.BatteryState = "电池供电"
		}
		break
	}

	c.mu.Lock()
	needCycle := c.cycleAt.IsZero() || now.Sub(c.cycleAt) >= 5*time.Minute
	cycles := c.cycleCount
	c.mu.Unlock()

	if needCycle {
		if ioregOut, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-rn", "AppleSmartBattery").Output(); err == nil {
			for _, line := range strings.Split(string(ioregOut), "\n") {
				if strings.Contains(line, `"CycleCount" = `) {
					if _, v, ok := strings.Cut(line, "="); ok {
						cycles, _ = strconv.Atoi(strings.TrimSpace(v))
					}
				}
			}
			c.mu.Lock()
			c.cycleCount = cycles
			c.cycleAt = now
			c.mu.Unlock()
		}
	}
	s.BatteryCycles = cycles
}

func readDiskSMART(ctx context.Context) string {
	out, err := exec.CommandContext(ctx, "/usr/sbin/diskutil", "info", "/").Output()
	if err != nil {
		return "未知"
	}
	for _, line := range strings.Split(string(out), "\n") {
		if strings.Contains(line, "SMART Status:") {
			_, v, _ := strings.Cut(line, ":")
			v = strings.TrimSpace(v)
			if strings.EqualFold(v, "Verified") {
				return "健康 (Verified)"
			}
			if v != "" {
				return v
			}
		}
	}
	return "健康"
}

func readDiskIOCounters(ctx context.Context) (readBytes, writeBytes uint64) {
	out, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-rn", "IOBlockStorageDriver", "-d", "1").Output()
	if err != nil {
		return 0, 0
	}
	return ParseDiskIO(string(out))
}

// ParseDiskIO sums "Bytes (Read)" and "Bytes (Write)" from IOBlockStorageDriver ioreg output.
func ParseDiskIO(text string) (readBytes, writeBytes uint64) {
	extract := func(key string) uint64 {
		var sum uint64
		rest := text
		needle := `"` + key + `"=`
		for {
			idx := strings.Index(rest, needle)
			if idx < 0 {
				break
			}
			rest = rest[idx+len(needle):]
			end := 0
			for end < len(rest) && rest[end] >= '0' && rest[end] <= '9' {
				end++
			}
			if v, err := strconv.ParseUint(rest[:end], 10, 64); err == nil {
				sum += v
			}
			rest = rest[end:]
		}
		return sum
	}
	return extract("Bytes (Read)"), extract("Bytes (Write)")
}

func readGPUUtil(ctx context.Context) (float64, bool) {
	out, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-r", "-c", "IOAccelerator", "-d", "1").Output()
	if err != nil {
		return 0, false
	}
	return ParseGPUUtil(string(out))
}

// ParseGPUUtil extracts "Device Utilization %" from IOAccelerator ioreg output.
func ParseGPUUtil(text string) (float64, bool) {
	for _, needle := range []string{`"Device Utilization %"=`, `"Renderer Utilization %"=`, `"GPU Activity(%)"=`} {
		idx := strings.Index(text, needle)
		if idx < 0 {
			continue
		}
		rest := text[idx+len(needle):]
		end := 0
		for end < len(rest) && ((rest[end] >= '0' && rest[end] <= '9') || rest[end] == '.') {
			end++
		}
		if end > 0 {
			if v, err := strconv.ParseFloat(rest[:end], 64); err == nil {
				return min(100, max(0, v)), true
			}
		}
	}
	return 0, false
}

func readThermalStatus() string {
	lvl, err := unix.SysctlUint32("machdep.xcpm.cpu_thermal_level")
	if err != nil {
		return "正常"
	}
	switch {
	case lvl >= 70:
		return "过热降频"
	case lvl >= 30:
		return "温热"
	default:
		return "正常"
	}
}

