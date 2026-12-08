package canvas

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"testing"
)

func TestListFiles(t *testing.T) {
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/v1/courses/7/files" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
		}
		if r.URL.Query().Get("page") == "2" {
			io.WriteString(w, `[{"id":2,"filename":"Alpha.pdf","size":0}]`)
			return
		}
		if r.URL.Query().Get("per_page") != "100" {
			t.Error("missing initial per_page")
		}
		w.Header().Set("Link", "<?page=2>; rel=next")
		io.WriteString(w, `[{"id":7,"display_name":"Lecture.pdf","filename":"content.pdf","size":4096,"updated_at":"2026-12-08T12:00:00Z","url":"https://storage.example.edu/file?signature=mock-secret"}]`)
	})
	files, err := c.ListFiles(t.Context(), 7)
	if err != nil || len(files) != 2 {
		t.Fatalf("files = %+v, %v", files, err)
	}
	if files[0].ID != 2 || files[0].Name != "Alpha.pdf" || files[0].Size == nil || *files[0].Size != 0 ||
		files[1].ID != 7 || files[1].Name != "Lecture.pdf" || *files[1].Size != 4096 || files[1].UpdatedAt == nil {
		t.Fatalf("unexpected file metadata: %+v", files)
	}
}

func TestPlanDownloadNames(t *testing.T) {
	folders := []folderResponse{
		{ID: 30, ParentID: 10, Name: "units"}, {ID: 20, ParentID: 10, Name: "Units"}, {ID: 10, Name: "course files"},
		{ID: 70, ParentID: 10, Name: "../unsafe"}, {ID: 80, ParentID: 81, Name: "Cycle"}, {ID: 81, ParentID: 80, Name: "Cycle"},
	}
	tests := []struct {
		folder int64
		name   string
		want   string
	}{
		{10, "Units", "Units-1"},
		{20, "Café.pdf", "Units/Café.pdf"},
		{20, "Cafe\u0301.pdf", "Units/Cafe\u0301-3-2.pdf"},
		{20, "Cafe\u0301-3.pdf", "Units/Cafe\u0301-3.pdf"},
		{30, ".notes", "units-30/.notes"},
		{30, ".Notes", "units-30/.Notes-6"},
		{10, "/outside.pdf", ""},
		{10, "../outside.pdf", ""},
		{10, "C:\\outside.pdf", ""},
		{70, "hidden.pdf", ""},
		{81, "cycle.pdf", ""},
		{999, "orphan.pdf", ""},
	}
	rows := make([]fileResponse, 0, len(tests))
	for i, tc := range tests {
		rows = append(rows, fileResponse{ID: int64(i + 1), FolderID: tc.folder, DisplayName: tc.name})
	}
	jobs := planDownloads(rows, folders)
	for i, tc := range tests {
		t.Run(fmt.Sprintf("%d_%s", i, tc.name), func(t *testing.T) {
			job := jobs[i]
			if job.path != filepath.FromSlash(tc.want) || (job.err != nil) != (tc.want == "") {
				t.Errorf("path = %q, error = %v, want %q", job.path, job.err, tc.want)
			}
		})
	}
}
