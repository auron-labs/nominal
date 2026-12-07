package main

import (
	"context"
	"mygo-terminal/locales"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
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
}

// changesButton opens the changes of the shown folder's repository, and says
// how many files changed; it hides outside a repository.
func (a *app) changesButton(c *ui.Context, p *palette) {
	if !a.git.ok {
		return
	}
	n := len(a.git.data.files)
	b := ui.ButtonBase(c.Key("changes")).Height(28).Padding(0, 8).Gap(6).Radius(radiusSm).AlignItems(ui.Center).
		Label(locales.GitChanges()).Tooltip(locales.GitChanges()).AccessSelected(a.gitOpen)
	switch {
	case a.gitOpen:
		b.Background(p.hover)
	case b.Hovered():
		b.Background(p.hover)
	}
	b.Children(func() {
		ui.Icon(c, lucide.GitCompare()).Size(14, 14).TextColor(p.textMuted)
		if n > 0 {
			ui.Text(c, strconv.Itoa(n)).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
		}
	})
	if b.Clicked() {
		a.toggleGit()
	}
}

// gitView lists the changed files of the shown folder's repository, and the
// diff of the one chosen.
func (a *app) gitView(c *ui.Context, p *palette, pn *pane) {
	if !a.git.ok {
		return
	}
	g := a.git.data
	if a.gitUI.selected == "" && len(g.files) > 0 {
		a.gitUI.selected = g.files[0].path
	}
	a.gitPanelView(c, p, pn, g)
}

func (a *app) gitPanelView(c *ui.Context, p *palette, pn *pane, g gitChanges) {
	caption := func(text string, color ui.Color) ui.Element {
		return ui.Text(c, text).FontSize(textSize(c, 11)).TextColor(color).SingleLine()
	}
	counts := func(added, deleted int) {
		if added > 0 {
			caption("+"+strconv.Itoa(added), p.connected).Shrink(0)
		}
		if deleted > 0 {
			caption("−"+strconv.Itoa(deleted), p.failed).Shrink(0)
		}
	}
	ui.Column(c.Key("git")).Width(gitPanelWidth).Shrink(0).BorderWidth(0, 0, 0, 1).BorderColor(p.border).Children(func() {
		ui.Row(c).Height(44).Shrink(0).Padding(0, 8, 0, 16).Gap(8).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.border).Children(func() {
			ui.Icon(c, lucide.GitBranch()).Size(14, 14).TextColor(p.textMuted).Shrink(0)
			branch := g.branch
			if branch == "" {
				branch = locales.GitDetached()
			}
			ui.Text(c, branch).FontSize(textSize(c, 13)).FontWeight(600).TextColor(p.text).SingleLine().Ellipsis("…").MinWidth(0)
			if g.ahead > 0 {
				caption("↑"+strconv.Itoa(g.ahead), p.textMuted).Shrink(0).Tooltip(locales.GitAhead(g.ahead))
			}
			ui.Spacer(c)
			if components.IconButton(c.Key("refresh"), lucide.RefreshCw(), locales.Refresh(), components.IconButtonPlain).Size(28, 28).Clicked() {
				a.git.refresh()
			}
			if components.IconButton(c.Key("close"), lucide.X(), locales.CloseChanges(), components.IconButtonPlain).Size(28, 28).Clicked() {
				a.gitOpen = false
			}
		})
		ui.Scroll(c.Key("files")).MaxHeight(240).Shrink(0).Scrollbars(false).BorderWidth(0, 0, 1, 0).BorderColor(p.border).Children(func() {
			ui.Column(c).Padding(8, 8, 10, 8).Gap(2).Children(func() {
				ui.Row(c).Height(24).Padding(0, 8).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, locales.GitChanges()).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.textMuted).SingleLine()
					caption(locales.GitFileCount(len(g.files)), p.textMuted)
					ui.Spacer(c)
					counts(g.totals())
				})
				if len(g.files) == 0 {
					caption(locales.GitClean(), p.textMuted).Padding(4, 8)
				}
				for _, f := range g.files {
					a.gitFileRow(c, p, f, counts)
				}
			})
		})
		a.diffView(c, p, pn, g, counts)
	})
}

func gitStatusColor(p *palette, status byte) ui.Color {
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

func (a *app) gitFileRow(c *ui.Context, p *palette, f gitFile, counts func(int, int)) {
	selected := f.path == a.gitUI.selected
	dir := path.Dir(f.path)
	if dir == "." {
		dir = ""
	}
	row := ui.ButtonBase(c.Key("file:"+f.path)).Height(28).Padding(0, 8).Gap(8).AlignItems(ui.Center).Radius(radiusSm).Label(f.path).AccessSelected(selected)
	switch {
	case selected:
		row.Background(p.raised)
	case row.Hovered():
		row.Background(p.hover)
	}
	row.Children(func() {
		ui.Row(c).Width(12).Shrink(0).Center().Children(func() {
			ui.Text(c, string(f.status)).FontSize(textSize(c, 11)).FontWeight(500).TextColor(gitStatusColor(p, f.status)).SingleLine()
		})
		ui.Text(c, path.Base(f.path)).FontSize(textSize(c, 13)).TextColor(p.text).SingleLine().Ellipsis("…").Shrink(0).MaxWidth(200)
		ui.Text(c, dir).FontSize(textSize(c, 11)).TextColor(p.textSubtle).SingleLine().TruncateStart().Grow(1).MinWidth(0)
		if f.binary {
			ui.Text(c, locales.GitBinary()).FontSize(textSize(c, 11)).TextColor(p.textSubtle).SingleLine().Shrink(0)
		}
		counts(f.added, f.deleted)
	})
	if row.Clicked() {
		a.gitUI.selected = f.path
	}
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
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
		defer cancel()
		lines, err := readDiff(ctx, run, top, f)
		a.update(func() {
			u.reading = false
			u.diffOf, u.diff, u.diffErr = f.path, lines, ""
			if err != nil {
				u.diffErr = err.Error()
			}
		})
	}()
}

// diffView shows the chosen file's diff, read again when the changes were.
func (a *app) diffView(c *ui.Context, p *palette, pn *pane, g gitChanges, counts func(int, int)) {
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
	ui.Column(c.Key("diff")).Grow(1).MinHeight(0).Children(func() {
		ui.Row(c).Height(36).Shrink(0).Padding(0, 8, 0, 16).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, f.path).FontSize(textSize(c, 11)).TextColor(p.text).SingleLine().TruncateStart().Grow(1).MinWidth(0)
			counts(f.added, f.deleted)
			if pn.remote() == nil && f.status != 'D' {
				if components.IconButton(c.Key("open"), lucide.ExternalLink(), locales.OpenFile(), components.IconButtonPlain).Size(28, 28).Clicked() {
					a.openLink(pn, a.git.data.top+"/"+f.path+firstLine(u.diff))
				}
			}
		})
		ui.Scroll(c.Key("lines:" + f.path)).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(0, 0, 12, 0).Children(func() {
				if u.diffErr != "" {
					ui.Text(c, u.diffErr).FontSize(textSize(c, 11)).TextColor(p.failed).Wrap().Padding(8, 16)
				}
				for k, l := range u.diff {
					diffLineView(c, p, k, l)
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

func diffLineView(c *ui.Context, p *palette, i int, l diffLine) {
	row := ui.Row(c.Key(strconv.Itoa(i))).Height(20).Padding(0, 12).AlignItems(ui.Center)
	mark, markColor, textColor := "  ", p.textSubtle, p.textMuted
	switch l.kind {
	case '@':
		mark, textColor = "", p.termCyan
	case '+':
		mark, markColor, textColor = "+ ", p.connected, p.text
		row.Background(p.connected.Alpha(0.14))
	case '-':
		mark, markColor, textColor = "- ", p.failed, p.text
		row.Background(p.failed.Alpha(0.14))
	}
	row.Children(func() {
		if mark != "" {
			ui.Text(c, mark).Font(monoFont).FontSize(textSize(c, 12)).TextColor(markColor).SingleLine().Shrink(0)
		}
		ui.Text(c, strings.ReplaceAll(l.text, "\t", "    ")).Font(monoFont).FontSize(textSize(c, 12)).TextColor(textColor).SingleLine().MinWidth(0)
	})
}
