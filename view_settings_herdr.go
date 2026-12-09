package main

import (
	"errors"
	"mygo-terminal/locales"
	"path/filepath"
	"runtime"
	"slices"

	"github.com/auron-labs/mygo/onevra/components"
	s "github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

const (
	// chooseHerdr is the executable menu's entry that opens the file picker; it
	// is never stored.
	chooseHerdr = "\x00choose"
	// herdrPathMax is how many characters of a path the executable menu shows.
	herdrPathMax = 32
	// herdrActionColumn holds a remote row's button, so the states line up.
	herdrActionColumn = 80
)

// worktreePresets are the worktree folder patterns the menu offers; the
// last is herdr's own default.
var worktreePresets = []string{defaultWorktreePattern, ".worktrees", "~/.herdr/worktrees/{repo}", "~/.herdr/worktrees"}

func (a *app) herdrPage(p *palette) {
	prefs := a.prefs.Get()
	settingsSection(p, place{kind: placeLocal}.label(), "", nil, func() {
		settingsCard(p,
			func() { a.dynamic(func() { a.executableRowView(p, prefs.HerdrPath) }) },
			func() {
				settingsRow(p, "projects", locales.FieldProjects(), locales.ProjectsCaption(), func() {
					dir := a.quietPref(prefs.HerdrProjectsPath, func(p *preferences, v string) {
						p.HerdrProjectsPath = v
						delete(a.projects, place{kind: placeLocal}.key()) // listed again by the next search
					})
					in := components.TextBox(dir, components.TextBoxOptions{})
					in.Placeholder("~/code").Label(locales.FieldProjects())
					in.Key("projects").Style(s.Width(settingsControl))
				})
			},
			func() {
				a.dynamic(func() {
					a.choiceRow(p, "worktrees", locales.WorktreeFolder(), locales.WorktreeFolderCaption(), prefs.HerdrWorktreePattern,
						presetOptions(worktreePresets, prefs.HerdrWorktreePattern),
						func(p *preferences, v string) { p.HerdrWorktreePattern = v })()
				})
			},
		)
	})
	settingsSection(p, locales.AgentsSection(), "", nil, func() {
		settingsCard(p,
			func() {
				a.dynamic(func() {
					a.choiceRow(p, "agent", locales.DefaultAgentCommand(), locales.DefaultAgentCommandCaption(), prefs.HerdrDefaultAgent,
						agentOptions(prefs.HerdrDefaultAgent),
						func(p *preferences, v string) { p.HerdrDefaultAgent = v })()
				})
			},
			a.switchRow(p, "notify", locales.NotifyAgent(), notifyCaption(), prefs.HerdrNotify,
				func(p *preferences, v bool) { p.HerdrNotify = v }),
			a.switchRow(p, "notify-done", locales.NotifyAgentDone(), notifyDoneCaption(), prefs.HerdrNotifyDone,
				func(p *preferences, v bool) { p.HerdrNotifyDone = v }),
			a.switchRow(p, "attention", locales.ShowAgents(), "", prefs.HerdrShowAttention,
				func(p *preferences, v bool) { p.HerdrShowAttention = v }),
			func() {
				settingsRow(p, "per-host", locales.AgentsPerHost(), locales.AgentsPerHostCaption(), func() {
					n := a.quietPref(float64(prefs.HerdrAgentsPerHost), func(p *preferences, v float64) { p.HerdrAgentsPerHost = int(v) })
					components.NumberInput(n, minAgentsPerHost, maxAgentsPerHost, 1).Key("per-host").Style(s.Width(settingsControl / 2)).Label(locales.AgentsPerHost())
				})
			},
		)
	})
	a.dynamic(func() { a.herdrRemotes(p) })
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
func (a *app) executableRowView(p *palette, setting string) {
	info := a.herdrSetup.local
	settingsRow(p, "executable", locales.HerdrExecutable(), herdrCaption(info), func() {
		ui.Row().Style(s.Gap(8), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			if info.loaded && info.path == "" {
				label := locales.HerdrInstall()
				if info.installing {
					label = locales.HerdrInstalling()
				}
				raisedButton(p, "install", nil, label).Disabled(info.installing).OnClick(a.act(a.installLocalHerdr))
			}
			choice := ui.NewSignal(setting)
			sel := components.NativeSelect(choice, executableOptions(setting, info)).OnChange(func() {
				if choice.Peek() == chooseHerdr {
					go a.chooseHerdrPath()
				} else {
					a.setHerdrPath(choice.Peek())
				}
				a.changed()
			})
			sel.Trigger.Key("select").Style(s.Width(settingsControl)).Label(locales.HerdrExecutable())
		})
	})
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
func (a *app) herdrRemotes(p *palette) {
	var rows []func()
	for _, r := range a.remotes {
		if r.Herdr {
			rows = append(rows, func() { a.herdrRemoteRow(p, r) })
		}
	}
	settingsSection(p, locales.RemotesWithHerdr(), locales.RemotesWithHerdrCaption(), func() {
		raisedButton(p, "open-connections", nil, locales.OpenConnections()).OnClick(a.act(func() {
			a.showSettingsPage(pageConnections)
		}))
	}, func() {
		if len(rows) == 0 {
			ui.Text(locales.NoHerdrRemotes()).Style(s.FontSize(textSize(11)), s.TextColor(p.textMuted))
			return
		}
		settingsCard(p, rows...)
	})
}

func (a *app) herdrRemoteRow(p *palette, r remote) {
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
	ui.Row().Key(r.ID).Style(s.Padding(10, 12), s.Gap(12), s.Align(s.Center), s.NoShrink(true)).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(r.Name).Style(s.FontSize(textSize(13)), s.TextColor(p.text), s.SingleLine(true), s.Ellipsis("…"))
			ui.Text(remoteHerdrDetail(r, st)).Style(s.FontSize(textSize(11)), s.TextColor(p.textMuted), s.SingleLine(true), s.Ellipsis("…"))
		})
		ui.Row().Style(s.Gap(2), s.Align(s.Center), s.NoShrink(true)).Children(func() {
			stateDot(dot)
			ui.Text(text).Style(s.FontSize(textSize(11)), s.TextColor(p.textMuted), s.SingleLine(true))
		})
		if act != nil {
			raisedButton(p, "action", nil, action).Style(s.Width(herdrActionColumn), s.NoShrink(true)).OnClick(a.act(act))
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
