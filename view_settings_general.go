package main

import (
	"mygo-terminal/locales"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/framework/errorreport"
	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/ui"
)

// chooseFolder is the default folder menu's entry that opens the folder
// picker; it is never stored.
const chooseFolder = "\x00choose"

func (a *app) generalPage(c *ui.Context, p *palette) {
	prefs := a.prefs.Get()
	settingsSection(c, p, locales.Startup(), "", nil, func() {
		settingsCard(c, p,
			a.choiceRow(c, p, "launch", locales.OnLaunch(), locales.OnLaunchCaption(), prefs.Launch, launchOptions(),
				func(p *preferences, v string) { p.Launch = v }),
			a.choiceRow(c, p, "target", locales.NewSessionDefault(), locales.NewSessionDefaultCaption(), prefs.DefaultTarget, a.targetOptions(),
				func(p *preferences, v string) { p.DefaultTarget = v }),
			a.folderRow(c, p, prefs.DefaultFolder),
		)
	})
	settingsSection(c, p, locales.Safety(), "", nil, func() {
		settingsCard(c, p,
			a.switchRow(c, p, "confirm-prod", locales.ConfirmProd(), locales.ConfirmProdCaption(), prefs.ConfirmProd,
				func(p *preferences, v bool) { p.ConfirmProd = v }),
			a.switchRow(c, p, "warn-busy", locales.WarnBusy(), locales.WarnBusyCaption(), prefs.WarnBusy,
				func(p *preferences, v bool) { p.WarnBusy = v }),
			a.switchRow(c, p, "notify-commands", locales.NotifyCommands(), locales.NotifyCommandsCaption(), prefs.NotifyCommands,
				func(p *preferences, v bool) { p.NotifyCommands = v }),
			a.switchRow(c, p, "copy-on-select", locales.CopyOnSelect(), locales.CopyOnSelectCaption(), prefs.CopyOnSelect,
				func(p *preferences, v bool) { p.CopyOnSelect = v }),
		)
	})
	settingsSection(c, p, locales.Files(), "", nil, func() { settingsCard(c, p, a.openWithRows(c, p, prefs)...) })
	rows := []func(){a.switchRow(c, p, "auto-update", locales.AutoUpdates(), "", prefs.AutoUpdateCheck,
		func(p *preferences, v bool) { p.AutoUpdateCheck = v })}
	if errorreport.Configured() {
		rows = append(rows, a.switchRow(c, p, "error-reports", locales.ErrorReports(), locales.ErrorReportsCaption(), prefs.ErrorReports,
			func(p *preferences, v bool) { p.ErrorReports = v }))
	}
	settingsSection(c, p, locales.UpdatesAndPrivacy(), "", nil, func() { settingsCard(c, p, rows...) })
}

func launchOptions() []components.NativeSelectOption[string] {
	return []components.NativeSelectOption[string]{
		{Value: launchRestore, Label: locales.LaunchRestoreOption()},
		{Value: launchNew, Label: locales.LaunchNewOption()},
		{Value: launchEmpty, Label: locales.LaunchEmptyOption()},
	}
}

// targetOptions are the places and shells a new session can start with, valued
// as the default target preference stores them. The default shell is "".
func (a *app) targetOptions() []components.NativeSelectOption[string] {
	var options []components.NativeSelectOption[string]
	add := func(value, label string) {
		options = append(options, components.NativeSelectOption[string]{Value: value, Label: label})
	}
	here := place{kind: placeLocal}.label()
	for _, sh := range a.shells {
		if sh.distro() != "" || a.hiddenShells[sh.key()] {
			continue
		}
		value := "local:" + sh.key()
		if sh.Default {
			value = ""
		}
		add(value, locales.SessionCaption(here, sh.Name))
	}
	add("local:herdr", locales.SessionCaption(here, kindHerdr))
	for _, sh := range a.shells {
		if distro := sh.distro(); distro != "" && !a.hiddenShells[sh.key()] {
			wsl := place{kind: placeWSL, distro: distro}.label()
			add("wsl:"+distro, wsl)
			add("wsl:"+distro+":herdr", locales.SessionCaption(wsl, kindHerdr))
		}
	}
	for _, r := range a.remotes {
		id := place{kind: placeRemote, remote: &r}.key()
		add(id, locales.TargetSSHShell(r.Name))
		if r.Herdr {
			add(id+":herdr", locales.SessionCaption(r.Name, kindHerdr))
		}
	}
	return options
}

// folderRow chooses where new local sessions start: home, the last folder
// used, or a folder picked here.
func (a *app) folderRow(c *ui.Context, p *palette, folder string) func() {
	options := []components.NativeSelectOption[string]{
		{Value: "", Label: locales.FolderHome()},
		{Value: folderLast, Label: locales.FolderLast()},
	}
	if folder != "" && folder != folderLast {
		options = append(options, components.NativeSelectOption[string]{Value: folder, Label: folder})
	}
	options = append(options, components.NativeSelectOption[string]{Value: chooseFolder, Label: locales.FolderChoose()})
	return a.choiceRow(c, p, "folder", locales.DefaultFolder(), locales.DefaultFolderCaption(), folder, options, func(p *preferences, v string) {
		if v == chooseFolder {
			go a.pickDefaultFolder()
			return
		}
		p.DefaultFolder = v
	})
}

// pickDefaultFolder asks for a folder and stores it as the default.
func (a *app) pickDefaultFolder() {
	paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: locales.DefaultFolder(), Directory: true})
	a.update(func() {
		if err != nil {
			a.report(err)
			return
		}
		if len(paths) > 0 {
			a.prefs.Update(func(p *preferences) { p.DefaultFolder = paths[0] })
		}
	})
}

// openWithRows are the rows that choose what opens a file path clicked in a
// terminal; the custom command's row shows only when it is chosen.
func (a *app) openWithRows(c *ui.Context, p *palette, prefs preferences) []func() {
	options := make([]components.NativeSelectOption[string], 0, len(a.editors)+2)
	options = append(options, components.NativeSelectOption[string]{Value: openSystem, Label: locales.OpenWithSystem()})
	for _, e := range a.editors {
		options = append(options, components.NativeSelectOption[string]{Value: e.key, Label: e.name})
	}
	options = append(options, components.NativeSelectOption[string]{Value: openCustom, Label: locales.OpenWithCustom()})
	with := a.openWithChoice(prefs)
	rows := []func(){a.choiceRow(c, p, "open-with", locales.OpenWith(), locales.OpenWithCaption(), with, options,
		func(p *preferences, v string) { p.OpenWith = v })}
	if with == openCustom {
		rows = append(rows, func() {
			settingsRow(c, p, "open-command", locales.OpenCommand(), locales.OpenCommandCaption("{file}", "{line}", "{column}"), func() {
				command := prefs.OpenCommand
				components.TextBox(c.Key("open-command"), &command, components.TextBoxOptions{}).Width(settingsControl).Label(locales.OpenCommand())
				if command != prefs.OpenCommand {
					a.prefs.Update(func(p *preferences) { p.OpenCommand = command })
				}
			})
		})
	}
	return rows
}
