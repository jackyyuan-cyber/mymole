//go:build windows

package whitelist

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const (
	TokenFinderMetadata = "FINDER_METADATA"
	TokenTrash          = "~/.Trash"
)

// Preset represents a toggleable whitelist preset shown in the GUI.
type Preset struct {
	ID      string
	Name    string
	Summary string
	Entry   string
}

// BuiltinPresets lists common Windows whitelist presets users can toggle with one click.
var BuiltinPresets = []Preset{
	{ID: "trash", Name: "保护系统回收站", Summary: "深度清理时跳过系统回收站中的文件", Entry: TokenTrash},
	{ID: "npm", Name: "保护 npm / pnpm 缓存", Summary: "保留本地 Node 包管理器离线缓存", Entry: "~/AppData/Local/npm-cache"},
	{ID: "go", Name: "保护 Go 构建缓存", Summary: "保留 ~/AppData/Local/go-build 编译缓存", Entry: "~/AppData/Local/go-build"},
	{ID: "cargo", Name: "保护 Cargo 依赖缓存", Summary: "保留 ~/.cargo/registry/cache 下载包", Entry: "~/.cargo/registry/cache"},
	{ID: "pip", Name: "保护 Python pip / uv 缓存", Summary: "保留 ~/AppData/Local/pip 与 uv 离线缓存", Entry: "~/AppData/Local/pip"},
	{ID: "hf", Name: "保护 HuggingFace 模型缓存", Summary: "避免重新下载大体积 AI 模型权重", Entry: "~/.cache/huggingface"},
	{ID: "ollama", Name: "保护 Ollama 模型数据", Summary: "避免误删本地 Ollama 大模型文件", Entry: "~/.ollama"},
	{ID: "jetbrains", Name: "保护 JetBrains 索引缓存", Summary: "保留 JetBrains IDE 本地索引避免重建", Entry: "~/AppData/Local/JetBrains"},
}

type rule struct {
	raw     string
	pattern string
	prefix  string
	glob    bool
}

// Set holds compiled whitelist protection rules.
type Set struct {
	home   string
	raw    []string
	tokens map[string]bool
	rules  []rule
}

func ConfigDir(home string) string {
	return filepath.Join(home, ".config", "mole")
}

func FilePath(home string) string {
	return filepath.Join(ConfigDir(home), "whitelist")
}

func OptimizeFilePath(home string) string {
	return filepath.Join(ConfigDir(home), "optimize_whitelist")
}

func PurgePathsFilePath(home string) string {
	return filepath.Join(ConfigDir(home), "purge_paths")
}

// DefaultPurgeRoots returns the default project root directories scanned by Purge,
// deduplicated case-insensitively on Windows.
func DefaultPurgeRoots(home string) []string {
	candidates := []string{
		"Projects", "workspace", "Developer", "Dev",
		"Code", "GitHub", "repos", "src", "Work",
		filepath.Join("source", "repos"),
	}
	seen := make(map[string]bool)
	var out []string
	for _, rel := range candidates {
		p := filepath.Join(home, rel)
		info, err := os.Stat(p)
		if err != nil || !info.IsDir() {
			continue
		}
		key := strings.ToLower(filepath.Clean(p))
		if seen[key] {
			continue
		}
		seen[key] = true
		out = append(out, p)
	}
	if len(out) == 0 {
		out = append(out, filepath.Join(home, "Projects"))
	}
	return out
}

// Load reads and compiles ~/.config/mole/whitelist on Windows.
func Load(home string) (*Set, error) {
	actual, err := filepath.EvalSymlinks(home)
	if err != nil {
		actual = filepath.Clean(home)
	}
	s := &Set{home: actual, tokens: make(map[string]bool)}
	path := FilePath(actual)
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("无法读取保护名单：%w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("保护名单不是普通文件")
	}

	normActual := filepath.ToSlash(actual)
	expand := strings.NewReplacer("${HOME}", normActual, "$HOME", normActual, "%USERPROFILE%", normActual)
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		raw := strings.TrimSpace(lines.Text())
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		s.raw = append(s.raw, raw)
		if raw == TokenFinderMetadata || raw == "DS_STORE" {
			s.tokens[TokenFinderMetadata] = true
			continue
		}
		line := filepath.ToSlash(raw)
		if line == "~" {
			line = normActual
		} else if strings.HasPrefix(line, "~/") {
			line = normActual + line[1:]
		} else {
			line = expand.Replace(line)
		}
		line = strings.TrimRight(line, "/")
		if line == "" {
			continue
		}
		low := strings.ToLower(line)
		r := rule{raw: raw, pattern: low, glob: strings.ContainsAny(low, "*?[")}
		if !r.glob {
			r.pattern = strings.ToLower(filepath.ToSlash(filepath.Clean(filepath.FromSlash(line))))
			r.prefix = r.pattern + "/"
		}
		s.rules = append(s.rules, r)
	}
	if err := lines.Err(); err != nil {
		return nil, fmt.Errorf("无法读取保护名单：%w", err)
	}
	return s, nil
}

// Entries returns a copy of raw entries stored in the whitelist file.
func (s *Set) Entries() []string {
	if s == nil {
		return nil
	}
	out := make([]string, len(s.raw))
	copy(out, s.raw)
	return out
}

// HasEntry reports whether entry (raw or expanded) is currently present in the whitelist.
func (s *Set) HasEntry(entry string) bool {
	if s == nil {
		return false
	}
	entry = strings.TrimSpace(entry)
	if entry == TokenFinderMetadata && s.tokens[TokenFinderMetadata] {
		return true
	}
	norm := s.normalize(entry)
	for _, r := range s.raw {
		if strings.EqualFold(r, entry) || s.normalize(r) == norm {
			return true
		}
	}
	return false
}

func (s *Set) normalize(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || raw == TokenFinderMetadata {
		return raw
	}
	normHome := filepath.ToSlash(s.home)
	line := filepath.ToSlash(raw)
	if line == "~" {
		line = normHome
	} else if strings.HasPrefix(line, "~/") {
		line = normHome + line[1:]
	} else {
		line = strings.NewReplacer("${HOME}", normHome, "$HOME", normHome, "%USERPROFILE%", normHome).Replace(line)
	}
	return strings.ToLower(strings.TrimRight(line, "/"))
}

// HasToken reports whether a special Mole token (e.g. FINDER_METADATA) is active.
func (s *Set) HasToken(tok string) bool {
	return s != nil && s.tokens[tok]
}

// Contains reports whether path is protected by any rule in the whitelist.
func (s *Set) Contains(path string) bool {
	if s == nil || path == "" {
		return false
	}
	clean := strings.ToLower(filepath.ToSlash(filepath.Clean(path)))
	for _, r := range s.rules {
		if r.glob {
			if matchShellGlob(r.pattern, clean) {
				return true
			}
			continue
		}
		if clean == r.pattern || strings.HasPrefix(clean, r.prefix) {
			return true
		}
	}
	return false
}

// Save atomically writes entries to ~/.config/mole/whitelist.
func Save(home string, entries []string) error {
	return saveLines(FilePath(home), "# Clearspace / Mole Whitelist - Protected paths (one per line)\n", entries)
}

// AddEntry appends entry if not already present and persists the whitelist file.
func AddEntry(home, entry string) error {
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return errors.New("保护路径不能为空")
	}
	if strings.ContainsAny(entry, "\r\n\x00") {
		return errors.New("路径包含非法字符")
	}
	cur, err := Load(home)
	if err != nil {
		return err
	}
	if cur.HasEntry(entry) {
		return nil
	}
	entries := append(cur.Entries(), entry)
	return Save(home, entries)
}

// RemoveEntry deletes matching entries and persists the whitelist file.
func RemoveEntry(home, entry string) error {
	cur, err := Load(home)
	if err != nil {
		return err
	}
	norm := cur.normalize(entry)
	var kept []string
	for _, r := range cur.Entries() {
		if strings.EqualFold(r, entry) || cur.normalize(r) == norm {
			continue
		}
		kept = append(kept, r)
	}
	return Save(home, kept)
}

// ToggleEntry adds entry if absent or removes it if present; returns the new active state.
func ToggleEntry(home, entry string) (bool, error) {
	cur, err := Load(home)
	if err != nil {
		return false, err
	}
	if cur.HasEntry(entry) {
		return false, RemoveEntry(home, entry)
	}
	return true, AddEntry(home, entry)
}

// LoadSimpleList reads non-empty, non-comment lines from path.
func LoadSimpleList(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		out = append(out, line)
	}
	return out, nil
}

// LoadPurgeRoots reads ~/.config/mole/purge_paths or falls back to DefaultPurgeRoots.
func LoadPurgeRoots(home string) ([]string, bool, error) {
	lines, err := LoadSimpleList(PurgePathsFilePath(home))
	if err != nil {
		return nil, false, err
	}
	if len(lines) == 0 {
		return DefaultPurgeRoots(home), false, nil
	}
	var out []string
	for _, l := range lines {
		norm := filepath.ToSlash(l)
		if strings.HasPrefix(norm, "~/") {
			l = filepath.Join(home, filepath.FromSlash(norm[2:]))
		} else if norm == "~" {
			l = home
		}
		out = append(out, filepath.Clean(l))
	}
	return out, true, nil
}

// SavePurgeRoots persists custom scan roots to ~/.config/mole/purge_paths.
func SavePurgeRoots(home string, paths []string) error {
	return saveLines(PurgePathsFilePath(home), "# Clearspace / Mole Purge Paths - One project root directory per line\n", paths)
}

// LoadOptimizeWhitelist reads ~/.config/mole/optimize_whitelist.
func LoadOptimizeWhitelist(home string) ([]string, error) {
	return LoadSimpleList(OptimizeFilePath(home))
}

// SaveOptimizeWhitelist writes ~/.config/mole/optimize_whitelist.
func SaveOptimizeWhitelist(home string, entries []string) error {
	return saveLines(OptimizeFilePath(home), "# Clearspace / Mole Optimize Whitelist - One task ID per line\n", entries)
}

func saveLines(path, header string, lines []string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	var clean []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if !slices.Contains(clean, l) {
			clean = append(clean, l)
		}
	}
	var sb strings.Builder
	sb.WriteString(header)
	for _, l := range clean {
		sb.WriteString(l)
		sb.WriteByte('\n')
	}
	f, err := os.CreateTemp(dir, ".mole-cfg-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err := f.WriteString(sb.String()); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
