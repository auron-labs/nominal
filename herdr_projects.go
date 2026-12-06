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
		go func() {
			if owned {
				defer h.release()
			}
			ctx, cancel := context.WithTimeout(context.Background(), dialTimeout)
			defer cancel()
			folders, err := listProjects(ctx, h, r.ProjectsPath)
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

// openHerdrProject shows herdr at pl on the workspace labelled with the
// folder's name, or on a new workspace in the folder.
func (a *app) openHerdrProject(pl place, folder string) {
	s := a.openSession(pl, kindHerdr, folder)
	s.pendingProject = folder
	if s.started {
		a.syncHerdrSession(s)
	}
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
