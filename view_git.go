package main

import (
	"context"
	"nominal/locales"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	s "github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

// gitPanelWidth is the width of the changes beside the terminal.
const gitPanelWidth = 400

// gitPanel is the state of the changes panel: the file whose diff shows, its
// diff, and when the changes it was read with were.
type gitPanel struct {
	selected string
	diff     []diffLine
	diffOf   string
	diffErr  string
	readAt   time.Time
	reading  bool
}

func (a *app) toggleGit() {
	a.gitOpen = !a.gitOpen
	if a.gitOpen {
		a.filesOpen = false
		a.gitUI = gitPanel{}
		a.git.refresh()
	}
	a.changed()
}

// changesButton opens the changes of the shown folder's repository, and says
// how many files changed; it hides outside a repository.
func (a *app) changesButton(p *palette) {
	a.dynamic(func() {
		if !a.git.ok {
			return
		}
		n := len(a.git.data.files)
		b := ui.ButtonBase().Key("changes").Style(s.Height(28), s.Padding(0, 8), s.Gap(6), s.Radius(radiusSm), s.Align(s.Center), s.Hover(s.Background(p.hover))).
			Label(locales.GitChanges()).Tooltip(locales.GitChanges()).AccessSelected(a.gitOpen)
		if a.gitOpen {
			b.Style(s.Background(p.hover))
		}
		b.Children(func() {
			ui.Icon(lucide.GitCompare()).Style(s.Width(14), s.Height(14), s.TextColor(p.textMuted))
			if n > 0 {
				ui.Text(strconv.Itoa(n)).Style(s.FontSize(textSize(11)), s.TextColor(p.textMuted), s.SingleLine(true))
			}
		})
		b.OnClick(a.act(a.toggleGit))
	})
}

// gitView lists the changed files of the shown folder's repository, and the
// diff of the one chosen.
func (a *app) gitView(p *palette) {
	a.dynamic(func() {
		pn := a.activePane()
		if pn == nil || !a.git.ok {
			return
		}
		g := a.git.data
		if a.gitUI.selected == "" && len(g.files) > 0 {
			a.gitUI.selected = g.files[0].path
		}
		a.gitPanelView(p, pn, g)
	})
}

func (a *app) gitPanelView(p *palette, pn *pane, g gitChanges) {
	caption := func(text string, color s.Color) ui.Element {
		return ui.Text(text).Style(s.FontSize(textSize(11)), s.TextColor(color), s.SingleLine(true))
	}
	counts := func(added, deleted int) {
		if added > 0 {
			caption("+"+strconv.Itoa(added), p.connected).Style(s.NoShrink(true))
		}
		if deleted > 0 {
			caption("−"+strconv.Itoa(deleted), p.failed).Style(s.NoShrink(true))
		}
	}
	ui.Column().Key("git").Style(s.Width(gitPanelWidth), s.NoShrink(true), s.BorderColor(p.border), s.BorderWidth(0, 0, 0, 1)).Children(func() {
		ui.Row().Style(s.Height(44), s.NoShrink(true), s.Padding(0, 8, 0, 16), s.Gap(8), s.Align(s.Center), s.BorderColor(p.border), s.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Icon(lucide.GitBranch()).Style(s.Width(14), s.Height(14), s.TextColor(p.textMuted), s.NoShrink(true))
			branch := g.branch
			if branch == "" {
				branch = locales.GitDetached()
			}
			ui.Text(branch).Style(s.FontSize(textSize(13)), s.FontWeight(600), s.TextColor(p.text), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
			if g.ahead > 0 {
				caption("↑"+strconv.Itoa(g.ahead), p.textMuted).Style(s.NoShrink(true)).Tooltip(locales.GitAhead(g.ahead))
			}
			ui.Spacer()
			components.IconButton(lucide.RefreshCw(), locales.Refresh(), components.IconButtonPlain).Key("refresh").OnClick(a.act(a.git.refresh))
			components.IconButton(lucide.X(), locales.CloseChanges(), components.IconButtonPlain).Key("close").OnClick(a.act(func() {
				a.gitOpen = false
			}))
		})
		ui.ScrollView().Key("files").TrackScroll(a.scrollFor("git-files")).Style(s.MaxHeight(240), s.NoShrink(true), s.BorderColor(p.border), s.BorderWidth(0, 0, 1, 0)).Scrollbars(false).Children(func() {
			ui.Column().Style(s.Padding(8, 8, 10, 8), s.Gap(2)).Children(func() {
				ui.Row().Style(s.Height(24), s.Padding(0, 8), s.Gap(6), s.Align(s.Center)).Children(func() {
					ui.Text(locales.GitChanges()).Style(s.FontSize(textSize(11)), s.FontWeight(500), s.TextColor(p.textMuted), s.SingleLine(true))
					caption(locales.GitFileCount(len(g.files)), p.textMuted)
					ui.Spacer()
					counts(g.totals())
				})
				if len(g.files) == 0 {
					caption(locales.GitClean(), p.textMuted).Style(s.Padding(4, 8))
				}
				for _, f := range g.files {
					a.gitFileRow(p, f, counts)
				}
			})
		})
		a.diffView(p, pn, g, counts)
	})
}

func gitStatusColor(p *palette, status byte) s.Color {
	switch status {
	case 'U', 'A':
		return p.connected
	case 'D', '!':
		return p.failed
	case 'R':
		return p.termBlue
	}
	return p.connecting
}

func (a *app) gitFileRow(p *palette, f gitFile, counts func(int, int)) {
	selected := f.path == a.gitUI.selected
	dir := path.Dir(f.path)
	if dir == "." {
		dir = ""
	}
	row := ui.ButtonBase().Key("file:"+f.path).Style(s.Height(28), s.Padding(0, 8), s.Gap(8), s.Align(s.Center), s.Radius(radiusSm), s.Hover(s.Background(p.hover))).Label(f.path).AccessSelected(selected)
	if selected {
		row.Style(s.Background(p.raised))
	}
	row.Children(func() {
		ui.Row().Style(s.Width(12), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(string(f.status)).Style(s.FontSize(textSize(11)), s.FontWeight(500), s.TextColor(gitStatusColor(p, f.status)), s.SingleLine(true))
		})
		ui.Text(path.Base(f.path)).Style(s.FontSize(textSize(13)), s.TextColor(p.text), s.SingleLine(true), s.Ellipsis("…"), s.NoShrink(true), s.MaxWidth(200))
		ui.Text(dir).Style(s.FontSize(textSize(11)), s.TextColor(p.textSubtle), s.SingleLine(true), s.Grow(1), s.MinWidth(0)).TruncateStart()
		if f.binary {
			ui.Text(locales.GitBinary()).Style(s.FontSize(textSize(11)), s.TextColor(p.textSubtle), s.SingleLine(true), s.NoShrink(true))
		}
		counts(f.added, f.deleted)
	})
	row.OnClick(a.act(func() {
		a.gitUI.selected = f.path
	}))
}

// readGitDiff reads f's diff, with the changes as last read.
func (a *app) readGitDiff(pn *pane, f gitFile) {
	run, ok := a.toolsAt(pn.session.place)
	if !ok {
		return
	}
	u := &a.gitUI
	u.reading, u.readAt = true, a.git.at
	top := a.git.data.top
	parent, finish := context.Background(), func(error) {}
	if u.diffOf != f.path {
		parent, finish = a.track(parent, "load diff")
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, loadTimeout)
		defer cancel()
		lines, err := readDiff(ctx, run, top, f)
		a.update(func() {
			defer finish(err)
			u.reading = false
			u.diffOf, u.diff, u.diffErr = f.path, lines, ""
			if err != nil {
				u.diffErr = err.Error()
			}
		})
	}()
}

// diffView shows the chosen file's diff, read again when the changes were.
func (a *app) diffView(p *palette, pn *pane, g gitChanges, counts func(int, int)) {
	u := &a.gitUI
	i := -1
	for j, f := range g.files {
		if f.path == u.selected {
			i = j
		}
	}
	if i < 0 {
		return
	}
	f := g.files[i]
	if !u.reading && (u.diffOf != f.path || !u.readAt.Equal(a.git.at)) {
		a.readGitDiff(pn, f)
	}
	if u.diffOf != f.path {
		u.diff, u.diffErr = nil, ""
	}
	ui.Column().Key("diff").Style(s.Grow(1), s.MinHeight(0)).Children(func() {
		ui.Row().Style(s.Height(36), s.NoShrink(true), s.Padding(0, 8, 0, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Text(f.path).Style(s.FontSize(textSize(11)), s.TextColor(p.text), s.SingleLine(true), s.Grow(1), s.MinWidth(0)).TruncateStart()
			counts(f.added, f.deleted)
			if pn.remote() == nil && f.status != 'D' {
				components.IconButton(lucide.ExternalLink(), locales.OpenFile(), components.IconButtonPlain).Key("open").OnClick(a.act(func() {
					a.openLink(pn, a.git.data.top+"/"+f.path+firstLine(u.diff))
				}))
			}
		})
		ui.ScrollView().Key("lines:"+f.path).TrackScroll(a.scrollFor("git-diff:"+f.path)).Style(s.Grow(1), s.MinHeight(0)).Children(func() {
			ui.Column().Style(s.Padding(0, 0, 12, 0)).Children(func() {
				if u.diffErr != "" {
					ui.Text(u.diffErr).Style(s.FontSize(textSize(11)), s.TextColor(p.failed), s.Padding(8, 16))
				}
				for k, l := range u.diff {
					diffLineView(p, k, l)
				}
			})
		})
	})
}

// firstLine is ":<line>" of a diff's first changed line, or "".
func firstLine(lines []diffLine) string {
	for _, l := range lines {
		if l.kind == '+' && l.line > 0 {
			return ":" + strconv.Itoa(l.line)
		}
	}
	return ""
}

func diffLineView(p *palette, i int, l diffLine) {
	row := ui.Row().Key(strconv.Itoa(i)).Style(s.Height(20), s.Padding(0, 12), s.Align(s.Center))
	mark, markColor, textColor := "  ", p.textSubtle, p.textMuted
	switch l.kind {
	case '@':
		mark, textColor = "", p.termCyan
	case '+':
		mark, markColor, textColor = "+ ", p.connected, p.text
		row.Style(s.Background(p.connected.Alpha(0.14)))
	case '-':
		mark, markColor, textColor = "- ", p.failed, p.text
		row.Style(s.Background(p.failed.Alpha(0.14)))
	}
	row.Children(func() {
		if mark != "" {
			ui.Text(mark).Style(s.Font(monoFont), s.FontSize(textSize(12)), s.TextColor(markColor), s.SingleLine(true), s.NoShrink(true))
		}
		ui.Text(strings.ReplaceAll(l.text, "\t", "    ")).Style(s.Font(monoFont), s.FontSize(textSize(12)), s.TextColor(textColor), s.SingleLine(true), s.MinWidth(0))
	})
}
