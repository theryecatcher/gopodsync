package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/theryecatcher/gopodsync/internal/config"
	"github.com/theryecatcher/gopodsync/internal/db/dbtest"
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
