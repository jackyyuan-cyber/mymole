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
		Ground:     GroundStill,
		Dots:       DotsRipple,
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
		Ground:     "lava",
		Dots:       "plaid",
		Density:    "huge",
	}
	if bad.Normalize() != Default() {
		t.Fatalf("expected bad values to normalize to default, got %+v", bad.Normalize())
	}

	// A file written before the ground could move has no such fields: it gets
	// the default, a field of dots rolling like cloth.
	old := want
	old.Ground, old.Dots = "", ""
	if got := old.Normalize(); got.Ground != GroundGrid || got.Dots != DotsMesh {
		t.Fatalf("a missing ground should normalize to the rolling dots, got %q / %q", got.Ground, got.Dots)
	}
}
