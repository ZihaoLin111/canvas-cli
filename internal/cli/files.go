package cli

import (
	"fmt"
	"strings"

	"canvas-cli/internal/canvas"
	"canvas-cli/internal/format"

	"github.com/spf13/cobra"
)

func newFilesCommand(env queryCommand) *cobra.Command {
	var courseID int64
	var download bool
	var out string
	cmd := &cobra.Command{
		Use:   "files --course ID",
		Short: "List or download course files",
		Long: "List Canvas course files with their IDs, sizes and update times. " +
			"Use --download with --out to restore the course folder layout and skip local files of the same size.",
		Example: "  canvas files --course 1234 --json\n  canvas files --course 1234 --download --out ./CS101",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := requireCourse(courseID); err != nil {
				return err
			}
			if download && strings.TrimSpace(out) == "" {
				return &commandError{code: 2, message: "--download requires --out DIR"}
			}
			if !download && cmd.Flags().Changed("out") {
				return &commandError{code: 2, message: "--out requires --download"}
			}
			client, err := env.open()
			if err != nil {
				return err
			}
			if !download {
				files, err := client.ListFiles(cmd.Context(), courseID)
				if err != nil {
					return err
				}
				return outputError(format.WriteFiles(cmd.OutOrStdout(), files, *env.asJSON))
			}

			result, err := client.DownloadFiles(cmd.Context(), courseID, canvas.DownloadOptions{OutDir: out})
			if err != nil {
				return err
			}
			if err := outputError(format.WriteDownloadResult(cmd.OutOrStdout(), result, *env.asJSON)); err != nil {
				return err
			}
			for _, failure := range result.Errors {
				fmt.Fprintf(cmd.ErrOrStderr(), "Warning: file %d could not be downloaded (%s)\n", failure.FileID, failure.Message)
			}
			if result.Failed != 0 {
				return &commandError{code: 1, message: "file sync completed with failures"}
			}
			return nil
		},
	}
	courseFlag(cmd, &courseID)
	cmd.Flags().BoolVar(&download, "download", false, "Download course files using four workers")
	cmd.Flags().StringVar(&out, "out", "", "Local output directory for --download")
	return cmd
}
