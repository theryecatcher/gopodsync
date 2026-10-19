package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"

	"github.com/theryecatcher/gopodsync/internal/auth"
)

// Error is an API reply rendered as {"code","message"}. Status replies such
// as "Device updated" use it too, so Code may be 200.
type Error struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (e *Error) Error() string { return fmt.Sprintf("%d %s", e.Code, e.Message) }

// Errorf builds an Error with a formatted message.
func Errorf(code int, format string, args ...any) *Error {
	return &Error{Code: code, Message: fmt.Sprintf(format, args...)}
}

// WriteError renders err. Anything that is not an *Error becomes a generic 500.
func WriteError(w http.ResponseWriter, err error) {
	var e *Error
	var ae *auth.Error
	switch {
	case errors.As(err, &e):
	case errors.As(err, &ae):
		e = &Error{Code: ae.Code, Message: ae.Message}
	default:
		e = &Error{Code: http.StatusInternalServerError, Message: "Internal server error"}
	}
	if e.Code == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", `Basic realm="Please login"`)
	}
	WriteJSON(w, e.Code, e)
}

// WriteJSON writes v indented with four spaces.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "    ")
	enc.Encode(v)
}
