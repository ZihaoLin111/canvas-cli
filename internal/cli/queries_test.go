package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"canvas-cli/internal/config"
)

func TestPhaseTwoCommands(t *testing.T) {
	const token = "mock-phase2-secret"
	due := time.Now().UTC().Add(24 * time.Hour).Truncate(time.Second).Format(time.RFC3339)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+token {
			t.Error("expected read-only authenticated request")
		}
		switch r.URL.Path {
		case "/api/v1/courses":
			switch r.URL.Query().Get("include[]") {
			case "term":
				io.WriteString(w, `[{"id":7,"course_code":"CS","name":"Systems","term":{"name":"Fall"},"syllabus_body":"omit-marker"}]`)
			case "total_scores":
				io.WriteString(w, `[{"id":7,"course_code":"CS","name":"Systems","enrollments":[{"type":"student","computed_current_score":0,"computed_current_grade":null,"unposted_current_score":99}]}]`)
			default:
				io.WriteString(w, `[{"id":7,"course_code":"CS"},{"id":9,"course_code":"BAD"}]`)
			}
		case "/api/v1/users/self/todo":
			io.WriteString(w, "[]")
		case "/api/v1/courses/7/assignments":
			fmt.Fprintf(w, `[
			  {"id":2,"name":"Lab","due_at":%q,"points_possible":10,"description":"<p>%s</p>","submission":{"workflow_state":"unsubmitted"}},
			  {"id":3,"name":"Quiz","due_at":null,"points_possible":10,"submission":{"workflow_state":"graded","graded_at":"2026-12-01T12:00:00Z","score":0,"private":true}}
			]`, due, strings.Repeat("omit-marker", 2000))
		case "/api/v1/courses/7/assignments/2":
			io.WriteString(w, `{"id":2,"name":"Lab","description":"<h3>Read this</h3><p><a href='/files/9'>PDF</a></p><script>omit-marker</script>","submission":{"workflow_state":"unsubmitted"}}`)
		case "/api/v1/courses/9/assignments":
			http.Error(w, token, http.StatusInternalServerError)
		case "/api/v1/courses/42/assignments":
			io.WriteString(w, "[]")
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	load := func() (config.Config, error) {
		return config.Config{BaseURL: server.URL, APIToken: token}, nil
	}
	tests := []struct {
		args           string
		want           string
		wantCode       int
		wantDiagnostic string
	}{
		{"courses --json", `[{"id":7,"code":"CS","name":"Systems","term":"Fall"}]`, 0, ""},
		{"courses", "Systems", 0, ""},
		{"todo", "ASSIGNMENT ID", 1, "course 9"},
		{"todo --days 7 --json", fmt.Sprintf(`[{"course_id":7,"course_code":"CS","assignment_id":2,"title":"Lab","due_at":%q,"status":"unsubmitted"}]`, due), 1, "course 9"},
		{"assignments --course 7", "Quiz", 0, ""},
		{"assignments --course 7 --upcoming --json", fmt.Sprintf(`[{"id":2,"title":"Lab","due_at":%q,"points_possible":10,"status":"unsubmitted","score":null}]`, due), 0, ""},
		{"assignments --course 42 --json", "[]", 0, ""},
		{"assignment 2 --course 7 --json", fmt.Sprintf(`{"id":2,"title":"Lab","due_at":null,"points_possible":null,"status":"unsubmitted","score":null,"description":%q}`, "### Read this\n\n[PDF]("+server.URL+"/files/9)"), 0, ""},
		{"assignment 2 --course 7", "## Description", 0, ""},
		{"grades", "Systems", 0, ""},
		{"grades --json", `[{"course_id":7,"course_code":"CS","course_name":"Systems","current_score":0,"current_grade":null}]`, 0, ""},
		{"grades --course 7", "Quiz", 0, ""},
		{"grades --course 7 --json", `[{"assignment_id":3,"title":"Quiz","graded_at":"2026-12-01T12:00:00Z","score":0,"points_possible":10}]`, 0, ""},
	}
	for _, tc := range tests {
		t.Run(tc.args, func(t *testing.T) {
			var out, diagnostics bytes.Buffer
			code := run(t.Context(), strings.Fields(tc.args), nil, &out, &diagnostics, load, server.Client())
			if code != tc.wantCode || !strings.Contains(diagnostics.String(), tc.wantDiagnostic) ||
				(tc.wantDiagnostic == "" && diagnostics.Len() != 0) || strings.Contains(out.String()+diagnostics.String(), token) ||
				strings.Contains(out.String(), "omit-marker") {
				t.Fatalf("exit = %d, stdout = %q, stderr = %q", code, &out, &diagnostics)
			}
			if strings.Contains(tc.args, "--json") {
				if !json.Valid(out.Bytes()) || out.String() != tc.want+"\n" {
					t.Fatalf("stdout = %q, want compact JSON %s", &out, tc.want)
				}
			} else if !strings.Contains(out.String(), tc.want) {
				t.Fatalf("stdout = %q, want %q", &out, tc.want)
			}
		})
	}
}

func TestQueryHelpAndArgumentValidation(t *testing.T) {
	load := func() (config.Config, error) {
		t.Fatal("help or invalid arguments loaded configuration")
		return config.Config{}, nil
	}
	for _, command := range []string{"courses", "todo", "assignments", "assignment", "grades"} {
		var out, diagnostics bytes.Buffer
		if code := run(t.Context(), []string{command, "--help"}, nil, &out, &diagnostics, load, nil); code != 0 ||
			!strings.Contains(out.String(), "canvas "+command) || !strings.Contains(out.String(), "--json") || diagnostics.Len() != 0 {
			t.Errorf("%s help exit = %d, stdout = %q, stderr = %q", command, code, &out, &diagnostics)
		}
	}
	for _, args := range []string{"todo --days 0", "todo --days -1", "todo --days 9999999", "assignments", "assignment 7",
		"assignment secret --course 7", "grades --course 0", "grades --course -1"} {
		var out, diagnostics bytes.Buffer
		if code := run(t.Context(), strings.Fields(args), nil, &out, &diagnostics, load, nil); code != 2 || out.Len() != 0 ||
			diagnostics.Len() == 0 || strings.Contains(diagnostics.String(), "secret") {
			t.Errorf("%s exit = %d, stdout = %q, stderr = %q", strings.Split(args, " ")[0], code, &out, &diagnostics)
		}
	}
}
