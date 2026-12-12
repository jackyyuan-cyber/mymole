//go:build windows

package cleaner

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

const Retention = 7 * 24 * time.Hour

type Category struct {
	Name, Summary string
	Icon          string
	NeedsAdmin    bool
	Roots         []string // Relative to user home (or absolute if NeedsAdmin).
}

const (
	Apps = iota
	Browsers
	Tools
	Logs
	Reports
	Orphans
	TrashMeta
	System
	CategoryCount
)

func winSysDrive() string {
	d := os.Getenv("SystemDrive")
	if d == "" {
		return "C:"
	}
	return d
}

var Categories = [CategoryCount]Category{
	Apps: {
		Name:    "应用缓存",
		Summary: "用户临时文件、资源管理器缩略图及常用桌面应用缓存",
		Icon:    "square.stack.3d.up",
		Roots: []string{
			`AppData\Local\Temp`,
			`AppData\Local\Microsoft\Windows\Explorer`,
			`AppData\Local\Microsoft\Windows\INetCache`,
			`AppData\Roaming\Code\Cache`,
			`AppData\Roaming\Code\CachedData`,
			`AppData\Roaming\Code\CachedExtensionVSIXs`,
			`AppData\Roaming\Code\Code Cache`,
			`AppData\Roaming\Cursor\Cache`,
			`AppData\Roaming\Cursor\CachedData`,
			`AppData\Roaming\Cursor\Code Cache`,
			`AppData\Roaming\Slack\Cache`,
			`AppData\Roaming\Slack\Code Cache`,
			`AppData\Roaming\discord\Cache`,
			`AppData\Roaming\discord\Code Cache`,
			`AppData\Roaming\Figma\Cache`,
			`AppData\Roaming\Notion\Cache`,
			`AppData\Local\Spotify\Data`,
			`AppData\Local\JetBrains`,
			`AppData\Local\Tencent\WeChat\Cache`,
			`AppData\Roaming\Tencent\WeChat\All Users\CefResources`,
			`AppData\Local\DingTalk\Cache`,
			`AppData\Local\LarkShell\sdk_storage`,
			`AppData\Local\NVIDIA\DXCache`,
			`AppData\Local\NVIDIA\GLCache`,
			`AppData\Local\D3DSCache`,
		},
	},
	Browsers: {
		Name:    "浏览器缓存",
		Summary: "Chrome、Edge、Brave、Firefox、Vivaldi 等浏览器网页缓存",
		Icon:    "globe",
		Roots: []string{
			`AppData\Local\Google\Chrome\User Data\Default\Cache`,
			`AppData\Local\Google\Chrome\User Data\Default\Code Cache`,
			`AppData\Local\Microsoft\Edge\User Data\Default\Cache`,
			`AppData\Local\Microsoft\Edge\User Data\Default\Code Cache`,
			`AppData\Local\BraveSoftware\Brave-Browser\User Data\Default\Cache`,
			`AppData\Local\BraveSoftware\Brave-Browser\User Data\Default\Code Cache`,
			`AppData\Local\Mozilla\Firefox\Profiles`,
			`AppData\Local\Vivaldi\User Data\Default\Cache`,
			`AppData\Local\Chromium\User Data\Default\Cache`,
			`AppData\Local\Opera Software\Opera Stable\Cache`,
		},
	},
	Tools: {
		Name:    "开发工具缓存",
		Summary: "npm/pnpm/yarn/bun、Go、Cargo、Python、Gradle、Maven、NuGet 与浏览器测试缓存",
		Icon:    "chevron.left.forwardslash.chevron.right",
		Roots: []string{
			`AppData\Local\npm-cache\_cacache`,
			`.npm\_cacache\content-v2`,
			`.npm\_cacache\tmp`,
			`AppData\Local\pnpm\store`,
			`AppData\Local\Yarn\Cache`,
			`.bun\install\cache`,
			`AppData\Local\go-build`,
			`AppData\Local\pip\cache`,
			`AppData\Local\uv\cache`,
			`AppData\Local\pypoetry\Cache`,
			`AppData\Local\ms-playwright`,
			`AppData\Local\Cypress\Cache`,
			`AppData\Local\NuGet\v3-cache`,
			`.cargo\registry\cache`,
			`.gradle\caches`,
			`.m2\repository`,
		},
	},
	Logs: {
		Name:    "应用日志",
		Summary: "开发工具、编辑器与包管理器的历史日志文件",
		Icon:    "doc.text",
		Roots: []string{
			`AppData\Local\Temp`,
			`AppData\Roaming\Code\logs`,
			`AppData\Roaming\Cursor\logs`,
			`AppData\Local\npm-cache\_logs`,
			`.npm\_logs`,
		},
	},
	Reports: {
		Name:    "诊断报告",
		Summary: "Windows 错误报告（WER）归档与用户态崩溃转储（.dmp）",
		Icon:    "waveform.path.ecg",
		Roots: []string{
			`AppData\Local\CrashDumps`,
			`AppData\Local\Microsoft\Windows\WER\ReportArchive`,
			`AppData\Local\Microsoft\Windows\WER\ReportQueue`,
		},
	},
	Orphans: {
		Name:    "已卸载残留",
		Summary: "常见已卸载应用遗留的旧缓存目录（保守识别，跳过系统与运行中应用）",
		Icon:    "tray.and.arrow.up",
		Roots: []string{
			`AppData\Local\Temp`,
		},
	},
	TrashMeta: {
		Name:    "回收站与元数据",
		Summary: "系统回收站文件与旧版 Thumbs.db 缩略图缓存",
		Icon:    "trash",
		Roots: []string{
			"Desktop",
			"Downloads",
			"Documents",
		},
	},
	System: {
		Name:       "系统级清理",
		Summary:    "Windows 临时目录、更新下载缓存、系统转储与日志（需 UAC 管理员授权）",
		Icon:       "lock.shield",
		NeedsAdmin: true,
		Roots: []string{
			winSysDrive() + `\Windows\Temp`,
			winSysDrive() + `\Windows\SoftwareDistribution\Download`,
			winSysDrive() + `\Windows\Minidump`,
			winSysDrive() + `\ProgramData\Microsoft\Windows\WER\ReportArchive`,
			winSysDrive() + `\ProgramData\Microsoft\Windows\WER\ReportQueue`,
		},
	},
}

var browserSingletonRoots = map[string]string{
	`AppData\Local\Google\Chrome\User Data\Default\Cache`:               `AppData\Local\Google\Chrome\User Data`,
	`AppData\Local\Google\Chrome\User Data\Default\Code Cache`:          `AppData\Local\Google\Chrome\User Data`,
	`AppData\Local\Microsoft\Edge\User Data\Default\Cache`:              `AppData\Local\Microsoft\Edge\User Data`,
	`AppData\Local\Microsoft\Edge\User Data\Default\Code Cache`:         `AppData\Local\Microsoft\Edge\User Data`,
	`AppData\Local\BraveSoftware\Brave-Browser\User Data\Default\Cache`: `AppData\Local\BraveSoftware\Brave-Browser\User Data`,
	`AppData\Local\Vivaldi\User Data\Default\Cache`:                     `AppData\Local\Vivaldi\User Data`,
	`AppData\Local\Chromium\User Data\Default\Cache`:                    `AppData\Local\Chromium\User Data`,
}

var browserProcessNames = map[string][]string{
	`AppData\Local\Google\Chrome\User Data\Default\Cache`:                    {"chrome.exe"},
	`AppData\Local\Google\Chrome\User Data\Default\Code Cache`:               {"chrome.exe"},
	`AppData\Local\Microsoft\Edge\User Data\Default\Cache`:                   {"msedge.exe"},
	`AppData\Local\Microsoft\Edge\User Data\Default\Code Cache`:              {"msedge.exe"},
	`AppData\Local\BraveSoftware\Brave-Browser\User Data\Default\Cache`:      {"brave.exe"},
	`AppData\Local\BraveSoftware\Brave-Browser\User Data\Default\Code Cache`: {"brave.exe"},
	`AppData\Local\Mozilla\Firefox\Profiles`:                                 {"firefox.exe"},
	`AppData\Local\Vivaldi\User Data\Default\Cache`:                          {"vivaldi.exe"},
	`AppData\Local\Chromium\User Data\Default\Cache`:                         {"chrome.exe", "chromium.exe"},
	`AppData\Local\Opera Software\Opera Stable\Cache`:                        {"opera.exe"},
}

var toolProcessNames = map[string][]string{
	`AppData\Local\pnpm\store`: {"pnpm.exe"},
	`AppData\Local\Yarn\Cache`: {"yarn.exe"},
	`AppData\Local\uv\cache`:   {"uv.exe"},
	`AppData\Local\go-build`:   {"go.exe"},
}

func matches(group int, relative string) bool {
	name := strings.ToLower(filepath.Base(relative))
	switch group {
	case Logs:
		return strings.HasSuffix(name, ".log") || strings.HasSuffix(name, ".log.gz") || strings.HasSuffix(name, ".log.old") || strings.HasSuffix(name, ".etl")
	case Reports:
		switch filepath.Ext(name) {
		case ".dmp", ".mdmp", ".hdmp", ".wer", ".cab", ".txt":
			return true
		}
		return false
	case TrashMeta:
		return name == "thumbs.db"
	case System:
		if strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".lock") || name == "lock" || strings.HasSuffix(name, ".sys") {
			return false
		}
		return true
	default:
		if strings.HasPrefix(name, ".") || strings.Contains(name, ".sqlite") || strings.Contains(name, ".db") || strings.HasSuffix(name, ".lock") || name == "lock" || name == "desktop.ini" {
			return false
		}
		return true
	}
}
