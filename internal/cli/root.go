package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"

	"canvas-cli/internal/canvas"
	"canvas-cli/internal/config"
	"canvas-cli/internal/format"

	"github.com/spf13/cobra"
)

const version = "0.1.0-dev"

// Run executes a fresh command tree and returns a process exit code.
func Run(ctx context.Context, args []string, in io.Reader, out, diagnostics io.Writer) int {
	return run(ctx, args, in, out, diagnostics, config.Load, nil)
}

func run(ctx context.Context, args []string, in io.Reader, out, diagnostics io.Writer, load func() (config.Config, error), httpClient *http.Client) int {
	root := newRoot(load, httpClient)
	if args == nil {
		args = []string{}
	}
	root.SetArgs(args)
	root.SetIn(in)
	root.SetOut(out)
	root.SetErr(diagnostics)

	err := root.ExecuteContext(ctx)
	if err == nil {
		return 0
	}
	if errors.Is(err, context.Canceled) {
		fmt.Fprintln(diagnostics, "Error: interrupted")
		return 130
	}
	if errors.Is(err, context.DeadlineExceeded) {
		fmt.Fprintln(diagnostics, "Error: Canvas request timed out")
		return 4
	}

	var commandErr *commandError
	if errors.As(err, &commandErr) {
		fmt.Fprintln(diagnostics, "Error:", commandErr.message)
		return commandErr.code
	}
	var apiErr *canvas.Error
	if errors.As(err, &apiErr) {
		fmt.Fprintln(diagnostics, "Error:", apiErr)
		switch apiErr.Kind {
		case canvas.PermissionError:
			return 3
		case canvas.ConnectionError:
			return 4
		default:
			return 1
		}
	}
	// Cobra diagnostics can include user input, including credentials pasted by mistake.
	fmt.Fprintln(diagnostics, "Error: invalid arguments. Run canvas --help for usage.")
	return 2
}

type commandError struct {
	code    int
	message string
}

func (e *commandError) Error() string { return e.message }

func newRoot(load func() (config.Config, error), httpClient *http.Client) *cobra.Command {
	var asJSON bool
	root := &cobra.Command{
		Use:           "canvas",
		Short:         "Query Canvas LMS from your terminal",
		Version:       version,
		Args:          cobra.NoArgs,
		RunE:          showHelp,
		SilenceErrors: true,
		SilenceUsage:  true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			if cmd.Name() == cobra.ShellCompRequestCmd {
				return &commandError{code: 2, message: "shell completion is unavailable"}
			}
			return nil
		},
	}
	root.CompletionOptions.DisableDefaultCmd = true
	root.PersistentFlags().BoolVar(&asJSON, "json", false, "Print compact JSON")
	root.SetHelpCommand(&cobra.Command{
		Use:   "help [command]",
		Short: "Show help for a command",
		RunE: func(cmd *cobra.Command, args []string) error {
			target, remaining, err := cmd.Root().Find(args)
			if err != nil || len(remaining) != 0 {
				return &commandError{code: 2, message: "unknown help topic. Run canvas --help for usage."}
			}
			target.InitDefaultHelpFlag()
			target.InitDefaultVersionFlag()
			return target.Help()
		},
	})

	auth := &cobra.Command{
		Use:   "auth",
		Short: "Check Canvas credentials",
		Args:  cobra.NoArgs,
		RunE:  showHelp,
	}
	check := &cobra.Command{
		Use:     "check",
		Short:   "Verify Canvas credentials and show the authenticated user",
		Long:    "Verify the configured Canvas URL and API token, then show the authenticated user's name and email address.",
		Example: "  canvas auth check\n  canvas auth check --json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := load()
			if err != nil {
				return &commandError{code: 2, message: err.Error()}
			}
			client, err := canvas.NewClient(cfg.BaseURL, cfg.APIToken, httpClient)
			if err != nil {
				return &commandError{code: 2, message: err.Error()}
			}
			user, err := client.CurrentUser(cmd.Context())
			if err != nil {
				return err
			}
			if err := format.WriteCurrentUser(cmd.OutOrStdout(), user, asJSON); err != nil {
				return &commandError{code: 1, message: "could not write the Canvas result"}
			}
			return nil
		},
	}
	auth.AddCommand(check)
	root.AddCommand(auth)
	return root
}

func showHelp(cmd *cobra.Command, _ []string) error { return cmd.Help() }
