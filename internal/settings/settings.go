package settings

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
)

type AppearanceMode string

const (
	AppearanceSystem AppearanceMode = "system"
	AppearanceLight  AppearanceMode = "light"
	AppearanceDark   AppearanceMode = "dark"
)

type AccentPreset string

const (
	AccentBlue     AccentPreset = "blue"
	AccentIndigo   AccentPreset = "indigo"
	AccentPurple   AccentPreset = "purple"
	AccentTeal     AccentPreset = "teal"
	AccentGreen    AccentPreset = "green"
	AccentOrange   AccentPreset = "orange"
	AccentRose     AccentPreset = "rose"
	AccentGraphite AccentPreset = "graphite"
)

type SurfaceStyle string

const (
	SurfaceTahoe   SurfaceStyle = "tahoe"
	SurfaceMinimal SurfaceStyle = "minimal"
)

type DensityMode string

const (
	DensityComfortable DensityMode = "comfortable"
	DensityCompact     DensityMode = "compact"
)

// Settings stores persisted Clearspace appearance & UI preferences.
type Settings struct {
	Appearance AppearanceMode `json:"appearance"`
	Accent     AccentPreset   `json:"accent"`
	Surface    SurfaceStyle   `json:"surface"`
	Density    DensityMode    `json:"density"`
}

// Default returns the factory-default macOS 26 Tahoe appearance settings.
func Default() Settings {
	return Settings{
		Appearance: AppearanceSystem,
		Accent:     AccentBlue,
		Surface:    SurfaceTahoe,
		Density:    DensityComfortable,
	}
}

// Normalize coerces any missing or unknown enum values back to safe defaults.
func (s Settings) Normalize() Settings {
	def := Default()
	switch s.Appearance {
	case AppearanceSystem, AppearanceLight, AppearanceDark:
	default:
		s.Appearance = def.Appearance
	}
	switch s.Accent {
	case AccentBlue, AccentIndigo, AccentPurple, AccentTeal, AccentGreen, AccentOrange, AccentRose, AccentGraphite:
	default:
		s.Accent = def.Accent
	}
	switch s.Surface {
	case SurfaceTahoe, SurfaceMinimal:
	default:
		s.Surface = def.Surface
	}
	switch s.Density {
	case DensityComfortable, DensityCompact:
	default:
		s.Density = def.Density
	}
	return s
}

// Path returns the platform-standard Clearspace settings.json path under home.
func Path(home string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(home, "AppData", "Roaming", "Clearspace", "settings.json")
	}
	return filepath.Join(home, "Library", "Application Support", "Clearspace", "settings.json")
}

// Load reads saved settings from disk, falling back to Default() on first launch or parse error.
func Load(home string) Settings {
	if home == "" {
		return Default()
	}
	data, err := os.ReadFile(Path(home))
	if err != nil {
		return Default()
	}
	var s Settings
	if err := json.Unmarshal(data, &s); err != nil {
		return Default()
	}
	return s.Normalize()
}

// Save writes settings atomically to ~/Library/Application Support/Clearspace/settings.json.
func Save(home string, s Settings) error {
	if home == "" {
		return nil
	}
	s = s.Normalize()
	p := Path(home)
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, append(data, '\n'), 0600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
