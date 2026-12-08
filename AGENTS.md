# Project instructions

## Start every session here

Read [docs/feature-plan.md](docs/feature-plan.md) in full at the start of every session in this project, before planning, editing, reviewing or answering project questions. Use it as the baseline for architecture, command behavior, security, documentation and phase acceptance. Follow the user's latest explicit instructions when they revise the plan.

Check the working tree, existing changes and recorded verification before resuming work. Use the plan to identify intended behavior and the repository to determine actual progress. Preserve existing user changes.

## Development

- Keep business logic in `internal/canvas` and command parsing and interaction in `internal/cli`. Use English for CLI output, help and project documentation.
- Use GET only. Enforce the plan's human confirmation rules for known side effects. Agents must leave confirmation to the user.
- Keep real credentials private. Never display or commit local `.env` contents or tokens. Use fake credentials and local mock servers in tests.
- For phased implementation, run `go test ./...` and the other checks listed for each phase. Report actual results at each phase boundary. Identify whether verification used mocks or a live Canvas account.
- Always install Python packages inside an activated virtual environment. Reuse a suitable environment or create and activate one before any `pip install`. Never install globally. Clean up temporary environments created for the task.
