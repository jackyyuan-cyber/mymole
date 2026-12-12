package startup

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"
)

// Kind identifies the category of a macOS or Windows startup/background item.
type Kind int

const (
	KindAll Kind = iota
	KindLoginItem
	KindUserAgent
	KindSystemAgent
	KindSystemDaemon
	KindAppHelper
)

// KindLabel returns the localized Chinese display label for k.
func (k Kind) Label() string {
	switch k {
	case KindLoginItem:
		return "登录项"
	case KindUserAgent:
		return "用户代理"
	case KindSystemAgent:
		return "系统代理"
	case KindSystemDaemon:
		return "系统守护"
	case KindAppHelper:
		return "系统托管"
	default:
		return "全部"
	}
}

// Item describes a single startup or background entry surfaced in the Startup view.
type Item struct {
	ID              string
	Name            string
	Label           string
	Owner           string
	OwnerPath       string
	Kind            Kind
	Path            string // plist path, app path, startup shortcut, or registry location
	Program         string // resolved executable or target app path
	Trigger         string // human-readable schedule/trigger summary
	Enabled         bool
	Running         bool
	PID             int
	MissingProgram  bool
	CanToggle       bool
	CanRemove       bool
	ManagedBySystem bool
	NeedsAdmin      bool
	Hidden          bool
}

// ScanResult holds all discovered startup items and any non-fatal diagnostic issues.
type ScanResult struct {
	Items  []Item
	Issues []string
}

// Stats returns total, enabled, running, and missing-program counts.
func (r ScanResult) Stats() (total, enabled, running, missing int) {
	total = len(r.Items)
	for _, it := range r.Items {
		if it.Enabled {
			enabled++
		}
		if it.Running {
			running++
		}
		if it.MissingProgram {
			missing++
		}
	}
	return
}

// PlistInfo holds the subset of launchd.plist(5) keys needed for Startup auditing.
type PlistInfo struct {
	Label                 string
	Program               string
	ProgramArguments      []string
	Disabled              *bool
	RunAtLoad             bool
	KeepAlive             bool
	StartInterval         int
	HasCalendarInterval   bool
	AssociatedBundleIDs   []string
	HasWatchPaths         bool
	HasMachServices       bool
}

// LoginItemRaw represents one entry returned by macOS System Events login items.
type LoginItemRaw struct {
	Name   string
	Path   string
	Hidden bool
}

// ParseLaunchdPlistXML parses an XML launchd plist purely in Go without shelling out.
func ParseLaunchdPlistXML(data []byte) (PlistInfo, bool) {
	var info PlistInfo
	dec := xml.NewDecoder(bytes.NewReader(data))

	// Stack of container element types ("dict" or "array") to track nesting accurately.
	var stack []string
	var curKey string
	inProgArgs := false
	inAssocBundles := false
	sawTopDict := false

	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			name := t.Name.Local
			depth := len(stack)

			if depth == 1 && stack[0] == "dict" && name == "key" {
				var k string
				if err := dec.DecodeElement(&k, &t); err == nil {
					curKey = strings.TrimSpace(k)
				}
				continue
			}

			if depth == 1 && stack[0] == "dict" && curKey != "" {
				switch curKey {
				case "Label":
					if name == "string" {
						var v string
						if err := dec.DecodeElement(&v, &t); err == nil {
							info.Label = strings.TrimSpace(v)
						}
						curKey = ""
						continue
					}
				case "Program":
					if name == "string" {
						var v string
						if err := dec.DecodeElement(&v, &t); err == nil {
							info.Program = strings.TrimSpace(v)
						}
						curKey = ""
						continue
					}
				case "Disabled":
					if name == "true" || name == "false" {
						b := name == "true"
						info.Disabled = &b
						_ = dec.Skip()
						curKey = ""
						continue
					}
				case "RunAtLoad":
					if name == "true" || name == "false" {
						info.RunAtLoad = name == "true"
						_ = dec.Skip()
						curKey = ""
						continue
					}
				case "KeepAlive":
					if name == "true" || name == "false" {
						info.KeepAlive = name == "true"
						_ = dec.Skip()
						curKey = ""
						continue
					}
					if name == "dict" {
						// Conditional KeepAlive dict means launchd monitors and keeps it alive under conditions.
						info.KeepAlive = true
						stack = append(stack, name)
						curKey = ""
						continue
					}
				case "StartInterval":
					if name == "integer" {
						var v string
						if err := dec.DecodeElement(&v, &t); err == nil {
							if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
								info.StartInterval = n
							}
						}
						curKey = ""
						continue
					}
				case "StartCalendarInterval":
					info.HasCalendarInterval = true
					if name == "dict" || name == "array" {
						stack = append(stack, name)
						curKey = ""
						continue
					}
				case "WatchPaths", "QueueDirectories":
					info.HasWatchPaths = true
					if name == "dict" || name == "array" {
						stack = append(stack, name)
						curKey = ""
						continue
					}
				case "MachServices":
					info.HasMachServices = true
					if name == "dict" || name == "array" {
						stack = append(stack, name)
						curKey = ""
						continue
					}
				case "ProgramArguments":
					if name == "array" {
						inProgArgs = true
						stack = append(stack, name)
						curKey = ""
						continue
					}
				case "AssociatedBundleIdentifiers":
					if name == "string" {
						var v string
						if err := dec.DecodeElement(&v, &t); err == nil && strings.TrimSpace(v) != "" {
							info.AssociatedBundleIDs = append(info.AssociatedBundleIDs, strings.TrimSpace(v))
						}
						curKey = ""
						continue
					}
					if name == "array" {
						inAssocBundles = true
						stack = append(stack, name)
						curKey = ""
						continue
					}
				}
				// Unhandled top-level key value
				if name == "dict" || name == "array" {
					stack = append(stack, name)
				} else {
					_ = dec.Skip()
				}
				curKey = ""
				continue
			}

			if depth == 2 && inProgArgs && name == "string" {
				var v string
				if err := dec.DecodeElement(&v, &t); err == nil {
					info.ProgramArguments = append(info.ProgramArguments, strings.TrimSpace(v))
				}
				continue
			}
			if depth == 2 && inAssocBundles && name == "string" {
				var v string
				if err := dec.DecodeElement(&v, &t); err == nil && strings.TrimSpace(v) != "" {
					info.AssociatedBundleIDs = append(info.AssociatedBundleIDs, strings.TrimSpace(v))
				}
				continue
			}

			if name == "dict" || name == "array" {
				if depth == 0 && name == "dict" {
					sawTopDict = true
				}
				stack = append(stack, name)
			}

		case xml.EndElement:
			name := t.Name.Local
			if (name == "dict" || name == "array") && len(stack) > 0 {
				if len(stack) == 2 && name == "array" {
					inProgArgs = false
					inAssocBundles = false
				}
				stack = stack[:len(stack)-1]
			}
		}
	}

	return info, sawTopDict
}

// ResolveLaunchdTarget determines the primary target executable or app path for a launchd job.
// If the job runs via a shell wrapper or `/usr/bin/open`, it attempts to extract the real target path.
func ResolveLaunchdTarget(info PlistInfo) string {
	prog := strings.TrimSpace(info.Program)
	if prog == "" && len(info.ProgramArguments) > 0 {
		prog = strings.TrimSpace(info.ProgramArguments[0])
	}
	if prog == "" {
		return ""
	}
	// Handle `/usr/bin/open [-a ... | -g | ...] /path/to/App.app`
	if prog == "/usr/bin/open" || prog == "open" {
		for i := 1; i < len(info.ProgramArguments); i++ {
			arg := strings.TrimSpace(info.ProgramArguments[i])
			if arg == "" || strings.HasPrefix(arg, "-") {
				continue
			}
			if filepath.IsAbs(arg) {
				return arg
			}
		}
	}
	// Handle script interpreters with an explicit script path argument.
	base := filepath.Base(prog)
	switch base {
	case "sh", "bash", "zsh", "python", "python3", "perl", "ruby", "node", "osascript":
		for i := 1; i < len(info.ProgramArguments); i++ {
			arg := strings.TrimSpace(info.ProgramArguments[i])
			if arg == "-c" || arg == "-e" {
				// Inline script: keep interpreter as program so we don't misclassify code as a missing file.
				return prog
			}
			if arg == "" || strings.HasPrefix(arg, "-") {
				continue
			}
			if filepath.IsAbs(arg) {
				return arg
			}
			break
		}
	}
	return prog
}

// TriggerSummary builds a concise Chinese description of how a launchd job is triggered.
func TriggerSummary(info PlistInfo) string {
	var parts []string
	if info.RunAtLoad {
		parts = append(parts, "登录时启动")
	}
	if info.KeepAlive {
		parts = append(parts, "常驻后台")
	}
	if info.StartInterval > 0 {
		parts = append(parts, formatInterval(info.StartInterval))
	} else if info.HasCalendarInterval {
		parts = append(parts, "定时计划")
	}
	if len(parts) == 0 {
		if info.HasWatchPaths {
			return "文件触发"
		}
		if info.HasMachServices {
			return "按需后台服务"
		}
		return "按需触发"
	}
	return strings.Join(parts, " · ")
}

func formatInterval(sec int) string {
	switch {
	case sec >= 86400 && sec%86400 == 0:
		return fmt.Sprintf("每 %d 天", sec/86400)
	case sec >= 3600 && sec%3600 == 0:
		return fmt.Sprintf("每 %d 小时", sec/3600)
	case sec >= 60 && sec%60 == 0:
		return fmt.Sprintf("每 %d 分钟", sec/60)
	default:
		return fmt.Sprintf("每 %d 秒", sec)
	}
}

// ParseLaunchctlDisabled parses `launchctl print-disabled <domain>` output.
// The returned map holds label -> true when explicitly disabled, false when explicitly enabled.
func ParseLaunchctlDisabled(out string) map[string]bool {
	res := make(map[string]bool)
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, `"`) {
			continue
		}
		left, right, ok := strings.Cut(line, "=>")
		if !ok {
			continue
		}
		label := strings.Trim(strings.TrimSpace(left), `"`)
		val := strings.ToLower(strings.TrimSpace(right))
		if label == "" {
			continue
		}
		switch val {
		case "disabled", "true":
			res[label] = true
		case "enabled", "false":
			res[label] = false
		}
	}
	return res
}

// ParseLaunchctlList parses `launchctl list` output into label -> PID (0 if loaded but not currently running).
func ParseLaunchctlList(out string) map[string]int {
	res := make(map[string]int)
	for _, line := range strings.Split(out, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 3 || fields[0] == "PID" {
			continue
		}
		label := strings.Join(fields[2:], " ")
		pid := 0
		if fields[0] != "-" {
			if n, err := strconv.Atoi(fields[0]); err == nil && n > 0 {
				pid = n
			}
		}
		res[label] = pid
	}
	return res
}

// ParseLoginItemsOutput parses tab-separated lines emitted by our System Events AppleScript.
// Each line has format: name\tpath\thidden
func ParseLoginItemsOutput(out string) []LoginItemRaw {
	var items []LoginItemRaw
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.TrimSpace(line) == "" {
			continue
		}
		parts := strings.Split(line, "\t")
		name := strings.TrimSpace(parts[0])
		if name == "" {
			continue
		}
		var path string
		var hidden bool
		if len(parts) >= 2 {
			p := strings.TrimSpace(parts[1])
			if p != "" && p != "missing value" {
				path = p
			}
		}
		if len(parts) >= 3 {
			hidden = strings.EqualFold(strings.TrimSpace(parts[2]), "true")
		}
		items = append(items, LoginItemRaw{
			Name:   name,
			Path:   path,
			Hidden: hidden,
		})
	}
	return items
}

// IsProtectedSystemLabel reports whether label belongs to Apple's core OS services.
func IsProtectedSystemLabel(label string) bool {
	low := strings.ToLower(strings.TrimSpace(label))
	return strings.HasPrefix(low, "com.apple.") || low == "com.apple"
}

// FriendlyLabelName converts a reverse-DNS launchd label into a concise human-readable name.
func FriendlyLabelName(label string) string {
	s := strings.TrimSpace(label)
	if s == "" {
		return "未命名启动项"
	}
	s = strings.TrimSuffix(s, ".plist")
	parts := strings.Split(s, ".")
	if len(parts) >= 3 {
		first := strings.ToLower(parts[0])
		if first == "com" || first == "org" || first == "net" || first == "io" || first == "dev" || first == "cn" || first == "me" || first == "ai" || first == "app" || first == "co" {
			parts = parts[1:]
		}
	}
	if len(parts) >= 2 && strings.EqualFold(parts[0], "github") {
		parts = parts[1:]
	}
	if len(parts) == 0 {
		return s
	}
	// Drop generic trailing suffixes when preceded by a meaningful identifier.
	for len(parts) > 1 {
		last := strings.ToLower(parts[len(parts)-1])
		if last == "agent" || last == "daemon" || last == "service" || last == "helper" || last == "launcher" || last == "launchagent" || last == "xpcservice" {
			parts = parts[:len(parts)-1]
		} else {
			break
		}
	}
	// Rejoin version-like numeric segments (e.g. mysql@8 + 0 -> mysql@8.0).
	var merged []string
	for _, part := range parts {
		if len(merged) > 0 && isAllDigits(part) && strings.Contains(merged[len(merged)-1], "@") {
			merged[len(merged)-1] += "." + part
			continue
		}
		merged = append(merged, part)
	}
	return strings.Join(merged, " · ")
}

func isAllDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// AppBundleFromPath extracts the enclosing `.app` bundle path from an executable path inside a bundle.
func AppBundleFromPath(p string) string {
	if p == "" {
		return ""
	}
	clean := filepath.Clean(p)
	low := strings.ToLower(clean)
	idx := strings.Index(low, ".app/")
	if idx > 0 {
		return clean[:idx+4]
	}
	if strings.HasSuffix(low, ".app") {
		return clean
	}
	return ""
}

// ValidateLaunchdPlistPath verifies that p is a non-Apple `.plist` directly inside one of the three
// third-party macOS launchd directories. It never allows `/System/Library` or directory traversal.
func ValidateLaunchdPlistPath(home, p string) (allowedRoot string, needsAdmin bool, err error) {
	if p == "" || strings.ContainsRune(p, '\x00') {
		return "", false, fmt.Errorf("无效的启动项路径")
	}
	clean := filepath.Clean(p)
	if !filepath.IsAbs(clean) {
		return "", false, fmt.Errorf("启动项路径必须是绝对路径")
	}
	if strings.HasPrefix(clean, "/System/") || clean == "/System" {
		return "", false, fmt.Errorf("拒绝修改 macOS 系统保护目录：%s", clean)
	}
	base := filepath.Base(clean)
	if !strings.HasSuffix(strings.ToLower(base), ".plist") {
		return "", false, fmt.Errorf("仅支持操作 .plist 启动配置文件")
	}
	if IsProtectedSystemLabel(strings.TrimSuffix(base, ".plist")) {
		return "", false, fmt.Errorf("拒绝修改 Apple 系统启动项：%s", base)
	}

	dir := filepath.Dir(clean)
	userAgents := filepath.Clean(filepath.Join(home, "Library", "LaunchAgents"))
	switch dir {
	case userAgents:
		return userAgents, false, nil
	case "/Library/LaunchAgents":
		return "/Library/LaunchAgents", true, nil
	case "/Library/LaunchDaemons":
		return "/Library/LaunchDaemons", true, nil
	default:
		return "", false, fmt.Errorf("路径不在受支持的 LaunchAgents/LaunchDaemons 目录内：%s", dir)
	}
}
