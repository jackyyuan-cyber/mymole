package appicon

import (
	"bytes"
	"encoding/binary"
	"testing"
)

func TestExtractPNGFromICNS(t *testing.T) {
	makeChunk := func(tag string, payload []byte) []byte {
		var buf bytes.Buffer
		buf.WriteString(tag)
		_ = binary.Write(&buf, binary.BigEndian, uint32(8+len(payload)))
		buf.Write(payload)
		return buf.Bytes()
	}

	png32 := append(append([]byte{}, pngSignature...), []byte("small32")...)
	png128 := append(append([]byte{}, pngSignature...), []byte("ideal128")...)
	notPNG := []byte("jp2-legacy-bytes-here")

	c1 := makeChunk("icp5", png32)
	c2 := makeChunk("ic08", notPNG)
	c3 := makeChunk("ic07", png128)

	var icns bytes.Buffer
	icns.WriteString("icns")
	_ = binary.Write(&icns, binary.BigEndian, uint32(8+len(c1)+len(c2)+len(c3)))
	icns.Write(c1)
	icns.Write(c2)
	icns.Write(c3)

	got := ExtractPNGFromICNS(icns.Bytes())
	if !bytes.Equal(got, png128) {
		t.Fatalf("expected ic07 PNG chunk, got %q", got)
	}
	if ExtractPNGFromICNS([]byte("not-icns")) != nil {
		t.Fatal("expected nil for invalid magic")
	}
}

func TestAppIndexMatching(t *testing.T) {
	idx := AppIndex{
		ByBundle: map[string]string{
			"com.apple.safari":        "/Applications/Safari.app",
			"com.google.chrome":       "/Applications/Google Chrome.app",
			"com.tencent.xinwechat":   "/Applications/WeChat.app",
			"com.microsoft.vscode":    "/Applications/Visual Studio Code.app",
		},
		ByName: map[string]string{
			"safari":        "/Applications/Safari.app",
			"google chrome": "/Applications/Google Chrome.app",
			"chrome":        "/Applications/Google Chrome.app",
			"wechat":        "/Applications/WeChat.app",
			"xcode":         "/Applications/Xcode.app",
		},
	}

	cases := []struct {
		path string
		want string
	}{
		{"/Users/u/Library/Caches/com.apple.Safari/WebKitCache/blobs.bin", "/Applications/Safari.app"},
		{"/Users/u/Library/Caches/Google/Chrome/Default/Cache", "/Applications/Google Chrome.app"},
		{"/Users/u/Library/Group Containers/5U8NS4GX82.com.tencent.xinWeChat/data", "/Applications/WeChat.app"},
		{"/Users/u/Library/Developer/Xcode/DerivedData/MyApp", "/Applications/Xcode.app"},
		{"/Applications/Warp.app", "/Applications/Warp.app"},
		{"/Applications/Warp.app/Contents/MacOS/stable", "/Applications/Warp.app"},
		{"/Users/u/.Trash/random.txt", ""},
	}
	for _, tc := range cases {
		if got := idx.MatchPath(tc.path); got != tc.want {
			t.Errorf("MatchPath(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}

	if got := idx.MatchProcess("Google Chrome Helper (Renderer)"); got != "/Applications/Google Chrome.app" {
		t.Fatalf("MatchProcess Chrome Helper = %q", got)
	}
	if got := idx.MatchProcess("gopls"); got != "" {
		t.Fatalf("MatchProcess gopls = %q, want empty", got)
	}
}
