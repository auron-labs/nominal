package main

import "slices"

// A tab's panes form two halves, side by side, or top and bottom when the tab
// is vertical, each of one or two panes across them: four panes make a two by
// two grid. lead is the number of panes in the first half, which come first.
const maxPanes = 4

// firstHalf is lead kept to what n panes, two or more, allow: 0 is the fewest.
func firstHalf(lead, n int) int { return min(max(lead, 1, n-2), 2, n-1) }

// joinGrid adds v to the first half with room for it.
func joinGrid[T any](panes []T, lead int, v T) ([]T, int) {
	if len(panes) > 1 {
		if lead = firstHalf(lead, len(panes)); lead < 2 {
			return slices.Insert(panes, lead, v), lead + 1
		}
	}
	return append(panes, v), lead
}

// leaveGrid is the lead of n panes once the one at i is gone: its neighbour in
// the half takes its room.
func leaveGrid(lead, n, i int) int {
	lead = firstHalf(lead, n)
	if i < lead {
		lead--
	}
	return lead
}

// gridNeighbours are the panes of a split tab that are alone in their half,
// first half first: each gets a pane beside it to fill the grid.
func (t *tab) gridNeighbours() []*pane {
	lead := firstHalf(t.lead, len(t.panes))
	var alone []*pane
	if lead == 1 {
		alone = append(alone, t.panes[0])
	}
	if len(t.panes)-lead == 1 {
		alone = append(alone, t.panes[lead])
	}
	return alone
}

// splitGrid fills the shown split tab out to a two by two grid, each new
// terminal in the folder of the one it is put beside.
func (a *app) splitGrid() {
	s := a.selected
	if s == nil || !s.started || !canSplit(s.kind) {
		return
	}
	t := s.activeTab()
	if t == nil || len(t.panes) < 2 || len(t.panes) >= maxPanes {
		return
	}
	if s.kind == kindHerdrCore {
		a.gridMuxTab(s, t)
		return
	}
	var added []*pane
	for _, neighbour := range t.gridNeighbours() {
		p := a.newPane(s, neighbour.startDir())
		t.panes, t.lead = joinGrid(t.panes, t.lead, p)
		a.start(p)
		added = append(added, p)
	}
	t.focus, a.focusTerminal = slices.Index(t.panes, added[0]), true
	a.saveSessions()
	a.changed()
}
