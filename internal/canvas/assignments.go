package canvas

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"time"
)

type SubmissionStatus string

const (
	StatusUnknown     SubmissionStatus = "unknown"
	StatusUnsubmitted SubmissionStatus = "unsubmitted"
	StatusSubmitted   SubmissionStatus = "submitted"
	StatusPending     SubmissionStatus = "pending_review"
	StatusGraded      SubmissionStatus = "graded"
	StatusExcused     SubmissionStatus = "excused"
	StatusNoTurnIn    SubmissionStatus = "not_required"
)

type Assignment struct {
	ID             int64
	Title          string
	DueAt          *time.Time
	PointsPossible *float64
	Status         SubmissionStatus
	Score          *float64
}

type AssignmentDetail struct {
	Assignment
	DescriptionHTML string
	PageURL         *url.URL
}

type AssignmentOptions struct {
	Upcoming bool
	Now      time.Time // Zero uses the current time.
}

type assignmentResponse struct {
	ID              int64               `json:"id"`
	CourseID        int64               `json:"course_id"`
	Name            string              `json:"name"`
	DueAt           *time.Time          `json:"due_at"`
	PointsPossible  *float64            `json:"points_possible"`
	SubmissionTypes []string            `json:"submission_types"`
	Submission      *submissionResponse `json:"submission"`
}

type submissionResponse struct {
	WorkflowState string          `json:"workflow_state"`
	SubmittedAt   *time.Time      `json:"submitted_at"`
	GradedAt      *time.Time      `json:"graded_at"`
	PostedAt      json.RawMessage `json:"posted_at"`
	Excused       bool            `json:"excused"`
	Missing       bool            `json:"missing"`
	Hidden        bool            `json:"hidden"`
	Score         *float64        `json:"score"`
	Grade         *string         `json:"grade"`
}

func (s *submissionResponse) gradeVisible() bool {
	// Older responses may omit posted_at. An explicit null means the grade is unposted.
	return s != nil && !s.Hidden && string(s.PostedAt) != "null"
}

func (r assignmentResponse) summary() Assignment {
	result := Assignment{ID: r.ID, Title: r.Name, DueAt: r.DueAt, PointsPossible: r.PointsPossible, Status: r.status()}
	if r.Submission.gradeVisible() && !r.Submission.Excused {
		result.Score = r.Submission.Score
	}
	return result
}

func (r assignmentResponse) status() SubmissionStatus {
	s := r.Submission
	if s != nil && s.Excused {
		return StatusExcused
	}
	if r.noTurnIn() {
		return StatusNoTurnIn
	}
	if s == nil {
		return StatusUnknown
	}
	switch s.WorkflowState {
	case "pending_review":
		return StatusPending
	case "graded":
		return StatusGraded
	}
	if s.SubmittedAt != nil || s.WorkflowState == "submitted" {
		return StatusSubmitted
	}
	if s.GradedAt != nil {
		return StatusGraded
	}
	// Canvas may lack evidence of hand-ins on paper or through an external tool.
	if slices.Contains(r.SubmissionTypes, "on_paper") || slices.Contains(r.SubmissionTypes, "external_tool") {
		return StatusUnknown
	}
	if s.Missing || s.WorkflowState == "unsubmitted" {
		return StatusUnsubmitted
	}
	return StatusUnknown
}

func (r assignmentResponse) noTurnIn() bool {
	if len(r.SubmissionTypes) == 0 {
		return false
	}
	for _, kind := range r.SubmissionTypes {
		if kind != "none" && kind != "not_graded" {
			return false
		}
	}
	return true
}

func currentTime(now time.Time) time.Time {
	if now.IsZero() {
		return time.Now()
	}
	return now
}

func (c *Client) ListAssignments(ctx context.Context, courseID int64, opts AssignmentOptions) ([]Assignment, error) {
	now := currentTime(opts.Now)
	rows, err := c.listAssignmentResponses(ctx, courseID)
	if err != nil {
		return nil, err
	}
	result := make([]Assignment, 0, len(rows))
	for _, row := range rows {
		if !opts.Upcoming || (row.DueAt != nil && row.DueAt.After(now)) {
			result = append(result, row.summary())
		}
	}
	return result, nil
}

func (c *Client) listAssignmentResponses(ctx context.Context, courseID int64) ([]assignmentResponse, error) {
	if courseID <= 0 {
		return nil, errors.New("course ID must be a positive integer")
	}
	return listPages[assignmentResponse](ctx, c, fmt.Sprintf("/courses/%d/assignments", courseID), url.Values{
		"include[]": {"submission"}, "override_assignment_dates": {"true"},
	})
}

func (c *Client) GetAssignment(ctx context.Context, courseID, assignmentID int64) (AssignmentDetail, error) {
	if courseID <= 0 || assignmentID <= 0 {
		return AssignmentDetail{}, errors.New("course and assignment IDs must be positive integers")
	}
	endpoint := fmt.Sprintf("/courses/%d/assignments/%d", courseID, assignmentID)
	res, err := c.get(ctx, c.apiURL(endpoint, url.Values{"include[]": {"submission"}}))
	if err != nil {
		return AssignmentDetail{}, err
	}
	defer res.Body.Close()
	var raw struct {
		assignmentResponse
		Description string `json:"description"`
		HTMLURL     string `json:"html_url"`
	}
	if err := decodeJSON(ctx, res.Body, &raw); err != nil {
		return AssignmentDetail{}, err
	}
	if raw.ID != assignmentID {
		return AssignmentDetail{}, &Error{Kind: ResponseError, message: "Canvas returned an unexpected assignment ID"}
	}

	page := *c.base
	page.Path += endpoint
	if candidate, err := page.Parse(raw.HTMLURL); err == nil && candidate.User == nil && SameOrigin(&page, candidate) {
		page = *candidate
	}
	page.RawQuery, page.Fragment, page.RawFragment, page.ForceQuery = "", "", "", false
	return AssignmentDetail{Assignment: raw.summary(), DescriptionHTML: raw.Description, PageURL: &page}, nil
}
