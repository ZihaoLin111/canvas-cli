package format

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"time"

	"canvas-cli/internal/canvas"
)

type fileView struct {
	ID        int64      `json:"id"`
	Name      string     `json:"name"`
	Size      *int64     `json:"size"`
	UpdatedAt *time.Time `json:"updated_at"`
}

func WriteFiles(w io.Writer, files []canvas.File, asJSON bool) error {
	rows := make([]fileView, 0, len(files))
	for _, file := range files {
		rows = append(rows, fileView{ID: file.ID, Name: file.Name, Size: file.Size, UpdatedAt: file.UpdatedAt})
	}
	return writeList(w, asJSON, rows, []string{"ID", "NAME", "SIZE", "UPDATED"}, func(f fileView) []string {
		return []string{id(f.ID), f.Name, humanSize(f.Size), localTime(f.UpdatedAt)}
	})
}

func WriteDownloadResult(w io.Writer, result canvas.DownloadResult, asJSON bool) error {
	if !asJSON {
		_, err := fmt.Fprintf(w, "Downloaded: %d\nSkipped:    %d\nFailed:     %d\n", result.Downloaded, result.Skipped, result.Failed)
		return err
	}
	type failureView struct {
		FileID  int64  `json:"file_id"`
		Message string `json:"message"`
	}
	failures := make([]failureView, 0, len(result.Errors))
	for _, failure := range result.Errors {
		failures = append(failures, failureView{FileID: failure.FileID, Message: failure.Message})
	}
	return json.NewEncoder(w).Encode(struct {
		Downloaded int           `json:"downloaded"`
		Skipped    int           `json:"skipped"`
		Failed     int           `json:"failed"`
		Errors     []failureView `json:"errors"`
	}{result.Downloaded, result.Skipped, result.Failed, failures})
}

func humanSize(size *int64) string {
	if size == nil {
		return "-"
	}
	if *size < 1024 {
		return strconv.FormatInt(*size, 10) + " B"
	}
	value := float64(*size) / 1024
	for _, unit := range []string{"KiB", "MiB", "GiB", "TiB", "PiB", "EiB"} {
		if value < 1024 || unit == "EiB" {
			return fmt.Sprintf("%.1f %s", value, unit)
		}
		value /= 1024
	}
	return "-"
}
