// Package feed fetches, parses and stores podcast feeds.
package feed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"syscall"
	"time"

	"github.com/theryecatcher/gopodsync/internal/buildinfo"
)

// ErrPrivateAddress is returned when a feed resolves to a non public address.
var ErrPrivateAddress = errors.New("feed address is not public")

// ErrTooLarge is returned when a feed body exceeds the size limit.
var ErrTooLarge = errors.New("feed body too large")

// ErrTooManyRedirects is returned when a feed exceeds the redirect limit.
var ErrTooManyRedirects = errors.New("too many redirects")

// HTTPStatusError is returned when a feed host answers with a non-200 status.
type HTTPStatusError struct {
	Code int
}

func (e HTTPStatusError) Error() string {
	return fmt.Sprintf("HTTP %d", e.Code)
}

// Result is the outcome of one fetch.
type Result struct {
	NotModified  bool
	Body         []byte
	ETag         string
	LastModified string
}

// Fetcher downloads feeds with conditional GET and SSRF protection.
type Fetcher struct {
	client  *http.Client
	maxBody int64
}

// NewFetcher returns a Fetcher. Unless allowPrivate is set, connections to
// loopback, private, link local and multicast addresses are refused after DNS
// resolution, so redirects and rebinding cannot reach them either.
func NewFetcher(allowPrivate bool) *Fetcher {
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	if !allowPrivate {
		dialer.Control = func(_, address string, _ syscall.RawConn) error {
			ap, err := netip.ParseAddrPort(address)
			if err != nil || !isPublic(ap.Addr()) {
				return ErrPrivateAddress
			}
			return nil
		}
	}
	transport := &http.Transport{
		DialContext:           dialer.DialContext,
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 10 * time.Second,
		MaxIdleConnsPerHost:   2,
		IdleConnTimeout:       30 * time.Second,
	}
	return &Fetcher{
		client: &http.Client{
			Transport: transport,
			Timeout:   10 * time.Second,
			CheckRedirect: func(_ *http.Request, via []*http.Request) error {
				if len(via) > 5 {
					return ErrTooManyRedirects
				}
				return nil
			},
		},
		maxBody: 50 << 20,
	}
}

// SetMaxBody overrides the maximum accepted feed response size in bytes.
func (f *Fetcher) SetMaxBody(n int64) {
	if n > 0 {
		f.maxBody = n
	}
}

// blocked lists special purpose ranges that IsGlobalUnicast accepts.
var blocked = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("2001::/32"),     // Teredo
	netip.MustParsePrefix("2001:db8::/32"), // documentation
}

// Prefixes that embed an IPv4 address which must be public too.
var (
	nat64      = netip.MustParsePrefix("64:ff9b::/96")
	nat64Local = netip.MustParsePrefix("64:ff9b:1::/48")
	sixToFour  = netip.MustParsePrefix("2002::/16")
)

func isPublic(a netip.Addr) bool {
	a = a.Unmap()
	if !a.IsGlobalUnicast() || a.IsPrivate() {
		return false
	}
	for _, p := range blocked {
		if p.Contains(a) {
			return false
		}
	}
	b := a.As16()
	switch {
	case nat64Local.Contains(a):
		return false
	case nat64.Contains(a):
		return isPublic(netip.AddrFrom4([4]byte(b[12:16])))
	case sixToFour.Contains(a):
		return isPublic(netip.AddrFrom4([4]byte(b[2:6])))
	}
	return true
}

// Fetch downloads url, sending the validators from a previous fetch.
func (f *Fetcher) Fetch(ctx context.Context, url, etag, lastModified string) (*Result, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "gopodsync/"+buildinfo.Version)
	req.Header.Set("Accept", "application/rss+xml, application/atom+xml, application/xml;q=0.9, */*;q=0.8")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if lastModified != "" {
		req.Header.Set("If-Modified-Since", lastModified)
	}

	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		return &Result{NotModified: true, ETag: etag, LastModified: lastModified}, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, HTTPStatusError{Code: resp.StatusCode}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, f.maxBody+1))
	if err != nil {
		return nil, err
	}
	if int64(len(body)) > f.maxBody {
		return nil, ErrTooLarge
	}
	return &Result{
		Body:         body,
		ETag:         resp.Header.Get("ETag"),
		LastModified: resp.Header.Get("Last-Modified"),
	}, nil
}
