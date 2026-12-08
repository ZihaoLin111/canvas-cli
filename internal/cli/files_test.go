package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"canvas-cli/internal/config"
)

func TestFilesCommand(t *testing.T) {
	const secret = "mock-private-signature"
	var fileQueries, folderQueries, downloads atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/courses/7/files":
			fileQueries.Add(1)
			io.WriteString(w, `[{"id":1,"display_name":"course.pdf","folder_id":10,"size":2048,"updated_at":"2026-12-08T12:00:00Z","url":"/files/1/download?verifier=mock-private-signature"}]`)
		case "/api/v1/courses/7/folders":
			folderQueries.Add(1)
			io.WriteString(w, `[{"id":10,"name":"course files"}]`)
		case "/files/1/download":
			if downloads.Add(1) == 1 {
				http.Error(w, secret, 503)
			} else {
				io.WriteString(w, strings.Repeat("a", 2048))
			}
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	load := func() (config.Config, error) {
		return config.Config{BaseURL: server.URL, APIToken: "mock-token"}, nil
	}
	outDir := filepath.Join(t.TempDir(), "Course files")
	for _, tc := range []struct {
		name string
		args []string
		code int
		want string
	}{
		{"list JSON", []string{"files", "--course", "7", "--json"}, 0, `[{"id":1,"name":"course.pdf","size":2048,"updated_at":"2026-12-08T12:00:00Z"}]`},
		{"list table", []string{"files", "--course", "7"}, 0, "2.0 KiB"},
		{"partial", []string{"files", "--course", "7", "--download", "--out", outDir, "--json"}, 1,
			`{"downloaded":0,"skipped":0,"failed":1,"errors":[{"file_id":1,"message":"Canvas returned a server error (HTTP 503)"}]}`},
		{"complete", []string{"files", "--course", "7", "--download", "--out", outDir, "--json"}, 0,
			`{"downloaded":1,"skipped":0,"failed":0,"errors":[]}`},
		{"incremental", []string{"files", "--course", "7", "--download", "--out", outDir, "--json"}, 0,
			`{"downloaded":0,"skipped":1,"failed":0,"errors":[]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, diagnostics bytes.Buffer
			code := run(t.Context(), tc.args, nil, &out, &diagnostics, load, server.Client())
			if code != tc.code || strings.Contains(out.String()+diagnostics.String(), secret) ||
				(code == 0 && diagnostics.Len() != 0) || (code == 1 && !strings.Contains(diagnostics.String(), "file 1")) {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, &out, &diagnostics)
			}
			if tc.name == "list table" {
				if !strings.Contains(out.String(), tc.want) {
					t.Fatalf("table = %q, want %q", &out, tc.want)
				}
			} else if !json.Valid(out.Bytes()) || out.String() != tc.want+"\n" {
				t.Fatalf("stdout = %q, want %s", &out, tc.want)
			}
		})
	}
	if fileQueries.Load() != 5 || folderQueries.Load() != 3 || downloads.Load() != 2 {
		t.Fatalf("requests: files=%d folders=%d downloads=%d", fileQueries.Load(), folderQueries.Load(), downloads.Load())
	}
	info, err := os.Stat(filepath.Join(outDir, "course.pdf"))
	if err != nil || info.Size() != 2048 {
		t.Fatalf("downloaded file = %v, %v", info, err)
	}
}

func TestFilesHelpAndValidation(t *testing.T) {
	load := func() (config.Config, error) {
		t.Fatal("help or invalid arguments requested configuration")
		return config.Config{}, nil
	}
	var out, diagnostics bytes.Buffer
	if code := run(t.Context(), []string{"files", "--help"}, nil, &out, &diagnostics, load, nil); code != 0 ||
		!strings.Contains(out.String(), "--out") || !strings.Contains(out.String(), "--download") || diagnostics.Len() != 0 {
		t.Fatalf("help exit = %d, stdout = %q, stderr = %q", code, &out, &diagnostics)
	}
	for _, args := range []string{"files", "files --course 0", "files --course 7 --download", "files --course 7 --out missing"} {
		out.Reset()
		diagnostics.Reset()
		if code := run(t.Context(), strings.Fields(args), nil, &out, &diagnostics, load, nil); code != 2 || out.Len() != 0 || diagnostics.Len() == 0 {
			t.Errorf("%q exit = %d, stdout = %q, stderr = %q", args, code, &out, &diagnostics)
		}
	}
}
