package feed

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestFetchRefusesPrivate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("<rss/>"))
	}))
	defer srv.Close()

	if _, err := NewFetcher(false).Fetch(context.Background(), srv.URL, "", ""); !errors.Is(err, ErrPrivateAddress) {
		t.Fatalf("loopback fetch: %v", err)
	}
	if _, err := NewFetcher(true).Fetch(context.Background(), srv.URL, "", ""); err != nil {
		t.Fatalf("allowed private fetch: %v", err)
	}
}

func TestIsPublic(t *testing.T) {
	for addr, want := range map[string]bool{
		"93.184.216.34": true, "2606:2800:220:1::1": true,
		"127.0.0.1": false, "10.1.2.3": false, "192.168.1.1": false, "172.16.0.1": false,
		"169.254.169.254": false, "100.64.0.1": false, "0.0.0.0": false, "::1": false,
		"fe80::1": false, "fd00::1": false, "::ffff:127.0.0.1": false, "224.0.0.1": false,
		"198.18.0.1": false, "240.0.0.1": false, "192.0.0.8": false,
		"64:ff9b::a00:1": false, "64:ff9b::5db8:d822": true, "64:ff9b:1::1": false,
		"2002:a00:1::1": false, "2002:5db8:d822::1": true, "2001:0:4136:e378::1": false,
	} {
		if got := isPublic(netip.MustParseAddr(addr)); got != want {
			t.Errorf("%s: %v, want %v", addr, got, want)
		}
	}
}

func TestFetchConditionalAndLimits(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/feed":
			if r.Header.Get("If-None-Match") == `"v1"` {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"v1"`)
			w.Write([]byte("<rss/>"))
		case "/big":
			w.Write([]byte(strings.Repeat("x", 2048)))
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	f := NewFetcher(true)
	ctx := context.Background()

	res, err := f.Fetch(ctx, srv.URL+"/feed", "", "")
	if err != nil || res.ETag != `"v1"` || res.NotModified {
		t.Fatalf("first fetch %+v %v", res, err)
	}
	res, err = f.Fetch(ctx, srv.URL+"/feed", res.ETag, "")
	if err != nil || !res.NotModified || res.ETag != `"v1"` {
		t.Fatalf("conditional fetch %+v %v", res, err)
	}

	f.maxBody = 1024
	if _, err := f.Fetch(ctx, srv.URL+"/big", "", ""); !errors.Is(err, ErrTooLarge) {
		t.Errorf("big body: %v", err)
	}
	if _, err := f.Fetch(ctx, srv.URL+"/loop", "", ""); err == nil {
		t.Error("redirect loop accepted")
	}
	if _, err := f.Fetch(ctx, srv.URL+"/missing", "", ""); err == nil {
		t.Error("404 accepted")
	}
}
