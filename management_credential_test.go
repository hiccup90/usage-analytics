package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestParseHostManagementSecretPlaintext(t *testing.T) {
	raw := []byte(`port: 8317

remote-management:
  allow-remote: false
  secret-key: "my-plain-secret"
  disable-control-panel: false

auth-dir: "~/.cli-proxy-api"
`)
	got, ok := hostManagementSecretWithRaw(raw)
	if !ok || got != "my-plain-secret" {
		t.Fatalf("expected plaintext secret, got %q ok=%v", got, ok)
	}
}

func TestParseHostManagementSecretOnlyInsideRemoteBlock(t *testing.T) {
	raw := []byte(`remote-management:
  allow-remote: true
  secret-key: "the-panel-secret"
  disable-control-panel: false

some-other:
  secret-key: "not-this-one"
`)
	got, ok := hostManagementSecretWithRaw(raw)
	if !ok || got != "the-panel-secret" {
		t.Fatalf("expected the-panel-secret, got %q ok=%v", got, ok)
	}
}

func TestParseHostManagementSecretEmpty(t *testing.T) {
	got, ok := hostManagementSecretWithRaw([]byte("port: 8317\n"))
	if ok || got != "" {
		t.Fatalf("expected empty secret, got %q ok=%v", got, ok)
	}
}

func TestLooksLikeBcrypt(t *testing.T) {
	if !looksLikeBcrypt("$2a$10$abcdefghijklmnopqrstuvwxyz0123456789ABCDEF") {
		t.Error("expected $2a$ to be treated as bcrypt")
	}
	if !looksLikeBcrypt("$2b$10$abcdefghijklmnopqrstuvwxyz0123456789ABCDEF") {
		t.Error("expected $2b$ to be treated as bcrypt")
	}
	if looksLikeBcrypt("my-plain-secret") {
		t.Error("plaintext must not look like bcrypt")
	}
	if looksLikeBcrypt("") {
		t.Error("empty must not look like bcrypt")
	}
}

func TestCpaManagementPasswordPrefersEnvOverBcrypt(t *testing.T) {
	// env is non-empty, so even a bcrypt config value must not shadow it.
	t.Setenv("MANAGEMENT_PASSWORD", "env-secret")
	t.Setenv("CPA_MANAGEMENT_KEY", "")
	if got := cpaManagementPassword(); got != "env-secret" {
		t.Fatalf("expected env-secret, got %q", got)
	}
}

func TestPersistAndLoadManagementCredential(t *testing.T) {
	resetBanSubsystem()
	dir := t.TempDir()
	defer resetBanSubsystem()

	before := currentConfig.Load()
	currentConfig.Store(pluginConfig{DataDir: dir})

	managementCredentialCache.mu.Lock()
	managementCredentialCache.key = ""
	managementCredentialCache.mu.Unlock()

	rememberManagementCredential("cached-pw")

	// Simulate a restart: clear the in-memory cached key, then reload from disk.
	managementCredentialCache.mu.Lock()
	managementCredentialCache.key = ""
	managementCredentialCache.mu.Unlock()
	loadPersistedManagementCredential()
	if got := cachedManagementCredential(); got != "cached-pw" {
		t.Fatalf("expected persisted key to reload, got %q", got)
	}

	// Ensure the file exists with restrictive POSIX perms (non-Windows only;
	// Windows does not surface POSIX mode bits via os.Stat).
	path := filepath.Join(dir, "management-key")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("management-key file not written: %v", err)
	}
	if runtime.GOOS != "windows" {
		if perm := info.Mode().Perm(); perm != 0o600 {
			t.Fatalf("expected 0600 perms, got %o", perm)
		}
	}

	currentConfig.Store(before)
}

// hostManagementSecretWithRaw drives hostManagementSecret parsing against an
// in-memory config snapshot. hostManagementSecret reads from the process
// working dir, so production uses hostConfigPath(); the test keeps the parser
// testable by sourcing the same parser directly.
func hostManagementSecretWithRaw(raw []byte) (string, bool) {
	val := parseHostManagementSecret(raw)
	if val == "" {
		return "", false
	}
	return val, true
}
