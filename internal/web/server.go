// Package web assembles the HTTP handler: API, web pages, static files and middleware.
package web

import (
	"embed"
	"errors"
	"html/template"
	"log/slog"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/theryecatcher/gopodsync/internal/api"
	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/config"
	"github.com/theryecatcher/gopodsync/internal/db"
	"github.com/theryecatcher/gopodsync/internal/oidc"
	"github.com/theryecatcher/gopodsync/internal/reqinfo"
	"github.com/theryecatcher/gopodsync/internal/subs"
)

//go:embed static
var staticFS embed.FS

// Server is the root HTTP handler.
type Server struct {
	cfg    *config.Config
	db     *db.DB
	log    *slog.Logger
	api    *api.API
	auth   *auth.Resolver
	subs   *subs.Store
	feeds  FeedQueue
	runner FeedRunner
	obs    HTTPObserver

	oidc       *oidc.Provider
	identities *auth.Identities

	registrations *auth.RateLimiter
	captchaMu     sync.Mutex
	usedCaptchas  map[string]int64
	mux           *http.ServeMux
	base          string
	pages         map[string]*template.Template
	web           http.Handler
	handler       http.Handler
}

// New builds the handler tree.
func New(cfg *config.Config, d *db.DB, log *slog.Logger) *Server {
	rv := &auth.Resolver{
		Users:        auth.NewUsers(d),
		Sessions:     auth.NewSessions(d),
		AppPasswords: auth.NewAppPasswords(d),
		Limiter:      auth.NewRateLimiter(10, time.Minute),
		IPLimiter:    auth.NewRateLimiter(50, time.Minute),
		UserLimiter:  auth.NewRateLimiter(100, 10*time.Minute),
	}
	s := &Server{
		cfg: cfg, db: d, log: log, api: api.New(cfg, d, log, rv), auth: rv,
		subs: subs.NewStore(d, cfg.DeviceSyncDefault), feeds: noQueue{}, registrations: auth.NewRateLimiter(5, time.Hour),
		mux: http.NewServeMux(), base: cfg.BasePath(), identities: auth.NewIdentities(d),
	}
	if cfg.OIDC() {
		s.oidc = oidc.New(cfg.OIDCIssuer, cfg.OIDCClientID, cfg.OIDCClientSecret)
	}
	pages, err := parseTemplates()
	if err != nil {
		panic(err) // embedded templates; only a broken build gets here
	}
	s.pages = pages
	s.routes()
	s.web = s.withSession(s.checkCSRF(s.mux))

	h := s.recoverPanics(http.HandlerFunc(s.root))
	h = securityHeaders(h)
	if cfg.TrustProxy {
		h = realIP(h, cfg)
	}
	s.handler = s.logRequests(h)
	return s
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

func (s *Server) routes() {
	static := noDirs(http.FileServerFS(staticFS))
	s.mux.Handle("GET /static/", static)
	for _, name := range []string{"icon.svg", "style.css", "player.js"} {
		s.mux.Handle("GET /"+name, rewrite("/static/"+name, static))
	}
	s.mux.HandleFunc("GET /healthz", s.healthz)

	s.mux.HandleFunc("GET /{$}", s.index)
	s.mux.HandleFunc("POST /{$}", s.requireUser(s.toggleToken))
	s.mux.HandleFunc("GET /login", s.loginPage)
	s.mux.HandleFunc("POST /login", s.login)
	s.mux.HandleFunc("POST /logout", s.logout)
	s.mux.HandleFunc("GET /oidc/login", s.oidcLogin)
	s.mux.HandleFunc("GET /oidc/link", s.requireUser(s.oidcLink))
	s.mux.HandleFunc("GET /oidc/callback", s.oidcCallback)
	s.mux.HandleFunc("GET /register", s.registerPage)
	s.mux.HandleFunc("POST /register", s.register)
	s.mux.HandleFunc("GET /subscriptions", s.requireUser(s.subscriptionsPage))
	s.mux.HandleFunc("POST /subscriptions", s.requireUser(s.updateSubscriptions))
	s.mux.HandleFunc("GET /feed", s.requireUser(s.feedPage))
	s.mux.HandleFunc("POST /feed/refresh", s.requireUser(s.refreshFeed))
	s.mux.HandleFunc("GET /devices", s.requireUser(s.devicesPage))
	s.mux.HandleFunc("POST /devices", s.requireUser(s.updateDevices))
	s.mux.HandleFunc("GET /update", s.requireUser(s.updatePage))
	s.mux.HandleFunc("POST /update/run", s.requireUser(s.runUpdate))
	s.mux.HandleFunc("GET /update/status", s.requireUser(s.updateStatus))
	s.mux.HandleFunc("GET /export.json", s.requireUser(s.exportJSON))
	s.mux.HandleFunc("POST /import", s.requireUser(s.importFile))
	s.mux.HandleFunc("GET /stats", s.requireUser(s.statsPage))
}

// root strips the BASE_URL path, sends API paths to the API and the rest to the mux.
func (s *Server) root(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	// The container healthcheck does not know BASE_URL, so answer at the root too.
	if path == "/healthz" && r.Method == http.MethodGet {
		reqinfo.SetRoute(r, "GET /healthz")
		s.healthz(w, r)
		return
	}
	if base := s.base; base != "/" {
		rest, ok := strings.CutPrefix(path, strings.TrimSuffix(base, "/"))
		if !ok || (rest != "" && rest[0] != '/') {
			http.NotFound(w, r)
			return
		}
		path = rest
		if path == "" {
			path = "/"
		}
	}

	r2 := r.Clone(r.Context())
	r2.URL.Path = path
	r2.URL.RawPath = ""
	if api.Handles(strings.TrimPrefix(path, "/")) {
		r2.URL.Path = strings.TrimPrefix(path, "/")
		s.api.ServeHTTP(w, r2)
		return
	}
	if _, pattern := s.mux.Handler(r2); pattern != "" {
		reqinfo.SetRoute(r, pattern)
	}
	s.web.ServeHTTP(w, r2)
}

func (s *Server) healthz(w http.ResponseWriter, r *http.Request) {
	if err := s.db.Ping(r.Context()); err != nil {
		s.log.ErrorContext(r.Context(), "healthcheck failed", "err", err)
		api.WriteJSON(w, http.StatusServiceUnavailable, map[string]string{"status": "error"})
		return
	}
	api.WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func noDirs(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/") {
			http.NotFound(w, r)
			return
		}
		h.ServeHTTP(w, r)
	})
}

func rewrite(path string, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r2 := r.Clone(r.Context())
		r2.URL.Path = path
		h.ServeHTTP(w, r2)
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) WriteHeader(code int) {
	if w.status == 0 {
		w.status = code
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *statusWriter) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	return w.ResponseWriter.Write(b)
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		r, info := reqinfo.With(r)
		sw := &statusWriter{ResponseWriter: w}
		next.ServeHTTP(sw, r)
		if sw.status == 0 {
			sw.status = http.StatusOK
		}
		route := requestRoute(r)
		attrs := []any{"method", r.Method, "route", route, "status", sw.status, "duration", time.Since(start)}
		if info.User != "" {
			attrs = append(attrs, "user", info.User)
		}
		if route == "GET /healthz" && sw.status == http.StatusOK {
			s.log.DebugContext(r.Context(), "request", attrs...)
		} else {
			s.log.InfoContext(r.Context(), "request", attrs...)
		}
		if s.obs != nil {
			s.obs.ObserveHTTP(r.Method, route, sw.status, time.Since(start))
		}
	})
}

func requestRoute(r *http.Request) string {
	if route := reqinfo.From(r.Context()).Route; route != "" {
		return route
	}
	return "{unmatched}"
}

func (s *Server) recoverPanics(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if v := recover(); v != nil {
				if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(v)
				}
				s.log.ErrorContext(r.Context(), "panic", "route", requestRoute(r), "panic", v)
				http.Error(w, "Internal server error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}

// realIP replaces RemoteAddr with the client address reported by a trusted proxy.
// X-Forwarded-For takes precedence over X-Real-Ip so proxies that only append to
// X-Forwarded-For (such as Caddy) cannot be bypassed by a spoofed X-Real-Ip.
func realIP(next http.Handler, cfg *config.Config) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !cfg.IsTrustedProxy(r.RemoteAddr) {
			next.ServeHTTP(w, r)
			return
		}
		if addr, ok := forwardedClientIP(r, cfg); ok {
			r.RemoteAddr = net.JoinHostPort(addr.String(), "0")
		}
		next.ServeHTTP(w, r)
	})
}

func forwardedClientIP(r *http.Request, cfg *config.Config) (netip.Addr, bool) {
	if vals := r.Header.Values("X-Forwarded-For"); len(vals) > 0 {
		var hops []netip.Addr
		for _, v := range vals {
			for part := range strings.SplitSeq(v, ",") {
				s := strings.TrimSpace(part)
				if s == "" {
					continue
				}
				if addr, err := netip.ParseAddr(s); err == nil {
					hops = append(hops, addr.Unmap())
				}
			}
		}
		if len(hops) == 0 {
			return netip.Addr{}, false
		}
		for i := len(hops) - 1; i >= 0; i-- {
			if len(cfg.TrustedProxies) == 0 || !cfg.ContainsTrustedProxy(hops[i]) {
				return hops[i], true
			}
		}
		return hops[0], true
	}
	if s := strings.TrimSpace(r.Header.Get("X-Real-Ip")); s != "" {
		if addr, err := netip.ParseAddr(s); err == nil {
			return addr.Unmap(), true
		}
	}
	return netip.Addr{}, false
}

// API returns the API handler, for the login page and tests.
func (s *Server) API() *api.API { return s.api }

// Users returns the user store.
func (s *Server) Users() *auth.Users { return s.auth.Users }

// HTTPObserver receives every request, for metrics. route is a pattern.
type HTTPObserver interface {
	ObserveHTTP(method, route string, status int, d time.Duration)
}

// SetObservers attaches metrics hooks for requests and failed logins.
func (s *Server) SetObservers(obs HTTPObserver, authFailed func(method string)) {
	s.obs = obs
	s.auth.OnFailure = authFailed
}
