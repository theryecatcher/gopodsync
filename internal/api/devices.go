package api

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"

	"github.com/theryecatcher/gopodsync/internal/auth"
	"github.com/theryecatcher/gopodsync/internal/subs"
)

type deviceJSON struct {
	ID            string `json:"id"`
	Caption       string `json:"caption"`
	Type          string `json:"type"`
	Subscriptions int    `json:"subscriptions"`
}

func (a *API) devices(w http.ResponseWriter, r *http.Request, rt Route, u *auth.User) error {
	switch {
	case r.Method == http.MethodGet && rt.DeviceID == "":
		list, err := a.subs.List(r.Context(), u.ID)
		if err != nil {
			return err
		}
		out := make([]deviceJSON, 0, len(list))
		for _, d := range list {
			typ := d.Type
			if typ == "" {
				typ = "other"
			}
			out = append(out, deviceJSON{ID: d.DeviceID, Caption: d.Caption, Type: typ, Subscriptions: d.Subscriptions})
		}
		WriteJSON(w, http.StatusOK, out)
		return nil

	case r.Method == http.MethodPost && rt.DeviceID != "":
		var body struct {
			Caption *string `json:"caption"`
			Type    *string `json:"type"`
		}
		if err := readJSON(r, &body); err != nil {
			return err
		}
		_, err := a.subs.Update(r.Context(), u.ID, rt.DeviceID, body.Caption, body.Type)
		if errors.Is(err, subs.ErrInvalidDevice) {
			return Errorf(http.StatusBadRequest, "Invalid device ID")
		}
		if err != nil {
			return err
		}
		WriteJSON(w, http.StatusOK, &Error{Code: http.StatusOK, Message: "Device updated"})
		return nil
	}
	return Errorf(http.StatusMethodNotAllowed, "Invalid HTTP method: %s", r.Method)
}

// maxBody caps request bodies; subscription lists and action batches are small.
const maxBody = 10 << 20

// readJSON decodes the request body into v. An empty body leaves v untouched.
func readJSON(r *http.Request, v any) error {
	b, err := io.ReadAll(io.LimitReader(r.Body, maxBody+1))
	if err != nil {
		return err
	}
	if len(b) > maxBody {
		return Errorf(http.StatusRequestEntityTooLarge, "Request body too large")
	}
	if len(b) == 0 {
		return nil
	}
	if err := json.Unmarshal(b, v); err != nil {
		return Errorf(http.StatusBadRequest, "Malformed JSON: %v", err)
	}
	return nil
}
