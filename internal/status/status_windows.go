//go:build windows

package status

import (
	"context"
	"fmt"
	"math"
	"os"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

// ProcInfo holds CPU and memory stats for a top process.
type ProcInfo struct {
	PID     int
	Name    string
	CPUPct  float64
	MemPct  float64
	HighCPU bool
}

// ZombieParent summarizes zombie processes (not applicable on Windows, kept for cross-platform API parity).
type ZombieParent struct {
	PID   int
	Name  string
	Count int
}

// Snapshot is a single point-in-time Windows system health capture.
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

var (
	modKernel32              = windows.NewLazySystemDLL("kernel32.dll")
	procGetSystemTimes       = modKernel32.NewProc("GetSystemTimes")
	procGlobalMemoryStatusEx = modKernel32.NewProc("GlobalMemoryStatusEx")
	procGetSystemPowerStatus = modKernel32.NewProc("GetSystemPowerStatus")
	procGetTickCount64       = modKernel32.NewProc("GetTickCount64")

	modPsapi                 = windows.NewLazySystemDLL("psapi.dll")
	procGetProcessMemoryInfo = modPsapi.NewProc("GetProcessMemoryInfo")

	modIphlpapi    = windows.NewLazySystemDLL("iphlpapi.dll")
	procGetIfTable = modIphlpapi.NewProc("GetIfTable")
)

type memoryStatusEx struct {
	dwLength                uint32
	dwMemoryLoad            uint32
	ullTotalPhys            uint64
	ullAvailPhys            uint64
	ullTotalPageFile        uint64
	ullAvailPageFile        uint64
	ullTotalVirtual         uint64
	ullAvailVirtual         uint64
	ullAvailExtendedVirtual uint64
}

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

type processMemoryCounters struct {
	cb                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

type mibIfRow struct {
	wszName           [256]uint16
	dwIndex           uint32
	dwType            uint32
	dwMtu             uint32
	dwSpeed           uint32
	dwPhysAddrLen     uint32
	bPhysAddr         [8]byte
	dwAdminStatus     uint32
	dwOperStatus      uint32
	dwLastChange      uint32
	dwInOctets        uint32
	dwInUcastPkts     uint32
	dwInNUcastPkts    uint32
	dwInDiscards      uint32
	dwInErrors        uint32
	dwInUnknownProtos uint32
	dwOutOctets       uint32
	dwOutUcastPkts    uint32
	dwOutNUcastPkts   uint32
	dwOutDiscards     uint32
	dwOutErrors       uint32
	dwOutQLen         uint32
	dwDescrLen        uint32
	bDescr            [256]byte
}

// Collector caches immutable host properties and tracks CPU/network deltas across polls
// using zero-subprocess Win32 API calls.
type Collector struct {
	mu           sync.Mutex
	hostName     string
	chip         string
	osVersion    string
	prevAt       time.Time
	prevIdle     uint64
	prevKernel   uint64
	prevUser     uint64
	prevRx       uint64
	prevTx       uint64
	prevProcTime map[uint32]uint64
}

func NewCollector() *Collector {
	host, _ := os.Hostname()
	return &Collector{
		hostName:     host,
		chip:         readCPUName(),
		osVersion:    readWindowsVersion(),
		prevProcTime: make(map[uint32]uint64, 128),
	}
}

func readCPUName() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return runtime.GOARCH
	}
	defer k.Close()
	if s, _, err := k.GetStringValue("ProcessorNameString"); err == nil && strings.TrimSpace(s) != "" {
		return strings.TrimSpace(s)
	}
	return runtime.GOARCH
}

func readWindowsVersion() string {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Microsoft\Windows NT\CurrentVersion`, registry.QUERY_VALUE)
	if err != nil {
		return "Windows"
	}
	defer k.Close()
	prod, _, _ := k.GetStringValue("ProductName")
	disp, _, _ := k.GetStringValue("DisplayVersion")
	buildStr, _, _ := k.GetStringValue("CurrentBuild")
	if build, err := strconv.Atoi(buildStr); err == nil && build >= 22000 {
		prod = strings.Replace(prod, "Windows 10", "Windows 11", 1)
	}
	if prod == "" {
		prod = "Windows"
	}
	if disp != "" {
		return fmt.Sprintf("%s %s", prod, disp)
	}
	if buildStr != "" {
		return fmt.Sprintf("%s (Build %s)", prod, buildStr)
	}
	return prod
}

func readUptime() string {
	r, _, _ := procGetTickCount64.Call()
	d := time.Duration(r) * time.Millisecond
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

func filetimeToUint64(ft windows.Filetime) uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}

func readSystemCPUTimes() (idle, kernel, user uint64, ok bool) {
	var ftIdle, ftKernel, ftUser windows.Filetime
	r, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&ftIdle)),
		uintptr(unsafe.Pointer(&ftKernel)),
		uintptr(unsafe.Pointer(&ftUser)),
	)
	if r == 0 {
		return 0, 0, 0, false
	}
	return filetimeToUint64(ftIdle), filetimeToUint64(ftKernel), filetimeToUint64(ftUser), true
}

func readNetOctets() (rx, tx uint64) {
	var size uint32
	_, _, _ = procGetIfTable.Call(0, uintptr(unsafe.Pointer(&size)), 0)
	if size == 0 || size > 4*1024*1024 {
		return 0, 0
	}
	buf := make([]byte, size)
	r, _, _ := procGetIfTable.Call(uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&size)), 0)
	if r != 0 {
		return 0, 0
	}
	numEntries := *(*uint32)(unsafe.Pointer(&buf[0]))
	rowSize := unsafe.Sizeof(mibIfRow{})
	for i := uint32(0); i < numEntries; i++ {
		off := 4 + uintptr(i)*rowSize
		if off+rowSize > uintptr(len(buf)) {
			break
		}
		row := (*mibIfRow)(unsafe.Add(unsafe.Pointer(&buf[0]), off))
		// Skip software loopback (dwType == 24)
		if row.dwType == 24 {
			continue
		}
		rx += uint64(row.dwInOctets)
		tx += uint64(row.dwOutOctets)
	}
	return rx, tx
}

// Collect gathers a real-time Windows system health snapshot.
func (c *Collector) Collect(ctx context.Context, home string) Snapshot {
	now := time.Now()
	s := Snapshot{
		CollectedAt:   now,
		HostName:      c.hostName,
		Chip:          c.chip,
		OSVersion:     c.osVersion,
		LogicalCPU:    runtime.NumCPU(),
		Uptime:        readUptime(),
		DiskSMART:     "正常",
		ThermalStatus: "正常",
	}

	// 1. Memory & Pagefile (Swap)
	var mem memoryStatusEx
	mem.dwLength = uint32(unsafe.Sizeof(mem))
	if r, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&mem))); r != 0 && mem.ullTotalPhys > 0 {
		s.MemTotal = mem.ullTotalPhys
		s.MemFree = mem.ullAvailPhys
		if mem.ullTotalPhys >= mem.ullAvailPhys {
			s.MemUsed = mem.ullTotalPhys - mem.ullAvailPhys
		}
		s.MemActive = s.MemUsed
		s.MemUsedPct = float64(mem.dwMemoryLoad)
		if mem.ullTotalPageFile > mem.ullTotalPhys {
			s.SwapTotal = mem.ullTotalPageFile - mem.ullTotalPhys
			totalCommitUsed := uint64(0)
			if mem.ullTotalPageFile > mem.ullAvailPageFile {
				totalCommitUsed = mem.ullTotalPageFile - mem.ullAvailPageFile
			}
			if totalCommitUsed > s.MemUsed {
				s.SwapUsed = totalCommitUsed - s.MemUsed
			}
		}
	}

	// 2. Disk Space
	if home == "" {
		home = `C:\`
	}
	if p, err := windows.UTF16PtrFromString(home); err == nil {
		var freeAvail, totalBytes, totalFree uint64
		if windows.GetDiskFreeSpaceEx(p, &freeAvail, &totalBytes, &totalFree) == nil && totalBytes > 0 {
			s.DiskTotal = totalBytes
			s.DiskFree = freeAvail
			s.DiskUsedPct = 100 * float64(totalBytes-freeAvail) / float64(totalBytes)
		}
	}

	// 3. Battery Status
	var pwr systemPowerStatus
	if r, _, _ := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&pwr))); r != 0 {
		// BatteryFlag 128 = No system battery, 255 = Unknown
		if pwr.BatteryFlag != 128 && pwr.BatteryFlag != 255 && pwr.BatteryLifePercent <= 100 {
			s.BatteryPresent = true
			s.BatteryPct = int(pwr.BatteryLifePercent)
			s.BatteryCharging = pwr.ACLineStatus == 1
			if pwr.ACLineStatus == 1 {
				if pwr.BatteryLifePercent >= 99 {
					s.BatteryState = "已充满"
				} else {
					s.BatteryState = "充电中"
				}
			} else {
				s.BatteryState = "使用电池"
			}
		}
	}

	// 4. CPU %, Network Rates & Top Processes (delta across polls)
	idle, kernel, user, cpuOK := readSystemCPUTimes()
	rx, tx := readNetOctets()
	s.NetRxBytes = rx
	s.NetTxBytes = tx

	c.mu.Lock()
	dt := now.Sub(c.prevAt).Seconds()
	if !c.prevAt.IsZero() && dt > 0.1 {
		if cpuOK {
			dIdle := idle - c.prevIdle
			dKernel := kernel - c.prevKernel
			dUser := user - c.prevUser
			dTotal := dKernel + dUser
			if dTotal > 0 && dTotal >= dIdle {
				s.CPUPct = math.Min(100, math.Max(0, 100*float64(dTotal-dIdle)/float64(dTotal)))
			}
		}
		if rx >= c.prevRx {
			s.NetRxRate = float64(rx-c.prevRx) / dt
		}
		if tx >= c.prevTx {
			s.NetTxRate = float64(tx-c.prevTx) / dt
		}
	}
	c.prevIdle = idle
	c.prevKernel = kernel
	c.prevUser = user
	c.prevRx = rx
	c.prevTx = tx

	// 5. Top processes via Toolhelp32 + GetProcessTimes + WorkingSetSize
	s.TopProcs, s.HighCPUAlerts = c.collectProcessesLocked(ctx, s.MemTotal, dt)
	c.prevAt = now
	c.mu.Unlock()

	s.HealthScore = ComputeHealthScore(&s)
	return s
}

func (c *Collector) collectProcessesLocked(ctx context.Context, memTotal uint64, dt float64) (top []ProcInfo, alerts []ProcInfo) {
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil, nil
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil, nil
	}

	nextProcTime := make(map[uint32]uint64, len(c.prevProcTime))
	var list []ProcInfo
	cpus := float64(max(1, runtime.NumCPU()))

	for {
		if ctx.Err() != nil {
			break
		}
		pid := entry.ProcessID
		if pid > 4 {
			name := windows.UTF16ToString(entry.ExeFile[:])
			h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
			if err == nil {
				var memPct, cpuPct float64
				var pmc processMemoryCounters
				pmc.cb = uint32(unsafe.Sizeof(pmc))
				if r, _, _ := procGetProcessMemoryInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&pmc)), uintptr(pmc.cb)); r != 0 && memTotal > 0 {
					memPct = 100 * float64(pmc.WorkingSetSize) / float64(memTotal)
				}
				var cTime, eTime, kTime, uTime windows.Filetime
				if windows.GetProcessTimes(h, &cTime, &eTime, &kTime, &uTime) == nil {
					tot := filetimeToUint64(kTime) + filetimeToUint64(uTime)
					nextProcTime[pid] = tot
					if prev, ok := c.prevProcTime[pid]; ok && dt > 0.1 && tot >= prev {
						// FILETIME units are 100ns (1e-7 s)
						cpuSec := float64(tot-prev) / 1e7
						cpuPct = math.Min(100*cpus, 100*cpuSec/dt)
					}
				}
				_ = windows.CloseHandle(h)
				high := cpuPct >= 80
				pi := ProcInfo{
					PID:     int(pid),
					Name:    strings.TrimSuffix(name, ".exe"),
					CPUPct:  cpuPct,
					MemPct:  memPct,
					HighCPU: high,
				}
				list = append(list, pi)
				if high {
					alerts = append(alerts, pi)
				}
			}
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	c.prevProcTime = nextProcTime

	sort.Slice(list, func(i, j int) bool {
		if list[i].CPUPct != list[j].CPUPct {
			return list[i].CPUPct > list[j].CPUPct
		}
		return list[i].MemPct > list[j].MemPct
	})
	if len(list) > 8 {
		list = list[:8]
	}
	return list, alerts
}

// ComputeHealthScore computes a 0-100 system health score matching the macOS formula.
func ComputeHealthScore(s *Snapshot) int {
	if s == nil {
		return 100
	}
	score := 100.0
	if s.CPUPct > 30 {
		score -= math.Min(30, (s.CPUPct-30)*0.45)
	}
	if s.MemUsedPct > 50 {
		score -= math.Min(25, (s.MemUsedPct-50)*0.5)
	}
	if s.DiskUsedPct > 70 {
		score -= math.Min(25, (s.DiskUsedPct-70)*0.85)
	}
	if s.SwapTotal > 0 {
		swapPct := 100 * float64(s.SwapUsed) / float64(s.SwapTotal)
		if swapPct > 50 {
			score -= math.Min(10, (swapPct-50)*0.2)
		}
	}
	if len(s.HighCPUAlerts) > 0 {
		score -= math.Min(10, float64(len(s.HighCPUAlerts))*3)
	}
	if score < 0 {
		return 0
	}
	if score > 100 {
		return 100
	}
	return int(math.Round(score))
}

// ParseDiskIO and ParseGPUUtil kept as stubs for cross-platform API parity.
func ParseDiskIO(text string) (readBytes, writeBytes uint64) { return 0, 0 }
func ParseGPUUtil(text string) (float64, bool)               { return 0, false }
