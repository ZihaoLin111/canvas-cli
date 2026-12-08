package canvas

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"testing"
	"time"
)

func TestTodoMergesStudentTasksAndCourseEvidence(t *testing.T) {
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/users/self/todo":
			io.WriteString(w, `[
			 {"type":"submitting","course_id":11,"assignment":{"id":1,"name":"Overdue","due_at":"2026-12-07T12:00:00Z"}},
			 {"type":"submitting","assignment":{"id":2,"course_id":11,"name":"Undated","due_at":null}},
			 {"type":"submitting","course_id":11,"assignment":{"id":3,"name":"Old deadline","due_at":"2026-12-08T12:00:01Z"}},
			 {"type":"submitting","course_id":11,"assignment":{"id":4,"name":"Now submitted","due_at":"2026-12-09T12:00:00Z"}},
			 {"type":"submitting","course_id":13,"assignment":{"id":5,"name":"Far deadline","due_at":"2026-12-28T12:00:00Z"}},
			 {"type":"grading","course_id":11,"assignment":{"id":6,"name":"Teacher task","due_at":"2026-12-09T12:00:00Z"}}
			]`)
		case "/api/v1/courses":
			if r.URL.Query().Get("enrollment_type") != "student" || r.URL.Query().Get("enrollment_state") != "active" {
				t.Errorf("unexpected active student course query: %s", r.URL.RawQuery)
			}
			io.WriteString(w, `[{"id":13,"course_code":"Z"},{"id":12,"course_code":"B"},{"id":11,"course_code":"A"}]`)
		case "/api/v1/courses/11/assignments":
			io.WriteString(w, `[
			 {"id":3,"name":"Personalized due","due_at":"2026-12-10T12:00:00Z","submission":{"workflow_state":"unsubmitted"}},
			 {"id":4,"name":"Now submitted","due_at":"2026-12-09T12:00:00Z","submission":{"workflow_state":"submitted"}},
			 {"id":7,"name":"Start inclusive","due_at":"2026-12-08T12:00:00Z","submission":{"workflow_state":"unsubmitted"}},
			 {"id":8,"name":"End inclusive","due_at":"2026-12-22T12:00:00Z","submission":{"workflow_state":"unsubmitted"}},
			 {"id":9,"name":"After default","due_at":"2026-12-22T12:00:01Z","submission":{"workflow_state":"unsubmitted"}},
			 {"id":10,"name":"Unknown","due_at":"2026-12-09T12:00:00Z"},
			 {"id":11,"name":"Excused","due_at":"2026-12-09T12:00:00Z","submission":{"workflow_state":"unsubmitted","excused":true}},
			 {"id":12,"name":"External","due_at":"2026-12-09T12:00:00Z","submission_types":["external_tool"],"submission":{"workflow_state":"unsubmitted"}},
			 {"id":13,"name":"Not required","due_at":"2026-12-09T12:00:00Z","submission_types":["none"],"submission":{"workflow_state":"unsubmitted"}},
			 {"id":14,"name":"Graded","due_at":"2026-12-09T12:00:00Z","submission":{"workflow_state":"graded"}},
			 {"id":15,"name":"On paper","due_at":"2026-12-09T12:00:00Z","submission_types":["on_paper"],"submission":{"workflow_state":"unsubmitted"}}
			]`)
		case "/api/v1/courses/12/assignments":
			io.WriteString(w, `[{"id":3,"name":"Other course","due_at":"2026-12-10T12:00:00Z","submission":{"missing":true}}]`)
		case "/api/v1/courses/13/assignments":
			http.Error(w, testToken, http.StatusForbidden)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(500)
		}
	})
	for _, tc := range []struct {
		days int
		want [][2]int64
	}{
		{0, [][2]int64{{11, 1}, {11, 7}, {11, 3}, {12, 3}, {11, 8}, {13, 5}, {11, 2}}},
		{2, [][2]int64{{11, 7}, {11, 3}, {12, 3}}},
		{21, [][2]int64{{11, 7}, {11, 3}, {12, 3}, {11, 8}, {11, 9}, {13, 5}}},
	} {
		t.Run(fmt.Sprint(tc.days), func(t *testing.T) {
			result, err := c.ListTodo(t.Context(), TodoOptions{Days: tc.days, Now: testNow})
			if err != nil || len(result.Failures) != 1 || result.Failures[0].CourseID != 13 {
				t.Fatalf("todo failures = %+v, err = %v", result.Failures, err)
			}
			var got [][2]int64
			for _, item := range result.Items {
				got = append(got, [2]int64{item.CourseID, item.AssignmentID})
				if item.CourseID == 11 && item.AssignmentID == 3 &&
					(item.Title != "Personalized due" || item.Status != StatusUnsubmitted || item.CourseCode == nil || *item.CourseCode != "A") {
					t.Errorf("expected personalized data, got %+v", item)
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("todo pairs = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestTodoCourseConcurrencyLimit(t *testing.T) {
	const count = 8
	entered := make(chan struct{}, count)
	release := make(chan struct{})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/users/self/todo":
			io.WriteString(w, "[]")
		case "/api/v1/courses":
			io.WriteString(w, `[{"id":1},{"id":2},{"id":3},{"id":4},{"id":5},{"id":6},{"id":7},{"id":8}]`)
		default:
			entered <- struct{}{}
			select {
			case <-release:
				io.WriteString(w, "[]")
			case <-r.Context().Done():
			}
		}
	})
	done := make(chan error, 1)
	go func() {
		result, err := c.ListTodo(ctx, TodoOptions{Now: testNow})
		if err == nil && len(result.Failures) > 0 {
			err = result.Failures[0].Err
		}
		done <- err
	}()
	for range 4 {
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("four course scans did not run concurrently")
		}
	}
	select {
	case <-entered:
		t.Error("a fifth course started before any of the first four finished")
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if !t.Failed() && len(entered) != count-4 {
		t.Fatalf("remaining course scans = %d, want %d", len(entered), count-4)
	}
}

func TestTodoKeepsPersonalTasksWhenCourseListFails(t *testing.T) {
	c, _ := mockClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/users/self/todo" {
			io.WriteString(w, `[{"type":"submitting","course_id":7,"assignment":{"id":8,"name":"Lab"}}]`)
			return
		}
		w.WriteHeader(http.StatusForbidden)
	})
	result, err := c.ListTodo(t.Context(), TodoOptions{Now: testNow})
	if err != nil || len(result.Failures) != 1 || result.Failures[0].CourseID != 0 ||
		len(result.Items) != 1 || result.Items[0].CourseCode != nil || result.Items[0].Status != StatusUnknown {
		t.Fatalf("personal tasks with failed course listing = %+v, %v", result, err)
	}
}
