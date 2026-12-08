package canvas

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"
)

const (
	DefaultTodoDays = 14
	MaxTodoDays     = int((1<<63 - 1) / (24 * time.Hour))
)

type TodoOptions struct {
	Days int       // Zero supplements 14 days and keeps the original personal tasks.
	Now  time.Time // Zero uses the current time.
}

type TodoItem struct {
	CourseID     int64
	CourseCode   *string
	AssignmentID int64
	Title        string
	DueAt        *time.Time
	Status       SubmissionStatus
}

type TodoFailure struct {
	CourseID int64 // Zero means the course list could not be loaded.
	Err      error
}

type TodoResult struct {
	Items    []TodoItem
	Failures []TodoFailure
}

type todoResponse struct {
	Type       string              `json:"type"`
	CourseID   int64               `json:"course_id"`
	Assignment *assignmentResponse `json:"assignment"`
}

type todoKey struct {
	course, assignment int64
}

func (c *Client) ListTodo(ctx context.Context, opts TodoOptions) (TodoResult, error) {
	if opts.Days < 0 || opts.Days > MaxTodoDays {
		return TodoResult{}, errors.New("todo days is outside the supported range")
	}
	now := currentTime(opts.Now)
	days := opts.Days
	if days == 0 {
		days = DefaultTodoDays
	}
	end := now.Add(time.Duration(days) * 24 * time.Hour)
	personal, err := listPages[todoResponse](ctx, c, "/users/self/todo", nil)
	if err != nil {
		return TodoResult{}, err
	}
	items := make(map[todoKey]TodoItem)
	for _, item := range personal {
		if item.Type != "submitting" || item.Assignment == nil || item.Assignment.ID <= 0 {
			continue
		}
		row := item.Assignment
		courseID := item.CourseID
		if courseID == 0 {
			courseID = row.CourseID
		}
		status := row.status()
		if courseID > 0 && (status == StatusUnsubmitted || status == StatusUnknown) {
			items[todoKey{courseID, row.ID}] = makeTodoItem(courseID, *row, status)
		}
	}

	var result TodoResult
	courses, err := c.listActiveCourses(ctx, true)
	if err != nil {
		result.Failures = append(result.Failures, TodoFailure{Err: err})
	} else {
		scans := c.scanTodoCourses(ctx, courses)
		for key, item := range items {
			item.CourseCode = scans.courseCodes[key.course]
			items[key] = item
		}
		for i, course := range courses {
			if scans.results[i].err != nil {
				result.Failures = append(result.Failures, TodoFailure{CourseID: course.ID, Err: scans.results[i].err})
				continue
			}
			for _, row := range scans.results[i].assignments {
				mergeTodoAssignment(items, course.ID, scans.courseCodes[course.ID], row, now, end)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return TodoResult{}, err
	}

	result.Items = make([]TodoItem, 0, len(items))
	for _, item := range items {
		if opts.Days == 0 || withinTodoWindow(item.DueAt, now, end) {
			result.Items = append(result.Items, item)
		}
	}
	slices.SortFunc(result.Items, func(a, b TodoItem) int {
		return cmp.Or(compareDue(a.DueAt, b.DueAt), cmp.Compare(a.CourseID, b.CourseID), cmp.Compare(a.AssignmentID, b.AssignmentID))
	})
	return result, nil
}

func makeTodoItem(courseID int64, row assignmentResponse, status SubmissionStatus) TodoItem {
	return TodoItem{CourseID: courseID, AssignmentID: row.ID, Title: row.Name, DueAt: row.DueAt, Status: status}
}

func mergeTodoAssignment(items map[todoKey]TodoItem, courseID int64, code *string, row assignmentResponse, now, end time.Time) {
	if row.ID <= 0 {
		return
	}
	key := todoKey{courseID, row.ID}
	item, exists := items[key]
	status := row.status()
	switch status {
	case StatusUnknown:
		if !exists {
			return
		}
		status = item.Status
	case StatusUnsubmitted:
		if !exists && !withinTodoWindow(row.DueAt, now, end) {
			return
		}
	default:
		delete(items, key)
		return
	}
	item = makeTodoItem(courseID, row, status)
	item.CourseCode = code
	items[key] = item
}

func withinTodoWindow(due *time.Time, now, end time.Time) bool {
	return due != nil && !due.Before(now) && !due.After(end)
}

func compareDue(a, b *time.Time) int {
	switch {
	case a == nil:
		if b == nil {
			return 0
		}
		return 1
	case b == nil:
		return -1
	default:
		return a.Compare(*b)
	}
}

type todoCourseScan struct {
	assignments []assignmentResponse
	err         error
}

type todoCourseScans struct {
	results     []todoCourseScan
	courseCodes map[int64]*string
}

func (c *Client) scanTodoCourses(ctx context.Context, courses []courseResponse) todoCourseScans {
	scans := todoCourseScans{
		results: make([]todoCourseScan, len(courses)), courseCodes: make(map[int64]*string, len(courses)),
	}
	for _, course := range courses {
		if course.Code != "" {
			scans.courseCodes[course.ID] = &course.Code
		}
	}

	jobs := make(chan int)
	var workers sync.WaitGroup
	for range min(len(courses), 4) {
		workers.Go(func() {
			for i := range jobs {
				rows, err := c.listAssignmentResponses(ctx, courses[i].ID)
				scans.results[i] = todoCourseScan{assignments: rows, err: err}
			}
		})
	}
send:
	for i := range courses {
		select {
		case jobs <- i:
		case <-ctx.Done():
			break send
		}
	}
	close(jobs)
	workers.Wait()
	return scans
}
