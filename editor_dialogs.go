package main

import (
	"context"
	"errors"
	"io/fs"
	"nominal/locales"
	"os/user"
	"runtime"
	"strings"
	"time"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
	codeedit "github.com/auron-labs/mygo/ui/editor"
)

// sudoSave is a save that needs root, waiting for the password.
type sudoSave struct {
	pane     *pane
	file     *editorFile
	check    bool
	password string
	busy     bool
	err      string
}

// editorConflict is a save that found the file changed on disk since it was
// read: what is there now, and when it changed.
type editorConflict struct {
	pane   *pane
	file   *editorFile
	server []byte
	stat   fileStat
	diff   *codeedit.DiffState
}

// newFileForm asks the name of a file to make in an editor's folder.
type newFileForm struct {
	pane *pane
	name string
	busy bool
	err  string
}

// sudoAvailable is whether saving as root is offered at the pane's place:
// everywhere sudo is, which Windows isn't.
func sudoAvailable(p *pane) bool { return p.remote() != nil || runtime.GOOS != "windows" }

// askSudo saves f as root: at once where sudo needs no password, else after
// asking for it.
func (a *app) askSudo(p *pane, f *editorFile) { a.askSudoChecked(p, f, true) }

func (a *app) askSudoChecked(p *pane, f *editorFile, check bool) {
	switch {
	case f.st == nil || f.saving:
		return
	case !sudoAvailable(p):
		a.failure = locales.ReadOnlyFile()
		return
	case p.status != statusConnected:
		f.pending = true
		return
	}
	client := p.client
	f.saving = true
	a.background("check sudo", func(ctx context.Context) error {
		needs := sudoNeedsPassword(ctx, client)
		a.update(func() { //nolint:contextcheck // runs on the main thread, not under the background work's context
			f.saving = false
			if !needs {
				a.writeEditorFile(p, f, writeMode{check: check, sudo: true})
				return
			}
			a.sudo = sudoSave{pane: p, file: f, check: check}
			a.sudoOpen = true
		})
		return nil
	}, func(error) {})
}

// sudoFailed shows why a save as root failed: in the password sheet while
// it is open.
func (a *app) sudoFailed(err error) {
	if !a.sudoOpen {
		a.report(err)
		return
	}
	a.sudo.busy = false
	a.sudo.err = err.Error()
	if strings.Contains(a.sudo.err, "incorrect password") || strings.Contains(a.sudo.err, "Sorry, try again") {
		a.sudo.err = locales.WrongPassword()
	}
}

func (a *app) sudoDone() {
	a.sudoOpen = false
	a.sudo = sudoSave{}
}

// sudoUser is the account sudo asks the password of.
func sudoUser(p *pane) string {
	if r := p.remote(); r != nil {
		return r.User
	}
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return ""
}

func (a *app) sudoSheet(p *palette) {
	a.sheet(p, &a.sudoOpen, 400, func() string { return locales.SudoTitle(a.sudo.file.name()) }, func() {
		sv := &a.sudo
		sheetHeader(p, locales.SudoTitle(sv.file.name()), locales.SudoSubtitle(sudoUser(sv.pane), sv.pane.session.place.label()))
		submit := func() {
			if sv.busy || sv.password == "" {
				return
			}
			sv.busy, sv.err = true, ""
			a.writeEditorFile(sv.pane, sv.file, writeMode{check: sv.check, sudo: true, password: sv.password})
		}
		field(p, "sudo-password", locales.AuthPassword(), mirror(a, &sv.password), func(in *components.TextBoxControl) {
			in.Password(true).AutoFocus().OnSubmit(a.act(submit))
		})
		a.when(func() bool { return sv.err != "" }, func() {
			ui.Text(live(a, func() string { return sv.err })).Style(style.FontSize(textSize(11)), style.TextColor(p.failed))
		})
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			raisedButton(p, "cancel", nil, locales.Cancel()).OnClick(a.act(a.sudoDone))
			a.dynamic(func() {
				label := locales.Save()
				if sv.busy {
					label = locales.Saving()
				}
				primaryButton("save", label, nil).Disabled(sv.busy).OnClick(a.act(submit))
			})
		})
	})
}

// showConflict asks what to do about a save whose file changed on disk.
func (a *app) showConflict(p *pane, f *editorFile, server []byte, st fileStat) {
	a.conflict = editorConflict{pane: p, file: f, server: server, stat: st}
	a.conflictOpen = true
}

// overwrite saves the user's version over the one on disk.
func (a *app) overwrite() {
	c := a.conflict
	a.conflictOpen, a.compareOpen = false, false
	if !c.file.writable {
		a.askSudoChecked(c.pane, c.file, false)
		return
	}
	a.writeEditorFile(c.pane, c.file, writeMode{})
}

// takeServerVersion replaces the user's changes with the file on disk.
func (a *app) takeServerVersion() {
	c := a.conflict
	a.conflictOpen, a.compareOpen = false, false
	f := c.file
	f.st.Buffer.Reset(string(c.server))
	f.disk, f.size, f.mod = c.server, c.stat.size, c.stat.mod
	a.readEditorGit(c.pane)
}

// compare shows the file on disk beside the user's version, which stays
// editable.
func (a *app) compare() {
	c := &a.conflict
	c.diff = &codeedit.DiffState{Old: codeedit.NewBuffer(string(c.server)), New: c.file.st.Buffer, Editable: true, Inline: codeedit.DiffInlineWordAlt}
	a.conflictOpen, a.compareOpen = false, true
}

// changeCounts counts the hunks between two texts, and the lines added and
// deleted in them.
func changeCounts(from, to []byte) (hunks, added, deleted int) {
	patch := codeedit.DiffPatch("", "", string(from), string(to))
	for _, h := range patch.Hunks {
		for _, l := range h.Lines {
			switch {
			case strings.HasPrefix(l, "+"):
				added++
			case strings.HasPrefix(l, "-"):
				deleted++
			}
		}
	}
	return len(patch.Hunks), added, deleted
}

// durationWords says d in whole seconds, minutes, hours or days.
func durationWords(d time.Duration) string {
	switch {
	case d < time.Minute:
		return locales.SpanSeconds(max(int(d/time.Second), 1))
	case d < time.Hour:
		return locales.SpanMinutes(int(d / time.Minute))
	case d < 24*time.Hour:
		return locales.SpanHours(int(d / time.Hour))
	}
	return locales.SpanDays(int(d / (24 * time.Hour)))
}

func (a *app) conflictSheet(p *palette) {
	a.sheet(p, &a.conflictOpen, 400, func() string {
		return locales.ConflictTitle(a.conflict.file.name(), a.conflict.pane.session.place.label())
	}, func() {
		c := &a.conflict
		label := c.pane.session.place.label()
		message := locales.ConflictChangedSince()
		if after := c.stat.mod.Sub(c.file.openedAt); after > 0 {
			message = locales.ConflictChangedAfter(durationWords(after))
		}
		sheetHeader(p, locales.ConflictTitle(c.file.name(), label), message)
		edits, _, _ := changeCounts(c.file.disk, fileText(c.file))
		_, added, deleted := changeCounts(c.file.disk, c.server)
		ui.Column().Style(style.BorderWidth(1), style.BorderColor(p.border), style.Radius(radiusSm)).Children(func() {
			row := func(icon *ui.SVG, title, detail string, last bool) {
				r := ui.Row().Style(style.Height(36), style.Padding(0, 12), style.Gap(8), style.Align(style.Center))
				if !last {
					r.Style(style.BorderColor(p.border), style.BorderWidth(0, 0, 1, 0))
				}
				r.Children(func() {
					ui.Icon(icon).Style(style.Width(14), style.Height(14), style.TextColor(p.textMuted), style.NoShrink(true))
					ui.Text(title).Style(style.FontSize(textSize(11)), style.FontWeight(500), style.TextColor(p.text), style.Grow(1))
					ui.Text(detail).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
				})
			}
			row(lucide.Pencil(), locales.YourVersion(), locales.UnsavedEdits(edits), false)
			row(lucide.Server(), locales.OnPlace(label), locales.ServerChanges(added, deleted, c.stat.mod.Local().Format("15:04")), true)
		})
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			raisedButton(p, "cancel", nil, locales.Cancel()).OnClick(a.act(func() { a.conflictOpen = false }))
			ui.Box().Style(style.Grow(1))
			raisedButton(p, "overwrite", nil, locales.Overwrite()).OnClick(a.act(a.overwrite))
			primaryButton("compare", locales.Compare(), nil).AutoFocus().OnClick(a.act(a.compare))
		})
	})
}

func (a *app) compareSheet(p *palette) {
	a.sheet(p, &a.compareOpen, 960, func() string { return locales.CompareTitle(a.conflict.file.name()) }, func() {
		c := &a.conflict
		label := c.pane.session.place.label()
		sheetHeader(p, locales.CompareTitle(c.file.name()), locales.CompareSubtitle(label))
		codeedit.DiffView(c.diff).Style(style.Height(480), style.Width(style.Fill), style.BorderWidth(1), style.BorderColor(p.border), style.Radius(radiusSm), style.Overflow(style.Clip))
		ui.Row().Style(style.Gap(8), style.Align(style.Center)).Children(func() {
			raisedButton(p, "cancel", nil, locales.Cancel()).OnClick(a.act(func() { a.compareOpen = false }))
			ui.Box().Style(style.Grow(1))
			raisedButton(p, "take-server", nil, locales.UseVersionOn(label)).OnClick(a.act(a.takeServerVersion))
			primaryButton("overwrite", locales.SaveMine(), nil).OnClick(a.act(a.overwrite))
		})
	})
}

// confirmDiscard asks before closing a file with unsaved changes.
func (a *app) confirmDiscard() {
	a.when(func() bool { return a.editAskOpen }, func() {
		ask := a.editAsk
		components.AlertDialog(a.signalWhile(&a.editAskOpen), components.AlertDialogOptions{
			Title: locales.DiscardTitle(ask.file.name()), Message: locales.DiscardMessage(),
			ConfirmLabel: locales.Discard(), CancelLabel: locales.Cancel(),
			OnResult: func(result components.DialogResult) {
				if result == components.DialogConfirmed {
					a.closeEditorFile(ask.pane, ask.file, true)
				}
				a.editAsk = editorAsk{}
			},
		})
	})
}

// confirmQuit asks before closing the window with unsaved files.
func (a *app) confirmQuit() {
	a.when(func() bool { return a.quitOpen }, func() {
		components.AlertDialog(a.signalWhile(&a.quitOpen), components.AlertDialogOptions{
			Title: locales.QuitUnsavedTitle(), Message: locales.UnsavedFiles(a.allUnsaved()),
			ConfirmLabel: locales.DiscardAndClose(), CancelLabel: locales.Cancel(),
			OnResult: func(result components.DialogResult) {
				if result == components.DialogConfirmed && a.win != nil {
					a.quitting = true
					a.win.Close()
				}
			},
		})
	})
}

// openNewFile asks the name of a file to make in the editor's folder.
func (a *app) openNewFile(p *pane) {
	a.newFile = newFileForm{pane: p}
	a.newFileOpen = true
}

// createFile makes the file the form names, empty, and opens it.
func (a *app) createFile() {
	f := &a.newFile
	p := f.pane
	name := strings.TrimSpace(f.name)
	if name == "" || f.busy {
		return
	}
	if p.status != statusConnected {
		f.err = locales.EditorOffline(p.session.place.label())
		return
	}
	files := p.files.(editFiles)
	full := files.join(p.edit.root, name)
	f.busy, f.err = true, ""
	a.background("create file", func(context.Context) error {
		_, err := files.stat(full)
		switch {
		case err == nil:
			return errFileExists
		case !errors.Is(err, fs.ErrNotExist):
			return err
		}
		_, err = files.writeFile(full, nil)
		return err
	}, func(err error) {
		f.busy = false
		if err != nil {
			f.err = err.Error()
			if errors.Is(err, errFileExists) {
				f.err = locales.FileExists(name)
			}
			return
		}
		a.newFileOpen = false
		a.refreshEditor(p)
		a.openEditorFile(p, full, 0)
	})
}

var errFileExists = errors.New("file exists")

func (a *app) newFileSheet(p *palette) {
	a.sheet(p, &a.newFileOpen, 400, locales.NewFile, func() {
		f := &a.newFile
		sheetHeader(p, locales.NewFile(), locales.NewFileIn(a.placePath(f.pane, f.pane.edit.root)))
		field(p, "file-name", locales.FileName(), mirror(a, &f.name), func(in *components.TextBoxControl) {
			in.AutoFocus().OnSubmit(a.act(a.createFile))
		})
		a.when(func() bool { return f.err != "" }, func() {
			ui.Text(live(a, func() string { return f.err })).Style(style.FontSize(textSize(11)), style.TextColor(p.failed))
		})
		ui.Row().Style(style.Gap(8), style.Justify(style.End)).Children(func() {
			raisedButton(p, "cancel", nil, locales.Cancel()).OnClick(a.act(func() { a.newFileOpen = false }))
			primaryButton("create", locales.Create(), nil).OnClick(a.act(a.createFile))
		})
	})
}

// reloadEditorFile reads f again, for a file without unsaved changes.
func (a *app) reloadEditorFile(p *pane, f *editorFile) {
	files, client := p.files.(editFiles), p.client
	a.background("reload file", func(ctx context.Context) error {
		data, st, err := files.readFile(f.path)
		writable := err == nil && writableAt(ctx, client, f.path)
		a.update(func() { //nolint:contextcheck // runs on the main thread, not under the background work's context
			if err != nil {
				return
			}
			f.st.Buffer.Reset(string(data))
			f.disk, f.size, f.mod, f.openedAt = data, st.size, st.mod, time.Now()
			f.writable, f.rootOwned = writable, st.rootOwned
			a.readEditorGit(p)
		})
		return err
	}, a.report)
}
