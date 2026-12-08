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

// get returns a successful response. The caller owns its body.
func (c *Client) get(ctx context.Context, target *url.URL) (*http.Response, error) {
	return c.getWithConfirmation(ctx, target, nil)
}

func (c *Client) getWithConfirmation(ctx context.Context, target *url.URL, confirm ConfirmAPI) (*http.Response, error) {
	client := c.http
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 {
			return &Error{Kind: ResponseError, message: "Canvas returned too many redirects"}
		}
		if err := c.authorizeAPIRequest(req.Context(), req.Method, req.URL, confirm); err != nil {
			return err
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		return nil
	}
	for attempt := 0; ; attempt++ {
		if err := c.authorizeAPIRequest(ctx, http.MethodGet, target, confirm); err != nil {
			return nil, err
		}
		if err := c.limits.wait(ctx); err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return nil, &Error{Kind: ResponseError, message: "could not construct Canvas request"}
		}
		req.Header.Set("Authorization", "Bearer "+c.token)
		req.Header.Set("Accept", "application/json")

		res, err := client.Do(req)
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
