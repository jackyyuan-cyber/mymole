//go:build windows

package startup

import (
	"clearspace/internal/priv"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"golang.org/x/sys/windows/registry"
)

const (
	runKeyPath      = `SOFTWARE\Microsoft\Windows\CurrentVersion\Run`
	approvedRunPath = `SOFTWARE\Microsoft\Windows\CurrentVersion\Explorer\StartupApproved\Run`
)

// Scan discovers Windows startup entries from HKCU/HKLM Run registry keys and Startup folders.
func Scan(ctx context.Context, home string) (ScanResult, error) {
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	var res ScanResult
	running := priv.RunningProcessesCtx(ctx)

	hkcuDisabled := readStartupApproved(registry.CURRENT_USER)
	hklmDisabled := readStartupApproved(registry.LOCAL_MACHINE)

	// 1. HKCU Run (User Startup)
	scanRunKey(registry.CURRENT_USER, "HKCU", KindUserAgent, false, hkcuDisabled, running, &res)

	// 2. HKLM Run (System Startup)
	scanRunKey(registry.LOCAL_MACHINE, "HKLM", KindSystemAgent, true, hklmDisabled, running, &res)

	// 3. User Startup folder
	if appData := os.Getenv("APPDATA"); appData != "" {
		scanStartupFolder(filepath.Join(appData, "Microsoft", "Windows", "Start Menu", "Programs", "Startup"), KindLoginItem, false, running, &res)
	}

	// 4. All Users Startup folder
	if progData := os.Getenv("ProgramData"); progData != "" {
		scanStartupFolder(filepath.Join(progData, "Microsoft", "Windows", "Start Menu", "Programs", "Startup"), KindSystemDaemon, true, running, &res)
	}

	sortItems(res.Items)
	return res, nil
}

func scanRunKey(root registry.Key, hive string, kind Kind, needsAdmin bool, disabledMap map[string]bool, running map[string]bool, res *ScanResult) {
	k, err := registry.OpenKey(root, runKeyPath, registry.QUERY_VALUE)
	if err != nil {
		return
	}
	defer k.Close()

	names, err := k.ReadValueNames(-1)
	if err != nil {
		return
	}
	for _, name := range names {
		val, _, err := k.GetStringValue(name)
		if err != nil {
			continue
		}
		exe := extractWindowsExe(val)
		missing := exe != "" && filepath.IsAbs(exe) && !winFileExists(exe)
		enabled := !disabledMap[strings.ToLower(name)]
		isRun := exe != "" && !missing && priv.AnyProcessRunning(running, filepath.Base(exe))

		res.Items = append(res.Items, Item{
			ID:             hive + `\` + runKeyPath + `:` + name,
			Name:           name,
			Label:          name,
			Owner:          name,
			Kind:           kind,
			Path:           hive + `\` + runKeyPath,
			Program:        exe,
			Trigger:        "登录 Windows 时启动",
			Enabled:        enabled,
			Running:        isRun,
			MissingProgram: missing,
			CanToggle:      true,
			CanRemove:      true,
			NeedsAdmin:     needsAdmin,
		})
	}
}

func scanStartupFolder(dir string, kind Kind, needsAdmin bool, running map[string]bool, res *ScanResult) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || strings.EqualFold(e.Name(), "desktop.ini") {
			continue
		}
		full := filepath.Join(dir, e.Name())
		stem := strings.TrimSuffix(e.Name(), filepath.Ext(e.Name()))
		res.Items = append(res.Items, Item{
			ID:         full,
			Name:       stem,
			Label:      e.Name(),
			Owner:      stem,
			Kind:       kind,
			Path:       full,
			Program:    full,
			Trigger:    "启动文件夹快捷方式",
			Enabled:    true,
			Running:    priv.AnyProcessRunning(running, stem),
			CanToggle:  false,
			CanRemove:  true,
			NeedsAdmin: needsAdmin,
		})
	}
}

// SetEnabled toggles a Windows HKCU/HKLM Run startup entry via Explorer StartupApproved\Run.
func SetEnabled(ctx context.Context, _ string, item Item, enable bool) error {
	if !item.CanToggle {
		return fmt.Errorf("该项目不支持直接开关，请在 Windows 设置中管理")
	}
	// Windows StartupApproved binary blob: first byte 0x02 = enabled, 0x03 = disabled (12 bytes total).
	blob := make([]byte, 12)
	if enable {
		blob[0] = 0x02
	} else {
		blob[0] = 0x03
	}

	if !item.NeedsAdmin {
		k, _, err := registry.CreateKey(registry.CURRENT_USER, approvedRunPath, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		return k.SetBinaryValue(item.Label, blob)
	}

	hexVal := "0x02,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00"
	if !enable {
		hexVal = "0x03,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00,0x00"
	}
	script := fmt.Sprintf(
		`$p = 'HKLM:\%s'; if (!(Test-Path $p)) { New-Item -Path $p -Force | Out-Null }; Set-ItemProperty -Path $p -Name %s -Type Binary -Value ([byte[]](%s))`,
		approvedRunPath, priv.ShellQuote(item.Label), hexVal,
	)
	_, err := priv.RunAdminScript(ctx, script)
	return err
}

// Remove deletes a Windows Run registry value or removes a startup folder shortcut.
func Remove(ctx context.Context, _ string, item Item, permanent bool, trashFn func(string) error) error {
	if !item.CanRemove {
		return fmt.Errorf("该项目不支持直接移除")
	}
	if strings.HasPrefix(item.Path, "HKCU\\") {
		k, err := registry.OpenKey(registry.CURRENT_USER, runKeyPath, registry.SET_VALUE)
		if err != nil {
			return err
		}
		defer k.Close()
		return k.DeleteValue(item.Label)
	}
	if strings.HasPrefix(item.Path, "HKLM\\") {
		script := fmt.Sprintf(`Remove-ItemProperty -Path 'HKLM:\%s' -Name %s -ErrorAction Stop`, runKeyPath, priv.ShellQuote(item.Label))
		_, err := priv.RunAdminScript(ctx, script)
		return err
	}
	if item.NeedsAdmin {
		return priv.RemovePathsAdmin(ctx, []string{item.Path})
	}
	return priv.TrashOrRemove(item.Path, permanent, trashFn)
}

// OpenSystemSettings opens Windows Settings › Apps › Startup.
func OpenSystemSettings() error {
	cmd := exec.Command("cmd.exe", "/c", "start", "", "ms-settings:startupapps")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	return cmd.Run()
}

func readStartupApproved(root registry.Key) map[string]bool {
	out := make(map[string]bool)
	k, err := registry.OpenKey(root, approvedRunPath, registry.QUERY_VALUE)
	if err != nil {
		return out
	}
	defer k.Close()
	names, err := k.ReadValueNames(-1)
	if err != nil {
		return out
	}
	for _, n := range names {
		b, _, err := k.GetBinaryValue(n)
		if err == nil && len(b) > 0 {
			// Even first byte (0x02, 0x06) means enabled; odd (0x03, 0x07) means disabled.
			out[strings.ToLower(n)] = b[0]%2 == 1
		}
	}
	return out
}

func extractWindowsExe(cmd string) string {
	s := strings.TrimSpace(cmd)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		if idx := strings.Index(s[1:], `"`); idx >= 0 {
			return os.ExpandEnv(strings.TrimSpace(s[1 : idx+1]))
		}
	}
	if idx := strings.IndexAny(s, " \t"); idx > 0 {
		cand := os.ExpandEnv(strings.TrimSpace(s[:idx]))
		if winFileExists(cand) {
			return cand
		}
	}
	return os.ExpandEnv(s)
}

func winFileExists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

func sortItems(items []Item) {
	slices.SortStableFunc(items, func(a, b Item) int {
		if a.MissingProgram != b.MissingProgram {
			if a.MissingProgram {
				return -1
			}
			return 1
		}
		if a.Enabled != b.Enabled {
			if a.Enabled {
				return -1
			}
			return 1
		}
		if a.Kind != b.Kind {
			if a.Kind < b.Kind {
				return -1
			}
			return 1
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
}
