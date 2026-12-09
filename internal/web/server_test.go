package web

import (
	"bytes"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/theryecatcher/gopodsync/internal/config"
	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
	"github.com/theryecatcher/gopodsync/internal/reqinfo"
)

func newTestServer(t *testing.T, cfg *config.Config) *Server {
	t.Helper()
	if cfg == nil {
		cfg = &config.Config{Title: "gopodsync", SecretKey: []byte("test secret"), DeviceSyncDefault: true}
	}
	return New(cfg, dbtest.New(t), slog.New(slog.NewTextHandler(io.Discard, nil)))
}

func get(s http.Handler, path string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
	return w
}

func TestBasePath(t *testing.T) {
	s := newTestServer(t, &config.Config{BaseURL: "https://example.org/pod/"})
	for path, code := range map[string]int{
		"/pod/healthz":               200,
		"/pod/style.css":             200,
		"/pod/static/":               404,
		"/pod/api/2/tags/1.json":     200,
		"/pod/suggestions/1.json":    401,
		"/pod/api/2/devices/bob.xml": 501,
		"/healthz":                   200,
		"/style.css":                 404,
		"/podcast/healthz":           404,
	} {
		if w := get(s, path); w.Code != code {
			t.Errorf("%s: %d, want %d", path, w.Code, code)
		}
	}
}

func TestAPIErrorShape(t *testing.T) {
	s := newTestServer(t, nil)
	w := get(s, "/api/2/devices/bob.xml")
	if w.Code != 501 || !strings.Contains(w.Body.String(), `"message": "output format is not implemented"`) {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestAPISessionStaysOutOfWebUI(t *testing.T) {
	s := newTestServer(t, nil)
	u, _ := s.auth.Users.Create(t.Context(), "alice", "longenough")
	pw, _ := s.auth.AppPasswords.Generate(t.Context(), u.ID, "phone")
	b := newBrowser(t, s)

	req, _ := http.NewRequest("POST", b.srv.URL+"/api/2/auth/alice/login.json", nil)
	req.SetBasicAuth("alice", pw)
	resp, err := b.http.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if code, _ := b.get("/api/2/devices/alice.json"); code != http.StatusOK {
		t.Fatalf("API session refused by the API: %d", code)
	}
	if code, _ := b.get("/devices"); code != http.StatusSeeOther {
		t.Errorf("app password login opened the web UI: %d", code)
	}
}

func TestRealIPPrecedenceAndTrustedProxies(t *testing.T) {
	capture := func(cfg *config.Config, r *http.Request) string {
		var got string
		h := realIP(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
			got = r.RemoteAddr
		}), cfg)
		h.ServeHTTP(httptest.NewRecorder(), r)
		return got
	}

	// Spoofed X-Real-Ip must not override X-Forwarded-For behind proxies like Caddy.
	cfg, err := config.Parse(func(k string) (string, bool) {
		if k == "TRUST_PROXY" {
			return "true", true
		}
		return "", false
	})
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header.Set("X-Real-Ip", "198.51.100.99")
	r.Header.Set("X-Forwarded-For", "203.0.113.1, 198.51.100.10")
	if got := capture(cfg, r); got != "198.51.100.10:0" {
		t.Fatalf("XFF over X-Real-Ip: got %q, want 198.51.100.10:0", got)
	}

	// Multiple X-Forwarded-For header lines must inspect the rightmost line.
	r2 := httptest.NewRequest("GET", "/", nil)
	r2.RemoteAddr = "127.0.0.1:12345"
	r2.Header.Add("X-Forwarded-For", "203.0.113.1")
	r2.Header.Add("X-Forwarded-For", "198.51.100.20")
	if got := capture(cfg, r2); got != "198.51.100.20:0" {
		t.Fatalf("multi-header XFF: got %q, want 198.51.100.20:0", got)
	}

	// X-Real-Ip still works as fallback when X-Forwarded-For is absent.
	r3 := httptest.NewRequest("GET", "/", nil)
	r3.RemoteAddr = "127.0.0.1:12345"
	r3.Header.Set("X-Real-Ip", "198.51.100.30")
	if got := capture(cfg, r3); got != "198.51.100.30:0" {
		t.Fatalf("X-Real-Ip fallback: got %q, want 198.51.100.30:0", got)
	}

	// TRUSTED_PROXIES restricts which peers may supply headers and skips trusted hops.
	strict, err := config.Parse(func(k string) (string, bool) {
		switch k {
		case "TRUST_PROXY":
			return "true", true
		case "TRUSTED_PROXIES":
			return "127.0.0.1, 10.0.0.0/8", true
		}
		return "", false
	})
	if err != nil {
		t.Fatal(err)
	}
	untrusted := httptest.NewRequest("GET", "/", nil)
	untrusted.RemoteAddr = "203.0.113.50:4444"
	untrusted.Header.Set("X-Forwarded-For", "198.51.100.77")
	if got := capture(strict, untrusted); got != "203.0.113.50:4444" {
		t.Fatalf("untrusted peer modified RemoteAddr: got %q", got)
	}
	chained := httptest.NewRequest("GET", "/", nil)
	chained.RemoteAddr = "127.0.0.1:4444"
	chained.Header.Set("X-Forwarded-For", "198.51.100.88, 10.1.2.3")
	if got := capture(strict, chained); got != "198.51.100.88:0" {
		t.Fatalf("trusted hop skip: got %q, want 198.51.100.88:0", got)
	}
}

func TestPanicLogOmitsRawPath(t *testing.T) {
	var logs bytes.Buffer
	s := New(&config.Config{Title: "gopodsync", SecretKey: []byte("test secret"), DeviceSyncDefault: true}, dbtest.New(t), slog.New(slog.NewTextHandler(&logs, nil)))

	h := s.recoverPanics(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		reqinfo.SetRoute(r, "/api/2/subscriptions/{user}/{device}.json")
		panic("boom")
	}))
	r, _ := reqinfo.With(httptest.NewRequest("GET", "/api/2/subscriptions/alice__secret1234/phone.json", nil))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)

	if w.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", w.Code)
	}
	out := logs.String()
	if !strings.Contains(out, "/api/2/subscriptions/{user}/{device}.json") {
		t.Errorf("panic log missing route pattern: %s", out)
	}
	if strings.Contains(out, "secret1234") {
		t.Errorf("panic log leaked raw token path: %s", out)
	}
}
