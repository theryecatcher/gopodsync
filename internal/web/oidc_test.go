package web

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/go-jose/go-jose/v4"

	"github.com/theryecatcher/gopodsync/internal/config"
)

// fakeIDP is a minimal OpenID Connect provider. Tests play the browser:
// authorize turns the redirect to the provider into the callback URL.
type fakeIDP struct {
	t     *testing.T
	srv   *httptest.Server
	key   *rsa.PrivateKey
	nonce string // overrides the nonce in ID tokens when set

	mu    sync.Mutex
	codes map[string]authRequest
}

type authRequest struct{ sub, username, nonce, challenge string }

func newFakeIDP(t *testing.T) *fakeIDP {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	p := &fakeIDP{t: t, key: key, codes: map[string]authRequest{}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                p.srv.URL,
			"authorization_endpoint":                p.srv.URL + "/authorize",
			"token_endpoint":                        p.srv.URL + "/token",
			"jwks_uri":                              p.srv.URL + "/jwks",
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("GET /jwks", func(w http.ResponseWriter, _ *http.Request) {
		json.NewEncoder(w).Encode(jose.JSONWebKeySet{Keys: []jose.JSONWebKey{{Key: &key.PublicKey, KeyID: "k", Algorithm: "RS256", Use: "sig"}}})
	})
	mux.HandleFunc("POST /token", p.token)
	p.srv = httptest.NewServer(mux)
	t.Cleanup(p.srv.Close)
	return p
}

func (p *fakeIDP) authorize(location, sub, username string) string {
	p.t.Helper()
	u, err := url.Parse(location)
	if err != nil || !strings.HasPrefix(location, p.srv.URL+"/authorize") {
		p.t.Fatalf("not sent to the provider: %q", location)
	}
	q := u.Query()
	if q.Get("code_challenge_method") != "S256" || q.Get("nonce") == "" {
		p.t.Fatalf("no PKCE or nonce: %s", location)
	}
	code := strings.Repeat(sub, 4) + q.Get("state")[:8]
	p.mu.Lock()
	p.codes[code] = authRequest{sub, username, q.Get("nonce"), q.Get("code_challenge")}
	p.mu.Unlock()
	return q.Get("redirect_uri") + "?" + url.Values{"code": {code}, "state": {q.Get("state")}}.Encode()
}

func (p *fakeIDP) token(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	req, ok := p.codes[r.PostFormValue("code")]
	delete(p.codes, r.PostFormValue("code"))
	p.mu.Unlock()
	sum := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
	if !ok || base64.RawURLEncoding.EncodeToString(sum[:]) != req.challenge {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		io.WriteString(w, `{"error":"invalid_grant"}`)
		return
	}
	nonce := req.nonce
	if p.nonce != "" {
		nonce = p.nonce
	}
	claims, _ := json.Marshal(map[string]any{
		"iss": p.srv.URL, "sub": req.sub, "aud": "gopodsync", "nonce": nonce,
		"iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix(),
		"preferred_username": req.username,
	})
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: p.key}, (&jose.SignerOptions{}).WithType("JWT").WithHeader("kid", "k"))
	if err != nil {
		p.t.Error(err)
		return
	}
	sig, _ := signer.Sign(claims)
	idToken, _ := sig.CompactSerialize()
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"access_token": "at", "token_type": "Bearer", "expires_in": 3600, "id_token": idToken})
}

func newOIDCServer(t *testing.T, disablePasswords bool) (*Server, *fakeIDP) {
	idp := newFakeIDP(t)
	return newTestServer(t, &config.Config{
		Title: "gopodsync", SecretKey: []byte("test secret"), DeviceSyncDefault: true, EnableSubscriptions: true,
		OIDCIssuer: idp.srv.URL, OIDCClientID: "gopodsync", OIDCClientSecret: "secret", OIDCName: "Example",
		OIDCAllowSignup: true, DisablePasswordLogin: disablePasswords,
	}), idp
}

// start opens path and returns where the server redirected the browser.
func (b *browser) start(path string) string {
	b.t.Helper()
	resp, err := b.http.Get(b.srv.URL + path)
	if err != nil {
		b.t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusFound {
		b.t.Fatalf("%s: %d", path, resp.StatusCode)
	}
	return resp.Header.Get("Location")
}

// callback opens the callback URL and follows the redirect back into the UI.
func (b *browser) callback(u string) (int, string) {
	b.t.Helper()
	resp, err := b.http.Get(u)
	if err != nil {
		b.t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode == http.StatusSeeOther {
		return b.get(resp.Header.Get("Location"))
	}
	b.last = string(body)
	return resp.StatusCode, b.last
}

func TestOIDCSignUpAndSignIn(t *testing.T) {
	s, idp := newOIDCServer(t, false)
	s.auth.Users.Create(t.Context(), "alice", "longenough")
	b := newBrowser(t, s)
	if _, page := b.get("/login"); !strings.Contains(page, "Sign in with Example") {
		t.Fatal("no sign in button")
	}

	cb := idp.authorize(b.start("/oidc/login"), "s1", "alice@example.org")
	if _, page := b.callback(cb); !strings.Contains(page, "Logged in as alice-2") {
		t.Fatalf("local alice taken over or not signed up: %s", page)
	}
	if code, _ := b.callback(cb); code != http.StatusBadRequest {
		t.Errorf("callback replayed: %d", code)
	}

	// Two tabs: the first flow still completes after a second one started.
	tab1 := idp.authorize(b.start("/oidc/login?token=x"), "s1", "alice")
	b.start("/oidc/login?token=y")
	if code, _ := b.callback(tab1); code != http.StatusOK {
		t.Errorf("parallel sign in broke the first flow: %d", code)
	}

	b2 := newBrowser(t, s)
	if _, page := b2.callback(idp.authorize(b2.start("/oidc/login"), "s1", "renamed")); !strings.Contains(page, "Logged in as alice-2") {
		t.Fatalf("second sign in: %s", page)
	}
	if n, _ := s.auth.Users.Count(t.Context()); n != 2 {
		t.Errorf("%d users", n)
	}

	req, _ := http.NewRequest("GET", b.srv.URL+"/api/2/devices/alice-2.json", nil)
	req.SetBasicAuth("alice-2", "")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("empty password accepted for a provider account: %d", resp.StatusCode)
	}
}

func TestOIDCRejectsForgedCallbacks(t *testing.T) {
	s, idp := newOIDCServer(t, false)
	victim, attacker := newBrowser(t, s), newBrowser(t, s)

	// A code issued to the attacker's flow, delivered into the victim's.
	stolen, _ := url.Parse(idp.authorize(attacker.start("/oidc/login"), "s9", "mallory"))
	own, _ := url.Parse(idp.authorize(victim.start("/oidc/login"), "s1", "alice"))
	q := own.Query()
	q.Set("code", stolen.Query().Get("code"))
	own.RawQuery = q.Encode()
	if code, _ := victim.callback(own.String()); code != http.StatusForbidden {
		t.Errorf("injected code accepted: %d", code)
	}

	wrongState, _ := url.Parse(idp.authorize(victim.start("/oidc/login"), "s1", "alice"))
	q = wrongState.Query()
	q.Set("state", "0123456789abcdef0123456789abcdef")
	wrongState.RawQuery = q.Encode()
	if code, _ := victim.callback(wrongState.String()); code != http.StatusBadRequest {
		t.Errorf("wrong state accepted: %d", code)
	}

	idp.nonce = "replayed"
	if code, _ := victim.callback(idp.authorize(victim.start("/oidc/login"), "s1", "alice")); code != http.StatusForbidden {
		t.Errorf("wrong nonce accepted: %d", code)
	}
	if n, _ := s.auth.Users.Count(t.Context()); n != 0 {
		t.Errorf("%d users created by forged callbacks", n)
	}
}

func TestOIDCLoginFlowAndLinking(t *testing.T) {
	s, idp := newOIDCServer(t, false)

	resp, _ := http.Post(newBrowser(t, s).srv.URL+"/index.php/login/v2", "", nil)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	token := regexp.MustCompile(`login\?token=([0-9a-f]+)`).FindStringSubmatch(string(body))[1]
	app := newBrowser(t, s)
	if _, page := app.callback(idp.authorize(app.start("/oidc/login?token="+token), "s2", "carol")); !strings.Contains(page, "Allow") {
		t.Fatalf("login flow lost after provider sign in: %s", page)
	}
	app.get("/devices")
	if code, _ := app.post("/devices", url.Values{"do": {"unlink"}}); code != 200 || !strings.Contains(app.last, "only way in") {
		t.Errorf("passwordless account unlinked: %s", app.last)
	}

	b := loggedIn(t, s)
	b.get("/devices")
	link := regexp.MustCompile(`href="(/oidc/link\?token=[0-9]+\.[0-9a-f]+)"`).FindStringSubmatch(b.last)
	if link == nil {
		t.Fatalf("no link button: %s", b.last)
	}
	if m := regexp.MustCompile(`name="csrf" value="([0-9a-f]+)"`).FindStringSubmatch(b.last); m != nil && strings.Contains(link[1], m[1]) {
		t.Errorf("link URL exposed session CSRF token: %s", link[1])
	}
	if code, _ := b.get("/oidc/link?token=forged"); code != http.StatusForbidden {
		t.Errorf("link without valid token: %d", code)
	}
	if _, page := b.callback(idp.authorize(b.start(link[1]), "s2", "alice")); !strings.Contains(page, "already linked") {
		t.Errorf("carol's identity linked to alice: %s", page)
	}
	if _, page := b.callback(idp.authorize(b.start(link[1]), "s1", "alice")); !strings.Contains(page, "is linked") {
		t.Fatalf("link: %s", page)
	}
	if _, page := b.callback(idp.authorize(b.start(link[1]), "s3", "alice")); !strings.Contains(page, "first") {
		t.Errorf("linked identity swapped: %s", page)
	}

	other := newBrowser(t, s)
	if _, page := other.callback(idp.authorize(other.start("/oidc/login"), "s1", "someone")); !strings.Contains(page, "Logged in as alice") {
		t.Errorf("linked identity did not sign in as alice: %s", page)
	}
}

func TestDisablePasswordLogin(t *testing.T) {
	s, _ := newOIDCServer(t, true)
	s.auth.Users.Create(t.Context(), "alice", "longenough")
	b := newBrowser(t, s)
	if _, page := b.get("/login"); strings.Contains(page, `name="password"`) || !strings.Contains(page, "Sign in with Example") {
		t.Errorf("login page: %s", page)
	}
	if code, _ := b.post("/login", url.Values{"login": {"alice"}, "password": {"longenough"}}); code != http.StatusForbidden {
		t.Errorf("password login: %d", code)
	}
	if code, _ := b.get("/register"); code != http.StatusForbidden {
		t.Errorf("register: %d", code)
	}
}

func TestOIDCAllowSignupFalseBlocksUnknownUsers(t *testing.T) {
	s, idp := newOIDCServer(t, false)
	s.cfg.OIDCAllowSignup = false

	b := newBrowser(t, s)
	if code, _ := b.callback(idp.authorize(b.start("/oidc/login"), "stranger-sub", "stranger")); code != http.StatusForbidden {
		t.Fatalf("unlinked user allowed when OIDC_ALLOW_SIGNUP=false: %d", code)
	}
	if n, _ := s.auth.Users.Count(t.Context()); n != 0 {
		t.Fatalf("expected 0 users created, got %d", n)
	}

	// Empty subject must also be rejected.
	s.cfg.OIDCAllowSignup = true
	if code, _ := b.callback(idp.authorize(b.start("/oidc/login"), "", "empty")); code != http.StatusForbidden {
		t.Fatalf("empty subject accepted: %d", code)
	}
}
