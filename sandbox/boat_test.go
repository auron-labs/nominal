package sandbox

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"
)

func testBoat(t *testing.T, handler http.HandlerFunc) *boat {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return &boat{key: "boat_test", base: server.URL, http: server.Client()}
}

func TestCreateTurnsOffAutoStop(t *testing.T) {
	var body map[string]any
	b := testBoat(t, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		w.WriteHeader(http.StatusAccepted)
		_, _ = io.WriteString(w, `{"ok":true,"sandbox":{"id":"bx_23456789","state":"provisioning","ip":null}}`)
	})
	m, err := b.Create(context.Background(), CreateRequest{Name: "boat-heron", Environment: "staging"})
	if err != nil {
		t.Fatal(err)
	}
	if m.ID != "bx_23456789" || m.State != StatePending {
		t.Fatalf("machine = %+v", m)
	}
	// Leaving ttlSeconds out would stop the machine after an hour.
	if ttl, sent := body["ttlSeconds"]; !sent || ttl != nil {
		t.Fatalf("body = %v", body)
	}
	if _, sent := body["from"]; sent || body["environment"] != "staging" {
		t.Fatalf("body = %v", body)
	}
}

func TestAuthorizeUsesTheForwardedEndpoint(t *testing.T) {
	b := testBoat(t, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, `{"ok":true,"machineIp":"2001:db8::1","sshUser":"user","hostKey":"ssh-ed25519 AAAA","sshEndpoint":"203.0.113.10:22001"}`)
	})
	a, err := b.Authorize(context.Background(), "bx_23456789", "ssh-ed25519 BBBB")
	if err != nil {
		t.Fatal(err)
	}
	if want := (Access{Host: "203.0.113.10", Port: 22001, User: "user", HostKey: "ssh-ed25519 AAAA"}); a != want {
		t.Fatalf("access = %+v", a)
	}
}

func TestRefusalsNameTheirCause(t *testing.T) {
	for _, test := range []struct {
		status          int
		body, code      string
		is              error
		message, reason string
	}{
		{401, `{"ok":false,"code":"unauthorized","message":"Bad key.","requestId":"req_1"}`, "unauthorized", ErrUnauthorized, "Bad key.", "Bad key."},
		{404, `{"ok":false,"code":"not_found","message":"No such sandbox."}`, "not_found", ErrNotFound, "No such sandbox.", "No such sandbox."},
		{402, `{"error":"billing_required","message":"Add credit."}`, "billing_required", nil, "Add credit.", "Add credit."},
		{502, `<html>bad gateway</html>`, "", nil, "", "boat.dev GET /sandboxes/bx_1: 502"},
	} {
		b := testBoat(t, func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(test.status)
			_, _ = io.WriteString(w, test.body)
		})
		_, err := b.Machine(context.Background(), "bx_1")
		var api *APIError
		if !errors.As(err, &api) || api.Code != test.code || api.Message != test.message {
			t.Fatalf("%d: error = %v", test.status, err)
		}
		if test.is != nil && !errors.Is(err, test.is) {
			t.Fatalf("%d: %v is not %v", test.status, err, test.is)
		}
		if got := Reason(err); got != test.reason {
			t.Fatalf("%d: reason = %q", test.status, got)
		}
	}
}

func TestDeleteConfirmsTheSandbox(t *testing.T) {
	b := testBoat(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.Header.Get("X-Ascii-Confirm-Delete") != "bx_23456789" {
			w.WriteHeader(http.StatusConflict)
			return
		}
		w.WriteHeader(http.StatusAccepted)
	})
	if err := b.Delete(context.Background(), "bx_23456789"); err != nil {
		t.Fatal(err)
	}
}
