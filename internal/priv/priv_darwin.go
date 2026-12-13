//go:build darwin

package priv

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
)

// ErrCanceled is returned when the user dismisses the macOS administrator prompt.
var ErrCanceled = errors.New("已取消管理员授权")

// ShellQuote wraps s in POSIX single quotes, escaping embedded single quotes.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// appleScriptQuote escapes a string for inclusion in an AppleScript double-quoted literal.
func appleScriptQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "\n", `\n`, "\r", `\r`)
	return `"` + r.Replace(s) + `"`
}

// RunAdminScript executes a shell script with macOS native administrator authorization.
// The system prompts with Touch ID or administrator password via osascript.
func RunAdminScript(ctx context.Context, script string) (string, error) {
	if strings.TrimSpace(script) == "" {
		return "", nil
	}
	as := fmt.Sprintf("do shell script %s with administrator privileges", appleScriptQuote(script))
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", "-e", as)
	out, err := cmd.CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		if ctx.Err() != nil {
			return text, ctx.Err()
		}
		if strings.Contains(text, "(-128)") || strings.Contains(strings.ToLower(text), "user canceled") {
			return text, ErrCanceled
		}
		if text != "" {
			return text, fmt.Errorf("%s", text)
		}
		return "", err
	}
	return text, nil
}

// ForbiddenDeletionPath reports whether removing p would be catastrophically unsafe.
func ForbiddenDeletionPath(p string) bool {
	if p == "" || strings.ContainsRune(p, '\x00') {
		return true
	}
	clean := filepath.Clean(p)
	if !filepath.IsAbs(clean) {
		return true
	}
	forbidden := map[string]bool{
		"/":                  true,
		"/System":            true,
		"/usr":               true,
		"/bin":               true,
		"/sbin":              true,
		"/etc":               true,
		"/var":               true,
		"/private":           true,
		"/private/var":       true,
		"/private/etc":       true,
		"/Applications":      true,
		"/Library":           true,
		"/Users":             true,
		"/Volumes":           true,
		"/cores":             true,
		"/dev":               true,
		"/opt":               true,
		"/Library/Caches":    true,
		"/Library/Logs":      true,
		"/private/var/log":   true,
		"/private/tmp":       true,
		"/tmp":               true,
	}
	if forbidden[clean] {
		return true
	}
	// Never delete a user's home directory or direct critical top-level folders inside it.
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		h := filepath.Clean(home)
		if clean == h {
			return true
		}
		protectedHomeDirs := []string{
			"Desktop", "Documents", "Downloads", "Library", "Movies", "Music", "Pictures", "Public",
			"Library/Caches", "Library/Logs", "Library/Application Support", "Library/Preferences",
			"Library/Containers", "Library/Group Containers", "Library/Developer", ".Trash",
		}
		for _, rel := range protectedHomeDirs {
			if clean == filepath.Join(h, rel) {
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

// RemovePathsAdmin permanently removes a batch of paths with a single administrator prompt.
// Writes a NUL-delimited manifest temp file to avoid macOS ARG_MAX command-line limits on large batches.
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
	if len(valid) <= 32 {
		quoted := make([]string, len(valid))
		for i, p := range valid {
			quoted[i] = ShellQuote(p)
		}
		_, err := RunAdminScript(ctx, "rm -rf -- "+strings.Join(quoted, " "))
		return err
	}
	f, err := os.CreateTemp("", "clearspace-rm-*")
	if err != nil {
		return err
	}
	manifest := f.Name()
	defer os.Remove(manifest)
	for _, p := range valid {
		if _, err := f.WriteString(p + "\x00"); err != nil {
			f.Close()
			return err
		}
	}
	if err := f.Close(); err != nil {
		return err
	}
	script := fmt.Sprintf("/usr/bin/xargs -0 /bin/rm -rf -- < %s", ShellQuote(manifest))
	_, err = RunAdminScript(ctx, script)
	return err
}

// OnDisk is what a file holds on disk, which is what deleting it gives back:
// far less than its length for a sparse file, a whole block for a tiny one.
func OnDisk(info os.FileInfo) int64 {
	if st, ok := info.Sys().(*syscall.Stat_t); ok {
		return st.Blocks * 512
	}
	return info.Size()
}

// FastDirSize recursively sums regular file bytes and counts using macOS getattrlistbulk(2)
// to eliminate per-file lstat(2) syscalls and alphabetical sorting overhead.
func FastDirSize(ctx context.Context, root string) (totalBytes int64, fileCount int64) {
	return fastDirSum(ctx, root, false)
}

// FastDirUsage is FastDirSize counting what the files hold on disk (see OnDisk)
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

// RunningProcesses returns a set of lowercase process names currently active on macOS.
func RunningProcesses() map[string]bool {
	return RunningProcessesCtx(context.Background())
}

// RunningProcessesCtx returns active lowercase process names while honoring ctx cancellation.
func RunningProcessesCtx(ctx context.Context) map[string]bool {
	out, err := exec.CommandContext(ctx, "/bin/ps", "-axo", "comm=").Output()
	if err != nil {
		return nil
	}
	res := make(map[string]bool, 128)
	for _, line := range strings.Split(string(out), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		base := strings.ToLower(filepath.Base(line))
		res[base] = true
		res[strings.ToLower(line)] = true
	}
	return res
}

// VerifyNoSymlinkRedirect ensures path has not been replaced by a symlink or redirected outside expectedParent.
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
		if parentReal != rootReal && !strings.HasPrefix(parentReal, rootReal+string(filepath.Separator)) {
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
		if running[strings.ToLower(n)] {
			return true
		}
	}
	return false
}

// SingletonLockLive reports whether a Chromium/Electron SingletonLock symlink in dir points to a live PID.
func SingletonLockLive(dir string) bool {
	lock := filepath.Join(dir, "SingletonLock")
	target, err := os.Readlink(lock)
	if err != nil {
		return false
	}
	// Format is "<hostname>-<pid>"
	idx := strings.LastIndex(target, "-")
	if idx < 0 || idx+1 >= len(target) {
		return true // fail closed on unreadable lock format
	}
	pid, err := strconv.Atoi(target[idx+1:])
	if err != nil || pid <= 0 {
		return true
	}
	err = syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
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
	var stat syscall.Statfs_t
	if err := syscall.Statfs(path, &stat); err != nil {
		return 0, 0, err
	}
	return int64(stat.Blocks) * int64(stat.Bsize), int64(stat.Bavail) * int64(stat.Bsize), nil
}

// IsElevated reports whether the current process is running as root.
func IsElevated() bool {
	return os.Geteuid() == 0
}
