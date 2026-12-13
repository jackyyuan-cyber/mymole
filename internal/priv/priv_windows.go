//go:build windows

package priv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// ErrCanceled is returned when the user dismisses the Windows UAC administrator prompt.
var ErrCanceled = errors.New("已取消管理员授权")

// ShellQuote wraps s in PowerShell single quotes, escaping embedded single quotes.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}

// IsElevated reports whether the current process has Windows administrator privileges.
func IsElevated() bool {
	var token windows.Token
	if err := windows.OpenProcessToken(windows.CurrentProcess(), windows.TOKEN_QUERY, &token); err != nil {
		return false
	}
	defer token.Close()
	return token.IsElevated()
}

// RelaunchElevated launches a new instance of the current executable with UAC elevation.
func RelaunchElevated() error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	cwd, _ := os.Getwd()
	dir, _ := windows.UTF16PtrFromString(cwd)
	return windows.ShellExecute(0, verb, file, nil, dir, windows.SW_SHOWNORMAL)
}

// RunAdminScript executes a PowerShell script with Windows administrator privileges.
// If the process is already elevated, it runs directly; otherwise it triggers a UAC prompt.
func RunAdminScript(ctx context.Context, script string) (string, error) {
	if strings.TrimSpace(script) == "" {
		return "", nil
	}
	if IsElevated() {
		cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
		out, err := cmd.CombinedOutput()
		text := strings.TrimSpace(string(out))
		if err != nil {
			if ctx.Err() != nil {
				return text, ctx.Err()
			}
			if text != "" {
				return text, fmt.Errorf("%s", text)
			}
			return "", err
		}
		return text, nil
	}

	tmpDir, err := os.MkdirTemp("", "clearspace-uac-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmpDir)

	scriptFile := filepath.Join(tmpDir, "run.ps1")
	outFile := filepath.Join(tmpDir, "out.txt")
	codeFile := filepath.Join(tmpDir, "code.txt")

	wrapped := fmt.Sprintf(
		"$ErrorActionPreference = 'Continue'\r\n"+
			"$code = 0\r\n"+
			"try {\r\n"+
			"  & {\r\n%s\r\n  } *>&1 | Out-File -FilePath %s -Encoding utf8\r\n"+
			"  if ($LASTEXITCODE -and $LASTEXITCODE -ne 0) { $code = $LASTEXITCODE }\r\n"+
			"} catch {\r\n"+
			"  $_ | Out-String | Out-File -FilePath %s -Append -Encoding utf8\r\n"+
			"  $code = 1\r\n"+
			"}\r\n"+
			"Set-Content -Path %s -Value $code -Encoding ascii\r\n",
		script,
		ShellQuote(outFile),
		ShellQuote(outFile),
		ShellQuote(codeFile),
	)
	if err := os.WriteFile(scriptFile, []byte(wrapped), 0600); err != nil {
		return "", err
	}

	launcher := fmt.Sprintf(
		"$p = Start-Process -FilePath 'powershell.exe' -ArgumentList @('-NoProfile','-NonInteractive','-ExecutionPolicy','Bypass','-WindowStyle','Hidden','-File',%s) -Verb RunAs -PassThru -Wait; exit $p.ExitCode",
		ShellQuote(scriptFile),
	)
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", launcher)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	launchOut, launchErr := cmd.CombinedOutput()
	outBytes, _ := os.ReadFile(outFile)
	text := strings.TrimSpace(string(outBytes))
	if launchErr != nil {
		if ctx.Err() != nil {
			return text, ctx.Err()
		}
		low := strings.ToLower(string(launchOut))
		if strings.Contains(low, "canceled by the user") || strings.Contains(low, "1223") || strings.Contains(string(launchOut), "操作已被用户取消") {
			return text, ErrCanceled
		}
		if text != "" {
			return text, fmt.Errorf("%s", text)
		}
		if s := strings.TrimSpace(string(launchOut)); s != "" {
			return s, fmt.Errorf("%s", s)
		}
		return "", launchErr
	}

	codeBytes, err := os.ReadFile(codeFile)
	if err == nil && strings.TrimSpace(string(codeBytes)) != "0" {
		if text != "" {
			return text, fmt.Errorf("%s", text)
		}
		return "", fmt.Errorf("管理员脚本退出码：%s", strings.TrimSpace(string(codeBytes)))
	}
	return text, nil
}

// ForbiddenDeletionPath reports whether removing p would be catastrophically unsafe on Windows.
func ForbiddenDeletionPath(p string) bool {
	if p == "" || strings.ContainsRune(p, '\x00') {
		return true
	}
	clean := filepath.Clean(p)
	if !filepath.IsAbs(clean) {
		return true
	}
	low := strings.ToLower(clean)
	// Reject any drive root like "c:\" or "d:\"
	vol := strings.ToLower(filepath.VolumeName(clean))
	if vol != "" && (low == vol || low == vol+`\`) {
		return true
	}

	sysDrive := strings.ToLower(os.Getenv("SystemDrive"))
	if sysDrive == "" {
		sysDrive = "c:"
	}
	forbidden := map[string]bool{
		sysDrive + `\windows`:                         true,
		sysDrive + `\windows\system32`:                true,
		sysDrive + `\windows\syswow64`:                true,
		sysDrive + `\windows\winsxs`:                  true,
		sysDrive + `\windows\temp`:                    true,
		sysDrive + `\program files`:                   true,
		sysDrive + `\program files (x86)`:             true,
		sysDrive + `\programdata`:                     true,
		sysDrive + `\users`:                           true,
		sysDrive + `\perflogs`:                        true,
		sysDrive + `\recovery`:                        true,
		sysDrive + `\$recycle.bin`:                    true,
		sysDrive + `\system volume information`:       true,
		sysDrive + `\windows\softwaredistribution`:    true,
		sysDrive + `\windows\prefetch`:                true,
	}
	if forbidden[low] {
		return true
	}

	// Never delete a user's home directory or direct critical top-level folders inside it.
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		h := strings.ToLower(filepath.Clean(home))
		if low == h {
			return true
		}
		protectedHomeDirs := []string{
			"desktop", "documents", "downloads", "pictures", "music", "videos", "favorites",
			"appdata", `appdata\local`, `appdata\roaming`, `appdata\locallow`, `appdata\local\temp`,
		}
		for _, rel := range protectedHomeDirs {
			if low == filepath.Join(h, rel) {
				return true
			}
		}
	}
	return false
}

// SafeRemove permanently removes a file or directory after safety validation.
func SafeRemove(p string) error {
	if ForbiddenDeletionPath(p) {
		return fmt.Errorf("拒绝删除受保护路径：%s", p)
	}
	return os.RemoveAll(p)
}

// RemovePathsAdmin permanently removes a batch of paths with a single administrator UAC prompt.
func RemovePathsAdmin(ctx context.Context, paths []string) error {
	var valid []string
	for _, p := range paths {
		if ForbiddenDeletionPath(p) {
			return fmt.Errorf("拒绝提权删除受保护路径：%s", p)
		}
		valid = append(valid, filepath.Clean(p))
	}
	if len(valid) == 0 {
		return nil
	}
	f, err := os.CreateTemp("", "clearspace-rm-*.txt")
	if err != nil {
		return err
	}
	manifest := f.Name()
	defer os.Remove(manifest)
	for _, p := range valid {
		if _, err := f.WriteString(p + "\r\n"); err != nil {
			f.Close()
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	script := fmt.Sprintf(
		"Get-Content -LiteralPath %s -Encoding UTF8 | ForEach-Object {\r\n"+
			"  if ($_ -and (Test-Path -LiteralPath $_)) {\r\n"+
			"    Remove-Item -LiteralPath $_ -Recurse -Force -ErrorAction SilentlyContinue\r\n"+
			"  }\r\n"+
			"}",
		ShellQuote(manifest),
	)
	_, err = RunAdminScript(ctx, script)
	return err
}

// FastDirSize recursively sums regular file bytes and counts under root.
func FastDirSize(ctx context.Context, root string) (totalBytes int64, fileCount int64) {
	return fastDirSum(ctx, root, false)
}

// FastDirUsage is FastDirSize counting what the files hold on disk (see OnDiskAt)
// rather than their lengths.
func FastDirUsage(ctx context.Context, root string) (totalBytes int64, fileCount int64) {
	return fastDirSum(ctx, root, true)
}

func fastDirSum(ctx context.Context, root string, onDisk bool) (totalBytes int64, fileCount int64) {
	var walk func(dir string)
	walk = func(dir string) {
		if ctx.Err() != nil {
			return
		}
		entries, err := BulkReadDir(dir)
		if err != nil {
			return
		}
		for _, e := range entries {
			if ctx.Err() != nil {
				return
			}
			if e.IsLink {
				continue
			}
			if e.IsDir {
				walk(filepath.Join(dir, e.Name))
				continue
			}
			if e.IsReg {
				if onDisk {
					totalBytes += e.Alloc
				} else {
					totalBytes += e.Size
				}
				fileCount++
			}
		}
	}
	walk(root)
	return totalBytes, fileCount
}

// RunningProcesses returns a set of lowercase process names currently active on Windows.
func RunningProcesses() map[string]bool {
	return RunningProcessesCtx(context.Background())
}

// RunningProcessesCtx enumerates active processes via Win32 CreateToolhelp32Snapshot (zero subprocess overhead).
func RunningProcessesCtx(ctx context.Context) map[string]bool {
	if ctx.Err() != nil {
		return nil
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return nil
	}
	defer windows.CloseHandle(snap)

	var entry windows.ProcessEntry32
	entry.Size = uint32(unsafe.Sizeof(entry))
	if err := windows.Process32First(snap, &entry); err != nil {
		return nil
	}

	res := make(map[string]bool, 128)
	for {
		if ctx.Err() != nil {
			break
		}
		name := strings.ToLower(windows.UTF16ToString(entry.ExeFile[:]))
		if name != "" {
			res[name] = true
			res[strings.TrimSuffix(name, ".exe")] = true
		}
		if err := windows.Process32Next(snap, &entry); err != nil {
			break
		}
	}
	return res
}

// VerifyNoSymlinkRedirect ensures path is not a symlink/junction and stays inside expectedRoot.
func VerifyNoSymlinkRedirect(path, expectedRoot string) error {
	clean := filepath.Clean(path)
	info, err := os.Lstat(clean)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("路径已变为符号链接，已拒绝删除")
	}
	parentReal, err := filepath.EvalSymlinks(filepath.Dir(clean))
	if err != nil {
		return err
	}
	if expectedRoot != "" {
		rootReal, rErr := filepath.EvalSymlinks(expectedRoot)
		if rErr != nil {
			return rErr
		}
		lowParent := strings.ToLower(parentReal)
		lowRoot := strings.ToLower(rootReal)
		if lowParent != lowRoot && !strings.HasPrefix(lowParent, lowRoot+string(filepath.Separator)) {
			return fmt.Errorf("路径已重定向到允许目录之外")
		}
	}
	return nil
}

// AnyProcessRunning reports whether any of the named executables appears in running.
func AnyProcessRunning(running map[string]bool, names ...string) bool {
	if len(running) == 0 {
		return false
	}
	for _, n := range names {
		low := strings.ToLower(n)
		if running[low] || running[strings.TrimSuffix(low, ".exe")] {
			return true
		}
	}
	return false
}

// SingletonLockLive reports whether a Chromium/Electron lockfile in dir is currently locked by a live process.
func SingletonLockLive(dir string) bool {
	lock := filepath.Join(dir, "lockfile")
	if _, err := os.Lstat(lock); err != nil {
		return false
	}
	p, err := windows.UTF16PtrFromString(lock)
	if err != nil {
		return false
	}
	// Attempt exclusive open: sharing violation means browser currently holds the lock.
	h, err := windows.CreateFile(p, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return errors.Is(err, windows.ERROR_SHARING_VIOLATION) || errors.Is(err, windows.ERROR_LOCK_VIOLATION)
	}
	_ = windows.CloseHandle(h)
	return false
}

// TrashOrRemove removes path using trashFn unless permanent is true.
func TrashOrRemove(path string, permanent bool, trashFn func(string) error) error {
	if ForbiddenDeletionPath(path) {
		return fmt.Errorf("拒绝删除受保护路径：%s", path)
	}
	if permanent || trashFn == nil {
		return os.RemoveAll(path)
	}
	return trashFn(path)
}

// DiskUsage returns the total and available bytes on the volume hosting path.
func DiskUsage(path string) (total, free int64, err error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, err
	}
	var freeAvail, totalBytes, totalFree uint64
	if err := windows.GetDiskFreeSpaceEx(p, &freeAvail, &totalBytes, &totalFree); err != nil {
		return 0, 0, err
	}
	return int64(totalBytes), int64(freeAvail), nil
}
