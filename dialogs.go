package main

import (
	"context"
	"errors"
	"nominal/locales"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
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
	a.changed()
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
	traced, finish := a.track(context.Background(), "test ssh connection")
	go func() {
		ctx, cancel := context.WithTimeout(traced, dialTimeout+storeTimeout)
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
			defer finish(errors.Join(dialErr, saveErr))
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
	a.background("remove remote", func(ctx context.Context) error { return a.store.removeRemote(ctx, r) }, func(err error) {
		if err != nil {
			a.report(err)
			return
		}
		a.remotes = slices.DeleteFunc(a.remotes, func(o remote) bool { return o.ID == r.ID })
		delete(a.remoteErr, r.ID)
		// A sandbox whose remote was removed stays, to be set up again or deleted.
		for i := range a.sbx.list {
			if a.sbx.list[i].RemoteID == r.ID {
				a.sbx.list[i].RemoteID, a.sbx.list[i].Ready = 0, false
			}
		}
	})
}

// dialogs builds the sheets over the window.
func (a *app) dialogs(p *palette) {
	ui.Column().Key("add-remote-sheet").Children(func() { a.addRemoteSheet(p) })
	ui.Column().Key("remove-remote-sheet").Children(func() { a.removeRemoteSheet(p) })
	ui.Column().Key("import-connections-sheet").Children(func() { a.importSheet(p) })
	ui.Column().Key("new-session-sheet").Children(func() { a.newSessionSheet(p) })
	ui.Column().Key("command-palette").Children(func() { a.paletteSheet(p) })
	ui.Column().Key("worktree-sheet").Children(func() { a.worktreeSheet(p) })
	ui.Column().Key("herdr-question").Children(func() { a.herdrQuestionSheet(p) })
	ui.Column().Key("keys-sheet").Children(func() { a.keysSheet(p) })
	ui.Column().Key("ports-sheet").Children(func() { a.portsSheet(p) })
	ui.Column().Key("pitchfork-sheet").Children(func() { a.pitchforkSheet(p) })
	ui.Column().Key("license-sheet").Children(func() { a.licenseSheet(p) })
	ui.Column().Key("close-busy").Children(func() { a.confirmCloseBusy() })
	ui.Column().Key("prod-confirm").Children(func() { a.confirmProd() })
	ui.Column().Key("paste-image").Children(func() { a.pasteImageSheet(p) })
	ui.Column().Key("delete-sandbox-sheet").Children(func() { a.deleteSandboxSheet(p) })
	ui.Column().Key("sudo-sheet").Children(func() { a.sudoSheet(p) })
	ui.Column().Key("conflict-sheet").Children(func() { a.conflictSheet(p) })
	ui.Column().Key("compare-sheet").Children(func() { a.compareSheet(p) })
	ui.Column().Key("new-file-sheet").Children(func() { a.newFileSheet(p) })
	ui.Column().Key("discard-file").Children(func() { a.confirmDiscard() })
	ui.Column().Key("quit-unsaved").Children(func() { a.confirmQuit() })
}

// pasteImageSheet asks how a pane of another system gets a pasted image.
func (a *app) pasteImageSheet(p *palette) {
	a.sheet(p, &a.pasteOpen, 400, locales.PasteImageTitle, func() {
		sheetHeader(p, locales.PasteImageTitle(), "")
		ui.Text(locales.PasteImageMessage(a.pasteAsk.p.session.place.label())).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.Margin(-12, 0, 0, 0))
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			primaryButton("upload", locales.UploadImage(), nil).AutoFocus().OnClick(a.act(func() { a.answerPaste(false) }))
			raisedButton(p, "base64", nil, locales.PasteBase64()).OnClick(a.act(func() { a.answerPaste(true) }))
			raisedButton(p, "cancel", nil, locales.Cancel()).OnClick(a.act(func() { a.pasteOpen, a.focusTerminal = false, true }))
		})
	})
}

// confirmCloseBusy asks before closing a tab, or a session, that something
// still runs in.
func (a *app) confirmCloseBusy() {
	a.when(func() bool { return a.closeOpen }, func() {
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
			case tabUnsaved(ask.t) > 0:
				message = locales.UnsavedFiles(tabUnsaved(ask.t))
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
			if n := sessionUnsaved(ask.s); n > 0 {
				message = locales.UnsavedFiles(n)
			}
		}
		components.AlertDialog(a.signalWhile(&a.closeOpen), components.AlertDialogOptions{
			Title: title, Message: message,
			ConfirmLabel: locales.Close(), CancelLabel: locales.Cancel(),
			OnResult: func(result components.DialogResult) {
				switch result {
				case components.DialogNone, components.DialogCancelled:
				case components.DialogConfirmed:
					switch {
					case ask.p != nil:
						a.removePane(ask.s, ask.t, ask.p)
					case ask.t != nil:
						a.removeTab(ask.s, ask.t)
					default:
						a.closeSession(ask.s)
					}
				}
				ask.s, ask.t, ask.p = nil, nil, nil
			},
		})
	})
}

// signalWhile is a signal true while open shows, false as the dialog sets it:
// open takes what the dialog chose.
func (a *app) signalWhile(open *bool) *ui.Signal[bool] {
	sig := ui.NewSignal(true)
	ui.Watch(sig.Get, func(on, _ bool) {
		if !on && *open {
			*open = false
			a.changed()
		}
	})
	return sig
}

// openSignal is open as a signal, kept in step with it both ways: one the
// dialog sets, as Escape closes it, and one the app sets.
func (a *app) openSignal(open *bool) *ui.Signal[bool] {
	sig := ui.NewSignal(*open)
	ui.Watch(func() bool {
		a.rev.Get()
		return *open
	}, func(on, _ bool) {
		if sig.Peek() != on {
			sig.Set(on)
		}
	})
	ui.Watch(sig.Get, func(on, _ bool) {
		if *open != on {
			*open = on
			a.changed()
		}
	})
	return sig
}

// mirror is v as a signal, written back to it as it changes.
func mirror[T comparable](a *app, v *T) *ui.Signal[T] {
	sig := ui.NewSignal(*v)
	ui.Watch(sig.Get, func(x, _ T) {
		if *v != x {
			*v = x
			a.changed()
		}
	})
	return sig
}

// sheet is the design's modal panel: the panel surface with a hairline,
// shown while open. Its label and content are made each time it opens.
func (a *app) sheet(p *palette, open *bool, width float32, label func() string, build func()) {
	a.when(func() bool { return *open }, func() {
		sig := ui.NewSignal(true)
		ui.Watch(sig.Get, func(on, _ bool) {
			if !on && *open {
				*open = false
				a.changed()
			}
		})
		components.Dialog(sig, components.DialogOptions{Label: label()}, func(panel ui.Element) {
			panel.Material(solid{p.panel}).Style(style.Padding(24), style.Gap(16), style.Width(width), style.Radius(radiusMd), style.BorderWidth(1), style.BorderColor(p.windowBorder), style.Shadow(style.BoxShadow{}))
			build()
		})
	})
}

// solid is a material of one opaque colour, for the sheet in place of
// Onevra's glass.
type solid struct{ color style.Color }

func (s solid) PaintMaterial(p *ui.Painter, box ui.Rect, radii [4]float32) {
	p.Fill(box, s.color, radii[0])
}

func sheetHeader(p *palette, title, subtitle string) {
	ui.Column().Style(style.Gap(2)).Children(func() {
		ui.Text(title).Style(style.FontWeight(600), style.TextColor(p.text)).Role(ui.RoleHeading)
		if subtitle != "" {
			ui.Text(subtitle).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
		}
	})
}

// field is a labelled text box of a sheet.
func field(p *palette, key, label string, value *ui.Signal[string], build func(input *components.TextBoxControl)) ui.Element {
	col := ui.Column().Key(key).Style(style.Gap(6))
	col.Children(func() {
		caption := ui.Text(label).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.text))
		input := components.TextBox(value, components.TextBoxOptions{})
		input.LabelledBy(caption)
		input.Style(style.Height(32), style.Background(p.raised))
		if build != nil {
			build(input)
		}
	})
	return col
}

func primaryButton(key, label string, icon *ui.SVG) ui.Element {
	b := components.Button("", components.ButtonPrimary).Key(key).Label(label).Style(style.Height(32), style.Padding(0, 16), style.Gap(6), style.Align(style.Center))
	b.Children(func() {
		if icon != nil {
			ui.Icon(icon).Style(style.Width(14), style.Height(14))
		}
		ui.Text(label).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.SingleLine(true))
	})
	return b
}

func (a *app) addRemoteSheet(p *palette) {
	f := &a.addRemote
	a.sheet(p, &a.addOpen, 480, func() string {
		if f.editing.ID != 0 {
			return locales.EditRemote()
		}
		return locales.AddRemote()
	}, func() {
		title, subtitle, action := locales.AddRemote(), locales.AddRemoteSubtitle(), locales.AddRemote()
		if f.editing.ID != 0 {
			title, subtitle, action = locales.EditRemote(), "", locales.Save()
		}
		sheetHeader(p, title, subtitle)
		field(p, "name", locales.FieldName(), mirror(a, &f.name), func(in *components.TextBoxControl) {
			in.AutoFocus().Placeholder("staging-eu")
		})
		ui.Row().Style(style.Gap(12)).Children(func() {
			field(p, "host", locales.FieldHost(), mirror(a, &f.host), func(in *components.TextBoxControl) { in.Placeholder("example.com") }).Style(style.Grow(1))
			field(p, "port", locales.FieldPort(), mirror(a, &f.port), nil).Style(style.Width(88))
		})
		field(p, "user", locales.FieldUser(), mirror(a, &f.user), nil)
		a.labelField(p)
		a.herdrToggle(p)
		a.when(func() bool { return f.herdr }, func() {
			field(p, "projects", locales.FieldProjects(), mirror(a, &f.projects), func(in *components.TextBoxControl) { in.Placeholder("~/code") })
		})
		a.authField(p)
		a.dynamic(func() {
			if f.busy || f.result != "" {
				ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
					dot, text := p.connecting, locales.StatusConnecting()
					if !f.busy {
						dot, text = p.failed, f.result
						if f.ok {
							dot = p.connected
						}
					}
					ui.Box().Style(style.Width(8), style.Height(8), style.Radius(4), style.Background(dot), style.NoShrink(true))
					ui.Text(text).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted)).Role(ui.RoleStatus)
				})
			}
		})
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			raisedButton(p, "test", lucide.PlugZap(), locales.TestConnection()).Style(style.Padding(0, 16)).Disabled(live(a, func() bool { return f.busy })).OnClick(a.act(func() {
				a.testRemote(false)
			}))
			ui.Spacer()
			primaryButton("add", action, nil).Disabled(live(a, func() bool { return f.busy })).OnClick(a.act(func() {
				a.testRemote(true)
			}))
			raisedButton(p, "cancel", nil, locales.Cancel()).Style(style.Padding(0, 16)).OnClick(a.act(func() {
				a.addOpen = false
			}))
		})
	})
}

// authField is the choice of a password or a key, and the field for it.
func (a *app) authField(p *palette) {
	f := &a.addRemote
	password := mirror(a, &f.password)
	ui.Column().Style(style.Gap(6)).Children(func() {
		ui.Text(locales.FieldAuth()).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.text))
		a.dynamic(func() {
			ui.Row().Key("auth").Style(style.Height(32), style.Padding(2), style.Gap(2), style.Radius(radiusSm), style.Background(p.chrome)).Role(ui.RoleRadioGroup).Label(locales.FieldAuth()).Children(func() {
				for _, option := range []struct {
					password bool
					label    string
				}{{false, locales.AuthKey()}, {true, locales.AuthPassword()}} {
					on := f.password == option.password
					seg := ui.ButtonBase().Key(option.label).Style(style.Grow(1), style.Height(style.Fill), style.Radius(3), style.Align(style.Center), style.Justify(style.Center), style.Hover(style.Background(p.hover))).Role(ui.RoleRadio).Checked(on).Label(option.label)
					if on {
						seg.Style(style.Background(p.hover))
					}
					seg.Children(func() {
						t := ui.Text(option.label).Style(style.FontSize(textSize(11)))
						if on {
							t.Style(style.FontWeight(500), style.TextColor(p.text))
						} else {
							t.Style(style.TextColor(p.textMuted))
						}
					})
					seg.OnClick(func() {
						password.Set(option.password)
						f.result = ""
						a.changed()
					})
				}
			})
		})
	})
	a.when(password.Get, func() {
		field(p, "password", locales.AuthPassword(), mirror(a, &f.secret), func(in *components.TextBoxControl) {
			in.Password(true)
			if f.editing.Auth == authPassword {
				in.Placeholder(locales.PasswordKeepPlaceholder())
			}
		})
	}, func() {
		field(p, "identity", locales.IdentityFile(), mirror(a, &f.identityFile), func(in *components.TextBoxControl) {
			in.Placeholder(locales.IdentityPlaceholder()).Style(style.Padding(0, 84, 0, 0))
			browse := ui.ButtonBase().Key("browse").Style(style.Position(style.Absolute), style.Right(5), style.Bottom(5), style.Height(22), style.Padding(0, 8), style.Radius(3), style.Align(style.Center), style.Justify(style.Center), style.Background(p.hover)).Label(locales.Browse())
			browse.Children(func() {
				ui.Text(locales.Browse()).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.text))
			})
			browse.OnClick(a.act(a.browseIdentity))
		})
	})
}

// labelField is the choice of the remote's environment label.
func (a *app) labelField(p *palette) {
	f := &a.addRemote
	labels := make([]string, len(remoteLabels))
	for i, l := range remoteLabels {
		labels[i] = l
		if l == "" {
			labels[i] = locales.LabelNone()
		}
	}
	choice := ui.NewSignal(max(slices.Index(remoteLabels, f.label), 0))
	ui.Watch(choice.Get, func(i, _ int) {
		if i >= 0 && i < len(remoteLabels) {
			f.label = remoteLabels[i]
		}
	})
	ui.Column().Key("label").Style(style.Gap(6)).Children(func() {
		ui.Text(locales.FieldLabel()).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.text))
		segmentedTrack(p, "label", choice, labels, locales.FieldLabel(), p.chrome, 32, 11)
		ui.Text(locales.LabelHint()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
	})
}

// herdrToggle is the card that turns herdr sessions on for the remote.
func (a *app) herdrToggle(p *palette) {
	f := &a.addRemote
	ui.Row().Key("herdr").Style(style.Padding(12), style.Gap(12), style.Align(style.Center), style.Radius(radiusSm), style.Background(p.raised)).Children(func() {
		ui.Icon(lucide.Bot()).Style(style.Width(14), style.Height(14), style.TextColor(p.textMuted), style.NoShrink(true))
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(locales.EnableHerdr()).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.text))
			ui.Text(locales.EnableHerdrCaption()).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted))
		})
		settingsSwitch(p, mirror(a, &f.herdr), locales.EnableHerdr())
	})
}

func (a *app) removeRemoteSheet(p *palette) {
	a.sheet(p, &a.removeOpen, 400, func() string { return locales.RemoveRemote(a.removing.Name) }, func() {
		r := a.removing
		message := locales.RemoveMessageKey(r.address())
		if r.Auth == authPassword {
			message = locales.RemoveMessagePassword(r.address())
		}
		sheetHeader(p, locales.RemoveTitle(r.Name), "")
		ui.Text(message).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.Margin(-12, 0, 0, 0))
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			primaryButton("remove", locales.Remove(), lucide.Trash()).AutoFocus().OnClick(a.act(func() {
				a.removeOpen = false
				a.removeRemote(r)
			}))
			raisedButton(p, "cancel", nil, locales.Cancel()).Style(style.Padding(0, 16)).OnClick(a.act(func() {
				a.removeOpen = false
			}))
		})
	})
}

// raisedButton is the design's secondary button: a raised face with an icon
// and a caption.
func raisedButton(p *palette, key string, icon *ui.SVG, label string) ui.Element {
	b := components.Button("", components.ButtonSecondary).Key(key).Label(label).Style(style.Height(32), style.Padding(0, 16), style.Gap(6), style.Align(style.Center))
	b.Children(func() {
		if icon != nil {
			ui.Icon(icon).Style(style.Width(14), style.Height(14), style.TextColor(p.text))
		}
		ui.Text(label).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.text), style.SingleLine(true))
	})
	return b
}
