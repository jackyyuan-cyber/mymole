package optimizer

import "strings"

// ParseWindowsVPNAdapters reports whether any active Windows network adapter name/description
// looks like a VPN tunnel (WireGuard, OpenVPN, TAP, Tailscale, Clash/mihomo, Cisco AnyConnect, etc.).
func ParseWindowsVPNAdapters(lines []string) bool {
	keywords := []string{
		"wireguard", "wintun", "openvpn", "tap-windows", "tailscale",
		"anyconnect", "fortinet", "globalprotect", "clash", "mihomo",
		"sing-box", "zerotier", "nordlynx", "protonvpn", "surfshark",
		"mullvad", "vpn", "ppp adapter",
	}
	for _, raw := range lines {
		low := strings.ToLower(strings.TrimSpace(raw))
		if low == "" {
			continue
		}
		for _, kw := range keywords {
			if strings.Contains(low, kw) {
				return true
			}
		}
	}
	return false
}

// ExtractWindowsRunExecutable extracts the target executable path from a HKCU\...\Run registry value.
func ExtractWindowsRunExecutable(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, `"`) {
		if end := strings.Index(s[1:], `"`); end >= 0 {
			return strings.TrimSpace(s[1 : 1+end])
		}
		return strings.Trim(s, `"`)
	}
	low := strings.ToLower(s)
	for _, ext := range []string{".exe", ".bat", ".cmd", ".vbs", ".ps1"} {
		if idx := strings.Index(low, ext); idx > 0 {
			after := idx + len(ext)
			if after == len(s) || s[after] == ' ' || s[after] == '\t' {
				return strings.TrimSpace(s[:after])
			}
		}
	}
	fields := strings.Fields(s)
	if len(fields) > 0 {
		return fields[0]
	}
	return ""
}
