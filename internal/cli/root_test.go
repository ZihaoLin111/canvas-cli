package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"canvas-cli/internal/config"
)

func TestHelpAndVersionWithoutConfig(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{}, "Query Canvas LMS"},
		{[]string{"--help"}, "--json"},
		{[]string{"auth", "--help"}, "check"},
		{[]string{"auth", "check", "--help"}, "canvas auth check --json"},
		{[]string{"help", "auth", "check"}, "canvas auth check --json"},
		{[]string{"--version"}, "0.1.0-dev"},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			load := func() (config.Config, error) {
				t.Fatal("help or version loaded configuration")
				return config.Config{}, nil
			}
			var out, diagnostics bytes.Buffer
			if code := run(t.Context(), tc.args, nil, &out, &diagnostics, load, nil); code != 0 || !strings.Contains(out.String(), tc.want) || diagnostics.Len() != 0 {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, &out, &diagnostics)
			}
		})
	}
}

func TestAuthOutputAndExits(t *testing.T) {
	const token = "mock-secret-token"
	var requests atomic.Int32
	for _, tc := range []struct {
		name, body, output, message string
		args                        []string
		status, code                int
	}{
		{"text", `{"id":42,"name":"Student","email":"s@example.edu"}`, "Authenticated as Student\nEmail: s@example.edu\n", "", []string{"auth", "check"}, 200, 0},
		{"JSON", `{"id":42,"name":"Student","token":"mock-secret-token","other":{}}`, "{\"id\":42,\"name\":\"Student\",\"email\":null}\n", "", []string{"--json", "auth", "check"}, 200, 0},
		{"401 stays off stdout", token, "", "invalid or expired", []string{"auth", "check", "--json"}, 401, 3},
		{"403", token, "", "permissions", []string{"auth", "check"}, 403, 3},
		{"500", token, "", "server error", []string{"auth", "check"}, 500, 4},
		{"malformed profile", token, "", "unexpected JSON", []string{"auth", "check"}, 200, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.Method != "GET" || r.URL.Path != "/api/v1/users/self" || r.Header.Get("Authorization") != "Bearer "+token {
					t.Error("incorrect profile request")
				}
				w.WriteHeader(tc.status)
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			load := func() (config.Config, error) {
				return config.Config{BaseURL: server.URL, APIToken: token}, nil
			}
			var out, diagnostics bytes.Buffer
			code := run(t.Context(), tc.args, nil, &out, &diagnostics, load, server.Client())
			if code != tc.code || out.String() != tc.output || strings.Contains(out.String()+diagnostics.String(), token) ||
				(tc.message == "" && diagnostics.Len() > 0) || !strings.Contains(diagnostics.String(), tc.message) {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, &out, &diagnostics)
			}
		})
	}
	if requests.Load() != 6 {
		t.Fatalf("profile requests = %d, want 6", requests.Load())
	}
}

func TestArgumentsNeverEchoCredentials(t *testing.T) {
	const secret = "mock-secret-token"
	for _, args := range [][]string{
		{secret}, {"auth", secret}, {"auth", "check", secret},
		{"auth", "check", "--token=" + secret}, {"auth", "check", "--json=" + secret},
		{"help", secret}, {"help", "auth", "check", secret}, {"__complete", "--token=" + secret, ""},
	} {
		var out, diagnostics bytes.Buffer
		load := func() (config.Config, error) {
			t.Fatal("invalid arguments loaded configuration")
			return config.Config{}, nil
		}
		if code := run(t.Context(), args, nil, &out, &diagnostics, load, nil); code != 2 || out.Len() != 0 || strings.Contains(diagnostics.String(), secret) {
			t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, &out, &diagnostics)
		}
	}
}

func TestConfigAndInterruptExits(t *testing.T) {
	var out, diagnostics bytes.Buffer
	args := []string{"auth", "check"}
	missing := func() (config.Config, error) {
		return config.Config{}, errors.New("CANVAS_API_TOKEN is required")
	}
	if code := run(t.Context(), args, nil, &out, &diagnostics, missing, nil); code != 2 || out.Len() != 0 || !strings.Contains(diagnostics.String(), "CANVAS_API_TOKEN is required") {
		t.Fatalf("config exit = %d, stdout = %q, stderr = %q", code, &out, &diagnostics)
	}

	diagnostics.Reset()
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	load := func() (config.Config, error) {
		return config.Config{BaseURL: "https://canvas.example.edu", APIToken: "mock-token"}, nil
	}
	if code := run(ctx, args, nil, &out, &diagnostics, load, nil); code != 130 || out.Len() != 0 || !strings.Contains(diagnostics.String(), "interrupted") {
		t.Fatalf("interrupt exit = %d, stdout = %q, stderr = %q", code, &out, &diagnostics)
	}
}
