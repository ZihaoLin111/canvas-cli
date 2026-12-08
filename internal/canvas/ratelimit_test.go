package canvas

import (
	"context"
	"errors"
	"io"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestRateLimitRetries(t *testing.T) {
	for _, tc := range []struct {
		name, body   string
		status       int
		exhausts     bool
		wantRequests int32
	}{
		{"429 then success", "", 429, false, 2},
		{"legacy 403 then success", `{"errors":[{"message":"Rate Limit Exceeded"}]}`, 403, false, 2},
		{"retry budget", "", 429, true, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
				if requests.Add(1) == 1 || tc.exhausts {
					w.Header().Set("Retry-After", "0")
					w.WriteHeader(tc.status)
					io.WriteString(w, tc.body)
					return
				}
				io.WriteString(w, `{"id":42,"name":"Student"}`)
			})
			user, err := c.CurrentUser(t.Context())
			if tc.exhausts {
				var failure *Error
				if !errors.As(err, &failure) || failure.Kind != ConnectionError || failure.StatusCode != tc.status {
					t.Fatalf("retry budget returned %v", err)
				}
			} else if err != nil || user.ID != 42 {
				t.Fatalf("retry returned %+v, %v", user, err)
			}
			if requests.Load() != tc.wantRequests {
				t.Fatalf("requests = %d, want %d", requests.Load(), tc.wantRequests)
			}
		})
	}
}

func TestLowQuotaDelaysNextRequest(t *testing.T) {
	var requests atomic.Int32
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("X-Rate-Limit-Remaining", "9.75")
		io.WriteString(w, `{"id":42,"name":"Student"}`)
	})
	if _, err := c.CurrentUser(t.Context()); err != nil {
		t.Fatal(err)
	}
	deadline := c.limits.until
	if deadline.IsZero() {
		t.Fatal("low quota did not set a cooldown")
	}
	// A second caller must stop without issuing a request while the client cools down.
	ctx, cancel := context.WithDeadline(t.Context(), deadline.Add(-time.Millisecond))
	defer cancel()
	if _, err := c.CurrentUser(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("second caller returned %v", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}
}

func TestRetryAfterCanBeInterrupted(t *testing.T) {
	var requests atomic.Int32
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Retry-After", "30")
		w.WriteHeader(http.StatusTooManyRequests)
	})
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := c.CurrentUser(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("retry wait returned %v", err)
	}
	if requests.Load() != 1 {
		t.Fatalf("requests = %d, want 1", requests.Load())
	}
}

func TestRetryDelay(t *testing.T) {
	now := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		header  string
		attempt int
		want    time.Duration
	}{
		{"2", 0, 2 * time.Second},
		{now.Add(5 * time.Second).Format(http.TimeFormat), 0, 5 * time.Second},
		{now.Add(-5 * time.Second).Format(http.TimeFormat), 0, 0},
		{"", 0, 500 * time.Millisecond},
		{"bad", 2, 2 * time.Second},
	} {
		if got := retryDelay(tc.header, now, tc.attempt); got != tc.want {
			t.Errorf("retryDelay(%q, attempt %d) = %v, want %v", tc.header, tc.attempt, got, tc.want)
		}
	}
}
