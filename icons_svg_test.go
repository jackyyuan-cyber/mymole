package main

import "testing"

func TestFallbackSVGIconsValid(t *testing.T) {
	if len(fallbackSVGPaths) < 40 {
		t.Fatalf("expected full fallback SVG icon set, got %d", len(fallbackSVGPaths))
	}
	for name := range fallbackSVGPaths {
		svg := fallbackSVG(name)
		if svg == nil {
			t.Fatalf("fallbackSVG(%q) returned nil", name)
		}
		w, h := svg.Size()
		if w <= 0 || h <= 0 {
			t.Errorf("fallbackSVG(%q) has invalid size %vx%v", name, w, h)
		}
		if unsup := svg.Unsupported(); len(unsup) > 0 {
			t.Errorf("fallbackSVG(%q) has unsupported SVG elements: %v", name, unsup)
		}
	}
	if def := fallbackSVG("nonexistent.symbol.name"); def == nil {
		t.Fatal("fallbackSVG default fallback returned nil")
	}
}
