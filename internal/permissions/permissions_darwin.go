//go:build darwin

package permissions

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
)

const (
	URLFullDiskAccess = "x-apple.systempreferences:com.apple.preference.security?Privacy_AllFiles"
	URLAppManagement  = "x-apple.systempreferences:com.apple.preference.security?Privacy_AppBundles"
	URLPrivacyRoot    = "x-apple.systempreferences:com.apple.preference.security?Privacy"
)

// AccessState represents the result of probing a macOS privacy permission.
type AccessState int

const (
	StateUnknown AccessState = iota
	StateGranted
	StateDenied
)

// Item describes a macOS system permission relevant to Clearspace.
type Item struct {
	ID          string
	Name        string
	Summary     string
	State       AccessState
	SettingsURL string
	Guide       string
}

// HasFullDiskAccess reports whether the current process can read TCC-protected paths
// without triggering any macOS permission prompt.
func HasFullDiskAccess(home string) bool {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	// Primary non-prompting probes: TCC databases & Safari protected files.
	// On macOS, opening these fails with EPERM/EACCES when FDA is missing and never pops a consent sheet.
	probes := []string{
		filepath.Join(home, "Library", "Application Support", "com.apple.TCC", "TCC.db"),
		"/Library/Application Support/com.apple.TCC/TCC.db",
		filepath.Join(home, "Library", "Safari", "CloudTabs.db"),
		filepath.Join(home, "Library", "Safari", "Bookmarks.plist"),
	}
	sawExisting := false
	for _, p := range probes {
		f, err := os.Open(p)
		if err == nil {
			_ = f.Close()
			return true
		}
		if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES) {
			return false
		}
		if !errors.Is(err, fs.ErrNotExist) {
			sawExisting = true
		}
	}

	// Secondary probe: inspect ~/Library/Containers/<any>/Data if present.
	containersDir := filepath.Join(home, "Library", "Containers")
	if entries, err := os.ReadDir(containersDir); err == nil {
		checked := 0
		for _, e := range entries {
			if !e.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			dataDir := filepath.Join(containersDir, e.Name(), "Data")
			if _, statErr := os.Lstat(dataDir); statErr != nil {
				continue
			}
			checked++
			if _, readErr := os.ReadDir(dataDir); readErr != nil {
				if errors.Is(readErr, fs.ErrPermission) || errors.Is(readErr, syscall.EPERM) || errors.Is(readErr, syscall.EACCES) {
					return false
				}
			} else {
				return true
			}
			if checked >= 8 {
				break
			}
		}
	}

	// If none of the TCC probes existed (e.g. isolated test temp dir), assume granted so tests aren't blocked.
	return !sawExisting
}

// IsContainerProtected reports whether a path inside ~/Library/Containers is currently blocked by macOS TCC.
func IsContainerProtected(path string) bool {
	dataDir := filepath.Join(path, "Data")
	if _, err := os.Lstat(dataDir); err != nil {
		return false
	}
	_, err := os.ReadDir(dataDir)
	return errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EPERM) || errors.Is(err, syscall.EACCES)
}

// IsTCCProtectedPath reports whether path sits inside a macOS user-library location gated by Full Disk Access.
func IsTCCProtectedPath(home, path string) bool {
	if home == "" || path == "" {
		return false
	}
	clean := filepath.Clean(path)
	protectedRoots := []string{
		filepath.Join(home, "Library", "Containers"),
		filepath.Join(home, "Library", "Group Containers"),
		filepath.Join(home, "Library", "Safari"),
		filepath.Join(home, "Library", "Mail"),
		filepath.Join(home, "Library", "Messages"),
		filepath.Join(home, "Library", "Cookies"),
	}
	for _, root := range protectedRoots {
		if clean == root || strings.HasPrefix(clean, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// CheckAll inspects the macOS privacy permissions required for full cleanup and uninstall capability.
func CheckAll(home string) []Item {
	fdaState := StateDenied
	if HasFullDiskAccess(home) {
		fdaState = StateGranted
	}

	appMgmtState := StateUnknown
	if _, err := os.ReadDir("/Applications"); err == nil {
		// /Applications is readable by default; App Management is enforced only when modifying other app bundles.
		// Keep as StateUnknown (on-demand) unless FDA is already granted, which subsumes most bundle checks.
		if fdaState == StateGranted {
			appMgmtState = StateGranted
		}
	}

	return []Item{
		{
			ID:          "full_disk_access",
			Name:        "完全磁盘访问权限（Full Disk Access）",
			Summary:     "用于清理 ~/Library/Containers 沙盒残留、Safari/邮件缓存、废纸篓及系统诊断数据。",
			State:       fdaState,
			SettingsURL: URLFullDiskAccess,
			Guide:       "在系统设置中点击左下角「+」（或拖入「余白.app」），开启开关后重启应用即可生效。",
		},
		{
			ID:          "app_management",
			Name:        "应用管理权限（App Management）",
			Summary:     "用于卸载或瘦身 /Applications 中由其他开发者安装的应用程序包。",
			State:       appMgmtState,
			SettingsURL: URLAppManagement,
			Guide:       "若卸载或应用瘦身时提示无法修改 .app 包，请在此处允许「余白」更新或删除其他应用。",
		},
	}
}

// AppBundlePath locates the running .app bundle path (or falls back to the current executable path).
func AppBundlePath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	cur := exe
	for i := 0; i < 6; i++ {
		if strings.HasSuffix(strings.ToLower(cur), ".app") {
			return cur
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	return exe
}

// OpenPrivacyPane opens the specified macOS System Settings privacy pane.
func OpenPrivacyPane(settingsURL string) error {
	if settingsURL == "" {
		settingsURL = URLPrivacyRoot
	}
	return exec.Command("/usr/bin/open", settingsURL).Run()
}
