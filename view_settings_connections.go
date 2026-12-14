package main

import (
	"context"
	"nominal/locales"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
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

func (a *app) connectionsPage(p *palette) {
	a.dynamic(func() {
		here := place{kind: placeLocal}.label()
		settingsSection(p, locales.LocalShells(), locales.LocalShellsCaption(here), func() {
			ui.Row().Style(style.Gap(8), style.NoShrink(true)).Children(func() {
				raisedButton(p, "add-shell", nil, locales.AddShell()).OnClick(func() {
					go a.chooseShell()
				})
				raisedButton(p, "rescan", nil, locales.Rescan()).Disabled(a.scanning).OnClick(a.act(a.rescanShells))
			})
		}, func() {
			rows := make([]func(), len(a.shells))
			for i, sh := range a.shells {
				rows[i] = func() { a.shellRow(p, sh) }
			}
			settingsCard(p, rows...)
		})
		caption := locales.NoRemotes()
		if len(a.remotes) > 0 {
			caption = locales.RemotesSaved(len(a.remotes))
		}
		settingsSection(p, locales.PlacesRemotes(), caption, func() {
			ui.Row().Style(style.Gap(8), style.NoShrink(true)).Children(func() {
				a.importButton()
				primaryButton("add-remote", locales.AddRemote(), nil).OnClick(a.act(a.openAddRemote))
			})
		}, func() {
			if len(a.remotes) == 0 {
				return
			}
			a.remoteTable(p)
		})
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
	a.background("add shell", func(ctx context.Context) error {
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
	a.background("remove shell", func(ctx context.Context) error { return a.store.removeCustomShell(ctx, path) }, func(err error) {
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
	a.background("hide shell", func(ctx context.Context) error { return a.store.setShellHidden(ctx, key, hidden) }, func(err error) {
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

func (a *app) shellRow(p *palette, sh localShell) {
	hidden := a.hiddenShells[sh.key()]
	title, detail := p.text, p.textMuted
	if hidden {
		title, detail = p.textMuted, p.textSubtle
	}
	state := locales.ShellShown()
	if hidden {
		state = locales.ShellHidden()
	}
	ui.Row().Key(sh.key()).Style(style.Padding(8, 12), style.Gap(12), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		iconTile(p, shellIcon(&sh), title)
		ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(sh.Name).Style(style.FontSize(textSize(13)), style.FontWeight(500), style.TextColor(title), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
				if sh.Default {
					ui.Row().Style(style.Height(16), style.Padding(0, 6), style.Radius(radiusXs), style.BorderWidth(1), style.BorderColor(p.border), style.Align(style.Center), style.NoShrink(true)).Children(func() {
						ui.Text(locales.DefaultChip()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
					})
				}
			})
			ui.Text(middleTruncate(sh.detail(), shellDetailMax)).Style(style.FontSize(textSize(11)), style.TextColor(detail), style.SingleLine(true), style.Ellipsis("…"))
		})
		ui.Text(state).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.NoShrink(true))
		shown := ui.NewSignal(!hidden)
		ui.Watch(shown.Get, func(v, _ bool) {
			if v == hidden {
				a.setShellHidden(sh.key(), !v)
			}
		})
		settingsSwitch(p, shown, locales.ShowShell(sh.Name))
		if sh.Custom {
			components.IconButton(lucide.Trash(), locales.RemoveShell(sh.Name), components.IconButtonPlain).Key("remove-shell").OnClick(a.act(func() {
				a.removeCustomShell(sh.Path)
			}))
		}
	})
}

// iconTile is the rounded square that holds a row's icon.
func iconTile(p *palette, icon *ui.SVG, color style.Color) {
	ui.Row().Style(style.Width(rowTile), style.Height(rowTile), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center), style.Radius(radiusSm), style.Background(p.raised)).Children(func() {
		ui.Icon(icon).Style(style.Width(16), style.Height(16), style.TextColor(color))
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

func (a *app) remoteTable(p *palette) {
	ui.Column().Key("remotes").Style(style.Gap(6)).Children(func() {
		header := func(text string) {
			ui.Text(text).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
		}
		ui.Row().Style(style.Padding(0, 12), style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Padding(0, 0, 0, rowTile+12)).Children(func() { header(locales.FieldHost()) })
			ui.Row().Style(style.Width(labelColumn), style.NoShrink(true)).Children(func() { header(locales.FieldLabel()) })
			ui.Row().Style(style.Width(herdrColumn), style.NoShrink(true)).Children(func() { header(kindHerdr) })
			ui.Box().Style(style.Width(actionsColumn), style.NoShrink(true))
		})
		rows := make([]func(), len(a.remotes))
		for i, r := range a.remotes {
			rows[i] = func() { a.remoteRow(p, r) }
		}
		settingsCard(p, rows...)
	})
}

func (a *app) remoteRow(p *palette, r remote) {
	ui.Row().Key(r.ID).Style(style.Padding(8, 12), style.Gap(12), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		iconTile(p, lucide.Server(), p.text)
		ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			ui.Text(r.Name).Style(style.FontSize(textSize(13)), style.FontWeight(500), style.TextColor(p.text), style.SingleLine(true), style.Ellipsis("…"))
			ui.Text(r.address()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.Ellipsis("…"))
		})
		ui.Row().Style(style.Width(labelColumn), style.NoShrink(true)).Children(func() {
			if r.Label == "" {
				ui.Text(locales.LabelNone()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
				return
			}
			labelChip(p, r.Label)
		})
		ui.Row().Style(style.Width(herdrColumn), style.NoShrink(true)).Children(func() {
			on := ui.NewSignal(r.Herdr)
			ui.Watch(on.Get, func(v, _ bool) {
				if v != r.Herdr {
					a.setRemoteHerdr(r.ID, v)
				}
			})
			settingsSwitch(p, on, locales.HerdrOn(r.Name))
		})
		ui.Row().Style(style.Width(actionsColumn), style.NoShrink(true), style.Gap(4)).Children(func() {
			components.IconButton(lucide.Pencil(), locales.EditRemoteName(r.Name), components.IconButtonPlain).Key("edit").OnClick(a.act(func() {
				a.openEditRemote(r)
			}))
			components.IconButton(lucide.Trash(), locales.RemoveRemote(r.Name), components.IconButtonPlain).Key("remove").OnClick(a.act(func() {
				a.removing, a.removeOpen = r, true
			}))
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
	a.background("set remote herdr", func(ctx context.Context) error { return a.store.setRemoteHerdr(ctx, id, on) }, func(err error) {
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
