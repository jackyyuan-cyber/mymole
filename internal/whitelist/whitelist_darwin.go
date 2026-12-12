//go:build darwin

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
	"syscall"

	"github.com/ebitengine/purego"
)

// Mole's whitelist uses shell patterns where * can match a slash.
// Darwin's fnmatch with flags=0 preserves that behavior, including POSIX bracket classes.
var fnmatch func(pattern, name string, flags int32) int32

func init() { purego.RegisterLibFunc(&fnmatch, purego.RTLD_DEFAULT, "fnmatch") }

const (
	TokenFinderMetadata = "FINDER_METADATA"
	TokenTrash          = "~/.Trash"
)

// Preset represents a toggleable Mole whitelist preset shown in the GUI.
type Preset struct {
	ID      string
	Name    string
	Summary string
	Entry   string
}

// BuiltinPresets lists common Mole whitelist presets users can toggle with one click.
var BuiltinPresets = []Preset{
	{ID: "trash", Name: "保护系统废纸篓", Summary: "深度清理时跳过 ~/.Trash 中的文件", Entry: "~/.Trash"},
	{ID: "finder", Name: "跳过 Finder .DS_Store", Summary: "保留目录中的 Finder 视图元数据（FINDER_METADATA）", Entry: TokenFinderMetadata},
	{ID: "brew", Name: "保护 Homebrew 缓存", Summary: "保留 ~/Library/Caches/Homebrew 下载包", Entry: "~/Library/Caches/Homebrew"},
	{ID: "xcode", Name: "保护 Xcode DerivedData", Summary: "保留 Xcode 编译产物缓存，避免重新全量编译", Entry: "~/Library/Developer/Xcode/DerivedData"},
	{ID: "npm", Name: "保护 npm / pnpm 缓存", Summary: "保留本地 Node 包管理器离线缓存", Entry: "~/.npm"},
	{ID: "go", Name: "保护 Go 构建与模块缓存", Summary: "保留 ~/Library/Caches/go-build 与 ~/go/pkg/mod", Entry: "~/Library/Caches/go-build"},
	{ID: "hf", Name: "保护 HuggingFace 模型缓存", Summary: "避免重新下载大体积 AI 模型权重", Entry: "~/.cache/huggingface"},
	{ID: "ollama", Name: "保护 Ollama 模型数据", Summary: "避免误删本地 Ollama 大模型文件", Entry: "~/.ollama"},
}

type rule struct {
	raw     string
	pattern string
	prefix  string
	glob    bool
}

// Set holds compiled Mole whitelist protection rules.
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
// deduplicated by (dev, ino) so case-insensitive APFS never scans ~/workspace and ~/Workspace twice.
func DefaultPurgeRoots(home string) []string {
	candidates := []string{
		"Projects", "workspace", "Workspace", "Developer", "Dev",
		"Code", "code", "GitHub", "github", "repos", "src", "Work",
	}
	type devIno struct {
		dev int32
		ino uint64
	}
	seen := make(map[devIno]bool)
	var out []string
	for _, rel := range candidates {
		p := filepath.Join(home, rel)
		info, err := os.Stat(p)
		if err != nil || !info.IsDir() {
			continue
		}
		if st, ok := info.Sys().(*syscall.Stat_t); ok {
			k := devIno{dev: st.Dev, ino: st.Ino}
			if seen[k] {
				continue
			}
			seen[k] = true
		}
		out = append(out, p)
	}
	if len(out) == 0 {
		out = append(out, filepath.Join(home, "Projects"))
	}
	return out
}

// Load reads and compiles ~/.config/mole/whitelist.
// Missing file returns an empty Set with nil error; dangling symlinks or invalid entries fail closed.
func Load(home string) (*Set, error) {
	actual, err := filepath.EvalSymlinks(home)
	if err != nil {
		actual = filepath.Clean(home)
	}
	s := &Set{home: actual, tokens: make(map[string]bool)}
	path := FilePath(actual)
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if errors.Is(err, fs.ErrNotExist) {
		for check := path; check != actual && check != "/" && check != "."; check = filepath.Dir(check) {
			info, linkErr := os.Lstat(check)
			if errors.Is(linkErr, fs.ErrNotExist) {
				continue
			}
			if linkErr == nil && info.IsDir() {
				return s, nil
			}
			if linkErr == nil && info.Mode()&os.ModeSymlink != 0 {
				if resolved, statErr := os.Stat(check); statErr == nil && resolved.IsDir() {
					return s, nil
				}
			}
			return nil, fmt.Errorf("无法读取 Mole 保护名单：%w", err)
		}
		return s, nil
	}
	if err != nil {
		return nil, fmt.Errorf("无法读取 Mole 保护名单：%w", err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("Mole 保护名单不是普通文件")
	}

	expand := strings.NewReplacer("${HOME}", actual, "$HOME", actual)
	lines := bufio.NewScanner(f)
	for lines.Scan() {
		raw := strings.TrimSpace(lines.Text())
		if raw == "" || strings.HasPrefix(raw, "#") {
			continue
		}
		s.raw = append(s.raw, raw)
		if raw == TokenFinderMetadata {
			s.tokens[TokenFinderMetadata] = true
			continue
		}
		line := raw
		if line == "~" || strings.HasPrefix(line, "~/") {
			line = actual + line[1:]
		}
		line = expand.Replace(line)
		if strings.ContainsRune(line, '\x00') || !filepath.IsAbs(line) {
			return nil, fmt.Errorf("Mole 保护名单包含无效路径：%s", raw)
		}
		line = filepath.Clean(line)
		r := rule{raw: raw, pattern: line, prefix: line}
		if i := strings.IndexAny(line, "*?[\\"); i >= 0 {
			r.prefix, r.glob = line[:i], true
		}
		s.rules = append(s.rules, r)
	}
	if err := lines.Err(); err != nil {
		return nil, fmt.Errorf("读取 Mole 保护名单失败：%w", err)
	}
	return s, nil
}

// Entries returns the active non-comment entries in ~/.config/mole/whitelist.
func (s *Set) Entries() []string {
	if s == nil {
		return nil
	}
	out := make([]string, len(s.raw))
	copy(out, s.raw)
	return out
}

// HasEntry reports whether a raw entry (or equivalent normalized form) is present.
func (s *Set) HasEntry(entry string) bool {
	if s == nil {
		return false
	}
	entry = strings.TrimSpace(entry)
	if s.tokens[entry] {
		return true
	}
	norm := s.normalize(entry)
	for _, raw := range s.raw {
		if raw == entry || (norm != "" && s.normalize(raw) == norm) {
			return true
		}
	}
	return false
}

func (s *Set) normalize(raw string) string {
	if raw == "" || raw == TokenFinderMetadata {
		return raw
	}
	line := raw
	if line == "~" || strings.HasPrefix(line, "~/") {
		line = s.home + line[1:]
	}
	line = strings.NewReplacer("${HOME}", s.home, "$HOME", s.home).Replace(line)
	if !filepath.IsAbs(line) {
		return ""
	}
	return filepath.Clean(line)
}

// HasToken reports whether a special token like FINDER_METADATA is set.
func (s *Set) HasToken(tok string) bool {
	return s != nil && s.tokens[tok]
}

// Contains reports whether path is protected by any whitelist entry.
func (s *Set) Contains(path string) bool {
	if s == nil || len(s.rules) == 0 {
		return false
	}
	clean := filepath.Clean(path)
	for _, r := range s.rules {
		if !strings.HasPrefix(clean, r.prefix) {
			continue
		}
		if !r.glob {
			if clean == r.pattern || strings.HasPrefix(clean, strings.TrimSuffix(r.pattern, "/")+"/") {
				return true
			}
			continue
		}
		for candidate := clean; strings.HasPrefix(candidate, r.prefix); candidate = filepath.Dir(candidate) {
			if fnmatch(r.pattern, candidate, 0) == 0 {
				return true
			}
			if candidate == "/" {
				break
			}
		}
	}
	return false
}

// Save writes entries atomically to ~/.config/mole/whitelist.
func Save(home string, entries []string) error {
	return saveLines(FilePath(home), "# Mole / 余白 保护白名单（每行一条路径、通配符或 FINDER_METADATA）", entries)
}

// AddEntry appends entry to ~/.config/mole/whitelist if not already present.
func AddEntry(home, entry string) error {
	entry = strings.TrimSpace(entry)
	if entry == "" {
		return errors.New("路径不能为空")
	}
	if entry != TokenFinderMetadata {
		test := entry
		if test == "~" || strings.HasPrefix(test, "~/") {
			test = home + test[1:]
		}
		test = strings.NewReplacer("${HOME}", home, "$HOME", home).Replace(test)
		if strings.ContainsRune(test, '\x00') || !filepath.IsAbs(test) {
			return errors.New("请输入绝对路径或以 ~/ 开头的路径")
		}
	}
	s, err := Load(home)
	if err != nil {
		return err
	}
	if s.HasEntry(entry) {
		return nil
	}
	entries := append(s.Entries(), entry)
	return Save(home, entries)
}

// RemoveEntry removes an entry from ~/.config/mole/whitelist.
func RemoveEntry(home, entry string) error {
	s, err := Load(home)
	if err != nil {
		return err
	}
	targetNorm := s.normalize(strings.TrimSpace(entry))
	entries := slices.DeleteFunc(s.Entries(), func(item string) bool {
		return item == entry || (targetNorm != "" && s.normalize(item) == targetNorm)
	})
	return Save(home, entries)
}

// ToggleEntry toggles an entry in ~/.config/mole/whitelist and returns its new state.
func ToggleEntry(home, entry string) (bool, error) {
	s, err := Load(home)
	if err != nil {
		return false, err
	}
	if s.HasEntry(entry) {
		return false, RemoveEntry(home, entry)
	}
	return true, AddEntry(home, entry)
}

// LoadSimpleList reads non-comment trimmed lines from path (missing file -> nil, nil).
func LoadSimpleList(path string) ([]string, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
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
		if l == "~" || strings.HasPrefix(l, "~/") {
			l = home + l[1:]
		}
		l = strings.NewReplacer("${HOME}", home, "$HOME", home).Replace(l)
		if filepath.IsAbs(l) {
			out = append(out, filepath.Clean(l))
		}
	}
	return out, true, nil
}

// SavePurgeRoots writes custom scan roots to ~/.config/mole/purge_paths.
func SavePurgeRoots(home string, paths []string) error {
	return saveLines(PurgePathsFilePath(home), "# Mole / 余白 构建产物扫描根目录（每行一个路径）", paths)
}

// LoadOptimizeWhitelist reads ~/.config/mole/optimize_whitelist.
func LoadOptimizeWhitelist(home string) ([]string, error) {
	return LoadSimpleList(OptimizeFilePath(home))
}

// SaveOptimizeWhitelist writes ~/.config/mole/optimize_whitelist.
func SaveOptimizeWhitelist(home string, entries []string) error {
	return saveLines(OptimizeFilePath(home), "# Mole / 余白 系统优化排除项（任务 ID 或卷路径）", entries)
}

func saveLines(path, header string, lines []string) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	var b strings.Builder
	if header != "" {
		b.WriteString(header)
		b.WriteByte('\n')
	}
	seen := make(map[string]bool, len(lines))
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || seen[l] {
			continue
		}
		seen[l] = true
		b.WriteString(l)
		b.WriteByte('\n')
	}
	tmp, err := os.CreateTemp(dir, ".mole-cfg-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.WriteString(b.String()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, path)
}
