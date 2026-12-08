package canvas

import (
	"context"
	"strings"
)

type User struct {
	ID    int64
	Name  string
	Email *string
}

func (c *Client) CurrentUser(ctx context.Context) (User, error) {
	res, err := c.get(ctx, c.apiURL("/users/self", nil))
	if err != nil {
		return User{}, err
	}
	defer res.Body.Close()

	var raw struct {
		ID           int64   `json:"id"`
		Name         string  `json:"name"`
		Email        *string `json:"email"`
		PrimaryEmail *string `json:"primary_email"`
	}
	if err := decodeJSON(ctx, res.Body, &raw); err != nil {
		return User{}, err
	}
	if raw.ID <= 0 || strings.TrimSpace(raw.Name) == "" {
		return User{}, &Error{Kind: ResponseError, message: "Canvas user response is missing an ID or name"}
	}
	email := raw.Email
	if email == nil || strings.TrimSpace(*email) == "" {
		email = raw.PrimaryEmail
	}
	if email != nil && strings.TrimSpace(*email) == "" {
		email = nil
	}
	return User{ID: raw.ID, Name: raw.Name, Email: email}, nil
}
