package main

import (
	"cmp"
	"mygo-terminal/locales"
	"runtime"
	"slices"
	"time"

	"github.com/auron-labs/mygo/framework/errorreport"
	"github.com/auron-labs/mygo/plugins/terminal"
)

// commandNotice is how long a command must run for its end to be told of, as
// an agent finishing is.
const commandNotice = 30 * time.Second

// foregroundPoll is how often the program in front of a local shell is read.
const foregroundPoll = time.Second

// commandRun is the command in front of a shell: its program, "" when the
// shell doesn't say, and when it started. It is zero while the shell is in
// front.
type commandRun struct {
	name  string
	since time.Time
}

func (r commandRun) running() bool { return !r.since.IsZero() }

// step moves r to whether a command, named name, runs at now, and returns the
// run that ended, if one did. A command following another without the shell
// seen in between continues the run.
func (r *commandRun) step(running bool, name string, now time.Time) (ended commandRun, ok bool) {
	switch {
	case running && !r.running():
		*r = commandRun{name: name, since: now}
	case running:
		r.name = cmp.Or(name, r.name)
	case r.running():
		ended, *r = *r, commandRun{}
		return ended, true
	}
	return commandRun{}, false
}

// setCommand records whether a command runs in the shell of p, a local or SSH
// pane, and tells of one that ended.
func (a *app) setCommand(p *pane, running bool, name string) {
	now := time.Now()
	if ended, ok := p.command.step(running, name, now); ok {
		a.commandEnded(p.session, p, "", p.session.title(), cmp.Or(ended.name, a.paneTitle(p)), now.Sub(ended.since), func() { a.showPane(p) })
	}
}

// watchForeground reads which program is in front of a local pane's shell
// until its terminal ends. The terminal tells nothing of it by itself.
func (a *app) watchForeground(p *pane, term *terminal.Terminal) {
	defer errorreport.RecoverAndRepanicWithTags("pane.foreground", "local")
	tick := time.NewTicker(foregroundPoll)
	defer tick.Stop()
	var last string
	for {
		select {
		case <-term.Done():
			return
		case <-tick.C:
		}
		if name := term.Foreground(); name != last {
			last = name
			a.update(func() {
				if p.term == term {
					a.setCommand(p, name != "", name)
				}
			})
		}
	}
}

// trackCoreCommands records the commands in front of herdr-core's terminals at
// the place of s, and tells of those that ended. An agent's terminal is left to
// the agent's notifications, and a lost one isn't taken to have finished.
func (a *app) trackCoreCommands(s *session, mp *muxPlace) {
	now := time.Now()
	runs := make(map[string]commandRun, len(mp.commands))
	for _, it := range mp.items {
		if it.agent != nil || it.lost {
			continue
		}
		run := mp.commands[it.id]
		if ended, ok := run.step(it.program != "", it.program, now); ok {
			p, _ := s.paneByKey(it.id)
			where := it.workspace
			if i := slices.IndexFunc(mp.workspaces, func(w muxWorkspace) bool { return w.id == it.workspace }); i >= 0 {
				where = mp.workspaces[i].name
			}
			pp := projectPane{session: s, workspace: &herdrWorkspace{ID: it.workspace}, pane: herdrPane{ID: it.id}}
			a.commandEnded(s, p, cmp.Or(it.split, it.id), where, ended.name, now.Sub(ended.since), func() { a.showProjectPane(pp) })
		}
		if run.running() {
			runs[it.id] = run
		}
	}
	mp.commands = runs
}

// commandEnded tells the user that a command, name, ran for took in s and
// ended, unless it was short, they were looking at it, or they muted its
// session or its tab, which tabKey names. p is its pane while s shows it, and
// where names its workspace or session.
func (a *app) commandEnded(s *session, p *pane, tabKey, where, name string, took time.Duration, show func()) {
	if took < a.commandNotice || !a.prefs.Get().NotifyCommands || s.muted || tabKey != "" && s.mutedPanes[tabKey] {
		return
	}
	if p != nil {
		if a.paneOnScreen(p) && a.windowFocused() {
			return
		}
		a.alert(p)
	}
	if a.notify != nil {
		a.notify(name, locales.CommandFinished(where, s.place.label()), show)
	}
}

// paneRunning is whether a command, not an agent, is in front of p's shell, as
// far as the app can tell.
func (a *app) paneRunning(p *pane) bool {
	if p.muxID == "" || p.session.kind != kindHerdrCore {
		return p.command.running()
	}
	mp := a.mux[muxKey(p.session)]
	if mp == nil {
		return false
	}
	_, ok := mp.commands[p.muxID]
	return ok
}

// startCommandWatch follows the program in front of a local pane's shell.
// Windows consoles have no foreground process to read.
func (a *app) startCommandWatch(p *pane) {
	if p.term == nil || p.muxID != "" || p.session.place.kind != placeLocal || mirrored(p.session.kind) || runtime.GOOS == "windows" {
		return
	}
	go a.watchForeground(p, p.term)
}
