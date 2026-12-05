package main

import (
	"context"
	"mygo-terminal/locales"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/ui"
)

const (
	// shellDetailMax is how many characters of a shell's command line fit
	// before its middle is cut.
	shellDetailMax = 44
	rowTile        = 32
	labelColumn    = 110
	herdrColumn    = 56
	actionsColumn  = 64
)

// remoteLabels are the presets of a remote's environment label, "" being none.
var remoteLabels = []string{"", "dev", "staging", labelProd}

func (a *app) connectionsPage(c *ui.Context, p *palette) {
	here := place{kind: placeLocal}.label()
	settingsSection(c, p, locales.LocalShells(), locales.LocalShellsCaption(here), func() {
		ui.Row(c).Gap(8).Shrink(0).Children(func() {
			if raisedButton(c, p, "add-shell", nil, locales.AddShell()).Clicked() {
				go a.chooseShell()
			}
			if raisedButton(c, p, "rescan", nil, locales.Rescan()).Disabled(a.scanning).Clicked() {
				a.rescanShells()
			}
		})
	}, func() {
		rows := make([]func(), len(a.shells))
		for i, sh := range a.shells {
			rows[i] = func() { a.shellRow(c, p, sh) }
		}
		settingsCard(c, p, rows...)
	})
	caption := locales.NoRemotes()
	if len(a.remotes) > 0 {
		caption = locales.RemotesSaved(len(a.remotes))
	}
	settingsSection(c, p, locales.PlacesRemotes(), caption, func() {
		if primaryButton(c, "add-remote", locales.AddRemote(), nil).Clicked() {
			a.openAddRemote()
		}
	}, func() {
		if len(a.remotes) == 0 {
			return
		}
		a.remoteTable(c, p)
	})
}

// rescanShells looks for shells again; finding them can start processes, so
// it runs off the main thread.
func (a *app) rescanShells() {
	a.scanning = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), storeTimeout)
		defer cancel()
		custom, err := a.store.customShells(ctx)
		shells := withCustomShells(detectShells(), custom)
		a.update(func() {
			a.shells, a.scanning = shells, false
			a.report(err)
		})
	}()
}

// chooseShell asks for a shell program; it blocks, so it runs off the main
// thread.
func (a *app) chooseShell() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: locales.AddShellTitle(), ShowHiddenFiles: true})
	a.update(func() {
		if err != nil {
			a.report(err)
			return
		}
		if len(paths) > 0 {
			a.addCustomShell(paths[0])
		}
	})
}

// addCustomShell saves the program at path as a local shell.
func (a *app) addCustomShell(path string) {
	a.background(func(ctx context.Context) error {
		if err := checkShellProgram(path); err != nil {
			return err
		}
		return a.store.addCustomShell(ctx, path)
	}, func(err error) {
		if err != nil {
			a.report(err)
			return
		}
		a.shells = withCustomShells(a.shells, []string{path})
	})
}

// removeCustomShell forgets a shell the user added. Sessions already open keep
// running.
func (a *app) removeCustomShell(path string) {
	a.background(func(ctx context.Context) error { return a.store.removeCustomShell(ctx, path) }, func(err error) {
		if err != nil {
			a.report(err)
			return
		}
		a.shells = slices.DeleteFunc(a.shells, func(s localShell) bool { return s.Custom && s.Path == path })
		delete(a.hiddenShells, path)
	})
}

// setShellHidden saves whether the shell stays out of new sessions. Sessions
// already open keep running.
func (a *app) setShellHidden(key string, hidden bool) {
	a.background(func(ctx context.Context) error { return a.store.setShellHidden(ctx, key, hidden) }, func(err error) {
		if err != nil {
			a.report(err)
			return
		}
		if !hidden {
			delete(a.hiddenShells, key)
			return
		}
		if a.hiddenShells == nil {
			a.hiddenShells = map[string]bool{}
		}
		a.hiddenShells[key] = true
	})
}

func (a *app) shellRow(c *ui.Context, p *palette, sh localShell) {
	hidden := a.hiddenShells[sh.key()]
	title, detail := p.text, p.textMuted
	if hidden {
		title, detail = p.textMuted, p.textSubtle
	}
	state := locales.ShellShown()
	if hidden {
		state = locales.ShellHidden()
	}
	ui.Row(c.Key(sh.key())).Padding(8, 12).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
		iconTile(c, p, shellIcon(&sh), title)
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, sh.Name).FontSize(textSize(c, 13)).FontWeight(500).TextColor(title).SingleLine().Ellipsis("…").MinWidth(0)
				if sh.Default {
					ui.Row(c).Height(16).Padding(0, 6).Radius(radiusXs).Border(1, p.border).AlignItems(ui.Center).Shrink(0).Children(func() {
						ui.Text(c, locales.DefaultChip()).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
					})
				}
			})
			ui.Text(c, middleTruncate(sh.detail(), shellDetailMax)).FontSize(textSize(c, 11)).TextColor(detail).SingleLine().Ellipsis("…")
		})
		ui.Text(c, state).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine().Shrink(0)
		shown := !hidden
		settingsSwitch(c, p, &shown, locales.ShowShell(sh.Name))
		if shown == hidden {
			a.setShellHidden(sh.key(), !shown)
		}
		if sh.Custom && components.IconButton(c.Key("remove-shell"), lucide.Trash(), locales.RemoveShell(sh.Name), components.IconButtonPlain).Size(28, 28).Clicked() {
			a.removeCustomShell(sh.Path)
		}
	})
}

// iconTile is the rounded square that holds a row's icon.
func iconTile(c *ui.Context, p *palette, icon *ui.SVG, color ui.Color) {
	ui.Row(c).Size(rowTile, rowTile).Shrink(0).Center().Radius(radiusSm).Background(p.raised).Children(func() {
		ui.Icon(c, icon).Size(16, 16).TextColor(color)
	})
}

// middleTruncate shortens s to limit characters, cutting from its middle so
// that a path keeps both ends.
func middleTruncate(s string, limit int) string {
	n := utf8.RuneCountInString(s)
	if n <= limit {
		return s
	}
	r := []rune(s)
	head := (limit - 1) / 2
	return string(r[:head]) + "…" + string(r[n-(limit-1-head):])
}

func (a *app) remoteTable(c *ui.Context, p *palette) {
	ui.Column(c.Key("remotes")).Gap(6).Children(func() {
		header := func(text string) {
			ui.Text(c, text).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
		}
		ui.Row(c).Padding(0, 12).Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Row(c).Grow(1).MinWidth(0).PaddingLeft(rowTile + 12).Children(func() { header(locales.FieldHost()) })
			ui.Row(c).Width(labelColumn).Shrink(0).Children(func() { header(locales.FieldLabel()) })
			ui.Row(c).Width(herdrColumn).Shrink(0).Children(func() { header(kindHerdr) })
			ui.Box(c).Width(actionsColumn).Shrink(0)
		})
		rows := make([]func(), len(a.remotes))
		for i, r := range a.remotes {
			rows[i] = func() { a.remoteRow(c, p, r) }
		}
		settingsCard(c, p, rows...)
	})
}

func (a *app) remoteRow(c *ui.Context, p *palette, r remote) {
	ui.Row(c.Key(r.ID)).Padding(8, 12).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
		iconTile(c, p, lucide.Server(), p.text)
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, r.Name).FontSize(textSize(c, 13)).FontWeight(500).TextColor(p.text).SingleLine().Ellipsis("…")
			ui.Text(c, r.address()).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine().Ellipsis("…")
		})
		ui.Row(c).Width(labelColumn).Shrink(0).Children(func() {
			if r.Label == "" {
				ui.Text(c, locales.LabelNone()).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
				return
			}
			labelChip(c, p, r.Label)
		})
		ui.Row(c).Width(herdrColumn).Shrink(0).Children(func() {
			on := r.Herdr
			settingsSwitch(c, p, &on, locales.HerdrOn(r.Name))
			if on != r.Herdr {
				a.setRemoteHerdr(r.ID, on)
			}
		})
		ui.Row(c).Width(actionsColumn).Shrink(0).Gap(4).Children(func() {
			if components.IconButton(c.Key("edit"), lucide.Pencil(), locales.EditRemoteName(r.Name), components.IconButtonPlain).Size(28, 28).Clicked() {
				a.openEditRemote(r)
			}
			if components.IconButton(c.Key("remove"), lucide.Trash(), locales.RemoveRemote(r.Name), components.IconButtonPlain).Size(28, 28).Clicked() {
				a.removing, a.removeOpen = r, true
			}
		})
	})
}

// putRemote adds r to the remotes or replaces the one with its id, and
// refreshes the copy that open sessions keep.
func (a *app) putRemote(r remote) {
	if i := slices.IndexFunc(a.remotes, func(o remote) bool { return o.ID == r.ID }); i >= 0 {
		a.remotes[i] = r
	} else {
		a.remotes = append(a.remotes, r)
	}
	slices.SortFunc(a.remotes, func(x, y remote) int { return strings.Compare(strings.ToLower(x.Name), strings.ToLower(y.Name)) })
	for _, s := range a.sessions {
		if s.place.remote != nil && s.place.remote.ID == r.ID {
			cp := r
			s.place.remote = &cp
		}
	}
}

func (a *app) setRemoteHerdr(id int64, on bool) {
	a.background(func(ctx context.Context) error { return a.store.setRemoteHerdr(ctx, id, on) }, func(err error) {
		if err != nil {
			a.report(err)
			return
		}
		if i := slices.IndexFunc(a.remotes, func(o remote) bool { return o.ID == id }); i >= 0 {
			r := a.remotes[i]
			r.Herdr = on
			a.putRemote(r)
		}
	})
}
