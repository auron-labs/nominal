package main

import (
	"nominal/locales"
	"runtime"
	"slices"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

const (
	newSessionWidth  = 640
	newSessionList   = 216
	newSessionHeight = 500
)

// newSessionDialog is the state of the New session dialog: the place and what
// to open there, and the folder.
type newSessionDialog struct {
	open   bool
	filter string
	place  place
	kind   string
	folder string
	// provider is set while the dialog describes a new sandbox of it, which
	// name, environment and snapshot are.
	provider, name, environment, snapshot string
	// openButton is the primary button, which takes the focus when a place or
	// what to run is chosen so that Enter opens.
	openButton ui.Element
}

// kindOption is something a session can run at a place, shown as a row.
type kindOption struct {
	kind      string
	icon      *ui.SVG
	title     string
	caption   string
	isDefault bool
	// action names what the dialog's primary button does with it.
	action string
}

// openNewSession shows the dialog with the default target selected.
func (a *app) openNewSession() {
	a.sidebarHidden = false
	a.newSession = newSessionDialog{open: true}
	pl, kind := a.defaultTarget(a.prefs.Get().DefaultTarget)
	a.selectPlace(pl)
	if slices.ContainsFunc(a.kindOptions(pl), func(o kindOption) bool { return o.kind == kind }) {
		a.newSession.kind = kind
	}
	a.changed()
}

// defaultTarget is the place and kind a default target preference names, or
// This PC's default shell when it names nothing that exists.
func (a *app) defaultTarget(target string) (place, string) {
	here := place{kind: placeLocal}
	if key, ok := strings.CutPrefix(target, "local:"); ok && key != kindHerdr {
		return here, key
	}
	rest, herdr := strings.CutSuffix(target, ":"+kindHerdr)
	pl, ok := placeFromKey(rest, a.remotes)
	switch {
	case !ok:
		return here, ""
	case herdr:
		return pl, kindHerdr
	case pl.kind == placeRemote:
		return pl, kindSSH
	case pl.kind == placeWSL:
		if i := slices.IndexFunc(a.shells, func(sh localShell) bool { return sh.distro() == pl.distro }); i >= 0 {
			return pl, a.shells[i].key()
		}
	}
	return here, ""
}

// selectPlace chooses pl in the dialog, with its default kind and folder, and
// looks for the multiplexers installed there.
func (a *app) selectPlace(pl place) {
	a.detectMux(pl)
	d := &a.newSession
	d.provider = ""
	d.place, d.folder = pl, a.defaultFolder(pl)
	options := a.kindOptions(pl)
	i := max(0, slices.IndexFunc(options, func(o kindOption) bool { return o.isDefault }))
	d.kind = options[i].kind
	a.changed()
}

// defaultFolder is where a new session at pl starts: the preference for this
// computer, home elsewhere.
func (a *app) defaultFolder(pl place) string {
	prefs := a.prefs.Get()
	switch {
	case pl.kind != placeLocal || prefs.DefaultFolder == "":
		return homeFolder
	case prefs.DefaultFolder == folderLast && prefs.LastFolder != "":
		return prefs.LastFolder
	case prefs.DefaultFolder == folderLast:
		return homeFolder
	}
	return prefs.DefaultFolder
}

// kindOptions are the rows of a place: its shells, the multiplexers
// installed there, and herdr where offered and not known to be missing.
func (a *app) kindOptions(pl place) []kindOption {
	var options []kindOption
	herdr := kindOption{kind: kindHerdr, icon: lucide.Bot(), title: kindHerdr, action: locales.StartHerdr(pl.label())}
	if r := pl.remote; r != nil {
		options = append(options, kindOption{kind: kindSSH, icon: lucide.Server(), title: locales.SshShell(), caption: locales.SshShellCaption(), action: locales.OpenSSHShell(r.Name)})
		options = append(options, a.muxOptions(pl)...)
		if !r.Herdr || a.herdrMissing[pl.key()] {
			return options
		}
		herdr.caption = locales.HerdrCaptionOn(r.Name)
		return append(options, herdr)
	}
	for _, sh := range a.shells {
		if sh.distro() == pl.distro && !a.hiddenShells[sh.key()] {
			options = append(options, kindOption{kind: sh.key(), icon: shellIcon(&sh), title: sh.Name, caption: sh.Path, isDefault: sh.Default, action: locales.OpenShell(sh.Name)})
		}
	}
	options = append(options, a.muxOptions(pl)...)
	// With nothing else to open herdr stays: the dialog needs a choice.
	if a.herdrMissing[pl.key()] && len(options) > 0 {
		return options
	}
	herdr.caption = locales.HerdrCaptionOn(pl.label())
	return append(options, herdr)
}

// newSessionPlaces are the places the filter matches: this computer and its
// WSL distributions, then the remotes.
func (a *app) newSessionPlaces() (local, remotes []place) {
	query := strings.ToLower(strings.TrimSpace(a.newSession.filter))
	add := func(list *[]place, pl place, extra string) {
		if strings.Contains(strings.ToLower(pl.label()+" "+extra), query) {
			*list = append(*list, pl)
		}
	}
	add(&local, place{kind: placeLocal}, "")
	for _, sh := range a.shells {
		if distro := sh.distro(); distro != "" && !a.hiddenShells[sh.key()] {
			add(&local, place{kind: placeWSL, distro: distro}, "")
		}
	}
	for _, r := range a.remotes {
		add(&remotes, place{kind: placeRemote, remote: &r}, r.Host+" "+r.User)
	}
	return local, remotes
}

// openFromDialog opens the chosen session and closes the dialog.
func (a *app) openFromDialog() {
	d := &a.newSession
	if d.provider != "" {
		if a.canCreateSandbox() {
			d.open = false
			a.createSandbox(d.provider, strings.TrimSpace(d.name), d.environment, d.snapshot)
		}
		return
	}
	folder := strings.TrimSpace(d.folder)
	if folder == "" {
		folder = homeFolder
	}
	d.open = false
	if d.place.kind == placeLocal && a.prefs.Get().LastFolder != folder {
		a.prefs.Update(func(p *preferences) { p.LastFolder = folder })
	}
	a.openSession(d.place, d.kind, folder)
}

func (a *app) newSessionSheet(p *palette) {
	d := &a.newSession
	components.Dialog(a.openSignal(&d.open), components.DialogOptions{Label: locales.NewSession()}, func(panel ui.Element) {
		panel.Material(solid{p.panel}).Style(style.Width(newSessionWidth), style.Padding(0), style.Gap(0), style.BorderWidth(1), style.BorderColor(p.windowBorder), style.Radius(radiusMd), style.Overflow(style.Clip), style.Shadow(style.BoxShadow{}))
		ui.Row().Style(style.Padding(12, 12, 12, 20), style.Align(style.Center)).Children(func() {
			ui.Text(locales.NewSession()).Style(style.FontSize(textSize(13)), style.FontWeight(600), style.TextColor(p.text), style.Grow(1)).Role(ui.RoleHeading)
			components.IconButton(lucide.X(), locales.Close(), components.IconButtonPlain).Key("close").OnClick(a.act(func() {
				d.open = false
			}))
		})
		ui.Box().Style(style.Height(1), style.NoShrink(true), style.Background(p.border))
		ui.Row().Style(style.MaxHeight(newSessionHeight), style.Shrink(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
			a.placeList(p)
			a.newSessionDetail(p)
		})
		a.newSessionFooter(p)
	})
}

// inlineInput is a text box with an icon inside its leading edge.
func inlineInput(p *palette, key string, icon *ui.SVG, value *ui.Signal[string], height float32) *components.TextBoxControl {
	var in *components.TextBoxControl
	ui.Row().Key(key).Style(style.NoShrink(true), style.Align(style.Center)).Children(func() {
		in = components.TextBox(value, components.TextBoxOptions{})
		in.Style(style.Grow(1), style.MinWidth(0), style.Height(height), style.Background(p.raised), style.Padding(0, 8, 0, 30))
		ui.Icon(icon).Style(style.Width(12), style.Height(12), style.TextColor(p.textMuted), style.Position(style.Absolute), style.Left(10), style.Top((height-12)/2)).IgnoreInput(true)
	})
	return in
}

func (a *app) placeList(p *palette) {
	d := &a.newSession
	ui.Column().Style(style.Width(newSessionList), style.NoShrink(true), style.MinHeight(0), style.Padding(8), style.Gap(2), style.BorderColor(p.border), style.BorderWidth(0, 1, 0, 0)).Children(func() {
		in := inlineInput(p, "filter", lucide.Search(), mirror(a, &d.filter), 28)
		in.Placeholder(locales.Filter()).Label(locales.FilterPlaces()).AutoFocus()
		in.OnSubmit(func() { a.openFromDialog() })
		ui.ScrollView().Key("places").TrackScroll(a.scrollFor("new-session-places")).Style(style.Grow(1), style.MinHeight(0)).Scrollbars(false).Children(func() {
			a.dynamic(func() {
				local, remotes := a.newSessionPlaces()
				ui.Column().Style(style.Gap(2)).Children(func() {
					for _, group := range []struct {
						title  string
						places []place
					}{{locales.PlacesLocal(), local}, {locales.PlacesRemotes(), remotes}} {
						if len(group.places) == 0 {
							continue
						}
						ui.Text(group.title).Style(style.FontSize(textSize(11)), style.TextColor(p.textSubtle), style.SingleLine(true), style.Padding(10, 8, 4))
						for _, pl := range group.places {
							a.placeRow(p, pl)
						}
					}
					if providers := a.sandboxProviders(); len(providers) > 0 {
						ui.Text(locales.SettingsSandboxes()).Style(style.FontSize(textSize(11)), style.TextColor(p.textSubtle), style.SingleLine(true), style.Padding(10, 8, 4))
						for _, provider := range providers {
							a.providerRow(p, provider)
						}
					}
				})
			})
		})
	})
}

func (a *app) placeRow(p *palette, pl place) {
	selected := a.newSession.provider == "" && pl.key() == a.newSession.place.key()
	row := ui.ButtonBase().Key(pl.key()).Style(style.Height(32), style.NoShrink(true), style.Padding(0, 8), style.Gap(8), style.Align(style.Center), style.Radius(radiusSm), style.Hover(style.Background(p.hover))).Label(pl.label()).AccessSelected(selected)
	if selected {
		row.Style(style.Background(p.raised))
	}
	row.OnClick(a.act(func() {
		a.selectPlace(pl)
		a.newSession.openButton.Focus()
	}))
	color := p.textMuted
	if selected {
		color = p.text
	}
	row.Children(func() {
		ui.Icon(a.placeIcon(pl)).Style(style.Width(14), style.Height(14), style.TextColor(color), style.NoShrink(true))
		ui.Text(pl.label()).Style(style.FontSize(textSize(13)), style.TextColor(color), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		if r := pl.remote; r != nil && r.Label != "" {
			labelChip(p, r.Label)
		}
		ui.Spacer()
		stateDot(statusColor(p, a.placeStatus(pl)))
	})
}

func (a *app) newSessionDetail(p *palette) {
	d := &a.newSession
	ui.ScrollView().Key("detail").TrackScroll(a.scrollFor("new-session-detail")).Style(style.Grow(1), style.MinWidth(0)).Children(func() {
		ui.Column().Style(style.Padding(16, 12), style.Gap(16)).Children(func() {
			keyed(a, func() string { return d.provider }, func(provider string) {
				if provider != "" {
					a.sandboxForm(p, provider)
					return
				}
				a.placeForm(p)
			})
		})
	})
}

// placeForm is what to open at the chosen place, and in which folder.
func (a *app) placeForm(p *palette) {
	d := &a.newSession
	a.dynamic(func() {
		ui.Row().Style(style.Padding(0, 10), style.Gap(8), style.Align(style.Center)).Children(func() {
			ui.Text(d.place.label()).Style(style.FontSize(textSize(13)), style.FontWeight(600), style.TextColor(p.text), style.SingleLine(true), style.NoShrink(true))
			ui.Text(a.placeCaption(d.place)).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0))
		})
		a.kindGroups(p)
	})
	ui.Row().Style(style.Padding(0, 10), style.Gap(10), style.Align(style.Center)).Children(func() {
		caption := ui.Text(locales.FieldFolder()).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.textMuted))
		ui.Column().Style(style.Grow(1), style.MinWidth(0)).Children(func() {
			in := inlineInput(p, "folder", lucide.Folder(), mirror(a, &d.folder), 32)
			in.LabelledBy(caption)
			in.OnSubmit(func() { a.openFromDialog() })
		})
	})
}

// kindGroups lists what the place can run: shells, then multiplexers, then
// herdr, each group with its hint.
func (a *app) kindGroups(p *palette) {
	pl := a.newSession.place
	var shells, muxes, agents []kindOption
	for _, o := range a.kindOptions(pl) {
		switch {
		case o.kind == kindHerdr:
			agents = append(agents, o)
		case slices.Contains(a.muxFound[pl.key()], o.kind):
			muxes = append(muxes, o)
		default:
			shells = append(shells, o)
		}
	}
	for _, group := range []struct {
		key, title string
		options    []kindOption
	}{{"shells", locales.GroupShell(), shells}, {"muxes", locales.GroupKeepsRunning(), muxes}, {"agents", locales.GroupAgents(), agents}} {
		if len(group.options) == 0 {
			continue
		}
		ui.Column().Key(group.key).Style(style.Gap(2)).Children(func() {
			ui.Text(group.title).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.textMuted), style.Padding(0, 10, 4))
			for _, o := range group.options {
				a.kindRow(p, o)
			}
			if group.key == "shells" && pl.kind == placeLocal {
				a.hiddenShellsHint(p)
			}
		})
	}
	if pl.kind == placeRemote {
		ui.Text(locales.HerdrOffered()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.Padding(0, 10), style.Wrap(true))
	}
}

// placeCaption describes the place beside its name.
func (a *app) placeCaption(pl place) string {
	r := pl.remote
	if r == nil {
		return osName()
	}
	parts := []string{r.address()}
	if r.Label != "" {
		parts = append(parts, r.Label)
	}
	if r.Herdr {
		parts = append(parts, locales.HerdrEnabled())
	}
	return strings.Join(parts, " · ")
}

func osName() string {
	switch runtime.GOOS {
	case "windows":
		return locales.PlatformWindows()
	case "darwin":
		return locales.PlatformMac()
	}
	return locales.PlatformLinux()
}

// hiddenShellsHint says how many shells of this computer are hidden, with a
// link to where they are shown again.
func (a *app) hiddenShellsHint(p *palette) {
	hidden := 0
	for _, sh := range a.shells {
		if sh.distro() == "" && a.hiddenShells[sh.key()] {
			hidden++
		}
	}
	if hidden == 0 {
		return
	}
	hint := func(s string) ui.Element {
		return ui.Text(s).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
	}
	ui.Row().Style(style.Padding(4, 10, 0), style.Gap(4), style.Wrap(true)).Children(func() {
		hint(locales.HiddenShellsHint(hidden))
		link := ui.ButtonBase().Key("hidden-link").Label(locales.SettingsConnectionsLink())
		link.Children(func() { hint(locales.SettingsConnectionsLink()) })
		link.OnClick(a.act(func() {
			a.newSession.open = false
			a.openSettings(pageConnections)
		}))
	})
}

func (a *app) kindRow(p *palette, o kindOption) {
	d := &a.newSession
	selected := o.kind == d.kind
	row := ui.ButtonBase().Key("kind:"+o.kind).Style(style.Height(32), style.NoShrink(true), style.Padding(0, 10), style.Gap(10), style.Align(style.Center), style.Radius(radiusSm), style.Hover(style.Background(p.hover))).
		Role(ui.RoleRadio).Checked(selected).Label(o.title)
	color := p.textMuted
	if selected {
		row.Style(style.Background(p.raised))
		color = p.text
	}
	row.OnClick(a.act(func() {
		d.kind = o.kind
		d.openButton.Focus()
	}))
	row.Children(func() {
		ui.Icon(o.icon).Style(style.Width(14), style.Height(14), style.TextColor(color), style.NoShrink(true))
		ui.Text(o.title).Style(style.FontSize(textSize(13)), style.TextColor(p.text), style.SingleLine(true), style.NoShrink(true))
		ui.Text(o.caption).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.Grow(1), style.MinWidth(0))
		if o.isDefault {
			ui.Text(locales.DefaultChip()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.NoShrink(true))
		}
		if selected {
			ui.Icon(lucide.Check()).Style(style.Width(14), style.Height(14), style.TextColor(p.text), style.NoShrink(true))
		}
	})
}

func (a *app) newSessionFooter(p *palette) {
	d := &a.newSession
	ui.Row().Style(style.NoShrink(true), style.Padding(12, 20), style.Gap(8), style.Align(style.Center), style.BorderColor(p.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Spacer()
		raisedButton(p, "cancel", nil, locales.Cancel()).Style(style.Padding(0, 16)).OnClick(a.act(func() {
			d.open = false
		}))
		action := live(a, func() string {
			if d.provider != "" {
				return locales.CreateSandbox()
			}
			options := a.kindOptions(d.place)
			i := max(0, slices.IndexFunc(options, func(o kindOption) bool { return o.kind == d.kind }))
			return options[i].action
		})
		b := components.Button("", components.ButtonPrimary).Key("open").Label(action).Style(style.Height(32), style.Padding(0, 16), style.Gap(6), style.Align(style.Center))
		b.Ref(&d.openButton)
		b.Disabled(live(a, func() bool { return d.provider != "" && !a.canCreateSandbox() }))
		b.Children(func() {
			ui.Text(action).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.SingleLine(true))
		})
		b.OnClick(a.act(a.openFromDialog))
		ui.Shortcut(0, ui.KeyEnter, a.act(a.openFromDialog))
	})
}

// confirmProd asks before connecting to a prod remote. Connecting starts the
// session; declining closes it unless it was restored, which stays unstarted.
func (a *app) confirmProd() {
	a.when(func() bool { return a.prodOpen }, func() {
		name := ""
		if s := a.prodAsk; s != nil {
			name = s.place.label()
		}
		components.AlertDialog(a.signalWhile(&a.prodOpen), components.AlertDialogOptions{
			Title: locales.ConnectToTitle(name), Message: locales.ProdMessage(name),
			ConfirmLabel: locales.Connect(), CancelLabel: locales.Cancel(),
			OnResult: func(result components.DialogResult) {
				s := a.prodAsk
				if s == nil {
					return
				}
				switch result {
				case components.DialogNone:
				case components.DialogConfirmed:
					a.prodAsk, s.confirmed = nil, true
					a.ensureStarted(s)
				case components.DialogCancelled:
					a.prodAsk = nil
					if !s.restored {
						a.closeSession(s)
					}
				}
			},
		})
	})
}
