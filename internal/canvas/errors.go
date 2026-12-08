package canvas

import (
	"fmt"
	"net/http"
)

type ErrorKind uint8

const (
	ResponseError ErrorKind = iota
	PermissionError
	ConnectionError
	ArgumentError
)

// Error describes a failure without including server response bodies or request URLs.
type Error struct {
	Kind       ErrorKind
	StatusCode int
	message    string
}

func (e *Error) Error() string {
	if e.StatusCode != 0 {
		return fmt.Sprintf("%s (HTTP %d)", e.message, e.StatusCode)
	}
	return e.message
}

func statusError(status int, throttled bool) error {
	if throttled {
		return &Error{ConnectionError, status, "Canvas rate limit exceeded after retries"}
	}
	switch status {
	case http.StatusUnauthorized:
		return &Error{PermissionError, status, "Canvas authentication failed. Check whether CANVAS_API_TOKEN is invalid or expired"}
	case http.StatusForbidden:
		return &Error{PermissionError, status, "Canvas denied access. Check the token and account permissions"}
	case http.StatusNotFound:
		return &Error{ResponseError, status, "Canvas resource was not found. Check the Canvas base URL and resource"}
	default:
		if status >= 500 {
			return &Error{ConnectionError, status, "Canvas returned a server error"}
		}
		return &Error{ResponseError, status, "Canvas returned an unexpected response"}
	}
}
