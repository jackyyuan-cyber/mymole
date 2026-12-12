//go:build windows

package permissions

import (
	"clearspace/internal/priv"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
)

const (
	URLFullDiskAccess = "clearspace:relaunch-admin"
	URLAppManagement  = "ms-settings:appsfeatures"
	URLPrivacyRoot    = "ms-settings:privacy"
)

// AccessState represents the result of probing a Windows privilege/permission.
type AccessState int

const (
	StateUnknown AccessState = iota
	StateGranted
	StateDenied
)

// Item describes a Windows system permission relevant to Clearspace.
type Item struct {
	ID          string
	Name        string
	Summary     string
	State       AccessState
	SettingsURL string
	Guide       string
}

// HasFullDiskAccess returns true on Windows because Windows does not enforce macOS TCC FDA.
func HasFullDiskAccess(home string) bool {
	return true
}

// IsContainerProtected always returns false on Windows.
func IsContainerProtected(path string) bool {
	return false
}

// IsTCCProtectedPath always returns false on Windows.
func IsTCCProtectedPath(home, path string) bool {
	return false
}

// CheckAll inspects Windows administrator elevation status for system-level cleanup.
func CheckAll(home string) []Item {
	adminState := StateDenied
	if priv.IsElevated() {
		adminState = StateGranted
	}
	return []Item{
		{
			ID:          "admin_elevation",
			Name:        "Windows 管理员权限（UAC）",
			Summary:     "用于清理 C:\\Windows\\Temp、Windows Update 缓存及系统日志等受保护目录。",
			State:       adminState,
			SettingsURL: URLFullDiskAccess,
			Guide:       "普通清理无需管理员权限；若需直接执行系统级清理，可点击右侧按钮以管理员身份重启，或在清理时按需通过 UAC 弹窗授权。",
		},
	}
}

// AppBundlePath returns the path of the running Windows executable.
func AppBundlePath() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		return real
	}
	return exe
}

// OpenPrivacyPane relaunches Clearspace elevated or opens the requested Windows Settings URI.
func OpenPrivacyPane(settingsURL string) error {
	if settingsURL == URLFullDiskAccess {
		return priv.RelaunchElevated()
	}
	if settingsURL == "" {
		settingsURL = URLPrivacyRoot
	}
	cmd := exec.Command("cmd.exe", "/c", "start", "", settingsURL)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run()
}
