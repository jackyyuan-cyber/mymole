// Package agents sorts what AI coding agents (Claude Code, Codex, Cursor…)
// leave on disk into kinds: sessions, logs, caches, snapshots, generated
// output and runtime data. Deep clean treats everything as a cache; here a
// session transcript is the user's own history and is never chosen for them.
package agents

import (
	"path/filepath"
	"runtime"
	"strings"
)

// Kind is what a file is to its agent, which decides how freely it may go.
type Kind int

const (
	Sessions  Kind = iota // conversation transcripts and their tool output
	Logs                  // diagnostic logs
	Caches                // rebuilt on demand
	Snapshots             // checkpoints and backups taken by the agent
	Outputs               // images and other files the agent generated
	Runtime               // databases, bundled runtimes and plugins: shown, never removed
	KindCount
)

type KindInfo struct {
	Name, Icon, Summary string
}

var Kinds = [KindCount]KindInfo{
	Sessions:  {"会话记录", "books.vertical", "对话记录与工具输出，删除后无法继续或回看这些会话"},
	Logs:      {"日志", "doc.text", "运行与调试日志，可随时清理"},
	Caches:    {"缓存", "square.stack.3d.up", "可重新生成的缓存与临时文件"},
	Snapshots: {"快照与备份", "clock.arrow.circlepath", "文件编辑检查点与自动备份，删除后无法回退到这些版本"},
	Outputs:   {"生成内容", "sparkles", "生成的图片、可视化与附件"},
	Runtime:   {"运行数据", "shippingbox", "数据库、内置运行时与插件，仅展示占用"},
}

// Rebuildable reports whether a kind comes back on its own once removed.
// Those are chosen by default and removed outright; the rest are the user's
// data, left unchosen and sent to the Trash.
func (k Kind) Rebuildable() bool { return k == Logs || k == Caches }

// Agent is one tool whose files are sorted.
type Agent struct {
	ID, Name string
	App      string   // macOS bundle name, for the icon and the running check
	Procs    []string // executable names of the desktop app, when it has one
	rules    []rule
}

// rule places one path of an agent's footprint under a kind.
type rule struct {
	rel   string // home-relative, forward slashes; may hold * in its last element
	kind  Kind
	label string

	// expand lists one item per directory this many levels below rel, so a
	// projects folder reads as its projects and a year as its months.
	expand int
	// unit, when set, groups rel's children into units that live or die
	// together (a session's transcript and its side folder); "" leaves a child
	// alone. A unit touched inside the guard window is skipped whole.
	unit func(name string) string
	// whole removes the item's own directory, and only when nothing in it is
	// recent. Without it the directory stays and old files leave it.
	whole bool
	noun  string // what one unit or file is called: "会话"
	// readOnly, when set, says why the item is only measured.
	readOnly string
	// optIn keeps a rebuildable item from being chosen by default.
	optIn bool
	name  func(path string) string // overrides the label for an expanded item
}

func sameName(name string) string { return name }

// sessionID groups a Claude Code session: <uuid>.jsonl and its <uuid>/ folder.
// Anything else in a project folder (memory/) is not a session and stays.
func sessionID(name string) string {
	id := strings.TrimSuffix(name, ".jsonl")
	if len(id) != 36 {
		return ""
	}
	for i, r := range id {
		switch i {
		case 8, 13, 18, 23:
			if r != '-' {
				return ""
			}
		default:
			if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F') {
				return ""
			}
		}
	}
	return strings.ToLower(id)
}

const (
	whyDatabase = "使用中的数据库，仅展示占用"
	whyRuntime  = "运行所需，仅展示占用"
	whyState    = "应用内部状态，仅展示占用"
)

// registry builds the rule table for the running OS. The dot-folders of the
// CLI tools sit in the home directory everywhere; desktop apps keep theirs
// under Application Support on macOS and AppData on Windows.
func registry() []Agent {
	win := runtime.GOOS == "windows"
	support := func(app string) string {
		if win {
			return "AppData/Roaming/" + app
		}
		return "Library/Application Support/" + app
	}
	// electron lists the Chromium caches every Electron shell keeps.
	electron := func(base string) []rule {
		return []rule{
			{rel: base + "/Cache", kind: Caches, label: "网页缓存"},
			{rel: base + "/Code Cache", kind: Caches, label: "脚本编译缓存"},
			{rel: base + "/GPUCache", kind: Caches, label: "GPU 缓存"},
			{rel: base + "/Shared Dictionary", kind: Caches, label: "共享字典缓存"},
		}
	}

	claudeCode := Agent{ID: "claude-code", Name: "Claude Code", rules: []rule{
		{rel: ".claude/projects", kind: Sessions, expand: 1, unit: sessionID, noun: "会话", name: claudeProjectName},
		{rel: ".claude/todos", kind: Sessions, label: "会话任务清单"},
		{rel: ".claude/file-history", kind: Snapshots, label: "文件编辑检查点", unit: sameName, noun: "会话"},
		{rel: ".claude/backups", kind: Snapshots, label: "配置备份"},
		{rel: ".claude/shell-snapshots", kind: Caches, label: "Shell 环境快照"},
		{rel: ".claude/paste-cache", kind: Caches, label: "粘贴缓存"},
		{rel: ".claude/session-env", kind: Caches, label: "会话环境", unit: sameName},
		{rel: ".claude/statsig", kind: Caches, label: "功能开关缓存"},
		{rel: ".claude/debug", kind: Logs, label: "调试日志"},
		{rel: ".claude/telemetry", kind: Logs, label: "遥测缓冲"},
		{rel: ".claude/plugins", kind: Runtime, label: "已安装插件", readOnly: whyRuntime},
	}}
	if !win {
		claudeCode.rules = append(claudeCode.rules,
			rule{rel: "Library/Caches/claude-cli-nodejs", kind: Logs, label: "MCP 与 CLI 日志"})
	}

	desk := support("Claude")
	claudeDesktop := Agent{ID: "claude-desktop", Name: "Claude 桌面端", App: "Claude", Procs: []string{"Claude"}, rules: append(electron(desk),
		rule{rel: desk + "/simulator-builds", kind: Caches, label: "模拟器构建缓存", optIn: true},
		rule{rel: desk + "/claude-code-sessions", kind: Sessions, label: "Code 会话索引", readOnly: whyState},
		rule{rel: desk + "/local-agent-mode-sessions", kind: Sessions, label: "Cowork 会话数据", readOnly: whyState},
		rule{rel: desk + "/claude-code", kind: Runtime, label: "内置 Claude Code", readOnly: whyRuntime},
		rule{rel: desk + "/claude-code-fixed", kind: Runtime, label: "内置 Claude Code（固定版本）", readOnly: whyRuntime},
		rule{rel: desk + "/Partitions", kind: Runtime, label: "内嵌网页数据", readOnly: whyState},
	)}
	if win {
		claudeDesktop.rules = append(claudeDesktop.rules, rule{rel: desk + "/logs", kind: Logs, label: "应用日志"})
	} else {
		claudeDesktop.rules = append(claudeDesktop.rules,
			rule{rel: "Library/Logs/Claude", kind: Logs, label: "应用日志"},
			rule{rel: "Library/Caches/com.anthropic.claudefordesktop", kind: Caches, label: "应用缓存"},
			rule{rel: "Library/Caches/com.anthropic.claudefordesktop.ShipIt", kind: Caches, label: "更新下载缓存"},
		)
	}

	codexApp := support("Codex")
	codex := Agent{ID: "codex", Name: "Codex", App: "Codex", Procs: []string{"Codex"}, rules: append([]rule{
		{rel: ".codex/sessions", kind: Sessions, expand: 2, noun: "会话", name: codexMonthName},
		{rel: ".codex/archived_sessions", kind: Sessions, label: "已归档会话", noun: "会话"},
		{rel: ".codex/thread_history_*.sqlite", kind: Sessions, label: "会话历史数据库", readOnly: whyDatabase},
		{rel: ".codex/backups", kind: Snapshots, expand: 1, whole: true, name: backupName},
		{rel: ".codex/generated_images", kind: Outputs, label: "生成的图片"},
		{rel: ".codex/visualizations", kind: Outputs, label: "可视化产物"},
		{rel: ".codex/attachments", kind: Outputs, label: "会话附件"},
		{rel: ".codex/cache", kind: Caches, label: "插件目录与工具缓存"},
		{rel: ".codex/shell_snapshots", kind: Caches, label: "Shell 环境快照"},
		{rel: ".codex/log", kind: Logs, label: "运行日志"},
		{rel: ".codex/logs_*.sqlite", kind: Logs, label: "日志数据库", readOnly: whyDatabase},
		{rel: ".codex/sqlite/logs_*.sqlite", kind: Logs, label: "日志数据库（应用）", readOnly: whyDatabase},
		{rel: ".codex/state_*.sqlite", kind: Runtime, label: "状态数据库", readOnly: whyDatabase},
		{rel: ".codex/packages", kind: Runtime, label: "运行时组件", readOnly: whyRuntime},
		{rel: ".codex/plugins", kind: Runtime, label: "已安装插件", readOnly: whyRuntime},
	}, electron(codexApp)...)}
	if !win {
		codex.rules = append(codex.rules,
			rule{rel: "Library/Logs/com.openai.codex", kind: Logs, label: "应用日志"},
			rule{rel: "Library/Caches/com.openai.codex", kind: Caches, label: "应用缓存"},
		)
	}

	// Cursor's Cache and CachedData already belong to deep clean's app caches.
	cur := support("Cursor")
	cursor := Agent{ID: "cursor", Name: "Cursor", App: "Cursor", Procs: []string{"Cursor"}, rules: []rule{
		{rel: cur + "/logs", kind: Logs, label: "应用日志"},
		{rel: cur + "/User/History", kind: Snapshots, label: "本地编辑历史", unit: sameName, noun: "文件"},
		{rel: cur + "/User/workspaceStorage", kind: Sessions, label: "工作区与对话状态", readOnly: whyDatabase},
		{rel: cur + "/User/globalStorage/state.vscdb", kind: Sessions, label: "全局对话数据库", readOnly: whyDatabase},
		{rel: ".cursor/extensions", kind: Runtime, label: "已安装扩展", readOnly: whyRuntime},
	}}

	gemini := Agent{ID: "gemini", Name: "Gemini CLI", rules: []rule{
		{rel: ".gemini/tmp", kind: Sessions, label: "会话与检查点", unit: sameName, noun: "项目"},
		{rel: ".gemini/history", kind: Snapshots, label: "检查点影子仓库", unit: sameName, noun: "项目"},
	}}

	copilot := Agent{ID: "copilot", Name: "GitHub Copilot CLI", rules: []rule{
		{rel: ".copilot/session-state", kind: Sessions, label: "会话状态", unit: sameName, noun: "会话"},
		{rel: ".copilot/history-session-state", kind: Sessions, label: "历史会话", unit: sameName, noun: "会话"},
		{rel: ".copilot/logs", kind: Logs, label: "运行日志"},
	}}

	opencode := Agent{ID: "opencode", Name: "opencode", rules: []rule{
		{rel: ".local/share/opencode/storage", kind: Sessions, label: "会话存储", readOnly: whyState},
		{rel: ".local/share/opencode/snapshot", kind: Snapshots, label: "检查点影子仓库", unit: sameName, noun: "项目"},
		{rel: ".local/share/opencode/log", kind: Logs, label: "运行日志"},
		{rel: ".cache/opencode", kind: Caches, label: "依赖缓存"},
	}}

	return []Agent{claudeCode, claudeDesktop, codex, cursor, gemini, copilot, opencode}
}

// codexMonthName reads sessions/2026/11 as "2026 年 11 月".
func codexMonthName(path string) string {
	return filepath.Base(filepath.Dir(path)) + " 年 " + filepath.Base(path) + " 月"
}

func backupName(path string) string { return "备份 · " + filepath.Base(path) }
