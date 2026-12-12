//go:build darwin

package plistutil

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// BundleMeta holds the core metadata fields extracted from Contents/Info.plist.
type BundleMeta struct {
	BundleID      string
	DisplayName   string
	BundleName    string
	Version       string
	Executable    string
	IconFile      string
	LocalizedName string
}

// ReadBundleMeta extracts Info.plist metadata purely in Go for XML plists,
// falling back to a single context-bound `plutil -convert json` call only for binary plists.
func ReadBundleMeta(ctx context.Context, appPath string) BundleMeta {
	plistPath := filepath.Join(appPath, "Contents", "Info.plist")
	data, err := os.ReadFile(plistPath)
	if err != nil || len(data) == 0 {
		return BundleMeta{}
	}

	var raw map[string]string
	if bytes.HasPrefix(data, []byte("bplist")) {
		raw = readBinaryPlistStrings(ctx, plistPath)
	} else {
		raw = parseXMLPlistTopStrings(data)
		if len(raw) == 0 {
			raw = readBinaryPlistStrings(ctx, plistPath)
		}
	}

	meta := BundleMeta{
		BundleID:    strings.TrimSpace(raw["CFBundleIdentifier"]),
		DisplayName: strings.TrimSpace(raw["CFBundleDisplayName"]),
		BundleName:  strings.TrimSpace(raw["CFBundleName"]),
		Version:     strings.TrimSpace(raw["CFBundleShortVersionString"]),
		Executable:  strings.TrimSpace(raw["CFBundleExecutable"]),
		IconFile:    strings.TrimSpace(raw["CFBundleIconFile"]),
	}
	meta.LocalizedName = readLocalizedAppName(ctx, appPath)
	return meta
}

// ReadBundleIDFast extracts only CFBundleIdentifier from Contents/Info.plist,
// skipping InfoPlist.strings localization lookups for high-speed orphan/app indexing.
func ReadBundleIDFast(ctx context.Context, appPath string) string {
	plistPath := filepath.Join(appPath, "Contents", "Info.plist")
	data, err := os.ReadFile(plistPath)
	if err != nil || len(data) == 0 {
		return ""
	}
	if bytes.HasPrefix(data, []byte("bplist")) {
		raw := readBinaryPlistStrings(ctx, plistPath)
		return strings.TrimSpace(raw["CFBundleIdentifier"])
	}
	raw := parseXMLPlistTopStrings(data)
	if len(raw) == 0 {
		raw = readBinaryPlistStrings(ctx, plistPath)
	}
	return strings.TrimSpace(raw["CFBundleIdentifier"])
}

// PreferredName chooses the best display name: localized name -> DisplayName -> BundleName -> fallback.
func (m BundleMeta) PreferredName(fallback string) string {
	if m.LocalizedName != "" {
		return m.LocalizedName
	}
	if m.DisplayName != "" {
		return m.DisplayName
	}
	if m.BundleName != "" {
		return m.BundleName
	}
	return fallback
}

func parseXMLPlistTopStrings(data []byte) map[string]string {
	dec := xml.NewDecoder(bytes.NewReader(data))
	out := make(map[string]string, 12)
	depth := 0
	var curKey string
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "dict":
				depth++
			case "key":
				if depth == 1 {
					var k string
					if err := dec.DecodeElement(&k, &t); err == nil {
						curKey = k
					}
				}
			case "string":
				if depth == 1 && curKey != "" {
					var v string
					if err := dec.DecodeElement(&v, &t); err == nil {
						out[curKey] = v
					}
					curKey = ""
				}
			default:
				if depth == 1 && curKey != "" {
					curKey = ""
				}
			}
		case xml.EndElement:
			if t.Name.Local == "dict" && depth > 0 {
				depth--
			}
		}
	}
	return out
}

func readBinaryPlistStrings(ctx context.Context, path string) map[string]string {
	cmd := exec.CommandContext(ctx, "/usr/bin/plutil", "-convert", "json", "-o", "-", path)
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return nil
	}
	var generic map[string]any
	if err := json.Unmarshal(out, &generic); err != nil {
		return nil
	}
	res := make(map[string]string, len(generic))
	for k, v := range generic {
		if s, ok := v.(string); ok {
			res[k] = s
		}
	}
	return res
}

// readLocalizedAppName reads Chinese localized display names from InfoPlist.strings when present.
func readLocalizedAppName(ctx context.Context, appPath string) string {
	lprojs := []string{"zh-Hans.lproj", "zh_CN.lproj", "zh-Hans-CN.lproj", "zh.lproj"}
	resDir := filepath.Join(appPath, "Contents", "Resources")
	for _, lp := range lprojs {
		p := filepath.Join(resDir, lp, "InfoPlist.strings")
		info, err := os.Stat(p)
		if err != nil || info.IsDir() || info.Size() == 0 || info.Size() > 128*1024 {
			continue
		}
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		var m map[string]string
		if bytes.HasPrefix(data, []byte("bplist")) {
			m = readBinaryPlistStrings(ctx, p)
		} else {
			m = parseStringsText(data)
		}
		if v := strings.TrimSpace(m["CFBundleDisplayName"]); v != "" {
			return v
		}
		if v := strings.TrimSpace(m["CFBundleName"]); v != "" {
			return v
		}
	}
	return ""
}

// parseStringsText parses UTF-8 / UTF-16LE / UTF-16BE .strings key="value"; files quickly in Go.
func parseStringsText(data []byte) map[string]string {
	text := decodeUTF16OrUTF8(data)
	out := make(map[string]string, 4)
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "//") || strings.HasPrefix(line, "/*") {
			continue
		}
		k, rest, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.Trim(strings.TrimSpace(k), `"`)
		v := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(rest), ";"))
		v = strings.Trim(v, `"`)
		if k != "" && v != "" {
			out[k] = v
		}
	}
	return out
}

func decodeUTF16OrUTF8(b []byte) string {
	if len(b) >= 2 && b[0] == 0xFF && b[1] == 0xFE {
		return decodeUTF16(b[2:], true)
	}
	if len(b) >= 2 && b[0] == 0xFE && b[1] == 0xFF {
		return decodeUTF16(b[2:], false)
	}
	return string(b)
}

func decodeUTF16(b []byte, le bool) string {
	var runes []rune
	for i := 0; i+1 < len(b); i += 2 {
		var u uint16
		if le {
			u = uint16(b[i]) | uint16(b[i+1])<<8
		} else {
			u = uint16(b[i])<<8 | uint16(b[i+1])
		}
		runes = append(runes, rune(u))
	}
	return string(runes)
}

// WalkAppBundles discovers .app bundles across roots up to maxDepth subdirectories
// (e.g. /Applications/Utilities/*.app, /Applications/Adobe Photoshop/*.app) without descending inside .app bundles.
func WalkAppBundles(ctx context.Context, roots []string, maxDepth int) []string {
	if maxDepth <= 0 {
		maxDepth = 2
	}
	var out []string
	seen := make(map[string]bool)
	for _, root := range roots {
		if ctx.Err() != nil {
			break
		}
		cleanRoot := filepath.Clean(root)
		baseDepth := strings.Count(cleanRoot, string(filepath.Separator))
		_ = filepath.WalkDir(cleanRoot, func(path string, d fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil || !d.IsDir() || path == cleanRoot {
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 {
				return fs.SkipDir
			}
			name := d.Name()
			if strings.HasSuffix(strings.ToLower(name), ".app") {
				if !seen[path] {
					seen[path] = true
					out = append(out, path)
				}
				return fs.SkipDir // Never descend into an .app bundle
			}
			if strings.HasPrefix(name, ".") {
				return fs.SkipDir
			}
			if strings.Count(path, string(filepath.Separator))-baseDepth >= maxDepth {
				return fs.SkipDir
			}
			return nil
		})
	}
	return out
}

// HasFatMachOMagic checks the first 4 bytes of path for Mach-O Fat header magic (0xCAFEBABE / 0xBEBAFECA).
func HasFatMachOMagic(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	var buf [4]byte
	if _, err := io.ReadFull(f, buf[:]); err != nil {
		return false
	}
	return (buf[0] == 0xCA && buf[1] == 0xFE && buf[2] == 0xBA && buf[3] == 0xBE) ||
		(buf[0] == 0xBE && buf[1] == 0xBA && buf[2] == 0xFE && buf[3] == 0xCA)
}
