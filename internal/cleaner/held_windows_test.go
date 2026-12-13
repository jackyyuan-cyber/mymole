//go:build windows

package cleaner

import (
	"os"
	"testing"

	"clearspace/internal/priv"
)

// held is what a file occupies on disk, which is what the cleaner reports.
func held(t *testing.T, path string) int64 {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return priv.OnDiskAt(path, info)
}
