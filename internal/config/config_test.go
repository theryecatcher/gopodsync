package config

import (
	"bytes"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

func env(m map[string]string) LookupFunc {
	return func(k string) (string, bool) {
		v, ok := m[k]
		return v, ok
	}
}

func TestDefaults(t *testing.T) {
	c, err := Parse(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8080" || c.DataRoot != "/data" || c.DBFile != "/data/data.sqlite" {
		t.Errorf("paths: %+v", c)
	}
	if c.FeedUpdateInterval != time.Hour || c.FeedWorkers != 4 || c.FeedMaxBodyMB != 50 {
		t.Errorf("feeds: %v %d %d", c.FeedUpdateInterval, c.FeedWorkers, c.FeedMaxBodyMB)
	}
	if !c.DeviceSyncDefault || c.EnableSubscriptions || c.TrustProxy || c.Title != "gopodsync" {
		t.Errorf("bools: %+v", c)
	}
	if c.SQLiteJournalMode != "WAL" || c.LogLevel != "info" || c.LogFormat != "text" {
		t.Errorf("enums: %+v", c)
	}
	if c.BaseURL != "" || c.MetricsListen != "" || c.CompactInterval != 0 {
		t.Errorf("empty: %+v", c)
	}
}

func TestOverrides(t *testing.T) {
	c, err := Parse(env(map[string]string{
		"LISTEN":               "127.0.0.1:9000",
		"DATA_ROOT":            "/srv",
		"BASE_URL":             "https://pod.example.org/sync",
		"ENABLE_SUBSCRIPTIONS": "true",
		"DEVICE_SYNC_DEFAULT":  "0",
		"FEED_UPDATE_INTERVAL": "0",
		"FEED_WORKERS":         "2",
		"SQLITE_JOURNAL_MODE":  "delete",
		"LOG_LEVEL":            "DEBUG",
		"LOG_FORMAT":           "json",
		"METRICS_LISTEN":       ":9100",
		"COMPACT_INTERVAL":     "24h",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.DBFile != "/srv/data.sqlite" {
		t.Errorf("DBFile = %q", c.DBFile)
	}
	if c.BaseURL != "https://pod.example.org/sync/" || c.BasePath() != "/sync/" || !c.SecureCookies(httptest.NewRequest("GET", "/", nil)) {
		t.Errorf("BaseURL = %q", c.BaseURL)
	}
	if !c.EnableSubscriptions || c.DeviceSyncDefault {
		t.Errorf("bools: %+v", c)
	}
	if c.FeedUpdateInterval != 0 || c.FeedWorkers != 2 || c.CompactInterval != 24*time.Hour {
		t.Errorf("numbers: %+v", c)
	}
	if c.SQLiteJournalMode != "DELETE" || c.LogLevel != "debug" || c.LogFormat != "json" {
		t.Errorf("enums: %+v", c)
	}
}

func TestInvalid(t *testing.T) {
	for _, m := range []map[string]string{
		{"FEED_UPDATE_INTERVAL": "1 hour"},
		{"FEED_UPDATE_INTERVAL": "-1h"},
		{"TRUST_PROXY": "maybe"},
		{"FEED_WORKERS": "x"},
		{"FEED_WORKERS": "0"},
		{"FEED_MAX_BODY_MB": "0"},
		{"SQLITE_JOURNAL_MODE": "fast"},
		{"LOG_LEVEL": "loud"},
		{"LOG_FORMAT": "xml"},
		{"OIDC_ISSUER": "https://idp.example.org"},
		{"DISABLE_PASSWORD_LOGIN": "true"},
		{"TRUSTED_PROXIES": "not-an-ip"},
		{"TRUSTED_PROXIES": "10.0.0.0/99"},
	} {
		if _, err := Parse(env(m)); err == nil {
			t.Errorf("%v: expected error", m)
		}
	}
}

func TestSecretGenerated(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "data")
	lookup := env(map[string]string{"DATA_ROOT": dir})
	c, _ := Parse(lookup)
	if err := c.loadSecret(lookup); err != nil {
		t.Fatal(err)
	}
	if len(c.SecretKey) != 64 {
		t.Fatalf("secret length %d", len(c.SecretKey))
	}
	st, err := os.Stat(c.SecretFile())
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode().Perm())
	}

	c2, _ := Parse(lookup)
	if err := c2.loadSecret(lookup); err != nil {
		t.Fatal(err)
	}
	if string(c2.SecretKey) != string(c.SecretKey) {
		t.Error("secret not reused")
	}
}

func TestSecretFromEnv(t *testing.T) {
	dir := t.TempDir()
	secret := "0123456789abcdef0123456789abcdef"
	lookup := env(map[string]string{"DATA_ROOT": dir, "SECRET_KEY": secret})
	c, _ := Parse(lookup)
	if err := c.loadSecret(lookup); err != nil {
		t.Fatal(err)
	}
	if string(c.SecretKey) != secret {
		t.Errorf("secret %q", c.SecretKey)
	}
	if _, err := os.Stat(c.SecretFile()); !os.IsNotExist(err) {
		t.Error("secret file written despite SECRET_KEY")
	}

	short := env(map[string]string{"DATA_ROOT": dir, "SECRET_KEY": "short"})
	c2, _ := Parse(short)
	if err := c2.loadSecret(short); err == nil {
		t.Error("short SECRET_KEY accepted")
	}
}

func TestConfigFileAndSecretFiles(t *testing.T) {
	dir := t.TempDir()
	secretPath := filepath.Join(dir, "secret.txt")
	oidcSecretPath := filepath.Join(dir, "oidc.txt")
	secretVal := "fedcba9876543210fedcba9876543210"
	if err := os.WriteFile(secretPath, []byte(secretVal+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(oidcSecretPath, []byte("client-secret-from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfgPath := filepath.Join(dir, "gopodsync.env")
	content := `# Example config
TITLE="My Podcasts"
export LISTEN='127.0.0.1:8081'
DATA_ROOT=` + dir + `
SECRET_KEY_FILE=` + secretPath + `
OIDC_ISSUER=https://auth.example.org
OIDC_CLIENT_ID=gopodsync
OIDC_CLIENT_SECRET_FILE=` + oidcSecretPath + `
`
	if err := os.WriteFile(cfgPath, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}

	// Process env overrides file values while unset keys fall back to the file.
	lookup, err := LookupWithFile("", env(map[string]string{
		"CONFIG_FILE": cfgPath,
		"TITLE":       "Env Wins",
	}))
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(lookup)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.loadSecrets(lookup); err != nil {
		t.Fatal(err)
	}
	if c.Title != "Env Wins" || c.Listen != "127.0.0.1:8081" {
		t.Errorf("parsed %+v", c)
	}
	if string(c.SecretKey) != secretVal {
		t.Errorf("SecretKey = %q", c.SecretKey)
	}
	if c.OIDCClientSecret != "client-secret-from-file" {
		t.Errorf("OIDCClientSecret = %q", c.OIDCClientSecret)
	}

	badPath := filepath.Join(dir, "bad.env")
	os.WriteFile(badPath, []byte("NOT_A_PAIR\n"), 0o600)
	if _, err := ParseFile(badPath); err == nil {
		t.Error("malformed config line accepted")
	}
}

func TestResolveBaseURL(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.Host = "pod.local:8080"
	r.Header.Set("X-Forwarded-Proto", "https")
	r.Header.Set("X-Forwarded-Host", "pod.example.org")

	c := &Config{}
	if got := c.ResolveBaseURL(r); got != "http://pod.local:8080/" {
		t.Errorf("untrusted: %q", got)
	}
	c.TrustProxy = true
	if got := c.ResolveBaseURL(r); got != "https://pod.example.org/" {
		t.Errorf("trusted: %q", got)
	}
	r.Header.Set("X-Forwarded-Host", "first.example.org, proxy.internal")
	if got := c.ResolveBaseURL(r); got != "https://first.example.org/" {
		t.Errorf("forwarded list: %q", got)
	}
}

// TestDocsListEveryVariable keeps docs/configuration.md in sync with Parse.
func TestDocsListEveryVariable(t *testing.T) {
	src, err := os.ReadFile("config.go")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile("../../docs/configuration.md")
	if err != nil {
		t.Fatal(err)
	}
	vars := regexp.MustCompile(`(?:p\.\w+|lookup)\("([A-Z_]+)"`).FindAllSubmatch(src, -1)
	if len(vars) < 15 {
		t.Fatalf("found only %d variables in config.go", len(vars))
	}
	for _, m := range vars {
		if !bytes.Contains(doc, []byte("| `"+string(m[1])+"` |")) {
			t.Errorf("docs/configuration.md misses %s", m[1])
		}
	}
}
