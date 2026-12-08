package canvas

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

func TestSameOriginUsesTheHTTPHostname(t *testing.T) {
	base, err := ParseBaseURL("https://σ.example.edu")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		target string
		want   bool
	}{
		{"https://XN--4XA.example.edu:443", true},
		{"https://ς.example.edu", false},
		{"https://xn--4xa.example.edu:444", false},
	} {
		target, err := url.Parse(tc.target)
		if err != nil || SameOrigin(base, target) != tc.want {
			t.Errorf("SameOrigin(%q) = %v, want %v (parse error %v)", tc.target, SameOrigin(base, target), tc.want, err)
		}
	}
}

func TestGetAPIQueryAndPagination(t *testing.T) {
	const large = "123456789012345678901234567890"
	var requests atomic.Int32
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.Method != http.MethodGet || r.URL.Path != "/canvas/api/v1/courses/7/modules" ||
			r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Error("expected authenticated GET under the configured installation path")
		}
		query := r.URL.Query()
		if query.Get("cursor") == "next+page" {
			if r.URL.RawQuery != "cursor=next%2Bpage" {
				t.Errorf("pagination changed the opaque query %q", r.URL.RawQuery)
			}
			io.WriteString(w, `[{"name":"next","extra":[true]}]`)
			return
		}
		if !slices.Equal(query["include[]"], []string{"term", "items", "test,comma"}) ||
			query.Get("search_term") != "x+y & z=1" || query.Get("per_page") != "50" {
			t.Errorf("unexpected query %v", query)
		}
		w.Header().Set("Link", "<?cursor=next%2Bpage>; rel=next")
		fmt.Fprintf(w, `[{"id":%s,"unknown":{"number":1.20e+12}}]`, large)
	})
	c.base.Path = "/canvas"
	opts := APIOptions{Query: url.Values{
		"include[]": {"items", "test,comma"}, "search_term": {"x+y & z=1"}, "per_page": {"50"},
	}}
	path := "/api/v1/courses/7/modules?include[]=term"
	one, err := c.GetAPI(t.Context(), path, opts)
	want := `[{"id":` + large + `,"unknown":{"number":1.20e+12}}]`
	if err != nil || string(one) != want || requests.Load() != 1 {
		t.Fatalf("single page = %s, %v, requests = %d", one, err, requests.Load())
	}
	opts.Paginate = true
	all, err := c.GetAPI(t.Context(), path, opts)
	want = strings.TrimSuffix(want, "]") + `,{"name":"next","extra":[true]}]`
	if err != nil || string(all) != want || requests.Load() != 3 || len(opts.Query["include[]"]) != 2 {
		t.Fatalf("merged pages = %s, %v, requests = %d", all, err, requests.Load())
	}
}

func TestGetAPIInvalidResponses(t *testing.T) {
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/html":
			io.WriteString(w, "<p>"+testToken+"</p>")
		case "/api/v1/trailing":
			io.WriteString(w, "[] {}")
		case "/api/v1/object":
			io.WriteString(w, `{"id":42}`)
		case "/api/v1/null":
			io.WriteString(w, "null")
		default:
			io.WriteString(w, "[]")
		}
	})
	for _, tc := range []struct {
		endpoint string
		paginate bool
		want     string
		problem  string
	}{
		{"html", false, "", "invalid or unexpected JSON"},
		{"trailing", true, "", "invalid or unexpected JSON"},
		{"object", true, "", "expected a JSON array"},
		{"object", false, `{"id":42}`, ""},
		{"null", true, "", "expected a JSON array"},
		{"null", false, "null", ""},
		{"empty", true, "[]", ""},
	} {
		got, err := c.GetAPI(t.Context(), "/api/v1/"+tc.endpoint, APIOptions{Paginate: tc.paginate})
		if tc.problem != "" {
			if err == nil || !strings.Contains(err.Error(), tc.problem) || strings.Contains(err.Error(), testToken) || len(got) != 0 {
				t.Errorf("%+v returned %s, %v", tc, got, err)
			}
		} else if err != nil || string(got) != tc.want {
			t.Errorf("%+v returned %s, %v", tc, got, err)
		}
	}
}

func TestGetAPIRejectsUnsafeInput(t *testing.T) {
	c, server := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		t.Error("unsafe API input reached Canvas")
	})
	for _, tc := range []struct {
		path string
		opts APIOptions
	}{
		{"/api/v1/courses", APIOptions{Method: "POST"}},
		{"/api/v1/courses", APIOptions{Method: "HEAD"}},
		{server.URL + "/api/v1/courses", APIOptions{}},
		{"//example.invalid/api/v1/courses", APIOptions{}},
		{"api/v1/courses", APIOptions{}},
		{"/api/v2/courses", APIOptions{}},
		{"/api/v1/courses#fragment", APIOptions{}},
		{"/api/v1/x/../courses", APIOptions{}},
		{"/api/v1/%2e%2e/courses", APIOptions{}},
		{"/api/v1/courses%2F7/folders/media", APIOptions{}},
		{"/api/v1/courses%5C7/folders/media", APIOptions{}},
		{"/api/v1/%2563onversations/7", APIOptions{}},
		{"/api/v1/groups/7/folders/media%3Bx", APIOptions{}},
		{"/api/v1/courses?_method=post", APIOptions{}},
		{"/api/v1/courses?%61ccess_token=" + testToken, APIOptions{}},
		{"/api/v1/courses?%2561s_user_id=4", APIOptions{}},
		{"/api/v1/courses?as_user_id%5B%5D=4", APIOptions{}},
		{"/api/v1/courses?x=1;_method=post", APIOptions{}},
		{"/api/v1/courses", APIOptions{Query: url.Values{"extra[X-HTTP-Method-Override]": {"POST"}}}},
		{"/api/v1/courses", APIOptions{Query: url.Values{"Authorization": {testToken}}}},
	} {
		_, err := c.GetAPI(t.Context(), tc.path, tc.opts)
		var policyErr *Error
		if !errors.As(err, &policyErr) || policyErr.Kind != ArgumentError || strings.Contains(err.Error(), testToken) {
			t.Errorf("unsafe input returned %v", err)
		}
	}
}

func TestGetAPIConfirmsKnownSideEffects(t *testing.T) {
	for _, tc := range []struct{ path, shown, effect string }{
		{"/api/v1/conversations/7", "/api/v1/conversations/7", "conversation as read"},
		{"/api/v1/%63onversations/7.json?auto_mark_as_read=false&auto_mark_as_read[]=true", "/api/v1/conversations/7.json", "conversation as read"},
		{"/api/v1/courses/7/folders/me%64ia.json", "/api/v1/courses/7/folders/media.json", "create a media folder"},
		{"/api/v1/groups/7/folders/media", "/api/v1/groups/7/folders/media", "create a media folder"},
		{"/api/v1/sections/7/assignments/8/anonymous_submissions/9?include[]=read_status", "/api/v1/sections/7/assignments/8/anonymous_submissions/9", "submission as read"},
	} {
		t.Run(tc.shown, func(t *testing.T) {
			var requests atomic.Int32
			c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				io.WriteString(w, `{"id":7}`)
			})
			if _, err := c.GetAPI(t.Context(), tc.path, APIOptions{}); err == nil ||
				!strings.Contains(err.Error(), "requires human confirmation") || requests.Load() != 0 {
				t.Fatalf("unattended GET = %v, requests = %d", err, requests.Load())
			}
			for _, allow := range []bool{false, true} {
				callbacks := 0
				get, err := c.GetAPI(t.Context(), tc.path, APIOptions{Confirm: func(_ context.Context, notice SideEffect) bool {
					callbacks++
					if requests.Load() != 0 || notice.Path != tc.shown || !strings.Contains(notice.Effect, tc.effect) {
						t.Errorf("confirmation came at the wrong time or with the wrong notice: %+v", notice)
					}
					return allow
				}})
				if callbacks != 1 {
					t.Fatalf("callback count = %d, want 1", callbacks)
				}
				if !allow && (err == nil || !strings.Contains(err.Error(), "was not confirmed") || requests.Load() != 0) {
					t.Fatalf("refused GET = %v, requests = %d", err, requests.Load())
				}
				if allow && (err != nil || string(get) != `{"id":7}` || requests.Load() != 1) {
					t.Fatalf("approved GET = %s, %v, requests = %d", get, err, requests.Load())
				}
			}
		})
	}
}

func TestGetAPISafeConversation(t *testing.T) {
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `{"id":7}`)
	})
	for _, path := range []string{
		"/api/v1/conversations/7?auto_mark_as_read=false", "/api/v1/conversations/unread_count.json",
		"/api/v1/conversations/batches", "/api/v1/conversations/find_recipients",
	} {
		got, err := c.GetAPI(t.Context(), path, APIOptions{Confirm: func(context.Context, SideEffect) bool {
			t.Fatal("safe conversation request prompted for confirmation")
			return false
		}})
		if err != nil || string(got) != `{"id":7}` {
			t.Fatalf("safe GET = %s, %v", got, err)
		}
	}
}

func TestGetAPIChecksPaginationAndRedirectTargets(t *testing.T) {
	var externalRequests, effects atomic.Int32
	external, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		externalRequests.Add(1)
		io.WriteString(w, "[]")
	})
	offOrigin := external.base.String() + "/api/v1/courses"
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/redirect":
			http.Redirect(w, r, "/api/v1/conversations/7", http.StatusFound)
		case "/api/v1/page":
			w.Header().Set("Link", "</api/v1/conversations/7>; rel=next")
			io.WriteString(w, "[]")
		case "/api/v1/redirect-external":
			http.Redirect(w, r, offOrigin, http.StatusFound)
		case "/api/v1/page-external":
			w.Header().Set("Link", fmt.Sprintf("<%s>; rel=next", offOrigin))
			io.WriteString(w, "[]")
		case "/api/v1/redirect-query":
			http.Redirect(w, r, "/api/v1/conversations/7?access_token="+testToken, http.StatusFound)
		case "/api/v1/page-query":
			w.Header().Set("Link", "<?as_user_id=7>; rel=next")
			io.WriteString(w, "[]")
		case "/api/v1/conversations/7":
			effects.Add(1)
			io.WriteString(w, `[{"id":7}]`)
		default:
			t.Error("unexpected Canvas path")
		}
	})
	for _, tc := range []struct{ path, problem string }{
		{"redirect", "requires human confirmation"},
		{"page", "requires human confirmation"},
		{"redirect-external", "configured origin"},
		{"page-external", "configured origin"},
		{"redirect-query", "override the method"},
		{"page-query", "override the method"},
	} {
		_, err := c.GetAPI(t.Context(), "/api/v1/"+tc.path, APIOptions{Paginate: true})
		if err == nil || !strings.Contains(err.Error(), tc.problem) || strings.Contains(err.Error(), testToken) {
			t.Errorf("%s returned %v", tc.path, err)
		}
	}
	if effects.Load() != 0 || externalRequests.Load() != 0 {
		t.Fatalf("blocked hops reached a server: side effects=%d external=%d", effects.Load(), externalRequests.Load())
	}
	for i, path := range []string{"page", "redirect"} {
		before := int32(i)
		confirm := func(_ context.Context, notice SideEffect) bool {
			if effects.Load() != before || notice.Path != "/api/v1/conversations/7" {
				t.Errorf("confirmed %s after reaching destination", notice.Path)
			}
			return true
		}
		got, err := c.GetAPI(t.Context(), "/api/v1/"+path, APIOptions{Paginate: true, Confirm: confirm})
		if err != nil || effects.Load() != before+1 || string(got) != `[{"id":7}]` {
			t.Errorf("%s approved GET = %s, %v", path, got, err)
		}
	}
}

func TestGetAPIRetryNeedsAnotherConfirmation(t *testing.T) {
	var requests atomic.Int32
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(429)
	})
	var confirmations int
	_, err := c.GetAPI(t.Context(), "/api/v1/conversations/7", APIOptions{Confirm: func(context.Context, SideEffect) bool {
		confirmations++
		return confirmations == 1
	}})
	if confirmations != 2 || requests.Load() != 1 || err == nil || !strings.Contains(err.Error(), "was not confirmed") {
		t.Fatalf("confirmations = %d, requests = %d, err = %v", confirmations, requests.Load(), err)
	}
}
