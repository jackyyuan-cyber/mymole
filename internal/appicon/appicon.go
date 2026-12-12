package appicon

import (
	"bytes"
	"encoding/binary"
)

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

// preferredICNSChunks ranks Apple ICNS OSType chunks by suitability for crisp 32-48pt @2x UI icons.
var preferredICNSChunks = []string{
	"ic07", // 128x128 PNG
	"ic12", // 64x64@2x (128px) PNG
	"ic08", // 256x256 PNG
	"ic13", // 128x128@2x (256px) PNG
	"ic11", // 32x32@2x (64px) PNG
	"icp6", // 64x64 PNG
	"ic09", // 512x512 PNG
	"ic14", // 256x256@2x (512px) PNG
	"ic10", // 1024x1024 PNG
	"icp5", // 32x32 PNG
}

// ExtractPNGFromICNS extracts the best-resolution embedded PNG image directly from a macOS .icns file
// without spawning any external process. Returns nil if no embedded PNG chunk is present.
func ExtractPNGFromICNS(data []byte) []byte {
	if len(data) < 16 || string(data[:4]) != "icns" {
		return nil
	}
	totalLen := int(binary.BigEndian.Uint32(data[4:8]))
	if totalLen > len(data) || totalLen < 16 {
		totalLen = len(data)
	}

	found := make(map[string][]byte, 8)
	var fallback []byte

	offset := 8
	for offset+8 <= totalLen {
		chunkType := string(data[offset : offset+4])
		chunkLen := int(binary.BigEndian.Uint32(data[offset+4 : offset+8]))
		if chunkLen < 8 || offset+chunkLen > totalLen {
			break
		}
		payload := data[offset+8 : offset+chunkLen]
		if len(payload) > len(pngSignature) && bytes.HasPrefix(payload, pngSignature) {
			found[chunkType] = payload
			if fallback == nil {
				fallback = payload
			}
		}
		offset += chunkLen
	}

	for _, key := range preferredICNSChunks {
		if pngBytes, ok := found[key]; ok {
			out := make([]byte, len(pngBytes))
			copy(out, pngBytes)
			return out
		}
	}
	if fallback != nil {
		out := make([]byte, len(fallback))
		copy(out, fallback)
		return out
	}
	return nil
}
