package main

import (
	"fmt"
	"nominal/locales"
	"nominal/sandbox"
	"slices"
	"strings"
	"time"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

// The widths of the sandbox table's columns.
const (
	sandboxColumn        = 96
	sandboxCreatedColumn = 88
	sandboxActionsColumn = 60
)

// refreshSandboxPage checks the saved keys and asks after the sandboxes, so the
// page shows where they stand now.
func (a *app) refreshSandboxPage() {
	for _, pr := range sandbox.Providers() {
		a.checkSandboxAccount(pr.ID)
	}
	for _, rec := range a.sbx.list {
		su := a.setupOf(rec.ID)
		c := a.sbx.checks[rec.ID]
		if su != nil && su.cancel != nil || a.sbx.health[rec.ID] == sandboxRemoved || c != nil && time.Since(c.at) < a.sandboxRecheck {
			continue
		}
		if a.sandboxAccount(rec.Provider).KeyHint != "" {
			a.checkSandbox(rec)
		}
	}
}

func (a *app) sandboxesPage(p *palette) {
	for _, pr := range sandbox.Providers() {
		a.providerSection(p, pr)
	}
	a.sandboxSection(p)
}

// providerSection is a provider's key and what its new sandboxes start with.
func (a *app) providerSection(p *palette, pr sandbox.Provider) {
	ui.Column().Key("provider:" + pr.ID).Style(style.Gap(10)).Children(func() {
		ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
			ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
				ui.Text(pr.Name).Style(style.FontSize(textSize(13)), style.FontWeight(600), style.TextColor(p.text)).Role(ui.RoleHeading)
				ui.Text(locales.SandboxProviderCaption()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
			})
			a.dynamic(func() {
				acc := a.sandboxAccount(pr.ID)
				label, dot := locales.SandboxNotConnected(), p.offline
				switch {
				case acc.checking:
					label, dot = locales.SandboxCheckingKey(), p.connecting
				case acc.verified:
					label, dot = locales.SandboxKeyVerified(), p.connected
				case acc.failure != "":
					dot = p.failed
				}
				ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
					ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dot))
					ui.Text(label).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true)).Role(ui.RoleStatus)
				})
			})
		})
		keyed(a, func() accountView { return a.accountView(pr.ID) }, func(accountView) {
			acc := a.sandboxAccount(pr.ID)
			settingsCard(p,
				func() { a.apiKeyRow(p, pr) },
				func() {
					current := acc.environment()
					settingsRow(p, "environment", locales.FieldEnvironment(), locales.EnvironmentCaption(), func() {
						choice := ui.NewSignal(current)
						ui.Watch(choice.Get, func(v, _ string) {
							if v != current {
								a.setSandboxDefaults(pr.ID, v, acc.Snapshot)
							}
						})
						sel := components.NativeSelect(choice, environmentOptions(acc, current))
						sel.Trigger.Key("select").Style(style.Width(settingsControl)).Label(locales.FieldEnvironment())
					})
				},
				func() {
					current := acc.Snapshot
					settingsRow(p, "snapshot", locales.FieldSnapshot(), locales.SnapshotCaption(), func() {
						choice := ui.NewSignal(current)
						ui.Watch(choice.Get, func(v, _ string) {
							if v != current {
								a.setSandboxDefaults(pr.ID, acc.Environment, v)
							}
						})
						sel := components.NativeSelect(choice, snapshotOptions(acc, current))
						sel.Trigger.Key("select").Style(style.Width(settingsControl)).Label(locales.FieldSnapshot())
					})
				},
			)
		})
	})
}

// apiKeyRow shows the saved key's end, or the field for a new one.
func (a *app) apiKeyRow(p *palette, pr sandbox.Provider) {
	acc := a.sandboxAccount(pr.ID)
	saved := acc.KeyHint != "" && !acc.replacing && !acc.rejected
	align := style.Center
	if !saved {
		align = style.Start
	}
	ui.Row().Key("api-key").Style(style.Padding(12), style.Gap(16), style.Align(align), style.NoShrink(true)).Children(func() {
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(locales.ApiKey()).Style(style.FontSize(textSize(13)), style.TextColor(p.text))
			ui.Text(locales.ApiKeyCaption()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
		})
		if saved {
			ui.Row().Style(style.Width(settingsControl), style.Height(32), style.Padding(0, 10), style.Gap(8), style.Align(style.Center), style.Radius(radiusSm), style.Background(p.raised), style.BorderWidth(1), style.BorderColor(p.border), style.NoShrink(true)).Children(func() {
				ui.Text(strings.Repeat("•", 12)+acc.KeyHint).Style(style.Grow(1), style.MinWidth(0), style.FontSize(textSize(13)), style.TextColor(p.text), style.SingleLine(true))
				replace := ui.ButtonBase().Key("replace-key").Label(locales.ReplaceKey())
				replace.Children(func() {
					ui.Text(locales.ReplaceKey()).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.text))
				})
				replace.OnClick(a.act(func() { acc.replacing = true }))
			})
			return
		}
		ui.Column().Style(style.Width(settingsControl), style.Gap(8), style.NoShrink(true)).Children(func() {
			draft := ui.NewSignal(acc.draft)
			// Not through mirror: nothing else shows it, and a change of the app
			// would remake the field.
			ui.Watch(draft.Get, func(v, _ string) { acc.draft = v })
			ui.Row().Style(style.Align(style.Center)).Children(func() {
				in := components.TextBox(draft, components.TextBoxOptions{})
				in.Label(locales.ApiKeyOf(pr.Name)).Password(!acc.reveal).OnSubmit(a.act(func() { a.saveSandboxKey(pr.ID) }))
				in.Key("key").Style(style.Grow(1), style.MinWidth(0), style.Height(32), style.Background(p.raised), style.Padding(0, 32, 0, 8))
				if acc.rejected {
					in.Style(style.BorderWidth(1), style.BorderColor(p.failed))
				}
				icon, label := lucide.Eye(), locales.ShowKey()
				if acc.reveal {
					icon, label = lucide.EyeOff(), locales.HideKey()
				}
				eye := ui.ButtonBase().Key("reveal").Label(label).Style(style.Position(style.Absolute), style.Right(8), style.Top(8), style.Width(16), style.Height(16), style.Align(style.Center), style.Justify(style.Center))
				eye.Children(func() {
					ui.Icon(icon).Style(style.Width(14), style.Height(14), style.TextColor(p.textMuted))
				})
				eye.OnClick(a.act(func() { acc.reveal = !acc.reveal }))
			})
			if acc.failure != "" {
				ui.Row().Style(style.Gap(6)).Children(func() {
					ui.Icon(lucide.CircleAlert()).Style(style.Width(12), style.Height(12), style.TextColor(p.failed), style.NoShrink(true), style.Margin(2, 0, 0, 0))
					ui.Text(acc.failure).Style(style.Grow(1), style.MinWidth(0), style.FontSize(textSize(11)), style.TextColor(p.failed), style.Wrap(true))
				})
			}
			ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
				if acc.replacing {
					raisedButton(p, "keep-key", nil, locales.Cancel()).OnClick(a.act(func() {
						acc.replacing, acc.draft, acc.failure, acc.rejected = false, "", "", false
						a.checkSandboxAccount(pr.ID)
					}))
				}
				primaryButton("save-key", locales.SaveKey(), nil).Disabled(acc.checking).OnClick(a.act(func() { a.saveSandboxKey(pr.ID) }))
			})
		})
	})
}

// sandboxSection lists the sandboxes the app created.
func (a *app) sandboxSection(p *palette) {
	type shown struct {
		list      string
		canCreate bool
	}
	keyed(a, func() shown {
		var b strings.Builder
		for _, r := range a.sbx.list {
			setting := a.setupOf(r.ID)
			fmt.Fprint(&b, r, a.sbx.health[r.ID], a.sbx.deleting[r.ID], setting != nil && setting.cancel != nil, "\x00")
		}
		return shown{b.String(), slices.ContainsFunc(sandbox.Providers(), func(pr sandbox.Provider) bool { return a.sandboxAccount(pr.ID).verified })}
	}, func(now shown) {
		var action func()
		if now.canCreate {
			action = func() {
				primaryButton("new-sandbox", locales.NewSandbox(), nil).OnClick(a.act(func() {
					a.openNewSession()
					// The first provider with a working key.
					i := slices.IndexFunc(sandbox.Providers(), func(pr sandbox.Provider) bool { return a.sandboxAccount(pr.ID).verified })
					a.selectProvider(sandbox.Providers()[i].ID)
				}))
			}
		}
		caption := ""
		if len(a.sbx.list) > 0 || now.canCreate {
			caption = locales.SandboxesKeepRunning()
		}
		settingsSection(p, locales.YourSandboxes(), caption, action, func() {
			if len(a.sbx.list) == 0 {
				empty := locales.NoSandboxes()
				if !now.canCreate {
					empty = locales.SandboxesNeedKey()
				}
				ui.Row().Style(style.Height(72), style.Gap(8), style.Align(style.Center), style.Justify(style.Center), style.Radius(radiusSm), style.BorderWidth(1), style.BorderColor(p.border)).Children(func() {
					ui.Icon(lucide.Sailboat()).Style(style.Width(14), style.Height(14), style.TextColor(p.textMuted))
					ui.Text(empty).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
				})
				return
			}
			a.sandboxTable(p)
		})
	})
}

func (a *app) sandboxTable(p *palette) {
	ui.Column().Key("sandboxes").Style(style.Gap(8)).Children(func() {
		header := func(text string, width float32) {
			t := ui.Text(text).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
			if width > 0 {
				t.Style(style.Width(width), style.NoShrink(true))
			} else {
				t.Style(style.Grow(1), style.MinWidth(0), style.Padding(0, 0, 0, rowTile+12))
			}
		}
		ui.Row().Style(style.Padding(0, 8, 0, 12), style.Gap(12), style.Align(style.Center)).Children(func() {
			header(locales.ColumnSandbox(), 0)
			header(locales.FieldEnvironment(), sandboxColumn)
			header(locales.FieldSnapshot(), sandboxColumn)
			header(locales.ColumnCreated(), sandboxCreatedColumn)
			ui.Box().Style(style.Width(sandboxActionsColumn), style.NoShrink(true))
		})
		rows := make([]func(), len(a.sbx.list))
		for i, r := range a.sbx.list {
			rows[i] = func() { a.sandboxRow(p, r) }
		}
		settingsCard(p, rows...)
	})
}

// sandboxState is where a listed sandbox stands: its dot's colour and, unless
// it runs, a word for it.
func (a *app) sandboxStanding(p *palette, r sandboxRecord) (style.Color, string) {
	su := a.setupOf(r.ID)
	switch {
	case a.sbx.deleting[r.ID]:
		return p.connecting, locales.SandboxDeleting()
	case a.sbx.health[r.ID] == sandboxRemoved:
		return p.failed, locales.SandboxRemovedState()
	case a.sbx.health[r.ID] == sandboxStopped:
		return p.failed, locales.SandboxStoppedState()
	case a.sbx.health[r.ID] == sandboxStarting:
		return p.connecting, locales.SandboxStartingState()
	case su != nil && su.cancel != nil:
		return p.connecting, locales.SettingUp()
	case !r.Ready:
		return p.offline, locales.SandboxNotSetUp()
	}
	return p.connected, ""
}

func (a *app) sandboxRow(p *palette, r sandboxRecord) {
	dot, state := a.sandboxStanding(p, r)
	where := state
	if where == "" {
		where = r.Host
	}
	environment, snapshot := r.Environment, r.Snapshot
	if environment == "" {
		environment = locales.DefaultEnvironment()
	}
	if snapshot == "" {
		snapshot = locales.BaseImage()
	}
	cell := func(text string, width float32) ui.Element {
		return ui.Text(text).Style(style.Width(width), style.NoShrink(true), style.FontSize(textSize(13)), style.TextColor(p.text), style.SingleLine(true), style.Ellipsis("…"))
	}
	ui.Row().Key(r.ID).Style(style.Height(48), style.Padding(0, 8, 0, 12), style.Gap(12), style.Align(style.Center), style.NoShrink(true)).Children(func() {
		iconTile(p, lucide.Sailboat(), p.text)
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
				ui.Text(r.Name).Style(style.FontSize(textSize(13)), style.FontWeight(500), style.TextColor(p.text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
				ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dot), style.NoShrink(true))
			})
			ui.Text(locales.SessionCaption(providerName(r.Provider), where)).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.Ellipsis("…"))
		})
		cell(environment, sandboxColumn)
		cell(snapshot, sandboxColumn)
		cell(age(r.Created), sandboxCreatedColumn).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
		ui.Row().Style(style.Width(sandboxActionsColumn), style.NoShrink(true), style.Gap(4)).Children(func() {
			components.IconButton(lucide.SquareTerminal(), locales.OpenSandbox(r.Name), components.IconButtonPlain).Key("open").
				Disabled(a.sbx.deleting[r.ID] || a.sbx.health[r.ID] != sandboxOK).OnClick(a.act(func() { a.openSandbox(r) }))
			components.IconButton(lucide.Trash(), locales.DeleteSandboxNamed(r.Name), components.IconButtonPlain).Key("delete").
				Disabled(a.sbx.deleting[r.ID]).OnClick(a.act(func() { a.askDeleteSandbox(r) }))
		})
	})
}

// age is how long ago t was, as the sandbox table says it.
func age(t time.Time) string {
	since := time.Since(t)
	switch {
	case since < time.Minute:
		return locales.JustNow()
	case since < time.Hour:
		return locales.MinutesAgo(int(since / time.Minute))
	case since < 24*time.Hour:
		return locales.HoursAgo(int(since / time.Hour))
	case since < 48*time.Hour:
		return locales.Yesterday()
	}
	return locales.DaysAgo(int(since / (24 * time.Hour)))
}
