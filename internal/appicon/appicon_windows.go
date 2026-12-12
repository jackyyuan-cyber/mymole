//go:build windows

package appicon

import "context"

// ExtractAppPNG is a no-op stub on Windows; startup rows gracefully fall back to vector icons.
func ExtractAppPNG(_ context.Context, _ string) []byte {
	return nil
}
