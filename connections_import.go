package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"nominal/locales"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/auron-labs/mygo/onevra/components"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/style"
	"github.com/auron-labs/mygo/ui"
	"github.com/kevinburke/ssh_config"
)

// importHost is a connection found in SSH config or tailmux, to add as a
// remote.
type importHost struct {
	Name         string
	Host         string
	Port         int
	User         string
	IdentityFile string
}

// tailnetHosts are the online devices of one tailnet, by name.
type tailnetHosts struct {
	Name  string
	Hosts []importHost
}

// accountUser is the account name a host signs in as when it names none.
func accountUser() string {
	if u := os.Getenv("USER"); u != "" {
		return u
	}
	return os.Getenv("USERNAME")
}

// fileExists reports whether path names a file.
func fileExists(path string) bool {
	st, err := os.Stat(path)
	return err == nil && !st.IsDir()
}

// sshAliases lists the Host names of an SSH config file and the files it
// includes, skipping patterns that match many hosts.
func sshAliases(path string, depth int) []string {
	if depth > 5 {
		return nil
	}
	data, err := os.ReadFile(path) //nolint:gosec // the user's own SSH config
	if err != nil {
		return nil
	}
	var aliases []string
	for _, line := range strings.Split(string(data), "\n") {
		line, _, _ = strings.Cut(line, "#")
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		switch strings.ToLower(fields[0]) {
		case "include":
			for _, pattern := range fields[1:] {
				p := expandHome(pattern)
				if !filepath.IsAbs(p) {
					p = filepath.Join(filepath.Dir(path), p)
				}
				matches, _ := filepath.Glob(p)
				for _, match := range matches {
					aliases = append(aliases, sshAliases(match, depth+1)...)
				}
			}
		case "host":
			for _, h := range fields[1:] {
				if strings.HasPrefix(h, "!") || strings.ContainsAny(h, "*?") {
					continue
				}
				aliases = append(aliases, h)
			}
		}
	}
	return aliases
}

// discoverSSHHosts reads the hosts of the SSH config at path, as each one
// connects: its host name, user, port and identity file.
func discoverSSHHosts(path string) []importHost {
	var settings ssh_config.UserSettings
	settings.ConfigFinder(func() string { return path })
	settings.IgnoreErrors = true

	var hosts []importHost
	seen := map[string]bool{}
	for _, alias := range sshAliases(path, 0) {
		if seen[alias] {
			continue
		}
		seen[alias] = true
		host := settings.Get(alias, "HostName")
		if host == "" || host == "%h" {
			host = alias
		}
		port, err := strconv.Atoi(settings.Get(alias, "Port"))
		if err != nil || port < 1 || port > 65535 {
			port = defaultSSHPort
		}
		user := settings.Get(alias, "User")
		if user == "" {
			user = accountUser()
		}
		var identity string
		for _, file := range settings.GetAll(alias, "IdentityFile") {
			if p := expandHome(file); fileExists(p) {
				identity = p
				break
			}
		}
		hosts = append(hosts, importHost{Name: alias, Host: host, Port: port, User: user, IdentityFile: identity})
	}
	return hosts
}

// tailmuxAPI is where the tailmux daemon serves HTTP by default. The daemon is
// asked rather than the tailmux command, which the app's PATH may not hold.
var tailmuxAPI = "http://127.0.0.1:1056"

// discoverTailnets lists the online devices of every tailnet the running
// tailmux daemon is on.
func discoverTailnets(ctx context.Context) ([]tailnetHosts, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, tailmuxAPI+"/peers", nil)
	if err != nil {
		return nil, fmt.Errorf("tailmux peers: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("tailmux peers: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tailmux peers: %s", resp.Status)
	}
	var peers []struct {
		Tailnet string `json:"tailnet"`
		// Alias is the name the device is reached by, as name.tailnet.
		Alias  string `json:"alias"`
		Online bool   `json:"online"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&peers); err != nil {
		return nil, fmt.Errorf("tailmux peers: %w", err)
	}
	user := accountUser()
	byName := map[string]int{}
	var tailnets []tailnetHosts
	for _, p := range peers {
		if !p.Online {
			continue
		}
		i, ok := byName[p.Tailnet]
		if !ok {
			i = len(tailnets)
			byName[p.Tailnet] = i
			tailnets = append(tailnets, tailnetHosts{Name: p.Tailnet})
		}
		tailnets[i].Hosts = append(tailnets[i].Hosts, importHost{Name: p.Alias, Host: p.Alias, Port: defaultSSHPort, User: user})
	}
	return tailnets, nil
}

// refreshImports looks for hosts to import, off the main thread.
func (a *app) refreshImports() {
	a.importing, a.importSSH, a.importTailnets = true, nil, nil
	_, finish := a.track(context.Background(), "find hosts to import")
	go func() {
		var sshHosts []importHost
		if home, err := os.UserHomeDir(); err == nil {
			sshHosts = discoverSSHHosts(filepath.Join(home, ".ssh", "config"))
		}
		tailnets, err := discoverTailnets(context.Background())
		if err != nil {
			// Most machines have no tailmux, so this is not the user's error.
			log.Printf("find tailmux devices: %v", err)
		}
		a.update(func() {
			a.importing = false
			finish(nil)
			a.importSSH, a.importTailnets = sshHosts, tailnets
		})
	}()
}

// openImport shows the sheet of hosts found to import, looking for them now.
func (a *app) openImport() {
	a.importOpen = true
	a.refreshImports()
	a.changed()
}

// importHosts saves hosts as remotes, skipping those already saved; the
// sheet closes as it starts.
func (a *app) importHosts(hosts []importHost) {
	a.importOpen = false
	if len(hosts) == 0 {
		return
	}
	existing := append([]remote(nil), a.remotes...)
	var added []remote
	a.background("import connections", func(ctx context.Context) error {
		var errs []error
		for _, h := range hosts {
			if slices.ContainsFunc(existing, func(r remote) bool {
				return strings.EqualFold(r.Host, h.Host) && r.Port == h.Port && r.User == h.User
			}) {
				continue
			}
			r := remote{
				Name: uniqueRemoteName(h.Name, existing), Host: h.Host, Port: h.Port, User: h.User,
				Auth: authKey, IdentityFile: h.IdentityFile,
			}
			saved, err := a.store.addRemote(ctx, r, "")
			if err != nil {
				errs = append(errs, err)
				continue
			}
			added = append(added, saved)
			existing = append(existing, saved)
		}
		return errors.Join(errs...)
	}, func(err error) {
		a.report(err)
		for _, r := range added {
			a.putRemote(r)
		}
		a.changed()
	})
}

// uniqueRemoteName is name, or name with a number after it, not one of taken.
func uniqueRemoteName(name string, taken []remote) string {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "remote"
	}
	candidate := name
	for n := 2; slices.ContainsFunc(taken, func(r remote) bool { return strings.EqualFold(r.Name, candidate) }); n++ {
		candidate = name + " " + strconv.Itoa(n)
	}
	return candidate
}

// importSheet lists what was found to import.
func (a *app) importSheet(p *palette) {
	a.sheet(p, &a.importOpen, 440, locales.ImportConnections, func() {
		a.dynamic(func() {
			switch {
			case a.importing:
				ui.Text(locales.SearchingConnections()).Style(style.FontSize(textSize(12)), style.TextColor(p.textMuted), style.Padding(12, 0))
			case len(a.importSSH) == 0 && len(a.importTailnets) == 0:
				ui.Text(locales.NoConnectionsFound()).Style(style.FontSize(textSize(12)), style.TextColor(p.textMuted), style.Padding(12, 0))
			default:
				ui.Column().Style(style.Gap(2)).Children(func() {
					if len(a.importSSH) > 0 {
						hosts := a.importSSH
						importRow(p, "import-ssh", lucide.Terminal, locales.SshConfigHosts(), locales.ConnectionCount(len(hosts)), func() { a.importHosts(hosts) })
					}
					for _, tn := range a.importTailnets {
						importRow(p, "import-tail:"+tn.Name, lucide.Globe, locales.TailscaleHosts(tn.Name), locales.ConnectionCount(len(tn.Hosts)), func() { a.importHosts(tn.Hosts) })
					}
				})
			}
		})
	})
}

// importRow is one source of hosts to import.
func importRow(p *palette, key string, icon func() *ui.SVG, title, caption string, onClick func()) {
	row := ui.ButtonBase().Key(key).Style(style.Height(48), style.NoShrink(true), style.Padding(0, 8), style.Gap(12), style.Align(style.Center), style.Radius(radiusSm), style.Hover(style.Background(p.hover))).Label(title)
	row.OnClick(onClick)
	row.Children(func() {
		ui.Row().Style(style.Width(28), style.Height(28), style.NoShrink(true), style.Radius(radiusSm), style.Background(p.raised), style.Align(style.Center), style.Justify(style.Center)).Children(func() {
			ui.Icon(icon()).Style(style.Width(14), style.Height(14), style.TextColor(p.text))
		})
		ui.Column().Style(style.Grow(1), style.MinWidth(0), style.Gap(2)).Children(func() {
			ui.Text(title).Style(style.FontSize(textSize(13)), style.TextColor(p.text), style.SingleLine(true), style.Ellipsis("…"))
			ui.Text(caption).Style(style.FontSize(textSize(11)), style.TextColor(p.textMuted), style.SingleLine(true))
		})
		ui.Icon(lucide.ChevronRight()).Style(style.Width(14), style.Height(14), style.TextColor(p.textMuted))
	})
}

// importButton opens the sheet of hosts to import.
func (a *app) importButton() {
	components.IconButton(lucide.Download(), locales.ImportConnections(), components.IconButtonPlain).Key("import").OnClick(a.act(a.openImport))
}
