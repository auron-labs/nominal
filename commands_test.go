package main

import (
	"strings"
	"testing"
)

func TestCommandLabel(t *testing.T) {
	for _, c := range []struct{ command, want string }{
		{"bun run dev --host=0.0.0.0 --port=34", "[bun] dev"},
		{"mise run task", "[mise] task"},
		{"npm run build", "[npm] build"},
		{"go run ./cmd/server", "[go] server"},
		{"node /project/server.js", "[node] server.js"},
		{"git commit -m message", "[git] commit"},
		{"mytool --config=prod serve", "[mytool] serve"},
		{`C:\Tools\bun.exe run dev`, "[bun] dev"},
		{"NODE_ENV=production sudo -E /usr/bin/node app.js", "[node] app.js"},
		{"npm run dev -- --open", "[npm] dev"},
		{"cargo run --release", "[cargo] run"},
		{"go run .", "[go] run"},
		{"vim", "vim"},
	} {
		if got := commandLabel(strings.Fields(c.command)); got != c.want {
			t.Errorf("commandLabel(%q) = %q, want %q", c.command, got, c.want)
		}
	}
	// npm retitles itself, which leaves its arguments as one.
	if got := commandLabel([]string{"npm run build"}); got != "[npm] build" {
		t.Errorf("retitled npm = %q", got)
	}
	if got := commandLabel(nil); got != "" {
		t.Errorf("no arguments = %q", got)
	}
}
