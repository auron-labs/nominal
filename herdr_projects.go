package main

import (
	"context"
	"fmt"
	"log"
	"path"
	"slices"
	"strings"

	"github.com/pkg/sftp"
)

// loadProjects lists, in the background, the folders under the projects folder
// of this computer and of each herdr remote that has one, for the palette. It
// reuses the connection of a remote's herdr while herdr is watched there.
func (a *app) loadProjects() {
	// What is installed decides what a project opens in, so it is looked for
	// with the listing.
	local := place{kind: placeLocal}
	prefs := a.prefs.Get()
	if dir := strings.TrimSpace(prefs.HerdrProjectsPath); dir != "" {
		look := a.muxFound[local.key()] == nil
		a.loadPlaceProjects(local, func(ctx context.Context) (folders, found []string, err error) {
			if look {
				found, err = findMux(ctx, nil, prefs.HerdrPath)
				if err != nil {
					return nil, nil, err
				}
			}
			folders, err = listProjects(localFiles{}, dir)
			return folders, found, err
		})
	}
	for _, r := range a.remotes {
		pl := place{kind: placeRemote, remote: &r}
		if !r.Herdr || r.ProjectsPath == "" || a.projectsLoading[pl.key()] {
			continue
		}
		hp := a.herdr[pl.key()]
		owned := hp == nil
		var host herdrHost
		if owned {
			host = a.herdrHostFor(pl)
		} else {
			host = hp.host
		}
		h, ok := host.(*sshHerdr)
		if !ok {
			continue
		}
		var shell herdrHost
		if a.muxFound[pl.key()] == nil {
			shell = a.newMuxHost(pl, "sh")
		}
		a.loadPlaceProjects(pl, func(ctx context.Context) (folders, found []string, err error) {
			if owned {
				defer h.release()
			}
			if shell != nil {
				var findErr error
				if found, findErr = findMux(ctx, shell, ""); findErr != nil {
					log.Printf("find multiplexers on %s: %v", r.Name, findErr)
				}
			}
			folders, err = listRemoteProjects(ctx, h, r.ProjectsPath)
			return folders, found, err
		})
	}
}

// loadPlaceProjects keeps what load returns for pl, running it in the
// background unless one already is: the project folders, and what is installed
// there when it looked.
func (a *app) loadPlaceProjects(pl place, load func(ctx context.Context) (folders, found []string, err error)) {
	key := pl.key()
	if a.projectsLoading[key] {
		return
	}
	if a.projectsLoading == nil {
		a.projectsLoading, a.projects = map[string]bool{}, map[string][]string{}
	}
	a.projectsLoading[key] = true
	traced, finish := a.track(context.Background(), "list projects")
	go func() {
		ctx, cancel := context.WithTimeout(traced, dialTimeout)
		defer cancel()
		folders, found, err := load(ctx)
		a.update(func() {
			defer finish(err)
			delete(a.projectsLoading, key)
			if err != nil {
				// Not shown: the palette opens often and a remote may be offline.
				log.Printf("list projects of %s: %v", pl.label(), err)
				return
			}
			a.projects[key] = folders
			if found != nil {
				a.keepFound(key, found)
			}
		})
	}()
}

func listRemoteProjects(ctx context.Context, h *sshHerdr, dir string) ([]string, error) {
	client, err := h.sshClient(ctx)
	if err != nil {
		return nil, err
	}
	c, err := sftp.NewClient(client)
	if err != nil {
		return nil, fmt.Errorf("open SFTP: %w", err)
	}
	defer func() { _ = c.Close() }()
	return listProjects(remoteFiles{client: c}, dir)
}

// projectLister reads folders, here or over SFTP.
type projectLister interface {
	list(dir string) ([]fileEntry, error)
	home() (string, error)
}

// listProjects lists the folders directly under dir, as dir names them,
// leaving out hidden ones.
func listProjects(files projectLister, dir string) ([]string, error) {
	home, err := files.home()
	if err != nil {
		return nil, err
	}
	entries, err := files.list(resolveHerdrFolder(dir, home))
	if err != nil {
		return nil, err
	}
	var folders []string
	for _, e := range entries {
		if e.Dir && !strings.HasPrefix(e.Name, ".") {
			folders = append(folders, path.Join(dir, e.Name))
		}
	}
	return folders, nil
}

// openProject shows the project in the herdr or herdr-core at pl: the one with
// a session open, the shown one first, else the one installed there, herdr-core
// before herdr.
func (a *app) openProject(pl place, folder string) {
	open := func(s *session) bool { return s.place.key() == pl.key() && hasWorkspaces(s.kind) }
	kind := kindHerdr
	i := slices.IndexFunc(a.sessions, func(s *session) bool { return open(s) && s.kind == kindHerdrCore })
	if i < 0 {
		i = slices.IndexFunc(a.sessions, open)
	}
	switch {
	case a.selected != nil && open(a.selected):
		kind = a.selected.kind
	case i >= 0:
		kind = a.sessions[i].kind
	case slices.Contains(a.muxFound[pl.key()], kindHerdrCore):
		kind = kindHerdrCore
	}
	s := a.openSession(pl, kind, folder)
	s.pendingProject = folder
	switch {
	case !s.started:
	case kind == kindHerdrCore:
		a.syncMuxSession(s)
	default:
		a.syncHerdrSession(s)
	}
}

// showPendingCoreProject shows the herdr-core workspace of the project the
// session waits for: the one named after its folder, else one with a terminal
// in it, else a new one.
func (a *app) showPendingCoreProject(s *session, mp *muxPlace) {
	folder := s.pendingProject
	// As with herdr, the project's workspace stands in for an empty core's first.
	s.pendingProject, s.workspaceAsked = "", true
	name, dir := path.Base(folder), resolveHerdrFolder(folder, mp.home)
	var id string
	if i := slices.IndexFunc(mp.workspaces, func(w muxWorkspace) bool { return w.name == name }); i >= 0 {
		id = mp.workspaces[i].id
	} else if i := slices.IndexFunc(mp.items, func(it muxItem) bool { return it.dir == dir || strings.HasPrefix(it.dir, dir+"/") }); i >= 0 {
		id = mp.items[i].workspace
	}
	if id == "" {
		a.newMuxTab(s, folder, "")
		return
	}
	s.workspace, s.pendingWorkspace = id, ""
}

// showPendingProject shows the workspace of the project the session waits
// for, once the snapshot can tell whether there is one.
func (a *app) showPendingProject(s *session, snap *herdrSnapshot) {
	folder := s.pendingProject
	// The project's workspace stands in for the one an empty herdr would get.
	s.pendingProject, s.workspaceAsked = "", true
	name := path.Base(folder)
	if i := slices.IndexFunc(snap.Workspaces, func(w herdrWorkspace) bool { return w.Label == name }); i >= 0 {
		s.workspace = snap.Workspaces[i].ID
		return
	}
	a.newHerdrWorkspace(s, folder)
}
