# Contributing to Nominal

Nominal is built with MyGo, the framework packages and Onevra from
[auron-labs/mygo](https://github.com/auron-labs/mygo).

## Set up

You need [mise](https://mise.jdx.dev) and the native libraries MyGo needs on
your platform.

```sh
mise run setup            # Go modules and Git hooks
go tool framework doctor  # reports any missing native libraries
mise run dev              # run from source with live reload
```

## Build and install from source

```sh
mise run build          # package into build/<os>-<arch>/
mise run build:install  # build, then install for the current user
```

`build:install` puts the app in:

| Platform | Location |
| --- | --- |
| macOS | `/Applications/Nominal.app` (set `NOMINAL_APP_DIR` to change) |
| Linux | `~/.local`, with a desktop entry |
| Windows (Git Bash) | `%LOCALAPPDATA%\Programs`, through the installer |

On macOS the build is signed with your Apple Development identity, or with
`NOMINAL_SIGN_IDENTITY` if set. A stable signature keeps the app's Keychain
access and other permissions across rebuilds.

## Check your changes

CI (`.github/workflows/ci.yml`) runs these on Linux and Windows. Run them
before committing:

```sh
mise run check
go test ./...
CGO_ENABLED=0 go test ./...
go tool mygo vet .
golangci-lint run
```

CI also fails if `go tool mygo generate` would change a file.

## Strings

User-visible strings live in `locales/en.json`. After editing it, run
`go tool mygo generate`.

## Database

The schema is managed by Goose migrations in `database/migrations`. Add a
change as a new migration numbered after the existing ones.

## Error reports and performance

Errors, panics and performance traces go to Sentry only when a DSN is set:
either baked into the build or from `SENTRY_DSN` at startup. Without one,
nothing is initialised or sent.

In Sentry's performance view:

- `ui.action.click`, `ui.action.key` and `ui.action.tap`: inputs that took over
  100 ms to show their result, including the work they wait for.
- `ui.frame`: frames over 50 ms, at most one every 10 seconds, with a span per
  phase.
- `action`: work such as `connect ssh` or `list files`, with a `step` span for
  each part and command.
- `app.start`: launch to the first window.

Work that continues off the main thread is traced with `a.track`, and its parts
with `step` (`perf.go`).

## MCP harness

```sh
go run . -mcp 127.0.0.1:8080
```

This serves the UI headlessly over Streamable HTTP at
`http://127.0.0.1:8080/mcp`, with sample remotes and a throwaway database. The
listener has no authentication, so keep it on loopback.

## Releases

Pushes to `main` run
[auron-labs/release-actions](https://github.com/auron-labs/release-actions).
Merging its release pull request builds and publishes the release, and
installed apps update from it (Settings → About).

The repository needs these secrets: `APP_ID` and `APP_PRIVATE_KEY` (a GitHub
App with contents, issues and pull requests write access),
`MYGO_UPDATER_PRIVATE_KEY` (the secret half of `updates.publicKey` in
`mygo.json`) and, for error reports, `SENTRY_DSN`.
