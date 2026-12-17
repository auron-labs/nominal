package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestNameLogRecordsRenamesButNotSpinners(t *testing.T) {
	var out bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })

	a := &app{herdr: map[string]*herdrPlace{}}
	snap := &herdrSnapshot{Workspaces: []herdrWorkspace{{ID: "w1", Label: "⠋ build"}}}
	a.herdr["local"] = &herdrPlace{snap: snap}
	a.logNames()

	out.Reset()
	snap.Workspaces[0].Label = "⠙ build"
	a.logNames()
	if out.Len() != 0 {
		t.Fatalf("a spinner was logged: %s", out.String())
	}

	snap.Workspaces[0].Label = "deploy"
	a.logNames()
	if got := out.String(); !strings.Contains(got, "name=deploy") || !strings.Contains(got, `was.name="⠙ build"`) {
		t.Fatalf("the rename was not logged: %q", got)
	}
}
