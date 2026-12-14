# Project guidance

- Run `go tool framework dev`, `go tool framework build`, and `go tool framework doctor`; these use the pinned MyGo tool.
- Run `go test ./...`, `CGO_ENABLED=0 go test ./...`, `go tool mygo vet .` and `golangci-lint run` before committing. `.github/workflows/ci.yml` runs them on Linux and Windows and checks that `go tool mygo generate` leaves no diff.
- App state lives on `app` (`app.go`) and is only touched on the main thread. Goroutines (SSH dials, SFTP listings, store calls) hand results back through `a.update`, which is `Window.Update` in the app and a per-frame queue in tests and the MCP harness. Use `a.background` for store calls. Never do disk or network work inside view builders.
- Key a control with `c.Key(id)` before constructing it. Use stable keys for dynamic rows.
- Colours come from `palette.go`, which maps the design tokens onto `ui.Theme` (so Onevra follows them) and the terminal theme. Do not hard-code colours in views.
- Remotes pin their host key when they are added (`dialRemote` in `ssh.go`). Passwords live in the OS keychain through `store`, never in SQLite.
- Add schema changes as new Goose migrations in `database/migrations`, numbered after the existing ones.
- Put user-visible strings in `locales/en.json` and call the generated `locales` functions. Run `go tool mygo generate` after editing the catalog. Product names stay untranslated.
- Errors reach Sentry only through `errorreport`, and only when `SENTRY_DSN` is set. Report at boundaries (`a.report`). Call `errorreport.Flush()` before any new exit path. Do not add replay.
- Time user actions that finish off the main thread with `a.track`, and their parts with `step` (`perf.go`). Trace names must not hold paths, hosts or other user data.
- View tests drive the real view through `ui.Tester` (`view_test.go`). SSH tests use the in-process server in `ssh_test.go`, never a real host.
- herdr runs through `herdrHost` (`herdr.go`) locally, in WSL or over SSH. Tests use the fake hosts in `herdr_test.go`, never a real herdr.
