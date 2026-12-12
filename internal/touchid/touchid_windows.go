//go:build windows

package touchid

import (
	"context"
	"errors"
)

// IsEnabled always returns false on Windows (macOS Touch ID sudo is not applicable).
func IsEnabled() bool {
	return false
}

// ParseEnablesTouchID reports false on Windows.
func ParseEnablesTouchID(content string) bool {
	return false
}

// SetEnabled is unsupported on Windows.
func SetEnabled(ctx context.Context, enable bool) error {
	return errors.New("Windows 不支持 macOS sudo Touch ID")
}
