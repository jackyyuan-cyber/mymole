package agents

import (
	"clearspace/internal/priv"
	"clearspace/internal/whitelist"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

// Guard is how long a file must have sat untouched before it is offered. An
// agent that is running right now is still writing its session, its shell
// snapshot and its log; none of those may go from under it.
const Guard = 24 * time.Hour

// Item is one classified slice of an agent's footprint.
type Item struct {
	AgentID, Agent string
	App            string // macOS bundle name of the owning desktop app, if any
	Kind           Kind
	Label          string
	Path           string
	Bytes          int64     // what removing it frees; for a read-only item, what it holds
	Files          int64     // files counted in Bytes
	Units          int       // sessions (or other units) counted in Bytes
	Noun           string    // what a unit is called
	Modified       time.Time // newest file counted
	Held           int64     // bytes left alone because they were touched inside the guard
	ReadOnly       bool      // measured only
	Note           string    // why it is read-only
	Running        bool      // the owning desktop app is open
	Selected       bool
	rule           *rule
}

type ScanResult struct {
	Items  []Item
	Issues []string
}

type CleanOptions struct {
	Permanent bool // user data skips the Trash; rebuildable kinds always do
	TrashFn   func(string) error
}

type CleanResult struct {
	Removed map[string]bool
	Bytes   int64
	Issues  []string
}

// tally sums the files of one walk that may go.
type tally struct {
	bytes, files, held int64
	newest             time.Time
}

func (t *tally) add(o tally) {
	t.bytes += o.bytes
	t.files += o.files
	t.held += o.held
	if o.newest.After(t.newest) {
		t.newest = o.newest
	}
}

type walker struct {
	ctx       context.Context
	cutoff    time.Time
	protected *whitelist.Set
}

func (w walker) old(e priv.BulkEntry) bool {
	return e.IsReg && e.Nlink <= 1 && !e.ModTime.After(w.cutoff)
}

// measure sums dir into t and reports whether the whole subtree may go: no
// recent file, nothing protected and nothing unreadable. A symlink does not
// stand in the way: it leaves with its folder as a link, its target untouched.
// It is never followed and never removed on its own.
func (w walker) measure(dir string, t *tally) bool {
	if w.ctx.Err() != nil || w.protected.Contains(dir) {
		return false
	}
	entries, err := priv.BulkReadDir(dir)
	if err != nil {
		return false
	}
	all := true
	for _, e := range entries {
		full := filepath.Join(dir, e.Name)
		switch {
		case e.IsLink:
		case e.IsDir:
			if !w.measure(full, t) {
				all = false
			}
		case w.old(e) && !w.protected.Contains(full):
			t.bytes += e.Alloc
			t.files++
			if e.ModTime.After(t.newest) {
				t.newest = e.ModTime
			}
		default:
			all = false
			if e.IsReg {
				t.held += e.Alloc
			}
		}
	}
	return all
}

// unitOf is one group of a directory's children that goes or stays together.
type unitOf struct {
	paths []string
	tally tally
	clear bool // nothing in it stands in the way
}

// units groups root's children by the rule's key and measures each group.
func (w walker) units(root string, key func(string) string) []*unitOf {
	entries, err := priv.BulkReadDir(root)
	if err != nil {
		return nil
	}
	byKey := map[string]*unitOf{}
	var order []*unitOf
	for _, e := range entries {
		k := key(e.Name)
		if k == "" {
			continue
		}
		u := byKey[k]
		if u == nil {
			u = &unitOf{clear: true}
			byKey[k] = u
			order = append(order, u)
		}
		full := filepath.Join(root, e.Name)
		u.paths = append(u.paths, full)
		switch {
		case e.IsLink:
			// A unit is never a bare link: a linked folder is someone else's.
			u.clear = false
		case e.IsDir:
			if !w.measure(full, &u.tally) {
				u.clear = false
			}
		case w.old(e) && !w.protected.Contains(full):
			u.tally.bytes += e.Alloc
			u.tally.files++
			if e.ModTime.After(u.tally.newest) {
				u.tally.newest = e.ModTime
			}
		default:
			u.clear = false
			if e.IsReg {
				u.tally.held += e.Alloc
			}
		}
	}
	return order
}

// Scan measures every known agent's files under home. Only what exists is
// reported, so an agent that was never installed leaves no row.
func Scan(ctx context.Context, home string, now time.Time) (ScanResult, error) {
	return scan(ctx, home, now, registry())
}

func scan(ctx context.Context, home string, now time.Time, reg []Agent) (ScanResult, error) {
	var out ScanResult
	actual, err := filepath.EvalSymlinks(home)
	if err != nil || !filepath.IsAbs(actual) || actual == string(filepath.Separator) {
		return out, errors.New("无法访问用户主目录")
	}
	protected, err := whitelist.Load(actual)
	if err != nil {
		return out, err
	}
	w := walker{ctx: ctx, cutoff: now.Add(-Guard), protected: protected}
	running := priv.RunningProcessesCtx(ctx)

	var mu sync.Mutex
	var wg sync.WaitGroup
	sem := make(chan struct{}, max(4, min(runtime.NumCPU(), 8)))
	for ai := range reg {
		ag := &reg[ai]
		open := appRunning(running, ag)
		for ri := range ag.rules {
			r := &ag.rules[ri]
			for _, target := range targets(actual, r) {
				if ctx.Err() != nil {
					break
				}
				wg.Add(1)
				sem <- struct{}{}
				go func() {
					defer wg.Done()
					defer func() { <-sem }()
					it, ok := w.item(target, r)
					if !ok {
						return
					}
					it.AgentID, it.Agent, it.App, it.Running = ag.ID, ag.Name, ag.App, open
					it.Selected = r.kind.Rebuildable() && !r.optIn && !it.ReadOnly && !open
					mu.Lock()
					out.Items = append(out.Items, it)
					mu.Unlock()
				}()
			}
		}
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return ScanResult{}, err
	}
	sort.Slice(out.Items, func(i, j int) bool {
		a, b := out.Items[i], out.Items[j]
		if a.Bytes != b.Bytes {
			return a.Bytes > b.Bytes
		}
		return a.Path < b.Path
	})
	return out, nil
}

// appRunning reports whether the agent's desktop app is open. A CLI of the
// same name does not count: its files are covered by the guard window alone.
func appRunning(running map[string]bool, ag *Agent) bool {
	if len(ag.Procs) == 0 || len(running) == 0 {
		return false
	}
	if runtime.GOOS != "darwin" {
		return priv.AnyProcessRunning(running, ag.Procs...)
	}
	for _, name := range ag.Procs {
		suffix := strings.ToLower(ag.App + ".app/Contents/MacOS/" + name)
		for proc := range running {
			if strings.HasSuffix(proc, suffix) {
				return true
			}
		}
	}
	return false
}

// targets resolves a rule to the paths it lists: the path itself, its glob
// matches, or the directories `expand` levels below it.
func targets(home string, r *rule) []string {
	root := filepath.Join(home, filepath.FromSlash(r.rel))
	roots := []string{root}
	if strings.Contains(r.rel, "*") {
		roots, _ = filepath.Glob(root)
	}
	for depth := 0; depth < r.expand; depth++ {
		var next []string
		for _, dir := range roots {
			entries, err := priv.BulkReadDir(dir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if e.IsDir && !e.IsLink {
					next = append(next, filepath.Join(dir, e.Name))
				}
			}
		}
		roots = next
	}
	return roots
}

// item measures one target. It reports false when there is nothing to show.
func (w walker) item(path string, r *rule) (Item, bool) {
	it := Item{Kind: r.kind, Label: r.label, Path: path, Noun: r.noun, rule: r}
	if r.name != nil {
		it.Label = r.name(path)
	}
	if w.protected.Contains(path) {
		return it, false
	}
	// A path that is, or sits behind, a symlink belongs to wherever it points.
	if real, err := filepath.EvalSymlinks(path); err != nil || real != path {
		return it, false
	}
	info, err := os.Lstat(path)
	if err != nil {
		return it, false
	}

	var t tally
	switch {
	case r.readOnly != "":
		it.ReadOnly, it.Note = true, r.readOnly
		if info.IsDir() {
			t.bytes, t.files = priv.FastDirUsage(w.ctx, path)
			t.newest = info.ModTime()
		} else {
			t = fileWithJournals(path)
		}
	case !info.IsDir():
		return it, false
	case r.unit != nil:
		for _, u := range w.units(path, r.unit) {
			if u.clear {
				t.add(u.tally)
				it.Units++
			} else {
				t.held += u.tally.bytes + u.tally.held
			}
		}
	case r.whole:
		if !w.measure(path, &t) {
			t = tally{held: t.bytes + t.held}
		}
	default:
		w.measure(path, &t)
		if r.noun != "" {
			it.Units = int(t.files)
		}
	}
	it.Bytes, it.Files, it.Held, it.Modified = t.bytes, t.files, t.held, t.newest
	return it, it.Bytes > 0
}

// fileWithJournals sizes a database together with its -wal, -shm and -journal.
func fileWithJournals(path string) tally {
	var t tally
	entries, err := priv.BulkReadDir(filepath.Dir(path))
	if err != nil {
		return t
	}
	base := filepath.Base(path)
	for _, e := range entries {
		if !e.IsReg || (e.Name != base && !strings.HasPrefix(e.Name, base+"-")) {
			continue
		}
		t.bytes += e.Alloc
		t.files++
		if e.ModTime.After(t.newest) {
			t.newest = e.ModTime
		}
	}
	return t
}

var cwdField = regexp.MustCompile(`"cwd":"((?:[^"\\]|\\.)*)"`)

// claudeProjectName names a ~/.claude/projects folder after the directory its
// sessions ran in. The folder name encodes that path with every separator
// flattened to "-", which cannot be undone, so the path is read from a
// transcript; the encoded name is the fallback.
func claudeProjectName(dir string) string {
	cwd := ""
	if entries, err := os.ReadDir(dir); err == nil {
		tried := 0
		for _, e := range entries {
			if e.IsDir() || !strings.HasSuffix(e.Name(), ".jsonl") {
				continue
			}
			if cwd = transcriptCwd(filepath.Join(dir, e.Name())); cwd != "" || tried == 3 {
				break
			}
			tried++
		}
	}
	if cwd == "" {
		// No transcript names it: drop the encoded home prefix and keep the rest.
		name := filepath.Base(dir)
		home := filepath.Dir(filepath.Dir(filepath.Dir(dir)))
		name = strings.TrimPrefix(name, flatten(home)+"-")
		if repo, tree, ok := strings.Cut(name, "--claude-worktrees-"); ok {
			return repo + " · 工作树 " + tree
		}
		return strings.TrimLeft(name, "-")
	}
	cwd = filepath.ToSlash(cwd)
	if repo, tree, ok := strings.Cut(cwd, "/.claude/worktrees/"); ok {
		return pathBase(repo) + " · 工作树 " + tree
	}
	return pathBase(cwd)
}

// flatten encodes a path the way Claude Code names its project folders.
func flatten(p string) string {
	return strings.Map(func(r rune) rune {
		if r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' {
			return r
		}
		return '-'
	}, p)
}

func pathBase(p string) string {
	p = strings.TrimRight(p, "/")
	if i := strings.LastIndex(p, "/"); i >= 0 {
		return p[i+1:]
	}
	return p
}

func transcriptCwd(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	buf := make([]byte, 64<<10)
	n, _ := io.ReadFull(f, buf)
	m := cwdField.FindSubmatch(buf[:n])
	if m == nil {
		return ""
	}
	return strings.NewReplacer(`\\`, `\`, `\/`, `/`, `\"`, `"`).Replace(string(m[1]))
}

// Clean removes the chosen items, measuring each again first: the guard
// window is taken from the moment of cleaning, not of the scan, so a session
// resumed in between is left alone.
func Clean(ctx context.Context, home string, items []Item, opts CleanOptions, progress func(int)) CleanResult {
	out := CleanResult{Removed: make(map[string]bool)}
	actual, err := filepath.EvalSymlinks(home)
	if err != nil {
		out.Issues = append(out.Issues, err.Error())
		return out
	}
	protected, err := whitelist.Load(actual)
	if err != nil {
		out.Issues = append(out.Issues, err.Error())
		return out
	}
	w := walker{ctx: ctx, cutoff: time.Now().Add(-Guard), protected: protected}

	for i, it := range items {
		if ctx.Err() != nil {
			break
		}
		if progress != nil {
			progress(i)
		}
		if it.rule == nil || it.ReadOnly || it.rule.readOnly != "" {
			out.Issues = append(out.Issues, it.Path+" · 仅展示，不可清理")
			continue
		}
		if protected.Contains(it.Path) {
			out.Issues = append(out.Issues, it.Path+" · 已受 Mole 白名单保护")
			continue
		}
		if !strings.HasPrefix(it.Path, actual+string(filepath.Separator)) {
			out.Issues = append(out.Issues, it.Path+" · 不在用户主目录内")
			continue
		}
		if err := priv.VerifyNoSymlinkRedirect(it.Path, actual); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				out.Issues = append(out.Issues, it.Path+" · "+err.Error())
			}
			continue
		}
		rm := remover{walker: w, permanent: opts.Permanent || it.Kind.Rebuildable(), trash: opts.TrashFn}
		switch r := it.rule; {
		case r.unit != nil:
			for _, u := range w.units(it.Path, r.unit) {
				if !u.clear {
					continue
				}
				gone := true
				for _, p := range u.paths {
					gone = rm.remove(p) && gone
				}
				if gone {
					rm.freed += u.tally.bytes
				}
			}
		case r.whole:
			var t tally
			if w.measure(it.Path, &t) {
				if rm.remove(it.Path) {
					rm.freed += t.bytes
				}
			} else {
				out.Issues = append(out.Issues, it.Path+" · 近 24 小时内有改动，已跳过")
				continue
			}
		default:
			rm.sweep(it.Path)
		}
		if rm.failed > 0 {
			out.Issues = append(out.Issues, fmt.Sprintf("%s · %d 项清理失败：%v", it.Path, rm.failed, rm.firstErr))
		}
		if rm.freed > 0 || rm.failed == 0 {
			out.Removed[it.Path] = true
		}
		out.Bytes += rm.freed
	}
	return out
}

type remover struct {
	walker
	permanent bool
	trash     func(string) error
	freed     int64
	failed    int
	firstErr  error
}

func (rm *remover) remove(path string) bool {
	if err := priv.TrashOrRemove(path, rm.permanent, rm.trash); err != nil && !errors.Is(err, fs.ErrNotExist) {
		rm.failed++
		if rm.firstErr == nil {
			rm.firstErr = err
		}
		return false
	}
	return true
}

// sweep empties dir of what may go and keeps dir itself. A subtree with
// nothing recent in it leaves in one piece, so the Trash holds folders that
// can be put back rather than thousands of loose files.
func (rm *remover) sweep(dir string) {
	entries, err := priv.BulkReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if rm.ctx.Err() != nil {
			return
		}
		full := filepath.Join(dir, e.Name)
		switch {
		case e.IsDir && !e.IsLink:
			var t tally
			if rm.measure(full, &t) {
				if rm.remove(full) {
					rm.freed += t.bytes
				}
			} else {
				rm.sweep(full)
			}
		case rm.old(e) && !rm.protected.Contains(full):
			if rm.remove(full) {
				rm.freed += e.Alloc
			}
		}
	}
}
