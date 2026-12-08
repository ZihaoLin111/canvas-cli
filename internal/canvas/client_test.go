package canvas

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const testToken = "mock-secret-token"

func mockClient(t *testing.T, handler http.HandlerFunc) (*Client, *httptest.Server) {
	t.Helper()
	server := httptest.NewTLSServer(handler)
	t.Cleanup(server.Close)
	client, err := NewClient(server.URL, testToken, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	return client, server
}

func TestCurrentUser(t *testing.T) {
	for _, tc := range []struct {
		name string
		body string
		want string
	}{
		{"email", `{"id":9007199254740993,"name":"Student","email":"student@example.edu","permissions":{"secret":true}}`, "student@example.edu"},
		{"primary email", `{"id":9007199254740993,"name":"Student","primary_email":"primary@example.edu"}`, "primary@example.edu"},
		{"no email", `{"id":9007199254740993,"name":"Student","email":null}`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodGet || r.URL.RequestURI() != "/api/v1/users/self" || r.Header.Get("Authorization") != "Bearer "+testToken {
					t.Error("unexpected profile request or missing Bearer authentication")
				}
				io.WriteString(w, tc.body)
			})
			user, err := c.CurrentUser(t.Context())
			if err != nil || user.ID != 9007199254740993 || user.Name != "Student" {
				t.Fatalf("CurrentUser = %+v, %v", user, err)
			}
			if tc.want == "" && user.Email != nil || tc.want != "" && (user.Email == nil || *user.Email != tc.want) {
				t.Fatalf("email pointer = %v; want %q", user.Email, tc.want)
			}
		})
	}
}

func TestCurrentUserErrors(t *testing.T) {
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		kind    ErrorKind
		message string
	}{
		{"unauthorized", 401, testToken, PermissionError, "invalid or expired"},
		{"forbidden", 403, testToken, PermissionError, "permissions"},
		{"server error", 503, testToken, ConnectionError, "server error"},
		{"bad JSON", 200, testToken, ResponseError, "JSON"},
		{"trailing JSON", 200, `{"id":1,"name":"Student"} {}`, ResponseError, "JSON"},
		{"non-user JSON", 200, `{}`, ResponseError, "missing an ID or name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if tc.status == http.StatusForbidden {
					w.Header().Set("X-Rate-Limit-Remaining", "0")
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			})
			_, err := c.CurrentUser(t.Context())
			var failure *Error
			if !errors.As(err, &failure) || failure.Kind != tc.kind || !strings.Contains(err.Error(), tc.message) || strings.Contains(err.Error(), testToken) {
				t.Fatalf("CurrentUser returned unexpected error: %v", err)
			}
			if requests.Load() != 1 {
				t.Fatalf("requests = %d, want 1", requests.Load())
			}
		})
	}
}

func TestRequestGuard(t *testing.T) {
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("unexpected HTTP request")
	})
	for _, method := range []string{"POST", "PUT", "DELETE", "HEAD"} {
		if err := c.authorizeAPIRequest(t.Context(), method, c.apiURL("/users/self", nil), nil); err == nil {
			t.Errorf("validateRequest accepted %s", method)
		}
	}
}

func TestRedirects(t *testing.T) {
	var externalRequests atomic.Int32
	external := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		externalRequests.Add(1)
	}))
	t.Cleanup(external.Close)
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		path := r.URL.Path
		switch path {
		case "/api/v1/users/self":
			http.Redirect(w, r, "/api/v1/users/42", http.StatusFound)
		case "/api/v1/users/42":
			if r.Header.Get("Authorization") != "Bearer "+testToken || r.Method != http.MethodGet {
				t.Error("same-origin redirect lost GET or authorization")
			}
			io.WriteString(w, `{"id":42,"name":"Student"}`)
		case "/api/v1/redirect":
			http.Redirect(w, r, external.URL+"/api/v1/users/self?leaked="+testToken, http.StatusFound)
		case "/api/v1/outside":
			http.Redirect(w, r, "/login", http.StatusFound)
		case "/api/v1/side-effect":
			http.Redirect(w, r, "/api/v1/courses/42/folders/media.json", http.StatusFound)
		case "/api/v1/conversation":
			http.Redirect(w, r, "/api/v1/conversations/42?auto_mark_as_read=false&auto_mark_as_read=true", http.StatusFound)
		default:
			t.Errorf("unexpected redirect request %s", path)
		}
	})
	if user, err := c.CurrentUser(t.Context()); err != nil || user.ID != 42 {
		t.Fatalf("same-origin redirect: user = %+v, err = %v", user, err)
	}
	for _, tc := range []struct{ endpoint, message string }{
		{"/redirect", "configured origin"}, {"/outside", "REST API path"},
		{"/side-effect", "human confirmation"}, {"/conversation", "human confirmation"},
	} {
		_, err := c.get(t.Context(), c.apiURL(tc.endpoint, nil))
		if err == nil || !strings.Contains(err.Error(), tc.message) || strings.Contains(err.Error(), testToken) {
			t.Errorf("redirect from %s returned %v", tc.endpoint, err)
		}
	}
	if externalRequests.Load() != 0 {
		t.Fatal("redirect sent a cross-origin request")
	}
}

func TestRequestCancellationAndTimeout(t *testing.T) {
	t.Run("explicit cancellation", func(t *testing.T) {
		started := make(chan struct{})
		c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
			close(started)
			<-r.Context().Done()
		})
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		go func() {
			select {
			case <-started:
				cancel()
			case <-ctx.Done():
			}
		}()
		if _, err := c.CurrentUser(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled request returned %v", err)
		}
	})
	t.Run("timeout while reading body", func(t *testing.T) {
		c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
			fmt.Fprint(w, `{"id":1,`)
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		})
		if c.http.Timeout != 30*time.Second {
			t.Fatalf("default timeout = %v", c.http.Timeout)
		}
		c.http.Timeout = 250 * time.Millisecond
		_, err := c.CurrentUser(t.Context())
		var failure *Error
		if !errors.As(err, &failure) || failure.Kind != ConnectionError || !strings.Contains(err.Error(), "timed out") {
			t.Fatalf("timed out request returned %v", err)
		}
	})
}
