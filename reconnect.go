package main

import (
	"context"
	"nominal/locales"
	"time"
)

const (
	retryBase  = 3 * time.Second
	retryLimit = 30 * time.Second
)

// reconnection is an SSH pane that lost its connection: the pane keeps its
// last frame under a card that says why, and tries again by itself when the
// cause may pass.
type reconnection struct {
	attempt int
	// at is when the next try starts, zero while the pane waits for the user.
	at     time.Time
	cancel context.CancelFunc
	// warned is set once the user was told that keys are not sent.
	warned bool
}

func (r *reconnection) stop() {
	if r.cancel != nil {
		r.cancel()
	}
	r.at = time.Time{}
}

// connectionLost shows p as reconnecting, for cause. With retry it tries
// again after a growing delay.
func (a *app) connectionLost(p *pane, cause string, retry bool) {
	r := p.recon
	if r == nil {
		r = &reconnection{}
		p.recon = r
	}
	r.stop()
	p.status, p.failure, p.command = statusFailed, cause, commandRun{}
	a.sandboxTrouble(p.remote())
	// A machine that is gone is not worth another try.
	if a.sandboxHealthOf(p.session.place) == sandboxRemoved {
		return
	}
	if !retry {
		return
	}
	delay := min(a.retryBase<<r.attempt, retryLimit)
	r.attempt = min(r.attempt+1, 10)
	r.at = time.Now().Add(delay)
	ctx, cancel := context.WithCancel(context.Background())
	r.cancel = cancel
	at := r.at
	go func() {
		// Each tick redraws the countdown on the card.
		for time.Now().Before(at) {
			select {
			case <-ctx.Done():
				return
			case <-time.After(min(time.Second, time.Until(at))):
				a.update(func() {})
			}
		}
		a.update(func() {
			if ctx.Err() == nil {
				a.reconnect(p) //nolint:contextcheck // the retry runs on the main thread, not under this wait
			}
		})
	}()
}

// keysWhileLost tells the user once per disconnect that the keys they type
// go nowhere. The ended terminal sends nothing, so the key is not taken.
func (a *app) keysWhileLost(p *pane) bool {
	if r := p.recon; r != nil && !r.warned {
		r.warned = true
		a.failure = locales.KeysNotSent()
		a.changed()
	}
	return false
}
