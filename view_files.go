package main

import (
	"context"
	"nominal/locales"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

// filesPanel is the state of the files panel beside the terminal: the
// directory it lists of the active session's machine.
type filesPanel struct {
	pane *pane
	// followed is the directory the shell reported when the panel last listed
	// it, so that a cd lists the new one.
	followed string
	dir      string
	entries  []fileEntry
	loading  bool
	err      string
	// load counts listings, so that only the latest one's result shows.
	load int
}

func (a *app) toggleFiles() {
	a.filesOpen = !a.filesOpen
	if a.filesOpen {
		a.gitOpen = false
		a.files = filesPanel{}
		a.filesFollow(a.activePane())
	}
}

// filesFollow lists the directory of s, where its shell is when it says,
// when the panel shows another session or its shell moved.
func (a *app) filesFollow(s *pane) {
	if !a.filesOpen || s == nil {
		return
	}
	dir := ""
	switch {
	case s.term == nil:
	case s.session.kind == kindZellij: // its shells' reports stay in zellij
		dir = s.dir
	default:
		dir = s.term.Dir()
	}
	if s == a.files.pane && dir == a.files.followed {
		return
	}
	a.files = filesPanel{pane: s, followed: dir, load: a.files.load}
	a.listFiles(s, dir)
}

// listFiles lists dir of the session's machine, its home when dir is empty.
func (a *app) listFiles(s *pane, dir string) {
	if s.term == nil {
		return
	}
	f := &a.files
	f.load++
	f.loading, f.err = true, ""
	load, client, opened, sftpCon := f.load, s.client, s.files, s.sftp
	var herdrSSH *sshHerdr // a herdr pane's files are its host's
	if hp := a.herdr[s.session.place.key()]; hp != nil && s.herdrPane != "" {
		herdrSSH, _ = hp.host.(*sshHerdr)
	}
	traced, finish := a.track(context.Background(), "list files")
	go func() {
		var (
			entries []fileEntry
			err     error
		)
		if opened == nil && herdrSSH != nil {
			ctx, cancel := context.WithTimeout(traced, dialTimeout)
			client, err = herdrSSH.sshClient(ctx)
			cancel()
		}
		if opened == nil && err == nil {
			done := step(traced, "open sftp")
			opened, sftpCon, err = openFiles(client)
			done(err)
		}
		if err == nil && dir == "" {
			done := step(traced, "find home folder")
			dir, err = opened.home()
			done(err)
		}
		if err == nil {
			done := step(traced, "list folder")
			entries, err = opened.list(dir)
			done(err)
		}
		a.update(func() {
			defer finish(err)
			if s.files == nil && opened != nil {
				if s.closed {
					if sftpCon != nil {
						go func() { _ = sftpCon.Close() }() // waits for the server
					}
					return
				}
				s.files, s.sftp = opened, sftpCon
			}
			if a.files.load != load || a.files.pane != s {
				return
			}
			a.files.loading = false
			if err != nil {
				a.files.err = err.Error()
				return
			}
			a.files.dir, a.files.entries = dir, entries
		})
	}()
}

func (a *app) filesView(p *palette) {
	a.dynamic(func() {
		s := a.activePane()
		if s == nil {
			return
		}
		a.filesFollow(s)
		f := &a.files
		ui.Column().Key("files").Style(style.Width(260), style.NoShrink(true), style.BorderColor(p.border), style.BorderWidth(0, 0, 0, 1)).Children(func() {
			ui.Row().Style(style.Height(36), style.Padding(0, 6, 0, 12), style.Gap(4), style.Align(style.Center), style.BorderColor(p.border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
				ui.Text(f.dir).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.text), style.Grow(1), style.MinWidth(0), style.SingleLine(true)).TruncateStart()
				up := components.IconButton(lucide.ArrowUp(), locales.ParentFolder(), components.IconButtonCompact).Key("up").Disabled(f.dir == "" || f.pane == nil || f.pane.files == nil || f.pane.files.parent(f.dir) == f.dir)
				up.OnClick(a.act(func() {
					a.listFiles(s, s.files.parent(f.dir))
				}))
				components.IconButton(lucide.RefreshCw(), locales.Refresh(), components.IconButtonCompact).Key("refresh").Disabled(f.loading).OnClick(a.act(func() {
					a.listFiles(s, f.dir)
				}))
			})
			ui.ScrollView().Key("file-rows").TrackScroll(a.scrollFor("file-rows")).Style(style.Grow(1), style.MinHeight(0)).Children(func() {
				ui.Column().Style(style.Padding(4), style.Gap(1)).Children(func() {
					switch {
					case s.term == nil:
					case f.err != "":
						ui.Text(f.err).Style(style.FontSize(textSize(11)), style.TextColor(p.failed), style.Padding(8))
					case f.loading && len(f.entries) == 0:
						ui.Text(locales.Loading()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.Padding(8))
					}
					for _, e := range f.entries {
						a.fileRow(p, s, e)
					}
				})
			})
		})
	})
}

// fileRow opens a folder, or types a file's quoted path at the prompt.
func (a *app) fileRow(p *palette, s *pane, e fileEntry) {
	icon := lucide.File()
	if e.Dir {
		icon = lucide.Folder()
	}
	row := ui.ButtonBase().Key(e.Name).Style(style.Height(26), style.Padding(0, 8), style.Gap(8), style.Align(style.Center), style.Justify(style.Start), style.Radius(4), style.Hover(style.Background(p.hover))).Label(e.Name)
	row.OnClick(a.act(func() {
		if s.files == nil {
			return
		}
		full := s.files.join(a.files.dir, e.Name)
		if e.Dir {
			a.listFiles(s, full)
			return
		}
		s.term.Paste(shellQuote(full, s.windowsShell()) + " ")
	}))
	hidden := strings.HasPrefix(e.Name, ".")
	row.Children(func() {
		color := p.textMuted
		if hidden {
			color = p.iconFaint
		}
		ui.Icon(icon).Style(style.Width(14), style.Height(14), style.TextColor(color), style.NoShrink(true))
		textColor := p.text
		if hidden {
			textColor = p.textMuted
		}
		ui.Text(e.Name).Style(style.FontSize(textSize(12)), style.TextColor(textColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
	})
}
