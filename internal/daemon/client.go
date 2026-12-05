package daemon

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/343max/tailgate/internal/model"
	"github.com/343max/tailgate/internal/state"
)

// Client talks to the daemon over its Unix socket.
type Client struct {
	socket string
	hc     *http.Client
}

func NewClient(socket string) *Client {
	tr := &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		},
	}
	return &Client{socket: socket, hc: &http.Client{Transport: tr}}
}

func DefaultClient() (*Client, error) {
	if socket := os.Getenv("TAILGATE_SOCKET"); socket != "" {
		return NewClient(socket), nil
	}
	dir, err := state.DefaultDir()
	if err != nil {
		return nil, err
	}
	return NewClient(dir + "/daemon.sock"), nil
}

type Health struct {
	Version   string    `json:"version"`
	Protocol  int       `json:"protocol"`
	PID       int       `json:"pid"`
	Owner     string    `json:"owner"`
	StartedAt time.Time `json:"startedAt"`
}

type HostView struct {
	Host   model.Host   `json:"host"`
	Status model.Status `json:"status"`
}

type Status struct {
	Version    string               `json:"version"`
	Protocol   int                  `json:"protocol"`
	PID        int                  `json:"pid"`
	Owner      string               `json:"owner"`
	StartedAt  time.Time            `json:"startedAt"`
	Tailnet    model.TailnetProfile `json:"tailnet"`
	KeyPresent bool                 `json:"keyPresent"`
	KeyMasked  string               `json:"keyMasked,omitempty"`
	KeyError   string               `json:"keyError,omitempty"`
	Hosts      []HostView           `json:"hosts"`
	Sessions   []model.Session      `json:"sessions"`
	Warnings   []string             `json:"warnings,omitempty"`
}

type TailnetState struct {
	Tailnet    model.TailnetProfile `json:"tailnet"`
	KeyPresent bool                 `json:"keyPresent"`
	KeyMasked  string               `json:"keyMasked,omitempty"`
	KeyError   string               `json:"keyError,omitempty"`
}

type HostAdd struct {
	Name             string             `json:"name"`
	Upstream         string             `json:"upstream"`
	Access           model.AccessPolicy `json:"access"`
	HTTPRedirect     *bool              `json:"httpRedirect,omitempty"`
	UpstreamInsecure bool               `json:"upstreamInsecure,omitempty"`
	Start            bool               `json:"start,omitempty"`
}

func (c *Client) Health(ctx context.Context) (Health, error) {
	var v Health
	_, err := c.do(ctx, http.MethodGet, "/v1/health", nil, &v)
	return v, err
}

func (c *Client) Status(ctx context.Context) (Status, error) {
	var v Status
	_, err := c.do(ctx, http.MethodGet, "/v1/status", nil, &v)
	return v, err
}

func (c *Client) Tailnet(ctx context.Context) (TailnetState, error) {
	var v TailnetState
	_, err := c.do(ctx, http.MethodGet, "/v1/tailnet", nil, &v)
	return v, err
}

func (c *Client) Hosts(ctx context.Context) ([]HostView, error) {
	var v struct {
		Hosts []HostView `json:"hosts"`
	}
	_, err := c.do(ctx, http.MethodGet, "/v1/hosts", nil, &v)
	return v.Hosts, err
}

func (c *Client) AddHost(ctx context.Context, req HostAdd) error {
	_, err := c.do(ctx, http.MethodPost, "/v1/hosts", req, nil)
	return err
}

func (c *Client) DeleteHost(ctx context.Context, name string, forget bool) error {
	path := "/v1/hosts/" + name
	if forget {
		path += "?forget=true"
	}
	_, err := c.do(ctx, http.MethodDelete, path, nil, nil)
	return err
}

func (c *Client) StartHost(ctx context.Context, name string, wait bool) (Status, error) {
	path := "/v1/hosts/" + name + "/start"
	if wait {
		path += "?wait=true"
	}
	var v Status
	_, err := c.do(ctx, http.MethodPost, path, nil, &v)
	return v, err
}

func (c *Client) StopHost(ctx context.Context, name string) error {
	_, err := c.do(ctx, http.MethodPost, "/v1/hosts/"+name+"/stop", nil, nil)
	return err
}

func (c *Client) RestartHost(ctx context.Context, name string) (Status, error) {
	var v Status
	_, err := c.do(ctx, http.MethodPost, "/v1/hosts/"+name+"/restart", nil, &v)
	return v, err
}

func (c *Client) SetAccess(ctx context.Context, name string, p model.AccessPolicy) error {
	_, err := c.do(ctx, http.MethodPost, "/v1/hosts/"+name+"/access", p, nil)
	return err
}

type SessionResponse struct {
	ID      string        `json:"id"`
	Session model.Session `json:"session"`
}

func (c *Client) CreateSession(ctx context.Context, req HostAdd, wait bool) (SessionResponse, error) {
	path := "/v1/sessions"
	if wait {
		path += "?wait=true"
	}
	var v SessionResponse
	_, err := c.do(ctx, http.MethodPost, path, req, &v)
	return v, err
}

func (c *Client) DeleteSession(ctx context.Context, id string) error {
	_, err := c.do(ctx, http.MethodDelete, "/v1/sessions/"+id, nil, nil)
	return err
}

// WatchSession blocks until the daemon closes the session stream. A nil error
// means the session ended; a non-nil error means the daemon went away.
func (c *Client) WatchSession(ctx context.Context, id string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/v1/sessions/"+id+"/watch", nil)
	if err != nil {
		return err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "event:") {
			if strings.Contains(line, "ended") {
				return nil
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return nil
}

// FollowLogs streams a host's log lines until ctx is cancelled.
func (c *Client) FollowLogs(ctx context.Context, name string, fn func(string)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://unix/v1/hosts/"+name+"/logs?follow=true", nil)
	if err != nil {
		return err
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var v struct {
			Line string `json:"line"`
		}
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &v) == nil {
			fn(v.Line)
		}
	}
	return sc.Err()
}

func (c *Client) Logs(ctx context.Context, name string, tail int) ([]string, error) {
	var v struct {
		Lines []string `json:"lines"`
	}
	_, err := c.do(ctx, http.MethodGet, fmt.Sprintf("/v1/hosts/%s/logs?tail=%d", name, tail), nil, &v)
	return v.Lines, err
}

func (c *Client) Shutdown(ctx context.Context) error {
	_, err := c.do(ctx, http.MethodPost, "/v1/shutdown", nil, nil)
	return err
}

func (c *Client) do(ctx context.Context, method, path string, body any, out any) (int, error) {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return 0, err
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://unix"+path, rdr)
	if err != nil {
		return 0, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&e)
		if e.Error == "" {
			e.Error = resp.Status
		}
		return resp.StatusCode, fmt.Errorf("%s", e.Error)
	}
	if out != nil {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return resp.StatusCode, err
		}
	}
	return resp.StatusCode, nil
}
