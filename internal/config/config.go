// Package config loads server configuration from environment variables.
package config

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Config holds every runtime setting. Fields map one to one to environment variables.
type Config struct {
	Listen                    string
	DataRoot                  string
	DBFile                    string
	BaseURL                   string
	TrustProxy                bool
	TrustedProxies            []netip.Prefix
	Title                     string
	EnableSubscriptions       bool
	DisableUserMetadataUpdate bool
	FeedUpdateInterval        time.Duration
	FeedWorkers               int
	FeedMaxBodyMB             int
	AllowPrivateFeeds         bool
	DeviceSyncDefault         bool
	CompactInterval           time.Duration
	SQLiteJournalMode         string
	LogLevel                  string
	LogFormat                 string
	MetricsListen             string
	OIDCIssuer                string
	OIDCClientID              string
	OIDCClientSecret          string
	OIDCName                  string
	OIDCAllowSignup           bool
	DisablePasswordLogin      bool
	SecretKey                 []byte
}

// LookupFunc matches os.LookupEnv.
type LookupFunc func(string) (string, bool)

// Load parses the process environment and loads or generates the secret key.
func Load() (*Config, error) {
	c, err := Parse(os.LookupEnv)
	if err != nil {
		return nil, err
	}
	if err := c.loadSecret(os.LookupEnv); err != nil {
		return nil, err
	}
	return c, nil
}

// Parse reads configuration without touching the filesystem.
func Parse(lookup LookupFunc) (*Config, error) {
	p := parser{lookup: lookup}
	c := &Config{
		Listen:                    p.str("LISTEN", ":8080"),
		DataRoot:                  p.str("DATA_ROOT", "/data"),
		TrustProxy:                p.bool("TRUST_PROXY", false),
		TrustedProxies:            p.prefixes("TRUSTED_PROXIES"),
		Title:                     p.str("TITLE", "gopodsync"),
		EnableSubscriptions:       p.bool("ENABLE_SUBSCRIPTIONS", false),
		DisableUserMetadataUpdate: p.bool("DISABLE_USER_METADATA_UPDATE", false),
		FeedUpdateInterval:        p.duration("FEED_UPDATE_INTERVAL", time.Hour),
		FeedWorkers:               p.int("FEED_WORKERS", 4),
		FeedMaxBodyMB:             p.int("FEED_MAX_BODY_MB", 50),
		AllowPrivateFeeds:         p.bool("ALLOW_PRIVATE_FEEDS", false),
		DeviceSyncDefault:         p.bool("DEVICE_SYNC_DEFAULT", true),
		CompactInterval:           p.duration("COMPACT_INTERVAL", 0),
		SQLiteJournalMode:         strings.ToUpper(p.str("SQLITE_JOURNAL_MODE", "WAL")),
		LogLevel:                  strings.ToLower(p.str("LOG_LEVEL", "info")),
		LogFormat:                 strings.ToLower(p.str("LOG_FORMAT", "text")),
		MetricsListen:             p.str("METRICS_LISTEN", ""),
		OIDCIssuer:                p.str("OIDC_ISSUER", ""),
		OIDCClientID:              p.str("OIDC_CLIENT_ID", ""),
		OIDCClientSecret:          p.str("OIDC_CLIENT_SECRET", ""),
		OIDCName:                  p.str("OIDC_NAME", "single sign-on"),
		OIDCAllowSignup:           p.bool("OIDC_ALLOW_SIGNUP", true),
		DisablePasswordLogin:      p.bool("DISABLE_PASSWORD_LOGIN", false),
	}
	c.DBFile = p.str("DB_FILE", filepath.Join(c.DataRoot, "data.sqlite"))
	if v := p.str("BASE_URL", ""); v != "" {
		c.BaseURL = strings.TrimRight(v, "/") + "/"
	}
	if p.err != nil {
		return nil, p.err
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Config) validate() error {
	switch c.SQLiteJournalMode {
	case "WAL", "DELETE", "TRUNCATE", "PERSIST", "MEMORY", "OFF":
	default:
		return fmt.Errorf("SQLITE_JOURNAL_MODE: unsupported value %q", c.SQLiteJournalMode)
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		return fmt.Errorf("LOG_LEVEL: unsupported value %q", c.LogLevel)
	}
	switch c.LogFormat {
	case "text", "json":
	default:
		return fmt.Errorf("LOG_FORMAT: unsupported value %q", c.LogFormat)
	}
	if c.FeedWorkers < 1 {
		return errors.New("FEED_WORKERS: must be at least 1")
	}
	if c.FeedMaxBodyMB < 1 {
		return errors.New("FEED_MAX_BODY_MB: must be at least 1")
	}
	if c.FeedUpdateInterval < 0 || c.CompactInterval < 0 {
		return errors.New("intervals must not be negative")
	}
	if (c.OIDCIssuer == "") != (c.OIDCClientID == "") {
		return errors.New("OIDC_ISSUER and OIDC_CLIENT_ID must be set together")
	}
	if c.DisablePasswordLogin && !c.OIDC() {
		return errors.New("DISABLE_PASSWORD_LOGIN needs OIDC_ISSUER, or nobody could log in")
	}
	return nil
}

// OIDC reports whether sign in with an OpenID Connect provider is configured.
func (c *Config) OIDC() bool { return c.OIDCIssuer != "" }

// SecretFile is where a generated secret key is persisted.
func (c *Config) SecretFile() string {
	return filepath.Join(c.DataRoot, "secret")
}

const minSecretLen = 32

func (c *Config) loadSecret(lookup LookupFunc) error {
	if v, ok := lookup("SECRET_KEY"); ok && v != "" {
		if len(v) < minSecretLen {
			return fmt.Errorf("SECRET_KEY: must be at least %d characters", minSecretLen)
		}
		c.SecretKey = []byte(v)
		return nil
	}
	path := c.SecretFile()
	b, err := os.ReadFile(path)
	if err == nil {
		if s := strings.TrimSpace(string(b)); s != "" {
			if len(s) < minSecretLen {
				return fmt.Errorf("secret file %s: must be at least %d characters", path, minSecretLen)
			}
			if st, err := os.Stat(path); err == nil && st.Mode().Perm()&0o077 != 0 {
				_ = os.Chmod(path, 0o600)
			}
			c.SecretKey = []byte(s)
			return nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("read secret: %w", err)
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return err
	}
	secret := hex.EncodeToString(raw)
	if err := os.MkdirAll(c.DataRoot, 0o750); err != nil {
		return fmt.Errorf("create data root: %w", err)
	}
	if err := writeFileAtomic(path, []byte(secret+"\n"), 0o600); err != nil {
		return fmt.Errorf("write secret: %w", err)
	}
	c.SecretKey = []byte(secret)
	return nil
}

func writeFileAtomic(path string, b []byte, perm os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".tmp-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := f.Chmod(perm); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(b); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// IsTrustedProxy reports whether forwarded headers from remoteAddr should be
// honoured. When TRUSTED_PROXIES is empty, any peer is accepted if TRUST_PROXY
// is enabled.
func (c *Config) IsTrustedProxy(remoteAddr string) bool {
	if !c.TrustProxy {
		return false
	}
	if len(c.TrustedProxies) == 0 {
		return true
	}
	host := remoteAddr
	if h, _, err := net.SplitHostPort(remoteAddr); err == nil {
		host = h
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return c.ContainsTrustedProxy(addr)
}

// ContainsTrustedProxy reports whether addr falls within TRUSTED_PROXIES.
func (c *Config) ContainsTrustedProxy(addr netip.Addr) bool {
	addr = addr.Unmap()
	for _, p := range c.TrustedProxies {
		if p.Contains(addr) {
			return true
		}
	}
	return false
}

// ResolveBaseURL returns BASE_URL, or derives it from the request when unset.
// Forwarded headers are only honoured with TRUST_PROXY.
func (c *Config) ResolveBaseURL(r *http.Request) string {
	if c.BaseURL != "" {
		return c.BaseURL
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	host := r.Host
	if c.IsTrustedProxy(r.RemoteAddr) {
		if v := r.Header.Get("X-Forwarded-Proto"); v == "http" || v == "https" {
			scheme = v
		}
		if v, _, _ := strings.Cut(r.Header.Get("X-Forwarded-Host"), ","); strings.TrimSpace(v) != "" {
			host = strings.TrimSpace(v)
		}
	}
	return scheme + "://" + host + "/"
}

// BasePath is the path part of BASE_URL, "/" when unset.
func (c *Config) BasePath() string {
	u, err := url.Parse(c.BaseURL)
	if c.BaseURL == "" || err != nil || u.Path == "" {
		return "/"
	}
	return u.Path
}

// SecureCookies reports whether cookies set on r should carry the Secure flag.
func (c *Config) SecureCookies(r *http.Request) bool {
	return strings.HasPrefix(c.ResolveBaseURL(r), "https://")
}

type parser struct {
	lookup LookupFunc
	err    error
}

func (p *parser) str(key, def string) string {
	if v, ok := p.lookup(key); ok && v != "" {
		return v
	}
	return def
}

func (p *parser) bool(key string, def bool) bool {
	v, ok := p.lookup(key)
	if !ok || v == "" {
		return def
	}
	b, err := strconv.ParseBool(v)
	if err != nil {
		p.fail(key, v)
		return def
	}
	return b
}

func (p *parser) int(key string, def int) int {
	v, ok := p.lookup(key)
	if !ok || v == "" {
		return def
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		p.fail(key, v)
		return def
	}
	return n
}

func (p *parser) duration(key string, def time.Duration) time.Duration {
	v, ok := p.lookup(key)
	if !ok || v == "" {
		return def
	}
	d, err := time.ParseDuration(v)
	if err != nil {
		p.fail(key, v)
		return def
	}
	return d
}

func (p *parser) prefixes(key string) []netip.Prefix {
	v, ok := p.lookup(key)
	if !ok || strings.TrimSpace(v) == "" {
		return nil
	}
	var out []netip.Prefix
	for part := range strings.SplitSeq(v, ",") {
		s := strings.TrimSpace(part)
		if s == "" {
			continue
		}
		if strings.Contains(s, "/") {
			pfx, err := netip.ParsePrefix(s)
			if err != nil {
				p.fail(key, s)
				return nil
			}
			out = append(out, pfx.Masked())
			continue
		}
		addr, err := netip.ParseAddr(s)
		if err != nil {
			p.fail(key, s)
			return nil
		}
		addr = addr.Unmap()
		out = append(out, netip.PrefixFrom(addr, addr.BitLen()))
	}
	return out
}

func (p *parser) fail(key, v string) {
	if p.err == nil {
		p.err = fmt.Errorf("%s: invalid value %q", key, v)
	}
}
