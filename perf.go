package main

import (
	"context"
	"path"
	"strings"

	"github.com/auron-labs/mygo/framework/errorreport"
)

type tracedKey struct{}

// track times an action that finishes off the main thread, as a transaction
// called name, and has the click or key that started it wait for the result
// before its latency is measured. Call it, and finish once the result is
// applied, on the main thread. name must not hold anything of the user's.
func (a *app) track(ctx context.Context, name string) (context.Context, func(error)) {
	release := a.holdInteraction()
	ctx, finish := errorreport.StartSpan(ctx, "action", name)
	return context.WithValue(ctx, tracedKey{}, true), func(err error) {
		finish(err)
		release()
	}
}

// step times a part of a tracked action. Under any other context, such as a
// poll's, it times nothing rather than sending a transaction for each call.
func step(ctx context.Context, name string) func(error) {
	if ctx.Value(tracedKey{}) == nil {
		return func(error) {}
	}
	_, finish := errorreport.StartSpan(ctx, "step", name)
	return finish
}

// commandName names a command for a trace by its program and subcommands,
// leaving out the other arguments, which hold paths and names.
func commandName(program string, args []string) string {
	words := []string{path.Base(strings.ReplaceAll(program, `\`, "/"))}
	for _, arg := range args[:min(2, len(args))] {
		if arg == "" || arg[0] == '-' || strings.Trim(arg, "abcdefghijklmnopqrstuvwxyz-") != "" {
			break
		}
		words = append(words, arg)
	}
	return strings.Join(words, " ")
}
