package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// boat.dev, as documented at https://docs.boat.dev/openapi/boat-v1.yaml.

const (
	boatURL = "https://boat.dev/api/v1"
	// boatTimeout bounds one API call.
	boatTimeout = 30 * time.Second
	// boatMaxBody bounds how much of an answer is read.
	boatMaxBody = 4 << 20
)

var _ = Register(Provider{ID: "boat", Name: "boat.dev", New: func(key string) Client {
	return &boat{key: key, base: boatURL, http: &http.Client{Timeout: boatTimeout}}
}})

type boat struct {
	key, base string
	http      *http.Client
}

// APIError is a request a provider refused. It holds nothing secret, so it can
// be logged.
type APIError struct {
	Provider, Method, Path string
	Status                 int
	Code, Message          string
	RequestID              string
}

func (e *APIError) Error() string {
	s := fmt.Sprintf("%s %s %s: %d", e.Provider, e.Method, e.Path, e.Status)
	if e.Code != "" {
		s += " " + e.Code
	}
	if e.Message != "" {
		s += ": " + e.Message
	}
	if e.RequestID != "" {
		s += " (request " + e.RequestID + ")"
	}
	return s
}

func (e *APIError) Unwrap() error {
	switch e.Status {
	case http.StatusUnauthorized:
		return ErrUnauthorized
	case http.StatusNotFound:
		return ErrNotFound
	}
	return nil
}

// Reason is what to tell the user about err: the provider's own message when
// it gave one.
func Reason(err error) string {
	var api *APIError
	if errors.As(err, &api) && api.Message != "" {
		return api.Message
	}
	return err.Error()
}

// call sends one request and decodes the answer into out, when it isn't nil.
func (b *boat) call(ctx context.Context, method, path string, header http.Header, in, out any) error {
	var body io.Reader
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return fmt.Errorf("boat.dev %s %s: %w", method, path, err)
		}
		body = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, b.base+path, body)
	if err != nil {
		return fmt.Errorf("boat.dev %s %s: %w", method, path, err)
	}
	for name, values := range header {
		req.Header[name] = values
	}
	req.Header.Set("Authorization", "Bearer "+b.key)
	req.Header.Set("Accept", "application/json")
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := b.http.Do(req)
	if err != nil {
		return fmt.Errorf("boat.dev %s %s: %w", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	data, err := io.ReadAll(io.LimitReader(resp.Body, boatMaxBody))
	if err != nil {
		return fmt.Errorf("boat.dev %s %s: read the answer: %w", method, path, err)
	}
	if resp.StatusCode >= http.StatusMultipleChoices {
		return boatError(method, path, resp.StatusCode, data)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("boat.dev %s %s: decode the answer: %w", method, path, err)
	}
	return nil
}

// boatError reads a refusal: {"code","message","requestId"}, or a flat
// {"error":"code","message"}. A body of another shape leaves the status alone.
func boatError(method, path string, status int, data []byte) error {
	e := &APIError{Provider: "boat.dev", Method: method, Path: path, Status: status}
	var answer struct {
		Code      string          `json:"code"`
		Message   string          `json:"message"`
		RequestID string          `json:"requestId"`
		Error     json.RawMessage `json:"error"`
	}
	if json.Unmarshal(data, &answer) != nil {
		return e
	}
	e.Code, e.Message, e.RequestID = answer.Code, answer.Message, answer.RequestID
	if e.Code == "" {
		_ = json.Unmarshal(answer.Error, &e.Code) // left "" when error is an object
	}
	return e
}

func (b *boat) Verify(ctx context.Context) error {
	return b.call(ctx, http.MethodGet, "/me", nil, nil, nil)
}

func (b *boat) Options(ctx context.Context) (Options, error) {
	// The answer also holds the environments' secrets, which are not decoded.
	var envs struct {
		Environments []struct {
			Name      string `json:"name"`
			IsDefault bool   `json:"isDefault"`
		} `json:"environments"`
	}
	if err := b.call(ctx, http.MethodGet, "/environments", nil, nil, &envs); err != nil {
		return Options{}, err
	}
	var o Options
	for _, e := range envs.Environments {
		o.Environments = append(o.Environments, e.Name)
		if e.IsDefault {
			o.DefaultEnvironment = e.Name
		}
	}
	var saved struct {
		Snapshots []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"snapshots"`
	}
	// Saved snapshots are part of some plans only; without them a machine can
	// still be created from the base image.
	if err := b.call(ctx, http.MethodGet, "/saved-snapshots", nil, nil, &saved); err != nil {
		slog.WarnContext(ctx, "sandbox: list saved snapshots", "error", err)
		return o, nil
	}
	for _, s := range saved.Snapshots {
		if s.Status == "ready" {
			o.Snapshots = append(o.Snapshots, s.Name)
		}
	}
	return o, nil
}

type boatSandbox struct {
	ID    string `json:"id"`
	State string `json:"state"`
	IP    string `json:"ip"`
	Error string `json:"error"`
}

func (s boatSandbox) machine() Machine {
	m := Machine{ID: s.ID, Address: s.IP, Reason: s.Error}
	switch s.State {
	case "ready", "idle", "running":
		m.State = StateRunning
	case "archiving", "archived":
		m.State = StateStopped
	case "error", "cancelled":
		m.State = StateFailed
	default: // init, provisioning, provisioned, cloning
		m.State = StatePending
	}
	return m
}

func (b *boat) sandbox(ctx context.Context, method, path string, in any) (Machine, error) {
	var answer struct {
		Sandbox boatSandbox `json:"sandbox"`
	}
	if err := b.call(ctx, method, path, nil, in, &answer); err != nil {
		return Machine{}, err
	}
	if answer.Sandbox.ID == "" {
		return Machine{}, fmt.Errorf("boat.dev %s %s: the answer names no sandbox", method, path)
	}
	return answer.Sandbox.machine(), nil
}

func (b *boat) Create(ctx context.Context, req CreateRequest) (Machine, error) {
	// A null ttlSeconds turns off the auto-stop, which is otherwise an hour.
	body := map[string]any{"name": req.Name, "ttlSeconds": nil}
	if req.Environment != "" {
		body["environment"] = req.Environment
	}
	if req.Snapshot != "" {
		body["from"] = req.Snapshot
	}
	return b.sandbox(ctx, http.MethodPost, "/sandboxes", body)
}

func (b *boat) Machine(ctx context.Context, id string) (Machine, error) {
	return b.sandbox(ctx, http.MethodGet, "/sandboxes/"+url.PathEscape(id), nil)
}

func (b *boat) Authorize(ctx context.Context, id, publicKey string) (Access, error) {
	path := "/sandboxes/" + url.PathEscape(id) + "/sshkey"
	var answer struct {
		MachineIP   string `json:"machineIp"`
		SSHUser     string `json:"sshUser"`
		HostKey     string `json:"hostKey"`
		SSHEndpoint string `json:"sshEndpoint"`
	}
	if err := b.call(ctx, http.MethodPost, path, nil, map[string]string{"key": publicKey}, &answer); err != nil {
		return Access{}, err
	}
	a := Access{Host: answer.MachineIP, Port: 22, User: answer.SSHUser, HostKey: strings.TrimSpace(answer.HostKey)}
	if a.User == "" {
		a.User = "user"
	}
	// A machine without a public IPv4 of its own is reached through a
	// forwarded host and port.
	if answer.SSHEndpoint != "" {
		host, port, err := net.SplitHostPort(answer.SSHEndpoint)
		if err != nil {
			return Access{}, fmt.Errorf("boat.dev POST %s: SSH endpoint: %w", path, err)
		}
		if a.Port, err = strconv.Atoi(port); err != nil {
			return Access{}, fmt.Errorf("boat.dev POST %s: SSH endpoint: %w", path, err)
		}
		a.Host = host
	}
	if a.Host == "" {
		return Access{}, fmt.Errorf("boat.dev POST %s: the answer has no address", path)
	}
	return a, nil
}

func (b *boat) Delete(ctx context.Context, id string) error {
	header := http.Header{}
	header.Set("X-Ascii-Confirm-Delete", id)
	return b.call(ctx, http.MethodDelete, "/sandboxes/"+url.PathEscape(id), header, nil, nil)
}
