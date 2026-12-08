package canvas

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"testing"
	"time"
)

var testNow = time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)

func TestListCoursesAndGradeTotals(t *testing.T) {
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/courses" {
			t.Errorf("unexpected path %q", r.URL.Path)
			w.WriteHeader(404)
			return
		}
		q := r.URL.Query()
		if q.Get("page") == "2" {
			io.WriteString(w, `[{"id":1,"course_code":"CS","name":"First"}]`)
			return
		}
		if q.Get("enrollment_state") != "active" || q.Get("per_page") != "100" {
			t.Errorf("unexpected course query %s", r.URL.RawQuery)
		}
		switch q.Get("include[]") {
		case "term":
			w.Header().Set("Link", "<?page=2>; rel=next")
			io.WriteString(w, `[{"id":7,"course_code":"MATH","name":"Math","term":{"name":"Fall","id":900}},{"id":3,"course_code":"CS","name":"Second","term":null}]`)
		case "total_scores":
			if q.Get("enrollment_type") != "student" {
				t.Error("grades did not request student courses")
			}
			io.WriteString(w, `[
			 {"id":3,"course_code":"CS","name":"Systems","enrollments":[
			   {"type":"teacher","computed_current_score":100},
			   {"type":"student","enrollment_state":"completed","computed_current_score":99},
			   {"type":"student","enrollment_state":"active","computed_current_score":0,"computed_current_grade":"F","unposted_current_score":88}]},
			 {"id":7,"course_code":"MATH","name":"Math","enrollments":[{"type":"student","computed_current_score":null,"computed_current_grade":null,"unposted_current_score":78}]}
			]`)
		default:
			t.Errorf("unexpected include: %v", q["include[]"])
		}
	})
	courses, err := c.ListCourses(t.Context())
	if err != nil || len(courses) != 3 || courses[0].ID != 1 || courses[1].ID != 3 || courses[0].Term != nil ||
		courses[2].ID != 7 || courses[2].Term == nil || *courses[2].Term != "Fall" {
		t.Fatalf("courses = %+v, %v", courses, err)
	}
	grades, err := c.ListGrades(t.Context())
	if err != nil || len(grades) != 2 || grades[0].CurrentScore == nil || *grades[0].CurrentScore != 0 ||
		grades[0].CurrentGrade == nil || *grades[0].CurrentGrade != "F" || grades[1].CurrentScore != nil || grades[1].CurrentGrade != nil {
		t.Fatalf("grades = %+v, %v", grades, err)
	}
}

func TestAssignmentQueries(t *testing.T) {
	c, server := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("include[]") != "submission" {
			t.Errorf("missing submission include at %s", r.URL.Path)
		}
		switch r.URL.Path {
		case "/api/v1/courses/3/assignments":
			if r.URL.Query().Get("override_assignment_dates") != "true" {
				t.Error("missing course assignment overrides")
			}
			io.WriteString(w, `[
			 {"id":1,"name":"Overdue","due_at":"2026-12-07T12:00:00Z","submission":{"workflow_state":"unsubmitted"}},
			 {"id":2,"name":"Due now","due_at":"2026-12-08T12:00:00Z"},
			 {"id":3,"name":"Future, submitted","due_at":"2026-12-08T12:00:01Z","points_possible":0,"submission":{"workflow_state":"submitted","score":0}},
			 {"id":4,"name":"No deadline","due_at":null},
			 {"id":5,"name":"Unposted grade","due_at":"2026-12-09T12:00:00Z","submission":{"workflow_state":"graded","score":90,"posted_at":null}},
			 {"id":6,"name":"No hand-in","submission_types":["none"],"submission":{"workflow_state":"unsubmitted"}}
			]`)
		case "/api/v1/courses/3/assignments/5":
			io.WriteString(w, `{"id":5,"name":"Detail","description":"<h2>Instructions</h2>","html_url":"https://untrusted.example/somewhere","submission":{"excused":true,"score":0}}`)
		default:
			w.WriteHeader(404)
		}
	})
	all, err := c.ListAssignments(t.Context(), 3, AssignmentOptions{Now: testNow})
	if err != nil || len(all) != 6 || all[0].Status != StatusUnsubmitted || all[3].Status != StatusUnknown || all[5].Status != StatusNoTurnIn {
		t.Fatalf("all assignments = %+v, %v", all, err)
	}
	upcoming, err := c.ListAssignments(t.Context(), 3, AssignmentOptions{Upcoming: true, Now: testNow})
	if err != nil || len(upcoming) != 2 || upcoming[0].ID != 3 || upcoming[0].Status != StatusSubmitted ||
		upcoming[0].Score == nil || *upcoming[0].Score != 0 || upcoming[1].ID != 5 || upcoming[1].Score != nil {
		t.Fatalf("upcoming assignments = %+v, %v", upcoming, err)
	}
	detail, err := c.GetAssignment(t.Context(), 3, 5)
	if err != nil || detail.Status != StatusExcused || detail.Score != nil || detail.DescriptionHTML != "<h2>Instructions</h2>" ||
		detail.PageURL.String() != server.URL+"/courses/3/assignments/5" {
		t.Fatalf("assignment = %+v, %v", detail, err)
	}
}

func TestListGradedAssignments(t *testing.T) {
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		var rows []map[string]any
		if r.URL.Query().Get("page") == "" {
			w.Header().Set("Link", "<?page=2>; rel=next")
			for i := 1; i <= 21; i++ {
				rows = append(rows, gradeFixture(i, testNow.Add(time.Duration(i)*time.Minute), i))
			}
		} else {
			// The newest visible grade is a zero on the next page.
			rows = append(rows, gradeFixture(50, testNow.Add(time.Hour), 0))
			for i, hidden := range []map[string]any{{"posted_at": nil}, {"hidden": true}, {"excused": true}, {"score": nil}, {"graded_at": nil}} {
				row := gradeFixture(60+i, testNow.Add(2*time.Hour), 99)
				for key, value := range hidden {
					row["submission"].(map[string]any)[key] = value
				}
				rows = append(rows, row)
			}
		}
		json.NewEncoder(w).Encode(rows)
	})
	grades, err := c.ListGradedAssignments(t.Context(), 3)
	if err != nil || len(grades) != RecentGradesLimit || grades[0].AssignmentID != 50 || *grades[0].Score != 0 ||
		grades[1].AssignmentID != 21 || grades[19].AssignmentID != 3 {
		t.Fatalf("graded assignments = %+v, %v", grades, err)
	}
	if !slices.IsSortedFunc(grades, func(a, b GradedAssignment) int { return b.GradedAt.Compare(a.GradedAt) }) {
		t.Fatal("grade results are not newest first")
	}
}

func gradeFixture(id int, gradedAt time.Time, score int) map[string]any {
	return map[string]any{
		"id": id, "name": fmt.Sprintf("Assignment %d", id), "points_possible": 100,
		"submission": map[string]any{"graded_at": gradedAt, "score": score, "workflow_state": "graded"},
	}
}
