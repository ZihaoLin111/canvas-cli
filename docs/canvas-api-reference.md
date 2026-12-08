# Canvas API quick reference

Start with the built-in commands for compact JSON. Use `canvas api` when you need a field or resource they do not cover. Endpoint permissions and available features depend on your institution and Canvas role. See the [official Canvas REST API documentation](https://canvas.instructure.com/doc/api/).

## Query conventions

- Pass a path starting with `/api/v1/`. The CLI sends the configured token as an HTTPS Bearer header on the configured Canvas origin. Set up the token as described in the [configuration guide](../README.md#build-and-configure). Keep tokens out of query strings and command arguments.
- Add parameters with repeatable `-q 'key=value'` flags. Repeat `-q 'include[]=…'` for each supported expansion. Quote shell arguments containing brackets, spaces or question marks.
- Use `-q 'per_page=20'` to request a page size. Canvas can cap that size. By default the CLI prints the first page. Add `--paginate` to follow Canvas's `Link` header and merge all array pages. Object responses, such as a single course, can be queried without `--paginate`. [Canvas pagination](https://developerdocs.instructure.com/services/canvas/basics/file.pagination)
- Use `--raw` or `--json` for compact single-line JSON. The generic command keeps response fields and numeric values, including large IDs. Responses can contain private data, HTML or signed links.
- Canvas can throttle requests. The CLI reads `X-Rate-Limit-Remaining` and backs off when quota is low. It retries rate-limit responses up to three times and uses `Retry-After` when present. [Canvas throttling](https://developerdocs.instructure.com/services/canvas/basics/file.throttling)

```sh
canvas api /api/v1/courses/1234 -q 'include[]=syllabus_body' -q 'include[]=term' --raw
```

## Useful endpoints

The paths below start at `/api/v1`. Replace the example IDs using `canvas courses --json` and the relevant list results.

| Resource | GET path after `/api/v1` | Common parameters and use |
| --- | --- | --- |
| Modules | `/courses/:course_id/modules` | `include[]=items` adds items inline when Canvas can provide them. [Modules API](https://canvas.instructure.com/doc/api/modules.html) |
| Module items | `/courses/:course_id/modules/:module_id/items` | `include[]=content_details` adds linked content and lock details. Use this route if the module response omits its items. [Modules API](https://canvas.instructure.com/doc/api/modules.html) |
| Syllabus | `/courses/:course_id` | `include[]=syllabus_body` returns the syllabus HTML for one course. [Courses API](https://canvas.instructure.com/doc/api/courses.html) |
| Announcements | `/announcements` | Required `context_codes[]=course_:id` selects a course. Use `start_date` to set the earliest date. [Announcements API](https://canvas.instructure.com/doc/api/announcements.html) |
| Discussions | `/courses/:course_id/discussion_topics` | `search_term` filters by title. `order_by=recent_activity` orders by recent activity. [Discussions API](https://canvas.instructure.com/doc/api/discussion_topics.html) |
| Calendar events | `/calendar_events` | `start_date` and `end_date` set the date range. `context_codes[]=course_:id` selects a course calendar. [Calendar Events API](https://canvas.instructure.com/doc/api/calendar_events.html) |
| Quizzes | `/courses/:course_id/quizzes` | `search_term` filters quizzes by partial title. [Quizzes API](https://canvas.instructure.com/doc/api/quizzes.html) |
| Rubrics | `/courses/:course_id/rubrics` | Lists active rubrics. Use `/courses/:course_id/rubrics/:rubric_id` with `include[]=associations` for the associations of one rubric. [Rubrics API](https://canvas.instructure.com/doc/api/rubrics.html) |

```sh
canvas api /api/v1/courses/1234/modules -q 'include[]=items' --raw
canvas api /api/v1/courses/1234/modules/56/items -q 'include[]=content_details' --raw
canvas api /api/v1/courses/1234 -q 'include[]=syllabus_body' --raw
canvas api /api/v1/announcements -q 'context_codes[]=course_1234' --raw
canvas api /api/v1/courses/1234/discussion_topics -q 'order_by=recent_activity' --raw
canvas api /api/v1/calendar_events -q 'context_codes[]=course_1234' -q 'start_date=2026-12-08' -q 'end_date=2026-12-15' --raw
canvas api /api/v1/courses/1234/quizzes -q 'search_term=quiz' --raw
canvas api /api/v1/courses/1234/rubrics --raw
canvas api /api/v1/courses/1234/rubrics/56 -q 'include[]=associations' --raw
```

## GET requests with side effects

Some GET endpoints can change Canvas state. For known cases, the CLI shows the endpoint and effect on stderr and waits for a human to enter `y` or `yes`. Confirmation requires terminal input and terminal stderr. Piped answers are refused. The same check applies to pagination and redirects.

- `/api/v1/conversations/:id` can mark the conversation as read. Add exactly one `auto_mark_as_read=false` to read it without changing that state. [Conversations API](https://canvas.instructure.com/doc/api/conversations.html)
- `/api/v1/courses/:id/folders/media` and `/api/v1/groups/:id/folders/media` can create a missing media folder. [Files API](https://canvas.instructure.com/doc/api/files.html)
- Assignment submission reads that request `include[]=read_status` can mark submissions as read. Leave that expansion out when you only need submission data. [Submissions API](https://canvas.instructure.com/doc/api/submissions.html)

```sh
canvas api /api/v1/conversations/56 -q 'auto_mark_as_read=false' --raw
```

New routes or institution-specific extensions can have additional side effects that the CLI cannot identify. Check the endpoint's documentation before issuing unfamiliar requests.
