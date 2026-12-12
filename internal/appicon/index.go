package appicon

import (
	"path/filepath"
	"strings"
)

// AppIndex maps installed application BundleIDs, display names, executables, and common tokens
// to their .app bundle paths so any cache path, process name, or label can resolve its app icon.
type AppIndex struct {
	ByBundle map[string]string // lowercase CFBundleIdentifier -> .app path
	ByName   map[string]string // lowercase app/executable/folder name -> .app path
}

// MatchPath attempts to resolve the owning .app bundle path for an arbitrary filesystem path
// (e.g. ~/Library/Caches/com.apple.Safari, ~/Library/Caches/Google/Chrome, /Applications/Warp.app).
func (idx AppIndex) MatchPath(p string) string {
	if p == "" {
		return ""
	}
	clean := filepath.Clean(p)
	low := strings.ToLower(clean)

	// 1. Direct .app bundle or path inside an .app bundle.
	if i := strings.Index(low, ".app/"); i > 0 {
		return clean[:i+4]
	}
	if strings.HasSuffix(low, ".app") {
		return clean
	}

	if len(idx.ByBundle) == 0 && len(idx.ByName) == 0 {
		return ""
	}

	// 2. Inspect path components from most specific (leaf) to parent, skipping generic folders.
	parts := strings.Split(clean, string(filepath.Separator))
	for i := len(parts) - 1; i >= 0; i-- {
		seg := strings.TrimSpace(parts[i])
		if seg == "" || len(seg) < 3 {
			continue
		}
		segLow := strings.ToLower(seg)
		if skipCacheSegment[segLow] {
			continue
		}
		// Strip common extensions like .log, .plist, .savedState, .cache
		stem := trimKnownSuffix(segLow)
		if ap, ok := idx.ByBundle[segLow]; ok {
			return ap
		}
		if stem != segLow {
			if ap, ok := idx.ByBundle[stem]; ok {
				return ap
			}
		}
		// Group container prefix like "UBF8T346G9.com.microsoft.Word" or "5U8NS4GX82.com.tencent.xinWeChat"
		if dot := strings.IndexByte(stem, '.'); dot > 0 && dot <= 12 {
			rest := stem[dot+1:]
			if ap, ok := idx.ByBundle[rest]; ok {
				return ap
			}
		}
		if ap, ok := idx.ByName[segLow]; ok {
			return ap
		}
		if stem != segLow {
			if ap, ok := idx.ByName[stem]; ok {
				return ap
			}
		}
		// Match combined parent+child name (e.g. "Google/Chrome" -> "google chrome").
		if i > 0 {
			parentLow := strings.ToLower(strings.TrimSpace(parts[i-1]))
			if parentLow != "" && !skipCacheSegment[parentLow] {
				if ap, ok := idx.ByName[parentLow+" "+segLow]; ok {
					return ap
				}
				if ap, ok := idx.ByName[parentLow+segLow]; ok {
					return ap
				}
			}
		}
	}

	// 3. Prefix match for bundle-like segments (e.g. "com.google.Chrome.helper").
	for i := len(parts) - 1; i >= 0; i-- {
		segLow := trimKnownSuffix(strings.ToLower(strings.TrimSpace(parts[i])))
		if strings.Count(segLow, ".") < 2 {
			continue
		}
		bestLen := 0
		bestPath := ""
		for bid, ap := range idx.ByBundle {
			if len(bid) < 6 {
				continue
			}
			if strings.HasPrefix(segLow, bid+".") || strings.HasPrefix(segLow, bid+"-") {
				if len(bid) > bestLen {
					bestLen = len(bid)
					bestPath = ap
				}
			}
		}
		if bestPath != "" {
			return bestPath
		}
	}

	return ""
}

// MatchProcess resolves a process name (from `ps` / status Top 8) to an installed .app bundle path.
func (idx AppIndex) MatchProcess(procName string) string {
	if procName == "" || (len(idx.ByName) == 0 && len(idx.ByBundle) == 0) {
		return ""
	}
	name := strings.TrimSpace(procName)
	low := strings.ToLower(name)
	if ap, ok := idx.ByName[low]; ok {
		return ap
	}
	// Strip common macOS helper process suffixes: "Google Chrome Helper (Renderer)" -> "Google Chrome".
	for _, marker := range []string{" helper", " renderer", " gpu", " networking", " service", " agent", " daemon", " plugin", " extension", " (renderer)", " (gpu)"} {
		if cut := strings.Index(low, marker); cut >= 3 {
			prefix := strings.TrimSpace(low[:cut])
			if ap, ok := idx.ByName[prefix]; ok {
				return ap
			}
		}
	}
	if ap, ok := idx.ByBundle[low]; ok {
		return ap
	}
	return ""
}

var skipCacheSegment = map[string]bool{
	"users": true, "library": true, "caches": true, "logs": true, "preferences": true,
	"application support": true, "containers": true, "group containers": true, "data": true,
	"developer": true, "deriveddata": true, "downloads": true, "desktop": true, "documents": true,
	"private": true, "var": true, "tmp": true, "default": true, "cache": true, "code cache": true,
	"gpucache": true, "service worker": true, "webkit": true, "webkitcache": true, "httpstorages": true,
	"saved application state": true, "diagnosticreports": true, "crashreporter": true,
	"applications": true, "system": true, "volumes": true, "trash": true, ".trash": true,
}

func trimKnownSuffix(s string) string {
	for _, suf := range []string{".savedstate", ".plist", ".log", ".cache", ".tmp", ".dmg", ".pkg", ".app"} {
		if strings.HasSuffix(s, suf) {
			return strings.TrimSuffix(s, suf)
		}
	}
	return s
}
