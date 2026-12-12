package units

import "testing"

func TestBytesSIAndRAM(t *testing.T) {
	if got := BytesSI(1_500_000_000); got != "1.5 GB" {
		t.Fatalf("BytesSI = %q", got)
	}
	if got := BytesRAM(64 * 1024 * 1024 * 1024); got != "64.0 GB" {
		t.Fatalf("BytesRAM(64GiB) = %q, want 64.0 GB", got)
	}
	if got := BytesRAM(512 * 1024 * 1024); got != "512.0 MB" {
		t.Fatalf("BytesRAM(512MiB) = %q, want 512.0 MB", got)
	}
}
