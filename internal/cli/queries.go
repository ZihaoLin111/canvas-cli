package cli

import (
	"context"
	"fmt"
	"io"
	"strconv"

	"canvas-cli/internal/canvas"
	"canvas-cli/internal/format"

	"github.com/spf13/cobra"
)

type queryCommand struct {
	open   func() (*canvas.Client, error)
	asJSON *bool
}

func runQuery[T any](env queryCommand, cmd *cobra.Command, fetch func(*canvas.Client, context.Context) (T, error), write func(io.Writer, T, bool) error) error {
	client, err := env.open()
	if err != nil {
		return err
	}
	result, err := fetch(client, cmd.Context())
	if err != nil {
		return err
	}
	return outputError(write(cmd.OutOrStdout(), result, *env.asJSON))
}

func outputError(err error) error {
	if err != nil {
		return &commandError{code: 1, message: "could not render the Canvas result"}
	}
	return nil
}

func newAuthCommand(env queryCommand) *cobra.Command {
	auth := &cobra.Command{
		Use: "auth", Short: "Check Canvas credentials", Args: cobra.NoArgs, RunE: showHelp,
	}
	auth.AddCommand(&cobra.Command{
		Use:     "check",
		Short:   "Verify Canvas credentials and show the authenticated user",
		Long:    "Verify the configured Canvas URL and API token, then show the authenticated user's name and email address.",
		Example: "  canvas auth check\n  canvas auth check --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runQuery(env, cmd, (*canvas.Client).CurrentUser, format.WriteCurrentUser)
		},
	})
	return auth
}

func newCoursesCommand(env queryCommand) *cobra.Command {
	return &cobra.Command{
		Use:     "courses",
		Short:   "List active courses",
		Long:    "List courses with an active enrollment, ordered by course code and ID.",
		Example: "  canvas courses\n  canvas courses --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return runQuery(env, cmd, (*canvas.Client).ListCourses, format.WriteCourses)
		},
	}
}

func newTodoCommand(env queryCommand) *cobra.Command {
	var days int
	cmd := &cobra.Command{
		Use:   "todo",
		Short: "List student tasks and upcoming unsubmitted assignments",
		Long: "Show Canvas student tasks, including overdue and undated tasks, plus unsubmitted assignments due in the next 14 days.\n" +
			"Use --days to limit all results to a future window of that many 24-hour periods.",
		Example: "  canvas todo\n  canvas todo --days 7 --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Flags().Changed("days") && (days <= 0 || days > canvas.MaxTodoDays) {
				return &commandError{code: 2, message: fmt.Sprintf("--days must be between 1 and %d", canvas.MaxTodoDays)}
			}
			client, err := env.open()
			if err != nil {
				return err
			}
			result, err := client.ListTodo(cmd.Context(), canvas.TodoOptions{Days: days})
			if err != nil {
				return err
			}
			if err := outputError(format.WriteTodo(cmd.OutOrStdout(), result.Items, *env.asJSON)); err != nil {
				return err
			}
			for _, failure := range result.Failures {
				if failure.CourseID == 0 {
					fmt.Fprintf(cmd.ErrOrStderr(), "Warning: could not list active student courses (%v)\n", failure.Err)
				} else {
					fmt.Fprintf(cmd.ErrOrStderr(), "Warning: could not check course %d (%v)\n", failure.CourseID, failure.Err)
				}
			}
			if len(result.Failures) != 0 {
				return &commandError{code: 1, message: "todo results are incomplete"}
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&days, "days", 0, "Keep deadlines within the next N days")
	return cmd
}

func newAssignmentsCommand(env queryCommand) *cobra.Command {
	var courseID int64
	var upcoming bool
	cmd := &cobra.Command{
		Use:     "assignments --course ID",
		Short:   "List assignments for a course",
		Long:    "Show titles, deadlines, points and submission status. Use --upcoming to keep future deadlines, including work already submitted.",
		Example: "  canvas assignments --course 1234\n  canvas assignments --course 1234 --upcoming --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireCourse(courseID); err != nil {
				return err
			}
			return runQuery(env, cmd, func(c *canvas.Client, ctx context.Context) ([]canvas.Assignment, error) {
				return c.ListAssignments(ctx, courseID, canvas.AssignmentOptions{Upcoming: upcoming})
			}, format.WriteAssignments)
		},
	}
	courseFlag(cmd, &courseID)
	cmd.Flags().BoolVar(&upcoming, "upcoming", false, "Show only assignments with future deadlines")
	return cmd
}

func newAssignmentCommand(env queryCommand) *cobra.Command {
	var courseID int64
	cmd := &cobra.Command{
		Use:     "assignment ASSIGNMENT_ID --course ID",
		Short:   "Show an assignment and its Markdown description",
		Long:    "Show the chosen assignment, your submission status and the full description converted to Markdown.",
		Example: "  canvas assignment 5678 --course 1234\n  canvas assignment 5678 --course 1234 --json",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := requireCourse(courseID); err != nil {
				return err
			}
			assignmentID, err := strconv.ParseInt(args[0], 10, 64)
			if err != nil || assignmentID <= 0 {
				return &commandError{code: 2, message: "assignment ID must be a positive integer"}
			}
			return runQuery(env, cmd, func(c *canvas.Client, ctx context.Context) (canvas.AssignmentDetail, error) {
				return c.GetAssignment(ctx, courseID, assignmentID)
			}, format.WriteAssignment)
		},
	}
	courseFlag(cmd, &courseID)
	return cmd
}

func newGradesCommand(env queryCommand) *cobra.Command {
	var courseID int64
	cmd := &cobra.Command{
		Use:     "grades",
		Short:   "Show course totals or recent graded assignments",
		Long:    "Show Canvas current totals for active student courses. With --course, show up to 20 recent visible graded assignments.",
		Example: "  canvas grades\n  canvas grades --course 1234 --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !cmd.Flags().Changed("course") {
				return runQuery(env, cmd, (*canvas.Client).ListGrades, format.WriteGrades)
			}
			if err := requireCourse(courseID); err != nil {
				return err
			}
			return runQuery(env, cmd, func(c *canvas.Client, ctx context.Context) ([]canvas.GradedAssignment, error) {
				return c.ListGradedAssignments(ctx, courseID)
			}, format.WriteGradedAssignments)
		},
	}
	courseFlag(cmd, &courseID)
	return cmd
}

func courseFlag(cmd *cobra.Command, target *int64) {
	cmd.Flags().Int64Var(target, "course", 0, "Canvas course ID")
}

func requireCourse(courseID int64) error {
	if courseID <= 0 {
		return &commandError{code: 2, message: "--course must specify a positive Canvas course ID"}
	}
	return nil
}
