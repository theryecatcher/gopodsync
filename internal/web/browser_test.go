package web

import (
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// browser drives the web UI with a cookie jar, echoing CSRF tokens like a real form.
type browser struct {
	t    *testing.T
	srv  *httptest.Server
	http *http.Client
	last string
}

func newBrowser(t *testing.T, s *Server) *browser {
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	jar, _ := cookiejar.New(nil)
	return &browser{t: t, srv: srv, http: &http.Client{
		Jar:           jar,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (b *browser) get(path string) (int, string) {
	b.t.Helper()
	resp, err := b.http.Get(b.srv.URL + path)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	b.last = string(body)
	return resp.StatusCode, b.last
}

var csrfField = regexp.MustCompile(`name="csrf" value="([0-9a-f]+)"`)

// post submits a form, taking the CSRF token from the last page.
func (b *browser) post(path string, form url.Values) (int, string) {
	b.t.Helper()
	if m := csrfField.FindStringSubmatch(b.last); m != nil && form.Get("csrf") == "" {
		form.Set("csrf", m[1])
	}
	resp, err := b.http.PostForm(b.srv.URL+path, form)
	if err != nil {
		b.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	b.last = string(body)
	if resp.StatusCode == http.StatusSeeOther {
		return b.get(resp.Header.Get("Location"))
	}
	return resp.StatusCode, b.last
}

var captchaDigits = regexp.MustCompile(`<i>(\d)</i>`)
var captchaCheck = regexp.MustCompile(`name="cc" value="([^"]+)"`)

func solveCaptcha(page string) (string, string) {
	var answer strings.Builder
	for _, m := range captchaDigits.FindAllStringSubmatch(page, -1) {
		answer.WriteString(m[1])
	}
	return answer.String(), captchaCheck.FindStringSubmatch(page)[1]
}

func TestRegisterLoginHome(t *testing.T) {
	s := newTestServer(t, nil)
	b := newBrowser(t, s)

	if _, page := b.get("/"); !strings.Contains(page, `href="/register"`) {
		t.Fatal("register link missing with zero users")
	}
	b.get("/register")
	answer, check := solveCaptcha(b.last)
	if code, _ := b.post("/register", url.Values{"login": {"alice"}, "password": {"longenough"}, "captcha": {"0000"}, "cc": {check}}); code != 400 && answer != "0000" {
		t.Fatalf("wrong captcha accepted: %d", code)
	}
	answer, check = solveCaptcha(b.last)
	code, page := b.post("/register", url.Values{"login": {"alice"}, "password": {"longenough"}, "captcha": {answer}, "cc": {check}})
	if code != 200 || !strings.Contains(page, "Logged in as alice") {
		t.Fatalf("after register %d: %s", code, page)
	}

	b.post("/", url.Values{"token": {"enable"}})
	if !regexp.MustCompile(`<code>alice__[0-9a-f]{10}</code>`).MatchString(b.last) {
		t.Fatalf("token not shown: %s", b.last)
	}

	b.post("/logout", url.Values{})
	if _, page := b.get("/"); strings.Contains(page, "Logged in") || strings.Contains(page, `href="/register"`) {
		t.Fatalf("after logout, or registration still open: %s", page)
	}
	b.get("/login")
	if code, _ := b.post("/login", url.Values{"login": {"alice"}, "password": {"wrong"}}); code != 401 {
		t.Fatalf("wrong password: %d", code)
	}
	if _, page := b.post("/login", url.Values{"login": {"alice"}, "password": {"longenough"}}); !strings.Contains(page, "Logged in as alice") {
		t.Fatalf("login failed: %s", page)
	}
}

func TestLoginFlowNeedsConsent(t *testing.T) {
	s := newTestServer(t, nil)
	s.auth.Users.Create(t.Context(), "alice", "longenough")
	b := newBrowser(t, s)
	b.get("/login")
	b.post("/login", url.Values{"login": {"alice"}, "password": {"longenough"}})

	// An app starts the NextCloud flow and the logged in user opens the link.
	resp, _ := http.Post(b.srv.URL+"/index.php/login/v2", "", nil)
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	pollToken := regexp.MustCompile(`"token": "([0-9a-f]+)"`).FindStringSubmatch(string(body))[1]
	loginToken := regexp.MustCompile(`login\?token=([0-9a-f]+)`).FindStringSubmatch(string(body))[1]
	if pollToken == loginToken {
		t.Fatalf("login and poll tokens must differ")
	}

	_, page := b.get("/login?token=" + loginToken)
	if !strings.Contains(page, "Allow") {
		t.Fatalf("no consent step: %s", page)
	}
	if code, _ := b.post("/login", url.Values{"token": {loginToken}}); code != 200 {
		t.Fatal(code)
	}
	if poll := pollStatus(t, b.srv.URL, pollToken); poll != 404 {
		t.Fatalf("flow completed without consent: %d", poll)
	}
	b.get("/login?token=" + loginToken)
	if _, page := b.post("/login", url.Values{"token": {loginToken}, "allow": {"1"}}); !strings.Contains(page, "now connected") {
		t.Fatalf("allow: %s", page)
	}
	if poll := pollStatus(t, b.srv.URL, loginToken); poll != 404 {
		t.Fatalf("poll with browser login token succeeded: %d", poll)
	}
	if poll := pollStatus(t, b.srv.URL, pollToken); poll != 200 {
		t.Fatalf("poll after allow: %d", poll)
	}

	// Logged out, the password form must still lead to the consent step.
	resp, _ = http.Post(b.srv.URL+"/index.php/login/v2", "", nil)
	body, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	pollToken = regexp.MustCompile(`"token": "([0-9a-f]+)"`).FindStringSubmatch(string(body))[1]
	loginToken = regexp.MustCompile(`login\?token=([0-9a-f]+)`).FindStringSubmatch(string(body))[1]
	b.get("/")
	b.post("/logout", url.Values{})
	b.get("/login?token=" + loginToken)
	if _, page := b.post("/login", url.Values{"login": {"alice"}, "password": {"longenough"}, "token": {loginToken}}); !strings.Contains(page, "Allow") {
		t.Fatalf("no consent after password login: %s", page)
	}
	if poll := pollStatus(t, b.srv.URL, pollToken); poll != 404 {
		t.Fatalf("logged out flow completed without consent: %d", poll)
	}
}

func pollStatus(t *testing.T, base, token string) int {
	t.Helper()
	resp, err := http.PostForm(base+"/index.php/login/v2/poll", url.Values{"token": {token}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// loggedIn returns a browser logged in as a fresh user alice.
func loggedIn(t *testing.T, s *Server) *browser {
	t.Helper()
	if _, err := s.auth.Users.Create(t.Context(), "alice", "longenough"); err != nil {
		t.Fatal(err)
	}
	b := newBrowser(t, s)
	b.get("/login")
	if _, page := b.post("/login", url.Values{"login": {"alice"}, "password": {"longenough"}}); !strings.Contains(page, "Logged in as alice") {
		t.Fatalf("login: %s", page)
	}
	return b
}

func TestCaptcha(t *testing.T) {
	s := newTestServer(t, nil)
	now := time.Unix(1_800_000_000, 0)
	digits, check := s.newCaptcha(now)
	var answer strings.Builder
	for _, d := range digits {
		answer.WriteString(strconv.Itoa(d.Digit))
	}
	exp, mac, _ := strings.Cut(check, ".")
	for name, c := range map[string]struct {
		answer, check string
		at            time.Time
	}{
		"expired":         {answer.String(), check, now.Add(captchaTTL + time.Second)},
		"forged mac":      {answer.String(), exp + "." + strings.Repeat("0", len(mac)), now},
		"tampered expiry": {answer.String(), "9999999999." + mac, now},
		"wrong answer":    {"x" + answer.String(), check, now},
	} {
		if s.checkCaptcha(c.answer, c.check, c.at) {
			t.Errorf("%s accepted", name)
		}
	}
	if !s.checkCaptcha(" "+answer.String()+" ", check, now) {
		t.Fatal("valid captcha rejected")
	}
	if s.checkCaptcha(answer.String(), check, now) {
		t.Error("captcha accepted twice")
	}
}
