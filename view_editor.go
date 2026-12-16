package main

import (
	"fmt"
	"nominal/locales"
	"path"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
	codeedit "github.com/auron-labs/mygo/ui/editor"
)

// Sizes of the editor's chrome from the design.
const (
	explorerWidth  = 236
	editorBarH     = 38
	treeRowH       = 24
	treeIndent     = 14
	fileTabH       = 26
	breadcrumbH    = 28
	editorBannerH  = 40
	findFieldWidth = 280
)

// editorPanel shows an editor tab: the explorer of a folder beside the open
// files. The status bar is the editor's (editorStatusBar).
func (a *app) editorPanel(p *palette, pn *pane) {
	ed := pn.edit
	ui.Row().Key(pn.id).Style(style.Width(style.Fill), style.Height(style.Fill), style.Align(style.Stretch), style.Background(p.panel)).Children(func() {
		if ed.folder {
			a.explorer(p, pn)
		}
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.MinHeight(0)).Children(func() {
			a.fileTabs(p, pn)
			a.editorBanner(p, pn)
			if ed.folder {
				a.when(func() bool { return ed.activeFile() != nil }, func() { a.breadcrumb(p, pn) })
			}
			keyed(a, func() string {
				f := ed.activeFile()
				if f == nil {
					return ""
				}
				return fmt.Sprintf("%d:%t:%t:%s", f.id, f.st != nil, f.binary, f.err)
			}, func(string) { a.editorContent(p, pn) })
		})
	})
}

// explorer lists the editor's folder as a tree.
func (a *app) explorer(p *palette, pn *pane) {
	ed := pn.edit
	ui.Column().Key("explorer").Style(style.Width(explorerWidth), style.NoShrink(true), style.BorderColor(p.border), style.BorderWidth(0, 1, 0, 0)).Children(func() {
		ui.Row().Style(style.Height(editorBarH), style.NoShrink(true), style.Padding(0, 6, 0, 14), style.Gap(6), style.Align(style.Center), style.BorderColor(p.border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
			ui.Text(baseName(ed.root)).Style(style.FontSize(textSize(13)), style.FontWeight(600), style.TextColor(p.text), style.SingleLine(true), style.NoShrink(true))
			ui.Text(a.placePath(pn, parentDir(pn.session.place, ed.root))).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1)).TruncateStart()
			components.IconButton(lucide.FilePlus(), locales.NewFile(), components.IconButtonCompact).Key("new-file").OnClick(a.act(func() { a.openNewFile(pn) }))
			components.IconButton(lucide.RefreshCw(), locales.Refresh(), components.IconButtonCompact).Key("refresh").OnClick(a.act(func() { a.refreshEditor(pn) }))
		})
		ui.ScrollView().Key("tree").TrackScroll(a.scrollFor(fmt.Sprintf("tree-%d", pn.id))).Style(style.Grow(1), style.MinHeight(0)).Children(func() {
			ui.Column().Style(style.Padding(6)).Children(func() {
				a.when(func() bool {
					d := ed.dirs[ed.root]
					return d != nil && d.err != ""
				}, func() {
					ui.Text(live(a, func() string { return ed.dirs[ed.root].err })).Style(style.FontSize(textSize(11)), style.TextColor(p.failed), style.Padding(8))
				})
				ui.For(live(a, func() []treeRow { return treeRows(pn) }), func(r treeRow) string { return r.path }, func(r treeRow) {
					a.treeRowView(p, pn, r)
				})
			})
		})
	})
}

// treeRow is a row of the explorer: a file or folder, depth folders in.
type treeRow struct {
	path  string
	name  string
	dir   bool
	depth int
}

// treeRows are the explorer's rows: the folder's entries, with those of
// each expanded folder under it.
func treeRows(pn *pane) []treeRow {
	ed := pn.edit
	var rows []treeRow
	var add func(dir string, depth int)
	add = func(dir string, depth int) {
		d := ed.dirs[dir]
		if d == nil {
			return
		}
		for _, e := range d.entries {
			full := pn.files.join(dir, e.Name)
			rows = append(rows, treeRow{path: full, name: e.Name, dir: e.Dir, depth: depth})
			if e.Dir && ed.open[full] {
				add(full, depth+1)
			}
		}
	}
	if pn.files != nil {
		add(ed.root, 0)
	}
	return rows
}

func (a *app) treeRowView(p *palette, pn *pane, r treeRow) {
	ed := pn.edit
	active := live(a, func() bool {
		f := ed.activeFile()
		return f != nil && f.path == r.path
	})
	row := ui.ButtonBase().Style(style.Height(treeRowH), style.Padding(0, 8, 0, float32(8+r.depth*treeIndent)), style.Gap(6), style.Align(style.Center), style.Justify(style.Start), style.Radius(radiusXs),
		style.Hover(style.Background(p.hover)), style.When(active, style.Background(p.raised))).Label(r.name).AccessSelected(active)
	if r.dir {
		row.Expanded(live(a, func() bool { return ed.open[r.path] }))
	}
	row.OnClick(a.act(func() {
		if r.dir {
			a.toggleEditorDir(pn, r.path)
			return
		}
		a.openEditorFile(pn, r.path, 0)
	}))
	mark := live(a, func() byte { return ed.git[r.path] })
	color := func() style.Color {
		if c, ok := gitColor(p, mark()); ok {
			return c
		}
		return p.text
	}
	row.Children(func() {
		if r.dir {
			open := live(a, func() bool { return ed.open[r.path] })
			ui.Icon(func() *ui.SVG {
				if open() {
					return lucide.ChevronDown()
				}
				return lucide.ChevronRight()
			}).Style(style.Width(12), style.Height(12), style.TextColor(p.textSubtle), style.NoShrink(true))
			ui.Icon(func() *ui.SVG {
				if open() {
					return lucide.FolderOpen()
				}
				return lucide.Folder()
			}).Style(style.Width(14), style.Height(14), style.TextColor(p.textMuted), style.NoShrink(true))
		} else {
			ui.Box().Style(style.Width(12), style.Height(12), style.NoShrink(true))
			ui.Icon(fileIcon(r.name)).Style(style.Width(14), style.Height(14), style.NoShrink(true), style.When(active, style.TextColor(p.text)), style.When(func() bool { return !active() }, style.TextColor(p.textMuted)))
		}
		ui.Text(r.name).Style(style.FontSize(textSize(12)), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1), style.Dynamic(func() style.Attr { return style.TextColor(color()) }))
		ui.Text(live(a, func() string {
			if m := mark(); m != 0 {
				return string(m)
			}
			return ""
		})).Style(style.FontSize(textSize(11)), style.FontWeight(600), style.NoShrink(true), style.Dynamic(func() style.Attr { return style.TextColor(color()) }))
	})
}

// gitColor is the colour of a file git counts changed: modified in amber,
// new in green, deleted or conflicted in red.
func gitColor(p *palette, mark byte) (style.Color, bool) {
	switch mark {
	case 'M', 'R':
		return p.connecting, true
	case 'A', 'U':
		return p.connected, true
	case 'D', '!':
		return p.failed, true
	}
	return style.Color{}, false
}

// fileIcon is the icon of a file by its kind.
func fileIcon(name string) *ui.SVG {
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".txt", ".rst", "":
		return lucide.FileText()
	case ".json", ".yaml", ".yml", ".toml":
		return lucide.FileBraces()
	case ".conf", ".cfg", ".ini", ".env", ".service":
		return lucide.FileCog()
	}
	return lucide.FileCode()
}

// fileTabs are the editor's open files, with its menu.
func (a *app) fileTabs(p *palette, pn *pane) {
	ed := pn.edit
	ui.Row().Style(style.Height(editorBarH), style.NoShrink(true), style.Padding(0, 6, 0, 8), style.Gap(2), style.Align(style.Center), style.BorderColor(p.border), style.BorderWidth(0, 0, 1, 0)).Children(func() {
		ui.For(live(a, func() []*editorFile { return slices.Clone(ed.files) }), func(f *editorFile) int { return f.id }, func(f *editorFile) {
			a.fileTab(p, pn, f)
		})
		if !ed.folder {
			ui.Text(a.placePath(pn, ed.root)).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Margin(0, 0, 0, 4)).TruncateStart()
		}
		ui.Box().Style(style.Grow(1))
		c := ui.Current()
		components.IconButton(lucide.Ellipsis(), locales.More(), components.IconButtonPlain).Key("editor-more").PopoverMenuButton(func(m *ui.Menu) { a.editorMenu(c, m, pn) })
	})
}

func (a *app) fileTab(p *palette, pn *pane, f *editorFile) {
	ed := pn.edit
	active := live(a, func() bool { return ed.activeFile() == f })
	inactive := func() bool { return !active() }
	tb := ui.ButtonBase().Key(f.id).Style(style.Height(fileTabH), style.Padding(0, 8, 0, 10), style.Gap(6), style.Align(style.Center), style.Radius(radiusSm), style.NoShrink(true),
		style.Hover(style.Background(p.hover)), style.When(active, style.Background(p.raised))).Label(f.name()).AccessSelected(active).Role(ui.RoleTab)
	tb.OnClick(a.act(func() {
		if i := slices.Index(ed.files, f); i >= 0 {
			ed.active = i
		}
	}))
	tb.OnPointer(func(ev ui.PointerEvent) {
		if ev.Kind == ui.PointerPress && ev.Button == 2 {
			a.update(func() { a.closeEditorFile(pn, f, false) })
		}
	})
	tb.Children(func() {
		ui.Icon(fileIcon(f.name())).Style(style.Width(13), style.Height(13), style.NoShrink(true), style.When(active, style.TextColor(p.text)), style.When(inactive, style.TextColor(p.textMuted)))
		ui.Text(f.name()).Style(style.FontSize(textSize(12)), style.SingleLine(true), style.When(active, style.FontWeight(600), style.TextColor(p.text)), style.When(inactive, style.FontWeight(500), style.TextColor(p.textMuted)))
		closeBtn := ui.ButtonBase().Key("close").Style(style.Width(14), style.Height(14), style.Radius(3), style.Align(style.Center), style.Justify(style.Center), style.NoShrink(true), style.Hover(style.Background(p.hover.Mix(p.text, 0.08)))).Label(locales.CloseFile(f.name()))
		closeBtn.OnClick(a.act(func() { a.closeEditorFile(pn, f, false) }))
		hovered := ui.NewSignal(false)
		closeBtn.OnHover(hovered.Set)
		dirty := live(a, f.dirty)
		closeBtn.Children(func() {
			ui.Show(func() bool { return dirty() && !hovered.Get() }, func() {
				ui.Box().Style(style.Width(7), style.Height(7), style.Radius(4), style.When(active, style.Background(p.text)), style.When(inactive, style.Background(p.textMuted)))
			}, func() {
				ui.Icon(lucide.X()).Style(style.Width(12), style.Height(12), style.When(active, style.TextColor(p.textMuted)), style.When(inactive, style.TextColor(p.iconFaint)))
			})
		})
	})
}

// editorMenu is the editor's ⋯ menu.
func (a *app) editorMenu(c *ui.Context, m *ui.Menu, pn *pane) {
	f := pn.edit.activeFile()
	ready := f != nil && f.st != nil
	m.Item(locales.Save()).Disabled(!ready).OnClick(a.act(func() { a.saveEditorFile(pn, f) }))
	m.Item(locales.Find()).Disabled(!ready).OnClick(a.act(func() { f.st.Run(codeedit.Find) }))
	m.Item(locales.GoToLine()).Disabled(!ready).OnClick(a.act(func() { f.st.Run(codeedit.GoToLine) }))
	m.Item(locales.ReloadFile()).Disabled(!ready || pn.status != statusConnected).OnClick(a.act(func() { a.reloadEditorFile(pn, f) }))
	m.Item(locales.CopyPath()).Disabled(f == nil).OnClick(func() { c.WriteClipboard(f.path) })
}

// editorBanner says why saving can't happen as usual: the file needs root,
// or the connection is down.
func (a *app) editorBanner(p *palette, pn *pane) {
	a.when(func() bool { return pn.recon != nil }, func() {
		a.tickWhile(time.Second, func() bool { return pn.recon != nil })
		banner(p, lucide.WifiOff(), live(a, func() string { return locales.EditorLost(pn.session.place.label()) }), func() {
			ui.Text(live(a, func() string {
				switch {
				case pn.recon == nil:
					return ""
				case pn.status == statusConnecting:
					return locales.StatusConnecting()
				case pn.recon.at.IsZero():
					return locales.RetryWaits()
				}
				return locales.RetryingIn(max(int(time.Until(pn.recon.at).Round(time.Second)/time.Second), 0))
			})).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.NoShrink(true))
			raisedButton(p, "retry-now", nil, locales.RetryNow()).OnClick(a.act(func() { a.reconnect(pn) }))
		})
	}, func() {
		a.when(func() bool {
			f := pn.edit.activeFile()
			return f != nil && f.st != nil && !f.writable
		}, func() {
			f := func() *editorFile { return pn.edit.activeFile() }
			banner(p, lucide.Lock(), live(a, func() string {
				file := f()
				if file == nil {
					return ""
				}
				switch {
				case !sudoAvailable(pn):
					return locales.ReadOnlyFile()
				case file.rootOwned:
					return locales.RootOwned(pn.session.place.label())
				}
				return locales.NotWritable(pn.session.place.label())
			}), func() {
				if sudoAvailable(pn) {
					raisedButton(p, "save-sudo", nil, locales.SaveWithSudo()).OnClick(a.act(func() {
						if file := f(); file != nil {
							a.askSudo(pn, file)
						}
					}))
				}
			})
		})
	})
}

// banner is a strip across the editor: an icon in amber, what it says, and
// actions at its end.
func banner(p *palette, icon *ui.SVG, text func() string, actions func()) {
	ui.Row().Style(style.Height(editorBannerH), style.NoShrink(true), style.Padding(0, 8, 0, 16), style.Gap(10), style.Align(style.Center), style.BorderColor(p.border), style.BorderWidth(0, 0, 1, 0)).Role(ui.RoleStatus).Children(func() {
		ui.Icon(icon).Style(style.Width(14), style.Height(14), style.TextColor(p.connecting), style.NoShrink(true))
		ui.Text(text).Style(style.FontSize(textSize(11)), style.TextColor(p.text), style.SingleLine(true), style.Ellipsis("…"), style.MinWidth(0), style.Grow(1))
		actions()
	})
}

// breadcrumb is the path of the shown file from the folder above the
// editor's.
func (a *app) breadcrumb(p *palette, pn *pane) {
	ed := pn.edit
	ui.Row().Style(style.Height(breadcrumbH), style.NoShrink(true), style.Padding(0, 16), style.Gap(4), style.Align(style.Center)).Children(func() {
		a.dynamic(func() {
			f := ed.activeFile()
			if f == nil {
				return
			}
			parts := append([]string{baseName(parentDir(pn.session.place, ed.root)), baseName(ed.root)},
				strings.Split(relPath(ed.root, f.path, pn.remote() != nil), "/")...)
			for i, part := range parts {
				if i > 0 {
					ui.Icon(lucide.ChevronRight()).Style(style.Width(11), style.Height(11), style.TextColor(p.textSubtle), style.NoShrink(true))
				}
				color := p.textMuted
				if i == len(parts)-1 {
					color = p.text
				}
				ui.Text(part).Style(style.FontSize(textSize(11)), style.TextColor(color), style.SingleLine(true))
			}
		})
	})
}

// editorContent is the shown file's editor, or why it shows none.
func (a *app) editorContent(p *palette, pn *pane) {
	f := pn.edit.activeFile()
	message := func(text string, color style.Color) {
		ui.Column().Style(style.Grow(1), style.Align(style.Center), style.Justify(style.Center), style.Padding(24)).Children(func() {
			ui.Text(text).Style(style.FontSize(textSize(12)), style.TextColor(color))
		})
	}
	switch {
	case f == nil:
		message(locales.ChooseFile(), p.textMuted)
	case f.err != "":
		message(f.err, p.failed)
	case f.binary:
		message(locales.BinaryFile(), p.textMuted)
	case f.st == nil:
		message(locales.Loading(), p.textMuted)
	default:
		f.st.Theme = editorTheme(p)
		f.st.RenderFindBar = func(bar ui.Element, fb *codeedit.FindBar) { findBar(p, bar, fb) }
		view := codeedit.View(f.st).Key(f.id).Style(style.Grow(1), style.MinHeight(0), style.Width(style.Fill), style.Padding(8, 0, 0, 0))
		view.AutoFocus()
		ui.Watch(func() bool {
			a.rev.Get()
			return a.focusTerminal && !a.modalOpen() && a.selected != nil && a.selected.activeTab() != nil && a.selected.activeTab().panes[0] == pn
		}, func(on, _ bool) {
			if on {
				view.Focus()
				a.focusTerminal = false
			}
		})
		// The status bar follows the caret and the text.
		ui.Watch(func() string { return fmt.Sprint(f.st.Version(), f.st.CursorPos()) }, func(string, string) { a.changed() })
	}
}

// findBar is the editor's find bar in the design's look: the query with its
// count, the arrows, and the case and regular expression toggles.
func findBar(p *palette, bar ui.Element, fb *codeedit.FindBar) {
	bar.Style(style.Background(p.panel), style.BorderColor(p.border), style.BorderWidth(0, 0, 1, 1), style.Radius(0, 0, 0, radiusSm))
	bar.Children(func() {
		ui.Row().Style(style.Height(editorBannerH), style.Padding(0, 8, 0, 16), style.Gap(6), style.Align(style.Center)).Children(func() {
			ui.Row().Style(style.Width(findFieldWidth), style.Height(28), style.Padding(0, 8), style.Gap(6), style.Align(style.Center), style.Background(p.chrome), style.Radius(radiusSm), style.BorderWidth(1), style.BorderColor(p.border),
				style.FocusWithin(style.BorderColor(p.focusRing))).Children(func() {
				ui.Icon(lucide.Search()).Style(style.Width(13), style.Height(13), style.TextColor(p.textMuted), style.NoShrink(true))
				fb.QueryInput(ui.TextInput(fb.Query())).Style(style.Grow(1), style.MinWidth(0), style.FontSize(textSize(12)), style.TextColor(p.text), style.Background(style.Transparent), style.BorderWidth(0)).Label(locales.Find())
				ui.Text(fb.Status().Get).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true), style.NoShrink(true))
			})
			components.IconButton(lucide.ArrowUp(), locales.PreviousMatch(), components.IconButtonCompact).Key("previous").OnClick(fb.Previous)
			components.IconButton(lucide.ArrowDown(), locales.NextMatch(), components.IconButtonCompact).Key("next").OnClick(fb.Next)
			toggle := func(key string, icon *ui.SVG, label string, on *ui.Signal[bool]) {
				b := components.IconButton(icon, label, components.IconButtonCompact).Key(key).AccessSelected(on.Get)
				b.Style(style.When(on.Get, style.Background(p.raised)))
				b.OnClick(func() { on.Set(!on.Peek()) })
			}
			toggle("case", lucide.CaseSensitive(), locales.MatchCase(), fb.CaseSensitive())
			toggle("regexp", lucide.Regex(), locales.UseRegexp(), fb.Regexp())
			components.IconButton(lucide.X(), locales.CloseFind(), components.IconButtonCompact).Key("close-find").OnClick(fb.Close)
		})
	})
}

// editorTheme colours the editor from the design's tokens: the panel behind
// it, and the terminal's hues for the syntax.
func editorTheme(p *palette) *codeedit.Theme {
	// The view is remade with p when the theme changes.
	c := ui.Current()
	t := codeedit.DefaultTheme(ui.Untrack(func() *ui.Theme { return c.Theme() }))
	t.Background = p.panel
	t.Text = p.text
	t.LineNumber = p.iconFaint
	t.ActiveLineNumber = p.text
	t.ActiveLine = p.raised
	t.Cursor = p.text
	t.Selection = p.termBlue.Alpha(0.3)
	t.InactiveSelection = p.termBlue.Alpha(0.15)
	t.Match = p.connecting.Alpha(0.25)
	t.CurrentMatch = p.connecting.Alpha(0.7)
	t.Added, t.Modified, t.Deleted = p.connected, p.connecting, p.failed
	for kind, color := range map[codeedit.TokenKind]style.Color{
		codeedit.TokenKeyword: p.termPurple, codeedit.TokenMeta: p.termPurple,
		codeedit.TokenType: p.termCyan, codeedit.TokenProperty: p.termCyan, codeedit.TokenAttribute: p.termCyan,
		codeedit.TokenFunction: p.termBlue, codeedit.TokenTag: p.termBlue, codeedit.TokenLink: p.termBlue,
		codeedit.TokenString: p.termGreen, codeedit.TokenEscape: p.termCyan, codeedit.TokenRegexp: p.termGreen, codeedit.TokenInserted: p.termGreen,
		codeedit.TokenNumber: p.termYellow, codeedit.TokenConstant: p.termYellow,
		codeedit.TokenComment: p.textSubtle, codeedit.TokenPunctuation: p.textMuted,
		codeedit.TokenDeleted: p.termRed, codeedit.TokenInvalid: p.termRed,
	} {
		t.Tokens[kind].Color = color
	}
	return t
}

// placePath is a path at the pane's place with its home written as "~".
func (a *app) placePath(pn *pane, p string) string {
	if pn.session.place.kind == placeLocal {
		return abbreviateHome(p, localHome())
	}
	return p
}

// editorStatusBar shows where the shown file is, whether it is saved, and
// the caret and the text's format.
func (a *app) editorStatusBar(p *palette, pn *pane) {
	ed := pn.edit
	caption := func(text string, color style.Color) ui.Element {
		return ui.Text(text).Style(style.FontSize(textSize(11)), style.TextColor(color), style.SingleLine(true), style.NoShrink(true))
	}
	f := ed.activeFile()
	ui.Row().Style(style.Height(statusHeight), style.NoShrink(true), style.Padding(0, 14), style.BorderColor(p.border), style.Align(style.Center), style.Gap(12), style.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Row().Style(style.Gap(6), style.Align(style.Center), style.NoShrink(true)).Children(func() {
			ui.Box().Style(style.Width(6), style.Height(6), style.Radius(3), style.Background(statusColor(p, pn.status)))
			label := pn.session.place.label()
			if pn.recon != nil || pn.status == statusConnecting {
				label = locales.StatusReconnecting()
			}
			caption(label, p.text).Style(style.FontWeight(500))
		})
		where := ed.root
		if f != nil {
			where = f.path
		}
		caption(a.placePath(pn, where), p.textMuted).TruncateStart().Style(style.MinWidth(0), style.Grow(1))
		if f == nil || f.st == nil {
			return
		}
		switch {
		case f.saving:
			caption(locales.Saving(), p.text)
		case f.dirty() && pn.status != statusConnected:
			caption(locales.UnsavedKeptHere(thisComputer()), p.text)
		case f.dirty():
			caption(locales.UnsavedSave(strings.Join(binding{ui.Cmd, ui.KeyS}.caps(), capsSeparator())), p.text)
		default:
			caption(locales.Saved(), p.textMuted)
		}
		pos := f.st.CursorPos()
		line := f.st.Buffer.Line(pos.Line)
		caption(locales.LineColumn(pos.Line+1, utf8.RuneCountInString(line[:min(pos.Col, len(line))])+1), p.textMuted)
		caption(indentLabel(f), p.textMuted)
		ending := "LF"
		if f.st.Buffer.LineEnding() == "\r\n" {
			ending = "CRLF"
		}
		caption(ending, p.textMuted)
		caption("UTF-8", p.textMuted)
		if lang := f.st.Buffer.Language(); lang != nil {
			caption(lang.Name, p.textMuted)
		}
	})
}

// capsSeparator joins key caps: nothing between macOS's symbols, + between
// names elsewhere.
func capsSeparator() string {
	if runtime.GOOS == "darwin" {
		return ""
	}
	return "+"
}

// thisComputer is how the status bar names this computer in "kept on …".
func thisComputer() string {
	if runtime.GOOS == "darwin" {
		return locales.ThisMac()
	}
	return locales.ThisComputer()
}

// indentLabel says how the file indents: with spaces of a width, or tabs.
func indentLabel(f *editorFile) string {
	if f.indent.Style == codeedit.IndentSpaces {
		return locales.IndentSpaces(f.indent.Width)
	}
	size := f.st.TabSize
	if size == 0 {
		size = 4
	}
	return locales.IndentTabs(size)
}
