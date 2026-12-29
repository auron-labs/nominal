package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"nominal/locales"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf16"
)

// localShell is a shell found on this computer.
type localShell struct {
	Name string
	Path string
	Args []string
	// Env is added to the shell's environment, as "name=value".
	Env []string
	// Default is the user's login shell (PowerShell on Windows), which the
	// terminal starts as a login shell, as terminal apps do.
	Default bool
	// Custom marks a shell the user added.
	Custom bool
}

// command is what the terminal runs: nil for the default shell, so that the
// terminal starts the user's login shell its own way.
func (s localShell) command() []string {
	if s.Default {
		return nil
	}
	return append([]string{s.Path}, s.Args...)
}

// detail is the shell's command line.
func (s localShell) detail() string {
	return strings.Join(append([]string{s.Path}, s.Args...), " ")
}

// key identifies the shell across rescans; it is unique per WSL distro.
func (s localShell) key() string { return s.detail() }

// distro is the WSL distribution the shell enters, or "" for other shells.
func (s localShell) distro() string {
	if s.Path == "wsl.exe" && len(s.Args) == 2 && s.Args[0] == "-d" {
		return s.Args[1]
	}
	return ""
}

// shellFor finds the shell with key, or the default shell when it is gone.
func (a *app) shellFor(key string) *localShell {
	if i := slices.IndexFunc(a.shells, func(s localShell) bool { return s.key() == key }); i >= 0 {
		return &a.shells[i]
	}
	if i := slices.IndexFunc(a.shells, func(s localShell) bool { return s.Default }); i >= 0 {
		return &a.shells[i]
	}
	if len(a.shells) > 0 {
		return &a.shells[0]
	}
	return nil
}

// detectShells lists the shells installed here, the default first. It may
// start processes (WSL's list on Windows), so it runs off the main thread.
func detectShells() []localShell {
	if runtime.GOOS == "windows" {
		return windowsShells()
	}
	data, _ := os.ReadFile("/etc/shells") // a system without it lists $SHELL alone
	return unixShells(string(data), os.Getenv("SHELL"), resolveFile)
}

// customShell is the shell of a program the user added.
func customShell(path string) localShell {
	base := filepath.Base(path)
	if ext := filepath.Ext(base); strings.EqualFold(ext, ".exe") {
		base = strings.TrimSuffix(base, ext)
	}
	return localShell{Name: shellName(base), Path: path, Custom: true}
}

// withCustomShells adds the user's shells after the detected ones, leaving out
// those already detected.
func withCustomShells(shells []localShell, paths []string) []localShell {
	for _, path := range paths {
		if !slices.ContainsFunc(shells, func(s localShell) bool { return s.key() == path }) {
			shells = append(shells, customShell(path))
		}
	}
	return shells
}

// checkShellProgram reports why path cannot run as a shell, or nil.
func checkShellProgram(path string) error {
	info, err := os.Stat(path)
	if err != nil {
		return fmt.Errorf("add shell: %w", err)
	}
	// Windows has no executable bit.
	if !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode()&0o111 == 0 {
		return errors.New(locales.ShellNotProgram(path))
	}
	return nil
}

// resolveFile returns the real path of an existing regular file.
func resolveFile(path string) (string, bool) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", false
	}
	info, err := os.Stat(resolved) //nolint:gosec // paths come from /etc/shells and $SHELL, only checked to exist
	return resolved, err == nil && info.Mode().IsRegular()
}

// notInteractive are entries of /etc/shells that are not shells to open.
var notInteractive = map[string]bool{"nologin": true, "false": true, "git-shell": true, "rbash": true, "screen": true, "tmux": true}

// unixShells lists the shells of /etc/shells that exist, once each however
// many paths link to them, with the login shell first.
func unixShells(etcShells, loginShell string, resolve func(string) (string, bool)) []localShell {
	paths := []string{}
	if loginShell != "" {
		paths = append(paths, loginShell)
	}
	sc := bufio.NewScanner(strings.NewReader(etcShells))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line != "" && !strings.HasPrefix(line, "#") {
			paths = append(paths, line)
		}
	}
	seen := map[string]bool{}
	var shells []localShell
	for i, path := range paths {
		resolved, ok := resolve(path)
		if !ok || seen[resolved] || notInteractive[filepath.Base(path)] {
			continue
		}
		seen[resolved] = true
		shells = append(shells, localShell{Name: shellName(filepath.Base(path)), Path: path, Default: i == 0 && loginShell != ""})
	}
	return shells
}

var shellNames = map[string]string{
	"bash": "Bash", "zsh": "Zsh", "fish": "Fish", "sh": "sh", "dash": "Dash", "ksh": "KornShell",
	"mksh": "MirBSD Korn Shell", "tcsh": "tcsh", "csh": "C shell", "pwsh": "PowerShell", "nu": "Nushell",
	"xonsh": "Xonsh", "elvish": "Elvish",
}

func shellName(base string) string {
	if name, ok := shellNames[base]; ok {
		return name
	}
	return base
}

func windowsShells() []localShell {
	programFiles, systemRoot := os.Getenv("ProgramFiles"), os.Getenv("SystemRoot")
	exists := func(path string) bool { _, ok := resolveFile(path); return path != "" && ok }
	var shells []localShell
	pwsh, err := exec.LookPath("pwsh.exe")
	if err != nil {
		pwsh = filepath.Join(programFiles, "PowerShell", "7", "pwsh.exe")
	}
	if exists(pwsh) {
		shells = append(shells, localShell{Name: "PowerShell 7", Path: pwsh})
	}
	if p := filepath.Join(systemRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe"); exists(p) {
		shells = append(shells, localShell{Name: "Windows PowerShell", Path: p})
	}
	cmd := os.Getenv("ComSpec")
	if cmd == "" {
		cmd = filepath.Join(systemRoot, "System32", "cmd.exe")
	}
	if exists(cmd) {
		shells = append(shells, localShell{Name: "Command Prompt", Path: cmd})
	}
	if p := filepath.Join(programFiles, "Git", "bin", "bash.exe"); exists(p) {
		shells = append(shells, localShell{Name: "Git Bash", Path: p})
	}
	if p := `C:\msys64\usr\bin\bash.exe`; exists(p) {
		// A login shell sets up the UCRT64 toolchain, and CHERE_INVOKING keeps
		// it from changing to the home folder.
		shells = append(shells, localShell{Name: "MSYS2 UCRT64", Path: p, Args: []string{"--login", "-i"}, Env: []string{"MSYSTEM=UCRT64", "CHERE_INVOKING=1"}})
	}
	for _, distro := range wslDistros() {
		shells = append(shells, localShell{Name: distro + " (WSL)", Path: "wsl.exe", Args: []string{"-d", distro}})
	}
	if len(shells) > 0 && strings.Contains(strings.ToLower(shells[0].Name), "powershell") {
		// The terminal's own default on Windows is PowerShell.
		shells[0].Default = true
	}
	return shells
}

// wslDistros lists the installed WSL distributions, without Docker's own.
func wslDistros() []string {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "wsl.exe", "--list", "--quiet")
	hideConsole(cmd)
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	return parseWSLList(out)
}

// parseWSLList reads wsl.exe's list, which it writes in UTF-16LE.
func parseWSLList(out []byte) []string {
	units := make([]uint16, 0, len(out)/2)
	for i := 0; i+1 < len(out); i += 2 {
		units = append(units, uint16(out[i])|uint16(out[i+1])<<8)
	}
	var distros []string
	for _, line := range strings.Split(string(utf16.Decode(units)), "\n") {
		name := strings.TrimSpace(strings.Trim(line, "\ufeff\x00"))
		if name != "" && !strings.HasPrefix(name, "docker-desktop") {
			distros = append(distros, name)
		}
	}
	return distros
}
