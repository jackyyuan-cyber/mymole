//go:build darwin

package status

import (
	"context"
	"testing"
)

func TestComputeHealthScoreAndCollect(t *testing.T) {
	healthy := ComputeHealthScore(&Snapshot{CPUPct: 20, MemUsedPct: 45, DiskUsedPct: 50})
	if healthy != 100 {
		t.Fatalf("healthy score = %d, want 100", healthy)
	}
	stressed := ComputeHealthScore(&Snapshot{CPUPct: 95, MemUsedPct: 92, DiskUsedPct: 95, SwapUsed: 8 * 1024 * 1024 * 1024})
	if stressed >= 60 {
		t.Fatalf("stressed score = %d, want < 60", stressed)
	}

	// A runaway process shown as an alert must take the score off a perfect 100.
	alerted := ComputeHealthScore(&Snapshot{CPUPct: 20, MemUsedPct: 45, DiskUsedPct: 50, HighCPUAlerts: []ProcInfo{{Name: "busy", CPUPct: 177}}})
	if alerted >= 100 {
		t.Fatalf("score with a high-CPU alert = %d, want < 100", alerted)
	}

	col := NewCollector()
	snap := col.Collect(context.Background(), t.TempDir())
	if snap.LogicalCPU <= 0 || snap.MemTotal == 0 {
		t.Fatalf("unexpected live snapshot: %+v", snap)
	}
	r, w := ParseDiskIO(`"Statistics" = {"Bytes (Read)"=1000,"Bytes (Write)"=2500}`)
	if r != 1000 || w != 2500 {
		t.Fatalf("ParseDiskIO = (%d, %d)", r, w)
	}
	gpu, ok := ParseGPUUtil(`"PerformanceStatistics" = {"Device Utilization %"=37}`)
	if !ok || gpu != 37 {
		t.Fatalf("ParseGPUUtil = (%v, %v)", gpu, ok)
	}
}
