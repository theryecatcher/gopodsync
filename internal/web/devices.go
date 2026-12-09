package web

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/subs"
)

type devicesData struct {
	Devices     []subs.Device
	Passwords   []auth.AppPassword
	NewPassword string
	OIDC        string
	Linked      bool
	CanUnlink   bool
	LinkToken   string
}

func (s *Server) devicesPage(w http.ResponseWriter, r *http.Request) {
	s.renderDevices(w, r, "")
}

func (s *Server) renderDevices(w http.ResponseWriter, r *http.Request, newPassword string) {
	ctx := r.Context()
	u := currentUser(r)
	devs, err := s.subs.List(ctx, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	pws, err := s.auth.AppPasswords.List(ctx, u.ID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	d := devicesData{Devices: devs, Passwords: pws, NewPassword: newPassword, CanUnlink: s.canUnlink(u)}
	if s.oidc != nil {
		d.OIDC = s.cfg.OIDCName
		if d.Linked, err = s.identities.Linked(ctx, u.ID); err != nil {
			s.fail(w, r, err)
			return
		}
		if !d.Linked {
			d.LinkToken = s.newOIDCLinkToken(currentSession(r))
		}
	}
	s.render(w, r, http.StatusOK, "devices", d)
}

// canUnlink reports whether the user could still log in after unlinking.
func (s *Server) canUnlink(u *auth.User) bool {
	return u.Password != "" && !s.cfg.DisablePasswordLogin
}

func (s *Server) updateDevices(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	u := currentUser(r)
	device := r.PostFormValue("device")
	now := time.Now().Unix()
	var err error

	switch r.PostFormValue("do") {
	case "rename":
		caption := strings.TrimSpace(r.PostFormValue("caption"))
		_, err = s.subs.Update(ctx, u.ID, device, &caption, nil)
	case "delete":
		err = s.subs.DeleteDevice(ctx, u.ID, device, now)
	case "sync":
		var devs []subs.Device
		if devs, err = s.subs.List(ctx, u.ID); err == nil {
			all := make([]string, 0, len(devs))
			for _, d := range devs {
				all = append(all, d.DeviceID)
			}
			err = s.subs.UpdateSync(ctx, u.ID, [][]string{all}, nil, now)
		}
	case "unsync":
		err = s.subs.UpdateSync(ctx, u.ID, nil, []string{device}, now)
	case "create_password":
		name := strings.TrimSpace(r.PostFormValue("name"))
		if name == "" || len(name) > 100 {
			s.setFlash(w, r, "Give the app password a name.", true)
			break
		}
		pw, err := s.auth.AppPasswords.Generate(ctx, u.ID, name)
		if err != nil {
			s.fail(w, r, err)
			return
		}
		// Rendered directly: the plaintext must not travel through a redirect or cookie.
		s.renderDevices(w, r, pw)
		return
	case "revoke_password":
		id, _ := strconv.ParseInt(r.PostFormValue("id"), 10, 64)
		err = s.auth.AppPasswords.Revoke(ctx, u.ID, id)
	case "unlink":
		if !s.canUnlink(u) {
			s.setFlash(w, r, "Without password login, the sign in provider is the only way in.", true)
			break
		}
		err = s.identities.Unlink(ctx, u.ID)
		if err == nil {
			s.setFlash(w, r, "Sign in with "+s.cfg.OIDCName+" is unlinked.", false)
		}
	}

	var ve *auth.ValidationError
	switch {
	case errors.As(err, &ve):
		s.setFlash(w, r, ve.Message, true)
	case errors.Is(err, subs.ErrNoDevice), errors.Is(err, subs.ErrInvalidDevice):
		s.setFlash(w, r, "Unknown device.", true)
	case err != nil:
		s.fail(w, r, err)
		return
	}
	s.redirect(w, r, "devices")
}
