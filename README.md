# canvas-cli

Query Canvas LMS from a terminal. Use readable tables for quick checks and compact JSON for shell scripts or agents. Built-in commands read Canvas data. The generic API command uses GET and asks for human confirmation before sending a request with a known side effect. File sync writes course materials to a local directory you choose.

## Build and configure

Use Go 1.27.1 or newer. Build and check the binary from the repository root.

```sh
go build -o bin/canvas ./cmd/canvas
./bin/canvas --help
```

Run `go install ./cmd/canvas` to install `canvas` into `GOBIN` or the `bin` directory under `GOPATH`. Add that directory to your `PATH` to use the `canvas` commands below.

For a first local setup, create a configuration from the template.

```sh
cp .env.example .env
chmod 600 .env
# Edit .env with your Canvas credentials.
go run ./cmd/canvas auth check
go run ./cmd/canvas courses
```

Use the HTTPS address of your institution's Canvas installation, such as `https://canvas.example.edu`. Add your Canvas personal access token from **Account → Settings** if your institution allows personal access tokens.

The CLI resolves each field in this order.

| Priority | Source | Keys |
| --- | --- | --- |
| 1 | Process environment | `CANVAS_BASE_URL`, `CANVAS_API_TOKEN` |
| 2 | `.env` in the current working directory | `CANVAS_BASE_URL`, `CANVAS_API_TOKEN` |
| 3 | `~/.config/canvas-cli/config.yaml` | `base_url`, `api_token` |

For automation, provide the two environment variables through your shell or secret manager. To use the CLI from any directory, save the YAML below as `~/.config/canvas-cli/config.yaml` with permissions `0600`.

```yaml
base_url: https://canvas.example.edu
api_token: YOUR_CANVAS_API_TOKEN
```

The CLI reads the current directory's exact `.env`. It applies configuration per field and rejects a local Canvas origin change that would send an inherited token to a different server. Set the URL and token together when switching institutions. Keep tokens and local credential files private.

## Commands

| Command | Result |
| --- | --- |
| `canvas auth check` | Confirm credentials and show the current user's name and email. |
| `canvas courses` | List active courses with IDs, codes, names and terms. |
| `canvas todo` | Combine personal student tasks with unsubmitted assignments due in the next 14 days. |
| `canvas todo --days 7` | Keep deadlines within the next seven 24-hour periods. |
| `canvas assignments --course 1234` | List assignments, deadlines, points, submission status and visible scores. |
| `canvas assignments --course 1234 --upcoming` | Keep assignments with future deadlines, including early submissions. |
| `canvas assignment 5678 --course 1234` | Show one assignment and its cleaned Markdown description. |
| `canvas grades` | Show Canvas current grades for active student courses. |
| `canvas grades --course 1234` | Show the latest 20 visible graded assignments. |
| `canvas files --course 1234` | List file IDs, names, sizes and update times. |
| `canvas files --course 1234 --download --out ./CS101` | Sync the course files into `./CS101`. |
| `canvas api /api/v1/courses/1234/modules` | Query a Canvas GET endpoint and print its JSON response. |

Append `--json` for one compact value on stdout. Lists return arrays, including `[]` for an empty result. Missing values such as hidden grades or undated assignments are `null`. Times in JSON use RFC 3339. Text uses local time. Diagnostics go to stderr. Run `canvas <command> --help` for command examples.

The default `todo` also keeps overdue and undated items in the personal list. `--days` excludes both. Assignments with uncertain submission status, such as some paper or external tool submissions, stay out of the supplemental scan. A partial todo result remains on stdout with a warning for each failed lookup on stderr.

## Generic API queries

Start with a built-in command for its smaller output. For other resources, find the endpoint and parameters in the [Canvas API quick reference](docs/canvas-api-reference.md).

```sh
canvas api /api/v1/courses/1234/modules
canvas api /api/v1/courses/1234 -q 'include[]=syllabus_body' -q 'include[]=term' --raw
canvas api /api/v1/courses/1234/modules -q 'per_page=50' --paginate --json
```

Use paths under `/api/v1/` on the configured Canvas origin. Repeat `-q` to add parameters. Use `-X GET` if you want to specify the method explicitly. The default output is indented JSON. `--raw` and `--json` produce compact JSON. `--paginate` collects all array pages in memory. Request only the pages and fields you need.

The CLI rejects method overrides, credentials and impersonation parameters in the query, as well as cross-origin pagination and redirects. Known side effects require confirmation from terminal input with prompts visible on stderr. Enter `y` or `yes` to approve a displayed request. Other answers, EOF and piped input leave it unconfirmed. New or institution-specific GET endpoints may have side effects beyond the documented checks.

## File sync

```sh
canvas files --course 1234 --json
canvas files --course 1234 --download --out ./CS101 --json
```

A list reports file sizes in bytes under `size`. To download, supply both `--download` and `--out`. Use one output directory per course. The CLI creates parent folders for downloaded files. Four workers stream file contents. A suffix based on the Canvas ID distinguishes names that collide after case folding or Unicode normalization. Remote names are checked for unsafe paths, and symlink destinations are refused.

A regular local file with the same size is skipped. A same-size change on Canvas can be missed by this check. Use a fresh output directory to force a fresh copy. Downloads with a different size are staged beside the destination and replace the old file only after the byte count matches. Failed or interrupted transfers discard the temporary file. Existing unrelated files are kept.

Canvas credentials stay on the configured origin. Redirects to external HTTPS storage carry neither the Canvas authorization header nor a referrer from the previous download URL. The JSON summary reports counts and includes a `file_id` and `message` for each failure.

```json
{"downloaded":18,"skipped":42,"failed":0,"errors":[]}
```

## Exit codes and troubleshooting

| Code | Meaning |
| --- | --- |
| `0` | Complete result. |
| `1` | Runtime error or partial result. Check stderr and the download summary. |
| `2` | Invalid arguments or configuration. Use the command's help and check configuration precedence. |
| `3` | Authentication or permission failure. Verify the site and token with `canvas auth check`. A Canvas 403 can also mean the account lacks access to the requested course or file. |
| `4` | Network or server failure, or exhausted rate-limit retries. Check connectivity and retry when the service is available. |
| `130` | Interrupted. Finished downloads remain in the output directory. |

For a failed file, check the reported file ID, access permissions and whether a local file or symlink is blocking its destination. Re-running the sync skips completed files of matching size.

## Development

```sh
go test ./...
go test -race ./...
go vet ./...
go build ./cmd/canvas
```

The test suite uses local TLS mock servers and temporary download directories. It runs without Canvas credentials and requires local loopback access. Keep command parsing in `internal/cli`, Canvas and download logic in `internal/canvas`, configuration in `internal/config` and output in `internal/format`.

See [Agent usage](AGENT_USAGE.md) for shell workflows and the [feature plan](docs/feature-plan.md) for project scope.
