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

// device resolves the route's device for u, creating it on first reference
// unless the request is a browser web session GET (preventing state mutation on GET).
func (a *API) device(r *http.Request, rt Route, u *auth.User) (*subs.Device, error) {
	var (
		dev *subs.Device
		err error
	)
	if isReadOnlyDevice(r) {
		dev, err = a.subs.LookupDevice(r.Context(), u.ID, rt.DeviceID)
	} else {
		dev, err = a.subs.EnsureDevice(r.Context(), u.ID, rt.DeviceID)
	}
	if errors.Is(err, subs.ErrInvalidDevice) {
		return nil, Errorf(http.StatusBadRequest, "Invalid device ID")
	}
	if errors.Is(err, subs.ErrNoDevice) {
		return nil, Errorf(http.StatusNotFound, "Device not found")
	}
	return dev, err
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
