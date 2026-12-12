package uninstaller

import (
	"path/filepath"
	"strings"
)

// ParseWindowsUninstallCommand splits a Windows Registry UninstallString into executable and args,
// handling quoted paths, unquoted paths containing spaces (e.g. C:\Program Files\...\unins000.exe /SILENT),
// and normalizing "msiexec /I{GUID}" into "msiexec /X{GUID}" so uninstall never triggers repair.
func ParseWindowsUninstallCommand(raw string) (exe string, args []string) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}

	if strings.HasPrefix(s, `"`) {
		end := strings.Index(s[1:], `"`)
		if end >= 0 {
			exe = strings.TrimSpace(s[1 : 1+end])
			rest := strings.TrimSpace(s[2+end:])
			args = splitWinArgs(rest)
		} else {
			exe = strings.Trim(s, `"`)
		}
	} else {
		// Check for unquoted executable path with spaces ending in .exe / .msi / .bat / .cmd
		low := strings.ToLower(s)
		cut := -1
		for _, ext := range []string{".exe", ".msi", ".bat", ".cmd"} {
			idx := strings.Index(low, ext)
			if idx > 0 {
				after := idx + len(ext)
				if after == len(s) || s[after] == ' ' || s[after] == '\t' {
					cut = after
					break
				}
			}
		}
		if cut > 0 {
			exe = strings.TrimSpace(s[:cut])
			args = splitWinArgs(strings.TrimSpace(s[cut:]))
		} else {
			parts := splitWinArgs(s)
			if len(parts) > 0 {
				exe = parts[0]
				args = parts[1:]
			}
		}
	}

	// Normalize MsiExec /I{GUID} -> /X{GUID} (many installers register /I in UninstallString)
	base := strings.ToLower(filepath.Base(strings.ReplaceAll(exe, `\`, "/")))
	if base == "msiexec.exe" || base == "msiexec" {
		for i, a := range args {
			lowA := strings.ToLower(a)
			if lowA == "/i" || lowA == "-i" {
				args[i] = "/X"
			} else if strings.HasPrefix(lowA, "/i{") || strings.HasPrefix(lowA, "-i{") {
				args[i] = "/X" + a[2:]
			}
		}
	}

	return exe, args
}

func splitWinArgs(s string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if ch == '"' {
			inQuote = !inQuote
			continue
		}
		if !inQuote && (ch == ' ' || ch == '\t') {
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
			continue
		}
		cur.WriteByte(ch)
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

// ParseDisplayIconPath extracts the executable/icon path from a Windows DisplayIcon value
// (stripping surrounding quotes and trailing ",0" icon index suffixes).
func ParseDisplayIconPath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if idx := strings.LastIndex(s, ","); idx > 0 {
		tail := strings.TrimSpace(s[idx+1:])
		if tail != "" && isSignedDigits(tail) {
			s = strings.TrimSpace(s[:idx])
		}
	}
	return strings.Trim(s, `"`)
}

func isSignedDigits(s string) bool {
	if s[0] == '-' || s[0] == '+' {
		s = s[1:]
	}
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
