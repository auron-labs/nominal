package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

// fileStat is what the editor knows of a file on disk: enough to tell that
// it changed since it was read, and who owns it.
type fileStat struct {
	size      int64
	mod       time.Time
	dir       bool
	rootOwned bool
}

// editFiles reads and writes the files of a session's machine for the
// editor: this computer's, or a remote's over SFTP.
type editFiles interface {
	fileSource
	stat(path string) (fileStat, error)
	readFile(path string) ([]byte, fileStat, error)
	// writeFile writes data over the file in place, keeping its owner and
	// permissions, and creates it when it is missing.
	writeFile(path string, data []byte) (fileStat, error)
}

func (localFiles) stat(path string) (fileStat, error) {
	info, err := os.Stat(path)
	if err != nil {
		return fileStat{}, fmt.Errorf("stat %s: %w", path, err)
	}
	return fileStat{size: info.Size(), mod: info.ModTime(), dir: info.IsDir(), rootOwned: ownedByRoot(info)}, nil
}

func (l localFiles) readFile(path string) ([]byte, fileStat, error) {
	data, err := os.ReadFile(path) //nolint:gosec // the file the user opened
	if err != nil {
		return nil, fileStat{}, fmt.Errorf("read %s: %w", path, err)
	}
	st, err := l.stat(path)
	return data, st, err
}

func (l localFiles) writeFile(path string, data []byte) (fileStat, error) {
	if err := os.WriteFile(path, data, 0o644); err != nil { //nolint:gosec // the mode applies only to a file the save creates
		return fileStat{}, fmt.Errorf("write %s: %w", path, err)
	}
	return l.stat(path)
}

func (r remoteFiles) stat(path string) (fileStat, error) {
	info, err := r.client.Stat(path)
	if err != nil {
		return fileStat{}, fmt.Errorf("stat %s: %w", path, err)
	}
	st := fileStat{size: info.Size(), mod: info.ModTime(), dir: info.IsDir()}
	if fs, ok := info.Sys().(*sftp.FileStat); ok {
		st.rootOwned = fs.UID == 0
	}
	return st, nil
}

func (r remoteFiles) readFile(path string) ([]byte, fileStat, error) {
	f, err := r.client.Open(path)
	if err != nil {
		return nil, fileStat{}, fmt.Errorf("open %s: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	var buf bytes.Buffer
	if _, err := f.WriteTo(&buf); err != nil {
		return nil, fileStat{}, fmt.Errorf("read %s: %w", path, err)
	}
	st, err := r.stat(path)
	return buf.Bytes(), st, err
}

func (r remoteFiles) writeFile(path string, data []byte) (fileStat, error) {
	f, err := r.client.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_TRUNC)
	if err != nil {
		return fileStat{}, fmt.Errorf("open %s: %w", path, err)
	}
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return fileStat{}, fmt.Errorf("write %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		return fileStat{}, fmt.Errorf("write %s: %w", path, err)
	}
	return r.stat(path)
}

// sudoNeedsPassword reports whether sudo at the editor's place asks for a
// password, which it doesn't for a NOPASSWD rule.
func sudoNeedsPassword(ctx context.Context, client *ssh.Client) bool {
	_, err := runWithInput(ctx, client, nil, "sudo -n true")
	return err != nil
}

// sudoWriteScript writes its stdin over the file $1 as root. With a password
// it reads that first and has sudo check it on its own, so a wrong one never
// reaches the file; the sudo that writes then runs on the credentials that
// check cached for this shell.
const (
	sudoWriteScript         = `sudo -n -- tee -- "$1" >/dev/null`
	sudoPasswordWriteScript = `IFS= read -r pw || exit 1
printf '%s\n' "$pw" | sudo -S -p '' -v || exit 1
` + sudoWriteScript
)

// sudoWrite writes data over path as root, at the remote of client or on
// this computer when it is nil.
func sudoWrite(ctx context.Context, client *ssh.Client, path, password string, data []byte) error {
	script, input := sudoWriteScript, data
	if password != "" {
		script = sudoPasswordWriteScript
		input = append([]byte(password+"\n"), data...)
	}
	_, err := runWithInput(ctx, client, input, "sh -c "+posixQuote(script)+" sh "+posixQuote(path))
	return err
}

// runWithInput runs command with input on its stdin, through sh at the
// remote of client, or on this computer when it is nil.
func runWithInput(ctx context.Context, client *ssh.Client, input []byte, command string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	var err error
	if client == nil {
		cmd := exec.CommandContext(ctx, "sh", "-c", command) //nolint:gosec // the app's own sudo scripts
		cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(input), &stdout, &stderr
		hideConsole(cmd)
		err = cmd.Run()
	} else {
		var s *ssh.Session
		if s, err = client.NewSession(); err != nil {
			return nil, fmt.Errorf("open session: %w", err)
		}
		defer func() { _ = s.Close() }()
		s.Stdin, s.Stdout, s.Stderr = bytes.NewReader(input), &stdout, &stderr
		done := make(chan struct{})
		defer close(done)
		go func() {
			select {
			case <-ctx.Done():
				_ = s.Close()
			case <-done:
			}
		}()
		err = s.Run(command)
	}
	if err == nil {
		return stdout.Bytes(), nil
	}
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return nil, errors.New(msg)
	}
	return nil, fmt.Errorf("run %s: %w", strings.Fields(command)[0], err)
}

// writableAt reports whether the account can write path: on this computer
// as the system says, at a remote as test -w there does. An answer that
// can't be had counts as writable, so a save tries and says why it failed.
func writableAt(ctx context.Context, client *ssh.Client, path string) bool {
	if client == nil {
		return localWritable(path)
	}
	out, err := runWithInput(ctx, client, nil, `sh -c 'if test -w "$1"; then echo w; else echo r; fi' sh `+posixQuote(path))
	return err != nil || strings.TrimSpace(string(out)) != "r"
}
