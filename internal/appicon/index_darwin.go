//go:build darwin

package appicon

import (
	"clearspace/internal/plistutil"
	"context"
	"path/filepath"
	"strings"
)

// BuildIndex scans installed macOS application roots (/Applications, ~/Applications,
// /System/Applications) and builds a fast lookup table from BundleID/name/executable to .app path.
func BuildIndex(ctx context.Context, home string) AppIndex {
	idx := AppIndex{
		ByBundle: make(map[string]string, 256),
		ByName:   make(map[string]string, 512),
	}
	roots := []string{"/Applications", "/System/Applications"}
	if home != "" {
		roots = append(roots, filepath.Join(home, "Applications"))
	}
	apps := plistutil.WalkAppBundles(ctx, roots, 2)
	for _, ap := range apps {
		if ctx.Err() != nil {
			break
		}
		meta := plistutil.ReadBundleMeta(ctx, ap)
		clean := filepath.Clean(ap)
		if meta.BundleID != "" {
			idx.ByBundle[strings.ToLower(meta.BundleID)] = clean
		}
		stem := strings.TrimSuffix(filepath.Base(clean), ".app")
		for _, n := range []string{stem, meta.DisplayName, meta.BundleName, meta.LocalizedName, meta.Executable} {
			n = strings.TrimSpace(n)
			if len(n) < 2 {
				continue
			}
			low := strings.ToLower(n)
			if _, exists := idx.ByName[low]; !exists {
				idx.ByName[low] = clean
			}
			compact := strings.ReplaceAll(low, " ", "")
			if compact != low && len(compact) >= 3 {
				if _, exists := idx.ByName[compact]; !exists {
					idx.ByName[compact] = clean
				}
			}
		}
	}
	return idx
}
