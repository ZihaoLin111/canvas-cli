package canvas

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestListPages(t *testing.T) {
	const nextQuery = "cursor=a,b%3Bz&include%5B%5D=term&include%5B%5D=score"
	var requests atomic.Int32
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Error("missing GET or Bearer authentication")
		}
		switch requests.Add(1) {
		case 1:
			values := r.URL.Query()
			if values.Get("per_page") != "100" || !reflect.DeepEqual(values["include[]"], []string{"term", "score"}) {
				t.Errorf("initial query = %v", values)
			}
			w.Header().Add("Link", `</api/v1/courses?first=1>; rel="first"; title="a,b;c"`)
			w.Header().Add("Link", fmt.Sprintf(`<https://%s/api/v1/courses?%s>; title="stay, here; now"; rel="next alternate", <?last>; rel=last`, r.Host, nextQuery))
			io.WriteString(w, `[1,2]`)
		case 2:
			if r.URL.RawQuery != nextQuery {
				t.Errorf("next query = %q, want opaque query %q", r.URL.RawQuery, nextQuery)
			}
			w.Header().Set("Link", `<?cursor=end>; rel=next`)
			io.WriteString(w, `[3]`)
		case 3:
			if r.URL.RequestURI() != "/api/v1/courses?cursor=end" {
				t.Errorf("relative next request = %s", r.URL.RequestURI())
			}
			io.WriteString(w, `[4]`)
		default:
			t.Error("too many pagination requests")
		}
	})
	query := url.Values{"include[]": {"term", "score"}, "per_page": {"5"}}
	got, err := listPages[int](t.Context(), c, "/courses", query)
	if err != nil || !reflect.DeepEqual(got, []int{1, 2, 3, 4}) || query.Get("per_page") != "5" {
		t.Fatalf("listPages = %v, %v; input query = %v", got, err, query)
	}
}

func TestListPagesErrorsAndEmptyList(t *testing.T) {
	for _, tc := range []struct{ name, link, body, problem string }{
		{"empty", "", "[]", ""},
		{"cycle", "<?per_page=100>; rel=next", "[]", "pagination cycle"},
		{"cross origin", "<https://example.invalid/api/v1/courses>; rel=next", "[]", "configured origin"},
		{"invalid URL", "<?cursor=%zz>; rel=next", "[]", "invalid next-page link"},
		{"ambiguous", "<?page=2>; rel=next, <?page=3>; rel=next", "[]", "ambiguous next-page link"},
		{"null page", "", "null", "JSON array"},
		{"object page", "", "{}", "unexpected JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requests atomic.Int32
			c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if tc.link != "" {
					w.Header().Set("Link", tc.link)
				}
				io.WriteString(w, tc.body)
			})
			got, err := listPages[int](t.Context(), c, "/courses", nil)
			if tc.problem == "" {
				if err != nil || got == nil || len(got) != 0 {
					t.Fatalf("empty list = %v, %v", got, err)
				}
			} else if err == nil || !strings.Contains(err.Error(), tc.problem) {
				t.Fatalf("list error = %v, want %q", err, tc.problem)
			}
			if requests.Load() != 1 {
				t.Fatalf("requests = %d, want 1", requests.Load())
			}
		})
	}
}
