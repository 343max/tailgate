package daemon

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/343max/tailgate/internal/engine"
	"github.com/343max/tailgate/internal/keychain"
	"github.com/343max/tailgate/internal/keyformat"
	"github.com/343max/tailgate/internal/model"
)

func (d *Daemon) routes() http.Handler {
	mux := http.NewServeMux()

	mux.HandleFunc("GET /v1/health", d.handleHealth)
	mux.HandleFunc("GET /v1/status", d.handleStatus)
	mux.HandleFunc("GET /v1/tailnet", d.handleTailnet)
	mux.HandleFunc("PUT /v1/tailnet", d.handlePutTailnet)
	mux.HandleFunc("DELETE /v1/tailnet/key", d.handleDeleteKey)

	mux.HandleFunc("GET /v1/hosts", d.handleHosts)
	mux.HandleFunc("POST /v1/hosts", d.handleAddHost)
	mux.HandleFunc("POST /v1/hosts/start-all", d.handleStartAll)
	mux.HandleFunc("POST /v1/hosts/stop-all", d.handleStopAll)
	mux.HandleFunc("DELETE /v1/hosts/{name}", d.handleDeleteHost)
	mux.HandleFunc("POST /v1/hosts/{name}/forget-identity", d.handleForgetIdentity)
	mux.HandleFunc("POST /v1/hosts/{name}/start", d.handleStartHost)
	mux.HandleFunc("POST /v1/hosts/{name}/stop", d.handleStopHost)
	mux.HandleFunc("POST /v1/hosts/{name}/restart", d.handleRestartHost)
	mux.HandleFunc("POST /v1/hosts/{name}/access", d.handleAccess)
	mux.HandleFunc("GET /v1/hosts/{name}/logs", d.handleLogs)

	mux.HandleFunc("POST /v1/sessions", d.handleCreateSession)
	mux.HandleFunc("GET /v1/sessions", d.handleSessions)
	mux.HandleFunc("GET /v1/sessions/{id}/watch", d.handleWatchSession)
	mux.HandleFunc("DELETE /v1/sessions/{id}", d.handleDeleteSession)

	mux.HandleFunc("GET /v1/events", d.handleEvents)
	mux.HandleFunc("POST /v1/shutdown", d.handleShutdown)
	return mux
}

type hostView struct {
	Host   model.Host   `json:"host"`
	Status model.Status `json:"status"`
}

type statusResponse struct {
	Version    string               `json:"version"`
	Protocol   int                  `json:"protocol"`
	PID        int                  `json:"pid"`
	Owner      string               `json:"owner"`
	StartedAt  time.Time            `json:"startedAt"`
	Tailnet    model.TailnetProfile `json:"tailnet"`
	KeyPresent bool                 `json:"keyPresent"`
	KeyMasked  string               `json:"keyMasked,omitempty"`
	KeyError   string               `json:"keyError,omitempty"`
	Hosts      []hostView           `json:"hosts"`
	Sessions   []model.Session      `json:"sessions"`
	Warnings   []string             `json:"warnings,omitempty"`
}

func (d *Daemon) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"version":   d.cfg.Version,
		"protocol":  ProtocolVersion,
		"pid":       os.Getpid(),
		"owner":     d.cfg.Owner,
		"startedAt": d.started,
	})
}

func (d *Daemon) handleStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, d.status())
}

func (d *Daemon) status() statusResponse {
	present, masked, keyErr := d.keyStatus()
	if masked == "" {
		masked = d.mgr.Tailnet().KeyMasked
	}
	res := statusResponse{
		Version:    d.cfg.Version,
		Protocol:   ProtocolVersion,
		PID:        os.Getpid(),
		Owner:      d.cfg.Owner,
		StartedAt:  d.started,
		Tailnet:    d.mgr.Tailnet(),
		KeyPresent: present,
		KeyMasked:  masked,
		Hosts:      make([]hostView, 0),
		Sessions:   d.mgr.Sessions(),
		Warnings:   d.warn,
	}
	if keyErr != "" {
		res.KeyError = keyErr
	}
	for _, h := range d.mgr.Hosts() {
		st, _ := d.mgr.Status(h.Name)
		res.Hosts = append(res.Hosts, hostView{Host: h, Status: st})
	}
	return res
}

type tailnetResponse struct {
	Tailnet    model.TailnetProfile `json:"tailnet"`
	KeyPresent bool                 `json:"keyPresent"`
	KeyMasked  string               `json:"keyMasked,omitempty"`
	KeyError   string               `json:"keyError,omitempty"`
}

func (d *Daemon) tailnet() tailnetResponse {
	present, masked, keyErr := d.keyStatus()
	if masked == "" {
		masked = d.mgr.Tailnet().KeyMasked
	}
	return tailnetResponse{Tailnet: d.mgr.Tailnet(), KeyPresent: present, KeyMasked: masked, KeyError: keyErr}
}

func (d *Daemon) handleTailnet(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, d.tailnet())
}

type putTailnetRequest struct {
	AuthKey    string `json:"authKey"`
	ControlURL string `json:"controlURL"`
}

func (d *Daemon) handlePutTailnet(w http.ResponseWriter, r *http.Request) {
	var req putTailnetRequest
	if err := readJSON(r, &req); err != nil {
		httpError(w, http.StatusBadRequest, err)
		return
	}
	key, err := keyformat.Parse(req.AuthKey, req.ControlURL)
	if err != nil {
		httpError(w, http.StatusBadRequest, err)
		return
	}
	if err := d.keys.Set(key.Raw); err != nil {
		httpError(w, http.StatusInternalServerError, err)
		return
	}
	d.keyMu.Lock()
	d.keyPresent = true
	d.keyMasked = keychain.Mask(key.Raw)
	d.keyErr = ""
	d.keyMu.Unlock()
	profile := model.TailnetProfile{
		ControlURL: key.ControlURL,
		Provider:   key.Provider,
		KeyMasked:  keychain.Mask(key.Raw),
	}
	if err := d.mgr.SetTailnet(profile); err != nil {
		httpError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, d.tailnet())
}

func (d *Daemon) handleDeleteKey(w http.ResponseWriter, r *http.Request) {
	if err := d.keys.Delete(); err != nil {
		httpError(w, http.StatusInternalServerError, err)
		return
	}
	if err := d.mgr.RemoveKey(); err != nil {
		httpError(w, http.StatusInternalServerError, err)
		return
	}
	d.keyMu.Lock()
	d.keyPresent = false
	d.keyMasked = ""
	d.keyErr = ""
	d.keyMu.Unlock()
	writeJSON(w, http.StatusOK, d.tailnet())
}

func (d *Daemon) handleHosts(w http.ResponseWriter, r *http.Request) {
	views := make([]hostView, 0)
	for _, h := range d.mgr.Hosts() {
		st, _ := d.mgr.Status(h.Name)
		views = append(views, hostView{Host: h, Status: st})
	}
	writeJSON(w, http.StatusOK, map[string]any{"hosts": views})
}

type addHostRequest struct {
	Name             string             `json:"name"`
	Upstream         string             `json:"upstream"`
	Access           model.AccessPolicy `json:"access"`
	HTTPRedirect     *bool              `json:"httpRedirect,omitempty"`
	UpstreamInsecure bool               `json:"upstreamInsecure,omitempty"`
	Start            bool               `json:"start,omitempty"`
}

func (d *Daemon) handleAddHost(w http.ResponseWriter, r *http.Request) {
	var req addHostRequest
	if err := readJSON(r, &req); err != nil {
		httpError(w, http.StatusBadRequest, err)
		return
	}
	h := model.Host{
		Name:             req.Name,
		Upstream:         req.Upstream,
		Access:           req.Access,
		HTTPRedirect:     true,
		UpstreamInsecure: req.UpstreamInsecure,
	}
	if req.HTTPRedirect != nil {
		h.HTTPRedirect = *req.HTTPRedirect
	}
	start := req.Start || queryBool(r, "start")
	if err := d.mgr.AddHost(h, start); err != nil {
		httpError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusCreated, d.status())
}

func (d *Daemon) handleDeleteHost(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := d.mgr.RemoveHost(name, queryBool(r, "forget")); err != nil {
		httpError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, d.status())
}

func (d *Daemon) handleForgetIdentity(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := d.mgr.ForgetIdentity(name); err != nil {
		httpError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, d.status())
}

func (d *Daemon) handleStartHost(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var err error
	if queryBool(r, "wait") {
		_, err = d.mgr.StartHostWait(r.Context(), name)
	} else {
		err = d.mgr.StartHost(r.Context(), name)
	}
	if err != nil {
		httpError(w, http.StatusConflict, err)
		return
	}
	writeJSON(w, http.StatusOK, d.status())
}

func (d *Daemon) handleStopHost(w http.ResponseWriter, r *http.Request) {
	if err := d.mgr.StopHost(r.PathValue("name")); err != nil {
		httpError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, d.status())
}

func (d *Daemon) handleRestartHost(w http.ResponseWriter, r *http.Request) {
	if err := d.mgr.RestartHost(r.Context(), r.PathValue("name")); err != nil {
		httpError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, d.status())
}

func (d *Daemon) handleAccess(w http.ResponseWriter, r *http.Request) {
	var p model.AccessPolicy
	if err := readJSON(r, &p); err != nil {
		httpError(w, http.StatusBadRequest, err)
		return
	}
	if err := d.mgr.SetAccess(r.PathValue("name"), p); err != nil {
		httpError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, d.status())
}

func (d *Daemon) handleStartAll(w http.ResponseWriter, r *http.Request) {
	errs := d.mgr.StartAll(r.Context())
	writeJSON(w, http.StatusOK, map[string]any{"status": d.status(), "errors": errStrings(errs)})
}

func (d *Daemon) handleStopAll(w http.ResponseWriter, r *http.Request) {
	errs := d.mgr.StopAll()
	writeJSON(w, http.StatusOK, map[string]any{"status": d.status(), "errors": errStrings(errs)})
}

func (d *Daemon) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	var req addHostRequest
	if err := readJSON(r, &req); err != nil {
		httpError(w, http.StatusBadRequest, err)
		return
	}
	spec := engine.Spec{
		Name:             req.Name,
		Upstream:         req.Upstream,
		Access:           req.Access,
		HTTPRedirect:     true,
		UpstreamInsecure: req.UpstreamInsecure,
	}
	if req.HTTPRedirect != nil {
		spec.HTTPRedirect = *req.HTTPRedirect
	}
	id, err := d.mgr.CreateSession(r.Context(), spec)
	if err != nil {
		httpError(w, http.StatusConflict, err)
		return
	}
	var sess model.Session
	if queryBool(r, "wait") {
		sess, err = d.mgr.WaitSession(r.Context(), id)
		if err != nil {
			_ = d.mgr.StopSession(id)
			httpError(w, http.StatusConflict, err)
			return
		}
	} else {
		sess = model.Session{ID: id, Name: req.Name, Upstream: req.Upstream}
		if st, ok := d.mgr.Status(req.Name); ok {
			sess.Status = st
		}
	}
	writeJSON(w, http.StatusCreated, map[string]any{"id": id, "session": sess})
}

func (d *Daemon) handleSessions(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"sessions": d.mgr.Sessions()})
}

func (d *Daemon) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	if err := d.mgr.StopSession(r.PathValue("id")); err != nil {
		httpError(w, http.StatusNotFound, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *Daemon) handleWatchSession(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	found := false
	for _, s := range d.mgr.Sessions() {
		if s.ID == id {
			found = true
			break
		}
	}
	if !found {
		httpError(w, http.StatusNotFound, fmt.Errorf("no session %q", id))
		return
	}
	defer d.mgr.StopSession(id)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-t.C:
			if !d.mgr.HasSession(id) {
				return
			}
			fmt.Fprint(w, ": ping\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

func (d *Daemon) handleLogs(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	tail := 200
	if v := r.URL.Query().Get("tail"); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			tail = n
		}
	}
	lines := d.mgr.Logs(name, tail)
	if !queryBool(r, "follow") {
		writeJSON(w, http.StatusOK, map[string]any{"lines": lines})
		return
	}

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)
	writeLine := func(line string) {
		data, _ := json.Marshal(map[string]string{"line": line})
		fmt.Fprintf(w, "data: %s\n\n", data)
		if flusher != nil {
			flusher.Flush()
		}
	}
	for _, line := range lines {
		writeLine(line)
	}
	last := len(lines)
	t := time.NewTicker(500 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case <-t.C:
			all := d.mgr.Logs(name, 0)
			if len(all) < last {
				last = 0
			}
			for _, line := range all[last:] {
				writeLine(line)
			}
			last = len(all)
		}
	}
}

func (d *Daemon) handleEvents(w http.ResponseWriter, r *http.Request) {
	ch := d.hub.subscribe()
	defer d.hub.unsubscribe(ch)

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	flusher, _ := w.(http.Flusher)
	if flusher != nil {
		flusher.Flush()
	}
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case data := <-ch:
			fmt.Fprintf(w, "data: %s\n\n", data)
			if flusher != nil {
				flusher.Flush()
			}
		case <-t.C:
			fmt.Fprint(w, ": ping\n\n")
			if flusher != nil {
				flusher.Flush()
			}
		}
	}
}

func (d *Daemon) handleShutdown(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusAccepted)
	d.requestShutdown()
}

func readJSON(r *http.Request, dst any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid JSON: %w", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func httpError(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]any{"error": err.Error()})
}

func queryBool(r *http.Request, key string) bool {
	switch strings.ToLower(r.URL.Query().Get(key)) {
	case "1", "true", "yes", "on":
		return true
	default:
		return false
	}
}

func errStrings(errs []error) []string {
	out := make([]string, 0, len(errs))
	for _, err := range errs {
		if err != nil {
			out = append(out, err.Error())
		}
	}
	return out
}
