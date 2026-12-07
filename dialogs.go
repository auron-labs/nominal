package main

import (
	"context"
	"mygo-terminal/locales"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/ui"
)

// addRemoteForm is the state of the Add remote sheet.
type addRemoteForm struct {
	// editing is the remote being edited; its zero value means a new one.
	editing                remote
	name, host, port, user string
	label                  string
	herdr                  bool
	projects               string
	password               bool
	identityFile, secret   string
	// busy is set while a test or an add connects; result is its outcome.
	busy   bool
	result string
	ok     bool
	// run counts the sheet's openings, so that a connection finishing after
	// the sheet closed or reopened is ignored.
	run int
}

func (a *app) openAddRemote() {
	a.addRemote = addRemoteForm{port: strconv.Itoa(defaultSSHPort), run: a.addRemote.run + 1}
	if u := os.Getenv("USER"); u != "" {
		a.addRemote.user = u
	} else if u := os.Getenv("USERNAME"); u != "" {
		a.addRemote.user = u
	}
	a.addOpen = true
}

// openEditRemote shows the sheet with r's settings. The saved password is not
// loaded: leaving the password empty keeps it.
func (a *app) openEditRemote(r remote) {
	a.addRemote = addRemoteForm{
		editing: r, name: r.Name, host: r.Host, port: strconv.Itoa(r.Port), user: r.User, label: r.Label, herdr: r.Herdr, projects: r.ProjectsPath,
		password: r.Auth == authPassword, identityFile: r.IdentityFile, run: a.addRemote.run + 1,
	}
	a.addOpen = true
}

// keepsPassword is whether saving leaves the saved password as it is.
func (f *addRemoteForm) keepsPassword() bool {
	return f.password && f.secret == "" && f.editing.Auth == authPassword
}

// remoteFromForm validates the form and returns the remote it describes, or
// the message to show.
func (a *app) remoteFromForm() (remote, string) {
	f := &a.addRemote
	r := remote{ID: f.editing.ID, HostKey: f.editing.HostKey, Label: f.label, Herdr: f.herdr, ProjectsPath: strings.TrimSpace(f.projects), Name: strings.TrimSpace(f.name), Host: strings.TrimSpace(f.host), User: strings.TrimSpace(f.user), Auth: authKey, IdentityFile: strings.TrimSpace(f.identityFile)}
	if f.password {
		r.Auth, r.IdentityFile = authPassword, ""
	}
	port, err := strconv.Atoi(strings.TrimSpace(f.port))
	r.Port = port
	if r.Host != f.editing.Host || r.Port != f.editing.Port {
		// A new address pins whichever key it presents; an unchanged one keeps
		// the key pinned when the remote was added.
		r.HostKey = ""
	}
	switch {
	case r.Name == "":
		return r, locales.NameRequired()
	case slices.ContainsFunc(a.remotes, func(o remote) bool { return strings.EqualFold(o.Name, r.Name) && o.ID != r.ID }):
		return r, locales.NameTaken()
	case r.Host == "" || strings.ContainsAny(r.Host, " \t/@"):
		return r, locales.HostRequired()
	case err != nil || port < 1 || port > 65535:
		return r, locales.PortInvalid()
	case r.User == "":
		return r, locales.UserRequired()
	case f.password && f.secret == "" && !f.keepsPassword():
		return r, locales.PasswordRequired()
	}
	return r, ""
}

// testRemote connects with the form's settings and shows how it went.
func (a *app) testRemote(save bool) {
	r, invalid := a.remoteFromForm()
	f := &a.addRemote
	if invalid != "" {
		f.result, f.ok = invalid, false
		return
	}
	f.busy, f.result = true, ""
	run, secret, keep := f.run, f.secret, f.keepsPassword()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), dialTimeout+storeTimeout)
		defer cancel()
		var d *dialed
		var dialErr, saveErr error
		password := secret
		if keep {
			password, saveErr = a.store.password(ctx, r.ID)
		}
		if saveErr == nil {
			if d, dialErr = dialRemote(ctx, r, sshCredentials{password: password}); dialErr == nil {
				_ = d.client.Close()
				r.HostKey = d.hostKey
				if save {
					r, saveErr = a.saveRemote(ctx, r, secret, keep)
				}
			}
		}
		a.update(func() {
			if !a.addOpen || a.addRemote.run != run {
				return
			}
			f := &a.addRemote
			f.busy = false
			switch {
			case dialErr != nil:
				f.result, f.ok = connectError(dialErr), false
			case saveErr != nil:
				f.ok = false
				a.report(saveErr)
			case save:
				a.putRemote(r)
				a.addOpen = false
			default:
				f.result, f.ok = locales.TestSucceeded(int(d.elapsed.Milliseconds()), d.hostKeyType, shortFingerprint(d.fingerprint)), true
			}
		})
	}()
}

// saveRemote stores a new remote, or the changes to an existing one. keep
// leaves an existing remote's saved password alone.
func (a *app) saveRemote(ctx context.Context, r remote, password string, keep bool) (remote, error) {
	if r.ID == 0 {
		return a.store.addRemote(ctx, r, password)
	}
	var replace *string
	if !keep {
		replace = &password
	}
	return r, a.store.updateRemote(ctx, r, replace)
}

func (a *app) browseIdentity() {
	run := a.addRemote.run
	go func() {
		dir := ""
		if home, err := os.UserHomeDir(); err == nil {
			dir = filepath.Join(home, ".ssh")
		}
		paths, err := mygo.Dialog.Open(mygo.OpenDialogOptions{Parent: a.win, Title: locales.IdentityFile(), DefaultPath: dir, ShowHiddenFiles: true})
		a.update(func() {
			if err != nil {
				a.report(err)
				return
			}
			if len(paths) > 0 && a.addRemote.run == run {
				a.addRemote.identityFile = paths[0]
			}
		})
	}()
}

func (a *app) removeRemote(r remote) {
	a.background(func(ctx context.Context) error { return a.store.removeRemote(ctx, r) }, func(err error) {
		if err != nil {
			a.report(err)
			return
		}
		a.remotes = slices.DeleteFunc(a.remotes, func(o remote) bool { return o.ID == r.ID })
		delete(a.remoteErr, r.ID)
	})
}

// dialogs builds the sheets over the window.
func (a *app) dialogs(c *ui.Context, p *palette) {
	ui.Column(c.Key("add-remote-sheet")).Children(func() { a.addRemoteSheet(c, p) })
	ui.Column(c.Key("remove-remote-sheet")).Children(func() { a.removeRemoteSheet(c, p) })
	ui.Column(c.Key("new-session-sheet")).Children(func() { a.newSessionSheet(c, p) })
	ui.Column(c.Key("command-palette")).Children(func() { a.paletteSheet(c, p) })
	ui.Column(c.Key("worktree-sheet")).Children(func() { a.worktreeSheet(c, p) })
	ui.Column(c.Key("herdr-question")).Children(func() { a.herdrQuestionSheet(c, p) })
	ui.Column(c.Key("keys-sheet")).Children(func() { a.keysSheet(c, p) })
	ui.Column(c.Key("ports-sheet")).Children(func() { a.portsSheet(c, p) })
	ui.Column(c.Key("pitchfork-sheet")).Children(func() { a.pitchforkSheet(c, p) })
	ui.Column(c.Key("license-sheet")).Children(func() { a.licenseSheet(c, p) })
	ui.Column(c.Key("close-busy")).Children(func() { a.confirmCloseBusy(c) })
	ui.Column(c.Key("prod-confirm")).Children(func() { a.confirmProd(c) })
}

// confirmCloseBusy asks before closing a tab, or a session, that something
// still runs in.
func (a *app) confirmCloseBusy(c *ui.Context) {
	ask := &a.closeAsk
	var title, message string
	switch {
	case ask.p != nil:
		title = locales.CloseBusyTitle(a.paneTitle(ask.p))
		message = locales.CloseBusyCommand()
		if ag := a.paneAgent(ask.p); atStake(ag) {
			message = closeAgentsMessage([]*herdrAgent{ag})
		}
	case ask.t != nil:
		title = locales.CloseBusyTitle(a.paneTitle(ask.t.panes[0]))
		message = locales.CloseBusyCommand()
		switch agents := a.agentsAtStake(ask.t); {
		case len(agents) > 0:
			message = closeAgentsMessage(agents)
		case ask.t.panes[0].muxID != "":
			message = locales.CloseMuxMessage(ask.s.kind)
		}
	case ask.s != nil:
		title, message = locales.CloseBusyTitle(ask.s.title()), locales.CloseBusySession(a.busyTabs(ask.s))
		if agents := a.agentsAtStake(ask.s.tabs...); len(agents) > 0 {
			message = closeAgentsMessage(agents)
		}
	}
	switch components.AlertDialog(c, &a.closeOpen, components.AlertDialogOptions{
		Title: title, Message: message,
		ConfirmLabel: locales.Close(), CancelLabel: locales.Cancel(),
	}) {
	case components.DialogConfirmed:
		switch {
		case ask.p != nil:
			a.removePane(ask.s, ask.t, ask.p)
		case ask.t != nil:
			a.removeTab(ask.s, ask.t)
		default:
			a.closeSession(ask.s)
		}
		ask.s, ask.t, ask.p = nil, nil, nil
	case components.DialogCancelled:
		ask.s, ask.t, ask.p = nil, nil, nil
	case components.DialogNone:
	}
}

// scrim darkens the window behind a modal panel while it is open.
func scrim(c *ui.Context, open bool) {
	if open {
		ui.Overlay(c, func() {
			ui.Box(c).Absolute().Left(0).Top(0).Right(0).Bottom(0).Background(ui.RGBA(0, 0, 0, 0.5)).IgnoreInput(true)
		})
	}
}

// sheet is the design's modal panel: the panel surface with a hairline, over
// a dark scrim.
func sheet(c *ui.Context, p *palette, open *bool, width float32, label string, build func()) {
	scrim(c, *open)
	components.Dialog(c, open, components.DialogOptions{Label: label}, func(panel ui.Element) {
		panel.Material(solid{p.panel}).Border(1, p.windowBorder).Radius(radiusMd).Width(width).Padding(24).Gap(16).NoShadow()
		build()
	})
}

// solid is a material of one opaque colour, for the sheet in place of
// Onevra's glass.
type solid struct{ color ui.Color }

func (s solid) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	p.Fill(box, s.color, radii[0])
}

func sheetHeader(c *ui.Context, p *palette, title, subtitle string) ui.Element {
	return ui.Column(c).Gap(2).Children(func() {
		ui.Text(c, title).FontWeight(600).TextColor(p.text).Role(ui.RoleHeading)
		if subtitle != "" {
			ui.Text(c, subtitle).FontSize(textSize(c, 11)).TextColor(p.textMuted).Wrap()
		}
	})
}

// field is a labelled text box of a sheet.
func field(c *ui.Context, p *palette, key, label string, value *string, build func(input ui.Element)) ui.Element {
	col := ui.Column(c.Key(key)).Gap(6)
	col.Children(func() {
		caption := ui.Text(c, label).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.text)
		input := components.TextBox(c, value, components.TextBoxOptions{}).Height(32).Background(p.raised).LabelledBy(caption)
		if build != nil {
			build(input)
		}
	})
	return col
}

func primaryButton(c *ui.Context, key, label string, icon *ui.SVG) ui.Element {
	b := components.Button(c.Key(key), "", components.ButtonPrimary).Label(label).Height(32).Padding(0, 16).Gap(6).AlignItems(ui.Center)
	b.Children(func() {
		if icon != nil {
			ui.Icon(c, icon).Size(14, 14)
		}
		ui.Text(c, label).FontSize(textSize(c, 11)).FontWeight(500).SingleLine()
	})
	return b
}

func (a *app) addRemoteSheet(c *ui.Context, p *palette) {
	f := &a.addRemote
	title, subtitle, action := locales.AddRemote(), locales.AddRemoteSubtitle(), locales.AddRemote()
	if f.editing.ID != 0 {
		title, subtitle, action = locales.EditRemote(), "", locales.Save()
	}
	sheet(c, p, &a.addOpen, 480, title, func() {
		sheetHeader(c, p, title, subtitle)
		field(c, p, "name", locales.FieldName(), &f.name, func(in ui.Element) { in.AutoFocus().Placeholder("staging-eu") })
		ui.Row(c).Gap(12).Children(func() {
			field(c, p, "host", locales.FieldHost(), &f.host, func(in ui.Element) { in.Placeholder("example.com") }).Grow(1)
			field(c, p, "port", locales.FieldPort(), &f.port, func(in ui.Element) { in.Keyboard(ui.KeyboardNumber) }).Width(88)
		})
		field(c, p, "user", locales.FieldUser(), &f.user, nil)
		a.labelField(c, p)
		herdrToggle(c, p, &f.herdr)
		if f.herdr {
			field(c, p, "projects", locales.FieldProjects(), &f.projects, func(in ui.Element) { in.Placeholder("~/code") })
		}
		ui.Column(c).Gap(6).Children(func() {
			ui.Text(c, locales.FieldAuth()).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.text)
			ui.Row(c.Key("auth")).Height(32).Padding(2).Gap(2).Radius(radiusSm).Background(p.chrome).Role(ui.RoleRadioGroup).Label(locales.FieldAuth()).Children(func() {
				for _, option := range []struct {
					password bool
					label    string
				}{{false, locales.AuthKey()}, {true, locales.AuthPassword()}} {
					on := f.password == option.password
					seg := ui.ButtonBase(c.Key(option.label)).Grow(1).FillHeight().Radius(3).Center().Role(ui.RoleRadio).Checked(on).Label(option.label)
					if on {
						seg.Background(p.hover)
					}
					seg.Children(func() {
						t := ui.Text(c, option.label).FontSize(textSize(c, 11))
						if on {
							t.FontWeight(500).TextColor(p.text)
						} else {
							t.TextColor(p.textMuted)
						}
					})
					if seg.Clicked() {
						f.password, f.result = option.password, ""
					}
				}
			})
		})
		if f.password {
			field(c, p, "password", locales.AuthPassword(), &f.secret, func(in ui.Element) {
				in.Password()
				if f.editing.Auth == authPassword {
					in.Placeholder(locales.PasswordKeepPlaceholder())
				}
			})
		} else {
			field(c, p, "identity", locales.IdentityFile(), &f.identityFile, func(in ui.Element) {
				in.Placeholder(locales.IdentityPlaceholder()).PaddingRight(84)
				browse := ui.ButtonBase(c.Key("browse")).Absolute().Right(5).Bottom(5).Height(22).Padding(0, 8).Radius(3).Center().Background(p.hover).Label(locales.Browse())
				browse.Children(func() { ui.Text(c, locales.Browse()).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.text) })
				if browse.Clicked() {
					a.browseIdentity()
				}
			})
		}
		if f.busy || f.result != "" {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				dot, text := p.connecting, locales.StatusConnecting()
				if !f.busy {
					dot, text = p.failed, f.result
					if f.ok {
						dot = p.connected
					}
				}
				ui.Box(c).Size(8, 8).Radius(4).Background(dot).Shrink(0)
				ui.Text(c, text).FontSize(textSize(c, 11)).TextColor(p.textMuted).Wrap().Role(ui.RoleStatus)
			})
		}
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			if raisedButton(c, p, "test", lucide.PlugZap(), locales.TestConnection()).Padding(0, 16).Disabled(f.busy).Clicked() {
				a.testRemote(false)
			}
			ui.Spacer(c)
			if primaryButton(c, "add", action, nil).Disabled(f.busy).Clicked() {
				a.testRemote(true)
			}
			if raisedButton(c, p, "cancel", nil, locales.Cancel()).Padding(0, 16).Clicked() {
				a.addOpen = false
			}
		})
	})
}

// labelField is the choice of the remote's environment label.
func (a *app) labelField(c *ui.Context, p *palette) {
	f := &a.addRemote
	labels := make([]string, len(remoteLabels))
	for i, l := range remoteLabels {
		labels[i] = l
		if l == "" {
			labels[i] = locales.LabelNone()
		}
	}
	choice := max(slices.Index(remoteLabels, f.label), 0)
	ui.Column(c.Key("label")).Gap(6).Children(func() {
		ui.Text(c, locales.FieldLabel()).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.text)
		segmentedTrack(c, p, "label", &choice, labels, locales.FieldLabel(), p.chrome, 32, 11)
		ui.Text(c, locales.LabelHint()).FontSize(textSize(c, 11)).TextColor(p.textMuted).Wrap()
	})
	f.label = remoteLabels[choice]
}

// herdrToggle is the card that turns herdr sessions on for the remote.
func herdrToggle(c *ui.Context, p *palette, on *bool) {
	ui.Row(c.Key("herdr")).Padding(12).Gap(12).AlignItems(ui.Center).Radius(radiusSm).Background(p.raised).Children(func() {
		ui.Icon(c, lucide.Bot()).Size(14, 14).TextColor(p.textMuted).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, locales.EnableHerdr()).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.text)
			ui.Text(c, locales.EnableHerdrCaption()).FontSize(textSize(c, 11)).TextColor(p.textMuted).Wrap()
		})
		settingsSwitch(c, p, on, locales.EnableHerdr())
	})
}

func (a *app) removeRemoteSheet(c *ui.Context, p *palette) {
	r := a.removing
	sheet(c, p, &a.removeOpen, 400, locales.RemoveRemote(r.Name), func() {
		message := locales.RemoveMessageKey(r.address())
		if r.Auth == authPassword {
			message = locales.RemoveMessagePassword(r.address())
		}
		sheetHeader(c, p, locales.RemoveTitle(r.Name), "")
		ui.Text(c, message).FontSize(textSize(c, 11)).TextColor(p.textMuted).Wrap().MarginTop(-12)
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if primaryButton(c, "remove", locales.Remove(), lucide.Trash()).AutoFocus().Clicked() {
				a.removeOpen = false
				a.removeRemote(r)
			}
			if raisedButton(c, p, "cancel", nil, locales.Cancel()).Padding(0, 16).Clicked() {
				a.removeOpen = false
			}
		})
	})
}

// raisedButton is the design's secondary button: a raised face with an icon
// and a caption.
func raisedButton(c *ui.Context, p *palette, key string, icon *ui.SVG, label string) ui.Element {
	b := components.Button(c.Key(key), "", components.ButtonSecondary).Label(label).Height(32).Padding(0, 12).Gap(6).AlignItems(ui.Center)
	b.Children(func() {
		if icon != nil {
			ui.Icon(c, icon).Size(14, 14).TextColor(p.text)
		}
		ui.Text(c, label).FontSize(textSize(c, 11)).FontWeight(500).TextColor(p.text).SingleLine()
	})
	return b
}
