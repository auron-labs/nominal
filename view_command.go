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
	scopeHerdr
	scopeCount
)

func (k paletteKind) inScope(scope int) bool {
	switch scope {
	case scopeSessions:
		return k == paletteSession || k == paletteOpen
	case scopeTabs:
		return k == paletteTab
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
	input ui.Handle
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
		folder := s.folder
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

// openTabAt opens a tab in a session of kind at pl, the shown one first, or a
// new session in the place's default folder when none is open.
func (a *app) openTabAt(pl place, kind string) {
	runs := func(s *session) bool {
		if s.place.key() != pl.key() {
			return false
		}
		if s.kind == kindSSH || kind == kindSSH || mirrored(s.kind) || mirrored(kind) {
			return s.kind == kind
		}
		return a.shellFor(s.kind).key() == kind // "" is the default shell
	}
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
}

// closePalette hides the palette and clears what was typed in it.
func (a *app) closePalette() {
	a.paletteOpen = false
	a.command.query, a.command.scope, a.command.cursor = "", scopeAll, 0
}

// switchToItem makes the item the one shown and closes the palette.
func (a *app) switchToItem(it paletteItem) {
	a.closePalette()
	it.switchTo()
}

func (a *app) paletteSheet(c *ui.Context, p *palette) {
	st := &a.command
	scrim(c, a.paletteOpen)
	components.Dialog(c, &a.paletteOpen, components.DialogOptions{Label: locales.Search()}, func(panel ui.Element) {
		panel.Material(solid{p.panel}).Border(1, p.windowBorder).Radius(radiusMd).Width(paletteWidth).Padding(0).Gap(0).Clip().NoShadow().Margin(0, 0, paletteLift, 0)
		// Tab is taken before the field is built so the chips show the new scope.
		if c.Shortcut(0, ui.KeyTab) {
			st.scope = (st.scope + 1) % scopeCount
		}
		if c.Shortcut(ui.Shift, ui.KeyTab) {
			st.scope = (st.scope + scopeCount - 1) % scopeCount
		}
		submitted := a.paletteHeader(c, p)
		if now := (struct {
			query string
			scope int
		}{st.query, st.scope}); now != st.seen {
			st.seen, st.cursor = now, 0
		}
		sections := a.paletteSections()
		rows := flatRows(sections)
		st.moved = false
		if n := len(rows); n > 0 {
			step := 0
			if c.Shortcut(0, ui.KeyDown) {
				step = 1
			}
			if c.Shortcut(0, ui.KeyUp) {
				step = n - 1
			}
			st.cursor = (min(st.cursor, n-1) + step) % n
			st.moved = step != 0
			if submitted || c.Shortcut(0, ui.KeyEnter) {
				a.switchToItem(rows[st.cursor].item)
				return
			}
		}
		a.paletteBody(c, p, sections)
		a.paletteFooter(c, p)
	})
	if !a.paletteOpen {
		a.closePalette()
	}
}

// paletteHeader is the search field and the scope chips. It reports Enter in
// the field.
func (a *app) paletteHeader(c *ui.Context, p *palette) (submitted bool) {
	st := &a.command
	ui.Row(c.Key("header")).Height(56).Shrink(0).Padding(0, 16).Gap(12).AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(p.border).Children(func() {
		ui.Icon(c, lucide.Search()).Size(18, 18).TextColor(p.text).Shrink(0)
		in := components.TextBox(c, &st.query, components.TextBoxOptions{}).Grow(1).MinWidth(0).Background(ui.Transparent).BorderWidth(0).
			FontSize(textSize(c, 16)).Placeholder(locales.PaletteSearch()).Label(locales.PaletteSearch()).AutoFocus().Bind(&st.input)
		submitted = in.Submitted()
		ui.Row(c).Gap(6).Shrink(0).Children(func() {
			for i, label := range []string{locales.FilterAll(), locales.PaletteSessions(), locales.PaletteTabs(), locales.FilterHerdr()} {
				selected := i == st.scope
				chip := ui.ButtonBase(c.Key("scope:"+strconv.Itoa(i))).Height(24).Padding(0, 8).Radius(radiusSm).AlignItems(ui.Center).
					Label(label).Role(ui.RoleRadio).Checked(selected)
				switch {
				case selected:
					chip.Background(p.raised)
				case chip.Hovered():
					chip.Background(p.hover).Border(1, p.border)
				default:
					chip.Border(1, p.border)
				}
				if chip.Clicked() {
					st.scope = i
					st.input.Focus()
				}
				chip.Children(func() {
					color := p.textMuted
					if selected {
						color = p.text
					}
					ui.Text(c, label).FontSize(textSize(c, 11)).TextColor(color).SingleLine()
				})
			}
		})
	})
	return submitted
}

func (a *app) paletteBody(c *ui.Context, p *palette, sections []paletteSection) {
	st := &a.command
	index := 0
	ui.Scroll(c).Height(paletteBody).Shrink(0).Scrollbars(false).Children(func() {
		ui.Column(c).Padding(0, 8, 8, 8).Children(func() {
			if len(flatRows(sections)) == 0 {
				ui.Text(c, locales.PaletteNoResults()).FontSize(textSize(c, 13)).TextColor(p.textMuted).Padding(16, 12)
				return
			}
			for _, sec := range sections {
				ui.Row(c.Key("section:"+sec.title)).Height(32).Padding(0, 12, 0, 12).AlignItems(ui.End).Children(func() {
					ui.Text(c, sec.title).FontSize(textSize(c, 11)).TextColor(p.textSubtle).SingleLine()
					if sec.counted {
						ui.Spacer(c)
						ui.Text(c, strconv.Itoa(len(sec.rows))).FontSize(textSize(c, 11)).TextColor(p.textSubtle).SingleLine()
					}
				})
				for _, r := range sec.rows {
					a.paletteRow(c, p, r, index == st.cursor)
					index++
				}
			}
		})
	})
}

func (a *app) paletteRow(c *ui.Context, p *palette, r paletteRow, current bool) {
	it := r.item
	row := ui.ButtonBase(c.Key(it.id)).Height(paletteRowHeight).Shrink(0).Padding(0, 12).Gap(12).AlignItems(ui.Center).Radius(radiusSm).
		Label(it.title).AccessSelected(current)
	switch {
	case current:
		row.Background(p.raised)
	case row.Hovered():
		row.Background(p.hover)
	}
	if current && a.command.moved {
		row.ScrollIntoView()
	}
	if row.Clicked() {
		a.switchToItem(it)
	}
	row.Children(func() {
		ui.Row(c).Size(28, 28).Shrink(0).Radius(radiusSm).Background(p.raised).Center().Children(func() {
			ui.Icon(c, it.icon).Size(14, 14).TextColor(p.text)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			paletteTitle(c, p, r)
			ui.Text(c, it.detail).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine().Ellipsis("…")
		})
		ui.Text(c, it.place.label()).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine().Shrink(0)
		if rem := it.place.remote; rem != nil && rem.Label != "" {
			labelChip(c, p, rem.Label)
		}
		stateDot(c, statusColor(p, it.status))
		if current {
			ui.Text(c, locales.PaletteSwitch()).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine().Shrink(0)
			keyCap(c, p, "↵")
		}
	})
}

// paletteTitle writes a row's title with the characters the query matched in
// bold and the rest muted.
func paletteTitle(c *ui.Context, p *palette, r paletteRow) {
	if len(r.matched) == 0 {
		ui.Text(c, r.item.title).FontSize(textSize(c, 13)).TextColor(p.text).SingleLine().Ellipsis("…")
		return
	}
	var spans []ui.Span
	for i, ch := range []rune(r.item.title) {
		bold := slices.Contains(r.matched, i)
		if n := len(spans); n > 0 && (spans[n-1].Weight == 600) == bold {
			spans[n-1].Text += string(ch)
			continue
		}
		span := ui.Span{Text: string(ch), Color: p.textMuted, Weight: 400}
		if bold {
			span.Color, span.Weight = p.text, 600
		}
		spans = append(spans, span)
	}
	ui.RichText(c, spans...).FontSize(textSize(c, 13)).SingleLine().Ellipsis("…")
}

func (a *app) paletteFooter(c *ui.Context, p *palette) {
	hint := func(s string) { ui.Text(c, s).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine() }
	ui.Row(c.Key("footer")).Height(32).Shrink(0).Padding(0, 12).Gap(12).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.border).Children(func() {
		ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
			keyCap(c, p, "↑")
			keyCap(c, p, "↓")
			hint(locales.PaletteNavigate())
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			keyCap(c, p, "Tab")
			hint(locales.PaletteChangeScope())
		})
		ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
			keyCap(c, p, "Esc")
			hint(locales.Close())
		})
		ui.Spacer(c)
		hint(locales.PaletteOpenAnywhere())
		ui.Row(c).Gap(4).Children(func() {
			keyCap(c, p, "⇧")
			keyCap(c, p, "⇧")
		})
	})
}
