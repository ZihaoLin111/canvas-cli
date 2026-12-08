package canvas

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const downloadTimeout = 30 * time.Minute

func (c *Client) openFileDownload(ctx context.Context, courseID int64, file fileResponse) (*http.Response, error) {
	base := *c.base
	base.Path += "/"
	rawURL := file.URL
	if rawURL == "" {
		rawURL = fmt.Sprintf("courses/%d/files/%d/download", courseID, file.ID)
	}
	target, err := base.Parse(rawURL)
	if err != nil {
		return nil, errors.New("Canvas provided an invalid download URL")
	}
	if err := c.validateDownloadURL(target, courseID, file.ID); err != nil {
		return nil, err
	}
	client := http.Client{
		Transport: c.http.Transport,
		Timeout:   downloadTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return &Error{Kind: ResponseError, message: "file download exceeded the redirect limit"}
			}
			if err := c.validateDownloadURL(req.URL, courseID, file.ID); err != nil {
				return err
			}
			req.Header.Del("Authorization")
			req.Header.Del("Referer")
			req.Header.Del("Cookie")
			if SameOrigin(c.base, req.URL) {
				if err := c.limits.wait(req.Context()); err != nil {
					return err
				}
				// Once a transfer has left Canvas, keep the rest of the chain anonymous.
				for _, prior := range via {
					if !SameOrigin(c.base, prior.URL) {
						return nil
					}
				}
				req.Header.Set("Authorization", "Bearer "+c.token)
			}
			return nil
		},
	}

	for attempt := 0; ; attempt++ {
		isCanvas := SameOrigin(c.base, target)
		if isCanvas {
			if err := c.limits.wait(ctx); err != nil {
				return nil, err
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
		if err != nil {
			return nil, errors.New("could not construct the download request")
		}
		req.Header.Set("Accept-Encoding", "identity")
		if isCanvas {
			req.Header.Set("Authorization", "Bearer "+c.token)
		}
		res, err := client.Do(req)
		if err != nil {
			var safe *Error
			if errors.As(err, &safe) {
				return nil, safe
			}
			return nil, requestError(ctx, err)
		}
		if res.Request != nil {
			isCanvas = SameOrigin(c.base, res.Request.URL)
		}
		if isCanvas {
			c.limits.observe(res.Header)
		}
		if res.StatusCode == http.StatusOK {
			return res, nil
		}
		throttled := isCanvas && isThrottled(res)
		res.Body.Close()
		if !isCanvas {
			return nil, fmt.Errorf("external storage returned HTTP %d", res.StatusCode)
		}
		if throttled {
			c.limits.delay(retryDelay(res.Header.Get("Retry-After"), time.Now(), attempt))
		}
		if !throttled || attempt == maxRetries {
			return nil, statusError(res.StatusCode, throttled)
		}
	}
}

func (c *Client) validateDownloadURL(u *url.URL, courseID, fileID int64) error {
	if u.Scheme != "https" || u.Hostname() == "" || u.Opaque != "" || u.User != nil || u.Fragment != "" {
		return &Error{Kind: ResponseError, message: "file download requires a valid HTTPS URL without embedded credentials"}
	}
	if !SameOrigin(c.base, u) {
		return nil
	}
	// Canvas also serves files outside /api/v1. Restrict authenticated transfers
	// to the documented file routes, so a redirect cannot target a Canvas action.
	route, withinBase := strings.CutPrefix(u.Path, c.base.Path+"/")
	route = strings.TrimSuffix(route, "/")
	direct := fmt.Sprintf("files/%d/download", fileID)
	course := fmt.Sprintf("courses/%d/%s", courseID, direct)
	if !withinBase || (route != direct && route != course) {
		return &Error{Kind: ResponseError, message: "Canvas download link did not target the requested file"}
	}
	return nil
}
