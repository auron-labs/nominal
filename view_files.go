package main

import (
	"context"
	"mygo-terminal/locales"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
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
	if s.term != nil {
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
	go func() {
		var (
			entries []fileEntry
			err     error
		)
		if opened == nil && herdrSSH != nil {
			ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
			client, err = herdrSSH.sshClient(ctx)
			cancel()
		}
		if opened == nil && err == nil {
			opened, sftpCon, err = openFiles(client)
		}
		if err == nil && dir == "" {
			dir, err = opened.home()
		}
		if err == nil {
			entries, err = opened.list(dir)
		}
		a.update(func() {
			if s.files == nil && opened != nil {
				if s.closed {
					if sftpCon != nil {
						_ = sftpCon.Close()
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

func (a *app) filesView(c *ui.Context, p *palette, s *pane) {
	a.filesFollow(s)
	f := &a.files
	ui.Column(c.Key("files")).Width(260).Shrink(0).BorderWidth(0, 0, 0, 1).BorderColor(p.border).Children(func() {
		ui.Row(c).Height(36).Padding(0, 6, 0, 12).Gap(4).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.border).Children(func() {
			ui.Text(c, f.dir).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.text).Grow(1).MinWidth(0).SingleLine().TruncateStart()
			up := components.IconButton(c.Key("up"), lucide.ArrowUp(), locales.ParentFolder(), components.IconButtonCompact).Disabled(f.dir == "" || f.pane == nil || f.pane.files == nil || f.pane.files.parent(f.dir) == f.dir)
			if up.Clicked() {
				a.listFiles(s, s.files.parent(f.dir))
			}
			if components.IconButton(c.Key("refresh"), lucide.RefreshCw(), locales.Refresh(), components.IconButtonCompact).Disabled(f.loading).Clicked() {
				a.listFiles(s, f.dir)
			}
		})
		ui.Scroll(c).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(4).Gap(1).Children(func() {
				switch {
				case s.term == nil:
				case f.err != "":
					ui.Text(c, f.err).FontSize(textSize(c, 11)).TextColor(p.failed).Wrap().Padding(8)
				case f.loading && len(f.entries) == 0:
					ui.Text(c, locales.Loading()).FontSize(textSize(c, 11)).TextColor(p.textMuted).Padding(8)
				}
				for _, e := range f.entries {
					a.fileRow(c, p, s, e)
				}
			})
		})
	})
}

// fileRow opens a folder, or types a file's quoted path at the prompt.
func (a *app) fileRow(c *ui.Context, p *palette, s *pane, e fileEntry) {
	icon := lucide.File()
	if e.Dir {
		icon = lucide.Folder()
	}
	row := ui.ButtonBase(c.Key(e.Name)).Height(26).Padding(0, 8).Gap(8).AlignItems(ui.Center).Justify(ui.Start).Radius(4).Label(e.Name)
	if row.Hovered() {
		row.Background(p.hover)
	}
	hidden := strings.HasPrefix(e.Name, ".")
	row.Children(func() {
		color := p.textMuted
		if hidden {
			color = p.iconFaint
		}
		ui.Icon(c, icon).Size(14, 14).TextColor(color).Shrink(0)
		text := ui.Text(c, e.Name).FontSize(textSize(c, 12)).SingleLine().Ellipsis("…").MinWidth(0)
		if hidden {
			text.TextColor(p.textMuted)
		} else {
			text.TextColor(p.text)
		}
	})
	if !row.Clicked() || s.files == nil {
		return
	}
	full := s.files.join(a.files.dir, e.Name)
	if e.Dir {
		a.listFiles(s, full)
		return
	}
	s.term.Paste(shellQuote(full, s.windowsShell()) + " ")
}
