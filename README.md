# Nominal

![SSH and terminal workspace](assets/nominal-readme-banner.png)

A native SSH manager and terminal built with MyGo, the framework packages and
Onevra from [auron-labs/mygo](https://github.com/auron-labs/mygo).

- The **sidebar** lists your sessions grouped by place: this computer, each
  WSL distribution, and each saved remote with its status. A session is a
  shell started in a folder; filter the list by All, herdr, SSH or Local.
  - On Linux and macOS, local shells come from `/etc/shells` and `$SHELL`.
  - On Windows, they are PowerShell, cmd, Git Bash and WSL distributions.
  - Add any other shell in Settings → Connections by choosing its program,
    such as an `.exe` on Windows.
- **Tabs** are the terminals of the selected session, each starting in the
  folder of the tab it was opened from.
  - Split a tab to open a second terminal beside it.
  - Find text in the scrollback.
  - Open the files panel to browse the local disk or the remote over SFTP.
    Click a file to paste its quoted path.
  - Paste or drop files to type their paths. SSH sessions upload them to `/tmp`
    first; WSL sessions get the distribution's path.
  - Paste an image to type the path of a temporary copy. SSH sessions ask
    whether to upload it to `/tmp` or paste it as base64.
- Sessions and their tabs come back the next time you start the app.
- **herdr** sessions list every [herdr](https://herdr.dev) workspace under
  the session and show the chosen workspace's panes as tabs, on this computer,
  in WSL, or on a remote with herdr turned on. The sidebar lists every agent
  with its project and state; click one to open its pane. Agents that start
  waiting for you can notify you, and new tabs can start an agent.
  Settings → herdr finds, installs and updates herdr.
  - Clicks, drags and the wheel reach programs in herdr panes that ask for the
    mouse. The right button keeps the terminal's menu, and Shift+drag selects
    without sending anything.
  - herdr's keybindings work in herdr panes, read from this computer's herdr
    `config.toml` (`HERDR_CONFIG_PATH` if set): workspaces, tabs, panes,
    splits, agents and detach. `reload_config` reads the file again. Help,
    zoom, resize and copy modes, moving tabs, worktree open and remove, and
    custom commands are not supported. App shortcuts come first when a direct
    binding uses the same keys.
- **tmux**, **zellij** and **herdr-core** sessions list every tmux or zellij
  session, or herdr-core terminal, at their place as tabs, each attached in its
  own terminal, on this computer, in WSL or on a remote. New session offers
  them where they are installed. A new tab starts one in the shown tab's
  folder; closing a tab ends it, and closing the sidebar session leaves them
  running. In herdr-core, Ctrl+Alt+Shift+N (Cmd+Shift+N on macOS) opens a
  workspace and Ctrl+Alt+Shift+W (Cmd+Shift+W) closes the shown one, and an
  agent's tab takes the agent's title.
- Press **Shift twice** to open the command palette and jump to any session,
  tab or herdr pane, or open a shell or SSH tab at any place. App shortcuts use Ctrl+Shift (Cmd on macOS) so plain Ctrl
  keys reach the shell; change them in Settings → Keyboard.
- Terminals follow the shell's title (OSC 0/2) and folder (OSC 7), show program
  notifications (OSC 9/777), ask before a program reads the clipboard (OSC 52),
  and warn before closing an SSH tab whose command is still running (OSC 133)
  or a herdr tab whose agent is working.
- **Add remote** tests the connection before saving and pins the server's host
  key, so a changed key is refused later. Passwords are stored in the OS
  keychain. Key authentication uses the chosen identity file, the default keys
  in `~/.ssh`, or a running ssh-agent; encrypted keys need the agent.

Requires Go 1.27.3 and the native libraries MyGo needs on your platform.

```sh
go tool framework dev
go tool framework build
go tool framework doctor
```

Before committing, run the checks that `.github/workflows/ci.yml` runs on Linux
and Windows:

```sh
go test ./...
CGO_ENABLED=0 go test ./...
go tool mygo vet .
golangci-lint run
```

CI also fails if `go tool mygo generate` would change a file.

## Data

Remotes, sessions and preferences are stored in `mygo-terminal/app.db`.

| Platform | Location |
| --- | --- |
| macOS | `~/Library/Application Support` |
| Windows | `%AppData%` |
| Linux | `$XDG_CONFIG_HOME` (usually `~/.config`) |

Run with `-data-dir DIR` to use another directory. Migrations live in
`database/migrations`.

## Error reports

Set `SENTRY_DSN` to send unexpected errors and panics to Sentry. Without it,
nothing is initialised or sent. You can turn reports off in Settings → General.

## Updates

Settings → About checks for updates once `mygo.json` has an `updates` block.
Create the signing keys with `go tool mygo keygen`, add the public key and
`"github": "auron-labs/mygo-terminal"` to `updates`, and store the secret key as
the `MYGO_UPDATER_PRIVATE_KEY` repository secret, which the release workflow
passes to the build.

## Strings

User-visible strings live in `locales/en.json`. After editing the file, run
`go tool mygo generate`.

## MCP harness

```sh
go run . -mcp 127.0.0.1:8080
```

This serves the UI headlessly over Streamable HTTP at
`http://127.0.0.1:8080/mcp`, with sample remotes and a throwaway database. The
listener has no authentication, so keep it on loopback.
