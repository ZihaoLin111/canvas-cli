package canvas

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"unicode"
	"unicode/utf8"
)

func (c *Client) validateAPITarget(method string, target *url.URL) (string, url.Values, error) {
	if method != http.MethodGet {
		return "", nil, apiPolicyError("Canvas API only supports GET requests")
	}
	if !SameOrigin(c.base, target) || target.User != nil {
		return "", nil, apiPolicyError("Canvas request left the configured origin")
	}
	route, isAPI := strings.CutPrefix(target.Path, c.base.Path+"/api/v1/")
	if target.Opaque != "" || target.Fragment != "" || !isAPI || route == "" ||
		!cleanPath(target.Path) || !validAPIPath(target.EscapedPath()) {
		return "", nil, apiPolicyError("Canvas request must stay within the REST API path and use unambiguous path segments")
	}
	query, err := url.ParseQuery(target.RawQuery)
	if err != nil {
		return "", nil, apiPolicyError("Canvas request has an invalid query string")
	}
	for key := range query {
		if key == "" || strings.ContainsAny(key, "%&;=\\") || strings.ContainsFunc(key, func(r rune) bool {
			return r > unicode.MaxASCII || unicode.IsSpace(r) || unicode.IsControl(r)
		}) {
			return "", nil, apiPolicyError("Canvas request has an invalid query parameter name")
		}
		for _, name := range parameterNames(key) {
			switch name {
			case "_method", "method", "http_method", "x_http_method", "x_http_method_override", "x_method_override",
				"authorization", "access_token", "api_token", "oauth_token", "authenticity_token", "token", "bearer",
				"api_key", "x_api_key", "client_secret", "password", "verifier",
				"as_user_id", "as_account_id", "as_user", "masquerade", "masquerade_as", "masquerade_as_user_id":
				return "", nil, apiPolicyError("Canvas request cannot override the method, supply credentials, or impersonate a user")
			}
		}
	}
	return route, query, nil
}

func validAPIPath(escaped string) bool {
	for _, raw := range strings.Split(escaped, "/") {
		part, err := url.PathUnescape(raw)
		// Encoded separators, path parameters and a second encoding pass can
		// otherwise produce a different route after the policy checks.
		if err != nil || !utf8.ValidString(part) || strings.ContainsAny(part, "/\\%;?#") ||
			strings.ContainsFunc(part, unicode.IsControl) {
			return false
		}
	}
	return true
}

func apiPolicyError(message string) error {
	return &Error{Kind: ResponseError, message: message}
}

func parameterNames(key string) []string {
	normalized := strings.ReplaceAll(strings.ToLower(key), "-", "_")
	return strings.FieldsFunc(normalized, func(r rune) bool { return r == '[' || r == ']' })
}

func (c *Client) authorizeAPIRequest(ctx context.Context, method string, target *url.URL, confirm ConfirmAPI) error {
	route, query, err := c.validateAPITarget(method, target)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	effect := knownGETEffect(route, query)
	if effect == "" {
		return nil
	}
	if confirm == nil {
		return apiPolicyError("Canvas endpoint can change server state and requires human confirmation in an interactive terminal")
	}

	// Show the exact path without query values. Redact the configured token
	// even if it was accidentally pasted into a path segment.
	display := url.URL{Path: strings.ReplaceAll(target.Path, c.token, "[redacted]")}
	accepted := confirm(ctx, SideEffect{Path: display.EscapedPath(), Effect: effect})
	if err := ctx.Err(); err != nil {
		return err
	}
	if !accepted {
		return apiPolicyError("Canvas request was not confirmed")
	}
	return nil
}

func knownGETEffect(route string, query url.Values) string {
	parts := strings.Split(strings.ToLower(strings.TrimSuffix(route, "/")), "/")
	last := len(parts) - 1
	parts[last], _, _ = strings.Cut(parts[last], ".") // Canvas routes can take a format suffix.
	switch {
	case len(parts) == 2 && parts[0] == "conversations":
		switch parts[1] {
		case "unread_count", "batches", "find_recipients":
			return ""
		}
		if !keepsConversationUnread(query) {
			return "can mark the conversation as read"
		}
	case len(parts) == 4 && (parts[0] == "courses" || parts[0] == "groups") &&
		parts[2] == "folders" && parts[3] == "media":
		return "can create a media folder if it does not exist"
	case len(parts) >= 5 && (parts[0] == "courses" || parts[0] == "sections") &&
		parts[2] == "assignments" && (parts[4] == "submissions" || parts[4] == "anonymous_submissions"):
		for key, values := range query {
			names := parameterNames(key)
			if len(names) == 0 || names[0] != "include" {
				continue
			}
			for _, value := range values {
				for entry := range strings.SplitSeq(value, ",") {
					if strings.EqualFold(strings.TrimSpace(entry), "read_status") {
						return "can mark the submission as read"
					}
				}
			}
		}
	}
	return ""
}

func keepsConversationUnread(query url.Values) bool {
	if values := query["auto_mark_as_read"]; len(values) != 1 || values[0] != "false" {
		return false
	}
	for key := range query {
		if key == "auto_mark_as_read" {
			continue
		}
		names := parameterNames(key)
		if len(names) > 0 && names[0] == "auto_mark_as_read" {
			return false
		}
	}
	return true
}
