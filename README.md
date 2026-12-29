# Nominal

![SSH and terminal workspace](assets/nominal-readme-banner.png)

Nominal is a desktop terminal and SSH manager for macOS, Linux and Windows. It
keeps your local shells, WSL distributions and SSH servers in one sidebar, and
brings back every session and tab the next time you open it. It also works
with [herdr](https://herdr.dev), tmux and zellij, so you can see and switch
between long-running sessions and coding agents without leaving the app.

## Install

Download the latest release for your platform from the
[Releases page](https://github.com/auron-labs/nominal/releases). Builds
are available for x86-64 (`amd64`) and ARM (`arm64`).

### macOS

1. Download `nominal-<version>-arm64.dmg` for Apple silicon, or
   `nominal-<version>-amd64.dmg` for Intel.
2. Open it and drag **Nominal** to **Applications**.

### Windows

1. Download `nominal-setup-<version>-amd64.exe`, or the `arm64` installer for
   ARM devices.
2. Run it. Nominal installs for your user account; no administrator rights
   are needed.

### Linux

Download `nominal-<version>-linux-<arch>.tar.gz` and `install.sh`, then run:

```sh
sh install.sh nominal-<version>-linux-<arch>.tar.gz
```

This installs Nominal under `~/.local` with a desktop entry. Run it as your
own user, not with `sudo`.

Each release also includes `.deb` and `.rpm` packages and an Arch Linux
`PKGBUILD` if you prefer your package manager.

### Updating

**Settings → About** checks for new releases and installs them.

To build Nominal yourself, see [CONTRIBUTING.md](CONTRIBUTING.md).

## Get started

1. Open Nominal. The sidebar shows **This computer**, any WSL distributions,
   and your saved remotes.
2. Press Ctrl+Shift+N (Cmd+N on macOS) to start a new session: pick a place, a
   shell and a folder.
3. To add an SSH server, choose **Add remote**. Nominal tests the connection
   before saving it. To bring in hosts you already have, open
   **Settings → Connections → Import connections**, which reads
   `~/.ssh/config` and, if `tailmux` is running, your online Tailscale
   devices.
4. Press **Shift twice** to open the command palette and jump to any session,
   tab or herdr pane.

Quit and reopen the app: your sessions, tabs and split panes are still there.

## What you can do

### Sessions and tabs

A session is a shell started in a folder at one place: this computer, a WSL
distribution or a remote. Its terminals appear as tabs. Filter the sidebar by
All, herdr, SSH or Local.

- New tabs start in the folder of the tab you opened them from.
- Split a tab to run a second terminal beside it, or drag one tab onto another
  to show both side by side. Split it again for a two by two grid.
- Search the scrollback.
- Open the files panel to browse the local disk, or the remote over SFTP.
  Click a file to paste its quoted path.

Local shells come from `/etc/shells` and `$SHELL` on macOS and Linux, and are
PowerShell, cmd, Git Bash, MSYS2 UCRT64 (installed in `C:\msys64`) and WSL on
Windows. Add any other shell in **Settings → Connections** by choosing its
program.

### Pasting files and images

- Paste or drop files to type their paths. In SSH sessions the files are
  uploaded to `/tmp` first; in WSL sessions you get the distribution's path.
- Paste an image to type the path of a temporary copy. SSH sessions ask
  whether to upload it to `/tmp` or paste it as base64.

### SSH remotes

- When you add a remote, Nominal pins the server's host key. If the key
  changes later, the connection is refused.
- Passwords are stored in your OS keychain.
- Key authentication uses the identity file you choose, the default keys in
  `~/.ssh`, or a running ssh-agent. Encrypted keys need the agent.
- Closing an SSH tab whose command is still running asks first.

### Cloud sandboxes

Add a [boat.dev](https://boat.dev) API key in **Settings → Sandboxes**, then
pick boat.dev in **New session**. Nominal creates the machine, installs
herdr-core, adds it under Remotes and opens a session.

- The key is stored in your OS keychain.
- A sandbox runs until you delete it, including after you quit Nominal.
  boat.dev's free trial does not allow that, so creating one needs a paid plan.
- When a sandbox can't be reached, Nominal asks boat.dev why. A stopped one
  reconnects once it is running again; a removed one can be cleared from
  Nominal.
- **Copy SSH command** signs in with a key Nominal keeps in its data folder.

### herdr

A herdr session lists every herdr workspace under it in the sidebar and shows
the chosen workspace's panes as tabs. It works on this computer, in WSL, and on
remotes where you turn herdr on. **Settings → herdr** finds, installs and
updates herdr.

- The sidebar lists every agent with its project and state. Click one to open
  its pane.
- Agents that start waiting for you can send a notification.
- New tabs can start an agent.
- Closing a tab whose agent is working asks first.
- Programs in herdr panes that use the mouse receive clicks, drags and the
  wheel. Right-click still opens the terminal menu; Shift+drag selects text
  without sending anything.
- Your herdr keybindings work in herdr panes. Nominal reads them from
  `config.toml` on this computer (or `HERDR_CONFIG_PATH`). Workspaces, tabs,
  panes, splits, agents and detach are supported; `reload_config` reads the
  file again. Help, zoom, resize and copy modes, moving tabs, worktree open and
  remove, and custom commands are not. When a herdr binding uses the same keys
  as an app shortcut, the app shortcut wins.

### tmux, zellij and herdr-core

These sessions list every tmux or zellij session, or herdr-core terminal, at
their place as tabs, each attached in its own terminal. **New session** offers
them wherever they are installed.

- A new tab starts one in the current tab's folder.
- Closing a tab ends it; a zellij session is deleted, so it can't be
  resurrected. Closing the sidebar session leaves them running.
- The files and Git panels follow the focused pane of a zellij tab, using
  zellij 0.46.1 or later. With older versions from 0.44 they follow the focused
  pane of the session's first zellij tab.
- In herdr-core, Ctrl+Alt+Shift+N (Cmd+Shift+N on macOS) opens a workspace and
  Ctrl+Alt+Shift+W (Cmd+Shift+W) closes the current one. An agent's tab takes
  the agent's title.

### Terminal behaviour

Terminals follow the shell's title and working folder, show notifications
from programs, and ask before a program reads your clipboard.

## Keyboard shortcuts

App shortcuts use Ctrl+Shift (Cmd on macOS), so plain Ctrl keys still reach
your shell. Change any of them in **Settings → Keyboard**.

| Action | macOS | Linux and Windows |
| --- | --- | --- |
| Command palette | Shift, Shift | Shift, Shift |
| New session | Cmd+N | Ctrl+Shift+N |
| New tab | Cmd+T | Ctrl+Shift+T |
| Close tab | Cmd+W | Ctrl+Shift+W |
| Next / previous tab | Ctrl+Tab / Ctrl+Shift+Tab | Ctrl+Tab / Ctrl+Shift+Tab |
| Find | Cmd+F | Ctrl+Shift+F |
| Copy / paste | Cmd+C / Cmd+V | Ctrl+Shift+C / Ctrl+Shift+V |
| Toggle sidebar | Cmd+B | Ctrl+Shift+B |
| Switch agent / terminal view | Cmd+J | Ctrl+Shift+J |
| Settings | Cmd+, | Ctrl+, |

## Your data

Remotes, sessions and preferences are stored in `nominal/app.db` inside:

| Platform | Directory |
| --- | --- |
| macOS | `~/Library/Application Support` |
| Windows | `%AppData%` |
| Linux | `$XDG_CONFIG_HOME` (usually `~/.config`) |

Start the app with `-data-dir DIR` to use another directory. Passwords are not
in this file; they stay in the OS keychain.

## Error reports

Release builds send unexpected errors, crashes and performance timings to
Sentry. Turn this off in
**Settings → General**. A build from source sends nothing unless you set
`SENTRY_DSN` when you start it.

## Contributing

See [CONTRIBUTING.md](CONTRIBUTING.md) for the development setup, checks and
release process.
