package main

import (
	"context"
	"log"
	"time"
)

// folderEvery is how often what a folder watch shows is read again.
const folderEvery = 5 * time.Second

// folderWatch follows something read from the folder of the shown pane, such
// as its git changes: read when the pane or its folder changes, and every
// folderEvery while it stays. Everything here is on the main thread.
type folderWatch[T any] struct {
	// key is the place and folder read, data what was read there and ok
	// whether there is any, false while unread or when the read failed.
	key  string
	pl   place
	dir  string
	data T
	ok   bool
	// busy is set while a read runs; at is when the last one ended, and
	// again asks for one now.
	busy  bool
	at    time.Time
	again bool
	// fresh is set until the first read of a folder starts.
	fresh bool
}

// follow reads the watch again when the shown pane, its folder or the time
// asks for it. A place that can't run programs now shows nothing.
func follow[T any](a *app, w *folderWatch[T], name string, read func(ctx context.Context, run toolRunner, dir string) (T, bool, error)) {
	pn := a.activePane()
	if a.settingsOpen || pn == nil {
		w.key, w.ok = "", false
		return
	}
	pl, dir := pn.session.place, pn.dirNow()
	if dir == "" {
		dir = pn.session.folder
	}
	key := pl.key() + "\x00" + dir
	if key != w.key {
		var zero T
		w.key, w.pl, w.dir, w.data, w.ok, w.again, w.fresh = key, pl, dir, zero, false, true, true
	}
	if w.busy || !w.again && time.Since(w.at) < folderEvery {
		return
	}
	run, ok := a.toolsAt(pl)
	if !ok {
		w.ok = false
		return
	}
	w.busy, w.again = true, false
	parent, finish := context.Background(), func(error) {}
	if w.fresh {
		w.fresh = false
		parent, finish = a.track(parent, "load "+name)
	}
	go func() {
		ctx, cancel := context.WithTimeout(parent, loadTimeout)
		defer cancel()
		data, found, err := read(ctx, run, dir)
		if err != nil {
			// Not reported: a folder without the program, or a remote
			// without it, is not something to tell the user about.
			log.Printf("read %s of %s: %v", name, dir, err)
		}
		a.update(func() {
			defer finish(err)
			w.busy, w.at = false, time.Now()
			if w.key != key {
				w.again = true
				return
			}
			w.data, w.ok = data, err == nil && found
		})
	}()
}

// refresh asks for the watch to be read again now.
func (w *folderWatch[T]) refresh() { w.again = true }
