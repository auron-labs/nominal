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

// setupWidth is the width of the setup view's column.
const setupWidth = 600

var (
	sandboxNewIcon      = menuIcon(lucide.SquarePlus)
	sandboxCopyIcon     = menuIcon(lucide.Copy)
	sandboxSettingsIcon = menuIcon(lucide.Settings)
	sandboxDeleteIcon   = menuIcon(lucide.Trash)
)

// placeIcon is the icon of a place, which a sandbox has its own of.
func (a *app) placeIcon(pl place) *ui.SVG {
	if _, ok := a.sandboxOf(pl); ok {
		return lucide.Sailboat()
	}
	return placeIcon(pl)
}

// sandboxHeader names a sandbox in the sidebar: its address, and on hover the
// menu of what can be done with it. Its button stays as the app changes, so
// that its menu stays open.
func (a *app) sandboxHeader(p *palette, pl place) {
	key := pl.key()
	// The sandbox gets its name and address while the row shows.
	current := func() place {
		if i := slices.IndexFunc(a.sessions, func(s *session) bool { return s.place.key() == key }); i >= 0 {
			return a.sessions[i].place
		}
		return pl
	}
	menu := func(m *ui.Menu) { a.sandboxMenu(m, current()) }
	hovered := ui.NewSignal(false)
	row := ui.Row().Key("place:"+key).Style(style.Height(36), style.NoShrink(true), style.Padding(0, 8, 6, 8), style.Align(style.End))
	row.OnHover(hovered.Set)
	row.PopoverMenu(menu)
	row.Children(func() {
		ui.Row().Style(style.Grow(1), style.MinWidth(0), style.Height(16), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Icon(lucide.Sailboat()).Style(style.Width(12), style.Height(12), style.TextColor(p.textMuted), style.NoShrink(true))
			ui.Text(live(a, func() string { return current().label() })).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.NoShrink(true))
			ui.Text(live(a, func() string { return current().remote.Host })).Style(style.FontSize(textSize(11)), style.TextColor(p.textSubtle), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
			ui.Spacer()
			more := ui.ButtonBase().Key("sandbox-more").Label(locales.SandboxActions(pl.label())).Style(style.Width(20), style.Height(20), style.NoShrink(true), style.Radius(radiusXs), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.raised)),
				style.Opacity(func() float32 {
					if hovered.Get() {
						return 1
					}
					return 0
				}))
			more.Children(func() {
				ui.Icon(lucide.Ellipsis()).Style(style.Width(14), style.Height(14), style.TextColor(p.text))
			})
			more.PopoverMenuButton(menu)
			a.dynamic(func() { stateDot(statusColor(p, a.placeStatus(current()))) })
		})
	})
}

func (a *app) sandboxMenu(m *ui.Menu, pl place) {
	rec, ok := a.sandboxOf(pl)
	if !ok {
		return
	}
	if pl.remote.ID > 0 {
		m.Item(locales.NewSessionOn(pl.label())).Icon(sandboxNewIcon()).OnClick(a.act(func() {
			a.openNewSession()
			a.selectPlace(pl)
		}))
		m.Item(locales.CopySshCommand()).Icon(sandboxCopyIcon()).OnClick(func() { copySSHCommand(*pl.remote) })
	}
	m.Item(locales.SandboxSettings()).Icon(sandboxSettingsIcon()).OnClick(a.act(func() { a.openSettings(pageSandboxes) }))
	m.Separator()
	m.Item(locales.DeleteSandboxMenu()).Icon(sandboxDeleteIcon()).Danger().OnClick(a.act(func() {
		// A running setup is stopped first, which deletes what it made.
		if su := a.setupAt(pl); su != nil && su.cancel != nil {
			a.cancelSetup(su)
			return
		}
		a.askDeleteSandbox(rec)
	}))
}

// deleteSandboxSheet asks before destroying a sandbox.
func (a *app) deleteSandboxSheet(p *palette) {
	a.sheet(p, &a.sbx.askOpen, 400, func() string { return locales.DeleteSandboxTitle(a.sbx.asking.Name) }, func() {
		rec := a.sbx.asking
		sheetHeader(p, locales.DeleteSandboxTitle(rec.Name), "")
		ui.Text(locales.DeleteSandboxMessage(providerName(rec.Provider))).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.Margin(-12, 0, 0, 0))
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			primaryButton("delete-sandbox", locales.DeleteSandbox(), lucide.Trash()).AutoFocus().OnClick(a.act(func() {
				a.sbx.askOpen = false
				a.deleteSandbox(rec)
			}))
			raisedButton(p, "cancel", nil, locales.Cancel()).OnClick(a.act(func() {
				a.sbx.askOpen = false
			}))
		})
	})
}

// sandboxCard covers a session of a sandbox that the provider says is stopped
// or gone, in place of a connection that keeps failing.
func (a *app) sandboxCard(p *palette) {
	type shown struct {
		id     int64
		health sandboxHealth
	}
	keyed(a, func() shown {
		s := a.selected
		if s == nil || s.kind == kindSetup {
			return shown{}
		}
		rec, ok := a.sandboxOf(s.place)
		if !ok {
			return shown{}
		}
		return shown{rec.ID, a.sbx.health[rec.ID]}
	}, func(now shown) {
		if now.health == sandboxOK {
			return
		}
		rec, ok := a.sandboxByID(now.id)
		if !ok {
			return
		}
		provider := providerName(rec.Provider)
		var title, message string
		switch now.health {
		case sandboxRemoved:
			title, message = locales.SandboxRemovedTitle(rec.Name, provider), locales.SandboxRemovedMessage()
		case sandboxStarting:
			title, message = locales.SandboxStartingTitle(rec.Name, provider), locales.SandboxReconnects()
		case sandboxStopped, sandboxOK:
			title, message = locales.SandboxStoppedTitle(rec.Name, provider), locales.SandboxStoppedMessage(provider)
		}
		ui.Column().Style(style.Position(style.Absolute), style.Left(0), style.Top(0), style.Right(0), style.Bottom(0), style.Background(p.panel.Alpha(0.85)), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Column().Style(style.Gap(12), style.Padding(20), style.Width(360), style.Background(p.raised), style.BorderWidth(1), style.BorderColor(p.border), style.Radius(radiusMd)).Children(func() {
				ui.Text(title).Style(style.FontWeight(600), style.TextColor(p.text)).Role(ui.RoleHeading)
				ui.Text(message).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
				if now.health == sandboxRemoved {
					primaryButton("remove-sandbox", locales.RemoveFromNominal(), lucide.Trash()).OnClick(a.act(func() { a.deleteSandbox(rec) }))
					return
				}
				raisedButton(p, "check-sandbox", nil, locales.CheckAgain()).OnClick(a.act(func() { a.checkSandbox(rec) }))
			})
		})
	})
}

// setupTabs is the tab bar of a setup, which has the one tab.
func (a *app) setupTabs(p *palette, s *session) {
	ui.Row().Style(style.Height(tabBarHeight), style.NoShrink(true), style.Padding(8, 0, 0, 8), style.Gap(2), style.Align(style.Start)).DragWindow().Children(func() {
		ui.Row().Style(style.Width(tabWidth), style.Height(tabHeight), style.Padding(0, 10, 0, 14), style.Gap(8), style.Align(style.Center), style.Radius(radiusMd, radiusMd, 0, 0), style.Background(p.panel)).Children(func() {
			ui.Icon(lucide.Sailboat()).Style(style.Width(12), style.Height(12), style.TextColor(p.text), style.NoShrink(true))
			ui.Text(locales.SetupTab()).Style(style.Grow(1), style.FontSize(textSize(12)), style.FontWeight(600), style.TextColor(p.text), style.SingleLine(true))
			closeBtn := ui.ButtonBase().Key("close-setup").Style(style.Width(18), style.Height(18), style.Radius(4), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Hover(style.Background(p.hover))).Label(locales.CloseTab())
			closeBtn.Children(func() {
				ui.Icon(lucide.X()).Style(style.Width(14), style.Height(14), style.TextColor(p.iconFaint))
			})
			closeBtn.OnClick(a.act(func() { a.closeSession(s) }))
		})
		a.newTabButton(s)
	})
}

// setupLabel is what a step is called in the setup view.
func setupLabel(step setupStep) string {
	return [stepCount]func() string{locales.StepCreate, locales.StepConnect, locales.StepInstall, locales.StepAddRemote, locales.StepOpen}[step]()
}

// setupSummary is the line under a setup's sidebar row.
func setupSummary(su *sandboxSetup) string {
	if su.failed() {
		return [stepCount]func() string{locales.StepCreateFailed, locales.StepConnectFailed, locales.StepInstallFailed, locales.StepAddRemoteFailed, locales.StepOpenFailed}[su.step]()
	}
	return [stepCount]func() string{locales.StepCreating, locales.StepConnecting, locales.StepInstalling, locales.StepAdding, locales.StepOpening}[su.step]()
}

// spinner is the turning mark of a step under way.
func spinner(p *palette, size float32) {
	turn := ui.Loop(time.Second, ui.Linear)
	ui.Icon(lucide.LoaderCircle()).Style(style.Width(size), style.Height(size), style.TextColor(p.connecting), style.Rotate(func() float32 { return turn.Get() * 360 }), style.NoShrink(true))
}

func setupMark(p *palette, su *sandboxSetup) {
	ui.Row().Style(style.Width(16), style.Height(16), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
		if su.failed() {
			ui.Icon(lucide.CircleX()).Style(style.Width(12), style.Height(12), style.TextColor(p.failed))
			return
		}
		spinner(p, 12)
	})
}

func seconds(d time.Duration) string { return locales.Seconds(int(d.Round(time.Second) / time.Second)) }

// setupView shows a setup's steps, the installer's output, and what can be done.
func (a *app) setupView(p *palette, s *session) {
	su := s.setup
	a.tickWhile(time.Second, func() bool { return su.cancel != nil && a.selected == s })
	ui.ScrollView().Key("setup").Style(style.Grow(1), style.MinHeight(0)).Children(func() {
		ui.Column().Style(style.Padding(16, 20)).Children(func() {
			ui.Column().Style(style.MaxWidth(setupWidth), style.Padding(12, 4), style.Gap(16)).Children(func() {
				a.dynamic(func() { a.setupSteps(p, su) })
				type actions struct {
					failed, machine bool
					step            setupStep
				}
				keyed(a, func() actions { return actions{su.failed(), su.record.MachineID != "", su.step} }, func(now actions) {
					if now.failed {
						a.setupFailedActions(p, su)
						return
					}
					ui.Row().Style(style.Gap(12), style.Align(style.Center)).Children(func() {
						ui.Text(locales.SetupCarriesOn()).Style(style.Grow(1), style.MinWidth(0), style.FontSize(textSize(11)), style.TextColor(p.textMuted))
						raisedButton(p, "cancel-setup", nil, locales.CancelAndDelete()).OnClick(a.act(func() { a.cancelSetup(su) }))
					})
				})
			})
		})
	})
	a.setupStatusBar(p, su)
}

func (a *app) setupSteps(p *palette, su *sandboxSetup) {
	rec := su.record
	title := locales.SettingUpName(rec.Name)
	if su.failed() {
		title = locales.SandboxNotReady(rec.Name)
	}
	environment, snapshot := rec.Environment, rec.Snapshot
	if environment == "" {
		environment = locales.DefaultEnvironment()
	}
	if snapshot == "" {
		snapshot = locales.BaseImage()
	}
	ui.Column().Style(style.Gap(4)).Children(func() {
		ui.Text(title).Style(style.FontSize(textSize(13)), style.FontWeight(600), style.TextColor(p.text)).Role(ui.RoleHeading)
		ui.Text(locales.SandboxMeta(providerName(rec.Provider), environment, snapshot)).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
	})
	ui.Column().Style(style.Gap(2)).Children(func() {
		for step := range stepCount {
			a.setupStepRow(p, su, step)
		}
	})
}

func (a *app) setupStepRow(p *palette, su *sandboxSetup, step setupStep) {
	current := step == su.step
	pending := step > su.step
	var detail string
	switch {
	case pending:
		detail = locales.Waiting()
	case current && su.failed():
		detail = locales.FailedAfter(seconds(su.took[step]))
	case step == stepConnect && !current:
		detail = su.record.Host
	case current:
		detail = seconds(time.Since(su.started[step]))
	case !su.started[step].IsZero():
		detail = seconds(su.took[step])
	}
	ui.Row().Key(int(step)).Style(style.Height(32), style.NoShrink(true), style.Gap(10), style.Align(style.Center)).Children(func() {
		ui.Row().Style(style.Width(14), style.Height(14), style.NoShrink(true), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			switch {
			case pending:
				ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.BorderWidth(1.5), style.BorderColor(p.offline))
			case current && su.failed():
				ui.Icon(lucide.CircleX()).Style(style.Width(14), style.Height(14), style.TextColor(p.failed))
			case current:
				spinner(p, 14)
			default:
				ui.Icon(lucide.CircleCheck()).Style(style.Width(14), style.Height(14), style.TextColor(p.connected))
			}
		})
		label := ui.Text(setupLabel(step)).Style(style.FontSize(textSize(13)), style.TextColor(p.text), style.SingleLine(true))
		if pending {
			label.Style(style.TextColor(p.textMuted))
		}
		if current {
			label.Style(style.FontWeight(600))
		}
		ui.Spacer()
		ui.Text(detail).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.NoShrink(true))
	})
	if step != stepInstall || !current || len(su.log) == 0 {
		return
	}
	ui.Column().Key("log").Style(style.Padding(4, 0, 8, 24)).Children(func() {
		ui.Column().Style(style.Gap(4), style.Padding(10, 12), style.Radius(radiusSm), style.Background(p.chrome), style.BorderWidth(1), style.BorderColor(p.border)).Children(func() {
			for i, line := range su.log {
				color := p.textSubtle
				if i == len(su.log)-1 {
					color = p.text
					if su.failed() {
						color = p.failed
					}
				}
				ui.Text(line).Key(fmt.Sprintf("line-%d", i)).Style(style.Font(monoFont), style.FontSize(textSize(12)), style.TextColor(color), style.SingleLine(true), style.Ellipsis("…"))
			}
		})
	})
}

func (a *app) setupFailedActions(p *palette, su *sandboxSetup) {
	machine := su.record.MachineID != ""
	ui.Column().Style(style.Gap(4)).Children(func() {
		ui.Text(su.failure).Style(style.FontSize(textSize(13)), style.TextColor(p.text), style.Wrap(true)).Role(ui.RoleStatus)
		if machine {
			ui.Text(locales.SandboxStillRunning(providerName(su.record.Provider))).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.Wrap(true))
		}
	})
	ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
		retry := locales.Retry()
		if su.step == stepInstall {
			retry = locales.RetryInstall()
		}
		primaryButton("retry-setup", retry, nil).OnClick(a.act(func() { a.retrySetup(su) }))
		if su.step > stepConnect {
			raisedButton(p, "setup-shell", nil, locales.OpenSshShellButton()).OnClick(a.act(func() { a.openSetupShell(su) }))
		}
		ui.Spacer()
		if !machine {
			raisedButton(p, "discard-setup", nil, locales.Discard()).OnClick(a.act(func() { a.cancelSetup(su) }))
			return
		}
		raisedButton(p, "delete-setup", nil, locales.DeleteSandboxMenu()).OnClick(a.act(func() { a.askDeleteSandbox(su.record) }))
	})
}

func (a *app) setupStatusBar(p *palette, su *sandboxSetup) {
	a.dynamic(func() {
		label, dot := locales.SettingUp(), p.connecting
		if su.failed() {
			label, dot = locales.SetupFailed(), p.failed
		}
		caption := func(text string) {
			ui.Text(text).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
		}
		ui.Row().Style(style.Height(statusHeight), style.NoShrink(true), style.Padding(0, 14), style.BorderColor(p.border), style.BorderWidth(1, 0, 0, 0), style.Align(style.Center), style.Gap(12)).Children(func() {
			ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
				ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(dot))
				ui.Text(label).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.text), style.SingleLine(true))
			})
			caption(su.record.Host)
			ui.Spacer()
			caption("UTF-8")
			caption(termType)
		})
	})
}

// sandboxProviders are the providers the New session filter matches.
func (a *app) sandboxProviders() []sandbox.Provider {
	query := strings.ToLower(strings.TrimSpace(a.newSession.filter))
	return slices.DeleteFunc(sandbox.Providers(), func(p sandbox.Provider) bool { return !strings.Contains(strings.ToLower(p.Name), query) })
}

// selectProvider shows the dialog's form for a new sandbox of provider.
func (a *app) selectProvider(provider string) {
	acc := a.sandboxAccount(provider)
	d := &a.newSession
	d.provider, d.name = provider, a.sandboxName(provider)
	d.environment, d.snapshot = acc.environment(), acc.Snapshot
	if !acc.verified {
		a.checkSandboxAccount(provider)
	}
	a.changed()
}

// sandboxNameProblem is why the dialog's name can't be used, or "".
func (a *app) sandboxNameProblem() string {
	name := strings.TrimSpace(a.newSession.name)
	switch {
	case name == "":
		return locales.NameRequired()
	case a.sandboxNameTaken(name):
		return locales.SandboxNameTaken()
	}
	return ""
}

func (a *app) canCreateSandbox() bool {
	acc := a.sandboxAccount(a.newSession.provider)
	return acc.verified && a.sandboxNameProblem() == ""
}

func (a *app) providerRow(p *palette, provider sandbox.Provider) {
	selected := provider.ID == a.newSession.provider
	row := ui.ButtonBase().Key("provider:"+provider.ID).Style(style.Height(32), style.NoShrink(true), style.Padding(0, 8), style.Gap(8), style.Align(style.Center), style.Radius(radiusSm), style.Hover(style.Background(p.hover))).Label(provider.Name).AccessSelected(selected)
	color := p.textMuted
	if selected {
		row.Style(style.Background(p.raised))
		color = p.text
	}
	row.OnClick(a.act(func() { a.selectProvider(provider.ID) }))
	row.Children(func() {
		ui.Icon(lucide.Sailboat()).Style(style.Width(14), style.Height(14), style.TextColor(color), style.NoShrink(true))
		ui.Text(provider.Name).Style(style.FontSize(textSize(13)), style.TextColor(color), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		ui.Spacer()
		ui.Icon(lucide.Plus()).Style(style.Width(12), style.Height(12), style.TextColor(p.textMuted), style.NoShrink(true))
	})
}

// environmentOptions are the choices of environment, current among them.
func environmentOptions(acc *sandboxAccount, current string) []components.NativeSelectOption[string] {
	names := slices.Clone(acc.options.Environments)
	if !slices.Contains(names, current) {
		names = append(names, current)
	}
	options := make([]components.NativeSelectOption[string], len(names))
	for i, name := range names {
		label := name
		if label == "" {
			label = locales.DefaultEnvironment()
		}
		options[i] = components.NativeSelectOption[string]{Value: name, Label: label}
	}
	return options
}

// snapshotOptions are the choices of starting disk: the base image and the
// saved snapshots, current among them.
func snapshotOptions(acc *sandboxAccount, current string) []components.NativeSelectOption[string] {
	names := slices.Clone(acc.options.Snapshots)
	if current != "" && !slices.Contains(names, current) {
		names = append(names, current)
	}
	options := make([]components.NativeSelectOption[string], 1, 1+len(names))
	options[0] = components.NativeSelectOption[string]{Label: locales.BaseImage()}
	for _, name := range names {
		options = append(options, components.NativeSelectOption[string]{Value: name, Label: name})
	}
	return options
}

// accountView is what of an account decides which controls show for it.
type accountView struct {
	provider, hint, failure, options             string
	checking, verified, rejected, replacing, eye bool
}

func (a *app) accountView(provider string) accountView {
	acc := a.sandboxAccount(provider)
	return accountView{
		provider: provider, hint: acc.KeyHint, failure: acc.failure,
		options:  fmt.Sprint(acc.options, acc.Environment, acc.Snapshot),
		checking: acc.checking, verified: acc.verified, rejected: acc.rejected, replacing: acc.replacing, eye: acc.reveal,
	}
}

// sandboxForm is the New session dialog's form for a new sandbox.
func (a *app) sandboxForm(p *palette, provider string) {
	d := &a.newSession
	name := providerName(provider)
	ui.Column().Style(style.Padding(0, 10), style.Gap(14)).Children(func() {
		ui.Row().Style(style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Text(locales.NewSandbox()).Style(style.FontSize(textSize(13)), style.FontWeight(600), style.TextColor(p.text), style.SingleLine(true)).Role(ui.RoleHeading)
			ui.Text(name).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
		})
		keyed(a, func() accountView { return a.accountView(provider) }, func(now accountView) {
			acc := a.sandboxAccount(provider)
			if !now.verified {
				message := locales.SandboxNeedsKey(name)
				switch {
				case now.checking:
					message = locales.SandboxCheckingKey()
				case now.failure != "":
					message = now.failure
				}
				ui.Column().Style(style.Gap(10), style.Padding(24, 0), style.Align(style.Center)).Children(func() {
					ui.Icon(lucide.KeyRound()).Style(style.Width(20), style.Height(20), style.TextColor(p.textMuted))
					ui.Text(message).Style(style.FontSize(textSize(13)), style.TextColor(p.text), style.TextAlign(style.Center), style.Wrap(true))
					if now.checking {
						return
					}
					raisedButton(p, "open-sandbox-settings", nil, locales.OpenSandboxSettings()).OnClick(a.act(func() {
						d.open = false
						a.openSettings(pageSandboxes)
					}))
				})
				return
			}
			field(p, "sandbox-name", locales.FieldName(), mirror(a, &d.name), func(in *components.TextBoxControl) {
				in.OnSubmit(func() { a.openFromDialog() })
			})
			a.dynamic(func() {
				if problem := a.sandboxNameProblem(); problem != "" {
					ui.Text(problem).Style(style.FontSize(textSize(11)), style.TextColor(p.failed)).Role(ui.RoleStatus)
				}
			})
			if d.environment == "" {
				d.environment = acc.environment()
			}
			ui.Row().Style(style.Gap(12)).Children(func() {
				selectField(p, "environment", locales.FieldEnvironment(), mirror(a, &d.environment), environmentOptions(acc, d.environment))
				selectField(p, "snapshot", locales.FieldSnapshot(), mirror(a, &d.snapshot), snapshotOptions(acc, d.snapshot))
			})
			ui.Row().Style(style.Gap(8)).Children(func() {
				ui.Icon(lucide.Info()).Style(style.Width(12), style.Height(12), style.TextColor(p.textMuted), style.NoShrink(true), style.Margin(2, 0, 0, 0))
				ui.Text(locales.SandboxCreates()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.Grow(1), style.MinWidth(0), style.Wrap(true))
			})
		})
	})
}

// selectField is a labelled menu of choices.
func selectField(p *palette, key, label string, value *ui.Signal[string], options []components.NativeSelectOption[string]) {
	ui.Column().Key(key).Style(style.Gap(6), style.Grow(1), style.Width(0)).Children(func() {
		ui.Text(label).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.text))
		sel := components.NativeSelect(value, options)
		sel.Trigger.Key("select").Label(label).Style(style.Height(32), style.Width(style.Fill))
	})
}
