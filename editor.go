package main

import (
	"bytes"
	"context"
	"log"
	"nominal/locales"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/auron-labs/mygo/framework/errorreport"
	"github.com/auron-labs/mygo/ui"
	codeedit "github.com/auron-labs/mygo/ui/editor"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// Sizes of the editor from the design.
const (
	editorFontSize   = 13
	editorLineHeight = 20
)

// editorTab is what an editor tab shows: a folder in the explorer with the
// files opened from it, or one file. Its pane holds the connection.
type editorTab struct {
	// root is the folder shown, or the folder of the one file.
	root   string
	folder bool
	files  []*editorFile
	active int
	// dirs are the explorer's folders as last listed, by path, and open the
	// ones expanded.
	dirs map[string]*editorDir
	open map[string]bool
	// git holds the change letters of the repository's changed files, by
	// path, and gitTop the repository's folder ("" outside one).
	git    map[string]byte
	gitTop string
	// gitLoad counts the reads of git, so that only the latest one shows.
	gitLoad int
}

// editorDir is a folder of the explorer.
type editorDir struct {
	entries []fileEntry
	loading bool
	err     string
}

// editorFile is a file open in an editor tab.
type editorFile struct {
	id   int
	path string
	st   *codeedit.State
	// loaded is set once the file was read, and err when that failed.
	loaded, loading bool
	err             string
	binary          bool
	// disk is the file as last read or written, with its size and time
	// then, for telling that someone else changed it.
	disk     []byte
	size     int64
	mod      time.Time
	openedAt time.Time
	// writable is whether the account can write it, and rootOwned whether
	// root owns it, which the banner says.
	writable  bool
	rootOwned bool
	saving    bool
	// pending is a save asked for while the connection was down, done when
	// it comes back.
	pending bool
	// line is where to put the caret once the file is read, 0 for none.
	line int
	// indent is how the text was indented when it was read.
	indent codeedit.Indentation
}

func (f *editorFile) name() string { return path.Base(filepath.ToSlash(f.path)) }

// dirty is whether the file has changes that are not on disk.
func (f *editorFile) dirty() bool { return f.st != nil && f.st.Buffer.Modified() }

func (ed *editorTab) activeFile() *editorFile {
	if ed.active < 0 || ed.active >= len(ed.files) {
		return nil
	}
	return ed.files[ed.active]
}

// unsaved counts the files with changes not on disk.
func (ed *editorTab) unsaved() int {
	n := 0
	for _, f := range ed.files {
		if f.dirty() {
			n++
		}
	}
	return n
}

// title names the tab: the folder, or the file.
func (ed *editorTab) title() string {
	if ed.folder || len(ed.files) == 0 {
		return baseName(ed.root)
	}
	return ed.files[0].name()
}

// baseName is the last element of a path of either system.
func baseName(p string) string {
	p = strings.TrimRight(p, `/\`)
	if p == "" {
		return "/"
	}
	return p[strings.LastIndexAny(p, `/\`)+1:]
}

// within reports whether p is in the folder dir, either system's.
func within(p, dir string) bool {
	dir = strings.TrimRight(dir, `/\`)
	return len(p) > len(dir) && strings.HasPrefix(p, dir) && strings.ContainsRune(`/\`, rune(p[len(dir)]))
}

// remoteEdit opens what the `nominal edit` of an SSH pane asked for, in a tab
// of its session that it doesn't switch to.
func (a *app) remoteEdit(p *pane, target string) {
	req, ok := parseEditTarget(target)
	if !ok || p.closed {
		return
	}
	req.path = path.Clean(req.path)
	a.openEditor(p.session, req, false)
}

// localEdit opens what `nominal edit` in a shell of this computer asked for:
// in the session of the pane it ran in, else in a local session, shown.
func (a *app) localEdit(paneID int, reqs []editRequest) {
	var s *session
	shown := paneID == 0
	for _, o := range a.sessions {
		if s == nil && o.place.kind == placeLocal && !mirrored(o.kind) && o.kind != kindSetup && paneID == 0 {
			s = o
		}
		for _, t := range o.tabs {
			if slices.ContainsFunc(t.panes, func(p *pane) bool { return p.id == paneID }) {
				s = o
			}
		}
	}
	if s == nil {
		shown = true
		s = a.addSession(place{kind: placeLocal}, a.localKind(), filepath.Dir(reqs[0].path))
		a.saveSessions()
	}
	for _, r := range reqs {
		a.openEditor(s, r, shown)
	}
	if shown {
		a.selectSession(s)
	}
}

// localKind is the default shell of this computer.
func (a *app) localKind() string {
	options := a.kindOptions(place{kind: placeLocal})
	i := max(0, slices.IndexFunc(options, func(o kindOption) bool { return o.isDefault }))
	return options[i].kind
}

// openEditor opens req in an editor tab of s: in the tab that shows it
// already, or a folder holding it, else in a new one. show switches to it.
func (a *app) openEditor(s *session, req editRequest, show bool) {
	if s.place.kind == placeWSL {
		a.failure = locales.EditNotInWSL()
		return
	}
	file := ""
	if !req.dir {
		file = req.path
	}
	for i, t := range s.tabs {
		p := t.panes[0]
		ed := p.edit
		if ed == nil {
			continue
		}
		switch {
		case req.dir && ed.folder && ed.root == req.path:
		case file != "" && ed.folder && within(file, ed.root):
		case file != "" && !ed.folder && len(ed.files) > 0 && ed.files[0].path == file:
		default:
			continue
		}
		if file != "" {
			a.openEditorFile(p, file, req.line)
		}
		if show {
			a.selectTab(s, i)
		}
		return
	}
	ed := &editorTab{root: req.path, folder: req.dir, active: -1, dirs: map[string]*editorDir{}, open: map[string]bool{}}
	if !req.dir {
		ed.root = parentDir(s.place, file)
	}
	p := a.newPane(s, ed.root)
	p.edit = ed
	a.nextID++
	t := &tab{id: a.nextID, panes: []*pane{p}, split: ui.NewSignal(float32(50)), cross: ui.NewSignal(float32(50))}
	s.tabs = append(s.tabs, t)
	if file != "" {
		a.openEditorFile(p, file, req.line)
	}
	if show {
		a.selectTab(s, len(s.tabs)-1)
	}
	if s.started {
		a.start(p)
	}
	a.changed()
}

// parentDir is the folder of p at pl.
func parentDir(pl place, p string) string {
	if pl.kind == placeRemote {
		return path.Dir(p)
	}
	return filepath.Dir(p)
}

// openEditorFile shows file in the editor tab of p, reading it first when
// it isn't open, and moves the caret to line when it is set.
func (a *app) openEditorFile(p *pane, file string, line int) {
	ed := p.edit
	if i := slices.IndexFunc(ed.files, func(f *editorFile) bool { return f.path == file }); i >= 0 {
		ed.active = i
		if f := ed.files[i]; line > 0 && f.st != nil {
			goToLine(f.st, line)
		}
		return
	}
	a.nextID++
	f := &editorFile{id: a.nextID, path: file, line: line}
	ed.files = append(ed.files, f)
	ed.active = len(ed.files) - 1
	if p.status == statusConnected {
		a.loadEditorFile(p, f)
	}
}

func goToLine(st *codeedit.State, line int) {
	st.GoTo(codeedit.Pos{Line: line - 1})
}

// startEditor connects the editor of p: on this computer at once, at a
// remote over a connection of its own that SFTP runs on.
func (a *app) startEditor(p *pane) {
	r := p.remote()
	if r == nil {
		p.files = localFiles{}
		p.status, p.failure = statusConnected, ""
		a.editorConnected(p)
		return
	}
	p.status, p.failure = statusConnecting, ""
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	ctx, finish := a.track(ctx, "connect editor")
	go func() {
		defer errorreport.RecoverAndRepanicWithTags("editor.start", "ssh")
		d, err := a.dial(ctx, *r)
		var (
			files fileSource
			sc    *sftp.Client
		)
		if err == nil {
			if files, sc, err = openFiles(d.client); err != nil {
				_ = d.client.Close()
			}
		}
		a.update(func() {
			defer finish(err)
			if p.closed {
				if err == nil {
					_ = d.client.Close()
				}
				return
			}
			if err != nil {
				p.status, p.failure = statusFailed, connectError(err)
				a.remoteErr[r.ID] = p.failure
				log.Printf("editor on %s: %v", r.Name, err)
				if p.recon != nil {
					a.connectionLost(p, p.failure, transient(err)) //nolint:contextcheck // runs on the main thread, not under the background work's context
				}
				return
			}
			if p.recon != nil {
				p.recon.stop()
				p.recon = nil
			}
			p.client, p.files, p.sftp, p.authLabel, p.latency = d.client, files, sc, d.authLabel, d.elapsed
			p.status = statusConnected
			delete(a.remoteErr, r.ID)
			go a.editorKeepalive(ctx, p, d.client)
			a.editorConnected(p) //nolint:contextcheck // runs on the main thread, not under the background work's context
		})
	}()
}

// editorKeepalive measures the editor's connection until ctx ends, and shows
// it lost when it stops answering.
func (a *app) editorKeepalive(ctx context.Context, p *pane, client *ssh.Client) {
	tick := time.NewTicker(keepaliveInterval)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		rtt, err := ping(client)
		a.update(func() { //nolint:contextcheck // runs on the main thread, not under the background work's context
			if err != nil {
				a.editorLost(p, client)
				return
			}
			p.latency = rtt
		})
		if err != nil {
			return
		}
	}
}

// editorLost shows the editor of p as reconnecting after client stopped
// answering, and tries again. Its files stay open, and saves wait.
func (a *app) editorLost(p *pane, client *ssh.Client) {
	if p.closed || p.client != client {
		return
	}
	_ = client.Close()
	if p.cancel != nil {
		p.cancel()
	}
	a.connectionLost(p, locales.ConnectionDropped(), true)
}

// dropped is whether err came from a connection that no longer answers.
func dropped(client *ssh.Client, err error) bool {
	if err == nil || client == nil {
		return false
	}
	_, perr := ping(client)
	return perr != nil
}

// editorConnected lists the folder and reads the files of p's editor that
// aren't read yet, and saves those waiting for the connection.
func (a *app) editorConnected(p *pane) {
	ed := p.edit
	if ed.folder {
		a.listEditorDir(p, ed.root)
		for dir := range ed.open {
			a.listEditorDir(p, dir)
		}
	}
	for _, f := range ed.files {
		switch {
		case !f.loaded:
			a.loadEditorFile(p, f)
		case f.pending:
			f.pending = false
			a.saveEditorFile(p, f)
		}
	}
	a.readEditorGit(p)
}

// listEditorDir lists dir for the explorer.
func (a *app) listEditorDir(p *pane, dir string) {
	files, client := p.files, p.client
	if files == nil {
		return
	}
	d := p.edit.dirs[dir]
	if d == nil {
		d = &editorDir{}
		p.edit.dirs[dir] = d
	}
	d.loading = true
	go func() {
		entries, err := files.list(dir)
		lost := dropped(client, err)
		a.update(func() {
			d.loading = false
			if lost {
				a.editorLost(p, client)
				return
			}
			d.entries, d.err = entries, ""
			if err != nil {
				d.err = err.Error()
			}
		})
	}()
}

// toggleEditorDir expands or collapses a folder of the explorer.
func (a *app) toggleEditorDir(p *pane, dir string) {
	ed := p.edit
	if ed.open[dir] {
		delete(ed.open, dir)
		return
	}
	ed.open[dir] = true
	if ed.dirs[dir] == nil {
		a.listEditorDir(p, dir)
	}
}

// refreshEditor lists the explorer's folders and reads git again.
func (a *app) refreshEditor(p *pane) {
	if p.status != statusConnected {
		return
	}
	a.listEditorDir(p, p.edit.root)
	for dir := range p.edit.open {
		a.listEditorDir(p, dir)
	}
	a.readEditorGit(p)
}

// loadEditorFile reads f for the editor.
func (a *app) loadEditorFile(p *pane, f *editorFile) {
	files, client := p.files.(editFiles), p.client
	f.loading, f.err = true, ""
	ctx, finish := a.track(context.Background(), "open file")
	go func() {
		data, st, err := files.readFile(f.path)
		writable := err == nil && writableAt(ctx, client, f.path)
		lost := dropped(client, err)
		a.update(func() { //nolint:contextcheck // runs on the main thread, not under the background work's context
			defer finish(err)
			f.loading = false
			switch {
			case lost:
				a.editorLost(p, client)
				return
			case err != nil:
				f.err = err.Error()
				return
			}
			f.loaded, f.disk, f.size, f.mod, f.openedAt = true, data, st.size, st.mod, time.Now()
			f.writable, f.rootOwned = writable, st.rootOwned
			if bytes.IndexByte(data, 0) >= 0 {
				f.binary = true
				return
			}
			text := string(data)
			f.indent = codeedit.DetectIndent(text)
			f.st = a.newEditorState(p, f, text)
			if f.line > 0 {
				goToLine(f.st, f.line)
				f.line = 0
			}
			a.readEditorGit(p)
		})
	}()
}

// newEditorState makes the editor of f, with text in it.
func (a *app) newEditorState(p *pane, f *editorFile, text string) *codeedit.State {
	buf := codeedit.NewBuffer(text)
	buf.SetLanguage(codeedit.LanguageForText(f.name(), text))
	st := &codeedit.State{
		Buffer:       buf,
		Font:         codeedit.Font{Family: monoFont, Size: editorFontSize},
		LineHeight:   float32(editorLineHeight) / editorFontSize,
		Indent:       codeedit.IndentDetect,
		ChangeColumn: true,
		Label:        f.name(),
	}
	save := binding{ui.Cmd, ui.KeyS}
	st.OnInput = func(ev codeedit.InputEvent) bool {
		if ev.Kind != codeedit.InputKeyDown || ev.Mods != save.mods || ev.Key != save.key {
			return false
		}
		a.saveEditorFile(p, f)
		a.changed()
		return true
	}
	return st
}

// fileText is the buffer of f as it is written to disk, with the line
// endings it was read with.
func fileText(f *editorFile) []byte {
	var b bytes.Buffer
	_, _ = f.st.Buffer.WriteTo(&b)
	return b.Bytes()
}

// saveEditorFile writes f, unless the file changed on disk since it was read,
// which the user is asked about; a file only root can write asks for sudo.
// Without a connection the save waits for it.
func (a *app) saveEditorFile(p *pane, f *editorFile) {
	switch {
	case f.st == nil || f.saving:
		return
	case p.status != statusConnected:
		f.pending = true
		return
	case !f.writable:
		a.askSudo(p, f)
		return
	}
	a.writeEditorFile(p, f, writeMode{check: true})
}

// writeMode is how a save writes: check first that the file is as it was
// read, and write as root with sudo, with password when it needs one.
type writeMode struct {
	check    bool
	sudo     bool
	password string
}

// writeEditorFile writes f's text as mode says.
func (a *app) writeEditorFile(p *pane, f *editorFile, mode writeMode) {
	files, client := p.files.(editFiles), p.client
	data, version := fileText(f), f.st.Buffer.Version()
	disk, size, mod := f.disk, f.size, f.mod
	f.saving = true
	ctx, finish := a.track(context.Background(), "save file")
	go func() {
		var (
			server []byte
			st     fileStat
			err    error
		)
		if mode.check {
			if now, serr := files.stat(f.path); serr == nil && (now.size != size || !now.mod.Equal(mod)) {
				if current, cst, rerr := files.readFile(f.path); rerr == nil && !bytes.Equal(current, disk) {
					server, st = current, cst
				}
			}
		}
		if server == nil {
			if mode.sudo {
				if err = sudoWrite(ctx, client, f.path, mode.password, data); err == nil {
					st, err = files.stat(f.path)
				}
			} else {
				st, err = files.writeFile(f.path, data)
			}
		}
		lost := dropped(client, err)
		a.update(func() { //nolint:contextcheck // runs on the main thread, not under the background work's context
			defer finish(err)
			f.saving = false
			switch {
			case server != nil:
				a.showConflict(p, f, server, st)
				return
			case lost:
				f.pending = true
				a.editorLost(p, client)
				return
			case mode.sudo && err != nil:
				a.sudoFailed(err)
				return
			case err != nil:
				a.report(err)
				return
			}
			if mode.sudo {
				a.sudoDone()
			}
			f.disk, f.size, f.mod = data, st.size, st.mod
			if f.st.Buffer.Version() == version {
				f.st.Buffer.MarkSaved()
			}
			a.readEditorGit(p)
		})
	}()
}

// readEditorGit reads the changes of the repository the editor's folder is
// in, for the explorer's marks, and the committed text of its open files,
// which the gutter marks changes against.
func (a *app) readEditorGit(p *pane) {
	ed := p.edit
	run, ok := a.toolsAt(p.session.place)
	if !ok || p.status != statusConnected {
		return
	}
	ed.gitLoad++
	load := ed.gitLoad
	type base struct {
		file *editorFile
		text string
	}
	var open []*editorFile
	for _, f := range ed.files {
		if f.st != nil {
			open = append(open, f)
		}
	}
	remote := p.remote() != nil
	ctx, finish := a.track(context.Background(), "read git")
	go func() {
		ctx, cancel := context.WithTimeout(ctx, storeTimeout)
		defer cancel()
		g, inRepo, err := readGit(ctx, run, ed.root)
		var bases []base
		if inRepo {
			for _, f := range open {
				rel := relPath(g.top, f.path, remote)
				if out, err := run(ctx, g.top, "git", "show", "HEAD:"+rel); err == nil {
					bases = append(bases, base{f, string(out)})
				}
			}
		}
		a.update(func() {
			finish(err)
			if load != ed.gitLoad {
				return
			}
			ed.git, ed.gitTop = map[string]byte{}, ""
			if !inRepo {
				return
			}
			ed.gitTop = g.top
			for _, c := range g.files {
				ed.git[joinPath(g.top, c.path, remote)] = c.status
			}
			for _, b := range bases {
				if b.file.st != nil {
					b.file.st.DiffBase = codeedit.NewBuffer(b.text)
					b.file.st.Refresh()
				}
			}
		})
	}()
}

// relPath is p in the folder top, with slashes, as git names it.
func relPath(top, p string, remote bool) string {
	if remote {
		return strings.TrimPrefix(strings.TrimPrefix(p, top), "/")
	}
	rel, err := filepath.Rel(top, p)
	if err != nil {
		return p
	}
	return filepath.ToSlash(rel)
}

func joinPath(top, rel string, remote bool) string {
	if remote {
		return path.Join(top, rel)
	}
	return filepath.Join(top, filepath.FromSlash(rel))
}

// closeEditorFile closes a file of the editor, after asking when it has
// unsaved changes.
func (a *app) closeEditorFile(p *pane, f *editorFile, force bool) {
	ed := p.edit
	if f.dirty() && !force {
		a.editAsk = editorAsk{pane: p, file: f}
		a.editAskOpen = true
		return
	}
	i := slices.Index(ed.files, f)
	if i < 0 {
		return
	}
	ed.files = slices.Delete(ed.files, i, i+1)
	if ed.active >= i {
		ed.active = max(0, ed.active-1)
	}
	if len(ed.files) == 0 {
		ed.active = -1
	}
	if !ed.folder && len(ed.files) == 0 {
		for _, t := range p.session.tabs {
			if t.panes[0] == p {
				a.removeTab(p.session, t)
				return
			}
		}
	}
}

// editorAsk is an editor's question: closing a file with unsaved changes.
type editorAsk struct {
	pane *pane
	file *editorFile
}

// tabUnsaved counts the files of t with unsaved changes.
func tabUnsaved(t *tab) int {
	if ed := t.panes[0].edit; ed != nil {
		return ed.unsaved()
	}
	return 0
}

// sessionUnsaved counts the files of s with unsaved changes.
func sessionUnsaved(s *session) int {
	n := 0
	for _, t := range s.tabs {
		n += tabUnsaved(t)
	}
	return n
}

// allUnsaved counts the files of every session with unsaved changes.
func (a *app) allUnsaved() int {
	n := 0
	for _, s := range a.sessions {
		n += sessionUnsaved(s)
	}
	return n
}
