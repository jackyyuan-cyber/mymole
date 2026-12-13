//go:build darwin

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

// Artifact represents a rebuildable project build/dependency folder discovered by mo purge.
type Artifact struct {
	Project    string
	ProjectDir string
	Name       string
	Kind       string
	Path       string
	Bytes      int64
	Modified   time.Time
	Recent     bool // modified within 7 days -> unselected by default (matches mo purge)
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

// artifactRules maps folder names to display kinds, sibling project markers,
// and whether the folder could plausibly be committed to Git (needing `git ls-files` verification).
var artifactRules = map[string]struct {
	kind           string
	markers        []string
	checkGitTrack  bool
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
	"Pods":          {kind: "CocoaPods 依赖", markers: []string{"Podfile"}, checkGitTrack: true},
	".dart_tool":    {kind: "Flutter / Dart 缓存", markers: []string{"pubspec.yaml"}},
	".pytest_cache": {kind: "Pytest 缓存"},
	".mypy_cache":   {kind: "Mypy 缓存"},
	"coverage":      {kind: "测试覆盖率报告", markers: []string{"package.json", "pyproject.toml"}, checkGitTrack: true},
}

// Scan concurrently searches project roots for rebuildable build artifacts, protecting nested git repos,
// Git-tracked build outputs, and deployment keypairs.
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

	// Deduplicate roots by (dev, ino) so case-insensitive APFS never scans ~/workspace and ~/Workspace twice.
	type devIno struct {
		dev int32
		ino uint64
	}
	seenRoots := make(map[devIno]bool)
	var uniqueRoots []string
	for _, root := range roots {
		cleanRoot := filepath.Clean(root)
		if info, err := os.Stat(cleanRoot); err == nil && info.IsDir() {
			if st, ok := info.Sys().(*syscall.Stat_t); ok {
				k := devIno{dev: st.Dev, ino: st.Ino}
				if seenRoots[k] {
					continue
				}
				seenRoots[k] = true
			}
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

	// Collect top-level project seeds so all repos scan in parallel across CPU cores!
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
		f.Close()
		for _, e := range entries {
			if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
				continue
			}
			name := e.Name()
			if name == ".git" || name == ".hg" || name == ".svn" || name == "Library" {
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

			var local []cand
			var walk func(dir string, depth int)
			walk = func(dir string, depth int) {
				if ctx.Err() != nil || depth > s.maxDepth {
					return
				}
				name := filepath.Base(dir)
				if rule, ok := artifactRules[name]; ok {
					parent := filepath.Dir(dir)
					if hasAnyMarker(parent, rule.markers) {
						local = append(local, cand{
							path:          dir,
							name:          name,
							kind:          rule.kind,
							projectDir:    parent,
							checkGitTrack: rule.checkGitTrack,
						})
						return // Never descend inside a matched artifact
					}
				}
				if depth == s.maxDepth {
					return
				}
				f, err := os.Open(dir)
				if err != nil {
					return
				}
				entries, _ := f.ReadDir(-1)
				f.Close()
				for _, e := range entries {
					if ctx.Err() != nil {
						return
					}
					if !e.IsDir() || e.Type()&os.ModeSymlink != 0 {
						continue
					}
					en := e.Name()
					if en == ".git" || en == ".hg" || en == ".svn" || en == "Library" || strings.HasSuffix(en, ".app") {
						continue
					}
					child := filepath.Join(dir, en)
					if protected != nil && protected.Contains(child) {
						continue
					}
					walk(child, depth+1)
				}
			}
			walk(s.dir, 0)

			if len(local) > 0 {
				candMu.Lock()
				for _, c := range local {
					if !seen[c.path] {
						seen[c.path] = true
						cands = append(cands, c)
					}
				}
				candMu.Unlock()
			}
		}(sd)
	}
	discWG.Wait()
	if ctx.Err() != nil {
		return ScanResult{}, ctx.Err()
	}

	// Measure candidate sizes & safety concurrently using unsorted ReadDir(-1)
	type measured struct {
		art Artifact
		ok  bool
	}
	res := make([]measured, len(cands))
	var wg sync.WaitGroup
	sem := make(chan struct{}, workers)

	for i, c := range cands {
		if ctx.Err() != nil {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(idx int, cd cand) {
			defer wg.Done()
			defer func() { <-sem }()
			if cd.checkGitTrack && hasGitTrackedFiles(ctx, cd.projectDir, cd.name) {
				return
			}
			sz, latest, safe := inspectArtifact(ctx, cd.path)
			if !safe || sz <= 0 {
				return
			}
			recent := latest.After(now.Add(-RecentThreshold))
			res[idx] = measured{
				ok: true,
				art: Artifact{
					Project:    filepath.Base(cd.projectDir),
					ProjectDir: cd.projectDir,
					Name:       cd.name,
					Kind:       cd.kind,
					Path:       cd.path,
					Bytes:      sz,
					Modified:   latest,
					Recent:     recent,
					Selected:   !recent,
				},
			}
		}(i, c)
	}
	wg.Wait()
	if ctx.Err() != nil {
		return ScanResult{}, ctx.Err()
	}

	for _, m := range res {
		if m.ok {
			out.Artifacts = append(out.Artifacts, m.art)
		}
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
	if len(markers) == 0 {
		return true
	}
	for _, m := range markers {
		if _, err := os.Stat(filepath.Join(dir, m)); err == nil {
			return true
		}
	}
	return false
}

// hasGitTrackedFiles reports whether relDir inside projectDir contains files tracked by Git,
// protecting committed dist/build directories from ever being purged (matching mo purge).
func hasGitTrackedFiles(ctx context.Context, projectDir, relDir string) bool {
	if _, err := os.Stat(filepath.Join(projectDir, ".git")); err != nil {
		return false
	}
	out, err := exec.CommandContext(ctx, "/usr/bin/git", "-C", projectDir, "ls-files", "--", relDir).Output()
	if err != nil {
		return false
	}
	return len(strings.TrimSpace(string(out))) > 0
}

// inspectArtifact measures size and latest mtime using macOS getattrlistbulk(2)
// (zero per-file lstat syscalls) with parallel depth-0 subdirectory fan-out for massive
// node_modules / target / .venv trees, rejecting nested .git or deployment keypair files.
func inspectArtifact(ctx context.Context, root string) (size int64, latest time.Time, safe bool) {
	var unsafe atomic.Bool

	walkSub := func(startDir string, startDepth int) (subSize int64, subLatest time.Time) {
		var walk func(dir string, depth int)
		walk = func(dir string, depth int) {
			if unsafe.Load() || ctx.Err() != nil {
				return
			}
			entries, err := priv.BulkReadDir(dir)
			if err != nil {
				return
			}
			for _, e := range entries {
				if unsafe.Load() || ctx.Err() != nil {
					return
				}
				if e.IsLink {
					continue
				}
				if e.IsDir {
					if e.Name == ".git" {
						unsafe.Store(true)
						return
					}
					walk(filepath.Join(dir, e.Name), depth+1)
					continue
				}
				if depth <= 2 {
					low := strings.ToLower(e.Name)
					if strings.HasSuffix(low, ".pem") || strings.HasSuffix(low, ".key") || low == "id_rsa" || low == "id_ed25519" {
						unsafe.Store(true)
						return
					}
				}
				if e.IsReg {
					subSize += e.Alloc
					if e.ModTime.After(subLatest) {
						subLatest = e.ModTime
					}
				}
			}
		}
		walk(startDir, startDepth)
		return subSize, subLatest
	}

	topEntries, err := priv.BulkReadDir(root)
	if err != nil {
		return 0, time.Time{}, true
	}
	var subDirs []string
	for _, e := range topEntries {
		if unsafe.Load() || ctx.Err() != nil {
			return 0, time.Time{}, false
		}
		if e.IsLink {
			continue
		}
		if e.IsDir {
			if e.Name == ".git" {
				return 0, time.Time{}, false
			}
			subDirs = append(subDirs, filepath.Join(root, e.Name))
			continue
		}
		low := strings.ToLower(e.Name)
		if strings.HasSuffix(low, ".pem") || strings.HasSuffix(low, ".key") || low == "id_rsa" || low == "id_ed25519" {
			return 0, time.Time{}, false
		}
		if e.IsReg {
			size += e.Alloc
			if e.ModTime.After(latest) {
				latest = e.ModTime
			}
		}
	}

	if len(subDirs) < 8 {
		for _, sd := range subDirs {
			b, m := walkSub(sd, 1)
			if unsafe.Load() {
				return 0, time.Time{}, false
			}
			size += b
			if m.After(latest) {
				latest = m
			}
		}
		return size, latest, !unsafe.Load()
	}

	type part struct {
		b int64
		m time.Time
	}
	parts := make([]part, len(subDirs))
	var wg sync.WaitGroup
	// Dedicated inner semaphore avoids re-entering outer Scan worker semaphore (no deadlock).
	subSem := make(chan struct{}, max(4, min(runtime.NumCPU(), len(subDirs))))
	for i, sd := range subDirs {
		if unsafe.Load() || ctx.Err() != nil {
			break
		}
		wg.Add(1)
		subSem <- struct{}{}
		go func(idx int, d string) {
			defer wg.Done()
			defer func() { <-subSem }()
			b, m := walkSub(d, 1)
			parts[idx] = part{b: b, m: m}
		}(i, sd)
	}
	wg.Wait()
	if unsafe.Load() {
		return 0, time.Time{}, false
	}
	for _, p := range parts {
		size += p.b
		if p.m.After(latest) {
			latest = p.m
		}
	}
	return size, latest, true
}

// Clean permanently deletes selected project artifacts (matching mo purge behavior).
func Clean(ctx context.Context, home string, artifacts []Artifact, progress func(int)) PurgeResult {
	out := PurgeResult{Removed: make(map[string]bool)}
	protected, err := whitelist.Load(home)
	if err != nil {
		out.Issues = append(out.Issues, err.Error())
		return out
	}
	for i, a := range artifacts {
		if ctx.Err() != nil {
			break
		}
		if progress != nil {
			progress(i)
		}
		if protected != nil && protected.Contains(a.Path) {
			out.Issues = append(out.Issues, a.Path+" · 已受 Mole 白名单保护")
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
