package main

import (
	"context"
	"encoding/binary"
	"errors"
	"reflect"
	"slices"
	"testing"
	"unicode/utf16"

	"github.com/auron-labs/mygo/framework/secrets"
)

func TestUnixShells(t *testing.T) {
	links := map[string]string{
		"/bin/zsh": "/usr/bin/zsh", "/usr/bin/zsh": "/usr/bin/zsh",
		"/bin/bash": "/usr/bin/bash", "/usr/bin/bash": "/usr/bin/bash",
		"/usr/bin/fish": "/usr/bin/fish", "/usr/sbin/nologin": "/usr/sbin/nologin",
	}
	resolve := func(p string) (string, bool) { resolved, ok := links[p]; return resolved, ok }
	etc := "# /etc/shells\n/bin/bash\n/usr/bin/bash\n/bin/zsh\n/usr/sbin/nologin\n/usr/bin/fish\n/bin/missing\n"
	got := unixShells(etc, "/usr/bin/zsh", resolve)
	names := make([]string, 0, len(got))
	for _, s := range got {
		names = append(names, s.Name)
	}
	if !slices.Equal(names, []string{"Zsh", "Bash", "Fish"}) || !got[0].Default || got[1].Default {
		t.Fatalf("shells = %+v", got)
	}
	if got[0].command() != nil || !slices.Equal(got[1].command(), []string{"/bin/bash"}) {
		t.Fatal("only the default shell starts as the login shell")
	}
}

func TestParseWSLList(t *testing.T) {
	units := utf16.Encode([]rune("\ufeffUbuntu\r\ndocker-desktop\r\nDebian\r\n"))
	out := make([]byte, 0, 2*len(units))
	for _, u := range units {
		out = binary.LittleEndian.AppendUint16(out, u)
	}
	if got := parseWSLList(out); !slices.Equal(got, []string{"Ubuntu", "Debian"}) {
		t.Fatalf("parseWSLList = %q", got)
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"/var/log/app.log":  "/var/log/app.log",
		"/srv/my files/a b": "'/srv/my files/a b'",
		"/tmp/it's":         `'/tmp/it'\''s'`,
	} {
		if got := shellQuote(in, false); got != want {
			t.Errorf("shellQuote(%q) = %q, want %q", in, got, want)
		}
	}
	if got := shellQuote(`C:\Users\me\a b.txt`, true); got != `"C:\Users\me\a b.txt"` {
		t.Errorf("windows quote = %q", got)
	}
}

func newTestStore(t *testing.T) *store {
	t.Helper()
	a, _, cleanup, err := headlessApp()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cleanup)
	return a.store
}

func TestUpdateRemote(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	r, err := st.addRemote(ctx, remote{Name: "web", Host: "h", Port: 22, User: "u", Auth: authPassword, Label: "prod", Herdr: true}, "pw1")
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := st.remotes(ctx); len(got) != 1 || got[0].Label != "prod" || !got[0].Herdr {
		t.Fatalf("remotes = %+v", got)
	}

	pw := "pw2"
	r.Name, r.Label = "web2", "dev"
	if err := st.updateRemote(ctx, r, &pw); err != nil {
		t.Fatal(err)
	}
	if got, _ := st.password(ctx, r.ID); got != "pw2" {
		t.Fatalf("password = %q", got)
	}
	if err := st.setRemoteHerdr(ctx, r.ID, false); err != nil {
		t.Fatal(err)
	}
	got, _ := st.remotes(ctx)
	if got[0].Name != "web2" || got[0].Label != "dev" || got[0].Herdr {
		t.Fatalf("remote = %+v", got[0])
	}

	r.Auth, r.IdentityFile = authKey, "/k"
	if err := st.updateRemote(ctx, r, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := st.password(ctx, r.ID); !errors.Is(err, secrets.ErrNotFound) {
		t.Fatalf("password after switching to a key: %v", err)
	}
}

func TestHiddenShells(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	for _, k := range []string{"/bin/zsh", "wsl.exe -d Ubuntu"} {
		if err := st.setShellHidden(ctx, k, true); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.setShellHidden(ctx, "/bin/zsh", false); err != nil {
		t.Fatal(err)
	}
	got, err := st.hiddenShells(ctx)
	if err != nil || len(got) != 1 || !got["wsl.exe -d Ubuntu"] {
		t.Fatalf("hidden = %v, %v", got, err)
	}
}

func TestSessionsReplaceAndCascade(t *testing.T) {
	ctx := context.Background()
	st := newTestStore(t)
	r, err := st.addRemote(ctx, remote{Name: "web", Host: "h", Port: 22, User: "u", Auth: authKey}, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []savedSession{
		{Place: "local", Kind: "/bin/zsh", Folder: "/src", Tabs: []savedTab{{Dirs: []string{"/src"}}, {Dirs: []string{"/tmp", ""}, Vertical: true, Split: 30}, {Dirs: []string{"/"}}}},
		{Place: "remote:1", RemoteID: r.ID, Kind: "ssh", Tabs: []savedTab{{Dirs: []string{"/srv"}}}},
		{Place: "wsl:Ubuntu", Kind: "herdr"},
	}
	if err := st.replaceSessions(ctx, want); err != nil {
		t.Fatal(err)
	}
	if err := st.replaceSessions(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := st.sessions(ctx)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("sessions = %+v, %v", got, err)
	}

	if err := st.removeRemote(ctx, r); err != nil {
		t.Fatal(err)
	}
	got, _ = st.sessions(ctx)
	if len(got) != 2 || got[0].Kind != "/bin/zsh" || got[1].Kind != "herdr" {
		t.Fatalf("after removing the remote: %+v", got)
	}
	var tabs int
	if err := st.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM session_tabs`).Scan(&tabs); err != nil || tabs != 3 {
		t.Fatalf("tabs = %d, %v", tabs, err)
	}
}

func TestPreferencesRoundTrip(t *testing.T) {
	ctx := context.Background()
	_, values, err := openDatabase(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	got, err := loadPreferences(ctx, values)
	if err != nil || !reflect.DeepEqual(got, defaultPreferences()) {
		t.Fatalf("defaults = %+v, %v", got, err)
	}
	got.Scrollback, got.Shortcuts = 500, map[string]string{"palette": "Ctrl+K"}
	if err := got.save(ctx, values); err != nil {
		t.Fatal(err)
	}
	got.Scrollback = -1
	if err := got.save(ctx, values); err == nil {
		t.Fatal("out-of-range scrollback saved")
	}
	back, err := loadPreferences(ctx, values)
	if err != nil || back.Scrollback != 500 || back.Shortcuts["palette"] != "Ctrl+K" {
		t.Fatalf("loaded = %+v, %v", back, err)
	}
}
