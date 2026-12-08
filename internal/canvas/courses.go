package canvas

import (
	"cmp"
	"context"
	"net/url"
	"slices"
)

type Course struct {
	ID   int64
	Code string
	Name string
	Term *string
}

type courseResponse struct {
	ID   int64  `json:"id"`
	Code string `json:"course_code"`
	Name string `json:"name"`
	Term *struct {
		Name *string `json:"name"`
	} `json:"term"`
	Enrollments []courseEnrollment `json:"enrollments"`
}

func (r courseResponse) course() Course {
	course := Course{ID: r.ID, Code: r.Code, Name: r.Name}
	if r.Term != nil {
		course.Term = r.Term.Name
	}
	return course
}

func (c *Client) ListCourses(ctx context.Context) ([]Course, error) {
	rows, err := c.listActiveCourses(ctx, false, "term")
	if err != nil {
		return nil, err
	}
	courses := make([]Course, 0, len(rows))
	for _, row := range rows {
		courses = append(courses, row.course())
	}
	return courses, nil
}

func (c *Client) listActiveCourses(ctx context.Context, studentsOnly bool, includes ...string) ([]courseResponse, error) {
	query := url.Values{"enrollment_state": {"active"}}
	if studentsOnly {
		query.Set("enrollment_type", "student")
	}
	if len(includes) != 0 {
		query["include[]"] = includes
	}
	courses, err := listPages[courseResponse](ctx, c, "/courses", query)
	if err != nil {
		return nil, err
	}
	slices.SortStableFunc(courses, func(a, b courseResponse) int {
		return cmp.Or(cmp.Compare(a.Code, b.Code), cmp.Compare(a.ID, b.ID))
	})
	return courses, nil
}
