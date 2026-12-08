package main

import (
	"fmt"
	"mygo-terminal/locales"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/plugins/terminal"
	"github.com/auron-labs/mygo/ui"
)

// Sizes from the design system: compact desktop chrome.
const (
	sidebarWidth   = 300
	titleBarHeight = 44
	tabBarHeight   = 44
	tabHeight      = 36
	tabWidth       = 168
	statusHeight   = 28
	panelInset     = 8
	terminalInsetX = 20
	terminalInsetY = 16
	radiusXs       = 3
	radiusSm       = 7
	radiusMd       = 10
)

// view builds the window: the sidebar and, beside it, the title bar, the tab
// bar and the panel, as one dark L-shape around a lighter panel.
func (a *app) view(c *ui.Context) {
	p := applyTheme(c, a.prefs.Get())
	c.SetMenuPresentation(ui.PopoverMenus)
	a.applyTerminalPrefs()
	a.applyTerminalTheme()
	if title := a.windowTitle(); title != a.shownTitle && a.win != nil {
		a.shownTitle = title
		a.win.SetTitle(title)
	}
	if !a.settingsOpen || a.settingsPage != pageAppearance {
		a.closePreview()
		a.setThemePreview(false, "", false)
		a.setThemePreview(true, "", false)
	}
	a.shortcuts(c)
	a.watchShown()
	a.syncLoads()
	follow(a, &a.git, "the git changes", readGit)
	follow(a, &a.pitchfork, "the pitchfork project", readPitchfork)
	ui.Row(c).Fill().Background(p.chrome).AlignItems(ui.Stretch).Children(func() {
		if !a.sidebarHidden {
			a.sidebar(c, p)
		}
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			a.titleBar(c, p)
			if a.settingsOpen {
				a.settings(c, p)
				return
			}
			if a.selected != nil {
				a.tabBar(c, p, a.selected)
			}
			a.panel(c, p)
		})
	})
	a.dialogs(c, p)
	if a.failure != "" {
		c.Toast(a.failure)
		a.failure = ""
	}
	components.Toasts(c)
}

// titleBar names the shown session and holds the toolbar and, off macOS, the
// window controls. Its empty space drags the window.
func (a *app) titleBar(c *ui.Context, p *palette) {
	right := float32(8)
	left := float32(8)
	if runtime.GOOS == "darwin" {
		right = max(right, c.TitleBar().Right+8)
		if a.sidebarHidden {
			left = max(left, c.TitleBar().Left+8)
		}
	}
	s := a.selected
	if a.settingsOpen {
		s = nil
	}
	ui.Row(c).Height(titleBarHeight).Shrink(0).AlignItems(ui.Center).DragWindow().Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).Padding(0, 0, 0, left).Gap(8).AlignItems(ui.Center).Children(func() {
			if a.sidebarHidden {
				a.sidebarToggle(c)
			}
			if a.settingsOpen {
				ui.Text(c, locales.Settings()).FontSize(textSize(c, 13)).FontWeight(600).TextColor(p.text).SingleLine().Role(ui.RoleHeading)
			}
			if s == nil {
				return
			}
			ui.Text(c, s.title()).FontSize(textSize(c, 13)).FontWeight(600).TextColor(p.text).SingleLine().Ellipsis("…").Role(ui.RoleHeading)
			ui.Text(c, a.sessionCaption(s)).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine().Ellipsis("…").MinWidth(0)
		})
		if s != nil {
			ui.Row(c).Shrink(0).Height(28).Gap(8).MarginRight(right).Children(func() {
				if s.kind == kindHerdr {
					a.viewSwitch(c, p)
				}
				a.pitchforkButton(c, p)
				a.changesButton(c, p)
				a.toolbar(c)
			})
		}
		if runtime.GOOS != "darwin" {
			a.windowControls(c, p)
		}
	})
}

// sessionCaption is the title bar's line under the session's name.
func (a *app) sessionCaption(s *session) string {
	if s.kind == kindHerdr {
		return a.herdrCaption(s)
	}
	return locales.SessionCaption(s.place.label(), a.kindName(s))
}

// tabBar holds the session's tabs.
func (a *app) tabBar(c *ui.Context, p *palette, s *session) {
	ui.Row(c).Height(tabBarHeight).Shrink(0).Padding(8, 0, 0, 8).Gap(2).AlignItems(ui.Start).DragWindow().Children(func() {
		// A tab closed from its own row removes itself from s.tabs mid-loop.
		for i, t := range slices.Clone(s.tabs) {
			a.tabView(c, p, s, i, t)
		}
		a.newTabButton(c, s)
	})
}

func (a *app) tabView(c *ui.Context, p *palette, s *session, i int, t *tab) {
	active := i == s.active
	pn := t.active()
	title, isPath := a.tabLabel(pn)
	tb := ui.ButtonBase(c.Key(t.id)).Width(tabWidth).Shrink(1).MinWidth(96).Height(tabHeight).
		Padding(0, 10, 0, 14).Gap(8).AlignItems(ui.Center).Radius(radiusMd, radiusMd, 0, 0).
		Label(title).AccessSelected(active).Role(ui.RoleTab)
	bg := ui.Transparent
	switch {
	case active:
		bg = p.panel
	case tb.Hovered():
		bg = p.hover
	}
	tb.Background(bg)
	if tb.Clicked() {
		a.selectTab(s, i)
	}
	tb.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputPointerUp || ev.Button != 2 || ev.Canceled {
			return false
		}
		a.closeTab(s, t)
		return true
	})
	tb.PopoverMenu(func(m *ui.Menu) {
		if m.Item(locales.Reconnect()).Disabled(pn.status == statusConnecting || pn.status == statusConnected).Chosen() {
			a.reconnect(pn)
		}
		if hasWorkspaces(s.kind) && m.Item(muteLabel(s.tabMuted(t))).Chosen() {
			a.toggleTabMute(s, t)
		}
		if m.Item(locales.CloseTab()).Chosen() {
			a.closeTab(s, t)
		}
	})
	tb.Children(func() {
		iconColor := p.textMuted
		if active {
			iconColor = p.text
		}
		ui.Icon(c, a.tabIcon(s, pn)).Size(12, 12).TextColor(iconColor).Shrink(0)
		label := ui.Text(c, title).Grow(1).MinWidth(0).SingleLine().Ellipsis("…").FontSize(textSize(c, 12))
		if isPath {
			label.TruncateStart()
		}
		if active {
			label.FontWeight(600).TextColor(p.text)
		} else {
			label.FontWeight(500).TextColor(p.textMuted)
		}
		if s.tabMuted(t) {
			mutedMark(c, p)
		}
		if slices.ContainsFunc(t.panes, a.paneRunning) {
			stateDot(c, p.connected)
		}
		closeColor := p.iconFaint
		closeBtn := ui.ButtonBase(c.Key("close")).Size(18, 18).Radius(4).Center().Label(locales.CloseTab()).Shrink(0)
		if closeBtn.Hovered() {
			closeBtn.Background(p.hover.Mix(p.text, 0.08))
			closeColor = p.text
		}
		closeBtn.Children(func() { ui.Icon(c, lucide.X()).Size(14, 14).TextColor(closeColor) })
		if closeBtn.Clicked() {
			a.closeTab(s, t)
		}
	})
}

// tabLabel is what a tab shows: the program running in it, else the folder
// it is in, else its title. SSH panes don't say which program runs in them.
func (a *app) tabLabel(pn *pane) (label string, isPath bool) {
	if pn.muxID != "" && pn.session.kind == kindHerdrCore {
		title := a.muxTitle(pn) // a name, a program or a folder
		return title, strings.HasPrefix(title, homeFolder) || strings.HasPrefix(title, "/")
	}
	if pn.command.name != "" {
		return pn.command.name, false
	}
	dir := a.shownDir(pn)
	if snap, info := a.herdrPaneInfo(pn); info != nil {
		hp := a.herdr[pn.session.place.key()]
		if ag := snap.agentOf(info.ID); ag != nil {
			return agentTitle(ag), false
		}
		if name := hp.programs[info.ID]; name != "" {
			return name, false
		}
		dir = abbreviateHome(info.Cwd, hp.home)
	}
	if dir != "" {
		return dir, true
	}
	return a.paneTitle(pn), false
}

// paneTitle names a pane: what its terminal titled itself, else what the
// session runs.
func (a *app) paneTitle(pn *pane) string {
	if title := a.programTitle(pn); title != "" {
		return title
	}
	return a.kindName(pn.session)
}

// programTitle is what the program in the pane titled it, or "".
func (a *app) programTitle(pn *pane) string {
	if pn.herdrPane != "" {
		if title := a.herdrTabTitle(pn); title != "" {
			return title
		}
	}
	if pn.muxID != "" {
		return a.muxTitle(pn)
	}
	if pn.term != nil {
		return pn.term.Title()
	}
	return ""
}

// windowTitle is the title the operating system shows for the window: the
// shown tab's title and its session, else the session, else the app.
func (a *app) windowTitle() string {
	pn := a.activePane()
	if a.settingsOpen || pn == nil {
		return appName
	}
	if title := a.programTitle(pn); title != "" {
		return locales.WindowTitle(title, a.selected.title())
	}
	return a.selected.title()
}

func statusColor(p *palette, s paneStatus) ui.Color {
	switch s {
	case statusConnected:
		return p.connected
	case statusConnecting:
		return p.connecting
	case statusFailed:
		return p.failed
	case statusClosed:
	}
	return p.offline
}

// toolbar is the files button and the menu of the shown tab's actions.
func (a *app) toolbar(c *ui.Context) {
	files := components.IconButton(c.Key("files"), lucide.FolderOpen(), locales.Files(), components.IconButtonPlain).Size(28, 28).AccessSelected(a.filesOpen)
	if a.filesOpen {
		files.Background(c.Theme().SurfaceHover)
	}
	if files.Clicked() {
		a.toggleFiles()
	}
	components.IconButton(c.Key("more"), lucide.Ellipsis(), locales.More(), components.IconButtonPlain).Size(28, 28).PopoverMenuButton(a.tabMenu)
}

func (a *app) tabMenu(m *ui.Menu) {
	t := a.selected.activeTab()
	if t == nil {
		return
	}
	pn := t.active()
	split := locales.SplitPane()
	if len(t.panes) > 1 {
		split = locales.ClosePane()
	}
	if canSplit(a.selected.kind) && m.Item(split).Chosen() {
		a.toggleSplit()
	}
	if hasWorkspaces(a.selected.kind) && m.Item(locales.NewWorkspace()).Chosen() {
		a.newWorkspace(a.selected)
	}
	if m.Item(locales.Find()).Chosen() {
		a.startFind()
	}
	if m.Item(locales.Reconnect()).Disabled(pn.status == statusConnecting || pn.status == statusConnected).Chosen() {
		a.reconnect(pn)
	}
}

// windowControls are the minimize, maximize and close buttons the window
// draws itself on Linux and Windows.
func (a *app) windowControls(c *ui.Context, p *palette) {
	control := func(key string, icon *ui.SVG, label string, closeButton bool) ui.Element {
		b := ui.ButtonBase(c.Key(key)).Size(46, 32).Center().Label(label)
		color := p.text
		switch {
		case closeButton && b.Hovered():
			b.Background(p.windowClose)
			color = ui.Hex("#FFFFFF")
		case b.Pressed():
			b.Background(p.hover.Mix(p.text, 0.06))
		case b.Hovered():
			b.Background(p.hover)
		}
		b.Children(func() { ui.Icon(c, icon).Size(12, 12).TextColor(color) })
		return b
	}
	ui.Row(c).Shrink(0).Children(func() {
		if control("minimize", lucide.Minus(), locales.MinimizeWindow(), false).Clicked() && a.win != nil {
			a.win.Minimize()
		}
		maximized := a.win != nil && a.win.IsMaximized()
		icon, label := lucide.Square(), locales.MaximizeWindow()
		if maximized {
			icon, label = lucide.Copy(), locales.RestoreWindow()
		}
		if control("maximize", icon, label, false).MaximizeButton().Clicked() && a.win != nil {
			a.win.ToggleMaximize()
		}
		if control("close", lucide.X(), locales.CloseWindow(), true).Clicked() && a.win != nil {
			a.win.Close()
		}
	})
}

// panel is the lighter surface inset into the chrome: the shown tab's
// terminals with the status bar, or the empty state.
func (a *app) panel(c *ui.Context, p *palette) {
	panel := ui.Column(c).Grow(1).MinHeight(0).Margin(0, panelInset, panelInset, 0).Background(p.panel).Clip()
	if a.selected == nil {
		panel.Radius(radiusMd)
		panel.Children(func() { a.emptyState(c, p) })
		return
	}
	panel.Radius(radiusMd)
	panel.Children(func() {
		t := a.selected.activeTab()
		switch {
		case t == nil && isMux(a.selected.kind):
			a.muxEmpty(c, p, a.selected)
			return
		case t == nil:
			a.herdrEmpty(c, p, a.selected)
			return
		}
		a.findBar(c)
		ui.Row(c).Grow(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			a.panes(c, p, t)
			switch {
			case a.filesOpen:
				a.filesView(c, p, t.active())
			case a.gitOpen:
				a.gitView(c, p, t.active())
			}
		})
		a.statusBar(c, p, t.active())
	})
}

func (a *app) emptyState(c *ui.Context, p *palette) {
	ui.Column(c).Fill().Center().Gap(12).Children(func() {
		ui.Text(c, locales.NoSessionOpen()).FontWeight(600).TextColor(p.text)
		if primaryButton(c, "empty-new-session", locales.NewSession(), lucide.Plus()).Clicked() {
			a.openNewSession()
		}
	})
}

func (a *app) panes(c *ui.Context, p *palette, t *tab) {
	if len(t.panes) == 1 {
		ui.Column(c.Key(t.panes[0].id)).Grow(1).MinWidth(0).Padding(terminalInsetY, terminalInsetX).Background(a.shownTheme(p).Background).Children(func() { a.pane(c, p, t, 0) })
		return
	}
	if s := t.panes[0].session; s.kind == kindHerdrCore && splitPercent(t) != t.docSplit {
		a.writeCoreSplit(s, t)
	}
	ui.SplitPercent(c.Key(t.id), &t.split,
		func() { ui.Column(c.Key(t.panes[0].id)).Fill().Children(func() { a.pane(c, p, t, 0) }) },
		func() { ui.Column(c.Key(t.panes[1].id)).Fill().Children(func() { a.pane(c, p, t, 1) }) },
	).Grow(1).MinWidth(0).Dividers(1, p.border).SplitReset(50)
}

// pane shows one terminal, or why it has none yet.
func (a *app) pane(c *ui.Context, p *palette, t *tab, i int) {
	pn := t.panes[i]
	if pn.term != nil {
		view := terminal.View(c, pn.term).Fill()
		if pn.herdr != nil {
			forwardHerdrMouse(c, view, pn)
		}
		if i == t.focus {
			view.AutoFocus()
			if a.focusTerminal {
				if view.Focused() {
					a.focusTerminal = false
				} else {
					view.Focus()
				}
			}
		}
		if view.Focused() || view.Clicked() {
			if t.focus != i {
				t.focus = i
				a.filesFollow(pn)
			}
		}
		if pn.recon != nil {
			a.reconnectCard(c, p, pn)
		}
		if pn.status == statusClosed {
			ui.Row(c).Absolute().Right(16).Bottom(16).Children(func() {
				if components.Button(c.Key("reconnect"), locales.Reconnect(), components.ButtonSecondary).Clicked() {
					a.reconnect(pn)
				}
			})
		}
		return
	}
	ui.Column(c).Fill().Center().Gap(12).Padding(24).Children(func() {
		if !pn.session.started {
			ui.Text(c, locales.ConnectToTitle(pn.session.place.label())).FontWeight(600).TextColor(p.text)
			if primaryButton(c, "connect", locales.Connect(), nil).Clicked() {
				a.ensureStarted(pn.session)
			}
			return
		}
		if pn.status == statusFailed {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(8, 8).Radius(4).Background(p.failed)
				ui.Text(c, locales.CouldNotConnect(pn.session.place.label())).FontWeight(600).TextColor(p.text)
			})
			ui.Text(c, pn.failure).FontSize(textSize(c, 11)).TextColor(p.textMuted)
			if components.Button(c.Key("retry"), locales.Reconnect(), components.ButtonSecondary).Clicked() {
				a.reconnect(pn)
			}
			return
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Size(8, 8).Radius(4).Background(p.connecting)
			ui.Text(c, locales.ConnectingTo(paneAddress(pn))).FontSize(textSize(c, 12)).TextColor(p.textMuted)
		})
	})
}

// reconnectCard dims the last frame of a pane that lost its connection and
// says why, and when it tries again.
func (a *app) reconnectCard(c *ui.Context, p *palette, pn *pane) {
	ui.Column(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Background(p.panel.Alpha(0.6)).Center().Children(func() {
		ui.Column(c).Gap(12).Padding(20).Width(320).Background(p.raised).Border(1, p.border).Radius(radiusMd).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(8, 8).Radius(4).Background(statusColor(p, pn.status))
				ui.Text(c, locales.ReconnectingTo(pn.session.place.label())).FontWeight(600).TextColor(p.text)
			})
			ui.Text(c, pn.failure).FontSize(textSize(c, 11)).TextColor(p.textMuted)
			switch {
			case pn.status == statusConnecting:
				ui.Text(c, locales.StatusConnecting()).FontSize(textSize(c, 11)).TextColor(p.textMuted)
			case pn.recon.at.IsZero():
				ui.Text(c, locales.RetryWaits()).FontSize(textSize(c, 11)).TextColor(p.textMuted).Wrap()
			default:
				seconds := int(time.Until(pn.recon.at).Round(time.Second) / time.Second)
				ui.Text(c, locales.RetryIn(max(seconds, 0))).FontSize(textSize(c, 11)).TextColor(p.textMuted)
			}
			if components.Button(c.Key("reconnect-now"), locales.ReconnectNow(), components.ButtonSecondary).Disabled(pn.status == statusConnecting).Clicked() {
				a.reconnect(pn)
			}
		})
	})
}

// paneAddress is where the pane's terminal runs: the remote's account, else
// the place.
func paneAddress(pn *pane) string {
	if r := pn.remote(); r != nil {
		return r.address()
	}
	return pn.session.place.label()
}

func (a *app) findBar(c *ui.Context) {
	previous := a.match
	ui.FindBar(c, &a.finding, &a.query, a.matches, &a.match)
	a.applyFind(previous)
}

// statusBar shows the active pane's connection and terminal.
func (a *app) statusBar(c *ui.Context, p *palette, pn *pane) {
	caption := func(text string) ui.Element {
		return ui.Text(c, text).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
	}
	where := a.shownDir(pn)
	pl := pn.session.place
	ui.Row(c).Height(statusHeight).Shrink(0).Padding(0, 14).BorderWidth(1, 0, 0, 0).BorderColor(p.border).
		Justify(ui.SpaceBetween).AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Row(c).Gap(12).AlignItems(ui.Center).MinWidth(0).Children(func() {
			ui.Row(c).Gap(6).AlignItems(ui.Center).Shrink(0).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Background(statusColor(p, pn.status))
				ui.Text(c, statusLabel(pn)).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.text).SingleLine().Shrink(0)
			})
			caption(where).TruncateStart().MinWidth(0)
			a.portsStatus(c, p, pl)
			if pn.prefixed {
				caption(locales.HerdrPrefixMode()).Shrink(0)
			}
			if pn.sending > 0 {
				caption(locales.Uploading()).Shrink(0)
			}
			if running, queued := a.queuedAgentOf(pn); queued {
				caption(locales.AgentQueued(running))
			}
			if pn.authLabel != "" {
				ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, lucide.KeyRound()).Size(12, 12).TextColor(p.textMuted)
					caption(pn.authLabel)
				})
			}
		})
		ui.Row(c).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
			a.loadStatus(c, p, pl)
			if pn.client != nil && pn.status == statusConnected {
				caption(fmt.Sprintf("%d ms", pn.latency.Milliseconds()))
			}
			a.keysButton(c, p)
			caption("UTF-8")
			caption(termType)
			if pn.term != nil {
				cols, rows := pn.term.Size()
				caption(fmt.Sprintf("%d × %d", cols, rows))
			}
		})
	})
}

func statusLabel(pn *pane) string {
	if pn.lost {
		return locales.StatusReconnecting()
	}
	switch pn.status {
	case statusConnecting:
		return locales.StatusConnecting()
	case statusConnected:
		if pn.remote() == nil {
			return locales.StatusRunning()
		}
		return locales.StatusConnected()
	case statusFailed:
		return pn.failure
	case statusClosed:
	}
	if pn.remote() == nil {
		return locales.StatusExited()
	}
	return locales.StatusDisconnected()
}

// shownDir is the pane's folder with its place's home folder written as "~",
// where that home is known.
func (a *app) shownDir(pn *pane) string {
	switch {
	case pn.session.kind == kindHerdr:
		if hp := a.herdr[pn.session.place.key()]; hp != nil {
			return abbreviateHome(pn.dirNow(), hp.home)
		}
	case pn.session.place.kind == placeLocal:
		return abbreviateHome(pn.dirNow(), localHome())
	}
	return pn.dirNow()
}

// abbreviateHome writes home at the start of path as "~".
func abbreviateHome(path, home string) string {
	home = strings.TrimRight(home, `/\`)
	if home == "" {
		return path
	}
	if rest, ok := strings.CutPrefix(path, home); ok && (rest == "" || rest[0] == '/' || rest[0] == '\\') {
		return homeFolder + rest
	}
	return path
}

func localHome() string {
	home, _ := os.UserHomeDir()
	return home
}
