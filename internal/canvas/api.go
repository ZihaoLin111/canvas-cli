package canvas

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"strings"
)

type APIOptions struct {
	Method   string // Empty selects GET.
	Query    url.Values
	Paginate bool
	Confirm  ConfirmAPI
}

type SideEffect struct {
	Path   string
	Effect string
}

// ConfirmAPI is called before dispatching a GET with a known side effect.
// A missing callback or a false result blocks the request.
type ConfirmAPI func(ctx context.Context, effect SideEffect) bool

// GetAPI returns a JSON value from a path under /api/v1 on the configured Canvas origin.
// Pagination joins array pages in server order.
func (c *Client) GetAPI(ctx context.Context, path string, opts APIOptions) (json.RawMessage, error) {
	method := opts.Method
	if method == "" {
		method = http.MethodGet
	}
	if method != http.MethodGet {
		return nil, &Error{Kind: ArgumentError, message: "Canvas API only supports GET requests"}
	}
	ref, err := url.Parse(path)
	if err != nil || !strings.HasPrefix(path, "/") || strings.HasPrefix(path, "//") ||
		ref.IsAbs() || ref.Host != "" || ref.User != nil || strings.Contains(path, "#") ||
		!strings.HasPrefix(ref.Path, "/api/v1/") {
		return nil, &Error{Kind: ArgumentError, message: "provide a Canvas path under /api/v1/ without a host or fragment"}
	}
	target := *c.base
	target.Path += ref.Path
	target.RawPath = c.base.EscapedPath() + ref.EscapedPath()
	target.RawQuery = ref.RawQuery
	if query := opts.Query.Encode(); query != "" {
		if target.RawQuery != "" {
			target.RawQuery += "&"
		}
		target.RawQuery += query
	}
	if _, _, err := c.validateAPITarget(method, &target); err != nil {
		return nil, &Error{Kind: ArgumentError, message: err.Error()}
	}
	if opts.Paginate {
		items, err := collectPages(ctx, c, &target, opts.Confirm, decodeRawArrayPage)
		if err != nil {
			return nil, err
		}
		return json.Marshal(items)
	}

	res, err := c.getWithConfirmation(ctx, &target, opts.Confirm)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	var value json.RawMessage
	if err := decodeJSON(ctx, res.Body, &value); err != nil {
		return nil, err
	}
	return value, nil
}

func decodeRawArrayPage(ctx context.Context, body io.Reader) ([]json.RawMessage, error) {
	var raw json.RawMessage
	if err := decodeJSON(ctx, body, &raw); err != nil {
		return nil, err
	}
	if len(raw) == 0 || raw[0] != '[' {
		return nil, expectedArray()
	}
	var page []json.RawMessage
	if err := json.Unmarshal(raw, &page); err != nil {
		return nil, expectedArray()
	}
	return page, nil
}
