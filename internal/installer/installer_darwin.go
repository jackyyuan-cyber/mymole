//go:build darwin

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

// Package represents a leftover macOS installer file (.dmg, .pkg, .mpkg, .iso, .xip, or installer .zip).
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

// DefaultRoots returns the standard directories scanned by mo installer.
func DefaultRoots(home string) []string {
	return []string{
		filepath.Join(home, "Downloads"),
		filepath.Join(home, "Desktop"),
		filepath.Join(home, "Documents"),
		filepath.Join(home, "Library/Mobile Documents/com~apple~CloudDocs/Downloads"),
		filepath.Join(home, "Library/Containers/com.apple.mail/Data/Library/Mail Downloads"),
		filepath.Join(home, "Library/Application Support/Telegram Desktop"),
	}
}

// Scan discovers leftover installer files across roots (max depth 3, matching mo installer).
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
					if strings.HasPrefix(d.Name(), ".") || strings.HasSuffix(strings.ToLower(d.Name()), ".app") {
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
			if !d.Type().IsRegular() || seen[path] {
				return nil
			}
			if protected != nil && protected.Contains(path) {
				return nil
			}
			ext := strings.ToLower(filepath.Ext(d.Name()))
			kind := ""
			switch ext {
			case ".dmg":
				kind = "磁盘映像 (.dmg)"
			case ".pkg", ".mpkg":
				kind = "安装包 (" + ext + ")"
			case ".iso":
				kind = "光盘映像 (.iso)"
			case ".xip":
				kind = "签名归档 (.xip)"
			case ".zip":
				if isInstallerZip(path) {
					kind = "应用压缩包 (.zip)"
				}
			}
			if kind == "" {
				return nil
			}
			fi, e := d.Info()
			if e != nil || fi.Size() <= 0 {
				return nil
			}
			seen[path] = true
			out.Packages = append(out.Packages, Package{
				Name:     d.Name(),
				Path:     path,
				Kind:     kind,
				Bytes:    priv.OnDisk(fi), // what removing it frees, not its length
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

// isInstallerZip inspects the ZIP central directory (up to 200 entries) for .app/, .pkg, .mpkg, or .dmg payloads.
func isInstallerZip(path string) bool {
	zr, err := zip.OpenReader(path)
	if err != nil {
		return false
	}
	defer zr.Close()
	limit := min(len(zr.File), 200)
	for i := 0; i < limit; i++ {
		name := strings.ToLower(zr.File[i].Name)
		if strings.Contains(name, "__macosx/") {
			continue
		}
		if strings.Contains(name, ".app/") || strings.HasSuffix(name, ".pkg") || strings.HasSuffix(name, ".mpkg") || strings.HasSuffix(name, ".dmg") {
			return true
		}
	}
	return false
}

// Remove permanently deletes selected installer packages (matching mo installer behavior).
func Remove(ctx context.Context, home string, pkgs []Package, progress func(int)) RemoveResult {
	out := RemoveResult{Removed: make(map[string]bool)}
	protected, err := whitelist.Load(home)
	if err != nil {
		out.Issues = append(out.Issues, err.Error())
		return out
	}
	for i, p := range pkgs {
		if ctx.Err() != nil {
			break
		}
		if progress != nil {
			progress(i)
		}
		if protected != nil && protected.Contains(p.Path) {
			out.Issues = append(out.Issues, p.Path+" · 已受 Mole 白名单保护")
			continue
		}
		if err := priv.SafeRemove(p.Path); err != nil {
			out.Issues = append(out.Issues, p.Path+" · "+err.Error())
			continue
		}
		out.Removed[p.Path] = true
		out.Bytes += p.Bytes
	}
	return out
}
