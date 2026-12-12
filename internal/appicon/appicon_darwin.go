//go:build darwin

package appicon

import (
	"clearspace/internal/plistutil"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ExtractAppPNG returns PNG bytes for the given macOS .app bundle icon.
// It uses the pure-Go ICNS parser first for microsecond extraction and falls back to `sips`
// only for legacy/non-PNG .icns files.
func ExtractAppPNG(ctx context.Context, appPath string) []byte {
	if appPath == "" || ctx.Err() != nil {
		return nil
	}
	icnsPath := locateAppICNS(ctx, appPath)
	if icnsPath == "" {
		return nil
	}

	// Fast path: pure-Go PNG extraction from .icns container.
	if data, err := os.ReadFile(icnsPath); err == nil {
		if pngData := ExtractPNGFromICNS(data); len(pngData) > 0 {
			return pngData
		}
	}

	// Fallback: convert legacy JPEG2000/RLE .icns via macOS native sips.
	tmpFile, err := os.CreateTemp("", "clearspace-icon-*.png")
	if err != nil {
		return nil
	}
	tmpPath := tmpFile.Name()
	_ = tmpFile.Close()
	defer os.Remove(tmpPath)

	tctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(tctx, "/usr/bin/sips", "-s", "format", "png", "-Z", "128", icnsPath, "--out", tmpPath)
	if err := cmd.Run(); err != nil {
		return nil
	}
	out, err := os.ReadFile(tmpPath)
	if err != nil || len(out) == 0 {
		return nil
	}
	return out
}

func locateAppICNS(ctx context.Context, appPath string) string {
	resDir := filepath.Join(appPath, "Contents", "Resources")
	info, err := os.Stat(resDir)
	if err != nil || !info.IsDir() {
		return ""
	}

	// 1. Check CFBundleIconFile from Info.plist.
	meta := plistutil.ReadBundleMeta(ctx, appPath)
	if meta.IconFile != "" {
		cand := meta.IconFile
		if !strings.HasSuffix(strings.ToLower(cand), ".icns") {
			cand += ".icns"
		}
		p := filepath.Join(resDir, cand)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
		// Also try exact value if it already had an unusual suffix or path.
		pRaw := filepath.Join(resDir, meta.IconFile)
		if st, err := os.Stat(pRaw); err == nil && !st.IsDir() {
			return pRaw
		}
	}

	// 2. Check common conventional filenames before scanning the directory.
	for _, name := range []string{"AppIcon.icns", "app.icns", "icon.icns", "logo.icns"} {
		p := filepath.Join(resDir, name)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}

	// 3. Fall back to the largest .icns in Contents/Resources.
	entries, err := os.ReadDir(resDir)
	if err != nil {
		return ""
	}
	var bestPath string
	var bestSize int64
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".icns") {
			continue
		}
		fi, err := e.Info()
		if err != nil {
			continue
		}
		if fi.Size() > bestSize {
			bestSize = fi.Size()
			bestPath = filepath.Join(resDir, e.Name())
		}
	}
	return bestPath
}
