package canvas

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

type downloadJob struct {
	file fileResponse
	path string
	err  error
}

type directoryContents struct {
	folders []folderResponse
	files   []int
}

// planDownloads assigns destinations before any worker starts writing. Canvas
// course root folders map directly to the user-selected directory.
func planDownloads(files []fileResponse, folders []folderResponse) []downloadJob {
	slices.SortStableFunc(folders, func(a, b folderResponse) int { return cmp.Compare(a.ID, b.ID) })
	folders = slices.CompactFunc(folders, func(a, b folderResponse) bool { return a.ID == b.ID })
	roots := make(map[int64]bool)
	for _, folder := range folders {
		if folder.ID > 0 && folder.ParentID == 0 {
			roots[folder.ID] = true
		}
	}
	group := func(id int64) int64 {
		if roots[id] {
			return 0
		}
		return id
	}
	contents := make(map[int64]directoryContents)
	for _, folder := range folders {
		if folder.ID > 0 && folder.ParentID > 0 && safeComponent(folder.Name) {
			key := group(folder.ParentID)
			entry := contents[key]
			entry.folders = append(entry.folders, folder)
			contents[key] = entry
		}
	}
	jobs := make([]downloadJob, len(files))
	for i, file := range files {
		jobs[i].file = file
		switch {
		case file.ID <= 0:
			jobs[i].err = errors.New("Canvas file metadata lacks a valid ID")
		case !safeComponent(file.name()):
			jobs[i].err = errors.New("Canvas file has an unsafe filename")
		case file.FolderID <= 0:
			jobs[i].err = errors.New("Canvas file metadata lacks a valid folder")
		default:
			key := group(file.FolderID)
			entry := contents[key]
			entry.files = append(entry.files, i)
			contents[key] = entry
		}
	}
	type dir struct {
		id   int64
		path string
	}
	queue := []dir{{id: 0}}
	for i := 0; i < len(queue); i++ {
		parent := queue[i]
		children := contents[parent.id]
		names := newDownloadNames()
		for _, folder := range children.folders {
			names.reserve(folder.Name)
		}
		for _, fileIndex := range children.files {
			names.reserve(jobs[fileIndex].file.name())
		}
		for _, folder := range children.folders {
			name := names.take(folder.Name, folder.ID, "")
			queue = append(queue, dir{folder.ID, filepath.Join(parent.path, name)})
		}
		for _, fileIndex := range children.files {
			job := &jobs[fileIndex]
			name := job.file.name()
			job.path = filepath.Join(parent.path, names.take(name, job.file.ID, filepath.Ext(name)))
		}
	}
	for i := range jobs {
		job := &jobs[i]
		if job.err == nil && job.path == "" {
			job.err = errors.New("Canvas folder path is unsafe, incomplete, or cyclic")
		}
	}
	return jobs
}

func safeComponent(name string) bool {
	return name != "." && name != ".." && strings.TrimSpace(name) != "" && filepath.IsLocal(name) &&
		!strings.ContainsAny(name, "/\\") && !strings.ContainsFunc(name, unicode.IsControl)
}

type downloadNames struct {
	fold     cases.Caser
	reserved map[string]bool
	used     map[string]bool
}

func newDownloadNames() downloadNames {
	return downloadNames{fold: cases.Fold(), reserved: make(map[string]bool), used: make(map[string]bool)}
}

func (n *downloadNames) key(name string) string {
	return norm.NFC.String(n.fold.String(norm.NFC.String(name)))
}

func (n *downloadNames) reserve(name string) { n.reserved[n.key(name)] = true }

func (n *downloadNames) take(name string, id int64, ext string) string {
	key := n.key(name)
	if !n.used[key] {
		n.used[key] = true
		return name
	}
	if ext == name {
		ext = ""
	}
	stem := strings.TrimSuffix(name, ext)
	for attempt := 1; ; attempt++ {
		suffix := fmt.Sprintf("-%d", id)
		if attempt > 1 {
			suffix += fmt.Sprintf("-%d", attempt)
		}
		candidate := stem + suffix + ext
		key := n.key(candidate)
		if !n.used[key] && !n.reserved[key] {
			n.used[key] = true
			return candidate
		}
	}
}
