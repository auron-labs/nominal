package main

import (
	"mygo-terminal/locales"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

type placeKind int

const (
	placeLocal placeKind = iota
	placeWSL
	placeRemote
)

// place is a machine sessions run on: this computer, a WSL distribution on it,
// or a saved remote.
type place struct {
	kind   placeKind
	distro string
	// remote is a copy kept while sessions are open, even after the remote is
	// removed.
	remote *remote
}

// key identifies the place across runs: "local", "wsl:<distro>" or
// "remote:<id>".
func (p place) key() string {
	switch p.kind {
	case placeWSL:
		return "wsl:" + p.distro
	case placeRemote:
		return "remote:" + strconv.FormatInt(p.remote.ID, 10)
	case placeLocal:
	}
	return "local"
}

func (p place) label() string {
	switch p.kind {
	case placeWSL:
		return locales.PlaceWSL(p.distro)
	case placeRemote:
		return p.remote.Name
	case placeLocal:
	}
	switch runtime.GOOS {
	case "windows":
		return locales.PlaceThisPC()
	case "darwin":
		return locales.PlaceThisMac()
	}
	return locales.PlaceThisComputer()
}

// placeFromKey is the place a saved session ran on, or false when that is a
// remote that no longer exists.
func placeFromKey(key string, remotes []remote) (place, bool) {
	if distro, ok := strings.CutPrefix(key, "wsl:"); ok {
		return place{kind: placeWSL, distro: distro}, true
	}
	if id, ok := strings.CutPrefix(key, "remote:"); ok {
		n, err := strconv.ParseInt(id, 10, 64)
		i := slices.IndexFunc(remotes, func(r remote) bool { return r.ID == n })
		if err != nil || i < 0 {
			return place{}, false
		}
		r := remotes[i]
		return place{kind: placeRemote, remote: &r}, true
	}
	return place{kind: placeLocal}, key == "local"
}
