// Adapted from tw93/Mole internal/units/bytes.go (GPL-3.0).
package units

import "fmt"

// BytesSI formats a signed byte count using SI (1000-based) units, matching
// Finder/diskutil. Negative inputs are clamped to "0 B".
func BytesSI(size int64) string {
	if size < 0 {
		return "0 B"
	}
	const unit = 1000
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	div, exp := int64(unit), 0
	for n := size / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	value := float64(size) / float64(div)
	label := fmt.Sprintf("%.1f", value)
	if label == "1000.0" {
		value /= unit
		exp++
		label = fmt.Sprintf("%.1f", value)
	}
	return fmt.Sprintf("%s %cB", label, "kMGTPE"[exp])
}

// BytesRAM formats RAM/Swap sizes using binary (1024-based) units matching macOS Activity Monitor
// (e.g. 64 * 1024^3 -> "64.0 GB" rather than "68.7 GB").
func BytesRAM(size int64) string {
	if size < 0 {
		return "0 B"
	}
	const unit = 1024
	if size < unit {
		return fmt.Sprintf("%d B", size)
	}
	div, exp := int64(unit), 0
	for n := size / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	value := float64(size) / float64(div)
	label := fmt.Sprintf("%.1f", value)
	if label == "1024.0" {
		value /= unit
		exp++
		label = fmt.Sprintf("%.1f", value)
	}
	return fmt.Sprintf("%s %cB", label, "KMGTPE"[exp])
}
