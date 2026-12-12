package whitelist

import "testing"

func TestMatchShellGlob(t *testing.T) {
	cases := []struct {
		pattern string
		name    string
		want    bool
	}{
		{"c:/users/demo/*", "c:/users/demo/appdata/local/cache", true},
		{"c:/users/demo/my-app*", "c:/users/demo/my-app-v2", true},
		{"c:/users/demo/my-app*", "c:/users/demo/other", false},
		{"*.log", "foo/bar/app.log", true},
		{"foo?bar", "foo1bar", true},
		{"foo?bar", "foo12bar", false},
		{"file-[0-9].txt", "file-5.txt", true},
		{"file-[0-9].txt", "file-a.txt", false},
		{"file-[!0-9].txt", "file-a.txt", true},
		{"file-[!0-9].txt", "file-5.txt", false},
		{"unclosed-[abc", "unclosed-[abc", true},
		{"c:/用户/*/缓存", "c:/用户/测试/缓存", true},
	}
	for _, tc := range cases {
		if got := matchShellGlob(tc.pattern, tc.name); got != tc.want {
			t.Errorf("matchShellGlob(%q, %q) = %v, want %v", tc.pattern, tc.name, got, tc.want)
		}
	}
}
