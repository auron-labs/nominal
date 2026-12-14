package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"nominal/locales"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/auron-labs/mygo/framework/errorreport"
	"github.com/auron-labs/mygo/plugins/terminal"
	"github.com/auron-labs/mygo/transfer"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
)

var errUploadFolder = errors.New("folders can't be uploaded")

// pasteClipboard takes a paste that the pane's program can't use as it is:
// copied files and images. It reports whether it took it; the terminal pastes
// anything else.
func (a *app) pasteClipboard(p *pane, d transfer.Data) bool {
	local := p.session.place.kind == placeLocal
	// No files is an error too, and leaves the list empty.
	if files, _ := d.Files(); len(files) > 0 {
		if !local {
			a.sendFiles(p, files, nil)
			return true
		}
		if readsClipboard(p.term) {
			return false
		}
		p.term.Paste(quotePaths(files, p.windowsShell()))
		return true
	}
	if text, _ := d.Read(transfer.Text); len(text) > 0 || readsClipboard(p.term) {
		return false
	}
	png, err := d.Read(transfer.PNG)
	if err != nil || len(png) == 0 {
		return false
	}
	if local {
		a.sendFiles(p, nil, png)
		return true
	}
	a.pasteAsk.p, a.pasteAsk.term, a.pasteAsk.image, a.pasteOpen = p, p.term, png, true
	a.changed()
	return true
}

// answerPaste sends the image waiting on the question to its pane, as an
// uploaded file or as base64 text.
func (a *app) answerPaste(asBase64 bool) {
	p, term, image := a.pasteAsk.p, a.pasteAsk.term, a.pasteAsk.image
	a.pasteOpen, a.focusTerminal = false, true
	// The pane may have closed or reconnected while the question was up.
	if p.closed || p.term != term || p.status != statusConnected {
		return
	}
	if asBase64 {
		term.Paste(base64.StdEncoding.EncodeToString(image))
		return
	}
	a.sendFiles(p, nil, image)
}

// dropFiles takes files dropped on a pane of another system, which can't
// reach them where they are.
func (a *app) dropFiles(p *pane, files []string) bool {
	if p.session.place.kind == placeLocal {
		return false
	}
	a.sendFiles(p, files, nil)
	return true
}

// readsClipboard reports whether the program takes pastes itself (the Kitty
// clipboard protocol, mode 5522), images included. The terminal only says so
// in its snapshot, which holds the modes programs set.
func readsClipboard(t *terminal.Terminal) bool {
	return bytes.Contains(t.Snapshot(), []byte("\x1b[?5522h"))
}

// quotePaths is what is typed for paths: each quoted, with a space after it.
func quotePaths(paths []string, windows bool) string {
	var b strings.Builder
	for _, p := range paths {
		b.WriteString(shellQuote(p, windows) + " ")
	}
	return b.String()
}

// sendFiles makes files, or else image, readable where the pane's program
// runs, and types their paths there.
func (a *app) sendFiles(p *pane, files []string, image []byte) {
	pl, term, client := p.session.place, p.term, p.client
	var herdrSSH *sshHerdr // a herdr pane has its host's connection
	if hp := a.herdr[pl.key()]; hp != nil && p.herdrPane != "" {
		herdrSSH, _ = hp.host.(*sshHerdr)
	}
	p.sending++
	traced, finish := a.track(context.Background(), "paste files")
	go func() {
		defer errorreport.RecoverAndRepanicWithTags("terminal.paste", "files")
		var (
			paths []string
			err   error
		)
		switch pl.kind {
		case placeLocal: // only an image: local files have their paths
			var file string
			file, err = saveImage(image)
			paths = []string{file}
		case placeWSL:
			paths, err = wslFiles(pl.distro, files, image)
		case placeRemote:
			if herdrSSH != nil {
				ctx, cancel := context.WithTimeout(traced, dialTimeout)
				client, err = herdrSSH.sshClient(ctx)
				cancel()
			}
			if err == nil {
				done := step(traced, "upload")
				paths, err = uploadFiles(client, files, image)
				done(err)
			}
		}
		a.update(func() {
			defer finish(err)
			p.sending--
			switch {
			case errors.Is(err, errUploadFolder):
				a.failure = locales.FoldersNotUploaded()
			case err != nil:
				a.report(fmt.Errorf("paste files to %s: %w", pl.label(), err))
			case !p.closed && p.term == term && p.status == statusConnected:
				term.Paste(quotePaths(paths, p.windowsShell()))
			}
		})
	}()
}

// uploadFiles copies files, or else image, into new private folders of the
// remote's /tmp, which other users share, and returns their paths there.
func uploadFiles(client *ssh.Client, files []string, image []byte) ([]string, error) {
	if client == nil {
		return nil, errors.New("not connected")
	}
	c, err := sftp.NewClient(client)
	if err != nil {
		return nil, fmt.Errorf("open SFTP: %w", err)
	}
	defer func() { _ = c.Close() }()
	if image != nil {
		p, err := upload(c, "image.png", bytes.NewReader(image))
		if err != nil {
			return nil, err
		}
		return []string{p}, nil
	}
	// All are checked first, so that a folder uploads nothing.
	for _, f := range files {
		info, err := os.Stat(f)
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", f, err)
		}
		if info.IsDir() {
			return nil, errUploadFolder
		}
	}
	paths := make([]string, 0, len(files))
	for _, f := range files {
		src, err := os.Open(f) //nolint:gosec // a file the user pasted or dropped
		if err != nil {
			return nil, fmt.Errorf("read %s: %w", f, err)
		}
		p, err := upload(c, filepath.Base(f), src)
		_ = src.Close()
		if err != nil {
			return nil, err
		}
		paths = append(paths, p)
	}
	return paths, nil
}

func upload(c *sftp.Client, name string, src io.Reader) (string, error) {
	dir := "/tmp/mygo-" + rand.Text()
	if err := c.Mkdir(dir); err != nil {
		return "", fmt.Errorf("create %s: %w", dir, err)
	}
	if err := c.Chmod(dir, 0o700); err != nil {
		return "", fmt.Errorf("protect %s: %w", dir, err)
	}
	to := path.Join(dir, name)
	dst, err := c.Create(to)
	if err != nil {
		return "", fmt.Errorf("create %s: %w", to, err)
	}
	_, err = io.Copy(dst, src)
	if err := errors.Join(err, dst.Close()); err != nil {
		_ = c.Remove(to)
		return "", fmt.Errorf("upload %s: %w", to, err)
	}
	return to, nil
}

// saveImage writes image to a new private temporary folder.
func saveImage(image []byte) (string, error) {
	dir, err := os.MkdirTemp("", "mygo-paste-")
	if err != nil {
		return "", fmt.Errorf("save the image: %w", err)
	}
	file := filepath.Join(dir, "image.png")
	if err := os.WriteFile(file, image, 0o600); err != nil {
		return "", fmt.Errorf("save the image: %w", err)
	}
	return file, nil
}

// wslFiles is files, or else image saved to the temporary folder, as paths
// of distro.
func wslFiles(distro string, files []string, image []byte) ([]string, error) {
	if image != nil {
		file, err := saveImage(image)
		if err != nil {
			return nil, err
		}
		files = []string{file}
	}
	paths := make([]string, len(files))
	for i, f := range files {
		p, err := wslPath(distro, f)
		if err != nil {
			return nil, err
		}
		paths[i] = p
	}
	return paths, nil
}

// wslPath is the path distro has for a Windows path.
//
// shortcut: drives are taken to be under /mnt, ask wslpath if someone moves
// the automount root.
func wslPath(distro, file string) (string, error) {
	p := strings.ReplaceAll(file, `\`, "/")
	if len(p) > 2 && p[1] == ':' && p[2] == '/' {
		return "/mnt/" + strings.ToLower(p[:1]) + p[2:], nil
	}
	for _, root := range []string{"//wsl.localhost/", "//wsl$/"} {
		if rest, ok := cutPrefixFold(p, root+distro+"/"); ok {
			return "/" + rest, nil
		}
	}
	return "", fmt.Errorf("%s can't be reached from %s", file, distro)
}

func cutPrefixFold(s, prefix string) (string, bool) {
	if len(s) < len(prefix) || !strings.EqualFold(s[:len(prefix)], prefix) {
		return s, false
	}
	return s[len(prefix):], true
}
