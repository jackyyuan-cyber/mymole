//go:build darwin

package touchid

import (
	"clearspace/internal/priv"
	"context"
	"os"
	"strings"
)

const (
	sudoLocalPath    = "/etc/pam.d/sudo_local"
	sudoLocalTplPath = "/etc/pam.d/sudo_local.template"
	sudoPath         = "/etc/pam.d/sudo"
	pamTidLine       = "auth       sufficient     pam_tid.so"
)

// IsEnabled reports whether Touch ID for sudo is enabled in /etc/pam.d/sudo_local or /etc/pam.d/sudo.
func IsEnabled() bool {
	return fileEnablesTouchID(sudoLocalPath) || fileEnablesTouchID(sudoPath)
}

// ParseEnablesTouchID reports whether PAM config content has an uncommented pam_tid.so auth rule.
func ParseEnablesTouchID(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		trim := strings.TrimSpace(line)
		if trim == "" || strings.HasPrefix(trim, "#") {
			continue
		}
		if strings.Contains(trim, "pam_tid.so") {
			return true
		}
	}
	return false
}

func fileEnablesTouchID(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	return ParseEnablesTouchID(string(b))
}

// SetEnabled enables or disables Touch ID for sudo via Apple's /etc/pam.d/sudo_local (matching mo touchid).
func SetEnabled(ctx context.Context, enable bool) error {
	var script string
	if enable {
		script = `set -e
if [ ! -f /etc/pam.d/sudo_local ]; then
  if [ -f /etc/pam.d/sudo_local.template ]; then
    cp /etc/pam.d/sudo_local.template /etc/pam.d/sudo_local
  else
    printf '# sudo_local: local config file which survives system update\n' > /etc/pam.d/sudo_local
  fi
fi
if grep -Eq '^[[:space:]]*auth[[:space:]]+sufficient[[:space:]]+pam_tid\.so' /etc/pam.d/sudo_local; then
  exit 0
fi
if grep -Eq '^[[:space:]]*#auth[[:space:]]+sufficient[[:space:]]+pam_tid\.so' /etc/pam.d/sudo_local; then
  sed -i '' -E 's/^[[:space:]]*#(auth[[:space:]]+sufficient[[:space:]]+pam_tid\.so)/\1/' /etc/pam.d/sudo_local
else
  printf 'auth       sufficient     pam_tid.so\n' >> /etc/pam.d/sudo_local
fi`
	} else {
		script = `set -e
if [ -f /etc/pam.d/sudo_local ]; then
  sed -i '' -E '/^[[:space:]]*auth[[:space:]]+sufficient[[:space:]]+pam_tid\.so/d' /etc/pam.d/sudo_local
fi`
	}
	_, err := priv.RunAdminScript(ctx, script)
	return err
}
