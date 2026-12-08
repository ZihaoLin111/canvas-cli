package canvas

import (
	"cmp"
	"context"
	"slices"
	"time"
)

const RecentGradesLimit = 20

type CourseGrade struct {
	CourseID     int64
	CourseCode   string
	CourseName   string
	CurrentScore *float64
	CurrentGrade *string
}

type GradedAssignment struct {
	AssignmentID   int64
	Title          string
	GradedAt       time.Time
	Score          *float64
	PointsPossible *float64
}

type courseEnrollment struct {
	Type         string   `json:"type"`
	Role         string   `json:"role"`
	State        string   `json:"enrollment_state"`
	CurrentScore *float64 `json:"computed_current_score"`
	CurrentGrade *string  `json:"computed_current_grade"`
}

func (c *Client) ListGrades(ctx context.Context) ([]CourseGrade, error) {
	courses, err := c.listActiveCourses(ctx, true, "total_scores")
	if err != nil {
		return nil, err
	}
	result := make([]CourseGrade, 0, len(courses))
	for _, course := range courses {
		grade := CourseGrade{CourseID: course.ID, CourseCode: course.Code, CourseName: course.Name}
		for _, enrollment := range course.Enrollments {
			if enrollment.State != "" && enrollment.State != "active" {
				continue
			}
			if enrollment.Type == "student" || enrollment.Type == "StudentEnrollment" || enrollment.Role == "StudentEnrollment" {
				grade.CurrentScore, grade.CurrentGrade = enrollment.CurrentScore, enrollment.CurrentGrade
				break
			}
		}
		result = append(result, grade)
	}
	return result, nil
}

func (c *Client) ListGradedAssignments(ctx context.Context, courseID int64) ([]GradedAssignment, error) {
	rows, err := c.listAssignmentResponses(ctx, courseID)
	if err != nil {
		return nil, err
	}
	result := make([]GradedAssignment, 0, len(rows))
	for _, row := range rows {
		s := row.Submission
		if !s.gradeVisible() || s.Excused || s.GradedAt == nil || (s.Score == nil && s.Grade == nil) {
			continue
		}
		result = append(result, GradedAssignment{
			AssignmentID: row.ID, Title: row.Name, GradedAt: *s.GradedAt, Score: s.Score, PointsPossible: row.PointsPossible,
		})
	}
	slices.SortStableFunc(result, func(a, b GradedAssignment) int {
		return cmp.Or(b.GradedAt.Compare(a.GradedAt), cmp.Compare(a.AssignmentID, b.AssignmentID))
	})
	return result[:min(len(result), RecentGradesLimit)], nil
}
