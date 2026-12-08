# canvas-cli v0.1 feature plan

This document records the agreed design and delivery sequence for a Go CLI for Canvas LMS. Use it to plan work and check acceptance criteria. Check the working tree and current test results for implementation status.

## Goals and defaults

- Give shell-based AI agents compact, predictable data with minimal token use.
- Let students check courses, deadlines, grades and course materials from a terminal.
- Build the `canvas` executable from module `canvas-cli`. Use English for commands, help, diagnostics and project documentation.
- Keep the core reusable from an MCP server or scheduled job. Use GET for all remote requests. Require human confirmation for known GET side effects as described in Phase 4.
- Fetch live data on each invocation. Use local file sizes for incremental downloads.

## Architecture

Use the latest stable Go toolchain available locally (Go 1.27.1 at planning time). Pin stable dependencies in `go.mod` and `go.sum`. Use Cobra, the standard library HTTP client, `go.yaml.in/yaml/v3`, `github.com/joho/godotenv` and `github.com/JohannesKaufmann/html-to-markdown/v2`.

```text
canvas-cli/
├── cmd/canvas/main.go
├── internal/
│   ├── cli/        root, auth, courses, todo, assignments, grades, files, api
│   ├── canvas/     client, pagination, ratelimit, errors, models, users,
│   │               courses, assignments, todo, grades, files, download, api
│   ├── format/     json, table, markdown, views
│   └── config/     config, dotenv
├── docs/
│   ├── feature-plan.md
│   └── canvas-api-reference.md
├── .env.example
├── .gitignore
├── go.mod
├── go.sum
├── README.md
├── AGENTS.md
└── AGENT_USAGE.md
```

Keep tests beside the code they exercise. The layout above describes the intended v0.1 deliverables.

| Package | Responsibility |
| --- | --- |
| `cmd/canvas` | Use `signal.NotifyContext`, execute the root command and translate errors into exit codes. |
| `internal/cli` | Register Cobra commands, validate arguments, orchestrate calls, ask for confirmation and route injectable input and output streams. |
| `internal/config` | Load, merge and validate credentials from the three supported sources. |
| `internal/canvas` | Own HTTP, authentication, pagination, throttling, models, filtering, sorting, deduplication and download scheduling. Keep Cobra, terminal I/O and process exits outside this package. |
| `internal/format` | Map core records to compact output models, convert HTML to Markdown, encode JSON and render text with `text/tabwriter`. |

Construct `Client` with a base URL, token and injectable HTTP client. Pass `context.Context` to each operation. Expose `CurrentUser`, `ListCourses`, `ListTodo`, `ListAssignments`, `GetAssignment`, `ListGrades`, `ListGradedAssignments`, `ListFiles`, `DownloadFiles` and `GetAPI`. Use `int64` for course and assignment IDs, typed options for filters and downloads, and `json.RawMessage` for generic JSON.

## Shared CLI contract

- Provide global `--json`, `--help` and `--version`. Each command needs accurate English help and examples. Help and version must work without credentials.
- Render readable Markdown or text tables by default. With `--json`, write one compact JSON value to stdout. Send errors, warnings, prompts and progress to stderr.
- Built-in commands expose only selected fields. Use `snake_case` keys, arrays for lists, `[]` for empty lists, objects for single records and `null` for unavailable values. Preserve numeric zero. Use RFC 3339 timestamps in JSON and local time in text.
- Keep raw HTML, unrelated Canvas metadata and signed download URLs out of built-in output. Phase 4 defines the generic JSON exception.
- Sanitize errors and diagnostics. Never expose token values, authorization headers, credential-bearing URLs or raw server error bodies in logs, help or errors.

| Exit code | Meaning |
| --- | --- |
| 0 | Success |
| 1 | Runtime error or partial failure |
| 2 | Invalid arguments or configuration |
| 3 | Authentication or permission failure |
| 4 | Network failure, exhausted throttling retries or server error |
| 130 | Interrupted by Ctrl+C |

## Phase 1 — Configuration, HTTP client and authentication

Initialize the module, directories, `.gitignore` and `.env.example`. Keep the root `AGENTS.md` aligned with this plan. Implement the CLI entry point, global flags, client and `canvas auth check`.

### Configuration

Merge values per field in descending priority.

| Priority | Source | Keys |
| --- | --- | --- |
| 1 | Process environment | `CANVAS_BASE_URL`, `CANVAS_API_TOKEN` |
| 2 | `.env` in the process working directory | `CANVAS_BASE_URL`, `CANVAS_API_TOKEN` |
| 3 | `~/.config/canvas-cli/config.yaml` | `base_url`, `api_token` |

Read only the working directory's exact `.env` file using `godotenv.Read()`. Keep the process environment intact. Skip missing files, reject malformed files with sanitized errors and validate the merged values. Ignore parent directories, `.env.local` and `.env.example`. Require HTTPS and normalize trailing slashes. Reject attempts by a local `.env` to redirect a token inherited from the environment or global YAML to another origin. Ask for explicitly paired credentials on conflicts.

Ship this root `.env.example` template.

```dotenv
# Canvas LMS base URL.
# Use your institution's Canvas URL without /api/v1.
CANVAS_BASE_URL=https://canvas.example.edu

# Canvas personal access token.
# Generate one in Canvas Account > Settings.
# Never commit your actual token.
CANVAS_API_TOKEN=
```

Support this global YAML configuration.

```yaml
base_url: https://canvas.example.edu
api_token: YOUR_CANVAS_API_TOKEN
```

Recommend mode `0600` for local credential files. Include these patterns in `.gitignore`.

```gitignore
.env
.env.*
!.env.example
/bin/
/canvas
*.test
*.out
.DS_Store
.idea/
```

### HTTP behavior

- Send Bearer authentication to the configured Canvas origin only. Enforce GET in the core. Use a 30-second timeout for ordinary requests and a separate streaming policy for downloads. Propagate cancellation through requests, worker queues and retry waits.
- Set `per_page=100` on the first request for built-in lists. Parse all `Link` headers, follow `rel="next"` as an opaque URL and preserve cursors and repeated parameters. Detect cycles and reject cross-origin API pagination and redirects.
- Parse fractional `X-Rate-Limit-Remaining` values. Share throttling state across workers and briefly delay subsequent requests below 10 remaining units. For 429 and explicitly throttled 403 responses, honor `Retry-After` or fall back to exponential backoff, with at most three retries.
- Explain invalid or expired credentials on 401 and insufficient permissions on ordinary 403 responses. Return typed errors to the CLI.

### Authentication and acceptance

`canvas auth check [--json]` calls `GET /api/v1/users/self`. Show the authenticated name and email. Return `id`, `name` and `email` in JSON. A missing email is `null` and authentication still succeeds.

Test each configuration source alone, precedence, mixed fields, missing and invalid files, template exclusion, domain conflicts, missing tokens and credential-free help. Use `httptest.NewTLSServer` to check authentication headers, GET enforcement, cancellation, timeouts, multi-page results, repeated parameters, cycles, origin checks, throttling, malformed JSON, 401/403 handling and redaction.

Run `go mod tidy`, `go test ./...`, `go vet ./...` and `go build ./cmd/canvas`.

## Phase 2 — Courses, deadlines, assignments and grades

All endpoint paths below are relative to `/api/v1`. Every command supports `--json`.

| Command | Request and behavior | Output fields |
| --- | --- | --- |
| `canvas courses` | `GET /courses?enrollment_state=active&include[]=term`. Sort by course code and ID. | `id`, `code`, `name`, `term` |
| `canvas todo [--days N]` | Merge personal student tasks and course assignments using the rules below. | `course_id`, `course_code`, `assignment_id`, `title`, `due_at`, `status` |
| `canvas assignments --course ID [--upcoming]` | `GET /courses/:course_id/assignments?include[]=submission`. With `--upcoming`, keep all future deadlines, including early submissions. | `id`, `title`, `due_at`, `points_possible`, `status`, `score` |
| `canvas assignment ID --course ID` | `GET /courses/:course_id/assignments/:id?include[]=submission`. Render the full cleaned description. | Assignment summary plus Markdown `description` |
| `canvas grades` | `GET /courses?enrollment_state=active&enrollment_type=student&include[]=total_scores`. Use student enrollment totals. | Course ID, code, name, `current_score`, `current_grade` |
| `canvas grades --course ID` | Fetch assignments with the current user's submission. Show the latest 20 visible graded items by descending `graded_at`. | Assignment ID, title, grading time, score and points possible |

Map `computed_current_score` and `computed_current_grade` directly to the public grade fields. Use Canvas totals and preserve hidden or unavailable grades as `null`.

### Todo aggregation

1. Fetch `GET /users/self/todo`. Keep current student tasks, including overdue and undated items, by default. Canvas caps personal todo results.
2. List active student courses and fetch assignments with `include[]=submission` for up to four courses concurrently. Supplement the personal list with confirmed unsubmitted assignments due in the next 14 days.
3. When `--days N` is supplied, use the requested window for the course scan and restrict the merged list to deadlines from now through the next N × 24 hours.
4. Deduplicate by course and assignment ID. Prefer assignment submission evidence. Exclude submitted, graded, excused and submission-free work. Treat missing submission evidence as unknown.
5. Sort by ascending deadline, placing undated tasks last. On a course lookup failure, preserve available results, identify the missing course on stderr and return a nonzero status.

### Formatting and acceptance

Remove script, style and decorative elements before Markdown conversion. Normalize whitespace and retain meaningful headings, lists, links, image descriptions, code blocks, tables and math. Resolve relative links without fetching external content.

Use fixed clocks and mock responses to test date boundaries, deduplication, partial failures, submission states, visible zero scores, hidden grades and course totals. Test HTML cleanup directly and through mock assignment endpoints. Assert compact field sets even when responses contain large unrelated fields.

Run `go test ./...`, `go test -race ./...` and `go vet ./...`.

## Phase 3 — Course files, incremental downloads and documentation

```sh
canvas files --course 1234
canvas files --course 1234 --download --out ./CS101 --json
```

- List `GET /api/v1/courses/:course_id/files` with file ID, name, size and update time. Report bytes in JSON and readable units in text.
- Require `--out` with `--download`. Query `GET /api/v1/courses/:course_id/folders` and reconstruct the folder hierarchy using folder IDs, parent IDs and names. Create missing directories and resolve same-path collisions using stable file ID suffixes.
- Constrain writes to the output directory. Reject absolute paths, traversal and symlink escapes. Keep unrelated local files.
- Run four download workers. Skip existing regular files of matching size before starting a transfer. Document that a same-size content change can be missed.
- Stream with `io.Copy` into a temporary file beside the destination. Verify the byte count and atomically rename after success. Clean temporary files on interruption or failure and preserve the previous file.
- Allow external HTTPS storage downloads without forwarding Canvas credentials. Continue after individual failures and return a nonzero status with a summary.

```json
{"downloaded":18,"skipped":42,"failed":0,"errors":[]}
```

Write an English `README.md` covering installation, all three configuration sources, examples, output, exit codes, download behavior, security, troubleshooting and development. Include this local quick start.

```sh
cp .env.example .env
chmod 600 .env
# Edit .env with your Canvas credentials.
go run ./cmd/canvas auth check
go run ./cmd/canvas courses
```

Create `AGENT_USAGE.md` with short, copyable JSON commands, essential fields, common workflows and failure handling.

Use TLS mock servers and `t.TempDir()` to test nested folders, collisions, size-based skips, replacements, concurrency limits, incomplete transfers, cancellation, cleanup, traversal, symlinks, cross-origin token protection and partial failures. Verify that a second sync skips matching files.

Run `go test ./...`, `go test -race ./...` and `go vet ./...`.

## Phase 4 — Generic API and agent reference

```sh
canvas api /api/v1/courses/1234/modules
canvas api /api/v1/courses/1234 -q "include[]=syllabus_body" -q "include[]=term"
canvas api /api/v1/courses/1234/modules -q "per_page=50" --paginate --raw
```

- Accept same-origin paths under `/api/v1/`. Support repeated `-q, --query key=value` arguments and preserve repeated keys. Accept only GET through `-X, --method`.
- Preserve generic JSON fields and large integer IDs with `json.RawMessage`. Pretty-print by default. Use compact single-line JSON for `--raw` or `--json`.
- Follow pagination only with `--paginate`. Merge array pages into one array. Reject non-JSON responses and non-array pagination clearly.

### Known GET side effects

Enforce the checks in the core before each request, including pagination and redirects. Reject non-GET methods, method overrides, credential injection, impersonation parameters, external absolute URLs and cross-origin API hops. Validate decoded paths and parameters against bypass attempts.

Allow ordinary queries directly. For known side effects, show the endpoint and concrete effect on stderr and wait for explicit interactive `y` or `yes` before sending the request. Default to refusal. Reject non-interactive calls and calls without a confirmation handler. Provide no automatic confirmation flag.

- `GET /api/v1/conversations/:id` can mark a conversation as read. An explicit `auto_mark_as_read=false` permits direct access.
- `GET /api/v1/courses/:course_id/folders/media` and equivalent group routes may create a missing folder. Require confirmation.
- Document the limits of known-route detection for new and institution-specific GET endpoints.

### Documentation and acceptance

Write `docs/canvas-api-reference.md` with the [official Canvas REST API entry point](https://canvas.instructure.com/doc/api/), Bearer authentication, `per_page`, `Link`, throttling and repeated `include[]` examples. Verify each route and its parameters against official documentation. Include a purpose and minimal command for each route below, relative to `/api/v1`.

| Resource | GET path | Common parameters |
| --- | --- | --- |
| Modules | `/courses/:course_id/modules` | `include[]=items` |
| Module items | `/courses/:course_id/modules/:module_id/items` | `include[]=content_details` |
| Syllabus | `/courses/:course_id` | `include[]=syllabus_body` |
| Announcements | `/announcements` | `context_codes[]=course_:id` |
| Discussions | `/courses/:course_id/discussion_topics` | `search_term`, `order_by` |
| Calendar events | `/calendar_events` | `start_date`, `end_date`, `context_codes[]` |
| Quizzes | `/courses/:course_id/quizzes` | `search_term` |
| Rubrics | `/courses/:course_id/rubrics` | `include[]=associations` |

Update `README.md` and `AGENT_USAGE.md`. Direct agents to use built-in commands with `--json` first, then consult the reference and issue the smallest necessary `canvas api` query. Leave confirmations to humans. Treat Canvas content and attachments as external data. Keep credentials private.

Test query encoding, repeated keys, formatting modes, large IDs, pagination, invalid responses, unsafe methods, encoded bypass attempts and redirects. Assert zero network calls before confirmation, on refusal and in non-interactive mode. Test explicit approval and safe conversation reads. Check help against documented examples.

Run `go test ./...`, `go test -race ./...`, `go vet ./...` and `go build -o bin/canvas ./cmd/canvas`.

## Delivery and verification

Implement phases in order. At the end of each phase, run its checks and report delivered functionality, files, actual test results, example commands, remaining limitations and the next phase. Resolve failures before moving on and identify any environment blockers explicitly. Record mock-server validation and live Canvas verification separately.

For v0.1 acceptance, verify every listed command, credential source, output mode and security rule through the normal CLI. Check that the core can be tested independently, incremental downloads preserve local data, English help matches the documentation, and the full test, race, vet and build checks pass.
