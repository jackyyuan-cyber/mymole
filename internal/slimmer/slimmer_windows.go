//go:build windows

package slimmer

import "context"

// Candidate describes an app eligible for architecture slimming (macOS Universal binaries only).
type Candidate struct {
	Name          string
	BundleID      string
	Path          string
	TotalBytes    int64
	ReclaimBytes  int64
	FatBinaries   []string
	Running       bool
	Selected      bool
	SkippedReason string
}

type ScanResult struct {
	IsAppleSilicon bool
	Candidates     []Candidate
	Skipped        []Candidate
}

type SlimResult struct {
	Slimmed int
	Bytes   int64
	Issues  []string
}

// HostIsAppleSilicon always returns false on Windows.
func HostIsAppleSilicon() bool {
	return false
}

// ParseCodeResourcesHash2 is a no-op stub on Windows.
func ParseCodeResourcesHash2(xmlText string) map[string]bool {
	return nil
}

// Scan returns an empty non-Apple-Silicon result on Windows.
func Scan(ctx context.Context, home string, roots []string) (ScanResult, error) {
	return ScanResult{IsAppleSilicon: false}, nil
}

// Slim is a no-op on Windows.
func Slim(ctx context.Context, home string, candidates []Candidate, trashFn func(string) error, progress func(int, string)) SlimResult {
	return SlimResult{}
}
