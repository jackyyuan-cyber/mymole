//go:build windows

package purge

import (
	"clearspace/internal/priv"
	"clearspace/internal/whitelist"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

const RecentThreshold = 7 * 24 * time.Hour

// Artifact represents a rebuildable project build/dependency folder.
type Artifact struct {
	Project    string
	ProjectDir string
	Name       string
	Kind       string
	Path       string
	Bytes      int64
	Modified   time.Time
	Recent     bool
	Selected   bool
}

type ScanResult struct {
	Artifacts []Artifact
	Roots     []string
	Issues    []string
}

type PurgeResult struct {
	Removed map[string]bool
	Bytes   int64
	Issues  []string
}

var artifactRules = map[string]struct {
	kind          string
	markers       []string
	checkGitTrack bool
}{
	"node_modules":  {kind: "Node 依赖", markers: []string{"package.json"}},
	"target":        {kind: "Rust / Maven 构建", markers: []string{"Cargo.toml", "pom.xml"}},
	".build":        {kind: "Swift 构建", markers: []string{"Package.swift"}},
	"build":         {kind: "项目构建产物", markers: []string{"package.json", "CMakeLists.txt", "build.gradle", "build.gradle.kts", "pubspec.yaml", "setup.py", "pyproject.toml"}, checkGitTrack: true},
	"dist":          {kind: "前端分发产物", markers: []string{"package.json", "pyproject.toml"}, checkGitTrack: true},
	".next":         {kind: "Next.js 缓存", markers: []string{"package.json"}},
	".nuxt":         {kind: "Nuxt 构建缓存", markers: []string{"package.json"}},
	".turbo":        {kind: "Turborepo 缓存", markers: []string{"package.json"}},
	".svelte-kit":   {kind: "SvelteKit 缓存", markers: []string{"package.json"}},
	".parcel-cache": {kind: "Parcel 缓存", markers: []string{"package.json"}},
	".venv":         {kind: "Python 虚拟环境", markers: []string{"pyproject.toml", "requirements.txt", "setup.py", "Pipfile"}},
	"venv":          {kind: "Python 虚拟环境", markers: []string{"pyproject.toml", "requirements.txt", "setup.py"}},
	"__pycache__":   {kind: "Python 字节码缓存"},
	".gradle":       {kind: "Gradle 缓存", markers: []string{"build.gradle", "build.gradle.kts", "settings.gradle", "settings.gradle.kts"}},
	".dart_tool":    {kind: "Flutter / Dart 缓存", markers: []string{"pubspec.yaml"}},
	".pytest_cache": {kind: "Pytest 缓存"},
	".mypy_cache":   {kind: "Mypy 缓存"},
	"coverage":      {kind: "测试覆盖率报告", markers: []string{"package.json", "pyproject.toml"}, checkGitTrack: true},
}

// Scan concurrently searches project roots for rebuildable build artifacts on Windows.
func Scan(ctx context.Context, home string, customRoots []string, now time.Time) (ScanResult, error) {
	roots := customRoots
	if len(roots) == 0 {
		loaded, _, err := whitelist.LoadPurgeRoots(home)
		if err != nil {
			return ScanResult{}, err
		}
		roots = loaded
	}
	protected, err := whitelist.Load(home)
	if err != nil {
		return ScanResult{}, err
	}

	seenRoots := make(map[string]bool)
	var uniqueRoots []string
	for _, root := range roots {
		cleanRoot := filepath.Clean(root)
		if info, err := os.Stat(cleanRoot); err == nil && info.IsDir() {
			key := strings.ToLower(cleanRoot)
			if seenRoots[key] {
				continue
			}
			seenRoots[key] = true
			uniqueRoots = append(uniqueRoots, cleanRoot)
		}
	}
	out := ScanResult{Roots: uniqueRoots}

	type cand struct {
		path          string
		name          string
		kind          string
		projectDir    string
		checkGitTrack bool
	}

	type seed struct {
		dir      string
		maxDepth int
	}
	var seeds []seed
	for _, cleanRoot := range uniqueRoots {
		f, err := os.Open(cleanRoot)
		if err != nil {
			continue
		}
		entries, _ := f.ReadDir(-1)
		_ = f.Close()
		for _, e := range entries {
			if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			name := e.Name()
			if name == ".git" || name == ".hg" || name == ".svn" || strings.EqualFold(name, "AppData") {
				continue
			}
			p := filepath.Join(cleanRoot, name)
			if protected != nil && protected.Contains(p) {
				continue
			}
			seeds = append(seeds, seed{dir: p, maxDepth: 4})
		}
	}

	workers := max(8, runtime.NumCPU())
	var candMu sync.Mutex
	var cands []cand
	seen := make(map[string]bool)

	var discWG sync.WaitGroup
	discSem := make(chan struct{}, workers)

	for _, sd := range seeds {
		if ctx.Err() != nil {
			break
		}
		discWG.Add(1)
		discSem <- struct{}{}
		go func(s seed) {
			defer discWG.Done()
			defer func() { <-discSem }()

			var walk func(dir string, depth int)
			walk = func(dir string, depth int) {
				if ctx.Err() != nil || depth > s.maxDepth {
					return
				}
				entries, err := priv.BulkReadDir(dir)
				if err != nil {
					return
				}
				for _, e := range entries {
					if ctx.Err() != nil {
						return
					}
					if !e.IsDir || e.IsLink {
						continue
					}
					name := e.Name
					if name == ".git" || name == ".hg" || name == ".svn" || name == "$RECYCLE.BIN" {
						continue
					}
					full := filepath.Join(dir, name)
					if protected != nil && protected.Contains(full) {
						continue
					}
					if rule, ok := artifactRules[name]; ok {
						if len(rule.markers) == 0 || hasAnyMarker(dir, rule.markers) {
							key := strings.ToLower(full)
							candMu.Lock()
							if !seen[key] {
								seen[key] = true
								cands = append(cands, cand{
									path:          full,
									name:          name,
									kind:          rule.kind,
									projectDir:    dir,
									checkGitTrack: rule.checkGitTrack,
								})
							}
							candMu.Unlock()
							continue // do not recurse inside a matched build artifact
						}
					}
					if strings.HasPrefix(name, ".") && name != ".cache" {
						continue
					}
					walk(full, depth+1)
				}
			}
			walk(s.dir, 1)
		}(sd)
	}
	discWG.Wait()
	if ctx.Err() != nil {
		return ScanResult{}, ctx.Err()
	}

	var resMu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, workers)

	for _, c := range cands {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(item cand) {
			defer wg.Done()
			defer func() { <-sem }()
			if item.checkGitTrack && hasGitTrackedFiles(ctx, item.projectDir, item.name) {
				return
			}
			size, latest, safe := inspectArtifact(ctx, item.path)
			if !safe || size <= 0 {
				return
			}
			recent := !latest.IsZero() && now.Sub(latest) < RecentThreshold
			resMu.Lock()
			out.Artifacts = append(out.Artifacts, Artifact{
				Project:    filepath.Base(item.projectDir),
				ProjectDir: item.projectDir,
				Name:       item.name,
				Kind:       item.kind,
				Path:       item.path,
				Bytes:      size,
				Modified:   latest,
				Recent:     recent,
				Selected:   !recent,
			})
			resMu.Unlock()
		}(c)
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ScanResult{}, ctx.Err()
	}

	sort.Slice(out.Artifacts, func(i, j int) bool {
		if out.Artifacts[i].Bytes == out.Artifacts[j].Bytes {
			return out.Artifacts[i].Path < out.Artifacts[j].Path
		}
		return out.Artifacts[i].Bytes > out.Artifacts[j].Bytes
	})
	return out, nil
}

func hasAnyMarker(dir string, markers []string) bool {
	for _, m := range markers {
		if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
			return true
		}
	}
	return false
}

func hasGitTrackedFiles(ctx context.Context, projectDir, relDir string) bool {
	if _, err := os.Stat(filepath.Join(projectDir, ".git")); err != nil {
		return false
	}
	cmd := exec.CommandContext(ctx, "git", "-C", projectDir, "ls-files", "--", relDir)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	out, err := cmd.Output()
	if err != nil {
		return false
	}
	return len(strings.TrimSpace(string(out))) > 0
}

func inspectArtifact(ctx context.Context, root string) (size int64, latest time.Time, safe bool) {
	var unsafeFlag atomic.Bool
	var totalBytes atomic.Int64
	var latestUnix atomic.Int64

	var walk func(dir string)
	walk = func(dir string) {
		if ctx.Err() != nil || unsafeFlag.Load() {
			return
		}
		entries, err := priv.BulkReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if ctx.Err() != nil || unsafeFlag.Load() {
				return
			}
			if e.IsLink {
				continue
			}
			low := strings.ToLower(e.Name)
			if e.IsDir {
				if low == ".git" {
					unsafeFlag.Store(true)
					return
				}
				walk(filepath.Join(dir, e.Name))
				continue
			}
			if !e.IsReg {
				continue
			}
			// Guard sensitive credential/key files from accidental deletion.
			if low == ".env" || low == "id_rsa" || low == "id_ed25519" ||
				strings.HasSuffix(low, ".pem") || strings.HasSuffix(low, ".key") || strings.HasSuffix(low, ".pfx") || strings.HasSuffix(low, ".p12") {
				unsafeFlag.Store(true)
				return
			}
			totalBytes.Add(e.Alloc)
			if ts := e.ModTime.UnixNano(); ts > latestUnix.Load() {
				latestUnix.Store(ts)
			}
		}
	}
	walk(root)
	if unsafeFlag.Load() {
		return 0, time.Time{}, false
	}
	var mod time.Time
	if ns := latestUnix.Load(); ns > 0 {
		mod = time.Unix(0, ns)
	}
	return totalBytes.Load(), mod, true
}

// Clean permanently deletes selected build artifacts after whitelist & safety validation.
func Clean(ctx context.Context, home string, artifacts []Artifact, progress func(int)) PurgeResult {
	out := PurgeResult{Removed: make(map[string]bool)}
	protected, _ := whitelist.Load(home)
	for i, a := range artifacts {
		if ctx.Err() != nil {
			break
		}
		if progress != nil {
			progress(i)
		}
		if protected != nil && protected.Contains(a.Path) {
			out.Issues = append(out.Issues, a.Path+" · 已受保护名单保护")
			continue
		}
		if err := priv.SafeRemove(a.Path); err != nil {
			out.Issues = append(out.Issues, a.Path+" · "+err.Error())
			continue
		}
		out.Removed[a.Path] = true
		out.Bytes += a.Bytes
	}
	return out
}
