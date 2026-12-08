package canvas

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestDownloadFilesIncremental(t *testing.T) {
	var transfers atomic.Int32
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer "+testToken {
			t.Error("expected authenticated GET on Canvas")
		}
		switch r.URL.Path {
		case "/api/v1/courses/7/files":
			if r.URL.Query().Get("page") == "2" {
				io.WriteString(w, `[{"id":4,"display_name":"Notes-3.pdf","folder_id":30,"size":4}]`)
				return
			}
			w.Header().Set("Link", "<?page=2>; rel=next")
			io.WriteString(w, `[
			  {"id":1,"display_name":"root.txt","size":4,"folder_id":10,"url":"/files/1/download"},
			  {"id":3,"display_name":"notes.pdf","size":3,"folder_id":30,"url":"/files/3/download"},
			  {"id":2,"display_name":"Notes.pdf","size":5,"folder_id":30,"url":"/files/2/download"}
			]`)
		case "/api/v1/courses/7/folders":
			if r.URL.Query().Get("page") == "2" {
				io.WriteString(w, `[{"id":30,"parent_folder_id":20,"name":"Week 1"}]`)
				return
			}
			w.Header().Set("Link", "<?page=2>; rel=next")
			io.WriteString(w, `[{"id":10,"name":"course files","parent_folder_id":null},{"id":20,"parent_folder_id":10,"name":"Lectures"}]`)
		case "/files/2/download":
			transfers.Add(1)
			io.WriteString(w, "fresh")
		case "/files/3/download":
			transfers.Add(1)
			io.WriteString(w, "dup")
		case "/courses/7/files/4/download":
			transfers.Add(1)
			io.WriteString(w, "real")
		default:
			t.Errorf("unexpected request %s", r.URL.Path)
			w.WriteHeader(500)
		}
	})
	out := t.TempDir()
	putLocal(t, out, "root.txt", "keep")
	putLocal(t, out, "unrelated.txt", "preserved")
	putLocal(t, out, "Lectures/Week 1/Notes.pdf", "old")
	result, err := c.DownloadFiles(t.Context(), 7, DownloadOptions{OutDir: out})
	if err != nil || result.Downloaded != 3 || result.Skipped != 1 || result.Failed != 0 || transfers.Load() != 3 {
		t.Fatalf("first sync = %+v, transfers = %d, err = %v", result, transfers.Load(), err)
	}
	for path, content := range map[string]string{
		"root.txt": "keep", "unrelated.txt": "preserved", "Lectures/Week 1/Notes.pdf": "fresh",
		"Lectures/Week 1/notes-3-2.pdf": "dup", "Lectures/Week 1/Notes-3.pdf": "real",
	} {
		assertLocal(t, out, path, content)
	}
	result, err = c.DownloadFiles(t.Context(), 7, DownloadOptions{OutDir: out})
	if err != nil || result.Downloaded != 0 || result.Skipped != 4 || result.Failed != 0 || transfers.Load() != 3 {
		t.Fatalf("second sync = %+v, transfers = %d, err = %v", result, transfers.Load(), err)
	}
	noPartialFiles(t, out)
}

func TestDownloadFailuresPreserveFiles(t *testing.T) {
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/courses/7/files":
			io.WriteString(w, `[
			  {"id":1,"display_name":"../outside.pdf","folder_id":10,"size":9},
			  {"id":2,"display_name":"linked.pdf","folder_id":10,"size":9},
			  {"id":3,"display_name":"inside.pdf","folder_id":20,"size":9},
			  {"id":4,"display_name":"incomplete.pdf","folder_id":10,"size":9,"url":"/files/4/download"},
			  {"id":5,"display_name":"oversized.pdf","folder_id":10,"size":2,"url":"/files/5/download"},
			  {"id":6,"display_name":"complete.pdf","folder_id":10,"size":2,"url":"/files/6/download"}
			]`)
		case "/api/v1/courses/7/folders":
			io.WriteString(w, `[{"id":10,"name":"course files"},{"id":20,"parent_folder_id":10,"name":"linked-dir"}]`)
		case "/files/4/download", "/files/5/download":
			w.WriteHeader(http.StatusOK)
			w.(http.Flusher).Flush() // Force a streamed response without Content-Length.
			io.WriteString(w, "short")
		case "/files/6/download":
			io.WriteString(w, "ok")
		default:
			t.Errorf("unsafe destination triggered HTTP request %s", r.URL.Path)
			w.WriteHeader(500)
		}
	})
	out := filepath.Join(t.TempDir(), "out")
	putLocal(t, out, "incomplete.pdf", "old")
	putLocal(t, out, "oversized.pdf", "old")
	external := t.TempDir()
	putLocal(t, external, "outside.pdf", "external")
	for name, target := range map[string]string{"linked-dir": external, "linked.pdf": filepath.Join(external, "outside.pdf")} {
		if err := os.Symlink(target, filepath.Join(out, name)); err != nil {
			t.Fatal(err)
		}
	}
	result, err := c.DownloadFiles(t.Context(), 7, DownloadOptions{OutDir: out})
	if err != nil || result.Downloaded != 1 || result.Failed != 5 || len(result.Errors) != 5 {
		t.Fatalf("partial sync = %+v, %v", result, err)
	}
	for i, failure := range result.Errors {
		if failure.FileID != int64(i+1) {
			t.Errorf("failures out of order: %+v", result.Errors)
		}
	}
	assertLocal(t, external, "outside.pdf", "external")
	if _, err := os.Stat(filepath.Join(external, "inside.pdf")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("unexpected file outside the download root: %v", err)
	}
	assertLocal(t, out, "incomplete.pdf", "old")
	assertLocal(t, out, "oversized.pdf", "old")
	assertLocal(t, out, "complete.pdf", "ok")
	noPartialFiles(t, out)
}

func TestDownloadCancellationRemovesPartialFile(t *testing.T) {
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/courses/7/files":
			io.WriteString(w, `[{"id":1,"display_name":"slow.pdf","folder_id":10,"size":20,"url":"/files/1/download"}]`)
		case "/api/v1/courses/7/folders":
			io.WriteString(w, `[{"id":10,"name":"course files"}]`)
		case "/files/1/download":
			io.WriteString(w, "started")
			w.(http.Flusher).Flush()
			<-r.Context().Done()
		default:
			w.WriteHeader(404)
		}
	})
	out := t.TempDir()
	putLocal(t, out, "slow.pdf", "original")
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := c.DownloadFiles(ctx, 7, DownloadOptions{OutDir: out})
		done <- err
	}()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		partials, err := filepath.Glob(filepath.Join(out, ".canvas-*.part"))
		if err != nil {
			t.Fatal(err)
		}
		if len(partials) != 0 {
			break
		}
		select {
		case <-ticker.C:
		case err := <-done:
			t.Fatalf("sync finished before writing a partial file: %v", err)
		case <-ctx.Done():
			t.Fatal("download did not create a partial file")
		}
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("sync after cancellation returned %v", err)
	}
	assertLocal(t, out, "slow.pdf", "original")
	noPartialFiles(t, out)
}

func TestDownloadWorkerLimit(t *testing.T) {
	const files = 8
	started := make(chan struct{}, files)
	release := make(chan struct{})
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/courses/7/files":
			fmt.Fprint(w, "[")
			for id := 1; id <= files; id++ {
				if id > 1 {
					fmt.Fprint(w, ",")
				}
				fmt.Fprintf(w, `{"id":%d,"display_name":"%d.pdf","folder_id":10,"size":1,"url":"/files/%d/download"}`, id, id, id)
			}
			fmt.Fprint(w, "]")
		case "/api/v1/courses/7/folders":
			io.WriteString(w, `[{"id":10,"name":"course files"}]`)
		default:
			started <- struct{}{}
			select {
			case <-release:
				io.WriteString(w, "1")
			case <-r.Context().Done():
			}
		}
	})
	out := t.TempDir()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		result, err := c.DownloadFiles(ctx, 7, DownloadOptions{OutDir: out})
		if err == nil && result.Downloaded != files {
			err = fmt.Errorf("sync result = %+v", result)
		}
		done <- err
	}()
	for range 4 {
		select {
		case <-started:
		case <-ctx.Done():
			t.Fatal("four downloads did not run concurrently")
		}
	}
	select {
	case <-started:
		t.Error("a fifth transfer started before the first four finished")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func putLocal(t *testing.T, root, path, content string) {
	t.Helper()
	path = filepath.Join(root, filepath.FromSlash(path))
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func assertLocal(t *testing.T, root, path, content string) {
	t.Helper()
	got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
	if err != nil || string(got) != content {
		t.Errorf("%s = %q, %v; want %q", path, got, err, content)
	}
}

func noPartialFiles(t *testing.T, root string) {
	t.Helper()
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(entry.Name(), ".canvas-") {
			t.Errorf("temporary file remains after sync: %s", path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}
