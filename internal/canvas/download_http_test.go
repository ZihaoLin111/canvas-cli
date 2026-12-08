package canvas

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

func TestFileDownloadsKeepCredentialsOnCanvas(t *testing.T) {
	var storageRequests, canvasTransfers atomic.Int32
	storage := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		storageRequests.Add(1)
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "" ||
			r.Header.Get("Referer") != "" || r.Header.Get("Cookie") != "" {
			t.Error("external storage received credential or request metadata")
		}
		if r.URL.Query().Get("signature") != "signed-storage" || r.Header.Get("Accept-Encoding") != "identity" {
			t.Error("download did not preserve the signed query or original encoding")
		}
		io.WriteString(w, "ok")
	}))
	defer storage.Close()
	location := storage.URL + "/objects/file?signature=signed-storage"
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/courses/7/files":
			fmt.Fprintf(w, `[
			  {"id":1,"display_name":"redirect.pdf","folder_id":10,"size":2,"url":"/files/1/download?verifier=private-verifier"},
			  {"id":2,"display_name":"external.pdf","folder_id":10,"size":2,"url":%q},
			  {"id":3,"display_name":"insecure.pdf","folder_id":10,"size":2,"url":"/files/3/download"},
			  {"id":4,"display_name":"unsafe.pdf","folder_id":10,"size":2,"url":"/files/4/download"}
			]`, location)
		case "/api/v1/courses/7/folders":
			io.WriteString(w, `[{"id":10,"name":"course files"}]`)
		case "/files/1/download":
			if r.Header.Get("Authorization") != "Bearer "+testToken || r.URL.Query().Get("verifier") != "private-verifier" {
				t.Error("Canvas download lost the bearer header or verifier")
			}
			if canvasTransfers.Add(1) == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			http.Redirect(w, r, location, http.StatusFound)
		case "/files/3/download":
			http.Redirect(w, r, strings.Replace(location, "https://", "http://", 1), http.StatusFound)
		case "/files/4/download":
			http.Redirect(w, r, "/api/v1/courses/7/folders/media", http.StatusFound)
		default:
			t.Errorf("unexpected Canvas download request: %s", r.URL.Path)
			w.WriteHeader(500)
		}
	})
	// A caller's cookie jar is for API calls and must not be copied to storage.
	c.http.Jar = &testDownloadJar{cookie: &http.Cookie{Name: "session", Value: testToken}}
	out := t.TempDir()
	result, err := c.DownloadFiles(t.Context(), 7, DownloadOptions{OutDir: out})
	if err != nil || result.Downloaded != 2 || result.Failed != 2 || storageRequests.Load() != 2 || canvasTransfers.Load() != 2 {
		t.Fatalf("sync = %+v, Canvas transfer attempts = %d, storage requests = %d, err = %v",
			result, canvasTransfers.Load(), storageRequests.Load(), err)
	}
	if !strings.Contains(result.Errors[0].Message, "HTTPS") || !strings.Contains(result.Errors[1].Message, "requested file") {
		t.Fatalf("unexpected unsafe URL errors %+v", result.Errors)
	}
	assertLocal(t, out, "redirect.pdf", "ok")
	assertLocal(t, out, "external.pdf", "ok")
}

type testDownloadJar struct{ cookie *http.Cookie }

func (j *testDownloadJar) Cookies(*url.URL) []*http.Cookie     { return []*http.Cookie{j.cookie} }
func (j *testDownloadJar) SetCookies(*url.URL, []*http.Cookie) {}

func TestDownloadRootRejectsSymlink(t *testing.T) {
	target := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	root, err := openDownloadRoot(link + string(filepath.Separator))
	if err == nil {
		root.Close()
		t.Fatal("accepted a symlink as the output directory")
	}
}
