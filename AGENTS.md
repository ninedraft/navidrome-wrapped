# Repository Guidelines

## Project Structure

- `navidrome-plugin/` contains the Go WASM plugin. `main.go` registers lifecycle and scheduler callbacks, and `manifest.json` declares Navidrome permissions.
- `spec.md` defines the Navidrome v0.65.0 target, report format, SQLite schema, and planned web service. Check it before changing collection, storage, or API behavior.
- The root `go.mod` requires Go 1.27.5 and pins the Navidrome PDK. The `Makefile` writes the installable plugin to the ignored `dist/` directory.

## Build and Development

- `make build-plugin` builds the WASI module and packages it with its manifest as `dist/navidrome-wrapped.ndp`.
- To smoke-test locally, copy the `.ndp` into the plugins directory of a Navidrome v0.65.0 test instance and enable it. Check the on-load refresh log and nightly schedule registration.
- `go test ./...` runs package tests on the host. The bootstrap currently compiles with this command and has no test files.

## Coding Style and Tests

Run `gofmt -w` on changed Go files. Use idiomatic Go names and keep the exported callback signatures aligned with the Navidrome PDK. Wrap errors with `%w` and enough context to identify the failed operation.

Install the pinned linter with `mise install --locked golangci-lint`. After each task, run `mise exec -- golangci-lint run ./...` from the repository root and fix any reported issues.

Put tests beside the code in `*_test.go` files and package `*_testing`. Use the standard `testing` package and name test functions `TestXxx`. If tests can run independently - use `t.Parallel()`. Use `synctest` package if test run include waiting on timers.

For report changes, cover the December 1 cutoff and unresolved plays. For ingest changes, verify that a retry or stale upload preserves the right snapshot. The project has no configured coverage threshold. 

Load $use-modern-go skill then working with go code.

## Task Tracking and Local Notes

Track project work in Todoist. Read the Git-ignored `tweaks.md` when present for the project link and local development notes.

## Commits and Pull Requests

Use short, action-oriented commit subjects such as `Bootstrap Navidrome Wrapped plugin`. In pull requests, summarize the behavior change and list the checks you ran. Link a relevant issue when one exists. Include screenshots for visible card changes and update `spec.md` when a documented contract changes.
