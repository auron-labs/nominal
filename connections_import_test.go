package main

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestDiscoverSSHHosts(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("USER", "ada")
	dir := t.TempDir()
	extra := filepath.Join(dir, "extra.conf")
	if err := os.WriteFile(extra, []byte("Host gamma\n  HostName gamma.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "config")
	body := "Include " + extra + "\n" +
		"Host alpha\n  HostName 10.0.0.1\n  User ada\n  Port 2222\n  IdentityFile ~/.ssh/id_alpha\n" +
		"Host beta\n" +
		"Host *\n  User default\n"
	if err := os.WriteFile(config, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".ssh"), 0o700); err != nil {
		t.Fatal(err)
	}
	key := filepath.Join(home, ".ssh", "id_alpha")
	if err := os.WriteFile(key, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	got := discoverSSHHosts(config)
	want := []importHost{
		{Name: "gamma", Host: "gamma.example", Port: 22, User: "default"},
		{Name: "alpha", Host: "10.0.0.1", Port: 2222, User: "ada", IdentityFile: key},
		{Name: "beta", Host: "beta", Port: 22, User: "default"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("hosts = %+v, want %+v", got, want)
	}
}

func TestDiscoverTailnets(t *testing.T) {
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/peers" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `[
			{"tailnet":"one","alias":"alpha.one","ips":["1.2.3.4"],"online":true},
			{"tailnet":"one","alias":"beta.one","online":false},
			{"tailnet":"two","alias":"gamma.two","online":true}
		]`)
	}))
	defer daemon.Close()
	old := tailmuxAPI
	tailmuxAPI = daemon.URL
	t.Cleanup(func() { tailmuxAPI = old })
	t.Setenv("USER", "ada")

	got, err := discoverTailnets(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Name != "one" || got[1].Name != "two" {
		t.Fatalf("tailnets = %+v", got)
	}
	want := importHost{Name: "alpha.one", Host: "alpha.one", Port: 22, User: "ada"}
	if len(got[0].Hosts) != 1 || got[0].Hosts[0] != want || got[1].Hosts[0].Host != "gamma.two" {
		t.Fatalf("hosts = %+v and %+v", got[0].Hosts, got[1].Hosts)
	}
}

func TestImportHostsSavesRemote(t *testing.T) {
	a, tt := newTestApp(t)
	a.importHosts([]importHost{{Name: "api", Host: "10.0.0.9", Port: 2200, User: "ada", IdentityFile: "/k"}})
	waitFor(t, tt, func() bool { return len(a.remotes) == 1 })
	r := a.remotes[0]
	if r.Name != "api" || r.Host != "10.0.0.9" || r.Port != 2200 || r.User != "ada" || r.Auth != authKey || r.IdentityFile != "/k" {
		t.Fatalf("imported %+v", r)
	}
}

func TestImportSheetImportsSSHHosts(t *testing.T) {
	a, tt := newTestApp(t)
	a.importSSH = []importHost{{Name: "api", Host: "10.0.0.9", Port: 22, User: "ada"}}
	a.importOpen = true
	a.changed()
	tt.Frame()
	click(t, tt, "SSH config")
	waitFor(t, tt, func() bool { return len(a.remotes) == 1 })
	if a.importOpen {
		t.Fatal("the sheet stays open after importing")
	}
}

func TestUniqueRemoteName(t *testing.T) {
	taken := []remote{{Name: "api"}, {Name: "API 2"}}
	if got := uniqueRemoteName("api", taken); got != "api 3" {
		t.Fatalf("name = %q", got)
	}
	if got := uniqueRemoteName("web", taken); got != "web" {
		t.Fatalf("name = %q", got)
	}
}
