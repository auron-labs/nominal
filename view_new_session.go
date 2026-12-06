package main

import (
	"mygo-terminal/locales"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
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
	openButton ui.Handle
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

func (a *app) newSessionSheet(c *ui.Context, p *palette) {
	d := &a.newSession
	scrim(c, d.open)
	// Enter in a text box is its own, so the boxes report it.
	var submitted bool
	components.Dialog(c, &d.open, components.DialogOptions{Label: locales.NewSession()}, func(panel ui.Element) {
		panel.Material(solid{p.panel}).Border(1, p.windowBorder).Radius(radiusMd).Width(newSessionWidth).Padding(0).Gap(0).Clip().NoShadow()
		ui.Row(c).Padding(newSessionPad, newSessionPad, 12, newSessionPad).AlignItems(ui.Start).Children(func() {
			sheetHeader(c, p, locales.NewSession(), locales.NewSessionSubtitle()).Grow(1)
			if components.IconButton(c.Key("close"), lucide.X(), locales.Close(), components.IconButtonPlain).Size(28, 28).Clicked() {
				d.open = false
			}
		})
		ui.Column(c.Key("filter")).Padding(0, newSessionPad, 12, newSessionPad).Children(func() {
			in := components.TextBox(c, &d.filter, components.TextBoxOptions{}).Height(32).Background(p.raised).PaddingLeft(34).
				Placeholder(locales.FilterPlaces()).Label(locales.FilterPlaces()).AutoFocus()
			submitted = in.Submitted()
			ui.Icon(c, lucide.Search()).Size(14, 14).TextColor(p.textMuted).Absolute().Left(newSessionPad + 12).Top(9).IgnoreInput(true)
		})
		ui.Box(c).Height(1).Background(p.border)
		ui.Row(c).Height(newSessionBody).Shrink(1).MinHeight(0).AlignItems(ui.Stretch).Children(func() {
			a.placeList(c, p)
			submitted = submitted || a.newSessionDetail(c, p)
		})
		a.newSessionFooter(c, p, submitted)
	})
}

func (a *app) placeList(c *ui.Context, p *palette) {
	local, remotes := a.newSessionPlaces()
	ui.Scroll(c).Width(newSessionList).Shrink(0).BorderWidth(0, 1, 0, 0).BorderColor(p.border).Scrollbars(false).Children(func() {
		ui.Column(c).Padding(8).Gap(2).Children(func() {
			for _, group := range []struct {
				title  string
				places []place
			}{{locales.PlacesLocal(), local}, {locales.PlacesRemotes(), remotes}} {
				if len(group.places) == 0 {
					continue
				}
				ui.Text(c, group.title).FontSize(textSize(c, 11)).TextColor(p.textSubtle).Padding(8, 12, 4).SingleLine()
				for _, pl := range group.places {
					a.placeRow(c, p, pl)
				}
			}
		})
	})
}

func (a *app) placeRow(c *ui.Context, p *palette, pl place) {
	selected := pl.key() == a.newSession.place.key()
	row := ui.ButtonBase(c.Key(pl.key())).Height(36).Shrink(0).Padding(0, 12).Gap(10).AlignItems(ui.Center).Radius(radiusSm).Label(pl.label()).AccessSelected(selected)
	switch {
	case selected:
		row.Background(p.raised)
	case row.Hovered():
		row.Background(p.hover)
	}
	if row.Clicked() {
		a.selectPlace(pl)
		a.newSession.openButton.Focus()
	}
	row.Children(func() {
		ui.Icon(c, placeIcon(pl)).Size(14, 14).TextColor(p.text).Shrink(0)
		ui.Text(c, pl.label()).FontSize(textSize(c, 13)).TextColor(p.text).SingleLine().Ellipsis("…").MinWidth(0).Shrink(1)
		if r := pl.remote; r != nil && r.Label != "" {
			labelChip(c, p, r.Label)
		}
		ui.Spacer(c)
		if (pl.remote == nil || pl.remote.Herdr) && !a.herdrMissing[pl.key()] {
			ui.Icon(c, lucide.Bot()).Size(12, 12).TextColor(p.textMuted).Shrink(0)
		}
		stateDot(c, statusColor(p, a.placeStatus(pl)))
	})
}

func (a *app) newSessionDetail(c *ui.Context, p *palette) (submitted bool) {
	d := &a.newSession
	options := a.kindOptions(d.place)
	ui.Scroll(c.Key("detail")).Grow(1).MinWidth(0).Children(func() {
		ui.Column(c).Padding(newSessionPad).Gap(16).Children(func() {
			ui.Column(c).Gap(2).Children(func() {
				ui.Text(c, d.place.label()).FontSize(textSize(c, 13)).FontWeight(600).TextColor(p.text).SingleLine()
				ui.Text(c, a.placeCaption(d.place, options)).FontSize(textSize(c, 11)).TextColor(p.textMuted).Wrap()
			})
			ui.Column(c).Gap(8).Children(func() {
				ui.Text(c, locales.OpenAs()).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.text)
				cols := 3
				if len(options) <= 2 {
					cols = 2
				}
				width := float32((detailInnerWidth - cardGap*(cols-1)) / cols)
				ui.Row(c.Key("cards")).Wrap().Gap(cardGap).Children(func() {
					for _, o := range options {
						a.kindCard(c, p, o, width)
					}
				})
				a.detailHint(c, p)
			})
			field(c, p, "folder", locales.FieldFolder(), &d.folder, func(in ui.Element) { submitted = in.Submitted() })
		})
	})
	return submitted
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
func (a *app) detailHint(c *ui.Context, p *palette) {
	hint := func(s string) ui.Element {
		return ui.Text(c, s).FontSize(textSize(c, 11)).TextColor(p.textMuted)
	}
	switch a.newSession.place.kind {
	case placeRemote:
		hint(locales.HerdrOffered()).Wrap()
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
		ui.Row(c).Gap(4).Wrap().Children(func() {
			hint(locales.HiddenShellsHint(hidden))
			link := ui.ButtonBase(c.Key("hidden-link")).Label(locales.SettingsConnectionsLink())
			link.Children(func() { hint(locales.SettingsConnectionsLink()).TextColor(p.text).Underline() })
			if link.Clicked() {
				a.newSession.open = false
				a.openSettings(pageConnections)
			}
		})
	case placeWSL:
	}
}

func (a *app) kindCard(c *ui.Context, p *palette, o kindOption, width float32) {
	d := &a.newSession
	selected := o.kind == d.kind
	card := ui.ButtonBase(c.Key("kind:"+o.kind)).Width(width).Height(cardHeight).Padding(12).Radius(radiusSm).Border(1, p.border).
		Role(ui.RoleRadio).Checked(selected).Label(o.title)
	switch {
	case selected:
		card.BorderColor(p.focusRing).Background(p.raised)
	case card.Hovered():
		card.Background(p.hover)
	}
	if card.Clicked() {
		d.kind = o.kind
		d.openButton.Focus()
	}
	card.Children(func() {
		ui.Column(c).Fill().MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).Height(16).AlignItems(ui.Center).Margin(0, 0, 4, 0).Children(func() {
				ui.Icon(c, o.icon).Size(14, 14).TextColor(p.text).Shrink(0)
				ui.Spacer(c)
				if o.isDefault {
					ui.Row(c).Height(16).Padding(0, 6).Radius(radiusXs).Background(p.hover).AlignItems(ui.Center).Children(func() {
						ui.Text(c, locales.DefaultChip()).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
					})
				}
			})
			ui.Text(c, o.title).FontSize(textSize(c, 13)).FontWeight(500).TextColor(p.text).SingleLine().Ellipsis("…")
			ui.Text(c, o.caption).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine().Ellipsis("…")
		})
	})
}

func (a *app) newSessionFooter(c *ui.Context, p *palette, submitted bool) {
	d := &a.newSession
	options := a.kindOptions(d.place)
	i := max(0, slices.IndexFunc(options, func(o kindOption) bool { return o.kind == d.kind }))
	d.kind = options[i].kind
	ui.Row(c).Height(56).Shrink(0).Padding(0, newSessionPad).Gap(8).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(p.border).Children(func() {
		ui.Text(c, locales.EnterToOpen()).FontSize(textSize(c, 11)).TextColor(p.textMuted).SingleLine()
		ui.Spacer(c)
		if raisedButton(c, p, "cancel", nil, locales.Cancel()).Padding(0, 16).Clicked() {
			d.open = false
		}
		clicked := primaryButton(c, "open", options[i].action, nil).Bind(&d.openButton).Clicked()
		if clicked || submitted || c.Shortcut(0, ui.KeyEnter) {
			a.openFromDialog()
		}
	})
}

// confirmProd asks before connecting to a prod remote. Connecting starts the
// session; declining closes it unless it was restored, which stays unstarted.
func (a *app) confirmProd(c *ui.Context) {
	s := a.prodAsk
	var name string
	if s != nil {
		name = s.place.label()
	}
	switch components.AlertDialog(c, &a.prodOpen, components.AlertDialogOptions{
		Title: locales.ConnectToTitle(name), Message: locales.ProdMessage(name),
		ConfirmLabel: locales.Connect(), CancelLabel: locales.Cancel(),
	}) {
	case components.DialogConfirmed:
		a.prodAsk, s.confirmed = nil, true
		a.ensureStarted(s)
	case components.DialogCancelled:
		a.prodAsk = nil
		if !s.restored {
			a.closeSession(s)
		}
	case components.DialogNone:
	}
}
