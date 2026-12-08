package format

import (
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"

	"canvas-cli/internal/canvas"
)

type courseView struct {
	ID   int64   `json:"id"`
	Code string  `json:"code"`
	Name string  `json:"name"`
	Term *string `json:"term"`
}

func WriteCourses(w io.Writer, courses []canvas.Course, asJSON bool) error {
	rows := make([]courseView, 0, len(courses))
	for _, c := range courses {
		rows = append(rows, courseView{ID: c.ID, Code: c.Code, Name: c.Name, Term: c.Term})
	}
	return writeList(w, asJSON, rows, []string{"ID", "CODE", "NAME", "TERM"}, func(c courseView) []string {
		return []string{id(c.ID), c.Code, c.Name, optionalString(c.Term)}
	})
}

type todoView struct {
	CourseID     int64                   `json:"course_id"`
	CourseCode   *string                 `json:"course_code"`
	AssignmentID int64                   `json:"assignment_id"`
	Title        string                  `json:"title"`
	DueAt        *time.Time              `json:"due_at"`
	Status       canvas.SubmissionStatus `json:"status"`
}

func WriteTodo(w io.Writer, items []canvas.TodoItem, asJSON bool) error {
	rows := make([]todoView, 0, len(items))
	for _, item := range items {
		rows = append(rows, todoView{
			CourseID: item.CourseID, CourseCode: item.CourseCode, AssignmentID: item.AssignmentID,
			Title: item.Title, DueAt: item.DueAt, Status: item.Status,
		})
	}
	return writeList(w, asJSON, rows, []string{"DUE", "COURSE", "ASSIGNMENT ID", "TITLE", "STATUS"}, func(item todoView) []string {
		course := id(item.CourseID)
		if item.CourseCode != nil {
			course = *item.CourseCode + " (" + course + ")"
		}
		return []string{localTime(item.DueAt), course, id(item.AssignmentID), item.Title, string(item.Status)}
	})
}

type assignmentView struct {
	ID             int64                   `json:"id"`
	Title          string                  `json:"title"`
	DueAt          *time.Time              `json:"due_at"`
	PointsPossible *float64                `json:"points_possible"`
	Status         canvas.SubmissionStatus `json:"status"`
	Score          *float64                `json:"score"`
}

func newAssignmentView(a canvas.Assignment) assignmentView {
	return assignmentView{ID: a.ID, Title: a.Title, DueAt: a.DueAt, PointsPossible: a.PointsPossible, Status: a.Status, Score: a.Score}
}

func WriteAssignments(w io.Writer, assignments []canvas.Assignment, asJSON bool) error {
	rows := make([]assignmentView, 0, len(assignments))
	for _, a := range assignments {
		rows = append(rows, newAssignmentView(a))
	}
	return writeList(w, asJSON, rows, []string{"ID", "TITLE", "DUE", "POINTS", "STATUS", "SCORE"}, func(a assignmentView) []string {
		return []string{id(a.ID), a.Title, localTime(a.DueAt), number(a.PointsPossible), string(a.Status), number(a.Score)}
	})
}

func WriteAssignment(w io.Writer, a canvas.AssignmentDetail, asJSON bool) error {
	body, err := assignmentMarkdown(a.DescriptionHTML, a.PageURL)
	if err != nil {
		return err
	}
	view := newAssignmentView(a.Assignment)
	if asJSON {
		return json.NewEncoder(w).Encode(struct {
			assignmentView
			Description string `json:"description"`
		}{view, body})
	}
	var document strings.Builder
	fmt.Fprintf(&document, "# %s\n\n- ID: %d\n- Due: %s\n- Points: %s\n- Status: %s\n- Score: %s\n",
		escapeHeading(view.Title), view.ID, localTime(view.DueAt), number(view.PointsPossible), view.Status, number(view.Score))
	if body != "" {
		fmt.Fprintf(&document, "\n## Description\n\n%s\n", body)
	}
	_, err = io.WriteString(w, document.String())
	return err
}

type courseGradeView struct {
	CourseID     int64    `json:"course_id"`
	CourseCode   string   `json:"course_code"`
	CourseName   string   `json:"course_name"`
	CurrentScore *float64 `json:"current_score"`
	CurrentGrade *string  `json:"current_grade"`
}

func WriteGrades(w io.Writer, grades []canvas.CourseGrade, asJSON bool) error {
	rows := make([]courseGradeView, 0, len(grades))
	for _, g := range grades {
		rows = append(rows, courseGradeView{
			CourseID: g.CourseID, CourseCode: g.CourseCode, CourseName: g.CourseName,
			CurrentScore: g.CurrentScore, CurrentGrade: g.CurrentGrade,
		})
	}
	return writeList(w, asJSON, rows, []string{"ID", "CODE", "COURSE", "SCORE", "GRADE"}, func(g courseGradeView) []string {
		return []string{id(g.CourseID), g.CourseCode, g.CourseName, number(g.CurrentScore), optionalString(g.CurrentGrade)}
	})
}

type gradedAssignmentView struct {
	AssignmentID   int64     `json:"assignment_id"`
	Title          string    `json:"title"`
	GradedAt       time.Time `json:"graded_at"`
	Score          *float64  `json:"score"`
	PointsPossible *float64  `json:"points_possible"`
}

func WriteGradedAssignments(w io.Writer, grades []canvas.GradedAssignment, asJSON bool) error {
	rows := make([]gradedAssignmentView, 0, len(grades))
	for _, g := range grades {
		rows = append(rows, gradedAssignmentView{
			AssignmentID: g.AssignmentID, Title: g.Title, GradedAt: g.GradedAt,
			Score: g.Score, PointsPossible: g.PointsPossible,
		})
	}
	return writeList(w, asJSON, rows, []string{"GRADED", "ID", "TITLE", "SCORE", "POINTS"}, func(g gradedAssignmentView) []string {
		return []string{localTime(&g.GradedAt), id(g.AssignmentID), g.Title, number(g.Score), number(g.PointsPossible)}
	})
}

func writeList[T any](w io.Writer, asJSON bool, rows []T, headers []string, cells func(T) []string) error {
	if asJSON {
		return json.NewEncoder(w).Encode(rows)
	}
	table := tabwriter.NewWriter(w, 0, 4, 2, ' ', 0)
	if _, err := fmt.Fprintln(table, strings.Join(headers, "\t")); err != nil {
		return err
	}
	for _, row := range rows {
		values := cells(row)
		for i, cell := range values {
			values[i] = singleLine(cell)
		}
		if _, err := fmt.Fprintln(table, strings.Join(values, "\t")); err != nil {
			return err
		}
	}
	return table.Flush()
}

func id(value int64) string { return strconv.FormatInt(value, 10) }

func optionalString(value *string) string {
	if value == nil || *value == "" {
		return "-"
	}
	return *value
}

func localTime(value *time.Time) string {
	if value == nil {
		return "-"
	}
	return value.Local().Format("2006-01-02 15:04 MST")
}

func number(value *float64) string {
	if value == nil {
		return "-"
	}
	return strconv.FormatFloat(*value, 'f', -1, 64)
}
