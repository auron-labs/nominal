package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"nominal/locales"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
)

// `nominal edit` opens files and folders in an editor tab. In a local shell
// the app's own binary runs it and hands the paths to the running app; in an
// SSH shell a script the app installs on the remote writes them to the
// terminal as an OSC that the app reads from the stream (editOSCPrefix).

// paneEnv names the pane a local shell runs in, so that `nominal edit` opens
// its tab in that pane's session.
const paneEnv = "NOMINAL_PANE"

// editOSCPrefix starts the payload of the OSC that asks the app to open a
// path: ESC ] 7520 ; edit ; <target> BEL, where target is editTarget's.
const editOSCPrefix = "7520;edit;"

// editRequest is a path to open in an editor tab, and the line to show.
type editRequest struct {
	path string
	dir  bool
	line int
}

// target writes r as "<d|f>;<line>;<path>", the form the OSC and a forwarded
// command line carry.
func (r editRequest) target() string {
	kind := "f"
	if r.dir {
		kind = "d"
	}
	return kind + ";" + strconv.Itoa(r.line) + ";" + r.path
}

// parseEditTarget reads what target writes.
func parseEditTarget(s string) (editRequest, bool) {
	parts := strings.SplitN(s, ";", 3)
	if len(parts) != 3 || parts[2] == "" || parts[0] != "d" && parts[0] != "f" {
		return editRequest{}, false
	}
	line, err := strconv.Atoi(parts[1])
	if err != nil || line < 0 {
		return editRequest{}, false
	}
	return editRequest{path: parts[2], dir: parts[0] == "d", line: line}, true
}

// editArgs is the command line of `nominal edit`.
type editArgs struct {
	create bool
	line   int
	paths  []string
	help   bool
}

func parseEditArgs(args []string) (editArgs, error) {
	var e editArgs
	for i := 0; i < len(args); i++ {
		arg := args[i]
		switch {
		case arg == "--new":
			e.create = true
		case arg == "--line" || strings.HasPrefix(arg, "--line="):
			value, ok := strings.CutPrefix(arg, "--line=")
			if !ok {
				if i+1 == len(args) {
					return e, errors.New(locales.EditBadLine(""))
				}
				i++
				value = args[i]
			}
			n, err := strconv.Atoi(value)
			if err != nil || n < 1 {
				return e, errors.New(locales.EditBadLine(value))
			}
			e.line = n
		case arg == "-h" || arg == "--help":
			e.help = true
		case arg == "--":
			e.paths = append(e.paths, args[i+1:]...)
			return e, nil
		case strings.HasPrefix(arg, "-") && arg != "-":
			return e, errors.New(locales.EditUnknownOption(arg))
		default:
			e.paths = append(e.paths, arg)
		}
	}
	return e, nil
}

// splitLineSuffix reads "file:N" as file and line N.
func splitLineSuffix(p string) (string, int, bool) {
	i := strings.LastIndexByte(p, ':')
	if i <= 0 {
		return p, 0, false
	}
	n, err := strconv.Atoi(p[i+1:])
	if err != nil || n < 1 {
		return p, 0, false
	}
	return p[:i], n, true
}

// editUsage is the help of `nominal edit`.
func editUsage() string {
	return locales.EditUsage("nominal edit")
}

// localEditTargets runs `nominal edit` in a local shell: it resolves args
// against the working directory, creates files with --new, and prints what
// it opens and why it opens nothing, as the remote script does. It returns
// the targets to hand to the app and the exit status.
func localEditTargets(args []string, wd string, out io.Writer) ([]string, int) {
	e, err := parseEditArgs(args)
	switch {
	case err != nil:
		_, _ = fmt.Fprintf(out, "%s\n%s\n", editFailure(err.Error()), editUsage())
		return nil, 2
	case e.help:
		_, _ = fmt.Fprintln(out, editUsage())
		return nil, 0
	case len(e.paths) == 0:
		_, _ = fmt.Fprintln(out, editUsage())
		return nil, 2
	}
	var targets []string
	status := 0
	for _, arg := range e.paths {
		p, line := arg, e.line
		if _, err := os.Stat(p); err != nil && !e.create {
			if file, n, ok := splitLineSuffix(p); ok {
				if _, err := os.Stat(file); err == nil {
					p, line = file, n
				}
			}
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(wd, p)
		}
		p = filepath.Clean(p)
		shown := abbreviateHome(p, localHome())
		info, err := os.Stat(p)
		if errors.Is(err, fs.ErrNotExist) && e.create {
			var f *os.File
			if f, err = os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644); err == nil { //nolint:gosec // the user's own file, as they asked
				if err = f.Close(); err == nil {
					info, err = os.Stat(p)
				}
			}
		}
		if err != nil {
			status = 1
			if errors.Is(err, fs.ErrNotExist) {
				_, _ = fmt.Fprintln(out, editFailure(locales.EditNoSuchFile(shown)))
				_, _ = fmt.Fprintln(out, editHint(locales.EditCreateHint("nominal edit --new "+shellQuote(arg, runtime.GOOS == "windows"))))
				continue
			}
			_, _ = fmt.Fprintln(out, editFailure(err.Error()))
			continue
		}
		targets = append(targets, editRequest{path: p, dir: info.IsDir(), line: line}.target())
		_, _ = fmt.Fprintln(out, editOpened(shown))
	}
	if len(targets) > 0 && os.Getenv(paneEnv) != "" {
		_, _ = fmt.Fprintln(out, editHint(locales.EditSwitchHint(nextTabKeys())))
	}
	return targets, status
}

// ANSI styles of `nominal edit`'s output, after the design's terminal mock.
const (
	ansiName  = "\x1b[1;34m"
	ansiOK    = "\x1b[32m"
	ansiPath  = "\x1b[36m"
	ansiError = "\x1b[31m"
	ansiDim   = "\x1b[2m"
	ansiReset = "\x1b[0m"
	// editIndent lines continuation lines up under the message.
	editIndent = "        "
)

func editOpened(shown string) string {
	before, after, _ := strings.Cut(locales.EditOpened("\x00"), "\x00")
	return ansiName + "nominal" + ansiReset + ansiOK + "↗" + ansiReset + " " + before + ansiPath + shown + ansiReset + after
}

func editFailure(msg string) string {
	return ansiName + "nominal" + ansiReset + ansiError + "× " + msg + ansiReset
}

func editHint(msg string) string {
	return editIndent + ansiDim + msg + ansiReset
}

// nextTabKeys are the default keys of Next tab, as the shell's hint names
// them: a running app's own choice is not known to the command.
func nextTabKeys() string {
	sep := "+"
	if runtime.GOOS == "darwin" {
		sep = ""
	}
	return strings.Join(defaultBinding(actNextTab).caps(), sep)
}

// forwardedEdit is the command line `nominal edit` hands to the running app:
// "edit", the pane it ran in, and its targets.
func forwardedEdit(pane string, targets []string) []string {
	return append([]string{"edit", "--pane", pane, "--"}, targets...)
}

// parseForwardedEdit reads what forwardedEdit writes.
func parseForwardedEdit(args []string) (pane int, reqs []editRequest, ok bool) {
	if len(args) < 4 || args[0] != "edit" || args[1] != "--pane" || args[3] != "--" {
		return 0, nil, false
	}
	pane, _ = strconv.Atoi(args[2])
	for _, t := range args[4:] {
		if r, ok := parseEditTarget(t); ok {
			reqs = append(reqs, r)
		}
	}
	return pane, reqs, true
}

// helperMarker is the second line of the remote script, by which a later
// session knows it may replace the file.
const helperMarker = "# nominal edit helper: written by Nominal"

// editHelperScript is the remote's `nominal` command: it checks the paths
// where they are, prints the outcome as localEditTargets does, and writes
// the OSC that asks the app to open them. label names the remote in its
// messages.
func editHelperScript(label string) string {
	var b strings.Builder
	b.WriteString("#!/bin/sh\n" + helperMarker + "\n")
	set := func(name, value string) { b.WriteString(name + "=" + posixQuote(value) + "\n") }
	// A shell variable can't hold the placeholder's NUL: each message with a
	// value is kept as the text before it and the text after it.
	split := func(name, message string) {
		before, after, _ := strings.Cut(message, "\x00")
		set(name, before)
		set(name+"_after", after)
	}
	set("usage", editUsage())
	set("switch_hint", locales.EditSwitchHintRemote(nextTabKeys(), label))
	split("opened", locales.EditOpened("\x00"))
	split("missing", locales.EditNoSuchFileOn(label, "\x00"))
	split("hint", locales.EditCreateHint("\x00"))
	split("bad_line", locales.EditBadLine("\x00"))
	split("unknown_option", locales.EditUnknownOption("\x00"))
	split("cannot_open", locales.EditCannotOpen("\x00"))
	b.WriteString(helperBody)
	return b.String()
}

// helperBody is the remote script after its messages.
const helperBody = `name='\033[1;34mnominal\033[0m'
esc=$(printf '\033')
bel=$(printf '\007')
fail() { # message before, value, message after
	printf "$name"'\033[31m× %s%s%s\033[0m\n' "$1" "$2" "$3" >&2
}
show() { case $1 in "$HOME"/*) printf '~%s' "${1#"$HOME"}" ;; *) printf '%s' "$1" ;; esac; }
[ "${1-}" = edit ] || {
	printf '%s\n' "$usage"
	exit 2
}
shift
create=0 line=0 given=0 skip=0 count=0
for arg do
	if [ "$skip" = 1 ]; then
		line=$arg skip=0
		continue
	fi
	case $arg in
	--new) create=1 ;;
	--line) skip=1 line='' given=1 ;;
	--line=*) line=${arg#--line=} given=1 ;;
	-h | --help)
		printf '%s\n' "$usage"
		exit 0
		;;
	--)
		count=$((count + 1))
		break
		;;
	-?*)
		fail "$unknown_option" "$arg" "$unknown_option_after"
		printf '%s\n' "$usage" >&2
		exit 2
		;;
	*) count=$((count + 1)) ;;
	esac
done
[ "$count" -gt 0 ] || {
	printf '%s\n' "$usage" >&2
	exit 2
}
case $given:$line in
0:*) ;;
*: | *:*[!0-9]* | *:0*)
	fail "$bad_line" "$line" "$bad_line_after"
	exit 2
	;;
esac
status=0 skip=0 opened_any=0 dashes=0
for arg do
	if [ "$skip" = 1 ]; then
		skip=0
		continue
	fi
	if [ "$dashes" = 0 ]; then
		case $arg in
		--)
			dashes=1
			continue
			;;
		--line)
			skip=1
			continue
			;;
		-?*) continue ;;
		esac
	fi
	p=$arg n=$line
	if [ ! -e "$p" ] && [ "$create" = 0 ]; then
		suffix=${p##*:}
		case $p:$suffix in
		*:*:'' | *:*:*[!0-9]* | *:*:0*) ;;
		*:*:*) [ -e "${p%:*}" ] && p=${p%:*} n=$suffix ;;
		esac
	fi
	case $p in
	/*) abs=$p ;;
	*) abs=$PWD/$p ;;
	esac
	if [ ! -e "$abs" ] && [ "$create" = 1 ]; then
		(: >>"$abs") 2>/dev/null
	fi
	if [ ! -e "$abs" ]; then
		if [ "$create" = 1 ]; then
			fail "$cannot_open" "$(show "$abs")" "$cannot_open_after"
		else
			fail "$missing" "$(show "$abs")" "$missing_after"
			printf '        \033[2m%s%s%s\033[0m\n' "$hint" "nominal edit --new $arg" "$hint_after" >&2
		fi
		status=1
		continue
	fi
	if [ -d "$abs" ]; then
		kind=d
		abs=$(cd -- "$abs" && pwd -P) || {
			status=1
			continue
		}
	else
		kind=f
		dir=$(cd -- "$(dirname -- "$abs")" && pwd -P) || {
			status=1
			continue
		}
		abs=${dir%/}/$(basename -- "$abs")
	fi
	case $abs in
	*"$esc"* | *"$bel"*)
		fail "$cannot_open" "$(show "$abs")" "$cannot_open_after"
		status=1
		continue
		;;
	esac
	printf '\033]7520;edit;%s;%s;%s\007' "$kind" "$n" "$abs"
	printf "$name"'\033[32m↗\033[0m %s\033[36m%s\033[0m%s\n' "$opened" "$(show "$abs")" "$opened_after"
	opened_any=1
done
[ "$opened_any" = 0 ] || printf '        \033[2m%s\033[0m\n' "$switch_hint"
exit "$status"
`

// editEnv lets `nominal edit` in a local shell find this app and the pane it
// was typed in. The app's own folder goes last on PATH so an installed
// command keeps precedence.
func editEnv(p *pane) []string {
	env := make([]string, 1, 2)
	env[0] = paneEnv + "=" + strconv.Itoa(p.id)
	exe, err := os.Executable()
	if err != nil {
		return env
	}
	dir := filepath.Dir(exe)
	path := os.Getenv("PATH")
	if slices.Contains(filepath.SplitList(path), dir) {
		return env
	}
	return append(env, "PATH="+path+string(filepath.ListSeparator)+dir)
}
