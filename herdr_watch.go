package main

import (
	"context"
	"log"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/auron-labs/mygo/framework/errorreport"
)

const (
	herdrPollInterval = 2 * time.Second
	herdrTimeout      = 30 * time.Second
)

// herdrPlace is what the app knows of herdr at a place with herdr sessions.
// It is read and written on the main thread.
type herdrPlace struct {
	host herdrHost
	// refs counts the open herdr sessions watching the place.
	refs   int
	cancel context.CancelFunc
	// snap is the last snapshot, kept when a later poll fails; err is that
	// failure, or nil. at is when the last poll finished.
	snap *herdrSnapshot
	err  error
	at   time.Time
	// home is the host's home folder, which the sessions' "~" folders mean.
	home      string
	place     place
	attention attentionState
	// queued are agents waiting to start, and starting counts those being
	// started.
	queued   []queuedAgent
	starting int
	// poke asks the poller to fetch now rather than at the next tick.
	poke chan struct{}
	// programs are the programs in the foreground of the shown session's
	// panes, by pane, leaving out those at their shell; programsBusy is set
	// while they are asked for.
	programs     map[string]string
	programsBusy bool
}

// herdrHostFor makes the host that runs herdr at pl.
func (a *app) herdrHostFor(pl place) herdrHost { return a.programHost(pl, "") }

// programHost makes the host that runs program at pl, "" being herdr.
func (a *app) programHost(pl place, program string) herdrHost {
	switch pl.kind {
	case placeWSL:
		return wslHerdr{distro: pl.distro, program: program}
	case placeRemote:
		r := *pl.remote
		return &sshHerdr{remote: r, program: program, credentials: func(ctx context.Context) (sshCredentials, error) {
			if r.Auth != authPassword {
				return sshCredentials{}, nil
			}
			pw, err := a.store.password(ctx, r.ID)
			return sshCredentials{password: pw}, err
		}}
	case placeLocal:
	}
	return localHerdr{setting: a.prefs.Get().HerdrPath, program: program}
}

// watchHerdr starts following herdr at pl, or counts another watcher of it. The
// state is in a.herdr[pl.key()] and is updated about every two seconds.
func (a *app) watchHerdr(pl place) {
	key := pl.key()
	if hp := a.herdr[key]; hp != nil {
		hp.refs++
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	hp := &herdrPlace{place: pl, host: a.herdrHostFor(pl), refs: 1, cancel: cancel, poke: make(chan struct{}, 1)}
	if a.herdr == nil {
		a.herdr = map[string]*herdrPlace{}
	}
	a.herdr[key] = hp
	a.loadHerdrKeys()
	first, finish := a.track(ctx, "load herdr")
	go a.pollHerdr(ctx, first, finish, key, hp)
}

// unwatchHerdr ends one watch of pl; the last stops the polling and releases
// the host.
func (a *app) unwatchHerdr(pl place) {
	key := pl.key()
	hp := a.herdr[key]
	if hp == nil {
		return
	}
	if hp.refs--; hp.refs > 0 {
		return
	}
	hp.cancel()
	go hp.host.release() // waits for a poll stuck on a silent connection
	delete(a.herdr, key)
}

// pollHerdr fetches the snapshot until ctx ends and hands each to the main
// thread.
// shortcut: polling; upgrade to events.subscribe on the socket API if 2 s lags
// The first fetch runs under first, which traces it, and then calls loaded.
func (a *app) pollHerdr(ctx, first context.Context, loaded func(error), key string, hp *herdrPlace) {
	defer errorreport.RecoverAndRepanicWithTags("herdr.poll", "herdr")
	known := &branchCache{}
	tick := time.NewTicker(herdrPollInterval)
	defer tick.Stop()
	var home string
	for {
		parent := ctx
		if loaded != nil {
			parent = first
		}
		pollCtx, cancel := context.WithTimeout(parent, herdrTimeout)
		var (
			snap *herdrSnapshot
			err  error
		)
		if home == "" {
			home, err = hp.host.home(pollCtx)
		}
		if err == nil {
			snap, err = fetchHerdrSnapshot(pollCtx, hp.host)
		}
		if snap != nil {
			known.fill(pollCtx, hp.host, snap)
		}
		cancel()
		at := time.Now()
		done := loaded
		loaded = nil
		a.update(func() { //nolint:contextcheck // runs on the main thread, outside the poll
			if done != nil {
				defer done(err)
			}
			if a.herdr[key] != hp {
				return
			}
			if snap != nil {
				hp.snap = snap
			}
			hp.err, hp.at, hp.home = err, at, home
			if err != nil {
				a.sandboxTrouble(hp.place.remote)
			}
			a.syncHerdr(key)
		})
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		case <-hp.poke:
		}
	}
}

// branchCache keeps the branches of the worktrees of each repository,
// asking herdr again only when the repository's workspaces change.
type branchCache struct {
	signature map[string]string
	branches  map[string]string
}

func (c *branchCache) fill(ctx context.Context, h herdrHost, snap *herdrSnapshot) {
	if c.signature == nil {
		c.signature, c.branches = map[string]string{}, map[string]string{}
	}
	ids := map[string][]string{}
	for _, w := range snap.Workspaces {
		if w.Worktree != nil {
			ids[w.Worktree.RepoRoot] = append(ids[w.Worktree.RepoRoot], w.ID)
		}
	}
	for root, list := range ids {
		slices.Sort(list)
		sig := strings.Join(list, ",")
		if c.signature[root] == sig {
			continue
		}
		worktrees, err := listHerdrWorktrees(ctx, h, root)
		if err != nil {
			log.Printf("herdr worktrees of %s: %v", root, err)
			continue
		}
		for _, wt := range worktrees {
			c.branches[wt.Path] = wt.Branch
		}
		c.signature[root] = sig
	}
	snap.branches = maps.Clone(c.branches)
}

// pollHerdrNow makes the poller of pl fetch again at once.
func (a *app) pollHerdrNow(pl place) {
	if hp := a.herdr[pl.key()]; hp != nil {
		select {
		case hp.poke <- struct{}{}:
		default:
		}
	}
}

// herdrAsync runs work against the host of pl off the main thread and calls
// done with its error on it. The place must be watched. The work is traced as
// name, unless name is "".
func (a *app) herdrAsync(name string, pl place, work func(ctx context.Context, h herdrHost) error, done func(error)) {
	hp := a.herdr[pl.key()]
	if hp == nil {
		done(errHerdrNotWatched)
		return
	}
	parent, finish := context.Background(), func(error) {}
	if name != "" {
		parent, finish = a.track(parent, name)
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, herdrTimeout)
		defer cancel()
		err := work(ctx, hp.host)
		a.update(func() {
			done(err)
			finish(err)
		})
	}()
}
