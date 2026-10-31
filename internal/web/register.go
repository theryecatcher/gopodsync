package web

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math/big"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/theryecatcher/gopodsync/internal/auth"
)

const captchaTTL = 10 * time.Minute

type captchaDigit struct{ Digit, Decoy int }

type registerData struct {
	Error   string
	Login   string
	Captcha []captchaDigit
	Check   string
}

func randDigit() int {
	n, _ := rand.Int(rand.Reader, big.NewInt(10))
	return int(n.Int64())
}

// newCaptcha returns four digits shown between decoys hidden by CSS, and a
// check value binding them to an expiry with the instance secret.
func (s *Server) newCaptcha(now time.Time) ([]captchaDigit, string) {
	digits := make([]captchaDigit, 4)
	var answer strings.Builder
	for i := range digits {
		digits[i] = captchaDigit{Digit: randDigit(), Decoy: randDigit()}
		answer.WriteString(strconv.Itoa(digits[i].Digit))
	}
	exp := strconv.FormatInt(now.Add(captchaTTL).Unix(), 10)
	return digits, exp + "." + s.captchaMAC(answer.String(), exp)
}

func (s *Server) captchaMAC(answer, exp string) string {
	m := hmac.New(sha256.New, s.cfg.SecretKey)
	m.Write([]byte("captcha|" + answer + "|" + exp))
	return hex.EncodeToString(m.Sum(nil))
}

// checkCaptcha verifies an answer and burns the check value, so one solved
// captcha cannot register several accounts.
func (s *Server) checkCaptcha(answer, check string, now time.Time) bool {
	exp, mac, ok := strings.Cut(check, ".")
	n, err := strconv.ParseInt(exp, 10, 64)
	if !ok || err != nil || now.Unix() > n {
		return false
	}
	if !hmac.Equal([]byte(mac), []byte(s.captchaMAC(strings.TrimSpace(answer), exp))) {
		return false
	}
	s.captchaMu.Lock()
	defer s.captchaMu.Unlock()
	if s.usedCaptchas == nil {
		s.usedCaptchas = map[string]int64{}
	}
	for k, e := range s.usedCaptchas {
		if e < now.Unix() {
			delete(s.usedCaptchas, k)
		}
	}
	if _, used := s.usedCaptchas[check]; used {
		return false
	}
	s.usedCaptchas[check] = n
	return true
}

func (s *Server) registerPage(w http.ResponseWriter, r *http.Request) {
	s.renderRegister(w, r, http.StatusOK, registerData{})
}

func (s *Server) renderRegister(w http.ResponseWriter, r *http.Request, status int, d registerData) {
	if !s.canRegister(r) {
		s.renderError(w, r, http.StatusForbidden, "Registration is closed.")
		return
	}
	d.Captcha, d.Check = s.newCaptcha(time.Now())
	s.render(w, r, status, "register", d)
}

func (s *Server) register(w http.ResponseWriter, r *http.Request) {
	name := strings.TrimSpace(r.PostFormValue("login"))
	ip, _, _ := net.SplitHostPort(r.RemoteAddr)
	if !s.registrations.Allow(ip) {
		s.renderError(w, r, http.StatusTooManyRequests, "Too many registrations from your address, try again later.")
		return
	}
	s.registrations.Fail(ip)
	if !s.checkCaptcha(r.PostFormValue("captcha"), r.PostFormValue("cc"), time.Now()) {
		s.renderRegister(w, r, http.StatusBadRequest, registerData{Error: "Invalid captcha", Login: name})
		return
	}
	if !s.canRegister(r) {
		s.renderError(w, r, http.StatusForbidden, "Registration is closed.")
		return
	}
	u, err := s.auth.Users.Create(r.Context(), name, r.PostFormValue("password"))
	var ve *auth.ValidationError
	if errors.As(err, &ve) {
		s.renderRegister(w, r, http.StatusBadRequest, registerData{Error: ve.Message, Login: name})
		return
	}
	if err != nil {
		s.fail(w, r, err)
		return
	}
	sess, err := s.auth.Sessions.Create(r.Context(), auth.KindWeb, u.ID, nil)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	auth.SetCookie(w, sess, s.base, s.cfg.SecureCookies(r))
	s.redirect(w, r, "")
}
