package main

import (
	"cmp"
	"mygo-terminal/locales"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
	"github.com/sahilm/fuzzy"
)

const (
	paletteWidth = 640
	paletteBody  = 318
	// paletteLift moves the panel up from the centre of the window, to sit
	// 112 from the top of an 800 high window.
	paletteLift      = 62
	paletteRowHeight = 44
	// paletteRecents is how many recent items the empty palette lists.
	paletteRecents = 6
)

// paletteKind is what a palette item is. Sections list them in the order
// the search shows: herdr panes, tabs, sessions, herdr projects, then places
// to open one at.
type paletteKind int

const (
	paletteHerdrPane paletteKind = iota
	paletteTab
	paletteSession
	paletteProject
	paletteOpen
)

// The palette's scope chips.
const (
	scopeAll = iota
	scopeSessions
	scopeTabs
	scopeConnections
	scopeHerdr
	scopeCount
)

func (k paletteKind) inScope(scope int) bool {
	switch scope {
	case scopeSessions:
		return k == paletteSession || k == paletteOpen
	case scopeTabs:
		return k == paletteTab
	case scopeConnections:
		return k == paletteOpen
	case scopeHerdr:
		return k == paletteHerdrPane || k == paletteProject
	}
	return true
}

// paletteItem is something the palette switches to.
type paletteItem struct {
	// id is stable across frames and keys the item in the recent list.
	id            string
	kind          paletteKind
	title, detail string
	place         place
	status        paneStatus
	// agent is the status of a herdr pane's agent; empty for other items.
	agent    agentStatus
	icon     *ui.SVG
	switchTo func()
}

// paletteRow is an item with the characters of its title the query matched.
type paletteRow struct {
	item    paletteItem
	matched []int
}

type paletteSection struct {
	title string
	// counted shows the number of rows beside the title.
	counted bool
	rows    []paletteRow
}

// commandState is the palette's state besides whether it is open.
type commandState struct {
	query  string
	scope  int
	cursor int
	// seen is the query and scope the cursor was last put on the first row for.
	seen struct {
		query string
		scope int
	}
	// moved is set when the keys moved the cursor, so its row scrolls into view.
	moved bool
	input ui.Element
	// recent holds the ids of the last items switched to, newest first.
	recent []string
}

// remember puts id first among the recent items.
func (s *commandState) remember(id string) {
	s.recent = append([]string{id}, slices.DeleteFunc(s.recent, func(r string) bool { return r == id })...)
	s.recent = s.recent[:min(len(s.recent), paletteRecents)]
}

func sessionItemID(s *session) string { return "session:" + strconv.Itoa(s.id) }
func tabItemID(t *tab) string         { return "tab:" + strconv.Itoa(t.id) }

// paletteItems are the things the palette can switch to: every session and
// every tab, the herdr projects of this computer and the remotes, and the shells and SSH of each
// place to open.
func (a *app) paletteItems() []paletteItem {
	var items []paletteItem
	for _, s := range a.sessions {
		folder := s.dir()
		if folder == "" {
			folder = homeFolder
		}
		items = append(items, paletteItem{
			id: sessionItemID(s), kind: paletteSession, title: s.title(),
			detail: locales.PaletteSessionDetail(a.kindName(s), folder),
			place:  s.place, status: s.status(), icon: a.sessionIcon(s),
			switchTo: func() { a.selectSession(s) },
		})
	}
	for _, pp := range a.projectPanes() {
		items = append(items, a.herdrPaneItem(pp))
	}
	for _, s := range a.sessions {
		if s.kind == kindHerdr || s.kind == kindHerdrCore { // their panes are listed above
			continue
		}
		for i, t := range s.tabs {
			pn := t.active()
			where := pn.dirNow()
			if where == "" {
				where = a.paneTitle(pn)
			}
			items = append(items, paletteItem{
				id: tabItemID(t), kind: paletteTab, title: a.paneTitle(pn),
				detail: locales.PaletteTabDetail(where, s.title()),
				place:  s.place, status: pn.status, icon: lucide.AppWindow(),
				switchTo: func() { a.selectSession(s); a.selectTab(s, i) },
			})
		}
	}
	var projectPlaces []place
	if strings.TrimSpace(a.prefs.Get().HerdrProjectsPath) != "" {
		projectPlaces = []place{{kind: placeLocal}}
	}
	for _, r := range a.remotes {
		if r.Herdr && r.ProjectsPath != "" {
			projectPlaces = append(projectPlaces, place{kind: placeRemote, remote: &r})
		}
	}
	for _, pl := range projectPlaces {
		for _, folder := range a.projects[pl.key()] {
			items = append(items, paletteItem{
				id: "project:" + pl.key() + ":" + folder, kind: paletteProject, title: path.Base(folder), detail: folder,
				place: pl, status: a.placeStatus(pl), icon: lucide.Folder(),
				switchTo: func() { a.openProject(pl, folder) },
			})
		}
	}
	places := []place{{kind: placeLocal}}
	for _, sh := range a.shells {
		if distro := sh.distro(); distro != "" && !a.hiddenShells[sh.key()] {
			places = append(places, place{kind: placeWSL, distro: distro})
		}
	}
	for _, r := range a.remotes {
		places = append(places, place{kind: placeRemote, remote: &r})
	}
	for _, pl := range places {
		for _, o := range a.kindOptions(pl) {
			if o.kind == kindHerdr {
				continue
			}
			items = append(items, paletteItem{
				id: "open:" + pl.key() + ":" + o.kind, kind: paletteOpen, title: o.action, detail: o.caption,
				place: pl, status: a.placeStatus(pl), icon: o.icon,
				switchTo: func() { a.openTabAt(pl, o.kind) },
			})
		}
	}
	return items
}

// openTabAt opens a new session for a shell of this computer or of WSL, in the
// place's default folder. For SSH and multiplexers it opens a tab in a session
// of kind at pl, the shown one first, or a new session when none is open.
func (a *app) openTabAt(pl place, kind string) {
	if pl.kind != placeRemote && !mirrored(kind) {
		a.openSession(pl, kind, a.defaultFolder(pl))
		return
	}
	runs := func(s *session) bool { return s.place.key() == pl.key() && s.kind == kind }
	s := a.selected
	if s == nil || !runs(s) {
		i := slices.IndexFunc(a.sessions, runs)
		if i < 0 {
			a.openSession(pl, kind, a.defaultFolder(pl))
			return
		}
		s = a.sessions[i]
	}
	a.selectSession(s)
	a.newTab(s)
}

// herdrPaneItem is the palette item of a pane in a herdr project.
func (a *app) herdrPaneItem(pp projectPane) paletteItem {
	s := pp.session
	title, icon, status := pp.title, lucide.SquareTerminal(), statusClosed
	var agent agentStatus
	if pp.agent != nil {
		icon, agent = lucide.Bot(), pp.agent.AgentStatus
		if pp.blocked() {
			status = statusConnecting
		} else if pp.agent.AgentStatus == agentWorking {
			status = statusConnected
		}
	}
	return paletteItem{
		id: "pane:" + s.place.key() + ":" + pp.pane.ID, kind: paletteHerdrPane, title: title,
		detail: locales.SessionCaption(pp.workspace.Label, s.place.label()),
		place:  s.place, status: status, agent: agent, icon: icon,
		switchTo: func() { a.showProjectPane(pp) },
	}
}

// paletteTitles lets fuzzy search the titles of items.
type paletteTitles []paletteItem

func (t paletteTitles) String(i int) string { return t[i].title }
func (t paletteTitles) Len() int            { return len(t) }

// paletteSections are the results: for an empty query the recent items and
// what can be opened, else the items in scope that match it, by kind.
func (a *app) paletteSections() []paletteSection {
	st := &a.command
	var items []paletteItem
	for _, it := range a.paletteItems() {
		if it.kind.inScope(st.scope) {
			items = append(items, it)
		}
	}
	query := strings.TrimSpace(st.query)
	if query == "" {
		var open []paletteRow
		var switchable []paletteItem
		for _, it := range items {
			if it.kind == paletteProject || it.kind == paletteOpen {
				open = append(open, paletteRow{item: it})
			} else {
				switchable = append(switchable, it)
			}
		}
		var sections []paletteSection
		if recent := recentRows(switchable, st.recent); len(recent) > 0 {
			sections = append(sections, paletteSection{title: locales.PaletteRecent(), rows: recent})
		}
		return append(sections, sectionsByKind(open)...)
	}
	var rows []paletteRow
	titled := map[string]bool{}
	for _, m := range fuzzy.FindFrom(query, paletteTitles(items)) {
		rows = append(rows, paletteRow{item: items[m.Index], matched: m.MatchedIndexes})
		titled[items[m.Index].id] = true
	}
	lower := strings.ToLower(query)
	for _, it := range items {
		if !titled[it.id] && strings.Contains(strings.ToLower(it.detail+" "+it.place.label()), lower) {
			rows = append(rows, paletteRow{item: it})
		}
	}
	return sectionsByKind(rows)
}

// sectionsByKind groups rows by the kind of their item, leaving out kinds
// without rows.
func sectionsByKind(rows []paletteRow) []paletteSection {
	var sections []paletteSection
	for _, g := range []struct {
		kind  paletteKind
		title string
	}{
		{paletteHerdrPane, locales.PaletteHerdrPanes()},
		{paletteTab, locales.PaletteTabs()},
		{paletteSession, locales.PaletteSessions()},
		{paletteProject, locales.PaletteProjects()},
		{paletteOpen, locales.PaletteOpen()},
	} {
		sec := paletteSection{title: g.title, counted: true}
		for _, r := range rows {
			if r.item.kind == g.kind {
				sec.rows = append(sec.rows, r)
			}
		}
		if len(sec.rows) > 0 {
			sections = append(sections, sec)
		}
	}
	return sections
}

// recentRows are the items last switched to that are still open, or the
// sessions when nothing was switched to yet. Agents needing the user come
// first, the rest keep their recency.
func recentRows(items []paletteItem, recent []string) []paletteRow {
	var rows []paletteRow
	for _, id := range recent {
		if i := slices.IndexFunc(items, func(it paletteItem) bool { return it.id == id }); i >= 0 {
			rows = append(rows, paletteRow{item: items[i]})
		}
	}
	if len(rows) == 0 {
		for _, it := range items {
			rows = append(rows, paletteRow{item: it})
		}
	}
	slices.SortStableFunc(rows, func(x, y paletteRow) int {
		return cmp.Compare(agentRank(x.item.agent), agentRank(y.item.agent))
	})
	return rows[:min(len(rows), paletteRecents)]
}

func flatRows(sections []paletteSection) []paletteRow {
	var rows []paletteRow
	for _, s := range sections {
		rows = append(rows, s.rows...)
	}
	return rows
}

func (a *app) openPalette() {
	a.paletteOpen = true
	a.loadProjects()
	a.changed()
}

// closePalette hides the palette and clears what was typed in it.
func (a *app) closePalette() {
	a.paletteOpen = false
	a.command.query, a.command.scope, a.command.cursor = "", scopeAll, 0
	a.changed()
}

// switchToItem makes the item the one shown and closes the palette.
func (a *app) switchToItem(it paletteItem) {
	a.closePalette()
	it.switchTo()
	a.changed()
}

func (a *app) paletteSheet(p *palette) {
	st := &a.command
	ui.Watch(func() bool {
		a.rev.Get()
		return a.paletteOpen
	}, func(on, _ bool) {
		if !on {
			a.closePalette()
		}
	})
	components.Dialog(a.openSignal(&a.paletteOpen), components.DialogOptions{Label: locales.Search()}, func(panel ui.Element) {
		panel.Material(solid{p.panel}).Style(style.Width(paletteWidth), style.Padding(0), style.Gap(0), style.BorderWidth(1), style.BorderColor(p.windowBorder), style.Radius(radiusMd), style.Overflow(style.Clip), style.Shadow(style.BoxShadow{}), style.Margin(0, 0, paletteLift, 0))
		// Tab is taken before the field is built so the chips show the new scope.
		ui.Shortcut(0, ui.KeyTab, a.act(func() {
			st.scope = (st.scope + 1) % scopeCount
		}))
		ui.Shortcut(ui.Shift, ui.KeyTab, a.act(func() {
			st.scope = (st.scope + scopeCount - 1) % scopeCount
		}))
		a.paletteHeader(p)
		ui.Shortcut(0, ui.KeyDown, a.act(func() {
			st.cursor++
			st.moved = true
		}))
		ui.Shortcut(0, ui.KeyUp, a.act(func() {
			st.cursor--
			st.moved = true
		}))
		ui.Shortcut(0, ui.KeyEnter, a.act(a.paletteEnter))
		a.dynamic(func() {
			now := struct {
				query string
				scope int
			}{st.query, st.scope}
			if now != st.seen {
				st.seen, st.cursor = now, 0
			}
			sections := a.paletteSections()
			if n := len(flatRows(sections)); n > 0 {
				st.cursor = ((min(st.cursor, n-1) % n) + n) % n
			}
			a.paletteBody(p, sections)
			a.paletteFooter(p)
			st.moved = false
		})
	})
}

// paletteEnter switches to the row under the cursor.
func (a *app) paletteEnter() {
	rows := flatRows(a.paletteSections())
	if len(rows) == 0 {
		return
	}
	a.switchToItem(rows[min(a.command.cursor, len(rows)-1)].item)
}

// paletteHeader is the search field and the scope chips.
func (a *app) paletteHeader(p *palette) {
	st := &a.command
	ui.Row().Key("header").Style(style.Height(56), style.NoShrink(true), style.Padding(0, 16), style.Gap(12), style.Align(style.Center), style.BorderColor(p.border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.Icon(lucide.Search()).Style(style.Width(18), style.Height(18), style.TextColor(p.text), style.NoShrink(true))
		in := components.TextBox(mirror(a, &st.query), components.TextBoxOptions{})
		in.Placeholder(locales.PaletteSearch()).Label(locales.PaletteSearch()).AutoFocus()
		in.Style(style.Grow(1), style.MinWidth(0), style.Background(style.Transparent), style.BorderWidth(0), style.FontSize(textSize(16)))
		in.Ref(&st.input)
		in.OnSubmit(a.act(a.paletteEnter))
		ui.Watch(func() bool {
			a.rev.Get()
			return a.paletteOpen
		}, func(on, _ bool) {
			if on {
				st.input.Focus()
			}
		})
		a.dynamic(func() {
			ui.Row().Style(style.Gap(6), style.NoShrink(true)).Children(func() {
				for i, label := range []string{locales.FilterAll(), locales.PaletteSessions(), locales.PaletteTabs(), locales.SettingsConnections(), locales.FilterHerdr()} {
					selected := i == st.scope
					chip := ui.ButtonBase().Key("scope:"+strconv.Itoa(i)).Style(style.Height(24), style.Padding(0, 8), style.Radius(radiusSm), style.Align(style.Center), style.Hover(style.Background(p.hover), style.BorderWidth(1), style.BorderColor(p.border))).
						Label(label).Role(ui.RoleRadio).Checked(selected)
					if selected {
						chip.Style(style.Background(p.raised))
					} else {
						chip.Style(style.BorderWidth(1), style.BorderColor(p.border))
					}
					chip.OnClick(a.act(func() {
						st.scope = i
						st.input.Focus()
					}))
					chip.Children(func() {
						color := p.textMuted
						if selected {
							color = p.text
						}
						ui.Text(label).Style(style.FontSize(textSize(11)), style.TextColor(color), style.SingleLine(true))
					})
				}
			})
		})
	})
}

func (a *app) paletteBody(p *palette, sections []paletteSection) {
	st := &a.command
	index := 0
	ui.ScrollView().Key("palette").TrackScroll(a.scrollFor("palette")).Style(style.Height(paletteBody), style.NoShrink(true)).Scrollbars(false).Children(func() {
		ui.Column().Style(style.Padding(0, 8, 8, 8)).Children(func() {
			if len(flatRows(sections)) == 0 {
				ui.Text(locales.PaletteNoResults()).Style(style.FontSize(textSize(13)), style.TextColor(p.textMuted), style.Padding(16, 12))
				return
			}
			for _, sec := range sections {
				ui.Row().Key("section:"+sec.title).Style(style.Height(32), style.Padding(0, 12, 0, 12), style.Align(style.End)).Children(func() {
					ui.Text(sec.title).Style(style.FontSize(textSize(11)), style.TextColor(p.textSubtle), style.SingleLine(true))
					if sec.counted {
						ui.Spacer()
						ui.Text(strconv.Itoa(len(sec.rows))).Style(style.FontSize(textSize(11)), style.TextColor(p.textSubtle), style.SingleLine(true))
					}
				})
				for _, r := range sec.rows {
					a.paletteRow(p, r, index == st.cursor)
					index++
				}
			}
		})
	})
}

func (a *app) paletteRow(p *palette, r paletteRow, current bool) {
	it := r.item
	row := ui.ButtonBase().Key(it.id).Style(style.Height(paletteRowHeight), style.NoShrink(true), style.Padding(0, 12), style.Gap(12), style.Align(style.Center), style.Radius(radiusSm), style.Hover(style.Background(p.hover))).
		Label(it.title).AccessSelected(current)
	if current {
		row.Style(style.Background(p.raised))
	}
	if current && a.command.moved {
		row.ScrollIntoView(ui.ScrollIntoViewOptions{})
	}
	row.OnClick(a.act(func() {
		a.switchToItem(it)
	}))
	row.Children(func() {
		ui.Row().Style(style.Width(28), style.Height(28), style.NoShrink(true), style.Radius(radiusSm), style.Background(p.raised), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Icon(it.icon).Style(style.Width(14), style.Height(14), style.TextColor(p.text))
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			paletteTitle(p, r)
			ui.Text(it.detail).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.Ellipsis("…"))
		})
		ui.Text(it.place.label()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.NoShrink(true))
		if rem := it.place.remote; rem != nil && rem.Label != "" {
			labelChip(p, rem.Label)
		}
		stateDot(statusColor(p, it.status))
		if current {
			ui.Text(locales.PaletteSwitch()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.NoShrink(true))
			keyCap(p, "↵")
		}
	})
}

// paletteTitle writes a row's title with the characters the query matched in
// bold and the rest muted.
func paletteTitle(p *palette, r paletteRow) {
	if len(r.matched) == 0 {
		ui.Text(r.item.title).Style(style.FontSize(textSize(13)), style.TextColor(p.text), style.SingleLine(true), style.Ellipsis("…"))
		return
	}
	var spans []ui.Span
	var buf []rune
	flush := func(bold bool) {
		if len(buf) == 0 {
			return
		}
		color, weight := p.textMuted, 400
		if bold {
			color, weight = p.text, 600
		}
		spans = append(spans, ui.Span{Text: string(buf), Style: style.Of(style.TextColor(color), style.FontWeight(style.Weight(weight)))})
		buf = nil
	}
	prev := false
	for i, ch := range []rune(r.item.title) {
		bold := slices.Contains(r.matched, i)
		if bold != prev {
			flush(prev)
			prev = bold
		}
		buf = append(buf, ch)
	}
	flush(prev)
	ui.Spans(spans).Style(style.FontSize(textSize(13)), style.SingleLine(true), style.Ellipsis("…"))
}

func (a *app) paletteFooter(p *palette) {
	hint := func(s string) {
		ui.Text(s).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
	}
	ui.Row().Key("footer").Style(style.Height(32), style.NoShrink(true), style.Padding(0, 12), style.Gap(12), style.Align(style.Center), style.BorderColor(p.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Row().Style(style.Gap(4), style.Align(style.Center)).Children(func() {
			keyCap(p, "↑")
			keyCap(p, "↓")
			hint(locales.PaletteNavigate())
		})
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			keyCap(p, "Tab")
			hint(locales.PaletteChangeScope())
		})
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			keyCap(p, "Esc")
			hint(locales.Close())
		})
		ui.Spacer()
		hint(locales.PaletteOpenAnywhere())
		ui.Row().Style(style.Gap(4)).Children(func() {
			keyCap(p, "⇧")
			keyCap(p, "⇧")
		})
	})
}
