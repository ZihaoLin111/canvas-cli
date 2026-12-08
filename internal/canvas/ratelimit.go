package canvas

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxRetries    = 3
	lowQuota      = 10
	lowQuotaDelay = 250 * time.Millisecond
)

type rateLimiter struct {
	mu    sync.Mutex
	until time.Time
}

func (r *rateLimiter) observe(headers http.Header) {
	remaining, err := strconv.ParseFloat(headers.Get("X-Rate-Limit-Remaining"), 64)
	if err == nil && remaining < lowQuota {
		r.delay(lowQuotaDelay)
	}
}

func (r *rateLimiter) delay(delay time.Duration) {
	until := time.Now().Add(delay)
	r.mu.Lock()
	defer r.mu.Unlock()
	if until.After(r.until) {
		r.until = until
	}
}

func (r *rateLimiter) wait(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		r.mu.Lock()
		delay := time.Until(r.until)
		r.mu.Unlock()
		if delay <= 0 {
			return nil
		}
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func isThrottled(res *http.Response) bool {
	switch res.StatusCode {
	case http.StatusTooManyRequests:
		return true
	case http.StatusForbidden:
		remaining, err := strconv.ParseFloat(res.Header.Get("X-Rate-Limit-Remaining"), 64)
		retryAfter := res.Header.Get("Retry-After")
		if (err == nil && remaining <= 0 && retryAfter != "") || rateLimitMessage(strings.TrimPrefix(res.Status, "403 ")) {
			return true
		}
		// Older Canvas deployments may signal throttling with a 403 and this message.
		body, _ := io.ReadAll(io.LimitReader(res.Body, 4<<10))
		if rateLimitMessage(string(body)) {
			return true
		}
		var payload struct {
			Message string `json:"message"`
			Errors  []struct {
				Message string `json:"message"`
			} `json:"errors"`
		}
		if json.Unmarshal(body, &payload) == nil {
			if rateLimitMessage(payload.Message) {
				return true
			}
			for _, item := range payload.Errors {
				if rateLimitMessage(item.Message) {
					return true
				}
			}
		}
	}
	return false
}

func rateLimitMessage(value string) bool {
	return strings.EqualFold(strings.TrimSpace(value), "rate limit exceeded")
}

func retryDelay(value string, now time.Time, attempt int) time.Duration {
	value = strings.TrimSpace(value)
	if seconds, err := strconv.ParseInt(value, 10, 64); err == nil && seconds >= 0 {
		const maxDelay = time.Duration(1<<63 - 1)
		if seconds > int64(maxDelay/time.Second) {
			return maxDelay
		}
		return time.Duration(seconds) * time.Second
	}
	if when, err := http.ParseTime(value); err == nil {
		return max(0, when.Sub(now))
	}
	return 500 * time.Millisecond << attempt
}
