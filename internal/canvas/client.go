package canvas

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const requestTimeout = 30 * time.Second

type Client struct {
	base   *url.URL
	token  string
	http   http.Client
	limits rateLimiter
}

// NewClient copies the supplied HTTP client so its transport can be reused.
// Canvas redirect checks always apply. A nil client uses the default transport.
func NewClient(baseURL, token string, httpClient *http.Client) (*Client, error) {
	base, err := ParseBaseURL(baseURL)
	if err != nil {
		return nil, err
	}
	if !ValidToken(token) {
		return nil, errors.New("CANVAS_API_TOKEN must contain only visible ASCII characters without spaces")
	}

	c := &Client{base: base, token: token}
	if httpClient != nil {
		c.http = *httpClient
	}
	if c.http.Timeout <= 0 || c.http.Timeout > requestTimeout {
		c.http.Timeout = requestTimeout
	}
	c.http.CheckRedirect = c.checkRedirect
	return c, nil
}

func ValidToken(token string) bool {
	return token != "" && !strings.ContainsFunc(token, func(r rune) bool {
		return r < '!' || r > '~'
	})
}

func (c *Client) apiURL(endpoint string, query url.Values) *url.URL {
	u := *c.base
	u.Path += "/api/v1" + endpoint
	u.RawQuery = query.Encode()
	return &u
}

func (c *Client) validateRequest(method string, target *url.URL) error {
	if method != http.MethodGet {
		return &Error{Kind: ResponseError, message: "Canvas client only supports GET requests"}
	}
	if !SameOrigin(c.base, target) || target.User != nil {
		return &Error{Kind: ResponseError, message: "Canvas request left the configured origin"}
	}
	route, isAPI := strings.CutPrefix(target.Path, c.base.Path+"/api/v1/")
	if target.Opaque != "" || target.Fragment != "" || !cleanPath(target.Path) || !isAPI {
		return &Error{Kind: ResponseError, message: "Canvas request must stay within the REST API path"}
	}
	// Redirects and pagination links are provided by Canvas and can change the endpoint.
	// Phase 1 has no interactive flow, so known state-changing GET routes are refused.
	if !isReadOnlyRoute(route, target.Query()) {
		return &Error{Kind: ResponseError, message: "Canvas endpoint can change server state and requires human confirmation"}
	}
	return nil
}

func isReadOnlyRoute(route string, query url.Values) bool {
	route = strings.TrimSuffix(strings.TrimSuffix(route, "/"), ".json")
	parts := strings.Split(route, "/")
	if len(parts) == 2 && parts[0] == "conversations" && parts[1] != "unread_count" {
		markRead := query["auto_mark_as_read"]
		return len(markRead) == 1 && markRead[0] == "false"
	}
	return len(parts) != 4 || (parts[0] != "courses" && parts[0] != "groups") ||
		parts[2] != "folders" || parts[3] != "media"
}

func (c *Client) checkRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return &Error{Kind: ResponseError, message: "Canvas returned too many redirects"}
	}
	if err := c.validateRequest(req.Method, req.URL); err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	return nil
}

// get returns a successful response. The caller owns its body.
func (c *Client) get(ctx context.Context, target *url.URL) (*http.Response, error) {
	if err := c.validateRequest(http.MethodGet, target); err != nil {
		return nil, err
	}
	for attempt := 0; ; attempt++ {
		if err := c.limits.wait(ctx); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return nil, &Error{Kind: ResponseError, message: "could not construct Canvas request"}
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Accept", "application/json")

		res, err := c.http.Do(req)
		if err != nil {
			var canvasErr *Error
			if errors.As(err, &canvasErr) {
				return nil, canvasErr
			}
			return nil, requestError(ctx, err)
		}
		c.limits.observe(res.Header)
		if res.StatusCode >= 200 && res.StatusCode < 300 {
			return res, nil
		}
		throttled := isThrottled(res)
		res.Body.Close()
		if throttled {
			c.limits.delay(retryDelay(res.Header.Get("Retry-After"), time.Now(), attempt))
		}
		if !throttled || attempt == maxRetries {
			return nil, statusError(res.StatusCode, throttled)
		}
	}
}

func requestError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var networkErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &networkErr) && networkErr.Timeout()) {
		return &Error{Kind: ConnectionError, message: "Canvas request timed out"}
	}
	return &Error{Kind: ConnectionError, message: "could not complete the Canvas request"}
}

func decodeJSON(ctx context.Context, body io.Reader, dst any) error {
	decoder := json.NewDecoder(body)
	err := decoder.Decode(dst)
	if err == nil {
		if err = decoder.Decode(new(json.RawMessage)); errors.Is(err, io.EOF) {
			return nil
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var networkErr net.Error
	if errors.Is(err, context.DeadlineExceeded) || errors.As(err, &networkErr) {
		return requestError(ctx, err)
	}
	return &Error{Kind: ResponseError, message: "Canvas returned invalid or unexpected JSON"}
}
