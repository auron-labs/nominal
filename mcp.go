package main

import (
	"context"
	"errors"
	"fmt"
	"nominal/database/migrations"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/auron-labs/mygo/framework/database"
	"github.com/auron-labs/mygo/framework/secrets/memory"
	"github.com/auron-labs/mygo/framework/state"
	"github.com/auron-labs/mygo/ui"

	mygomcp "github.com/auron-labs/mygo/mygomcp"
)

// updateQueue stands in for Window.Update where a Tester runs the view: work
// from goroutines waits until the next frame, which runs it first.
type updateQueue struct {
	mu      sync.Mutex
	pending []func()
}

func (q *updateQueue) add(fn func()) {
	q.mu.Lock()
	q.pending = append(q.pending, fn)
	q.mu.Unlock()
}

func (q *updateQueue) run() bool {
	q.mu.Lock()
	pending := q.pending
	q.pending = nil
	q.mu.Unlock()
	for _, fn := range pending {
		fn()
	}
	return len(pending) > 0
}

// headlessApp is the app over a throwaway database, with sample remotes, for
// the MCP harness and the tests. It never touches the user's data.
func headlessApp() (a *app, view func(), cleanup func(), err error) {
	dir, err := os.MkdirTemp("", "nominal-*")
	if err != nil {
		return nil, nil, nil, fmt.Errorf("create the sample database folder: %w", err)
	}
	db, err := database.Open(context.Background(), filepath.Join(dir, "app.db"), migrations.FS())
	if err != nil {
		return nil, nil, nil, errors.Join(err, os.RemoveAll(dir))
	}
	cleanup = func() { _ = db.Close(); _ = os.RemoveAll(dir) }
	q := &updateQueue{}
	a = newApp(&store{db: db.SQL, secrets: memory.New()}, state.NewCell(defaultPreferences()))
	a.dispatch, a.herdrConfig, a.dataDir = q.add, "", dir
	view = func() {
		a.view()
		// Work queued off the main thread waits for the next frame, as
		// Window.Update runs it there.
		c := ui.Current()
		var drain func()
		drain = func() {
			if q.run() {
				a.changed()
			}
			c.After(time.Millisecond, drain)
		}
		c.After(time.Millisecond, drain)
	}
	return a, view, cleanup, nil
}

func nativeFixture() mygomcp.Fixture {
	return mygomcp.Fixture{
		Name: appName, Width: 1280, Height: 800,
		Factory: func() (func(), func(), error) {
			a, view, cleanup, err := headlessApp()
			if err != nil {
				return nil, nil, err
			}
			for _, r := range []remote{
				{Name: "api-01", Host: "10.0.1.21", Port: 22, User: "deploy", Auth: authKey},
				{Name: "db-primary", Host: "10.0.3.4", Port: 2222, User: "postgres", Auth: authKey},
				{Name: "home-nas", Host: "192.168.1.40", Port: 22, User: "admin", Auth: authKey},
			} {
				if _, err := a.store.addRemote(context.Background(), r, ""); err != nil {
					cleanup()
					return nil, nil, err
				}
			}
			a.load()
			return view, cleanup, nil
		},
	}
}
