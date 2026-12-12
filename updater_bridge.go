package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"
)

const (
	fallbackAppVersion  = "0.1.0"
	updateFeedURLEnvVar = "CLEARSPACE_UPDATE_URL"
)

type updaterSnapshot struct {
	Enabled      bool
	Version      string
	Available    string
	AutoCheck    bool
	AutoDownload bool
	LastCheck    time.Time
}

// isPrereleaseVersion reports whether a semver string carries a prerelease tag (e.g. "0.2.0-beta.1").
func isPrereleaseVersion(ver string) bool {
	v := strings.TrimSpace(strings.TrimPrefix(ver, "v"))
	v, _, _ = strings.Cut(v, "+")
	_, pre, hasPre := strings.Cut(v, "-")
	return hasPre && strings.TrimSpace(pre) != ""
}

// validateUpdateFeedURL normalizes an optional HTTPS (or localhost HTTP) update directory URL
// supplied via environment variable (CLEARSPACE_UPDATE_URL) for local/staging verification.
func validateUpdateFeedURL(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("invalid update feed url: %q", raw)
	}
	host := strings.ToLower(u.Hostname())
	isLocal := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != "https" && !(u.Scheme == "http" && isLocal) {
		return "", fmt.Errorf("update feed url must use https (or localhost http): %q", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("update feed url must not have query or fragment: %q", raw)
	}
	return strings.TrimRight(s, "/"), nil
}

// httpDirUpdateSource serves signed `mygo build` update manifests and archives from an HTTPS/localhost directory URL.
// Signature verification against `updates.publicKey` is always enforced by mygo.Updater.
type httpDirUpdateSource struct {
	baseURL string
	client  *http.Client
}

func newHTTPDirUpdateSource(baseURL string) *httpDirUpdateSource {
	return &httpDirUpdateSource{
		baseURL: strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		client:  &http.Client{Timeout: 30 * time.Second},
	}
}

func (s *httpDirUpdateSource) Manifest(ctx context.Context, _ bool) (io.ReadCloser, error) {
	candidates := manifestNamesForRuntime(runtime.GOOS, runtime.GOARCH)
	var lastErr error
	for _, name := range candidates {
		rc, err := s.Open(ctx, s.baseURL+"/"+name)
		if err == nil {
			return rc, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("无法读取更新清单")
	}
	return nil, lastErr
}

func (s *httpDirUpdateSource) Open(ctx context.Context, rawURL string) (io.ReadCloser, error) {
	target := strings.TrimSpace(rawURL)
	if target != "" && !strings.HasPrefix(target, "http://") && !strings.HasPrefix(target, "https://") {
		target = s.baseURL + "/" + strings.TrimLeft(target, "/")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", target, resp.Status)
	}
	return resp.Body, nil
}

func manifestNamesForRuntime(goos, goarch string) []string {
	if goos == "darwin" {
		return []string{
			"update-darwin-universal.json",
			fmt.Sprintf("update-%s-%s.json", goos, goarch),
		}
	}
	return []string{fmt.Sprintf("update-%s-%s.json", goos, goarch)}
}
