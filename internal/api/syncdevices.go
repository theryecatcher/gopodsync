package api

import (
	"errors"
	"net/http"
	"time"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/subs"
)

func (a *API) syncDevices(w http.ResponseWriter, r *http.Request, u *auth.User) error {
	ctx := r.Context()
	switch r.Method {
	case http.MethodGet:
	case http.MethodPost:
		var body struct {
			Synchronize [][]string `json:"synchronize"`
			Stop        []string   `json:"stop-synchronize"`
		}
		if err := readJSON(r, &body); err != nil {
			return err
		}
		err := a.subs.UpdateSync(ctx, u.ID, body.Synchronize, body.Stop, time.Now().Unix())
		if errors.Is(err, subs.ErrNoDevice) {
			return Errorf(http.StatusBadRequest, "Unknown device")
		}
		if err != nil {
			return err
		}
	default:
		return Errorf(http.StatusMethodNotAllowed, "Invalid HTTP method: %s", r.Method)
	}

	synced, alone, err := a.subs.SyncStatus(ctx, u.ID)
	if err != nil {
		return err
	}
	WriteJSON(w, http.StatusOK, map[string]any{"synchronized": synced, "not-synchronized": alone})
	return nil
}
