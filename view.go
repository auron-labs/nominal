package main

import (
	"fmt"
	"nominal/locales"
	"os"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/plugins/terminal"
	"github.com/auron-labs/mygo/style"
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
func (a *app) view() {
	c := ui.Current()
	a.holdInteraction = c.HoldInteraction
	if a.rev == nil {
		a.rev = ui.NewSignal(0)
		// A preference changed shows: the settings read it.
		a.prefs.Subscribe(func(preferences) { a.update(func() {}) })
	}
	keyed(a, func() bool { return c.Theme().Dark }, func(bool) {
		a.viewIn(paletteFor())
	})
}

// viewIn builds the window's elements in appearance p.
func (a *app) viewIn(p *palette) {
	c := ui.Current()
	applyTheme(a.prefs.Get())
	c.SetMenuPresentation(ui.PopoverMenus)
	a.everyChange(func() {
		a.applyTerminalPrefs()
		a.applyTerminalTheme()
		a.watchShown()
		a.followZellij()
		a.syncLoads()
		follow(a, &a.git, "the git changes", readGit)
		follow(a, &a.pitchfork, "the pitchfork project", readPitchfork)
		a.logNames()
	})
	a.followWindowTitle()
	a.followPreview()
	a.followFind()
	a.shortcuts()
	ui.Row().Style(style.Width(style.Fill), style.Height(style.Fill), style.Background(p.chrome), style.Align(style.Stretch)).Children(func() {
		a.when(func() bool { return !a.sidebarHidden }, func() { a.sidebar(p) })
		ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			a.titleBar(p)
			a.when(func() bool { return a.settingsOpen }, func() { a.settings(p) }, func() {
				keyed(a, func() *session { return a.selected }, func(s *session) {
					switch {
					case s == nil:
					case s.kind == kindSetup:
						a.setupTabs(p, s)
					default:
						a.tabBar(p, s)
					}
				})
				a.panel(p)
			})
		})
	})
	a.dialogs(p)
	a.followFailure()
	components.Toasts()
}

// followWindowTitle keeps the window's title on the shown tab.
func (a *app) followWindowTitle() {
	a.setWindowTitle()
	ui.Watch(func() string {
		a.rev.Get()
		return a.windowTitle()
	}, func(string, string) { a.setWindowTitle() })
}

func (a *app) setWindowTitle() {
	title := a.windowTitle()
	if title != a.shownTitle && a.win != nil {
		a.shownTitle = title
		a.win.SetTitle(title)
	}
}

// followPreview closes the Appearance page's theme preview once the page is
// left.
func (a *app) followPreview() {
	shown := func() bool { return a.settingsOpen && a.settingsPage == pageAppearance }
	reset := func(on bool) {
		if on {
			return
		}
		a.closePreview()
		a.setThemePreview(false, "", false)
		a.setThemePreview(true, "", false)
	}
	reset(shown())
	ui.Watch(func() bool {
		a.rev.Get()
		return shown()
	}, func(on, _ bool) { reset(on) })
}

// followFailure shows an action's error as a toast.
func (a *app) followFailure() {
	ui.Watch(func() string {
		a.rev.Get()
		return a.failure
	}, func(msg, _ string) {
		if msg == "" {
			return
		}
		ui.Current().Toast(msg)
		a.failure = ""
		// Let the watch see it handled, so the same error toasts again.
		a.changed()
	})
}

// titleBar names the shown session and holds the toolbar and, off macOS, the
// window controls. Its empty space drags the window.
func (a *app) titleBar(p *palette) {
	c := ui.Current()
	tb := ui.Untrack(func() ui.TitleBar { return c.TitleBar().Get() })
	right := max(float32(8), tb.Right+8)
	ui.Row().Style(style.Height(titleBarHeight), style.NoShrink(true), style.Align(style.Center)).DragWindow().Children(func() {
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Gap(8), style.Align(style.Center), style.Dynamic(func() style.Attr {
			a.rev.Get()
			left := float32(8)
			if runtime.GOOS == "darwin" && a.sidebarHidden {
				left = max(left, tb.Left+8)
			}
			return style.Padding(0, 0, 0, left)
		})).Children(func() {
			a.when(func() bool { return a.sidebarHidden }, a.sidebarToggle)
			a.when(func() bool { return a.settingsOpen }, func() {
				ui.Text(locales.Settings()).Style(style.FontSize(textSize(13)), style.FontWeight(600), style.TextColor(p.text), style.SingleLine(true)).Role(ui.RoleHeading)
			})
			a.when(func() bool { return a.selected != nil && !a.settingsOpen }, func() {
				ui.Text(live(a, func() string {
					if a.selected.kind == kindSetup {
						return a.selected.place.label()
					}
					return a.selected.title()
				})).Style(style.FontSize(textSize(13)), style.FontWeight(600), style.TextColor(p.text), style.SingleLine(true), style.Ellipsis("…")).Role(ui.RoleHeading)
				ui.Text(live(a, func() string { return a.sessionCaption(a.selected) })).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			})
		})
		a.when(func() bool { return a.selected != nil && a.selected.kind != kindSetup && !a.settingsOpen }, func() {
			ui.Row().Style(style.NoShrink(true), style.Height(28), style.Gap(8), style.Margin(0, right, 0, 0)).Children(func() {
				a.when(func() bool { return a.selected.kind == kindHerdr }, func() { a.viewSwitch(p) })
				a.pitchforkButton(p)
				a.changesButton(p)
				a.toolbar()
			})
		})
		if runtime.GOOS != "darwin" {
			a.windowControls(p)
		}
	})
}

// sessionCaption is the title bar's line under the session's name.
func (a *app) sessionCaption(s *session) string {
	if s.kind == kindSetup {
		return locales.SandboxCaption(providerName(s.setup.record.Provider))
	}
	if s.kind == kindHerdr {
		return a.herdrCaption(s)
	}
	return locales.SessionCaption(s.place.label(), a.kindName(s))
}

// tabBar holds the session's tabs.
func (a *app) tabBar(p *palette, s *session) {
	ui.Row().Style(style.Height(tabBarHeight), style.NoShrink(true), style.Padding(8, 0, 0, 8), style.Gap(2), style.Align(style.Start)).DragWindow().Children(func() {
		ui.For(live(a, func() []*tab { return slices.Clone(s.tabs) }), func(t *tab) int { return t.id }, func(t *tab) {
			a.tabView(p, s, t)
		})
		a.newTabButton(s)
	})
}

// tabView shows one tab. Its buttons stay as the app changes, and bindings
// update what they show: a button made anew between a press and its release
// loses the click.
func (a *app) tabView(p *palette, s *session, t *tab) {
	active := live(a, func() bool { return slices.Index(s.tabs, t) == s.active })
	inactive := func() bool { return !active() }
	title := live(a, func() string {
		title, _ := a.tabLabel(t.active())
		return title
	})
	tb := ui.ButtonBase().Key(t.id).Style(style.Width(tabWidth), style.MinWidth(96), style.Height(tabHeight), style.Padding(0, 10, 0, 14), style.Gap(8), style.Align(style.Center), style.Justify(style.Center), style.Radius(radiusMd, radiusMd, 0, 0), style.Hover(style.Background(p.hover)), style.When(active, style.Background(p.panel))).
		Label(title).AccessSelected(active).Role(ui.RoleTab)
	tb.OnClick(a.act(func() {
		if i := slices.Index(s.tabs, t); i >= 0 {
			a.selectTab(s, i)
		}
	}))
	tb.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 2 {
			a.update(func() { a.closeTab(s, t) })
		}
	})
	if canSplit(s.kind) {
		// A tab dropped on another becomes a pane of it.
		over := ui.NewSignal(false)
		tb.Style(style.When(over.Get, style.Background(p.hover.Mix(p.text, 0.08)))).
			DragFrom(func() any {
				if !mergeable(s, t) {
					return nil
				}
				return t
			}).
			OnDragOver(func(from *tab, in bool) { over.Set(in && from != t && mergeable(s, t)) }).
			OnDrop(func(from *tab, _ ui.Point) { a.act(func() { a.mergeTabs(s, t, from) })() })
	}
	tb.PopoverMenu(func(m *ui.Menu) {
		pn := t.active()
		m.Item(locales.Reconnect()).Disabled(pn.status == statusConnecting || pn.status == statusConnected).OnClick(func() {
			a.reconnect(pn)
		})
		if hasWorkspaces(s.kind) {
			m.Item(muteLabel(s.tabMuted(t))).OnClick(a.act(func() { a.toggleTabMute(s, t) }))
		}
		m.Item(locales.CloseTab()).OnClick(a.act(func() {
			a.closeTab(s, t)
		}))
	})
	tb.Children(func() {
		ui.Icon(live(a, func() *ui.SVG { return a.tabIcon(s, t.active()) })).Style(style.Width(12), style.Height(12), style.When(active, style.TextColor(p.text)), style.When(inactive, style.TextColor(p.textMuted)), style.NoShrink(true))
		label := func() ui.Element {
			return ui.Text(title).Style(style.Grow(1), style.MinWidth(0), style.SingleLine(true), style.Ellipsis("…"), style.FontSize(textSize(12)),
				style.When(active, style.FontWeight(600), style.TextColor(p.text)), style.When(inactive, style.FontWeight(500), style.TextColor(p.textMuted)))
		}
		a.when(func() bool {
			_, isPath := a.tabLabel(t.active())
			return isPath
		}, func() { label().TruncateStart() }, func() { label() })
		a.when(func() bool { return s.tabMuted(t) }, func() { mutedMark(p) })
		a.when(func() bool { return slices.ContainsFunc(t.panes, a.paneRunning) }, func() { stateDot(p.connected) })
		closeBtn := ui.ButtonBase().Key("close").Style(style.Width(18), style.Height(18), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Hover(style.Background(p.hover.Mix(p.text, 0.08)))).Label(locales.CloseTab())
		closeBtn.Children(func() {
			ui.Icon(lucide.X()).Style(style.Width(14), style.Height(14), style.TextColor(p.iconFaint))
		})
		closeBtn.OnClick(a.act(func() {
			a.closeTab(s, t)
		}))
	})
}

// tabLabel is what a tab shows: the program running in it, else the folder
// it is in, else its title. SSH panes don't say which program runs in them.
func (a *app) tabLabel(pn *pane) (label string, isPath bool) {
	if pn.edit != nil {
		return pn.edit.title(), false
	}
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
	if pn.edit != nil {
		return pn.edit.title()
	}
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

func statusColor(p *palette, s paneStatus) style.Color {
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

// toolbar is the split and files buttons and the menu of the shown tab's
// actions.
func (a *app) toolbar() {
	// The menu buttons stay outside the part remade on every change, which
	// would close their menus.
	a.when(func() bool {
		s := a.selected
		return s != nil && s.started && canSplit(s.kind) && s.activeTab() != nil && s.activeTab().panes[0].edit == nil
	}, func() {
		components.IconButton(lucide.Columns2(), locales.SplitPane(), components.IconButtonPlain).Key("split").PopoverMenuButton(a.splitMenu)
	})
	a.dynamic(func() {
		files := components.IconButton(lucide.FolderOpen(), locales.Files(), components.IconButtonPlain).Key("files").AccessSelected(a.filesOpen)
		if a.filesOpen {
			files.Style(style.Background(style.Palette.SurfaceHover))
		}
		files.OnClick(a.act(a.toggleFiles))
	})
	components.IconButton(lucide.Ellipsis(), locales.More(), components.IconButtonPlain).Key("more").PopoverMenuButton(a.tabMenu)
}

func (a *app) tabMenu(m *ui.Menu) {
	t := a.selected.activeTab()
	if t == nil {
		return
	}
	pn := t.active()
	if hasWorkspaces(a.selected.kind) {
		m.Item(locales.NewWorkspace()).OnClick(a.act(func() { a.newWorkspace(a.selected) }))
	}
	m.Item(locales.Find()).OnClick(a.act(a.startFind))
	m.Item(locales.Reconnect()).Disabled(pn.status == statusConnecting || pn.status == statusConnected).OnClick(a.act(func() {
		a.reconnect(pn)
	}))
}

// splitMenu offers both directions to split the shown tab, and once it is
// split, filling out the grid or closing the focused pane.
func (a *app) splitMenu(m *ui.Menu) {
	t := a.selected.activeTab()
	if t == nil {
		return
	}
	if len(t.panes) > 1 {
		if len(t.panes) < maxPanes {
			m.Item(locales.SplitGrid()).Subtitle(locales.SplitGridCaption()).Icon(splitGridIcon()).OnClick(a.act(a.splitGrid))
		}
		m.Item(locales.ClosePane()).OnClick(a.act(a.toggleSplit))
		return
	}
	m.Item(locales.SplitHorizontal()).Subtitle(locales.SplitHorizontalCaption()).Icon(splitHorizontalIcon()).OnClick(a.act(func() { a.splitTab(false) }))
	m.Item(locales.SplitVertical()).Subtitle(locales.SplitVerticalCaption()).Icon(splitVerticalIcon()).OnClick(a.act(func() { a.splitTab(true) }))
}

// windowControls are the minimize, maximize and close buttons the window
// draws itself on Linux and Windows.
func (a *app) windowControls(p *palette) {
	a.dynamic(func() {
		control := func(key string, icon *ui.SVG, label string, closeButton bool) ui.Element {
			b := ui.ButtonBase().Key(key).Style(style.Width(46), style.Height(32), style.Align(style.Center), style.Justify(style.Center), style.Pressed(style.Background(p.hover.Mix(p.text, 0.06)))).Label(label)
			iconColor := style.TextColor(p.text)
			switch {
			case closeButton:
				b.Style(style.Hover(style.Background(p.windowClose)))
				iconColor = style.TextColor(style.Hex("#FFFFFF"))
			default:
				b.Style(style.Hover(style.Background(p.hover)))
			}
			b.Children(func() {
				ui.Icon(icon).Style(style.Width(12), style.Height(12), iconColor)
			})
			return b
		}
		ui.Row().Style(style.NoShrink(true)).Children(func() {
			control("minimize", lucide.Minus(), locales.MinimizeWindow(), false).OnClick(func() {
				if a.win != nil {
					a.win.Minimize()
				}
			})
			maximized := a.win != nil && a.win.IsMaximized()
			icon, label := lucide.Square(), locales.MaximizeWindow()
			if maximized {
				icon, label = lucide.Copy(), locales.RestoreWindow()
			}
			control("maximize", icon, label, false).MaximizeButton().OnClick(func() {
				if a.win != nil {
					a.win.ToggleMaximize()
				}
			})
			control("close", lucide.X(), locales.CloseWindow(), true).OnClick(func() {
				if a.win != nil {
					a.win.Close()
				}
			})
		})
	})
}

// panel is the lighter surface inset into the chrome: the shown tab's
// terminals with the status bar, or the empty state.
func (a *app) panel(p *palette) {
	ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Margin(0, panelInset, panelInset, 0), style.Background(p.panel), style.Overflow(style.Clip), style.Radius(radiusMd)).Children(func() {
		a.when(func() bool { return a.selected == nil }, func() {
			a.emptyState(p)
		}, func() {
			a.when(func() bool { return a.selected.kind == kindSetup }, func() {
				keyed(a, func() *session { return a.selected }, func(s *session) {
					if s != nil && s.setup != nil {
						a.setupView(p, s)
					}
				})
			}, func() {
				a.sessionPanel(p)
				a.sandboxCard(p)
			})
		})
	})
}

// sessionPanel is the shown session's terminals with the status bar, or what it
// waits for.
func (a *app) sessionPanel(p *palette) {
	a.when(func() bool { return a.selected.activeTab() == nil }, func() {
		a.dynamic(func() {
			if isMux(a.selected.kind) {
				a.muxEmpty(p, a.selected)
			} else {
				a.herdrEmpty(p, a.selected)
			}
		})
	}, func() {
		a.when(func() bool { return a.finding.Get() }, a.findBar)
		ui.Row().Style(style.Grow(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
			a.panes(p)
			a.when(func() bool { return a.filesOpen }, func() { a.filesView(p) }, func() {
				a.when(func() bool { return a.gitOpen }, func() { a.gitView(p) })
			})
		})
		a.statusBar(p)
	})
}

func (a *app) emptyState(p *palette) {
	ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(12)).Children(func() {
		ui.Text(locales.NoSessionOpen()).Style(style.FontWeight(600), style.TextColor(p.text))
		primaryButton("empty-new-session", locales.NewSession(), lucide.Plus()).OnClick(a.act(a.openNewSession))
	})
}

// panes shows the shown tab's terminals: one, or up to four split.
func (a *app) panes(p *palette) {
	ui.DynamicOn(func() string {
		a.rev.Get()
		t := a.selected.activeTab()
		if t == nil {
			return ""
		}
		ids := make([]int, len(t.panes))
		for i, pn := range t.panes {
			ids[i] = pn.id
		}
		return fmt.Sprint(t.id, t.vertical, t.lead, ids)
	}, func(key string) {
		t := a.selected.activeTab()
		if t == nil || key == "" {
			return
		}
		if t.panes[0].edit != nil {
			a.editorPanel(p, t.panes[0])
			return
		}
		if len(t.panes) == 1 {
			a.paneBox(p, t, t.panes[0], true)
			return
		}
		if s := t.panes[0].session; s.kind == kindHerdrCore {
			if splitPercent(t) != t.docSplit || crossPercent(t) != t.docCross {
				a.writeCoreSplit(s, t)
			}
			ui.Watch(func() [2]float32 { return [2]float32{t.split.Get(), t.cross.Get()} }, func(_, _ [2]float32) { a.writeCoreSplit(s, t) })
		}
		split, cross := ui.SplitPercent, ui.SplitVerticalPercent
		if t.vertical {
			split, cross = cross, split
		}
		rule := style.Rule{Width: 1, Color: p.border}
		// Both halves share cross, so their dividers stay in line.
		half := func(panes []*pane) func() {
			return func() {
				if len(panes) == 1 {
					a.paneBox(p, t, panes[0], false)
					return
				}
				cross(t.cross,
					func() { a.paneBox(p, t, panes[0], false) },
					func() { a.paneBox(p, t, panes[1], false) },
				).Reset(50).Style(style.Width(style.Fill), style.Height(style.Fill)).Dividers(rule)
			}
		}
		lead := firstHalf(t.lead, len(t.panes))
		split(t.split, half(t.panes[:lead]), half(t.panes[lead:])).Reset(50).Key(t.id).
			Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Dividers(rule)
	})
}

// paneBox shows one pane of a tab, with the inset around a lone terminal.
func (a *app) paneBox(p *palette, t *tab, pn *pane, inset bool) {
	el := ui.Column().Key(pn.id).Style(style.Width(style.Fill), style.Height(style.Fill)).OnPressInside(a.terminalPressed)
	if inset {
		el.Style(style.Padding(terminalInsetY, terminalInsetX), style.Background(a.shownTheme(p).Background))
		el.Children(func() { a.pane(p, t, pn) })
		return
	}
	// A split pane keeps its border's room, so focus moves nothing.
	focused := live(a, func() bool { return t.active() == pn })
	el.Style(style.Padding(4)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinHeight(0), style.Radius(radiusSm), style.Overflow(style.Clip), style.BorderWidth(1), style.BorderColor(style.Transparent),
			style.When(focused, style.BorderColor(p.iconFaint))).Children(func() { a.pane(p, t, pn) })
	})
}

// pane shows one terminal, or why it has none yet.
func (a *app) pane(p *palette, t *tab, pn *pane) {
	ui.DynamicOn(func() *terminal.Terminal {
		a.rev.Get()
		return pn.term
	}, func(term *terminal.Terminal) {
		if term == nil {
			a.paneWaiting(p, pn)
			return
		}
		view := terminal.View(term).Style(style.Width(style.Fill), style.Height(style.Fill))
		if pn.herdr != nil {
			forwardHerdrMouse(view, pn)
		}
		// The terminal's own focus handler draws its cursor, and an element
		// holds one handler: watch the focus rather than replace it.
		ui.Watch(view.Focused, func(on, _ bool) {
			if !on {
				return
			}
			if a.selected == nil || a.selected.activeTab() != t {
				return
			}
			if i := slices.Index(t.panes, pn); i >= 0 && t.focus != i {
				t.focus = i
				a.filesFollow(pn)
			}
			a.focusTerminal = false
			a.changed()
		})
		if slices.Index(t.panes, pn) == t.focus && !a.modalOpen() {
			view.AutoFocus()
		}
		ui.Watch(func() bool {
			a.rev.Get()
			return a.focusTerminal && !a.modalOpen() && a.selected != nil && a.selected.activeTab() == t && t.active() == pn
		}, func(on, _ bool) {
			if on {
				view.Focus()
				if view.Focused() {
					a.focusTerminal = false
				}
			}
		})
		a.when(func() bool { return pn.recon != nil }, func() { a.reconnectCard(p, pn) })
		a.when(func() bool { return pn.status == statusClosed }, func() {
			ui.Row().Style(style.Position(style.Absolute), style.Right(16), style.Bottom(16)).Children(func() {
				components.Button(locales.Reconnect(), components.ButtonSecondary).Key("reconnect").OnClick(a.act(func() { a.reconnect(pn) }))
			})
		})
	})
}

// paneWaiting is what a pane shows before its terminal exists: why it has
// none yet, and what to do about it.
func (a *app) paneWaiting(p *palette, pn *pane) {
	a.dynamic(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Center), style.Justify(style.Center), style.Gap(12), style.Padding(24)).Children(func() {
			if !pn.session.started {
				ui.Text(locales.ConnectToTitle(pn.session.place.label())).Style(style.FontWeight(600), style.TextColor(p.text))
				primaryButton("connect", locales.Connect(), nil).OnClick(a.act(func() {
					a.ensureStarted(pn.session)
				}))
				return
			}
			if pn.status == statusFailed {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(p.failed))
					ui.Text(locales.CouldNotConnect(pn.session.place.label())).Style(style.FontWeight(600), style.TextColor(p.text))
				})
				ui.Text(pn.failure).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
				components.Button(locales.Reconnect(), components.ButtonSecondary).Key("retry").OnClick(a.act(func() { a.reconnect(pn) }))
				return
			}
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(p.connecting))
				ui.Text(locales.ConnectingTo(paneAddress(pn))).Style(style.FontSize(textSize(12)), style.TextColor(p.textMuted))
			})
		})
	})
}

// reconnectCard dims the last frame of a pane that lost its connection and
// says why, and when it tries again.
func (a *app) reconnectCard(p *palette, pn *pane) {
	a.tickWhile(time.Second, func() bool { return pn.recon != nil })
	a.dynamic(func() {
		ui.Column().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Background(p.panel.Alpha(0.6)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Column().Style(style.Gap(12), style.Padding(20), style.Width(320), style.Background(p.raised), style.BorderWidth(1), style.BorderColor(p.border), style.Radius(radiusMd)).Children(func() {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(statusColor(p, pn.status)))
					ui.Text(locales.ReconnectingTo(pn.session.place.label())).Style(style.FontWeight(600), style.TextColor(p.text))
				})
				ui.Text(pn.failure).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
				switch {
				case pn.status == statusConnecting:
					ui.Text(locales.StatusConnecting()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
				case pn.recon.at.IsZero():
					ui.Text(locales.RetryWaits()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
				default:
					seconds := int(time.Until(pn.recon.at).Round(time.Second) / time.Second)
					ui.Text(locales.RetryIn(max(seconds, 0))).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
				}
				components.Button(locales.ReconnectNow(), components.ButtonSecondary).Key("reconnect-now").Disabled(pn.status == statusConnecting).OnClick(a.act(func() { a.reconnect(pn) }))
			})
		})
	})
}

// tickWhile wakes the view every d while cond holds: for a countdown or a
// status that changes with time.
func (a *app) tickWhile(d time.Duration, cond func() bool) {
	c := ui.Current()
	var tick func()
	tick = func() {
		c.After(d, func() {
			if !cond() {
				return
			}
			a.changed()
			tick()
		})
	}
	tick()
}

// paneAddress is where the pane's terminal runs: the remote's account, else
// the place.
func paneAddress(pn *pane) string {
	if r := pn.remote(); r != nil {
		return r.address()
	}
	return pn.session.place.label()
}

func (a *app) findBar() {
	ui.FindBar(a.finding, a.query, live(a, func() int { return a.matches }), a.match)
}

// statusBar shows the active pane's connection and terminal.
func (a *app) statusBar(p *palette) {
	a.dynamic(func() {
		pn := a.activePane()
		if pn == nil {
			return
		}
		if pn.edit != nil {
			a.editorStatusBar(p, pn)
			return
		}
		caption := func(text string) ui.Element {
			return ui.Text(text).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
		}
		where := a.shownDir(pn)
		pl := pn.session.place
		ui.Row().Style(style.Height(statusHeight), style.NoShrink(true), style.Padding(0, 14), style.BorderColor(p.border), style.Justify(style.SpaceBetween), style.Align(style.Center), style.Gap(12), style.BorderWidth(1, 0, 0, 0)).Children(func() {
			ui.Row().Style(style.Gap(12), style.Align(style.Center), style.MinWidth(0)).Children(func() {
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(statusColor(p, pn.status)))
					ui.Text(statusLabel(pn)).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.text), style.SingleLine(true), style.NoShrink(true))
				})
				caption(where).TruncateStart().Style(style.MinWidth(0))
				a.portsStatus(p, pl)
				if pn.prefixed {
					caption(locales.HerdrPrefixMode()).Style(style.NoShrink(true))
				}
				if pn.sending > 0 {
					caption(locales.Uploading()).Style(style.NoShrink(true))
				}
				if running, queued := a.queuedAgentOf(pn); queued {
					caption(locales.AgentQueued(running))
				}
				if pn.authLabel != "" {
					ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
						ui.Icon(lucide.KeyRound()).Style(style.Width(12), style.Height(12), style.TextColor(p.textMuted))
						caption(pn.authLabel)
					})
				}
			})
			ui.Row().Style(style.Gap(12), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				a.loadStatus(p, pl)
				if pn.client != nil && pn.status == statusConnected {
					caption(fmt.Sprintf("%d ms", pn.latency.Milliseconds()))
				}
				a.keysButton(p)
				caption("UTF-8")
				caption(termType)
				if pn.term != nil {
					cols, rows := pn.term.Size()
					caption(fmt.Sprintf("%d × %d", cols, rows))
				}
			})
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
