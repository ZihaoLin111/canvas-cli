package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"canvas-cli/internal/canvas"
	"canvas-cli/internal/format"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func newAPICommand(env queryCommand) *cobra.Command {
	var pairs []string
	var paginate, raw bool
	var method string
	cmd := &cobra.Command{
		Use:   "api PATH",
		Short: "Make a GET request to a Canvas API path",
		Long: "Request JSON from a Canvas path under /api/v1/. List results use one page by default. " +
			"Use --paginate to join array pages and --raw or --json for compact output. " +
			"Known side effects require interactive human confirmation.",
		Example: "  canvas api /api/v1/courses/1234/modules\n" +
			"  canvas api /api/v1/courses/1234 -q 'include[]=syllabus_body' -q 'include[]=term'\n" +
			"  canvas api /api/v1/courses/1234/modules -q 'per_page=50' --paginate --raw",
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if method != http.MethodGet {
				return &commandError{code: 2, message: "canvas api only supports GET requests"}
			}
			query := make(url.Values)
			for _, pair := range pairs {
				key, value, found := strings.Cut(pair, "=")
				if !found || key == "" {
					return &commandError{code: 2, message: "--query requires key=value"}
				}
				query.Add(key, value)
			}
			opts := canvas.APIOptions{Method: method, Query: query, Paginate: paginate}
			if in, diagnostics := cmd.InOrStdin(), cmd.ErrOrStderr(); isTerminal(in) && isTerminal(diagnostics) {
				opts.Confirm = askAPIConfirmation(in, diagnostics)
			}
			return runQuery(env, cmd, func(client *canvas.Client, ctx context.Context) (json.RawMessage, error) {
				return client.GetAPI(ctx, args[0], opts)
			}, func(w io.Writer, value json.RawMessage, asJSON bool) error {
				return format.WriteAPI(w, value, raw || asJSON)
			})
		},
	}
	cmd.Flags().StringArrayVarP(&pairs, "query", "q", nil, "Append a query parameter as key=value (repeatable)")
	cmd.Flags().BoolVar(&paginate, "paginate", false, "Follow Link headers and combine JSON array pages")
	cmd.Flags().BoolVar(&raw, "raw", false, "Print compact single-line JSON")
	cmd.Flags().StringVarP(&method, "method", "X", http.MethodGet, "HTTP method (GET only)")
	return cmd
}

func isTerminal(stream any) bool {
	file, ok := stream.(*os.File)
	return ok && term.IsTerminal(int(file.Fd()))
}

func askAPIConfirmation(in io.Reader, diagnostics io.Writer) canvas.ConfirmAPI {
	reader := bufio.NewReaderSize(in, 256)
	return func(ctx context.Context, effect canvas.SideEffect) bool {
		if ctx.Err() != nil {
			return false
		}
		if _, err := fmt.Fprintf(diagnostics, "Warning: GET %s %s.\nContinue? [y/N] ", effect.Path, effect.Effect); err != nil {
			return false
		}
		answer := make(chan bool, 1)
		go func() {
			line, err := reader.ReadSlice('\n')
			word := strings.TrimSpace(string(line))
			answer <- err == nil && (strings.EqualFold(word, "y") || strings.EqualFold(word, "yes"))
		}()
		select {
		case <-ctx.Done():
			return false
		case yes := <-answer:
			return yes
		}
	}
}
