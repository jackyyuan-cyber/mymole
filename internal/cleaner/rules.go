//go:build darwin

// Ported and expanded from tw93/Mole. See third_party/NOTICE.md.
package cleaner

import (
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

var Categories = [CategoryCount]Category{
	Apps: {
		Name:    "应用缓存",
		Summary: "缩略图、媒体播放器及常用桌面应用缓存",
		Icon:    "square.stack.3d.up",
		Roots: []string{
			"Library/Caches/Quick Look",
			"Library/Caches/com.apple.QuickLook.thumbnailcache",
			"Library/Caches/com.apple.appstore",
			"Library/Caches/com.apple.appstoreagent",
			"Library/Caches/com.colliderli.iina",
			"Library/Caches/org.videolan.vlc",
			"Library/Caches/io.mpv",
			"Library/Caches/com.netease.163music",
			"Library/Caches/com.tencent.QQMusic",
			"Library/Caches/com.apple.TV",
			"Library/Caches/com.spotify.client",
			"Library/Caches/com.microsoft.VSCode.ShipIt",
			"Library/Caches/com.todesktop.230313mzl4w4u92", // Cursor
			"Library/Caches/com.tinyspeck.slackmacgap",
			"Library/Caches/com.hnc.Discord",
			"Library/Caches/com.figma.Desktop",
			"Library/Caches/notion.id",
			"Library/Caches/JetBrains",
			"Library/Application Support/Code/CachedData",
			"Library/Application Support/Code/CachedExtensionVSIXs",
			"Library/Application Support/Code/Cache",
			"Library/Application Support/Cursor/CachedData",
			"Library/Application Support/Cursor/Cache",
			"Library/Application Support/Slack/Cache",
			"Library/Application Support/Slack/Service Worker/CacheStorage",
			"Library/Application Support/discord/Cache",
			"Library/Application Support/discord/Code Cache",
			"Library/Application Support/Spotify/Data",
			"Library/Containers/com.tencent.xinWeChat/Data/Library/Caches",
			"Library/Containers/com.tencent.WeWorkMac/Data/Library/Caches",
			"Library/Containers/com.alibaba.DingTalkMac/Data/Library/Caches",
			"Library/Caches/com.bytedance.feishu",
			"Library/iTunes/iPhone Software Updates",
			"Library/iTunes/iPad Software Updates",
			"Library/Group Containers/K36BKF7T3D.group.com.apple.configurator/Library/Caches/Firmware",
		},
	},
	Browsers: {
		Name:    "浏览器缓存",
		Summary: "Safari、Chrome、Edge、Arc、Brave、Firefox 等网页缓存",
		Icon:    "globe",
		Roots: []string{
			"Library/Caches/com.apple.Safari",
			"Library/Caches/Google/Chrome",
			"Library/Caches/Microsoft Edge",
			"Library/Caches/company.thebrowser.Browser", // Arc
			"Library/Caches/BraveSoftware/Brave-Browser",
			"Library/Caches/Firefox/Profiles",
			"Library/Caches/Vivaldi",
			"Library/Caches/Chromium",
			"Library/Caches/company.thebrowser.dia",
			"Library/Caches/zen",
		},
	},
	Tools: {
		Name:    "开发工具缓存",
		Summary: "npm/pnpm/yarn/bun、Homebrew、Go、Cargo、Python、Xcode 与容器缓存",
		Icon:    "chevron.left.forwardslash.chevron.right",
		Roots: []string{
			".npm/_cacache/content-v2",
			".npm/_cacache/tmp",
			".npm/_prebuilds",
			".tnpm/_cacache/content-v2",
			"Library/Caches/pnpm",
			"Library/Caches/Yarn",
			".bun/install/cache",
			"Library/Caches/Homebrew",
			"Library/Caches/go-build",
			"Library/Caches/pip",
			"Library/Caches/uv",
			"Library/Caches/pypoetry",
			"Library/Caches/CocoaPods",
			"Library/Caches/ms-playwright",
			"Library/Caches/Cypress",
			"Library/Caches/gh",
			".cargo/registry/cache",
			".gradle/caches",
			".m2/repository",
			"Library/Developer/Xcode/DerivedData",
			"Library/Developer/Xcode/iOS DeviceSupport",
			"Library/Developer/CoreSimulator/Caches",
		},
	},
	Logs: {
		Name:    "应用日志",
		Summary: "用户应用、系统工具与包管理器的历史日志文件",
		Icon:    "doc.text",
		Roots: []string{
			"Library/Logs",
			".npm/_logs",
			".tnpm/_logs",
		},
	},
	Reports: {
		Name:    "诊断报告",
		Summary: "崩溃报告、进程采样与系统诊断记录",
		Icon:    "waveform.path.ecg",
		Roots: []string{
			"Library/Logs/DiagnosticReports",
			"Library/DiagnosticReports",
			"Library/Application Support/CrashReporter",
		},
	},
	Orphans: {
		Name:    "已卸载残留",
		Summary: "已删除应用遗留在缓存、偏好设置、网页数据与容器中的孤儿数据",
		Icon:    "tray.and.arrow.up",
		Roots: []string{
			"Library/Caches",
			"Library/Application Support",
			"Library/Containers",
			"Library/Saved Application State",
			"Library/HTTPStorages",
			"Library/WebKit",
			"Library/Preferences",
		},
	},
	TrashMeta: {
		Name:    "废纸篓与元数据",
		Summary: "废纸篓文件与 Finder .DS_Store 视图元数据",
		Icon:    "trash",
		Roots: []string{
			".Trash",
			"Desktop",
			"Downloads",
			"Documents",
		},
	},
	System: {
		Name:       "系统级清理",
		Summary:    "系统缓存、系统日志与 Time Machine 本地快照（清理需管理员授权）",
		Icon:       "lock.shield",
		NeedsAdmin: true,
		Roots: []string{
			"/Library/Caches",
			"/Library/Logs",
			"/private/var/log",
		},
	},
}

// browserSingletonRoots maps browser cache roots to their Application Support user-data dir
// containing SingletonLock, matching Mole's live-browser protection.
var browserSingletonRoots = map[string]string{
	"Library/Caches/Google/Chrome":               "Library/Application Support/Google/Chrome",
	"Library/Caches/Microsoft Edge":              "Library/Application Support/Microsoft Edge",
	"Library/Caches/company.thebrowser.Browser":  "Library/Application Support/Arc/User Data",
	"Library/Caches/BraveSoftware/Brave-Browser": "Library/Application Support/BraveSoftware/Brave-Browser",
	"Library/Caches/Vivaldi":                     "Library/Application Support/Vivaldi",
	"Library/Caches/Chromium":                    "Library/Application Support/Chromium",
}

// toolProcessNames maps package manager caches to their owning CLI processes (matching Mole's busy-tool guard).
var toolProcessNames = map[string][]string{
	"Library/Caches/pnpm":     {"pnpm"},
	"Library/Caches/Homebrew": {"brew"},
	"Library/Caches/Yarn":     {"yarn"},
	"Library/Caches/uv":       {"uv"},
}

// browserProcessNames maps browser cache roots to process names checked before cleaning.
var browserProcessNames = map[string][]string{
	"Library/Caches/com.apple.Safari":            {"Safari"},
	"Library/Caches/Google/Chrome":               {"Google Chrome"},
	"Library/Caches/Microsoft Edge":              {"Microsoft Edge"},
	"Library/Caches/company.thebrowser.Browser":  {"Arc"},
	"Library/Caches/BraveSoftware/Brave-Browser": {"Brave Browser"},
	"Library/Caches/Firefox/Profiles":            {"firefox"},
	"Library/Caches/Vivaldi":                     {"Vivaldi"},
	"Library/Caches/Chromium":                    {"Chromium"},
}

func matches(group int, relative string) bool {
	name := strings.ToLower(filepath.Base(relative))
	switch group {
	case Logs:
		return strings.HasSuffix(name, ".log") || strings.HasSuffix(name, ".log.gz") || strings.HasSuffix(name, ".log.old")
	case Reports:
		switch filepath.Ext(name) {
		case ".ips", ".crash", ".diag", ".hang", ".spin", ".plist":
			if filepath.Ext(name) == ".plist" {
				return strings.Contains(name, "crash") || strings.Contains(name, "diag")
			}
			return true
		}
		return false
	case TrashMeta:
		return name == ".ds_store"
	case System:
		if strings.HasPrefix(name, ".") || strings.Contains(name, ".sqlite") || strings.Contains(name, ".db") || strings.HasSuffix(name, ".lock") || name == "lock" {
			return false
		}
		return true
	default:
		// A locked database or its journal is coupled to its siblings.
		return !strings.HasPrefix(name, ".") && !strings.Contains(name, ".sqlite") && !strings.Contains(name, ".db") && !strings.HasSuffix(name, ".lock") && name != "lock"
	}
}
