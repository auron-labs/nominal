package main

import (
	"context"
	"fmt"
	"mygo-terminal/locales"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/ui"
)

// statusPorts is how many ports the status bar names before it counts the
// rest.
const statusPorts = 3

// The ports panel's scopes.
const (
	portsAll = iota
	portsInWorkspaces
	portsOnNetwork
)

// Memory from which a program's meter warns, and turns red.
const (
	programMemoryWarn   = 1 << 30
	programMemoryDanger = 2 << 30
	programMemoryScale  = 4 << 30
)

// portsPanel is the state of the ports panel: the place it shows, by key,
// its filter and scope, and whether the other apps' ports are listed.
type portsPanel struct {
	place  string
	query  string
	scope  int
	others bool
}

func (a *app) openPorts(pl place) {
	a.ports, a.portsOpen = portsPanel{place: pl.key()}, true
}

// refreshPorts reads the ports of every sampled place again now.
func (a *app) refreshPorts() {
	for _, l := range a.loads {
		select {
		case l.poke <- struct{}{}:
		default:
		}
	}
}

// userPorts are the listeners of the programs the user started, which the
// status bar counts.
func userPorts(ls []listener) []listener {
	return slices.DeleteFunc(slices.Clone(ls), listener.background)
}

// portsStatus names the ports the user's programs listen on at pl, for the
// status bar; the button opens the ports panel.
func (a *app) portsStatus(c *ui.Context, p *palette, pl place) {
	l := a.loads[pl.key()]
	if l == nil {
		return
	}
	user := userPorts(l.ports)
	if len(user) == 0 {
		return
	}
	ui.Row(c.Key("status-ports")).Height(22).Shrink(0).Gap(4).AlignItems(ui.Center).Children(func() {
		open := ui.ButtonBase(c.Key("ports-open")).Height(22).Padding(0, 4).Radius(radiusSm).Center().Label(locales.Ports()).Tooltip(locales.Ports())
		if open.Hovered() {
			open.Background(p.hover)
		}
		open.Children(func() { ui.Icon(c, lucide.Plug()).Size(12, 12).TextColor(p.textMuted) })
		if open.Clicked() {
			a.openPorts(pl)
		}
		for _, port := range user[:min(len(user), statusPorts)] {
			a.portChip(c, p, pl, port)
		}
		if n := len(user) - statusPorts; n > 0 {
			more := ui.ButtonBase(c.Key("ports-more")).Height(22).Padding(0, 4).Radius(radiusSm).Center().Label(locales.MorePorts(n))
			if more.Hovered() {
				more.Background(p.hover)
			}
			more.Children(func() {
				ui.Text(c, "+"+strconv.Itoa(n)).FontSize(textSize(c, 11)).TextColor(p.textSubtle).SingleLine()
			})
			if more.Clicked() {
				a.openPorts(pl)
			}
		}
	})
}

// portChip opens a port's page; a forwarded one says where, and its menu
// copies that address or ends the forward.
func (a *app) portChip(c *ui.Context, p *palette, pl place, port listener) {
	key := forwardKey{pl.key(), port.port}
	f := a.forwards[key]
	label, border := ":"+strconv.Itoa(port.port), p.border
	if f != nil {
		border = p.connected
		if f.local != port.port {
			label = locales.PortForwarded(port.port, f.local)
		}
	}
	chip := ui.ButtonBase(c.Key("port:"+pl.key()+":"+strconv.Itoa(port.port))).Height(16).Padding(0, 4).Radius(radiusXs).Border(1, border).Center().Label(label).Tooltip(port.program).Shrink(0)
	if chip.Hovered() {
		chip.Background(p.hover)
	}
	chip.PopoverMenu(func(m *ui.Menu) {
		if f == nil {
			return
		}
		if m.Item(locales.CopyAddress()).Chosen() {
			mygo.Clipboard.WriteText("localhost:" + strconv.Itoa(f.local))
		}
		if m.Item(locales.StopForwarding()).Chosen() {
			a.stopForward(key)
		}
	})
	chip.Children(func() {
		ui.Text(c, label).FontSize(textSize(c, 11)).TextColor(p.text).SingleLine()
	})
	if chip.Clicked() {
		a.openPort(pl, port.port)
	}
}

// loadStatus shows pl's CPU as a sparkline and its memory as a bar, and
// nothing until the place has been read.
func (a *app) loadStatus(c *ui.Context, p *palette, pl place) {
	l := a.loads[pl.key()]
	if l == nil || !l.have || l.failed {
		return
	}
	caption := func(text string, color ui.Color) {
		ui.Text(c, text).FontSize(textSize(c, 11)).TextColor(color).SingleLine().Shrink(0)
	}
	ui.Row(c.Key("load")).Shrink(0).Gap(12).AlignItems(ui.Center).Tooltip(l.tooltip()).Children(func() {
		if len(l.cpu) > 0 {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				caption(locales.LoadCPU(), p.textSubtle)
				ui.Row(c).Gap(1).Height(10).AlignItems(ui.End).Children(func() {
					for i := range loadSamples {
						bar := ui.Box(c).Width(2).Height(2).Radius(1).Background(p.border)
						if j := i - (loadSamples - len(l.cpu)); j >= 0 {
							bar.Height(max(2, 10*float32(l.cpu[j])/100)).Background(loadColor(p, l.cpu[j], cpuWarn))
						}
					}
				})
				caption(percent(l.cpu[len(l.cpu)-1]), p.text)
			})
		}
		mem := l.memoryPercent()
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			caption(locales.LoadMemoryShort(), p.textSubtle)
			meter(c, p, 28, 4, mem/100, loadColor(p, mem, memoryWarn))
			caption(percent(mem), p.text)
		})
	})
}

func percent(v float64) string { return strconv.Itoa(int(v+0.5)) + "%" }

// meter is a bar filled to share, in color.
func meter(c *ui.Context, p *palette, width, height float32, share float64, color ui.Color) {
	ui.Row(c).Size(width, height).Shrink(0).Radius(999).Background(p.hover).Children(func() {
		ui.Box(c).Width(width * float32(min(max(share, 0), 1))).Height(height).Radius(999).Background(color)
	})
}

// portFolder is a folder that a session, or a herdr-core workspace, has open
// at a place, by its name.
type portFolder struct{ dir, name string }

// portFolders are the folders open at pl, its home being home.
func (a *app) portFolders(pl place, home string) []portFolder {
	var out []portFolder
	add := func(dir, name string) {
		dir = strings.TrimRight(resolveHerdrFolder(dir, home), "/")
		if dir == "" || dir == strings.TrimRight(home, "/") {
			return
		}
		out = append(out, portFolder{dir, name})
	}
	for _, s := range a.sessions {
		if s.place.key() != pl.key() {
			continue
		}
		if mp := a.mux[muxKey(s)]; s.kind == kindHerdrCore && mp != nil {
			for _, w := range mp.workspaces {
				for _, it := range mp.items {
					if it.workspace == w.id {
						add(it.dir, w.name)
					}
				}
			}
		}
		for _, t := range s.tabs {
			for _, pn := range t.panes {
				dir := pn.dirNow()
				add(dir, path.Base(dir))
			}
		}
	}
	return out
}

// folderOf is the open folder a program runs in, or false.
func folderOf(folders []portFolder, cwd string) (portFolder, bool) {
	var best portFolder
	for _, f := range folders {
		if (cwd == f.dir || strings.HasPrefix(cwd, f.dir+"/")) && len(f.dir) > len(best.dir) {
			best = f
		}
	}
	return best, best.dir != ""
}

// portRow is a listener as the ports panel shows it.
type portRow struct {
	listener
	// kind is the program's own place in the panel: a herdr-core daemon, a
	// workspace's, the home folder's or another folder's.
	kind              portRowKind
	workspace, folder string
}

type portRowKind int

const (
	rowFolder portRowKind = iota
	rowWorkspace
	rowHome
	rowCore
)

// portRows describes l's listeners for the panel.
func (a *app) portRows(pl place, l *placeLoad) []portRow {
	folders := a.portFolders(pl, l.home)
	rows := make([]portRow, 0, len(l.ports))
	for _, ls := range l.ports {
		r := portRow{listener: ls, folder: abbreviateHome(ls.cwd, l.home)}
		switch f, ok := folderOf(folders, ls.cwd); {
		case path.Base(ls.program) == kindHerdrCore:
			r.kind = rowCore
		case ok:
			r.kind, r.workspace = rowWorkspace, f.name
		case ls.cwd != "" && ls.cwd == strings.TrimRight(l.home, "/"):
			r.kind = rowHome
		default:
			r.workspace = path.Base(ls.cwd)
		}
		rows = append(rows, r)
	}
	return rows
}

func (r portRow) inScope(scope int) bool {
	switch scope {
	case portsInWorkspaces:
		return r.kind == rowWorkspace || r.kind == rowCore
	case portsOnNetwork:
		return r.lan
	}
	return true
}

func (r portRow) matches(query string) bool {
	if query == "" {
		return true
	}
	text := strings.ToLower(strings.Join([]string{":" + strconv.Itoa(r.port), r.program, r.command, r.workspace, r.folder}, " "))
	return strings.Contains(text, query)
}

// portArgs is a program's arguments as the panel shows them: each path by its
// name, so "node /app/node_modules/.bin/vite dev" is "vite dev".
func portArgs(command string) string {
	words := strings.Fields(command)
	if len(words) < 2 {
		return ""
	}
	for i, w := range words {
		if strings.Contains(w, "/") && !strings.HasPrefix(w, "-") {
			words[i] = path.Base(w)
		}
	}
	return strings.Join(words[1:], " ")
}

// shortDuration is an uptime in its two largest units: 10d 4h, 3h 12m, 5m.
func shortDuration(d time.Duration) string {
	days, hours, minutes := int(d.Hours())/24, int(d.Hours())%24, int(d.Minutes())%60
	switch {
	case days > 0:
		return locales.DurationDays(days, hours)
	case hours > 0:
		return locales.DurationHours(hours, minutes)
	}
	return locales.DurationMinutes(minutes)
}

// byteSize is a size as the panel shows it: 142 MB, 3.2 GB.
func byteSize(n uint64) string {
	const mb, gb = 1 << 20, 1 << 30
	if n >= gb {
		return locales.SizeGB(strconv.FormatFloat(float64(n)/gb, 'f', 1, 64))
	}
	return locales.SizeMB(int(n / mb))
}

// portPlaces are the places with sessions whose ports have been read, in
// the sidebar's order.
func (a *app) portPlaces() []place {
	var out []place
	for _, g := range a.allPlaceGroups() {
		if l := a.loads[g.place.key()]; l != nil && l.portsRead {
			out = append(out, g.place)
		}
	}
	return out
}

// portsSheet is the ports panel: every port the user's programs listen on,
// at each place.
func (a *app) portsSheet(c *ui.Context, p *palette) {
	scrim(c, a.portsOpen)
	components.Dialog(c, &a.portsOpen, components.DialogOptions{Label: locales.Ports()}, func(panel ui.Element) {
		panel.Material(solid{p.panel}).Border(1, p.windowBorder).Radius(12).Width(960).Padding(0).Gap(0).NoShadow()
		places := a.portPlaces()
		i := slices.IndexFunc(places, func(pl place) bool { return pl.key() == a.ports.place })
		if i < 0 && len(places) > 0 {
			i, a.ports.place = 0, places[0].key()
		}
		var rows, others []portRow
		var pl place
		if i >= 0 {
			pl = places[i]
			for _, r := range a.portRows(pl, a.loads[pl.key()]) {
				if r.background() {
					others = append(others, r)
				} else {
					rows = append(rows, r)
				}
			}
		}
		a.portsHeader(c, p, rows)
		a.portsToolbar(c, p, places, rows)
		query := strings.ToLower(strings.TrimSpace(a.ports.query))
		shown := func(list []portRow) []portRow {
			var out []portRow
			for _, r := range list {
				if r.inScope(a.ports.scope) && r.matches(query) {
					out = append(out, r)
				}
			}
			return out
		}
		rows, others = shown(rows), shown(others)
		portColumns(c, p)
		ui.Scroll(c.Key("port-rows")).MaxHeight(420).Scrollbars(false).Children(func() {
			ui.Column(c).Padding(6, 8).Gap(2).Children(func() {
				if len(rows) == 0 {
					ui.Text(c, locales.NoPorts()).FontSize(textSize(c, 13)).TextColor(p.textMuted).Padding(16, 12)
				}
				for _, r := range rows {
					a.portRowView(c, p, pl, r)
				}
				if a.ports.others {
					for _, r := range others {
						a.portRowView(c, p, pl, r)
					}
				}
			})
		})
		if len(others) > 0 {
			a.otherApps(c, p, len(others))
		}
	})
}

func (a *app) portsHeader(c *ui.Context, p *palette, rows []portRow) {
	lan := 0
	for _, r := range rows {
		if r.lan {
			lan++
		}
	}
	ui.Row(c).Padding(14, 12, 12, 20).Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, locales.Ports()).FontSize(textSize(c, 13)).FontWeight(600).TextColor(p.text).SingleLine().Role(ui.RoleHeading)
		summary := locales.PortsListening(len(rows))
		if lan > 0 {
			summary = locales.SessionCaption(summary, locales.PortsOpenToNetwork(lan))
		}
		ui.Text(c, summary).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
		ui.Spacer(c)
		ui.Column(c.Key("filter")).Width(260).Children(func() {
			components.TextBox(c, &a.ports.query, components.TextBoxOptions{}).Height(28).Background(p.raised).PaddingLeft(28).
				Placeholder(locales.FilterPorts()).Label(locales.FilterPorts()).FontSize(textSize(c, 11)).AutoFocus()
			ui.Icon(c, lucide.Search()).Size(12, 12).TextColor(p.textMuted).Absolute().Left(10).Top(8).IgnoreInput(true)
		})
		if components.IconButton(c.Key("refresh"), lucide.RefreshCw(), locales.Refresh(), components.IconButtonPlain).Size(28, 28).Clicked() {
			a.refreshPorts()
		}
		if components.IconButton(c.Key("close"), lucide.X(), locales.Close(), components.IconButtonPlain).Size(28, 28).Clicked() {
			a.portsOpen = false
		}
	})
}

// portsToolbar chooses the place and the scope.
func (a *app) portsToolbar(c *ui.Context, p *palette, places []place, rows []portRow) {
	ui.Row(c).Padding(0, 20, 12, 20).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Row(c.Key("places")).Height(28).Padding(2).Gap(2).Radius(radiusSm).Background(p.chrome).Role(ui.RoleTabList).Label(locales.Places()).Children(func() {
			for _, pl := range places {
				on := pl.key() == a.ports.place
				user := userPorts(a.loads[pl.key()].ports)
				seg := ui.ButtonBase(c.Key("place:"+pl.key())).Height(24).Padding(0, 10).Gap(6).Radius(radiusXs).AlignItems(ui.Center).Role(ui.RoleTab).AccessSelected(on).Label(pl.label())
				switch {
				case on:
					seg.Background(p.hover)
				case seg.Hovered():
					seg.Background(p.raised)
				}
				seg.Children(func() {
					t := ui.Text(c, pl.label()).FontSize(textSize(c, 12)).SingleLine()
					if on {
						t.FontWeight(600).TextColor(p.text)
					} else {
						t.FontWeight(500).TextColor(p.textMuted)
					}
					ui.Text(c, strconv.Itoa(len(user))).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
				})
				if seg.Clicked() {
					a.ports.place = pl.key()
				}
			}
		})
		ui.Spacer(c)
		for scope, label := range []string{locales.FilterAll(), locales.PortsWorkspaces(), locales.PortsOpenNetwork()} {
			n := 0
			for _, r := range rows {
				if r.inScope(scope) {
					n++
				}
			}
			on := a.ports.scope == scope
			b := ui.ButtonBase(c.Key("scope:"+strconv.Itoa(scope))).Height(24).Padding(0, 8).Gap(6).Radius(radiusSm).AlignItems(ui.Center).
				Role(ui.RoleRadio).Checked(on).Label(label)
			border, color := p.border, p.textMuted
			if on {
				border, color = p.focusRing, p.text
			}
			b.Border(1, border)
			if b.Hovered() {
				b.Background(p.hover)
			}
			b.Children(func() {
				ui.Text(c, label).FontSize(textSize(c, 11)).FontWeight(500).TextColor(color).SingleLine()
				ui.Text(c, strconv.Itoa(n)).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
			})
			if b.Clicked() {
				a.ports.scope = scope
			}
		}
	})
}

// The ports panel's column widths; the workspace takes the rest.
const (
	colPort    = 112
	colProcess = 132
	colCPU     = 76
	colMemory  = 84
	colUptime  = 64
	colActions = 92
)

func portColumns(c *ui.Context, p *palette) {
	head := func(label string, width float32) {
		t := ui.Text(c, label).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.textMuted).SingleLine()
		if width > 0 {
			t.Width(width).Shrink(0)
		} else {
			t.Grow(1).MinWidth(0)
		}
	}
	ui.Row(c).Height(32).Padding(0, 32).Gap(12).AlignItems(ui.Center).BorderWidth(1, 0, 1, 0).BorderColor(p.border).Children(func() {
		head(locales.ColumnPort(), colPort)
		head(locales.ColumnProcess(), colProcess)
		head(locales.ColumnWorkspace(), 0)
		head(locales.ColumnCPU(), colCPU)
		head(locales.ColumnMemory(), colMemory)
		head(locales.ColumnUptime(), colUptime)
		ui.Box(c).Width(colActions).Shrink(0)
	})
}

func (a *app) portRowView(c *ui.Context, p *palette, pl place, r portRow) {
	row := ui.Row(c.Key("row:"+strconv.Itoa(r.port))).Height(44).Padding(0, 12).Gap(12).AlignItems(ui.Center).Radius(radiusSm)
	hovered := row.Hovered()
	if hovered {
		row.Background(p.raised)
	}
	caption := func(text string, color ui.Color) ui.Element {
		return ui.Text(c, text).FontSize(textSize(c, 11)).TextColor(color).SingleLine().Ellipsis("…").MinWidth(0)
	}
	row.Children(func() {
		ui.Row(c).Width(colPort).Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(p.connected).Shrink(0)
			ui.Text(c, ":"+strconv.Itoa(r.port)).Font(monoFont).FontSize(textSize(c, 13)).FontWeight(600).TextColor(p.text).SingleLine()
			if r.lan {
				ui.Row(c).Height(16).Padding(0, 4).Radius(radiusXs).Border(1, p.connecting).AlignItems(ui.Center).Shrink(0).Tooltip(locales.PortOnNetwork()).Children(func() {
					caption(locales.PortLAN(), p.connecting)
				})
			}
		})
		ui.Column(c).Width(colProcess).Shrink(0).Gap(2).Children(func() {
			ui.Text(c, path.Base(r.program)).FontSize(textSize(c, 13)).TextColor(p.text).SingleLine().Ellipsis("…")
			if args := portArgs(r.command); args != "" {
				caption(args, p.textMuted).Tooltip(r.command)
			}
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			a.portWorkspace(c, p, pl, r, caption)
		})
		ui.Column(c).Width(colCPU).Shrink(0).Gap(4).Children(func() {
			color := p.textMuted
			if r.cpu >= cpuWarn {
				color = p.connecting
			}
			text := strconv.FormatFloat(r.cpu, 'f', 1, 64) + "%"
			if r.cpu >= 100 {
				text = percent(r.cpu)
			}
			caption(text, cond(r.cpu >= cpuWarn, color, p.text))
			meter(c, p, 44, 3, r.cpu/100, color)
		})
		ui.Column(c).Width(colMemory).Shrink(0).Gap(4).Children(func() {
			color := p.textMuted
			switch {
			case r.rss >= programMemoryDanger:
				color = p.failed
			case r.rss >= programMemoryWarn:
				color = p.connecting
			}
			caption(byteSize(r.rss), cond(r.rss >= programMemoryWarn, color, p.text))
			meter(c, p, 44, 3, float64(r.rss)/programMemoryScale, color)
		})
		uptime := "—"
		if r.uptime > 0 {
			uptime = shortDuration(r.uptime)
		}
		caption(uptime, p.textMuted).Width(colUptime).Shrink(0)
		ui.Row(c).Width(colActions).Shrink(0).Height(28).Gap(2).Justify(ui.End).AlignItems(ui.Center).Children(func() {
			if !hovered {
				return
			}
			if components.IconButton(c.Key("open"), lucide.ExternalLink(), locales.OpenInBrowser(), components.IconButtonPlain).Size(28, 28).Clicked() {
				a.openPort(pl, r.port)
			}
			if components.IconButton(c.Key("copy"), lucide.Copy(), locales.CopyURL(), components.IconButtonPlain).Size(28, 28).Clicked() {
				mygo.Clipboard.WriteText(a.portURL(pl, r.port))
			}
			if r.pid > 0 && components.IconButton(c.Key("stop"), lucide.Square(), locales.StopProcess(), components.IconButtonPlain).Size(28, 28).Clicked() {
				a.stopPortProcess(pl, r.pid)
			}
		})
	})
}

func cond[T any](ok bool, yes, no T) T {
	if ok {
		return yes
	}
	return no
}

func (a *app) portWorkspace(c *ui.Context, p *palette, pl place, r portRow, caption func(string, ui.Color) ui.Element) {
	icon, name, detail := lucide.Folder(), r.workspace, r.folder
	iconColor, nameColor := p.textMuted, p.text
	switch r.kind {
	case rowCore:
		icon, name = lucide.Boxes(), kindHerdrCore
		detail = locales.CoreWorkspacesAt(a.coreWorkspaces(pl), pl.label())
	case rowHome:
		icon, name = lucide.House(), locales.HomeFolder()
		iconColor, nameColor = p.textSubtle, p.textMuted
	case rowFolder:
		if r.cwd == "" {
			name, detail = "—", ""
		}
	case rowWorkspace:
	}
	ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, icon).Size(12, 12).TextColor(iconColor).Shrink(0)
		ui.Text(c, name).FontSize(textSize(c, 13)).TextColor(nameColor).SingleLine().Ellipsis("…").MinWidth(0)
	})
	if detail != "" {
		caption(detail, p.textSubtle).TruncateStart()
	}
}

// coreWorkspaces counts the herdr-core workspaces open at pl.
func (a *app) coreWorkspaces(pl place) int {
	for _, s := range a.sessions {
		if mp := a.mux[muxKey(s)]; s.kind == kindHerdrCore && s.place.key() == pl.key() && mp != nil {
			return len(mp.workspaces)
		}
	}
	return 0
}

// otherApps is the footer that lists, or hides, the ports of the system's
// and other apps.
func (a *app) otherApps(c *ui.Context, p *palette, n int) {
	ui.Row(c).Height(36).Padding(0, 20).Gap(8).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.border).Children(func() {
		b := ui.ButtonBase(c.Key("other-apps")).Height(24).Padding(0, 4).Gap(6).Radius(radiusXs).AlignItems(ui.Center).Label(locales.OtherApps()).Expanded(a.ports.others)
		if b.Hovered() {
			b.Background(p.hover)
		}
		b.Children(func() {
			icon := lucide.ChevronRight()
			if a.ports.others {
				icon = lucide.ChevronDown()
			}
			ui.Icon(c, icon).Size(12, 12).TextColor(p.textMuted)
			ui.Text(c, locales.OtherApps()).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.text).SingleLine()
			ui.Text(c, strconv.Itoa(n)).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
		})
		if b.Clicked() {
			a.ports.others = !a.ports.others
		}
		ui.Spacer(c)
		ui.Text(c, locales.OtherAppsNote()).FontSize(textSize(c, 11)).TextColor(p.textSubtle).SingleLine()
	})
}

// portURL is the address that reaches a port of pl from this computer.
func (a *app) portURL(pl place, port int) string {
	if f := a.forwards[forwardKey{pl.key(), port}]; f != nil {
		return f.url()
	}
	if pl.kind == placeRemote {
		return "http://" + pl.remote.Host + ":" + strconv.Itoa(port)
	}
	return "http://localhost:" + strconv.Itoa(port)
}

// stopPortProcess ends the program with pid at pl, then reads the ports
// again.
func (a *app) stopPortProcess(pl place, pid int) {
	run, ok := a.toolsAt(pl)
	if !ok {
		return
	}
	a.background(func(ctx context.Context) error {
		if _, err := run(ctx, "", "kill", strconv.Itoa(pid)); err != nil {
			return fmt.Errorf("stop process %d: %w", pid, err)
		}
		return nil
	}, func(err error) {
		a.report(err)
		a.refreshPorts()
	})
}
