//go:build darwin

package cleaner

import "clearspace/internal/whitelist"

// readProtections delegates to the unified internal/whitelist package.
func readProtections(home string) (*whitelist.Set, error) {
	return whitelist.Load(home)
}
