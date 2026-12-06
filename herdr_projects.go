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

// loadProjects lists, in the background, the folders under the projects
// folder of each herdr remote that has one, for the palette. It reuses the
// connection of a remote's herdr while herdr is watched there.
func (a *app) loadProjects() {
	for _, r := range a.remotes {
		if !r.Herdr || r.ProjectsPath == "" || a.projectsLoading[r.ID] {
			continue
		}
		pl := place{kind: placeRemote, remote: &r}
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
		if a.projectsLoading == nil {
			a.projectsLoading = map[int64]bool{}
		}
		a.projectsLoading[r.ID] = true
		// Which of herdr and herdr-core is there decides what a project opens in.
		var shell herdrHost
		if a.muxFound[pl.key()] == nil {
			shell = a.newMuxHost(pl, "sh")
		}
		go func() {
			if owned {
				defer h.release()
			}
			ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
			defer cancel()
			folders, err := listProjects(ctx, h, r.ProjectsPath)
			var found []string
			if shell != nil {
				var findErr error
				if found, findErr = findMux(ctx, shell); findErr != nil {
					log.Printf("find multiplexers on %s: %v", r.Name, findErr)
				}
			}
			a.update(func() {
				delete(a.projectsLoading, r.ID)
				if err != nil {
					// Not shown: the palette opens often and a remote may be offline.
					log.Printf("list projects of %s: %v", r.Name, err)
					return
				}
				if a.projects == nil {
					a.projects = map[int64][]string{}
				}
				a.projects[r.ID] = folders
				if found != nil {
					if a.muxFound == nil {
						a.muxFound, a.muxDetecting = map[string][]string{}, map[string]bool{}
					}
					a.muxFound[pl.key()] = found
				}
			})
		}()
	}
}

// listProjects lists the folders directly under dir on the remote, as dir
// names them, leaving out hidden ones.
func listProjects(ctx context.Context, h *sshHerdr, dir string) ([]string, error) {
	client, err := h.sshClient(ctx)
	if err != nil {
		return nil, err
	}
	c, err := sftp.NewClient(client)
	if err != nil {
		return nil, fmt.Errorf("open SFTP: %w", err)
	}
	defer func() { _ = c.Close() }()
	files := remoteFiles{client: c}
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
