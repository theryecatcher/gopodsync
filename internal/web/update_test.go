package web

import (
	"net/url"
	"strings"
	"testing"

	"github.com/theryecatcher/gopodsync/internal/feed"
)

type fakeRunner struct{ runs chan struct{} }

func (f *fakeRunner) Trigger()            { f.runs <- struct{}{} }
func (f *fakeRunner) Status() feed.Status { return feed.Status{Total: 3, Done: 1} }

func TestUpdatePage(t *testing.T) {
	s := newTestServer(t, nil)
	runner := &fakeRunner{runs: make(chan struct{}, 1)}
	s.SetFeedRunner(runner)
	b := loggedIn(t, s)

	b.get("/update")
	b.post("/update/run", url.Values{})
	<-runner.runs
	if _, body := b.get("/update/status"); !strings.Contains(body, `"total": 3`) {
		t.Errorf("status %s", body)
	}

	s.cfg.DisableUserMetadataUpdate = true
	if code, _ := b.get("/update"); code != 403 {
		t.Errorf("disabled update page: %d", code)
	}
	if code, _ := b.get("/update/status"); code != 403 {
		t.Errorf("disabled status: %d", code)
	}
	b.get("/subscriptions")
	if code, _ := b.post("/update/run", url.Values{}); code != 403 || len(runner.runs) != 0 {
		t.Errorf("disabled run: %d", code)
	}

	// Non-admin user cannot trigger or inspect global feed updates.
	s.cfg.DisableUserMetadataUpdate = false
	if _, err := s.auth.Users.Create(t.Context(), "bob", "longenough"); err != nil {
		t.Fatal(err)
	}
	bob := newBrowser(t, s)
	bob.get("/login")
	bob.post("/login", url.Values{"login": {"bob"}, "password": {"longenough"}})
	if code, _ := bob.get("/update"); code != 403 {
		t.Errorf("non-admin /update: %d, want 403", code)
	}
	if code, _ := bob.get("/update/status"); code != 403 {
		t.Errorf("non-admin /update/status: %d, want 403", code)
	}
	bob.get("/subscriptions")
	if strings.Contains(bob.last, "Update all feeds") {
		t.Errorf("non-admin saw Update all feeds button")
	}
	if code, _ := bob.post("/update/run", url.Values{}); code != 403 || len(runner.runs) != 0 {
		t.Errorf("non-admin /update/run: %d", code)
	}
}
