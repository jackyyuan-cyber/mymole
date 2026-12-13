package agents

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	oldSession   = "11111111-2222-3333-4444-555555555555"
	liveSession  = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	mixedSession = "99999999-8888-7777-6666-555555555555"
)

// put writes a file under home and ages it.
func put(t *testing.T, home, rel, body string, age time.Duration) string {
	t.Helper()
	p := filepath.Join(home, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	when := time.Now().Add(-age)
	if err := os.Chtimes(p, when, when); err != nil {
		t.Fatal(err)
	}
	return p
}

func testHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return home
}

func scanHome(t *testing.T, home string) []Item {
	t.Helper()
	res, err := Scan(context.Background(), home, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return res.Items
}

func find(t *testing.T, items []Item, suffix string) Item {
	t.Helper()
	suffix = filepath.FromSlash(suffix)
	for _, it := range items {
		if strings.HasSuffix(it.Path, suffix) {
			return it
		}
	}
	t.Fatalf("no item for %s in %d items", suffix, len(items))
	return Item{}
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

const week = 7 * 24 * time.Hour

func TestClaudeSessionsGoByWholeSessionAndSpareMemory(t *testing.T) {
	home := testHome(t)
	proj := ".claude/projects/-Users-me-work-shop/"
	oldLog := put(t, home, proj+oldSession+".jsonl", `{"type":"user","cwd":"/Users/me/work/shop","x":1}`, week)
	oldSide := put(t, home, proj+oldSession+"/tool-results/a.txt", "out", week)
	liveLog := put(t, home, proj+liveSession+".jsonl", `{"cwd":"/Users/me/work/shop"}`, time.Minute)
	// A long-running session: the transcript is being written, its side files are days old.
	mixedLog := put(t, home, proj+mixedSession+".jsonl", "{}", time.Minute)
	mixedSide := put(t, home, proj+mixedSession+"/tool-results/b.txt", "kept", week)
	memory := put(t, home, proj+"memory/MEMORY.md", "notes", week)

	it := find(t, scanHome(t, home), "-Users-me-work-shop")
	if it.Kind != Sessions || it.Label != "shop" || it.Units != 1 || it.Files != 2 {
		t.Fatalf("got kind=%d label=%q units=%d files=%d", it.Kind, it.Label, it.Units, it.Files)
	}
	if it.Selected {
		t.Fatal("sessions must not be chosen by default")
	}
	if it.Held == 0 {
		t.Fatal("live sessions should be reported as held back")
	}

	var trashed []string
	res := Clean(context.Background(), home, []Item{it}, CleanOptions{TrashFn: func(p string) error {
		trashed = append(trashed, p)
		return os.RemoveAll(p)
	}}, nil)
	if len(res.Issues) > 0 || !res.Removed[it.Path] {
		t.Fatalf("clean: %+v", res)
	}
	if exists(oldLog) || exists(oldSide) {
		t.Fatal("old session survived")
	}
	for _, p := range []string{liveLog, mixedLog, mixedSide, memory} {
		if !exists(p) {
			t.Fatalf("%s was removed", p)
		}
	}
	if len(trashed) != 2 {
		t.Fatalf("session data should go to the Trash as its two entries, got %v", trashed)
	}
}

func TestWorktreeProjectsAreNamedAfterTheirRepo(t *testing.T) {
	home := testHome(t)
	put(t, home, ".claude/projects/-enc/"+oldSession+".jsonl",
		`{"cwd":"/Users/me/work/shop/.claude/worktrees/fix-cart-1a2b"}`, week)
	if it := find(t, scanHome(t, home), "-enc"); it.Label != "shop · 工作树 fix-cart-1a2b" {
		t.Fatalf("label %q", it.Label)
	}
}

func TestLogsAreChosenAndRemovedOutrightKeepingRecentFiles(t *testing.T) {
	home := testHome(t)
	oldLog := put(t, home, ".claude/debug/2026/old.txt", "old", week)
	newLog := put(t, home, ".claude/debug/new.txt", "new", time.Minute)

	it := find(t, scanHome(t, home), ".claude/debug")
	if it.Kind != Logs || !it.Selected || it.Files != 1 {
		t.Fatalf("got %+v", it)
	}
	res := Clean(context.Background(), home, []Item{it}, CleanOptions{TrashFn: func(string) error {
		t.Fatal("rebuildable files must not be sent to the Trash")
		return nil
	}}, nil)
	if len(res.Issues) > 0 || res.Bytes <= 0 {
		t.Fatalf("clean: %+v", res)
	}
	if exists(oldLog) || exists(filepath.Dir(oldLog)) {
		t.Fatal("old log folder survived")
	}
	if !exists(newLog) {
		t.Fatal("recent log was removed")
	}
	if !exists(filepath.Join(home, ".claude", "debug")) {
		t.Fatal("the folder itself must stay")
	}
}

func TestCodexSessionsListByMonth(t *testing.T) {
	home := testHome(t)
	a := put(t, home, ".codex/sessions/2026/06/08/rollout-a.jsonl.zst", "aa", 30*24*time.Hour)
	b := put(t, home, ".codex/sessions/2026/06/09/rollout-b.jsonl.zst", "bb", 30*24*time.Hour)
	live := put(t, home, ".codex/sessions/2026/12/13/rollout-c.jsonl", "cc", time.Minute)
	old12 := put(t, home, ".codex/sessions/2026/12/01/rollout-d.jsonl.zst", "dd", week)

	items := scanHome(t, home)
	june := find(t, items, "sessions/2026/06")
	if june.Label != "2026 年 06 月" || june.Units != 2 || june.Selected {
		t.Fatalf("june: %+v", june)
	}
	dec := find(t, items, "sessions/2026/12")
	if dec.Units != 1 || dec.Held == 0 {
		t.Fatalf("december: %+v", dec)
	}
	res := Clean(context.Background(), home, []Item{june, dec}, CleanOptions{Permanent: true}, nil)
	if len(res.Issues) > 0 {
		t.Fatalf("clean: %+v", res)
	}
	if exists(a) || exists(b) || exists(old12) {
		t.Fatal("old sessions survived")
	}
	if !exists(live) {
		t.Fatal("today's session was removed")
	}
}

func TestDatabasesAreMeasuredWithJournalsAndNeverRemoved(t *testing.T) {
	home := testHome(t)
	db := put(t, home, ".codex/thread_history_1.sqlite", strings.Repeat("d", 9000), week)
	wal := put(t, home, ".codex/thread_history_1.sqlite-wal", strings.Repeat("w", 9000), week)

	it := find(t, scanHome(t, home), "thread_history_1.sqlite")
	if !it.ReadOnly || it.Selected || it.Files != 2 || it.Note == "" {
		t.Fatalf("got %+v", it)
	}
	res := Clean(context.Background(), home, []Item{it}, CleanOptions{Permanent: true}, nil)
	if len(res.Removed) != 0 || len(res.Issues) != 1 {
		t.Fatalf("clean: %+v", res)
	}
	if !exists(db) || !exists(wal) {
		t.Fatal("database was removed")
	}
}

func TestBackupsGoWholeOrNotAtAll(t *testing.T) {
	home := testHome(t)
	oldBackup := put(t, home, ".codex/backups/old-run/a/b.bin", "bb", week)
	put(t, home, ".codex/backups/busy-run/old.bin", "oo", week)
	busy := put(t, home, ".codex/backups/busy-run/new.bin", "nn", time.Minute)

	items := scanHome(t, home)
	for _, it := range items {
		if strings.HasSuffix(it.Path, "busy-run") {
			t.Fatal("a backup still being written must not be offered")
		}
	}
	it := find(t, items, "backups/old-run")
	if it.Kind != Snapshots || it.Selected || it.Label != "备份 · old-run" {
		t.Fatalf("got %+v", it)
	}
	res := Clean(context.Background(), home, []Item{it}, CleanOptions{Permanent: true}, nil)
	if !res.Removed[it.Path] || exists(filepath.Dir(filepath.Dir(oldBackup))) {
		t.Fatalf("clean: %+v", res)
	}
	if !exists(busy) {
		t.Fatal("busy backup was touched")
	}
}

func TestLinksInsideABackupLeaveWithItUntouched(t *testing.T) {
	home := testHome(t)
	target := put(t, t.TempDir(), "real/data.txt", "data", week)
	put(t, home, ".codex/backups/run/a.bin", "aa", week)
	if err := os.Symlink(filepath.Dir(target), filepath.Join(home, ".codex", "backups", "run", "link")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	it := find(t, scanHome(t, home), "backups/run")
	if it.Files != 1 {
		t.Fatalf("a link's target must not be counted: %+v", it)
	}
	res := Clean(context.Background(), home, []Item{it}, CleanOptions{Permanent: true}, nil)
	if !res.Removed[it.Path] || exists(it.Path) {
		t.Fatalf("clean: %+v", res)
	}
	if !exists(target) {
		t.Fatal("the link's target was removed")
	}
}

func TestProjectsWithoutATranscriptPathFallBackToTheFolderName(t *testing.T) {
	home := testHome(t)
	enc := flatten(home) + "-work-shop--claude-worktrees-fix-1a2b"
	put(t, home, ".claude/projects/"+enc+"/"+oldSession+".jsonl", "{}", week)
	if it := find(t, scanHome(t, home), enc); it.Label != "work-shop · 工作树 fix-1a2b" {
		t.Fatalf("label %q", it.Label)
	}
}

func TestSymlinkedFoldersAreNotFollowed(t *testing.T) {
	home := testHome(t)
	outside := put(t, t.TempDir(), "elsewhere/keep.log", "keep", week)
	if err := os.MkdirAll(filepath.Join(home, ".copilot"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Dir(outside), filepath.Join(home, ".copilot", "logs")); err != nil {
		t.Skip("symlinks unavailable:", err)
	}
	for _, it := range scanHome(t, home) {
		if it.AgentID == "copilot" {
			t.Fatalf("symlinked folder was listed: %+v", it)
		}
	}
}

func TestSessionIDAcceptsOnlyTranscriptNames(t *testing.T) {
	for name, want := range map[string]string{
		oldSession + ".jsonl":                  oldSession,
		oldSession:                             oldSession,
		"memory":                               "",
		"MEMORY.md":                            "",
		"1111111-2222-3333-4444-555555555555x": "",
		"zzzzzzzz-2222-3333-4444-555555555555": "",
	} {
		if got := sessionID(name); got != want {
			t.Errorf("sessionID(%q) = %q, want %q", name, got, want)
		}
	}
}
