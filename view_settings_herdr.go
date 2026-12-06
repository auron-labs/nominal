package main

import (
	"errors"
	"mygo-terminal/locales"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/ui"
)

const (
	// chooseHerdr is the executable menu's entry that opens the file picker; it
	// is never stored.
	chooseHerdr = "\x00choose"
	// herdrPathMax is how many characters of a path the executable menu shows.
	herdrPathMax = 32
	// herdrActionColumn holds a remote row's button, so the states line up.
	herdrActionColumn = 72
)

// worktreePresets are the worktree folder patterns the menu offers; the
// last is herdr's own default.
var worktreePresets = []string{defaultWorktreePattern, ".worktrees", "~/.herdr/worktrees/{repo}", "~/.herdr/worktrees"}

func (a *app) herdrPage(c *ui.Context, p *palette) {
	prefs := a.prefs.Get()
	settingsSection(c, p, place{kind: placeLocal}.label(), "", nil, func() {
		settingsCard(c, p,
			a.executableRow(c, p, prefs.HerdrPath),
			func() {
				settingsRow(c, p, "projects", locales.FieldProjects(), locales.ProjectsCaption(), func() {
					dir := prefs.HerdrProjectsPath
					components.TextBox(c.Key("projects"), &dir, components.TextBoxOptions{}).Width(settingsControl).Placeholder("~/code").Label(locales.FieldProjects())
					if dir != prefs.HerdrProjectsPath {
						a.prefs.Update(func(p *preferences) { p.HerdrProjectsPath = dir })
						delete(a.projects, place{kind: placeLocal}.key()) // listed again by the next search
					}
				})
			},
			a.choiceRow(c, p, "worktrees", locales.WorktreeFolder(), locales.WorktreeFolderCaption(), prefs.HerdrWorktreePattern,
				presetOptions(worktreePresets, prefs.HerdrWorktreePattern),
				func(p *preferences, v string) { p.HerdrWorktreePattern = v }),
		)
	})
	settingsSection(c, p, locales.AgentsSection(), "", nil, func() {
		settingsCard(c, p,
			a.choiceRow(c, p, "agent", locales.DefaultAgentCommand(), locales.DefaultAgentCommandCaption(), prefs.HerdrDefaultAgent,
				agentOptions(prefs.HerdrDefaultAgent),
				func(p *preferences, v string) { p.HerdrDefaultAgent = v }),
			a.switchRow(c, p, "notify", locales.NotifyAgent(), notifyCaption(), prefs.HerdrNotify,
				func(p *preferences, v bool) { p.HerdrNotify = v }),
			a.switchRow(c, p, "notify-done", locales.NotifyAgentDone(), notifyDoneCaption(), prefs.HerdrNotifyDone,
				func(p *preferences, v bool) { p.HerdrNotifyDone = v }),
			a.switchRow(c, p, "attention", locales.ShowAgents(), "", prefs.HerdrShowAttention,
				func(p *preferences, v bool) { p.HerdrShowAttention = v }),
			func() {
				settingsRow(c, p, "per-host", locales.AgentsPerHost(), locales.AgentsPerHostCaption(), func() {
					n := float64(prefs.HerdrAgentsPerHost)
					components.NumberInput(c.Key("per-host"), &n, minAgentsPerHost, maxAgentsPerHost, 1).Width(settingsControl / 2).Label(locales.AgentsPerHost())
					if int(n) != prefs.HerdrAgentsPerHost {
						a.prefs.Update(func(p *preferences) { p.HerdrAgentsPerHost = int(n) })
					}
				})
			},
		)
	})
	a.herdrRemotes(c, p)
}

func notifyCaption() string {
	switch runtime.GOOS {
	case "windows":
		return locales.NotifyAgentWindows()
	case "darwin":
		return locales.NotifyAgentMac()
	}
	return locales.NotifyAgentOther()
}

func notifyDoneCaption() string {
	switch runtime.GOOS {
	case "windows":
		return locales.NotifyAgentDoneWindows()
	case "darwin":
		return locales.NotifyAgentDoneMac()
	}
	return locales.NotifyAgentDoneOther()
}

// presetOptions are the presets, and the current value when it is none of them.
func presetOptions(presets []string, current string) []components.NativeSelectOption[string] {
	values := presets
	if !slices.Contains(presets, current) {
		values = append(slices.Clone(presets), current)
	}
	options := make([]components.NativeSelectOption[string], len(values))
	for i, v := range values {
		options[i] = components.NativeSelectOption[string]{Value: v, Label: v}
	}
	return options
}

// agentOptions are the choices of the default agent: asking, none, the agents
// the New tab menu offers, and the current one when it is another kind.
func agentOptions(current string) []components.NativeSelectOption[string] {
	options := []components.NativeSelectOption[string]{
		{Value: agentAsk, Label: locales.AgentAskOption()},
		{Value: agentNone, Label: locales.AgentNoneOption()},
	}
	known := false
	for _, k := range herdrAgentKinds {
		options = append(options, components.NativeSelectOption[string]{Value: k.kind, Label: k.name})
		known = known || k.kind == current
	}
	if !known && current != agentAsk && current != agentNone {
		options = append(options, components.NativeSelectOption[string]{Value: current, Label: current})
	}
	return options
}

// executableRow is the local herdr: where it was found, and the menu that picks
// another, with Install when there is none.
func (a *app) executableRow(c *ui.Context, p *palette, setting string) func() {
	return func() {
		info := a.herdrSetup.local
		settingsRow(c, p, "executable", locales.HerdrExecutable(), herdrCaption(info), func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
				if info.loaded && info.path == "" {
					label := locales.HerdrInstall()
					if info.installing {
						label = locales.HerdrInstalling()
					}
					if raisedButton(c, p, "install", nil, label).Disabled(info.installing).Clicked() {
						a.installLocalHerdr()
					}
				}
				choice := setting
				sel := components.NativeSelect(c.Key("select"), &choice, executableOptions(setting, info))
				sel.Trigger.Width(settingsControl).Label(locales.HerdrExecutable())
				if sel.Changed() {
					if choice == chooseHerdr {
						go a.chooseHerdrPath()
					} else {
						a.setHerdrPath(choice)
					}
				}
			})
		})
	}
}

// executableOptions are Automatic, which shows the path it resolved to, the
// path chosen in Settings, and the file picker.
func executableOptions(setting string, info localHerdrInfo) []components.NativeSelectOption[string] {
	auto := locales.HerdrAutomatic()
	if setting == "" && info.path != "" {
		auto = middleTruncate(info.path, herdrPathMax)
	}
	options := []components.NativeSelectOption[string]{{Value: "", Label: auto}}
	if setting != "" {
		options = append(options, components.NativeSelectOption[string]{Value: setting, Label: middleTruncate(setting, herdrPathMax)})
	}
	return append(options, components.NativeSelectOption[string]{Value: chooseHerdr, Label: locales.HerdrChoose()})
}

// herdrCaption says where the local herdr was found and its version.
func herdrCaption(info localHerdrInfo) string {
	if !info.loaded {
		return ""
	}
	if info.path == "" {
		return locales.HerdrNotFound()
	}
	var source string
	switch info.found {
	case foundSetting:
		source = locales.HerdrChosenInSettings()
	case foundPath:
		source = locales.HerdrFoundOnPath()
	case foundInstall:
		source = locales.HerdrInstalledIn(abbreviateHome(filepath.Dir(info.path), localHome()))
	}
	if info.version == "" {
		return source
	}
	return source + " · " + locales.HerdrVersionPart(info.version)
}

// herdrRemotes lists the remotes that have herdr turned on with its state
// there.
func (a *app) herdrRemotes(c *ui.Context, p *palette) {
	var rows []func()
	for _, r := range a.remotes {
		if r.Herdr {
			rows = append(rows, func() { a.herdrRemoteRow(c, p, r) })
		}
	}
	settingsSection(c, p, locales.RemotesWithHerdr(), locales.RemotesWithHerdrCaption(), func() {
		if raisedButton(c, p, "open-connections", nil, locales.OpenConnections()).Clicked() {
			a.showSettingsPage(pageConnections)
		}
	}, func() {
		if len(rows) == 0 {
			ui.Text(c, locales.NoHerdrRemotes()).FontSize(textSize(c, 11)).TextColor(p.textMuted)
			return
		}
		settingsCard(c, p, rows...)
	})
}

func (a *app) herdrRemoteRow(c *ui.Context, p *palette, r remote) {
	st := a.herdrSetup.remotes[r.ID]
	dot, text, action := p.offline, locales.HerdrChecking(), ""
	var act func()
	switch st.status(a.herdrSetup.latest) {
	case statusInstalling:
		text = locales.HerdrInstalling()
	case statusUpdating:
		text = locales.HerdrUpdating()
	case statusReady:
		dot, text = p.connected, locales.HerdrReady()
	case statusUpdate:
		dot, text, action, act = p.connecting, locales.HerdrUpdateAvailable(), locales.HerdrUpdate(), func() { a.updateRemoteHerdr(r) }
	case statusMissing:
		dot, text, action, act = p.failed, locales.HerdrMissingState(), locales.HerdrInstall(), func() { a.installRemoteHerdr(r) }
	case statusUnreachable:
		text, action, act = locales.HerdrUnreachable(), locales.Retry(), func() { a.checkRemoteHerdr(r) }
	case statusChecking:
	}
	ui.Row(c.Key(r.ID)).Padding(10, 12).Gap(12).AlignItems(ui.Center).Shrink(0).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, r.Name).FontSize(textSize(c, 13)).TextColor(p.text).SingleLine().Ellipsis("…")
			ui.Text(c, remoteHerdrDetail(r, st)).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine().Ellipsis("…")
		})
		ui.Row(c).Gap(2).AlignItems(ui.Center).Shrink(0).Children(func() {
			stateDot(c, dot)
			ui.Text(c, text).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
		})
		if act != nil && raisedButton(c, p, "action", nil, action).Width(herdrActionColumn).Shrink(0).Clicked() {
			act()
		}
	})
}

// remoteHerdrDetail is a remote row's address and what is known of its herdr.
func remoteHerdrDetail(r remote, st *remoteHerdr) string {
	switch {
	case st == nil || st.at.IsZero():
		return locales.HerdrRemoteChecking(r.address())
	case errors.Is(st.err, errHerdrMissing):
		return locales.HerdrRemoteMissing(r.address())
	case st.err != nil:
		return locales.HerdrRemoteError(r.address(), st.err.Error())
	case st.core:
		return locales.HerdrRemoteCore(r.address())
	}
	return locales.HerdrRemoteVersion(r.address(), st.version)
}
