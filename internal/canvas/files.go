package canvas

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
)

type File struct {
	ID        int64
	Name      string
	Size      *int64
	UpdatedAt *time.Time
}

type fileResponse struct {
	ID          int64      `json:"id"`
	FolderID    int64      `json:"folder_id"`
	DisplayName string     `json:"display_name"`
	Filename    string     `json:"filename"`
	Size        *int64     `json:"size"`
	UpdatedAt   *time.Time `json:"updated_at"`
	URL         string     `json:"url"`
}

type folderResponse struct {
	ID       int64  `json:"id"`
	ParentID int64  `json:"parent_folder_id"`
	Name     string `json:"name"`
}

func (f fileResponse) name() string { return cmp.Or(f.DisplayName, f.Filename) }

func (c *Client) ListFiles(ctx context.Context, courseID int64) ([]File, error) {
	rows, err := c.listFileResponses(ctx, courseID)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(rows, func(a, b fileResponse) int {
		return cmp.Or(cmp.Compare(a.name(), b.name()), cmp.Compare(a.ID, b.ID))
	})
	files := make([]File, 0, len(rows))
	for _, row := range rows {
		size := row.Size
		if size != nil && *size < 0 {
			size = nil
		}
		files = append(files, File{ID: row.ID, Name: row.name(), Size: size, UpdatedAt: row.UpdatedAt})
	}
	return files, nil
}

func (c *Client) listFileResponses(ctx context.Context, courseID int64) ([]fileResponse, error) {
	if courseID <= 0 {
		return nil, errors.New("course ID must be a positive integer")
	}
	rows, err := listPages[fileResponse](ctx, c, fmt.Sprintf("/courses/%d/files", courseID), nil)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(rows, func(a, b fileResponse) int { return cmp.Compare(a.ID, b.ID) })
	return slices.CompactFunc(rows, func(a, b fileResponse) bool { return a.ID > 0 && a.ID == b.ID }), nil
}
