package main

import (
	"mygo-terminal/locales"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
)

const (
	newSessionWidth  = 680
	newSessionList   = 248
	newSessionBody   = 452
	newSessionPad    = 16
	cardGap          = 8
	cardHeight       = 78
	detailInnerWidth = newSessionWidth - 2 - newSessionList - 2*newSessionPad
)

// newSessionDialog is the state of the New session dialog: the place and what
// to open there, and the folder.
type newSessionDialog struct {
	open   bool
	filter string
	place  place
	kind   string
	folder string
	// openButton is the primary button, which takes the focus when a place or
	// a card is chosen so that Enter opens.
	openButton ui.Element
}

// kindOption is something a session can run at a place, shown as a card.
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

// kindOptions are the cards of a place: its shells, the multiplexers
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
			options = append(options, kindOption{kind: sh.key(), icon: shellIcon(&sh), title: sh.Name, caption: filepath.Base(sh.Path), isDefault: sh.Default, action: locales.OpenShell(sh.Name)})
		}
	}
	options = append(options, a.muxOptions(pl)...)
	// With nothing else to open the card stays: the dialog needs one.
	if a.herdrMissing[pl.key()] && len(options) > 0 {
		return options
	}
	herdr.caption = locales.HerdrCaptionHere(pl.label())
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
		ui.Row().Style(style.Padding(newSessionPad, newSessionPad, 12, newSessionPad), style.Align(style.Start)).Children(func() {
			sheetHeader(p, locales.NewSession(), locales.NewSessionSubtitle()).Style(style.Grow(1))
			components.IconButton(lucide.X(), locales.Close(), components.IconButtonPlain).Key("close").OnClick(a.act(func() {
				d.open = false
			}))
		})
		ui.Column().Key("filter").Style(style.Padding(0, newSessionPad, 12, newSessionPad)).Children(func() {
			in := components.TextBox(mirror(a, &d.filter), components.TextBoxOptions{})
			in.Placeholder(locales.FilterPlaces()).Label(locales.FilterPlaces()).AutoFocus()
			in.Style(style.Height(32), style.Background(p.raised), style.Padding(0, 0, 0, 34))
			in.OnSubmit(func() { a.openFromDialog() })
			ui.Icon(lucide.Search()).Style(style.Width(14), style.Height(14), style.TextColor(p.textMuted), style.Position(style.Absolute), style.Left(newSessionPad+12), style.Top(9)).IgnoreInput(true)
		})
		ui.Box().Style(style.Height(1), style.Background(p.border))
		ui.Row().Style(style.Height(newSessionBody), style.Shrink(1), style.MinHeight(0), style.Align(style.Stretch)).Children(func() {
			a.placeList(p)
			a.newSessionDetail(p)
		})
		a.newSessionFooter(p)
	})
}

func (a *app) placeList(p *palette) {
	ui.ScrollView().Key("places").TrackScroll(a.scrollFor("new-session-places")).Style(style.Width(newSessionList), style.NoShrink(true), style.BorderColor(p.border), style.BorderWidth(0, 1, 0, 0)).Scrollbars(false).Children(func() {
		a.dynamic(func() {
			local, remotes := a.newSessionPlaces()
			ui.Column().Style(style.Padding(8), style.Gap(2)).Children(func() {
				for _, group := range []struct {
					title  string
					places []place
				}{{locales.PlacesLocal(), local}, {locales.PlacesRemotes(), remotes}} {
					if len(group.places) == 0 {
						continue
					}
					ui.Text(group.title).Style(style.FontSize(textSize(11)), style.TextColor(p.textSubtle), style.SingleLine(true), style.Padding(8, 12, 4))
					for _, pl := range group.places {
						a.placeRow(p, pl)
					}
				}
			})
		})
	})
}

func (a *app) placeRow(p *palette, pl place) {
	selected := pl.key() == a.newSession.place.key()
	row := ui.ButtonBase().Key(pl.key()).Style(style.Height(36), style.NoShrink(true), style.Padding(0, 12), style.Gap(10), style.Align(style.Center), style.Radius(radiusSm), style.Hover(style.Background(p.hover))).Label(pl.label()).AccessSelected(selected)
	if selected {
		row.Style(style.Background(p.raised))
	}
	row.OnClick(a.act(func() {
		a.selectPlace(pl)
		a.newSession.openButton.Focus()
	}))
	row.Children(func() {
		ui.Icon(placeIcon(pl)).Style(style.Width(14), style.Height(14), style.TextColor(p.text), style.NoShrink(true))
		ui.Text(pl.label()).Style(style.FontSize(textSize(13)), style.TextColor(p.text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Shrink(1))
		if r := pl.remote; r != nil && r.Label != "" {
			labelChip(p, r.Label)
		}
		ui.Spacer()
		if (pl.remote == nil || pl.remote.Herdr) && !a.herdrMissing[pl.key()] {
			ui.Icon(lucide.Bot()).Style(style.Width(12), style.Height(12), style.TextColor(p.textMuted), style.NoShrink(true))
		}
		stateDot(statusColor(p, a.placeStatus(pl)))
	})
}

func (a *app) newSessionDetail(p *palette) {
	d := &a.newSession
	ui.ScrollView().Key("detail").TrackScroll(a.scrollFor("new-session-detail")).Style(style.Grow(1), style.MinWidth(0)).Children(func() {
		ui.Column().Style(style.Padding(newSessionPad), style.Gap(16)).Children(func() {
			a.dynamic(func() {
				options := a.kindOptions(d.place)
				ui.Column().Style(style.Gap(2)).Children(func() {
					ui.Text(d.place.label()).Style(style.FontSize(textSize(13)), style.FontWeight(600), style.TextColor(p.text), style.SingleLine(true))
					ui.Text(a.placeCaption(d.place, options)).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
				})
				ui.Column().Style(style.Gap(8)).Children(func() {
					ui.Text(locales.OpenAs()).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.text))
					cols := 3
					if len(options) <= 2 {
						cols = 2
					}
					width := float32((detailInnerWidth - cardGap*(cols-1)) / cols)
					ui.Row().Key("cards").Style(style.Wrap(true), style.Gap(cardGap)).Children(func() {
						for _, o := range options {
							a.kindCard(p, o, width)
						}
					})
					a.detailHint(p)
				})
			})
			field(p, "folder", locales.FieldFolder(), mirror(a, &d.folder), func(in *components.TextBoxControl) {
				in.OnSubmit(func() { a.openFromDialog() })
			})
		})
	})
}

// placeCaption describes the place under its name.
func (a *app) placeCaption(pl place, options []kindOption) string {
	if r := pl.remote; r != nil {
		parts := []string{r.address()}
		if r.Label != "" {
			parts = append(parts, r.Label)
		}
		if r.Herdr {
			parts = append(parts, locales.HerdrEnabled())
		}
		return strings.Join(parts, " · ")
	}
	shells := len(options) - len(a.muxFound[pl.key()])
	if slices.ContainsFunc(options, func(o kindOption) bool { return o.kind == kindHerdr }) {
		shells--
	}
	return locales.LocalCaption(osName(), shells)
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

// detailHint is the line under the cards: where herdr is offered on a remote,
// or how many shells are hidden on this computer.
func (a *app) detailHint(p *palette) {
	hint := func(s string) ui.Element {
		return ui.Text(s).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
	}
	switch a.newSession.place.kind {
	case placeRemote:
		hint(locales.HerdrOffered()).Style(style.Wrap(true))
	case placeLocal:
		hidden := 0
		for _, sh := range a.shells {
			if sh.distro() == "" && a.hiddenShells[sh.key()] {
				hidden++
			}
		}
		if hidden == 0 {
			return
		}
		ui.Row().Style(style.Gap(4), style.Wrap(true)).Children(func() {
			hint(locales.HiddenShellsHint(hidden))
			link := ui.ButtonBase().Key("hidden-link").Label(locales.SettingsConnectionsLink())
			link.Children(func() { hint(locales.SettingsConnectionsLink()).Style(style.TextColor(p.text), style.Underline(true)) })
			link.OnClick(a.act(func() {
				a.newSession.open = false
				a.openSettings(pageConnections)
			}))
		})
	case placeWSL:
	}
}

func (a *app) kindCard(p *palette, o kindOption, width float32) {
	d := &a.newSession
	selected := o.kind == d.kind
	card := ui.ButtonBase().Key("kind:"+o.kind).Style(style.Width(width), style.Height(cardHeight), style.Padding(12), style.Radius(radiusSm), style.BorderWidth(1), style.Hover(style.Background(p.hover))).
		Role(ui.RoleRadio).Checked(selected).Label(o.title)
	if selected {
		card.Style(style.BorderColor(p.focusRing), style.Background(p.raised))
	} else {
		card.Style(style.BorderColor(p.border))
	}
	card.OnClick(a.act(func() {
		d.kind = o.kind
		d.openButton.Focus()
	}))
	card.Children(func() {
		ui.Column().Style(style.Width(style.Fill), style.Height(style.Fill), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Row().Style(style.Height(16), style.Align(style.Center), style.Margin(0, 0, 4, 0)).Children(func() {
				ui.Icon(o.icon).Style(style.Width(14), style.Height(14), style.TextColor(p.text), style.NoShrink(true))
				ui.Spacer()
				if o.isDefault {
					ui.Row().Style(style.Height(16), style.Padding(0, 6), style.Radius(radiusXs), style.Background(p.hover), style.Align(style.Center)).Children(func() {
						ui.Text(locales.DefaultChip()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
					})
				}
			})
			ui.Text(o.title).Style(style.FontSize(textSize(13)), style.FontWeight(500), style.TextColor(p.text), style.SingleLine(true), style.Ellipsis("…"))
			ui.Text(o.caption).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.Ellipsis("…"))
		})
	})
}

func (a *app) newSessionFooter(p *palette) {
	d := &a.newSession
	ui.Row().Style(style.Height(56), style.NoShrink(true), style.Padding(0, newSessionPad), style.Gap(8), style.Align(style.Center), style.BorderColor(p.border), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Text(locales.EnterToOpen()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
		ui.Spacer()
		raisedButton(p, "cancel", nil, locales.Cancel()).Style(style.Padding(0, 16)).OnClick(a.act(func() {
			d.open = false
		}))
		action := live(a, func() string {
			options := a.kindOptions(d.place)
			i := max(0, slices.IndexFunc(options, func(o kindOption) bool { return o.kind == d.kind }))
			return options[i].action
		})
		b := components.Button("", components.ButtonPrimary).Key("open").Label(action).Style(style.Height(32), style.Padding(0, 16), style.Gap(6), style.Align(style.Center))
		b.Ref(&d.openButton)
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
