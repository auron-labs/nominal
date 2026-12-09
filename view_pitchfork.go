package main

import (
	"mygo-terminal/locales"
	"strconv"
	"strings"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	s "github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

// pitchforkTailLines is how many of the last log lines show while they follow.
const pitchforkTailLines = 10

// pitchforkButton opens the pitchfork panel of the shown folder's project and
// says how many of its daemons run; it hides without one.
func (a *app) pitchforkButton(p *palette) {
	a.dynamic(func() {
		if !a.pitchfork.ok {
			return
		}
		pf := a.pitchfork.data
		running, failed := pf.running()
		b := ui.ButtonBase().Key("pitchfork").Style(s.Height(28), s.Padding(0, 8), s.Gap(6), s.Radius(radiusSm), s.Align(s.Center), s.Hover(s.Background(p.hover))).
			Label(locales.Pitchfork()).Tooltip(locales.Pitchfork()).AccessSelected(a.pitchforkOpen)
		if a.pitchforkOpen {
			b.Style(s.Background(p.hover))
		}
		b.Children(func() {
			ui.Icon(lucide.ServerCog()).Style(s.Width(14), s.Height(14), s.TextColor(p.textMuted))
			ui.Text(strconv.Itoa(running)+"/"+strconv.Itoa(len(pf.daemons))).Style(s.FontSize(textSize(11)), s.TextColor(p.textMuted), s.SingleLine(true))
			if failed {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(p.failed))
			}
		})
		b.OnClick(a.act(a.openPitchfork))
	})
}

// pitchforkSheet is the pitchfork panel: the project's daemons, what they do,
// and the logs of the one chosen.
func (a *app) pitchforkSheet(p *palette) {
	ui.Watch(func() bool {
		a.rev.Get()
		return a.pitchforkOpen && !a.pitchfork.ok
	}, func(shown, _ bool) {
		if shown {
			a.pitchforkOpen = false
		}
	})
	components.Dialog(a.openSignal(&a.pitchforkOpen), components.DialogOptions{Label: locales.Pitchfork()}, func(panel ui.Element) {
		panel.Material(solid{p.panel}).Style(s.Width(900), s.Padding(0), s.Gap(0), s.BorderWidth(1), s.BorderColor(p.windowBorder), s.Radius(12), s.Shadow(s.BoxShadow{}))
		a.everyChange(a.followPitchforkLogs)
		a.dynamic(func() {
			pf := a.pitchfork.data
			a.pitchforkHeader(p, pf)
			pitchforkColumns(p)
			ui.ScrollView().Key("daemons").TrackScroll(a.scrollFor("pitchfork-daemons")).Style(s.MaxHeight(300)).Scrollbars(false).Children(func() {
				ui.Column().Style(s.Padding(6, 8), s.Gap(2)).Children(func() {
					if len(pf.daemons) == 0 {
						ui.Text(locales.PitchforkNoDaemons()).Style(s.FontSize(textSize(13)), s.TextColor(p.textMuted), s.Padding(16, 12))
					}
					for _, d := range pf.daemons {
						a.daemonRow(p, d)
					}
				})
			})
			for _, d := range pf.daemons {
				if d.ID == a.pitchforkUI.selected {
					a.daemonLogs(p, d)
				}
			}
		})
	})
}

func (a *app) pitchforkHeader(p *palette, pf pitchforkProject) {
	ui.Row().Style(s.Padding(14, 12, 12, 20), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Icon(lucide.ServerCog()).Style(s.Width(16), s.Height(16), s.TextColor(p.text), s.NoShrink(true))
		ui.Text(locales.Pitchfork()).Style(s.FontSize(textSize(13)), s.FontWeight(600), s.TextColor(p.text), s.SingleLine(true), s.NoShrink(true)).Role(ui.RoleHeading)
		ui.Text(locales.SessionCaption(pf.namespace(), abbreviateHome(pf.config, a.pitchforkHome()))).Style(s.FontSize(textSize(11)), s.TextColor(p.textMuted), s.SingleLine(true), s.MinWidth(0)).TruncateStart()
		ui.Spacer()
		raisedButton(p, "start-all", nil, locales.PitchforkStartAll()).Disabled(a.pitchforkUI.acting[""]).OnClick(a.act(func() {
			a.pitchforkAction("", "start", "--local")
		}))
		if a.pitchfork.pl.kind != placeRemote {
			components.IconButton(lucide.FileCode(), locales.PitchforkOpenConfig(), components.IconButtonPlain).Key("config").OnClick(a.act(func() {
				if pn := a.activePane(); pn != nil {
					a.openLink(pn, pf.config)
				}
			}))
		}
		components.IconButton(lucide.X(), locales.Close(), components.IconButtonPlain).Key("close").OnClick(a.act(func() {
			a.pitchforkOpen = false
		}))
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

func pitchforkColumns(p *palette) {
	head := func(label string, width float32) {
		t := ui.Text(label).Style(s.FontSize(textSize(11)), s.FontWeight(500), s.TextColor(p.textMuted), s.SingleLine(true))
		if width > 0 {
			t.Style(s.Width(width), s.NoShrink(true))
		} else {
			t.Style(s.Grow(1), s.MinWidth(0))
		}
	}
	ui.Row().Style(s.Height(32), s.Padding(0, 32), s.Gap(12), s.Align(s.Center), s.BorderColor(p.border), s.BorderWidth(1, 0, 1, 0)).Children(func() {
		head(locales.ColumnService(), 0)
		head(locales.ColumnStatus(), colStatus)
		head(locales.Ports(), colPorts)
		head(locales.ColumnUptime(), colDaemonUp)
		ui.Box().Style(s.Width(colActions), s.NoShrink(true))
	})
}

// daemonState is how a daemon's state reads, and its colour.
func daemonStateLabel(p *palette, d pitchforkDaemon, acting bool) (string, s.Color, s.Color) {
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

func (a *app) daemonRow(p *palette, d pitchforkDaemon) {
	selected := d.ID == a.pitchforkUI.selected
	acting := a.pitchforkUI.acting[d.ID] || a.pitchforkUI.acting[""]
	row := ui.ButtonBase().Key("daemon:"+d.ID).Style(s.Height(48), s.Padding(0, 12), s.Gap(12), s.Align(s.Center), s.Radius(radiusSm), s.Hover(s.Background(p.raised))).Label(d.Name).AccessSelected(selected)
	if selected {
		row.Style(s.Background(p.raised))
	}
	row.OnClick(a.act(func() {
		a.pitchforkUI.selected = d.ID
	}))
	caption := func(text string, color s.Color) ui.Element {
		return ui.Text(text).Style(s.FontSize(textSize(11)), s.TextColor(color), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
	}
	row.Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(d.Name).Style(s.FontSize(textSize(13)), s.FontWeight(600), s.TextColor(p.text), s.SingleLine(true), s.Ellipsis("…"))
			if d.run != "" {
				caption(d.run, p.textSubtle)
			}
		})
		label, dot, color := daemonStateLabel(p, d, acting)
		ui.Row().Style(s.Width(colStatus), s.NoShrink(true), s.Gap(6), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dot), s.NoShrink(true))
			ui.Text(label).Style(s.FontSize(textSize(11)), s.FontWeight(500), s.TextColor(color), s.SingleLine(true))
		})
		ui.Row().Style(s.Width(colPorts), s.NoShrink(true), s.Gap(4), s.Align(s.Center)).Children(func() {
			if len(d.Ports) == 0 {
				caption("—", p.textMuted)
			}
			for _, port := range d.Ports {
				chip := ui.ButtonBase().Key("port:"+strconv.Itoa(port)).Style(s.Height(18), s.Padding(0, 4), s.Radius(radiusXs), s.BorderWidth(1), s.BorderColor(p.border), s.Align(s.Center), s.Justify(s.Center), s.Hover(s.Background(p.hover))).Label(locales.OpenInBrowser()).Disabled(d.state() != daemonRunning)
				chip.Children(func() { caption(":"+strconv.Itoa(port), p.text) })
				chip.OnClick(func() {
					a.openPort(a.pitchfork.pl, port)
				})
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
		caption(uptime, color).Style(s.Width(colDaemonUp), s.NoShrink(true))
		ui.Row().Style(s.Width(colActions), s.NoShrink(true), s.Height(28), s.Gap(2), s.Align(s.Center)).Children(func() {
			if d.state() != daemonStopped {
				components.IconButton(lucide.ScrollText(), locales.PitchforkLogs(), components.IconButtonPlain).Key("logs").OnClick(a.act(func() {
					a.pitchforkUI.selected = d.ID
				}))
			}
			if d.state() == daemonRunning || d.state() == daemonStarting {
				components.IconButton(lucide.Square(), locales.PitchforkStop(), components.IconButtonPlain).Key("stop").Disabled(acting).OnClick(a.act(func() {
					a.pitchforkAction(d.ID, "stop", d.ID)
				}))
				components.IconButton(lucide.RotateCw(), locales.PitchforkRestart(), components.IconButtonPlain).Key("restart").Disabled(acting).OnClick(a.act(func() {
					a.pitchforkAction(d.ID, "restart", d.ID)
				}))
				return
			}
			components.IconButton(lucide.Play(), locales.PitchforkStart(), components.IconButtonPlain).Key("start").Disabled(acting || d.Disabled).OnClick(a.act(func() {
				a.pitchforkUI.selected = d.ID
				a.pitchforkAction(d.ID, "start", d.ID)
			}))
		})
	})
}

// daemonLogs shows a daemon's last log lines.
func (a *app) daemonLogs(p *palette, d pitchforkDaemon) {
	u := &a.pitchforkUI
	logs := u.logs
	if u.logsOf != d.ID {
		logs = nil
	}
	ui.Column().Key("logs:"+d.ID).Style(s.BorderColor(p.border), s.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Row().Style(s.Height(40), s.Padding(0, 12, 0, 20), s.Gap(8), s.Align(s.Center)).Children(func() {
			ui.Icon(lucide.ScrollText()).Style(s.Width(14), s.Height(14), s.TextColor(p.textMuted))
			ui.Text(locales.PitchforkLogs()).Style(s.FontSize(textSize(11)), s.FontWeight(500), s.TextColor(p.textMuted), s.SingleLine(true))
			ui.Text(d.Name).Style(s.FontSize(textSize(13)), s.TextColor(p.text), s.SingleLine(true))
			ui.Spacer()
			ui.Text(locales.PitchforkFollow()).Style(s.FontSize(textSize(11)), s.TextColor(p.textMuted), s.SingleLine(true))
			ui.Row().Key("follow").Children(func() { settingsSwitch(p, mirror(a, &u.follow), locales.PitchforkFollow()) })
			components.IconButton(lucide.Copy(), locales.PitchforkCopyLogs(), components.IconButtonPlain).Key("copy").Disabled(len(logs) == 0).OnClick(a.act(func() {
				lines := make([]string, len(logs))
				for i, l := range logs {
					lines[i] = strings.TrimSpace(l.Timestamp + " " + l.Message)
				}
				mygo.Clipboard.WriteText(strings.Join(lines, "\n"))
			}))
			components.IconButton(lucide.SquareTerminal(), locales.PitchforkLogsInTab(), components.IconButtonPlain).Key("tail").OnClick(a.act(func() {
				a.pitchforkOpen = false
				windows := false
				if pn := a.activePane(); pn != nil {
					windows = pn.windowsShell()
				}
				a.runInNewTab("pitchfork logs --tail " + shellQuote(d.ID, windows))
			}))
		})
		shown := logs
		if u.follow && len(shown) > pitchforkTailLines {
			shown = shown[len(shown)-pitchforkTailLines:]
		}
		ui.ScrollView().Key("lines").Style(s.MaxHeight(220)).Children(func() {
			ui.Column().Style(s.Padding(0, 20, 16, 20)).Children(func() {
				if len(shown) == 0 {
					ui.Text(locales.PitchforkNoLogs()).Style(s.FontSize(textSize(11)), s.TextColor(p.textMuted), s.SingleLine(true))
				}
				for i, l := range shown {
					logLine(p, i, l)
				}
			})
		})
	})
}

func logLine(p *palette, i int, l pitchforkLog) {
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
	ui.Row().Key(strconv.Itoa(i)).Style(s.Height(20), s.Gap(12), s.Align(s.Center)).Children(func() {
		if stamp != "" {
			ui.Text(stamp).Style(s.Font(monoFont), s.FontSize(textSize(12)), s.TextColor(p.textSubtle), s.SingleLine(true), s.NoShrink(true))
		}
		ui.Text(l.Message).Style(s.Font(monoFont), s.FontSize(textSize(12)), s.TextColor(color), s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0))
	})
}
