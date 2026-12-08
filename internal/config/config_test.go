package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	const global = "base_url: https://global.example.edu/\napi_token: mock-global\n"
	const local = "CANVAS_BASE_URL=https://local.example.edu/\nCANVAS_API_TOKEN=mock-local\n"
	tests := []struct {
		name   string
		yaml   string
		dotenv string
		env    map[string]string
		want   Config
		err    string
	}{
		{name: "YAML", yaml: global, want: Config{"https://global.example.edu", "mock-global"}},
		{name: "dotenv", dotenv: local, want: Config{"https://local.example.edu", "mock-local"}},
		{name: "environment", env: map[string]string{baseURLKey: "https://env.example.edu/", tokenKey: "mock-env"}, want: Config{"https://env.example.edu", "mock-env"}},
		{name: "environment wins", yaml: global, dotenv: local, env: map[string]string{baseURLKey: "https://env.example.edu", tokenKey: "mock-env"}, want: Config{"https://env.example.edu", "mock-env"}},
		{name: "dotenv wins", yaml: global, dotenv: local, want: Config{"https://local.example.edu", "mock-local"}},
		{name: "merge fields", yaml: global, dotenv: "CANVAS_API_TOKEN=mock-local", env: map[string]string{baseURLKey: "https://env.example.edu"}, want: Config{"https://env.example.edu", "mock-local"}},
		{name: "same origin", yaml: global, dotenv: "CANVAS_BASE_URL=https://GLOBAL.example.edu:443", want: Config{"https://GLOBAL.example.edu:443", "mock-global"}},
		{name: "matching global origin", yaml: global, dotenv: "CANVAS_BASE_URL=https://global.example.edu", env: map[string]string{tokenKey: "mock-env"}, want: Config{"https://global.example.edu", "mock-env"}},
		{name: "local origin conflict YAML", yaml: global, dotenv: "CANVAS_BASE_URL=https://local.example.edu", err: "inherited token"},
		{name: "local origin conflict env", dotenv: local, env: map[string]string{tokenKey: "mock-env"}, err: "inherited token"},
		{name: "different port", yaml: global, dotenv: "CANVAS_BASE_URL=https://global.example.edu:8443", err: "inherited token"},
		{name: "missing files", err: "CANVAS_BASE_URL is required"},
		{name: "missing token", dotenv: "CANVAS_BASE_URL=https://local.example.edu", err: "CANVAS_API_TOKEN is required"},
		{name: "empty env overrides", dotenv: local, env: map[string]string{tokenKey: ""}, err: "CANVAS_API_TOKEN is required"},
		{name: "malformed dotenv", dotenv: "CANVAS_API_TOKEN=\"mock-secret", err: "could not read .env"},
		{name: "malformed YAML", yaml: "api_token: [mock-secret", err: "invalid YAML"},
		{name: "extra YAML document", yaml: global + "---\napi_token: mock-secret\n", err: "invalid YAML"},
		{name: "HTTP rejected", env: map[string]string{baseURLKey: "http://local.example.edu", tokenKey: "mock-env"}, err: "valid HTTPS"},
		{name: "embedded credentials rejected", env: map[string]string{baseURLKey: "https://user:mock-secret@local.example.edu", tokenKey: "mock-env"}, err: "valid HTTPS"},
		{name: "URL query rejected", env: map[string]string{baseURLKey: "https://local.example.edu?access_token=mock-secret", tokenKey: "mock-env"}, err: "valid HTTPS"},
		{name: "invalid token", env: map[string]string{baseURLKey: "https://local.example.edu", tokenKey: "mock-secret\r\nOther: yes"}, err: "visible ASCII"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			dir, home := t.TempDir(), t.TempDir()
			if tc.yaml != "" {
				writeConfig(t, filepath.Join(home, ".config", "canvas-cli", "config.yaml"), tc.yaml)
			}
			if tc.dotenv != "" {
				writeConfig(t, filepath.Join(dir, ".env"), tc.dotenv)
			}
			got, err := load(dir, home, func(key string) (string, bool) {
				value, ok := tc.env[key]
				return value, ok
			})
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) || strings.Contains(err.Error(), "mock-secret") {
					t.Fatalf("load error = %v, want sanitized error mentioning %q", err, tc.err)
				}
				return
			}
			if err != nil || got != tc.want {
				t.Fatalf("load = %#v, %v, want %#v", got, err, tc.want)
			}
		})
	}
}

func TestLoadReadsExactDotenvWithoutChangingEnvironment(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "project")
	t.Setenv("HOME", t.TempDir())
	t.Setenv(baseURLKey, "")
	t.Setenv(tokenKey, "")
	for _, key := range []string{baseURLKey, tokenKey} {
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	local := "CANVAS_BASE_URL=https://local.example.edu\nCANVAS_API_TOKEN=mock-local"
	for _, file := range []string{filepath.Join(parent, ".env"), filepath.Join(dir, ".env.example"), filepath.Join(dir, ".env.local")} {
		writeConfig(t, file, local)
	}
	t.Chdir(dir)
	if _, err := Load(); err == nil || !strings.Contains(err.Error(), "CANVAS_BASE_URL is required") {
		t.Fatalf("Load with neighboring dotenv files = %v", err)
	}
	writeConfig(t, filepath.Join(dir, ".env"), local)
	got, err := Load()
	if err != nil || got.BaseURL != "https://local.example.edu" || got.APIToken != "mock-local" {
		t.Fatalf("Load = %#v, %v", got, err)
	}
	if _, ok := os.LookupEnv(tokenKey); ok {
		t.Fatal("Load changed the process environment")
	}
}

func writeConfig(t *testing.T, file, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}
