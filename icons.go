package main

import (
	"embed"
	"log"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/auron-labs/mygo"
	"github.com/auron-labs/mygo/onevra/icons/lucide"
	"github.com/auron-labs/mygo/ui"
)

// Shell logos from the simple-icons set, which are drawn in the text colour.
//
//go:embed icons/*.svg
var logoFiles embed.FS

func logo(name string) *ui.SVG {
	data, err := logoFiles.ReadFile("icons/" + name + ".svg")
	if err != nil {
		panic(err) // the file list is fixed at build time
	}
	return ui.MustParseSVG(data)
}

var (
	logoBash       = logo("gnubash")
	logoGit        = logo("git")
	logoPowerShell = logo("powershell")
	logoUbuntu     = logo("ubuntu")
	logoWindows    = logo("windows")
	logoZsh        = logo("zsh")

	logoClaude   = logo("claude")
	logoOpenAI   = logo("openai")
	logoGemini   = logo("googlegemini")
	logoCursor   = logo("cursor")
	logoCopilot  = logo("githubcopilot")
	logoOpenCode = logo("opencode")
	logoPi       = logo("pi")
)

// agentLogo is the logo of the company behind an agent program, or a robot.
func agentLogo(program string) *ui.SVG {
	for _, l := range []struct {
		name string
		logo *ui.SVG
	}{{"claude", logoClaude}, {"codex", logoOpenAI}, {"gemini", logoGemini}, {"cursor", logoCursor}, {"copilot", logoCopilot}, {"opencode", logoOpenCode}} {
		if strings.Contains(strings.ToLower(program), l.name) {
			return l.logo
		}
	}
	// "pi" is too short to look for inside other names.
	if strings.EqualFold(program, "pi") {
		return logoPi
	}
	return lucide.Bot()
}

// shellIcon is the logo of the shell a session runs, or the generic terminal.
func shellIcon(sh *localShell) *ui.SVG {
	if sh == nil {
		return lucide.SquareTerminal()
	}
	if distro := sh.distro(); distro != "" {
		return distroIcon(distro, lucide.SquareTerminal())
	}
	name := strings.ToLower(sh.Name)
	switch base := strings.TrimSuffix(strings.ToLower(filepath.Base(sh.Path)), ".exe"); {
	case strings.Contains(name, "git bash"):
		return logoGit
	case base == "zsh":
		return logoZsh
	case base == "bash":
		return logoBash
	case base == "pwsh" || base == "powershell":
		return logoPowerShell
	}
	return lucide.SquareTerminal()
}

func distroIcon(distro string, fallback *ui.SVG) *ui.SVG {
	if strings.HasPrefix(strings.ToLower(distro), "ubuntu") {
		return logoUbuntu
	}
	return fallback
}

// sessionIcon is the icon of a session's row and tabs.
func (a *app) sessionIcon(s *session) *ui.SVG {
	switch {
	case s.kind == kindSetup:
		return lucide.Boxes()
	case s.kind == kindHerdr:
		return lucide.Bot()
	case isMux(s.kind):
		return muxIcon(s.kind)
	case s.place.kind == placeRemote:
		return lucide.Server()
	}
	return shellIcon(a.shellFor(s.kind))
}

func muxIcon(kind string) *ui.SVG {
	if kind == kindHerdrCore {
		return lucide.Boxes()
	}
	return lucide.Layers()
}

// placeIcon is the icon of a place's header.
func placeIcon(pl place) *ui.SVG {
	switch pl.kind {
	case placeRemote:
		return lucide.Server()
	case placeWSL:
		return distroIcon(pl.distro, lucide.Terminal())
	case placeLocal:
	}
	if runtime.GOOS == "windows" {
		return logoWindows
	}
	return lucide.Monitor()
}

var (
	splitHorizontalIcon = menuIcon(lucide.Columns2)
	splitVerticalIcon   = menuIcon(lucide.Rows2)
	splitGridIcon       = menuIcon(lucide.Grid2x2)
)

// menuIcon makes svg a menu item's image, once; without one the item shows
// its text alone.
func menuIcon(svg func() *ui.SVG) func() ui.MenuIcon {
	return sync.OnceValue(func() ui.MenuIcon {
		icon, err := mygo.NewMenuIconSVG(svg(), true)
		if err != nil {
			log.Printf("make a menu icon: %v", err)
			return nil
		}
		return icon
	})
}
