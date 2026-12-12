//go:build windows

package appicon

import "context"

// BuildIndex returns an empty AppIndex on Windows.
func BuildIndex(_ context.Context, _ string) AppIndex {
	return AppIndex{}
}
