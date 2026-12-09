package main

import (
	"os"
	"path/filepath"
	"runtime"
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
	if runtime.GOOS == "windows" {
		t.Skip("the fake tailmux is a shell script")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\ncat <<'EOF'\nNAME ADDRESS STATUS ROUTES\nalpha.one 1.2.3.4 online\nbeta.one 1.2.3.5 offline\ngamma.two 1.2.3.6 online\nEOF\n"
	if err := os.WriteFile(filepath.Join(bin, "tailmux"), []byte(script), 0o700); err != nil { //nolint:gosec // the fake must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("USER", "ada")

	got := discoverTailnets()
	if len(got) != 2 || got[0].Name != "one" || got[1].Name != "two" {
		t.Fatalf("tailnets = %+v", got)
	}
	if len(got[0].Hosts) != 1 || got[0].Hosts[0].Host != "alpha.one" || got[1].Hosts[0].Host != "gamma.two" {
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
