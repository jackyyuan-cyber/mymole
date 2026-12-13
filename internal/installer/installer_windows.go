//go:build windows

package installer

import (
	"archive/zip"
	"clearspace/internal/priv"
	"clearspace/internal/whitelist"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Package represents a leftover Windows installer file (.msi, .msix, .appx, .exe setup, .iso, or installer .zip).
type Package struct {
	Name     string
	Path     string
	Kind     string
	Bytes    int64
	Modified time.Time
	Selected bool
}

type ScanResult struct {
	Packages []Package
	Issues   []string
}

type RemoveResult struct {
	Removed map[string]bool
	Bytes   int64
	Issues  []string
}

// DefaultRoots returns standard Windows directories where installers accumulate.
func DefaultRoots(home string) []string {
	roots := []string{
		filepath.Join(home, "Downloads"),
		filepath.Join(home, "Desktop"),
		filepath.Join(home, "Documents"),
		filepath.Join(home, "AppData", "Roaming", "Telegram Desktop"),
	}
	if oneDrive := os.Getenv("OneDrive"); oneDrive != "" {
		roots = append(roots, filepath.Join(oneDrive, "Downloads"))
	}
	return roots
}

var exeInstallerKeywords = []string{
	"setup", "install", "installer", "update", "updater", "redist", "vcredist",
	"bootstrapper", "webinstaller", "offline", "x64", "x86", "arm64", "win64", "win32",
	"standalone", "portable", "pack", "driver", "sdk",
}

func looksLikeWindowsInstallerExe(name string) bool {
	low := strings.ToLower(strings.TrimSuffix(name, filepath.Ext(name)))
	for _, kw := range exeInstallerKeywords {
		if strings.Contains(low, kw) {
			return true
		}
	}
	// Versioned release binary pattern, e.g. "app-1.2.3.exe" or "python-3.12.exe"
	for i := 0; i+2 < len(low); i++ {
		if (low[i] == '-' || low[i] == '_' || low[i] == 'v') && low[i+1] >= '0' && low[i+1] <= '9' {
			return true
		}
	}
	return false
}

// Scan discovers leftover installer files across roots (max depth 3).
func Scan(ctx context.Context, home string, roots []string) (ScanResult, error) {
	if len(roots) == 0 {
		roots = DefaultRoots(home)
	}
	protected, err := whitelist.Load(home)
	if err != nil {
		return ScanResult{}, err
	}

	var out ScanResult
	seen := make(map[string]bool)

	for _, root := range roots {
		if ctx.Err() != nil {
			return ScanResult{}, ctx.Err()
		}
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			continue
		}
		baseDepth := strings.Count(filepath.Clean(root), string(filepath.Separator))
		_ = filepath.WalkDir(root, func(path string, d fs.DirEntry, walkErr error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if walkErr != nil {
				return nil
			}
			if d.IsDir() {
				if path != root {
					if strings.HasPrefix(d.Name(), ".") {
						return fs.SkipDir
					}
					if strings.Count(path, string(filepath.Separator))-baseDepth >= 3 {
						return fs.SkipDir
					}
					if protected != nil && protected.Contains(path) {
						return fs.SkipDir
					}
				}
				return nil
			}
			lowPath := strings.ToLower(path)
			if !d.Type().IsRegular() || seen[lowPath] {
				return nil
			}
			if protected != nil && protected.Contains(path) {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(d.Name()))
			kind := ""
			switch ext {
			case ".msi":
				kind = "Windows 安装包 (.msi)"
			case ".msix", ".msixbundle", ".appx", ".appxbundle":
				kind = "现代应用包 (" + ext + ")"
			case ".iso":
				kind = "光盘映像 (.iso)"
			case ".msp":
				kind = "更新补丁 (.msp)"
			case ".exe":
				if looksLikeWindowsInstallerExe(d.Name()) {
					kind = "安装程序 (.exe)"
				}
			case ".zip":
				if isInstallerZip(path) {
					kind = "安装包压缩档 (.zip)"
				}
			}
			if kind == "" {
				return nil
			}
			fi, e := d.Info()
			if e != nil || fi.Size() <= 0 {
				return nil
			}
			seen[lowPath] = true
			out.Packages = append(out.Packages, Package{
				Name:     d.Name(),
				Path:     path,
				Kind:     kind,
				Bytes:    priv.OnDiskAt(path, fi), // what removing it frees, not its length
				Modified: fi.ModTime(),
			})
			return nil
		})
	}

	sort.Slice(out.Packages, func(i, j int) bool {
		if out.Packages[i].Bytes == out.Packages[j].Bytes {
			return out.Packages[i].Path < out.Packages[j].Path
		}
		return out.Packages[i].Bytes > out.Packages[j].Bytes
	})
	return out, nil
}

func isInstallerZip(path string) bool {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer zr.Close()
	limit := min(len(zr.File), 200)
	for i := 0; i < limit; i++ {
		name := strings.ToLower(zr.File[i].Name)
		if strings.HasSuffix(name, ".msi") || strings.HasSuffix(name, ".msix") || strings.HasSuffix(name, ".appx") {
			return true
		}
		if strings.HasSuffix(name, ".exe") && looksLikeWindowsInstallerExe(filepath.Base(name)) {
			return true
		}
	}
	return false
}

// Remove deletes selected installer files with whitelist validation.
func Remove(ctx context.Context, home string, pkgs []Package, progress func(int)) RemoveResult {
	out := RemoveResult{Removed: make(map[string]bool)}
	protected, _ := whitelist.Load(home)
	for i, pkg := range pkgs {
		if ctx.Err() != nil {
			break
		}
		if progress != nil {
			progress(i)
		}
		if protected != nil && protected.Contains(pkg.Path) {
			out.Issues = append(out.Issues, pkg.Path+" · 已受保护名单保护")
			continue
		}
		if err := priv.SafeRemove(pkg.Path); err != nil {
			out.Issues = append(out.Issues, pkg.Path+" · "+err.Error())
			continue
		}
		out.Removed[pkg.Path] = true
		out.Bytes += pkg.Bytes
	}
	return out
}
