package main

import (
	"context"
	"fmt"
	"nominal/locales"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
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
	a.changed()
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
func (a *app) portsStatus(p *palette, pl place) {
	l := a.loads[pl.key()]
	if l == nil {
		return
	}
	user := userPorts(l.ports)
	if len(user) == 0 {
		return
	}
	ui.Row().Key("status-ports").Style(style.Height(22), style.NoShrink(true), style.Gap(4), style.Align(style.Center)).Children(func() {
		open := ui.ButtonBase().Key("ports-open").Style(style.Height(22), style.Padding(0, 4), style.Radius(radiusSm), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.hover))).Label(locales.Ports()).Tooltip(locales.Ports())
		open.Children(func() {
			ui.Icon(lucide.Plug()).Style(style.Width(12), style.Height(12), style.TextColor(p.textMuted))
		})
		open.OnClick(func() {
			a.openPorts(pl)
		})
		for _, port := range user[:min(len(user), statusPorts)] {
			a.portChip(p, pl, port)
		}
		if n := len(user) - statusPorts; n > 0 {
			more := ui.ButtonBase().Key("ports-more").Style(style.Height(22), style.Padding(0, 4), style.Radius(radiusSm), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.hover))).Label(locales.MorePorts(n))
			more.Children(func() {
				ui.Text("+"+strconv.Itoa(n)).Style(style.FontSize(textSize(11)), style.TextColor(p.textSubtle), style.SingleLine(true))
			})
			more.OnClick(func() {
				a.openPorts(pl)
			})
		}
	})
}

// portChip opens a port's page; a forwarded one says where, and its menu
// copies that address or ends the forward.
func (a *app) portChip(p *palette, pl place, port listener) {
	key := forwardKey{pl.key(), port.port}
	f := a.forwards[key]
	label, border := ":"+strconv.Itoa(port.port), p.border
	if f != nil {
		border = p.connected
		if f.local != port.port {
			label = locales.PortForwarded(port.port, f.local)
		}
	}
	chip := ui.ButtonBase().Key("port:"+pl.key()+":"+strconv.Itoa(port.port)).Style(style.Height(16), style.Padding(0, 4), style.Radius(radiusXs), style.BorderWidth(1), style.BorderColor(border), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Hover(style.Background(p.hover))).Label(label).Tooltip(port.program)
	chip.PopoverMenu(func(m *ui.Menu) {
		if f == nil {
			return
		}
		m.Item(locales.CopyAddress()).OnClick(a.act(func() {
			mygo.Clipboard.WriteText("localhost:" + strconv.Itoa(f.local))
		}))
		m.Item(locales.StopForwarding()).OnClick(a.act(func() {
			a.stopForward(key)
		}))
	})
	chip.Children(func() {
		ui.Text(label).Style(style.FontSize(textSize(11)), style.TextColor(p.text), style.SingleLine(true))
	})
	chip.OnClick(a.act(func() {
		a.openPort(pl, port.port)
	}))
}

// loadStatus shows pl's CPU as a sparkline and its memory as a bar, and
// nothing until the place has been read.
func (a *app) loadStatus(p *palette, pl place) {
	l := a.loads[pl.key()]
	if l == nil || !l.have || l.failed {
		return
	}
	caption := func(text string, color style.Color) {
		ui.Text(text).Style(style.FontSize(textSize(11)), style.TextColor(color), style.SingleLine(true), style.NoShrink(true))
	}
	ui.Row().Key("load").Style(style.NoShrink(true), style.Gap(12), style.Align(style.Center)).Tooltip(l.tooltip()).Children(func() {
		if len(l.cpu) > 0 {
			ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
				caption(locales.LoadCPU(), p.textSubtle)
				ui.Row().Style(style.Gap(1), style.Height(10), style.Align(style.End)).Children(func() {
					for i := range loadSamples {
						h := float32(2)
						color := p.border
						if j := i - (loadSamples - len(l.cpu)); j >= 0 {
							h = max(2, 10*float32(l.cpu[j])/100)
							color = loadColor(p, l.cpu[j], cpuWarn)
						}
						ui.Box().Style(style.Width(2), style.Height(h), style.Radius(1), style.Background(color))
					}
				})
				caption(percent(l.cpu[len(l.cpu)-1]), p.text)
			})
		}
		mem := l.memoryPercent()
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			caption(locales.LoadMemoryShort(), p.textSubtle)
			meter(p, 28, 4, mem/100, loadColor(p, mem, memoryWarn))
			caption(percent(mem), p.text)
		})
	})
}

func percent(v float64) string { return strconv.Itoa(int(v+0.5)) + "%" }

// meter is a bar filled to share, in color.
func meter(p *palette, width, height float32, share float64, color style.Color) {
	ui.Row().Style(style.Width(width), style.Height(height), style.NoShrink(true), style.Radius(999), style.Background(p.hover)).Children(func() {
		ui.Box().Style(style.Width(width*float32(min(max(share, 0), 1))), style.Height(height), style.Radius(999), style.Background(color))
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
func (a *app) portsSheet(p *palette) {
	components.Dialog(a.openSignal(&a.portsOpen), components.DialogOptions{Label: locales.Ports()}, func(panel ui.Element) {
		panel.Material(solid{p.panel}).Style(style.Width(960), style.Padding(0), style.Gap(0), style.BorderWidth(1), style.BorderColor(p.windowBorder), style.Radius(12), style.Shadow(style.BoxShadow{}))
		a.portsHeader(p)
		a.dynamic(func() {
			places := a.portPlaces()
			i := slices.IndexFunc(places, func(pl place) bool { return pl.key() == a.ports.place })
			if i < 0 && len(places) > 0 {
				i = 0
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
			a.portsToolbar(p, places, pl, rows)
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
			portColumns(p)
			ui.ScrollView().Key("port-rows").TrackScroll(a.scrollFor("port-rows")).Style(style.MaxHeight(420)).Scrollbars(false).Children(func() {
				ui.Column().Style(style.Padding(6, 8), style.Gap(2)).Children(func() {
					if len(rows) == 0 {
						ui.Text(locales.NoPorts()).Style(style.FontSize(textSize(13)), style.TextColor(p.textMuted), style.Padding(16, 12))
					}
					for _, r := range rows {
						a.portRowView(p, pl, r)
					}
					if a.ports.others {
						for _, r := range others {
							a.portRowView(p, pl, r)
						}
					}
				})
			})
			if len(others) > 0 {
				a.otherApps(p, len(others))
			}
		})
	})
}

func (a *app) portsHeader(p *palette) {
	ui.Row().Style(style.Padding(14, 12, 12, 20), style.Gap(8), style.Align(style.Center)).Children(func() {
		ui.Text(locales.Ports()).Style(style.FontSize(textSize(13)), style.FontWeight(600), style.TextColor(p.text), style.SingleLine(true)).Role(ui.RoleHeading)
		ui.Text(live(a, func() string {
			pl := a.shownPlace()
			rows := a.portRows(pl, a.loads[pl.key()])
			n, lan := 0, 0
			for _, r := range rows {
				if r.background() {
					continue
				}
				n++
				if r.lan {
					lan++
				}
			}
			summary := locales.PortsListening(n)
			if lan > 0 {
				summary = locales.SessionCaption(summary, locales.PortsOpenToNetwork(lan))
			}
			return summary
		})).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
		ui.Spacer()
		ui.Column().Key("filter").Style(style.Width(260)).Children(func() {
			in := components.TextBox(mirror(a, &a.ports.query), components.TextBoxOptions{})
			in.Placeholder(locales.FilterPorts()).Label(locales.FilterPorts()).AutoFocus()
			in.Style(style.Height(28), style.Background(p.raised), style.Padding(0, 0, 0, 28), style.FontSize(textSize(11)))
			ui.Icon(lucide.Search()).Style(style.Width(12), style.Height(12), style.TextColor(p.textMuted), style.Position(style.Absolute), style.Left(10), style.Top(8)).IgnoreInput(true)
		})
		components.IconButton(lucide.RefreshCw(), locales.Refresh(), components.IconButtonPlain).Key("refresh").OnClick(a.act(a.refreshPorts))
		components.IconButton(lucide.X(), locales.Close(), components.IconButtonPlain).Key("close").OnClick(a.act(func() {
			a.portsOpen = false
		}))
	})
}

// shownPlace is the place the ports panel shows: the chosen one, or the first
// with ports.
func (a *app) shownPlace() place {
	places := a.portPlaces()
	if i := slices.IndexFunc(places, func(pl place) bool { return pl.key() == a.ports.place }); i >= 0 {
		return places[i]
	}
	if len(places) > 0 {
		return places[0]
	}
	return place{}
}

// portsToolbar chooses the place and the scope.
func (a *app) portsToolbar(p *palette, places []place, shown place, rows []portRow) {
	ui.Row().Style(style.Padding(0, 20, 12, 20), style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Row().Key("places").Style(style.Height(28), style.Padding(2), style.Gap(2), style.Radius(radiusSm), style.Background(p.chrome)).Role(ui.RoleTabList).Label(locales.Places()).Children(func() {
			for _, pl := range places {
				on := pl.key() == shown.key()
				user := userPorts(a.loads[pl.key()].ports)
				seg := ui.ButtonBase().Key("place:"+pl.key()).Style(style.Height(24), style.Padding(0, 10), style.Gap(6), style.Radius(radiusXs), style.Align(style.Center), style.Hover(style.Background(p.raised))).Role(ui.RoleTab).AccessSelected(on).Label(pl.label())
				if on {
					seg.Style(style.Background(p.hover))
				}
				seg.Children(func() {
					t := ui.Text(pl.label()).Style(style.FontSize(textSize(12)), style.SingleLine(true))
					if on {
						t.Style(style.FontWeight(600), style.TextColor(p.text))
					} else {
						t.Style(style.FontWeight(500), style.TextColor(p.textMuted))
					}
					ui.Text(strconv.Itoa(len(user))).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
				})
				seg.OnClick(a.act(func() {
					a.ports.place = pl.key()
				}))
			}
		})
		ui.Spacer()
		for scope, label := range []string{locales.FilterAll(), locales.PortsWorkspaces(), locales.PortsOpenNetwork()} {
			n := 0
			for _, r := range rows {
				if r.inScope(scope) {
					n++
				}
			}
			on := a.ports.scope == scope
			b := ui.ButtonBase().Key("scope:"+strconv.Itoa(scope)).Style(style.Height(24), style.Padding(0, 8), style.Gap(6), style.Radius(radiusSm), style.Align(style.Center), style.BorderWidth(1), style.Hover(style.Background(p.hover))).
				Role(ui.RoleRadio).Checked(on).Label(label)
			border, color := p.border, p.textMuted
			if on {
				border, color = p.focusRing, p.text
			}
			b.Style(style.BorderColor(border))
			b.Children(func() {
				ui.Text(label).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(color), style.SingleLine(true))
				ui.Text(strconv.Itoa(n)).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
			})
			b.OnClick(a.act(func() {
				a.ports.scope = scope
			}))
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

func portColumns(p *palette) {
	head := func(label string, width float32) {
		t := ui.Text(label).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.textMuted), style.SingleLine(true))
		if width > 0 {
			t.Style(style.Width(width), style.NoShrink(true))
		} else {
			t.Style(style.Grow(1), style.MinWidth(0))
		}
	}
	ui.Row().Style(style.Height(32), style.Padding(0, 32), style.Gap(12), style.Align(style.Center), style.BorderColor(p.border), style.BorderWidth(1, 0, 1, 0)).Children(func() {
		head(locales.ColumnPort(), colPort)
		head(locales.ColumnProcess(), colProcess)
		head(locales.ColumnWorkspace(), 0)
		head(locales.ColumnCPU(), colCPU)
		head(locales.ColumnMemory(), colMemory)
		head(locales.ColumnUptime(), colUptime)
		ui.Box().Style(style.Width(colActions), style.NoShrink(true))
	})
}

func (a *app) portRowView(p *palette, pl place, r portRow) {
	row := ui.Row().Key("row:"+strconv.Itoa(r.port)).Style(style.Height(44), style.Padding(0, 12), style.Gap(12), style.Align(style.Center), style.Radius(radiusSm), style.Hover(style.Background(p.raised))).Group()
	caption := func(text string, color style.Color) ui.Element {
		return ui.Text(text).Style(style.FontSize(textSize(11)), style.TextColor(color), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
	}
	row.Children(func() {
		ui.Row().Style(style.Width(colPort), style.NoShrink(true), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(p.connected), style.NoShrink(true))
			ui.Text(":"+strconv.Itoa(r.port)).Style(style.Font(monoFont), style.FontSize(textSize(13)), style.FontWeight(600), style.TextColor(p.text), style.SingleLine(true))
			if r.lan {
				ui.Row().Style(style.Height(16), style.Padding(0, 4), style.Radius(radiusXs), style.BorderWidth(1), style.BorderColor(p.connecting), style.Align(style.Center), style.NoShrink(true)).Tooltip(locales.PortOnNetwork()).Children(func() {
					caption(locales.PortLAN(), p.connecting)
				})
			}
		})
		ui.Column().Style(style.Width(colProcess), style.NoShrink(true), style.Gap(2)).Children(func() {
			ui.Text(path.Base(r.program)).Style(style.FontSize(textSize(13)), style.TextColor(p.text), style.SingleLine(true), style.Ellipsis("…"))
			if args := portArgs(r.command); args != "" {
				caption(args, p.textMuted).Tooltip(r.command)
			}
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			a.portWorkspace(p, pl, r, caption)
		})
		ui.Column().Style(style.Width(colCPU), style.NoShrink(true), style.Gap(4)).Children(func() {
			color := p.textMuted
			if r.cpu >= cpuWarn {
				color = p.connecting
			}
			text := strconv.FormatFloat(r.cpu, 'f', 1, 64) + "%"
			if r.cpu >= 100 {
				text = percent(r.cpu)
			}
			caption(text, cond(r.cpu >= cpuWarn, color, p.text))
			meter(p, 44, 3, r.cpu/100, color)
		})
		ui.Column().Style(style.Width(colMemory), style.NoShrink(true), style.Gap(4)).Children(func() {
			color := p.textMuted
			switch {
			case r.rss >= programMemoryDanger:
				color = p.failed
			case r.rss >= programMemoryWarn:
				color = p.connecting
			}
			caption(byteSize(r.rss), cond(r.rss >= programMemoryWarn, color, p.text))
			meter(p, 44, 3, float64(r.rss)/programMemoryScale, color)
		})
		uptime := "—"
		if r.uptime > 0 {
			uptime = shortDuration(r.uptime)
		}
		caption(uptime, p.textMuted).Style(style.Width(colUptime), style.NoShrink(true))
		ui.Row().Style(style.Width(colActions), style.NoShrink(true), style.Height(28), style.Gap(2), style.Justify(style.End), style.Align(style.Center), style.Opacity(0), style.GroupHover(style.Opacity(1))).Children(func() {
			components.IconButton(lucide.ExternalLink(), locales.OpenInBrowser(), components.IconButtonPlain).Key("open").Style(style.Width(28), style.Height(28)).OnClick(a.act(func() {
				a.openPort(pl, r.port)
			}))
			components.IconButton(lucide.Copy(), locales.CopyURL(), components.IconButtonPlain).Key("copy").Style(style.Width(28), style.Height(28)).OnClick(a.act(func() {
				mygo.Clipboard.WriteText(a.portURL(pl, r.port))
			}))
			if r.pid > 0 {
				components.IconButton(lucide.Square(), locales.StopProcess(), components.IconButtonPlain).Key("stop").Style(style.Width(28), style.Height(28)).OnClick(a.act(func() {
					a.stopPortProcess(pl, r.pid)
				}))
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

func (a *app) portWorkspace(p *palette, pl place, r portRow, caption func(string, style.Color) ui.Element) {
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
	ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
		ui.Icon(icon).Style(style.Width(12), style.Height(12), style.TextColor(iconColor), style.NoShrink(true))
		ui.Text(name).Style(style.FontSize(textSize(13)), style.TextColor(nameColor), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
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
func (a *app) otherApps(p *palette, n int) {
	ui.Row().Style(style.Height(36), style.Padding(0, 20), style.Gap(8), style.Align(style.Center), style.BorderColor(p.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		b := ui.ButtonBase().Key("other-apps").Style(style.Height(24), style.Padding(0, 4), style.Gap(6), style.Radius(radiusXs), style.Align(style.Center), style.Hover(style.Background(p.hover))).Label(locales.OtherApps()).Expanded(a.ports.others)
		b.Children(func() {
			icon := lucide.ChevronRight()
			if a.ports.others {
				icon = lucide.ChevronDown()
			}
			ui.Icon(icon).Style(style.Width(12), style.Height(12), style.TextColor(p.textMuted))
			ui.Text(locales.OtherApps()).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.text), style.SingleLine(true))
			ui.Text(strconv.Itoa(n)).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
		})
		b.OnClick(a.act(func() {
			a.ports.others = !a.ports.others
		}))
		ui.Spacer()
		ui.Text(locales.OtherAppsNote()).Style(style.FontSize(textSize(11)), style.TextColor(p.textSubtle), style.SingleLine(true))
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
	a.background("stop process", func(ctx context.Context) error {
		if _, err := run(ctx, "", "kill", strconv.Itoa(pid)); err != nil {
			return fmt.Errorf("stop process %d: %w", pid, err)
		}
		return nil
	}, func(err error) {
		a.report(err)
		a.refreshPorts()
	})
}
