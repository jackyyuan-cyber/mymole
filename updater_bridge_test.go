package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestValidateUpdateFeedURL(t *testing.T) {
	cases := []struct {
		in      string
		want    string
		wantErr bool
	}{
		{"", "", false},
		{"  https://downloads.example.com/clearspace/ ", "https://downloads.example.com/clearspace", false},
		{"http://127.0.0.1:8080/releases/", "http://127.0.0.1:8080/releases", false},
		{"http://localhost:9000/dist", "http://localhost:9000/dist", false},
		{"http://example.com/releases", "", true},
		{"https://downloads.example.com/clearspace?v=1", "", true},
		{"https://downloads.example.com/clearspace#top", "", true},
		{"not-a-url", "", true},
	}
	for _, tc := range cases {
		got, err := validateUpdateFeedURL(tc.in)
		if (err != nil) != tc.wantErr {
			t.Errorf("validateUpdateFeedURL(%q): err=%v, wantErr=%v", tc.in, err, tc.wantErr)
			continue
		}
		if !tc.wantErr && got != tc.want {
			t.Errorf("validateUpdateFeedURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestIsPrereleaseVersion(t *testing.T) {
	if isPrereleaseVersion("0.1.0") || isPrereleaseVersion("v1.2.3") {
		t.Fatal("stable version falsely flagged as prerelease")
	}
	if !isPrereleaseVersion("0.2.0-beta.1") || !isPrereleaseVersion("v0.2.0-rc.1") {
		t.Fatal("prerelease version not detected")
	}
}

func TestHTTPDirUpdateSource(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/releases/update-darwin-universal.json", "/releases/update-windows-amd64.json":
			_, _ = w.Write([]byte(`{"version":"0.2.0"}`))
		case "/releases/clearspace-0.2.0.tar.gz":
			_, _ = w.Write([]byte("signed-archive"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	src := newHTTPDirUpdateSource(srv.URL + "/releases")
	rc, err := src.Manifest(context.Background(), false)
	if err != nil {
		t.Fatalf("Manifest failed: %v", err)
	}
	b, _ := io.ReadAll(rc)
	_ = rc.Close()
	if !strings.Contains(string(b), "0.2.0") {
		t.Fatalf("unexpected manifest body: %s", string(b))
	}

	arc, err := src.Open(context.Background(), "clearspace-0.2.0.tar.gz")
	if err != nil {
		t.Fatalf("Open relative archive failed: %v", err)
	}
	ab, _ := io.ReadAll(arc)
	_ = arc.Close()
	if string(ab) != "signed-archive" {
		t.Fatalf("unexpected archive body: %s", string(ab))
	}
}
