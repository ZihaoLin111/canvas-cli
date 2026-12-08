package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"

	"canvas-cli/internal/canvas"
	"canvas-cli/internal/config"
)

func TestAPICommandOutput(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/courses/1234/modules" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Query().Get("page") == "2" {
			io.WriteString(w, `[{"name":"second"}]`)
			return
		}
		if !reflect.DeepEqual(r.URL.Query()["include[]"], []string{"items", "a,b=c&d"}) {
			t.Errorf("query = %v", r.URL.Query())
		}
		w.Header().Set("Link", "<?page=2>; rel=next")
		io.WriteString(w, " [ { \"id\" : 12345678901234567890123 } ] \n")
	}))
	defer server.Close()
	load := func() (config.Config, error) {
		return config.Config{BaseURL: server.URL, APIToken: "mock-api-token"}, nil
	}
	for _, tc := range []struct {
		flags []string
		want  string
	}{
		{nil, "[\n  {\n    \"id\": 12345678901234567890123\n  }\n]\n"},
		{[]string{"--raw"}, "[{\"id\":12345678901234567890123}]\n"},
		{[]string{"--json"}, "[{\"id\":12345678901234567890123}]\n"},
		{[]string{"--paginate", "--raw", "-X", "GET"}, "[{\"id\":12345678901234567890123},{\"name\":\"second\"}]\n"},
	} {
		var out, diagnostics bytes.Buffer
		args := append([]string{"api", "/api/v1/courses/1234/modules", "-q", "include[]=items", "--query=include[]=a,b=c&d"}, tc.flags...)
		code := run(t.Context(), args, nil, &out, &diagnostics, load, server.Client())
		if code != 0 || diagnostics.Len() != 0 || out.String() != tc.want {
			t.Errorf("%v: exit = %d, stdout = %q, stderr = %q", tc.flags, code, &out, &diagnostics)
		}
	}
	if requests.Load() != 5 {
		t.Fatalf("requests = %d, want 5", requests.Load())
	}
}

func TestAPICommandRefusesPipedConfirmation(t *testing.T) {
	var requests atomic.Int32
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		io.WriteString(w, `{"id":56}`)
	}))
	defer server.Close()
	load := func() (config.Config, error) {
		return config.Config{BaseURL: server.URL, APIToken: "mock-secret-value"}, nil
	}
	var out, diagnostics bytes.Buffer
	code := run(t.Context(), []string{"api", "/api/v1/conversations/56", "--raw"}, strings.NewReader("yes\n"), &out, &diagnostics, load, server.Client())
	if code != 1 || out.Len() != 0 || !strings.Contains(diagnostics.String(), "interactive terminal") || requests.Load() != 0 {
		t.Fatalf("piped approval: exit = %d, stdout = %q, stderr = %q, requests = %d", code, &out, &diagnostics, requests.Load())
	}
	diagnostics.Reset()
	code = run(t.Context(), []string{"api", "/api/v1/conversations/56", "-q", "auto_mark_as_read=false", "--raw"}, nil, &out, &diagnostics, load, server.Client())
	if code != 0 || out.String() != "{\"id\":56}\n" || diagnostics.Len() != 0 || requests.Load() != 1 {
		t.Fatalf("read-only flag: exit = %d, stdout = %q, stderr = %q, requests = %d", code, &out, &diagnostics, requests.Load())
	}

	for _, path := range []string{server.URL + "/api/v1/courses", "/api/v1/courses?access_token=mock-secret-value"} {
		out.Reset()
		diagnostics.Reset()
		code = run(t.Context(), []string{"api", path}, nil, &out, &diagnostics, load, server.Client())
		if code != 2 || out.Len() != 0 || diagnostics.Len() == 0 || strings.Contains(diagnostics.String(), "mock-secret-value") || requests.Load() != 1 {
			t.Fatalf("unsafe arguments: exit = %d, stdout = %q, stderr = %q", code, &out, &diagnostics)
		}
	}
}

func TestAPIHelpAndBadFlags(t *testing.T) {
	load := func() (config.Config, error) {
		t.Fatal("help or malformed flags loaded configuration")
		return config.Config{}, nil
	}
	var out, diagnostics bytes.Buffer
	if code := run(t.Context(), []string{"api", "--help"}, nil, &out, &diagnostics, load, nil); code != 0 || diagnostics.Len() != 0 {
		t.Fatalf("help exit = %d, stderr = %q", code, &diagnostics)
	}
	for _, want := range []string{"GET only", "--query", "--paginate", "--raw", "--json", "include[]=syllabus_body", "per_page=50"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("help missing %q", want)
		}
	}
	for _, args := range [][]string{{"api", "/api/v1/courses", "-X", "POST"}, {"api", "/api/v1/courses", "-q", "mock-secret"},
		{"api", "/api/v1/courses", "--yes"}, {"api", "/api/v1/courses", "extra"}, {"api", "/api/v1/courses", "-X", ""}} {
		out.Reset()
		diagnostics.Reset()
		if code := run(t.Context(), args, nil, &out, &diagnostics, load, nil); code != 2 || out.Len() != 0 ||
			diagnostics.Len() == 0 || strings.Contains(diagnostics.String(), "mock-secret") {
			t.Errorf("invalid args exit = %d, stdout = %q, stderr = %q", code, &out, &diagnostics)
		}
	}
}

func TestAPIConfirmationAnswers(t *testing.T) {
	effect := canvas.SideEffect{Path: "/api/v1/conversations/56", Effect: "can mark the conversation as read"}
	for _, tc := range []struct {
		input string
		yes   bool
	}{
		{"y\n", true}, {" Yes \n", true}, {"n\n", false}, {"\n", false}, {"yes please\n", false}, {"", false}, {"yes", false},
	} {
		t.Run(fmt.Sprintf("%q", tc.input), func(t *testing.T) {
			var diagnostics bytes.Buffer
			got := askAPIConfirmation(strings.NewReader(tc.input), &diagnostics)(t.Context(), effect)
			if got != tc.yes || !strings.Contains(diagnostics.String(), "GET "+effect.Path+" "+effect.Effect) ||
				!strings.Contains(diagnostics.String(), "[y/N]") {
				t.Fatalf("answer = %v, prompt = %q", got, &diagnostics)
			}
		})
	}
}

func TestAPIConfirmationCanBeInterrupted(t *testing.T) {
	input, writer := io.Pipe()
	defer input.Close()
	defer writer.Close()
	started := make(chan struct{})
	confirm := askAPIConfirmation(&notifyRead{Reader: input, started: started}, io.Discard)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	result := make(chan bool, 1)
	go func() { result <- confirm(ctx, canvas.SideEffect{}) }()
	<-started
	cancel()
	if <-result {
		t.Fatal("canceled confirmation was accepted")
	}
}

type notifyRead struct {
	io.Reader
	started chan struct{}
}

func (r *notifyRead) Read(p []byte) (int, error) {
	close(r.started)
	return r.Reader.Read(p)
}
