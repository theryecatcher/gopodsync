package auth

import (
	"context"
	"crypto/sha256"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
	"sync"
	"time"
)

// Authentication methods, also used as metric labels.
const (
	MethodToken       = "token"
	MethodPassword    = "password"
	MethodAppPassword = "app_password"
	MethodSession     = "session"
)

// Error is an authentication failure with the HTTP status to reply with.
type Error struct {
	Code    int
	Message string
}

func (e *Error) Error() string { return e.Message }

func unauthorized(msg string) *Error { return &Error{Code: http.StatusUnauthorized, Message: msg} }

// Result is an authenticated request.
type Result struct {
	User          *User
	Method        string
	Session       *Session
	AppPasswordID int64
}

// Resolver authenticates API requests.
type Resolver struct {
	Users        *Users
	Sessions     *Sessions
	AppPasswords *AppPasswords
	// Limiter is keyed by client IP and username, IPLimiter by IP alone,
	// and UserLimiter globally by username.
	Limiter     *RateLimiter
	IPLimiter   *RateLimiter
	UserLimiter *RateLimiter
	// OnFailure is called for every failed attempt, for metrics.
	OnFailure func(method string)

	cache verifyCache
}

// Resolve authenticates r for a route whose path username is username.
func (rv *Resolver) Resolve(r *http.Request, username string) (*Result, error) {
	res, err := rv.resolve(r, username)
	if err != nil {
		return nil, err
	}
	if username != "" && username != "current" && username != res.User.Name && username != res.User.GPodderToken() {
		return nil, unauthorized("Invalid user")
	}
	return res, nil
}

func (rv *Resolver) resolve(r *http.Request, username string) (*Result, error) {
	ctx := r.Context()

	if i := strings.LastIndex(username, "__"); i >= 0 {
		name := username[:i]
		ip := ClientBucket(r.RemoteAddr)
		key := ip + "|" + name
		if err := rv.allow(ip, key, name); err != nil {
			return nil, err
		}
		u, err := rv.Users.ByToken(ctx, username)
		if errors.Is(err, ErrNoUser) {
			return nil, rv.fail(ip, key, name, MethodToken, unauthorized("Invalid gpodder token"))
		}
		if err != nil {
			return nil, err
		}
		return &Result{User: u, Method: MethodToken}, nil
	}

	if name, pw, ok := r.BasicAuth(); ok {
		return rv.basic(r, name, pw)
	}

	if c, err := r.Cookie(CookieName); err != nil || c.Value == "" {
		return nil, unauthorized("session cookie is required")
	}
	u, sess, err := rv.UserFromSession(r, KindWeb, KindAPI)
	if err != nil {
		return nil, err
	}
	if u == nil {
		return nil, unauthorized("Expired sessionid cookie, and no Authorization header was provided")
	}
	return &Result{User: u, Method: MethodSession, Session: sess}, nil
}

// basic checks app passwords first because clients using them send one on
// every request and the lookup is cheap, then the bcrypt password.
func (rv *Resolver) basic(r *http.Request, name, pw string) (*Result, error) {
	ctx := r.Context()
	ip := ClientBucket(r.RemoteAddr)
	key := ip + "|" + name
	if err := rv.allow(ip, key, name); err != nil {
		return nil, err
	}

	u, err := rv.Users.ByName(ctx, name)
	if errors.Is(err, ErrNoUser) {
		// Spend the same time as a wrong password so names cannot be probed.
		if _, err := verifyPasswordCtx(ctx, dummyHash, pw); err != nil {
			return nil, err
		}
		return nil, rv.fail(ip, key, name, MethodPassword, unauthorized("Invalid username/password"))
	}
	if err != nil {
		return nil, err
	}

	if rv.AppPasswords != nil {
		id, ok, err := rv.AppPasswords.VerifyID(ctx, u.ID, pw)
		if err != nil {
			return nil, err
		}
		if ok {
			return &Result{User: u, Method: MethodAppPassword, AppPasswordID: id}, nil
		}
	}
	ok, err := rv.cache.verify(ctx, u.Password, pw)
	if err != nil {
		return nil, err
	}
	if ok {
		return &Result{User: u, Method: MethodPassword}, nil
	}
	return nil, rv.fail(ip, key, name, MethodPassword, unauthorized("Invalid username/password"))
}

// Password checks a login form. It shares the rate limits of the API but
// accepts only the account password, never an app password.
func (rv *Resolver) Password(r *http.Request, name, pw string) (*User, error) {
	ctx := r.Context()
	ip := ClientBucket(r.RemoteAddr)
	key := ip + "|" + name
	if err := rv.allow(ip, key, name); err != nil {
		return nil, err
	}
	u, err := rv.Users.ByName(ctx, name)
	if errors.Is(err, ErrNoUser) {
		if _, err := verifyPasswordCtx(ctx, dummyHash, pw); err != nil {
			return nil, err
		}
		return nil, rv.fail(ip, key, name, MethodPassword, unauthorized("Invalid username or password"))
	}
	if err != nil {
		return nil, err
	}
	ok, err := verifyPasswordCtx(ctx, u.Password, pw)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, rv.fail(ip, key, name, MethodPassword, unauthorized("Invalid username or password"))
	}
	return u, nil
}

// UserFromSession returns the user of a live session cookie of one of kinds, or nil.
func (rv *Resolver) UserFromSession(r *http.Request, kinds ...string) (*User, *Session, error) {
	c, err := r.Cookie(CookieName)
	if errors.Is(err, http.ErrNoCookie) || (err == nil && c.Value == "") {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	sess, err := rv.Sessions.Get(r.Context(), c.Value)
	if errors.Is(err, ErrNoSession) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !slices.Contains(kinds, sess.Kind) || sess.UserID == 0 {
		return nil, nil, nil
	}
	u, err := rv.Users.ByID(r.Context(), sess.UserID)
	if errors.Is(err, ErrNoUser) {
		return nil, nil, nil
	}
	return u, sess, err
}

func (rv *Resolver) allow(ip, key, name string) error {
	if (rv.Limiter != nil && !rv.Limiter.Allow(key)) ||
		(rv.IPLimiter != nil && !rv.IPLimiter.Allow(ip)) ||
		(rv.UserLimiter != nil && name != "" && !rv.UserLimiter.Allow(name)) {
		return &Error{Code: http.StatusTooManyRequests, Message: "Too many failed login attempts, try again later"}
	}
	return nil
}

func (rv *Resolver) fail(ip, key, name, method string, err *Error) error {
	if rv.Limiter != nil {
		rv.Limiter.Fail(key)
	}
	if rv.IPLimiter != nil {
		rv.IPLimiter.Fail(ip)
	}
	if rv.UserLimiter != nil && name != "" {
		rv.UserLimiter.Fail(name)
	}
	if rv.OnFailure != nil {
		rv.OnFailure(method)
	}
	return err
}

// ClientBucket normalizes remoteAddr into a rate limit key. IPv4 addresses keep
// their full address; IPv6 addresses are masked to /64 so host identifier
// rotation within a standard allocation cannot bypass per IP limits.
func ClientBucket(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	addr = addr.Unmap()
	if addr.Is6() {
		return netip.PrefixFrom(addr, 64).Masked().String()
	}
	return addr.String()
}

// dummyHash is a bcrypt hash of a random string, verified for unknown users.
var dummyHash, _ = HashPassword(RandomHex(16))

// verifyCache remembers successful bcrypt checks for a while. Clients send
// Basic credentials on every request and bcrypt costs tens of milliseconds.
// Keys include the stored hash, so a password change invalidates them.
type verifyCache struct {
	mu      sync.Mutex
	entries map[[32]byte]time.Time
}

const verifyCacheTTL = 10 * time.Minute

func (c *verifyCache) verify(ctx context.Context, hash, pw string) (bool, error) {
	key := sha256.Sum256([]byte(hash + "\x00" + pw))
	now := time.Now()

	c.mu.Lock()
	exp, ok := c.entries[key]
	c.mu.Unlock()
	if ok && now.Before(exp) {
		return true, nil
	}
	ok, err := verifyPasswordCtx(ctx, hash, pw)
	if err != nil || !ok {
		return false, err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil || len(c.entries) >= 1000 {
		c.entries = map[[32]byte]time.Time{}
	}
	c.entries[key] = now.Add(verifyCacheTTL)
	return true, nil
}
