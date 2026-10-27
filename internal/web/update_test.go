package web

import (
	"context"
	"net/url"
	"strings"
	"testing"

	"github.com/theryecatcher/gopodsync/internal/feed"
)

type fakeRunner struct{ runs chan struct{} }

func (f *fakeRunner) RunAll(context.Context) (int, error) { f.runs <- struct{}{}; return 0, nil }
func (f *fakeRunner) Status() feed.Status                 { return feed.Status{Total: 3, Done: 1, Current: []string{}} }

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
}
