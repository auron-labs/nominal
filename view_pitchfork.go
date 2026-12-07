package main

import (
	"mygo-terminal/locales"
	"strconv"
	"strings"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/ui"
)

// pitchforkTailLines is how many of the last log lines show while they follow.
const pitchforkTailLines = 10

// pitchforkButton opens the pitchfork panel of the shown folder's project and
// says how many of its daemons run; it hides without one.
func (a *app) pitchforkButton(c *ui.Context, p *palette) {
	if !a.pitchfork.ok {
		return
	}
	pf := a.pitchfork.data
	running, failed := pf.running()
	b := ui.ButtonBase(c.Key("pitchfork")).Height(28).Padding(0, 8).Gap(6).Radius(radiusSm).AlignItems(ui.Center).
		Label(locales.Pitchfork()).Tooltip(locales.Pitchfork()).AccessSelected(a.pitchforkOpen)
	if a.pitchforkOpen || b.Hovered() {
		b.Background(p.hover)
	}
	b.Children(func() {
		ui.Icon(c, lucide.ServerCog()).Size(14, 14).TextColor(p.textMuted)
		ui.Text(c, strconv.Itoa(running)+"/"+strconv.Itoa(len(pf.daemons))).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
		if failed {
			ui.Box(c).Size(6, 6).Radius(3).Background(p.failed)
		}
	})
	if b.Clicked() {
		a.openPitchfork()
	}
}

// pitchforkSheet is the pitchfork panel: the project's daemons, what they do,
// and the logs of the one chosen.
func (a *app) pitchforkSheet(c *ui.Context, p *palette) {
	if a.pitchforkOpen && !a.pitchfork.ok {
		a.pitchforkOpen = false
	}
	a.followPitchforkLogs()
	scrim(c, a.pitchforkOpen)
	components.Dialog(c, &a.pitchforkOpen, components.DialogOptions{Label: locales.Pitchfork()}, func(panel ui.Element) {
		panel.Material(solid{p.panel}).Border(1, p.windowBorder).Radius(12).Width(900).Padding(0).Gap(0).NoShadow()
		pf := a.pitchfork.data
		a.pitchforkHeader(c, p, pf)
		pitchforkColumns(c, p)
		ui.Scroll(c.Key("daemons")).MaxHeight(300).Scrollbars(false).Children(func() {
			ui.Column(c).Padding(6, 8).Gap(2).Children(func() {
				if len(pf.daemons) == 0 {
					ui.Text(c, locales.PitchforkNoDaemons()).FontSize(textSize(c, 13)).TextColor(p.textMuted).Padding(16, 12)
				}
				for _, d := range pf.daemons {
					a.daemonRow(c, p, d)
				}
			})
		})
		for _, d := range pf.daemons {
			if d.ID == a.pitchforkUI.selected {
				a.daemonLogs(c, p, d)
			}
		}
	})
}

func (a *app) pitchforkHeader(c *ui.Context, p *palette, pf pitchforkProject) {
	ui.Row(c).Padding(14, 12, 12, 20).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, lucide.ServerCog()).Size(16, 16).TextColor(p.text).Shrink(0)
		ui.Text(c, locales.Pitchfork()).FontSize(textSize(c, 13)).FontWeight(600).TextColor(p.text).SingleLine().Shrink(0).Role(ui.RoleHeading)
		ui.Text(c, locales.SessionCaption(pf.namespace(), abbreviateHome(pf.config, a.pitchforkHome()))).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine().TruncateStart().MinWidth(0)
		ui.Spacer(c)
		if raisedButton(c, p, "start-all", nil, locales.PitchforkStartAll()).Disabled(a.pitchforkUI.acting[""]).Clicked() {
			a.pitchforkAction("", "start", "--local")
		}
		if a.pitchfork.pl.kind != placeRemote {
			if components.IconButton(c.Key("config"), lucide.FileCode(), locales.PitchforkOpenConfig(), components.IconButtonPlain).Size(28, 28).Clicked() {
				if pn := a.activePane(); pn != nil {
					a.openLink(pn, pf.config)
				}
			}
		}
		if components.IconButton(c.Key("close"), lucide.X(), locales.Close(), components.IconButtonPlain).Size(28, 28).Clicked() {
			a.pitchforkOpen = false
		}
	})
}

// pitchforkHome is the home folder of the project's place, for its paths.
func (a *app) pitchforkHome() string {
	if l := a.loads[a.pitchfork.pl.key()]; l != nil && l.home != "" {
		return l.home
	}
	if a.pitchfork.pl.kind == placeLocal {
		return localHome()
	}
	return ""
}

// The pitchfork panel's column widths; the service takes the rest.
const (
	colStatus   = 150
	colPorts    = 96
	colDaemonUp = 130
)

func pitchforkColumns(c *ui.Context, p *palette) {
	head := func(label string, width float32) {
		t := ui.Text(c, label).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.textMuted).SingleLine()
		if width > 0 {
			t.Width(width).Shrink(0)
		} else {
			t.Grow(1).MinWidth(0)
		}
	}
	ui.Row(c).Height(32).Padding(0, 32).Gap(12).AlignItems(ui.Center).BorderWidth(1, 0, 1, 0).BorderColor(p.border).Children(func() {
		head(locales.ColumnService(), 0)
		head(locales.ColumnStatus(), colStatus)
		head(locales.Ports(), colPorts)
		head(locales.ColumnUptime(), colDaemonUp)
		ui.Box(c).Width(colActions).Shrink(0)
	})
}

// daemonState is how a daemon's state reads, and its colour.
func daemonStateLabel(p *palette, d pitchforkDaemon, acting bool) (string, ui.Color, ui.Color) {
	switch {
	case acting:
		return locales.PitchforkWorking(), p.connecting, p.connecting
	case d.Disabled:
		return locales.PitchforkDisabled(), p.offline, p.textMuted
	}
	switch d.state() {
	case daemonRunning:
		return locales.StatusRunning(), p.connected, p.connected
	case daemonStarting:
		if d.Status == "stopping" {
			return locales.PitchforkStopping(), p.connecting, p.connecting
		}
		return locales.PitchforkStarting(), p.connecting, p.connecting
	case daemonErrored:
		return locales.PitchforkErrored(), p.failed, p.failed
	case daemonStopped:
	}
	return locales.PitchforkStopped(), p.offline, p.textMuted
}

func (a *app) daemonRow(c *ui.Context, p *palette, d pitchforkDaemon) {
	selected := d.ID == a.pitchforkUI.selected
	acting := a.pitchforkUI.acting[d.ID] || a.pitchforkUI.acting[""]
	row := ui.ButtonBase(c.Key("daemon:"+d.ID)).Height(48).Padding(0, 12).Gap(12).AlignItems(ui.Center).Radius(radiusSm).Label(d.Name).AccessSelected(selected)
	if selected || row.Hovered() {
		row.Background(p.raised)
	}
	if row.Clicked() {
		a.pitchforkUI.selected = d.ID
	}
	caption := func(text string, color ui.Color) ui.Element {
		return ui.Text(c, text).FontSize(textSize(c, 11)).TextColor(color).SingleLine().Ellipsis("…").MinWidth(0)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, d.Name).FontSize(textSize(c, 13)).FontWeight(600).TextColor(p.text).SingleLine().Ellipsis("…")
			if d.run != "" {
				caption(d.run, p.textSubtle)
			}
		})
		label, dot, color := daemonStateLabel(p, d, acting)
		ui.Row(c).Width(colStatus).Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(dot).Shrink(0)
			ui.Text(c, label).FontSize(textSize(c, 11)).FontWeight(500).TextColor(color).SingleLine()
		})
		ui.Row(c).Width(colPorts).Shrink(0).Gap(4).AlignItems(ui.Center).Children(func() {
			if len(d.Ports) == 0 {
				caption("—", p.textMuted)
			}
			for _, port := range d.Ports {
				chip := ui.ButtonBase(c.Key("port:"+strconv.Itoa(port))).Height(18).Padding(0, 4).Radius(radiusXs).Border(1, p.border).Center().Label(locales.OpenInBrowser()).Disabled(d.state() != daemonRunning)
				if chip.Hovered() {
					chip.Background(p.hover)
				}
				chip.Children(func() { caption(":"+strconv.Itoa(port), p.text) })
				if chip.Clicked() {
					a.openPort(a.pitchfork.pl, port)
				}
			}
		})
		uptime, color := "—", p.textMuted
		switch d.state() {
		case daemonRunning:
			if d.uptime > 0 {
				uptime = shortDuration(d.uptime)
			}
		case daemonStarting:
			if len(d.Ports) > 0 && d.Status == "waiting" {
				uptime = locales.PitchforkWaitingFor(d.Ports[0])
			}
		case daemonErrored:
			if d.Error != nil {
				uptime, color = *d.Error, p.failed
			}
		case daemonStopped:
		}
		caption(uptime, color).Width(colDaemonUp).Shrink(0)
		ui.Row(c).Width(colActions).Shrink(0).Height(28).Gap(2).AlignItems(ui.Center).Children(func() {
			if components.IconButton(c.Key("logs"), lucide.ScrollText(), locales.PitchforkLogs(), components.IconButtonPlain).Size(28, 28).Clicked() {
				a.pitchforkUI.selected = d.ID
			}
			if d.state() == daemonRunning || d.state() == daemonStarting {
				if components.IconButton(c.Key("stop"), lucide.Square(), locales.PitchforkStop(), components.IconButtonPlain).Size(28, 28).Disabled(acting).Clicked() {
					a.pitchforkAction(d.ID, "stop", d.ID)
				}
				if components.IconButton(c.Key("restart"), lucide.RotateCw(), locales.PitchforkRestart(), components.IconButtonPlain).Size(28, 28).Disabled(acting).Clicked() {
					a.pitchforkAction(d.ID, "restart", d.ID)
				}
				return
			}
			if components.IconButton(c.Key("start"), lucide.Play(), locales.PitchforkStart(), components.IconButtonPlain).Size(28, 28).Disabled(acting || d.Disabled).Clicked() {
				a.pitchforkUI.selected = d.ID
				a.pitchforkAction(d.ID, "start", d.ID)
			}
		})
	})
}

// daemonLogs shows a daemon's last log lines.
func (a *app) daemonLogs(c *ui.Context, p *palette, d pitchforkDaemon) {
	u := &a.pitchforkUI
	logs := u.logs
	if u.logsOf != d.ID {
		logs = nil
	}
	ui.Column(c.Key("logs:"+d.ID)).BorderWidth(1, 0, 0, 0).BorderColor(p.border).Children(func() {
		ui.Row(c).Height(40).Padding(0, 12, 0, 20).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, lucide.ScrollText()).Size(14, 14).TextColor(p.textMuted)
			ui.Text(c, locales.PitchforkLogs()).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.textMuted).SingleLine()
			ui.Text(c, d.Name).FontSize(textSize(c, 13)).TextColor(p.text).SingleLine()
			ui.Spacer(c)
			ui.Text(c, locales.PitchforkFollow()).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
			ui.Row(c.Key("follow")).Children(func() { settingsSwitch(c, p, &u.follow, locales.PitchforkFollow()) })
			if components.IconButton(c.Key("copy"), lucide.Copy(), locales.PitchforkCopyLogs(), components.IconButtonPlain).Size(28, 28).Disabled(len(logs) == 0).Clicked() {
				lines := make([]string, len(logs))
				for i, l := range logs {
					lines[i] = strings.TrimSpace(l.Timestamp + " " + l.Message)
				}
				mygo.Clipboard.WriteText(strings.Join(lines, "\n"))
			}
			if components.IconButton(c.Key("tail"), lucide.SquareTerminal(), locales.PitchforkLogsInTab(), components.IconButtonPlain).Size(28, 28).Clicked() {
				a.pitchforkOpen = false
				windows := false
				if pn := a.activePane(); pn != nil {
					windows = pn.windowsShell()
				}
				a.runInNewTab("pitchfork logs --tail " + shellQuote(d.ID, windows))
			}
		})
		shown := logs
		if u.follow && len(shown) > pitchforkTailLines {
			shown = shown[len(shown)-pitchforkTailLines:]
		}
		ui.Scroll(c.Key("lines")).MaxHeight(220).Children(func() {
			ui.Column(c).Padding(0, 20, 16, 20).Children(func() {
				if len(shown) == 0 {
					ui.Text(c, locales.PitchforkNoLogs()).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
				}
				for i, l := range shown {
					logLine(c, p, i, l)
				}
			})
		})
	})
}

func logLine(c *ui.Context, p *palette, i int, l pitchforkLog) {
	color := p.text
	lower := strings.ToLower(l.Message)
	switch {
	case strings.Contains(lower, "error") || strings.Contains(lower, "failed") || strings.Contains(lower, "exited with"):
		color = p.failed
	case strings.Contains(lower, "warn") || strings.HasPrefix(l.Message, ">"):
		color = p.connecting
	case strings.HasPrefix(l.Message, "pitchfork:"):
		color = p.textMuted
	}
	stamp := l.Timestamp
	if i := strings.LastIndexByte(stamp, ' '); i >= 0 {
		stamp = stamp[i+1:]
	}
	ui.Row(c.Key(strconv.Itoa(i))).Height(20).Gap(12).AlignItems(ui.Center).Children(func() {
		if stamp != "" {
			ui.Text(c, stamp).Font(monoFont).FontSize(textSize(c, 12)).TextColor(p.textSubtle).SingleLine().Shrink(0)
		}
		ui.Text(c, l.Message).Font(monoFont).FontSize(textSize(c, 12)).TextColor(color).SingleLine().Ellipsis("…").MinWidth(0)
	})
}
