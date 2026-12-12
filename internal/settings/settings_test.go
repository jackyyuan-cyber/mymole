package settings

import (
	"testing"
)

func TestSettingsLoadSaveAndNormalize(t *testing.T) {
	home := t.TempDir()

	// Missing file returns defaults
	got := Load(home)
	if got != Default() {
		t.Fatalf("default mismatch: got %+v, want %+v", got, Default())
	}

	// Save custom preferences and reload
	want := Settings{
		Appearance: AppearanceDark,
		Accent:     AccentPurple,
		Surface:    SurfaceMinimal,
		Density:    DensityCompact,
	}
	if err := Save(home, want); err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	reloaded := Load(home)
	if reloaded != want {
		t.Fatalf("reload mismatch: got %+v, want %+v", reloaded, want)
	}

	// Unknown values normalize safely
	bad := Settings{
		Appearance: "neon",
		Accent:     "rainbow",
		Surface:    "glass99",
		Density:    "huge",
	}
	if bad.Normalize() != Default() {
		t.Fatalf("expected bad values to normalize to default, got %+v", bad.Normalize())
	}
}
