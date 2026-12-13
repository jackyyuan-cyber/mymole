//go:build darwin

package main

import (
	"clearspace/internal/agents"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestAgentsPageSortsAndCleans(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	put := func(rel, body string, age time.Duration) string {
		t.Helper()
		p := filepath.Join(home, rel)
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
	const week = 7 * 24 * time.Hour
	proj := ".claude/projects/-Users-me-work-shop/"
	oldSession := put(proj+"11111111-2222-3333-4444-555555555555.jsonl", `{"cwd":"/Users/me/work/shop"}`, week)
	liveSession := put(proj+"aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee.jsonl", `{"cwd":"/Users/me/work/shop"}`, time.Minute)
	memory := put(proj+"memory/MEMORY.md", "notes", week)
	oldLog := put(".claude/debug/old.txt", "log", week)
	database := put(".codex/thread_history_1.sqlite", "db", week)

	var trashed []string
	a := newApp(home, func(path string) error {
		trashed = append(trashed, path)
		return os.RemoveAll(path)
	})
	tt := ui.NewTester(a.view, 1100, 740)
	click := func(name string) {
		t.Helper()
		if e := tt.Click(name); e != nil {
			t.Fatalf("%s: %v (page %d)", name, e, a.page)
		}
	}
	settle := func() {
		t.Helper()
		tt.Frame()
		tt.Advance(550 * time.Millisecond)
		tt.Frame()
	}
	wait := func() {
		t.Helper()
		until := time.Now().Add(8 * time.Second)
		for a.job != jobIdle && time.Now().Before(until) {
			time.Sleep(5 * time.Millisecond)
			tt.Frame()
		}
		if a.job != jobIdle {
			t.Fatal("job did not finish")
		}
	}

	tt.Frame()
	click("AI 助手")
	if a.page != agentsPage {
		t.Fatalf("page %d, want agentsPage", a.page)
	}
	if a.job != jobIdle || a.agentsScanned {
		t.Fatal("opening the page must not scan on its own")
	}
	click("归类 AI 助手文件")
	wait()
	settle()
	if !a.agentsScanned || len(a.agentItems) != 3 {
		t.Fatalf("scanned=%v items=%+v", a.agentsScanned, a.agentItems)
	}
	for _, want := range []string{"Claude Code", "Codex", "shop", "会话记录", "调试日志", "会话历史数据库", "仅展示"} {
		if !tt.HasText(want) {
			t.Fatalf("missing %q on the agents page", want)
		}
	}

	// Logs come chosen; sessions and databases do not.
	n, _, keepsake := a.agentPicked()
	if n != 1 || keepsake != 0 {
		t.Fatalf("default selection: n=%d keepsake=%d", n, keepsake)
	}

	// A read-only row cannot be chosen, by its checkbox or by select-all.
	click("全选当前列表")
	settle()
	if n, _, _ := a.agentPicked(); n != 2 {
		t.Fatalf("select-all should take the two removable rows, got %d", n)
	}
	for _, it := range a.agentItems {
		if it.ReadOnly && it.Selected {
			t.Fatal("a read-only item was selected")
		}
	}

	// Sessions are at stake: the confirmation offers the Trash, and Return may confirm it.
	click("清理所选")
	settle()
	if a.confirmKind != confirmAgents || !tt.HasText("确认清理所选 AI 助手文件？") {
		t.Fatalf("confirm kind %d", a.confirmKind)
	}
	click("取消")
	settle()
	if _, err := os.Stat(oldSession); err != nil {
		t.Fatal("cancel must not remove anything")
	}
	click("清理所选")
	settle()
	click("移入废纸篓")
	wait()
	settle()

	for _, gone := range []string{oldSession, oldLog} {
		if _, err := os.Stat(gone); err == nil {
			t.Fatalf("%s should be gone", gone)
		}
	}
	for _, kept := range []string{liveSession, memory, database} {
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("%s should be kept: %v", kept, err)
		}
	}
	if len(trashed) != 1 || trashed[0] != oldSession {
		t.Fatalf("only the session goes to the Trash, got %v", trashed)
	}
	if len(a.agentItems) != 1 || !a.agentItems[0].ReadOnly {
		t.Fatalf("only the database should remain listed: %+v", a.agentItems)
	}
	if len(a.events) == 0 || a.events[0].Module != "agents" || a.events[0].Count != 2 {
		t.Fatalf("history: %+v", a.events)
	}

	// The kind pills filter the list.
	a.agentItems = append(a.agentItems, agents.Item{AgentID: "codex", Agent: "Codex", Kind: agents.Logs, Label: "运行日志", Path: filepath.Join(home, ".codex/log"), Bytes: 10})
	settle()
	click("日志")
	settle()
	if tt.HasText("会话历史数据库") || !tt.HasText("运行日志") {
		t.Fatal("the 日志 pill should show only logs")
	}
}
