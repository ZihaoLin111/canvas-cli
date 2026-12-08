package canvas

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"strings"
	"sync"
)

const downloadWorkers = 4

type DownloadOptions struct {
	OutDir string
}

type DownloadFailure struct {
	FileID  int64
	Message string
}

type DownloadResult struct {
	Downloaded int
	Skipped    int
	Failed     int
	Errors     []DownloadFailure
}

func (c *Client) DownloadFiles(ctx context.Context, courseID int64, opts DownloadOptions) (DownloadResult, error) {
	if strings.TrimSpace(opts.OutDir) == "" {
		return DownloadResult{}, &Error{Kind: ResponseError, message: "an output directory is required"}
	}
	files, err := c.listFileResponses(ctx, courseID)
	if err != nil {
		return DownloadResult{}, err
	}
	var folders []folderResponse
	if len(files) != 0 {
		folders, err = listPages[folderResponse](ctx, c, fmt.Sprintf("/courses/%d/folders", courseID), nil)
		if err != nil {
			return DownloadResult{}, err
		}
	}
	if err := ctx.Err(); err != nil {
		return DownloadResult{}, err
	}
	root, err := openDownloadRoot(opts.OutDir)
	if err != nil {
		return DownloadResult{}, err
	}
	defer root.Close()
	jobs := planDownloads(files, folders)
	result := c.runDownloads(ctx, root, courseID, jobs)
	return result, ctx.Err()
}

type downloadOutcome struct {
	skipped bool
	err     error
}

func (c *Client) runDownloads(ctx context.Context, root *os.Root, courseID int64, jobs []downloadJob) DownloadResult {
	pending := make(chan int)
	outcomes := make([]downloadOutcome, len(jobs))
	var workers sync.WaitGroup
	for range min(downloadWorkers, len(jobs)) {
		workers.Go(func() {
			for i := range pending {
				job := jobs[i]
				if job.err != nil {
					outcomes[i].err = job.err
					continue
				}
				outcomes[i].skipped, outcomes[i].err = c.downloadFile(ctx, root, courseID, job)
			}
		})
	}
	scheduled := 0
dispatch:
	for i := range jobs {
		select {
		case pending <- i:
			scheduled++
		case <-ctx.Done():
			break dispatch
		}
	}
	close(pending)
	workers.Wait()

	result := DownloadResult{Errors: make([]DownloadFailure, 0)}
	for i, outcome := range outcomes[:scheduled] {
		switch {
		case outcome.err != nil:
			result.Failed++
			result.Errors = append(result.Errors, DownloadFailure{FileID: jobs[i].file.ID, Message: outcome.err.Error()})
		case outcome.skipped:
			result.Skipped++
		default:
			result.Downloaded++
		}
	}
	return result
}

func (c *Client) downloadFile(ctx context.Context, root *os.Root, courseID int64, job downloadJob) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if job.file.Size == nil || *job.file.Size < 0 {
		return false, errors.New("Canvas file metadata lacks a valid size")
	}
	size := *job.file.Size
	dir := filepath.Dir(job.path)
	if err := ensureDownloadDirectory(root, dir); err != nil {
		return false, err
	}
	current, err := localDownloadInfo(root, job.path)
	if err != nil {
		return false, err
	}
	if current != nil && current.Size() == size {
		return true, nil
	}

	res, err := c.openFileDownload(ctx, courseID, job.file)
	if err != nil {
		return false, err
	}
	defer res.Body.Close()
	if res.ContentLength >= 0 && res.ContentLength != size {
		return false, errors.New("download size disagrees with Canvas file metadata")
	}

	tempPath := filepath.Join(dir, ".canvas-"+rand.Text()+".part")
	temp, err := root.OpenFile(tempPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return false, errors.New("could not create a temporary file in the output directory")
	}
	defer root.Remove(tempPath)
	var reader io.Reader = res.Body
	if size < math.MaxInt64 {
		reader = io.LimitReader(reader, size+1)
	}
	written, copyErr := io.Copy(temp, reader)
	closeErr := temp.Close()
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if closeErr != nil || (copyErr != nil && !errors.Is(copyErr, io.ErrUnexpectedEOF)) {
		return false, errors.New("could not finish writing the downloaded file")
	}
	if written != size || copyErr != nil {
		return false, errors.New("downloaded byte count disagrees with Canvas file metadata")
	}
	if _, err := localDownloadInfo(root, job.path); err != nil {
		return false, err
	}
	if err := root.Rename(tempPath, job.path); err != nil {
		return false, errors.New("could not move the completed file into place")
	}
	return false, nil
}

func openDownloadRoot(dir string) (*os.Root, error) {
	dir = filepath.Clean(dir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, &Error{Kind: ResponseError, message: "could not create the output directory"}
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return nil, &Error{Kind: ResponseError, message: "output path must be a directory, without a symbolic link at the destination"}
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, &Error{Kind: ResponseError, message: "could not open the output directory"}
	}
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(info, opened) {
		root.Close()
		return nil, &Error{Kind: ResponseError, message: "output directory changed while opening it"}
	}
	return root, nil
}

func ensureDownloadDirectory(root *os.Root, dir string) error {
	if dir == "." {
		return nil
	}
	path := ""
	for _, part := range strings.Split(dir, string(filepath.Separator)) {
		path = filepath.Join(path, part)
		info, err := root.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			// Another worker may be creating the same directory.
			if err = root.Mkdir(path, 0700); err != nil && !errors.Is(err, os.ErrExist) {
				return errors.New("could not create a course folder in the output directory")
			}
			info, err = root.Lstat(path)
		}
		if err != nil || !info.IsDir() {
			return errors.New("course folder is blocked by a symbolic link or a non-directory entry")
		}
	}
	return nil
}

func localDownloadInfo(root *os.Root, path string) (os.FileInfo, error) {
	info, err := root.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, errors.New("could not inspect the local download destination")
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("download destination is a symbolic link or a non-regular file")
	}
	return info, nil
}
