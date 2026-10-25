package web

import (
	"context"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

func TestDevicesPage(t *testing.T) {
	s := newTestServer(t, nil)
	b := loggedIn(t, s)
	ctx := context.Background()
	u, _ := s.auth.Users.ByName(ctx, "alice")
	s.subs.EnsureDevice(ctx, u.ID, "phone")
	s.subs.EnsureDevice(ctx, u.ID, "laptop")

	b.get("/devices")
	b.post("/devices", url.Values{"do": {"sync"}, "device": {"phone"}})
	if strings.Count(b.last, "Stop sync") != 2 {
		t.Fatalf("sync with all: %s", b.last)
	}
	b.post("/devices", url.Values{"do": {"unsync"}, "device": {"laptop"}})
	if strings.Count(b.last, "Stop sync") != 1 {
		t.Fatalf("stop sync: %s", b.last)
	}
	b.post("/devices", url.Values{"do": {"rename"}, "device": {"phone"}, "caption": {"Pixel <8>"}})
	if !strings.Contains(b.last, `value="Pixel &lt;8&gt;"`) {
		t.Fatalf("rename: %s", b.last)
	}

	b.post("/devices", url.Values{"do": {"create_password"}, "name": {"Kasts"}})
	pw := regexp.MustCompile(`id="new-password" value="([a-z2-7]{52})"`).FindStringSubmatch(b.last)
	if pw == nil {
		t.Fatalf("new password not shown: %s", b.last)
	}
	if ok, _ := s.auth.AppPasswords.Verify(ctx, u.ID, pw[1]); !ok {
		t.Fatal("shown password does not verify")
	}
	b.get("/devices")
	if strings.Contains(b.last, pw[1]) {
		t.Fatal("password shown again")
	}
	id := regexp.MustCompile(`name="id" value="(\d+)"`).FindStringSubmatch(b.last)[1]
	b.post("/devices", url.Values{"do": {"revoke_password"}, "id": {id}})
	if ok, _ := s.auth.AppPasswords.Verify(ctx, u.ID, pw[1]); ok {
		t.Fatal("revoked password still verifies")
	}

	b.post("/devices", url.Values{"do": {"delete"}, "device": {"laptop"}})
	if strings.Contains(b.last, "<code>laptop</code>") {
		t.Fatal("device not deleted")
	}
}
