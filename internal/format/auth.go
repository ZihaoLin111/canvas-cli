package format

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"unicode"

	"canvas-cli/internal/canvas"
)

func WriteCurrentUser(w io.Writer, user canvas.User, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(w).Encode(struct {
			ID    int64   `json:"id"`
			Name  string  `json:"name"`
			Email *string `json:"email"`
		}{ID: user.ID, Name: user.Name, Email: user.Email})
	}
	email := "Unavailable"
	if user.Email != nil {
		email = singleLine(*user.Email)
	}
	_, err := fmt.Fprintf(w, "Authenticated as %s\nEmail: %s\n", singleLine(user.Name), email)
	return err
}

func singleLine(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Zl, unicode.Zp) {
			return ' '
		}
		return r
	}, s)
}
