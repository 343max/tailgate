package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/343max/tailgate/internal/model"
)

// StateStore is the persistence surface the manager needs. *state.Store
// satisfies it.
type StateStore interface {
	Load() (*model.State, []string, error)
	Save(*model.State) error
	Mutate(func(*model.State) error) (*model.State, error)
}

// KeyStore is the Keychain surface the manager needs. *keychain.Store
// satisfies it.
type KeyStore interface {
	Get() (string, error)
	Status() (present bool, masked string, err error)
	Delete() error
}

// Event is a lifecycle notification for the app/CLI.
type Event struct {
	Type      string                `json:"type"`
	Name      string                `json:"name,omitempty"`
	SessionID string                `json:"sessionID,omitempty"`
	Phase     model.Phase           `json:"phase,omitempty"`
	Status    *model.Status         `json:"status,omitempty"`
	Profile   *model.TailnetProfile `json:"profile,omitempty"`
	Error     string                `json:"error,omitempty"`
	At        time.Time             `json:"at"`
}

type sessionRun struct {
	id      string
	runtime *Runtime
	spec    Spec
	created time.Time
}

// Manager owns every runtime in one daemon process.
type Manager struct {
	mu       sync.Mutex
	store    StateStore
	keys     KeyStore
	baseDir  string
	state    *model.State
	runtimes map[string]*Runtime
	sessions map[string]*sessionRun
	certSem  chan struct{}
	emit     func(Event)
	shutdown bool
	lifeCtx  context.Context
}

func NewManager(store StateStore, keys KeyStore, baseDir string, emit func(Event)) (*Manager, []string, error) {
	if emit == nil {
		emit = func(Event) {}
	}
	st, warnings, err := store.Load()
	if err != nil {
		return nil, nil, err
	}
	m := &Manager{
		store:    store,
		keys:     keys,
		baseDir:  baseDir,
		state:    st,
		runtimes: make(map[string]*Runtime),
		sessions: make(map[string]*sessionRun),
		certSem:  make(chan struct{}, 2),
		emit:     emit,
		lifeCtx:  context.Background(),
	}
	return m, warnings, nil
}

// SetLifetimeContext sets the context used for long-running host/session
// starts. HTTP request contexts must not cancel a start after the request that
// scheduled it has returned.
func (m *Manager) SetLifetimeContext(ctx context.Context) {
	if ctx != nil {
		m.lifeCtx = ctx
	}
}

func (m *Manager) Tailnet() model.TailnetProfile {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state.Tailnet
}

// SetTailnet replaces the profile after a key is saved. It marks the key
// pending (VerifiedAt zero) and stores only the masked form.
func (m *Manager) SetTailnet(profile model.TailnetProfile) error {
	profile = normalizeProfile(profile)
	if err := profile.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	profile.VerifiedAt = time.Time{}
	profile.LastError = ""
	m.state.Tailnet = profile
	return m.saveLocked()
}

// RemoveKey clears the masked hint and any key error. The profile and URLs
// stay usable for display and for already-running hosts.
func (m *Manager) RemoveKey() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state.Tailnet.KeyMasked = ""
	m.state.Tailnet.LastError = ""
	return m.saveLocked()
}

// Restore starts every saved host whose desired state is running.
func (m *Manager) Restore() {
	m.mu.Lock()
	hosts := append([]model.Host(nil), m.state.Hosts...)
	m.mu.Unlock()
	for _, h := range hosts {
		if h.DesiredRunning {
			_ = m.StartHost(context.Background(), h.Name)
		}
	}
}

func (m *Manager) AddHost(h model.Host, start bool) error {
	h = normalizeHost(h)
	if err := h.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	var rt *Runtime
	restart := false
	if existing, ok := m.state.Host(h.Name); ok {
		// Updating config must not silently change the user's running intent.
		h.DesiredRunning = existing.DesiredRunning
		h.CreatedAt = existing.CreatedAt
		restart = existing.Upstream != h.Upstream || existing.HTTPRedirect != h.HTTPRedirect || existing.UpstreamInsecure != h.UpstreamInsecure
		rt = m.runtimes[h.Name]
	} else {
		if _, busy := m.runtimes[h.Name]; busy {
			m.mu.Unlock()
			return fmt.Errorf("host %q is already running", h.Name)
		}
		if m.sessionByNameLocked(h.Name) != nil {
			m.mu.Unlock()
			return fmt.Errorf("a CLI session named %q is active", h.Name)
		}
	}
	if err := m.state.UpsertHost(h); err != nil {
		m.mu.Unlock()
		return err
	}
	if err := m.saveLocked(); err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()
	if rt != nil {
		rt.SetAccess(h.Access)
	}
	if restart && rt != nil {
		go func() { _ = m.RestartHost(context.Background(), h.Name) }()
	}
	if start {
		return m.StartHost(context.Background(), h.Name)
	}
	return nil
}

func (m *Manager) RemoveHost(name string, forgetIdentity bool) error {
	m.mu.Lock()
	if _, ok := m.state.Host(name); !ok {
		m.mu.Unlock()
		return fmt.Errorf("no host named %q", name)
	}
	rt := m.runtimes[name]
	m.mu.Unlock()

	if rt != nil {
		rt.Stop()
		waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = rt.Wait(waitCtx)
		cancel()
	}
	if forgetIdentity {
		if err := os.RemoveAll(filepath.Join(m.baseDir, "nodes", name)); err != nil {
			return fmt.Errorf("forget identity: %w", err)
		}
	}

	m.mu.Lock()
	m.state.RemoveHost(name)
	delete(m.runtimes, name)
	err := m.saveLocked()
	m.mu.Unlock()
	if err == nil {
		m.emit(Event{Type: "host_removed", Name: name, At: time.Now()})
	}
	return err
}

func (m *Manager) StartHost(ctx context.Context, name string) error {
	m.mu.Lock()
	host, ok := m.state.Host(name)
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("no host named %q", name)
	}
	if rt := m.runtimes[name]; rt != nil {
		st := rt.Status()
		if !st.Phase.IsTerminal() {
			m.mu.Unlock()
			return fmt.Errorf("host %q is already %s", name, st.Phase)
		}
	}
	key, err := m.keys.Get()
	if err != nil {
		host.LastPhase = model.PhaseError
		host.LastError = "no auth key: " + err.Error()
		_ = m.saveLocked()
		m.mu.Unlock()
		return fmt.Errorf("host %q: %w", name, err)
	}
	host.DesiredRunning = true
	host.LastPhase = model.PhaseQueued
	host.LastError = ""
	if err := m.saveLocked(); err != nil {
		m.mu.Unlock()
		return err
	}
	spec := m.specLocked(*host, key, false)
	rt := NewRuntime(spec, m.newLog(name))
	m.runtimes[name] = rt
	m.mu.Unlock()

	m.emitStatus(name, "", rt.Status())
	go m.runRuntime(m.lifeCtx, rt, name, "")
	return nil
}

// StartHostWait starts a host and waits until it is running or failed.
func (m *Manager) StartHostWait(ctx context.Context, name string) (model.Status, error) {
	if err := m.StartHost(context.Background(), name); err != nil {
		return model.Status{}, err
	}
	return m.waitStatus(ctx, name)
}

// WaitHost blocks until the host reaches running or error.
func (m *Manager) WaitHost(ctx context.Context, name string) (model.Status, error) {
	return m.waitStatus(ctx, name)
}

func (m *Manager) StopHost(name string) error {
	m.mu.Lock()
	host, ok := m.state.Host(name)
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("no host named %q", name)
	}
	host.DesiredRunning = false
	host.LastPhase = model.PhaseStopped
	host.LastError = ""
	rt := m.runtimes[name]
	if err := m.saveLocked(); err != nil {
		m.mu.Unlock()
		return err
	}
	m.mu.Unlock()

	if rt != nil {
		rt.Stop()
	}
	m.emit(Event{Type: "host_stopped", Name: name, Phase: model.PhaseStopped, At: time.Now()})
	return nil
}

func (m *Manager) RestartHost(ctx context.Context, name string) error {
	if err := m.StopHost(name); err != nil {
		return err
	}
	return m.StartHost(ctx, name)
}

func (m *Manager) SetAccess(name string, policy model.AccessPolicy) error {
	policy = policy.Normalize()
	if err := policy.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	host, ok := m.state.Host(name)
	if !ok {
		m.mu.Unlock()
		return fmt.Errorf("no host named %q", name)
	}
	host.Access = policy
	if err := m.saveLocked(); err != nil {
		m.mu.Unlock()
		return err
	}
	rt := m.runtimes[name]
	m.mu.Unlock()
	if rt != nil {
		rt.SetAccess(policy)
	}
	m.emit(Event{Type: "host_access_changed", Name: name, At: time.Now()})
	return nil
}

func (m *Manager) StartAll(ctx context.Context) []error {
	m.mu.Lock()
	hosts := append([]model.Host(nil), m.state.Hosts...)
	m.mu.Unlock()
	var errs []error
	for _, h := range hosts {
		if err := m.StartHost(ctx, h.Name); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

func (m *Manager) StopAll() []error {
	m.mu.Lock()
	hosts := append([]model.Host(nil), m.state.Hosts...)
	m.mu.Unlock()
	var errs []error
	for _, h := range hosts {
		if err := m.StopHost(h.Name); err != nil {
			errs = append(errs, err)
		}
	}
	for _, id := range m.SessionIDs() {
		if err := m.StopSession(id); err != nil {
			errs = append(errs, err)
		}
	}
	return errs
}

func (m *Manager) Hosts() []model.Host {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.Host, len(m.state.Hosts))
	copy(out, m.state.Hosts)
	return out
}

func (m *Manager) Host(name string) (model.Host, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	h, ok := m.state.Host(name)
	if !ok {
		return model.Host{}, false
	}
	return *h, true
}

// ForgetIdentity stops the host and deletes its local node identity. The saved
// host config remains, so the next start registers a fresh node.
func (m *Manager) ForgetIdentity(name string) error {
	m.mu.Lock()
	rt := m.runtimes[name]
	m.mu.Unlock()
	if rt != nil {
		rt.Stop()
		waitCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		_ = rt.Wait(waitCtx)
		cancel()
	}
	if err := os.RemoveAll(filepath.Join(m.baseDir, "nodes", name)); err != nil {
		return fmt.Errorf("forget identity: %w", err)
	}
	m.emit(Event{Type: "host_identity_forgotten", Name: name, At: time.Now()})
	return nil
}

func (m *Manager) Statuses() []model.Status {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.Status, 0, len(m.state.Hosts)+len(m.sessions))
	for _, h := range m.state.Hosts {
		if rt := m.runtimes[h.Name]; rt != nil {
			st := rt.Status()
			st.DesiredRunning = h.DesiredRunning
			st.Access = h.Access
			out = append(out, st)
			continue
		}
		out = append(out, model.Status{
			Name: h.Name, Phase: model.PhaseStopped, Access: h.Access,
			DesiredRunning: h.DesiredRunning, Error: h.LastError,
		})
	}
	for _, s := range m.sessions {
		st := s.runtime.Status()
		st.Ephemeral = true
		out = append(out, st)
	}
	return out
}

func (m *Manager) Status(name string) (model.Status, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if rt := m.runtimes[name]; rt != nil {
		st := rt.Status()
		if h, ok := m.state.Host(name); ok {
			st.DesiredRunning = h.DesiredRunning
			st.Access = h.Access
		}
		return st, true
	}
	if h, ok := m.state.Host(name); ok {
		return model.Status{
			Name: h.Name, Phase: model.PhaseStopped, Access: h.Access,
			DesiredRunning: h.DesiredRunning, Error: h.LastError,
		}, true
	}
	return model.Status{}, false
}

func (m *Manager) Logs(name string, n int) []string {
	m.mu.Lock()
	rt := m.runtimes[name]
	m.mu.Unlock()
	if rt == nil {
		return nil
	}
	return rt.log.Lines(n)
}

// CreateSession starts an ephemeral serve session and returns its ID.
func (m *Manager) CreateSession(ctx context.Context, spec Spec) (string, error) {
	spec.Ephemeral = true
	if err := model.ValidateName(spec.Name); err != nil {
		return "", err
	}
	spec.Access = spec.Access.Normalize()
	if err := spec.Access.Validate(); err != nil {
		return "", err
	}
	m.mu.Lock()
	spec.ControlURL = m.state.Tailnet.ControlURL
	spec.StateDir = m.baseDir
	m.mu.Unlock()
	key, err := m.keys.Get()
	if err != nil {
		return "", fmt.Errorf("no auth key: %w", err)
	}
	spec.AuthKey = key

	m.mu.Lock()
	if _, ok := m.state.Host(spec.Name); ok {
		m.mu.Unlock()
		return "", fmt.Errorf("a saved host named %q exists; use `tailgate hosts start`", spec.Name)
	}
	if rt := m.runtimes[spec.Name]; rt != nil && !rt.Status().Phase.IsTerminal() {
		m.mu.Unlock()
		return "", fmt.Errorf("a session named %q is already active", spec.Name)
	}
	id := newID()
	rt := NewRuntime(spec, m.newLog(spec.Name))
	m.runtimes[spec.Name] = rt
	m.sessions[id] = &sessionRun{id: id, runtime: rt, spec: spec, created: time.Now()}
	m.mu.Unlock()

	m.emitStatus(spec.Name, id, rt.Status())
	go m.runRuntime(m.lifeCtx, rt, spec.Name, id)
	return id, nil
}

func (m *Manager) WaitSession(ctx context.Context, id string) (model.Session, error) {
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		m.mu.Lock()
		s := m.sessions[id]
		m.mu.Unlock()
		if s == nil {
			return model.Session{}, fmt.Errorf("no session %q", id)
		}
		st := s.runtime.Status()
		st.Ephemeral = true
		if st.Phase == model.PhaseRunning {
			return model.Session{ID: id, Name: s.spec.Name, Upstream: s.spec.Upstream, Status: st, CreatedAt: s.created}, nil
		}
		if st.Phase == model.PhaseError {
			return model.Session{ID: id, Name: s.spec.Name, Upstream: s.spec.Upstream, Status: st, CreatedAt: s.created}, fmt.Errorf("%s", st.Error)
		}
		select {
		case <-ctx.Done():
			return model.Session{}, ctx.Err()
		case <-t.C:
		}
	}
}

func (m *Manager) StopSession(id string) error {
	m.mu.Lock()
	s := m.sessions[id]
	if s == nil {
		m.mu.Unlock()
		return fmt.Errorf("no session %q", id)
	}
	delete(m.sessions, id)
	if rt := m.runtimes[s.spec.Name]; rt == s.runtime {
		delete(m.runtimes, s.spec.Name)
	}
	m.mu.Unlock()
	s.runtime.Stop()
	m.emit(Event{Type: "session_stopped", Name: s.spec.Name, SessionID: id, Phase: model.PhaseStopped, At: time.Now()})
	return nil
}

func (m *Manager) HasSession(id string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.sessions[id]
	return ok
}

func (m *Manager) SessionIDs() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, 0, len(m.sessions))
	for id := range m.sessions {
		out = append(out, id)
	}
	return out
}

func (m *Manager) Sessions() []model.Session {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]model.Session, 0, len(m.sessions))
	for id, s := range m.sessions {
		st := s.runtime.Status()
		st.Ephemeral = true
		out = append(out, model.Session{ID: id, Name: s.spec.Name, Upstream: s.spec.Upstream, Status: st, CreatedAt: s.created})
	}
	return out
}

func (m *Manager) Shutdown() {
	m.mu.Lock()
	m.shutdown = true
	rts := make([]*Runtime, 0, len(m.runtimes))
	for _, rt := range m.runtimes {
		rts = append(rts, rt)
	}
	m.mu.Unlock()
	for _, rt := range rts {
		rt.Stop()
	}
}

func (m *Manager) runRuntime(ctx context.Context, rt *Runtime, name, sessionID string) {
	rt.onRegistered = func(result StartResult) error {
		return m.applyRegistration(name, sessionID, result)
	}
	_, err := rt.Start(ctx, m.certSem)
	if err != nil {
		m.recordError(name, sessionID, err)
		return
	}
	m.mu.Lock()
	m.startedLocked(name, rt)
	m.mu.Unlock()
	m.emitStatus(name, sessionID, rt.Status())
	if sessionID == "" {
		m.emit(Event{Type: "host_started", Name: name, Phase: model.PhaseRunning, At: time.Now()})
	} else {
		m.emit(Event{Type: "session_started", Name: name, SessionID: sessionID, Phase: model.PhaseRunning, At: time.Now()})
	}
}

func (m *Manager) applyRegistration(name, sessionID string, result StartResult) error {
	if result.MagicDNSSuffix == "" {
		return fmt.Errorf("control plane did not report a MagicDNS suffix")
	}
	if result.TailnetName == "" {
		result.TailnetName = result.MagicDNSSuffix
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.state.Tailnet
	next := cur
	next.Name = result.TailnetName
	next.StableID = result.TailnetStableID
	next.MagicDNSSuffix = result.MagicDNSSuffix
	next.MagicDNSEnabled = result.MagicDNSEnabled
	next.UserID = result.UserID
	next.UserLogin = result.UserLogin
	next.UserDisplayName = result.UserDisplayName
	next.UserAvatarURL = result.UserAvatarURL
	if present, masked, err := m.keys.Status(); err == nil && present {
		next.KeyMasked = masked
	}
	if cur.Verified() && (cur.Name != next.Name || cur.MagicDNSSuffix != next.MagicDNSSuffix) {
		if m.hasOtherSavedLocked(name) || m.hasOtherActiveLocked(name, sessionID) {
			return fmt.Errorf("this key belongs to tailnet %q (%s), but hosts from tailnet %q are active; remove saved hosts and stop sessions before switching", next.Name, next.MagicDNSSuffix, cur.Name)
		}
	}
	next.VerifiedAt = time.Now()
	next.LastError = ""
	m.state.Tailnet = next
	if err := m.saveLocked(); err != nil {
		return err
	}
	p := m.state.Tailnet
	m.emit(Event{Type: "tailnet_updated", Profile: &p, At: time.Now()})
	return nil
}

func (m *Manager) recordError(name, sessionID string, err error) {
	m.mu.Lock()
	if h, ok := m.state.Host(name); ok {
		h.LastPhase = model.PhaseError
		h.LastError = err.Error()
		_ = m.saveLocked()
	}
	if strings.Contains(err.Error(), "node is tagged") {
		m.state.Tailnet.LastError = err.Error()
		_ = m.saveLocked()
	}
	delete(m.runtimes, name)
	delete(m.sessions, sessionID)
	m.mu.Unlock()
	m.emit(Event{Type: "error", Name: name, SessionID: sessionID, Phase: model.PhaseError, Error: err.Error(), At: time.Now()})
}

func (m *Manager) startedLocked(name string, rt *Runtime) {
	if h, ok := m.state.Host(name); ok {
		h.LastPhase = model.PhaseRunning
		h.LastError = ""
		_ = m.saveLocked()
	}
}

func (m *Manager) waitStatus(ctx context.Context, name string) (model.Status, error) {
	t := time.NewTicker(100 * time.Millisecond)
	defer t.Stop()
	for {
		st, ok := m.Status(name)
		if !ok {
			return model.Status{}, fmt.Errorf("no host named %q", name)
		}
		if st.Phase == model.PhaseRunning {
			return st, nil
		}
		if st.Phase == model.PhaseError {
			return st, fmt.Errorf("%s", st.Error)
		}
		select {
		case <-ctx.Done():
			return st, ctx.Err()
		case <-t.C:
		}
	}
}

func (m *Manager) hasOtherSavedLocked(name string) bool {
	for _, h := range m.state.Hosts {
		if h.Name != name {
			return true
		}
	}
	return false
}

func (m *Manager) hasOtherActiveLocked(name, sessionID string) bool {
	for n, rt := range m.runtimes {
		if n == name {
			continue
		}
		if !rt.Status().Phase.IsTerminal() {
			return true
		}
	}
	for id, s := range m.sessions {
		if id == sessionID {
			continue
		}
		if !s.runtime.Status().Phase.IsTerminal() {
			return true
		}
	}
	return false
}

func (m *Manager) sessionByNameLocked(name string) *sessionRun {
	for _, s := range m.sessions {
		if s.spec.Name == name {
			return s
		}
	}
	return nil
}

func (m *Manager) specLocked(h model.Host, key string, ephemeral bool) Spec {
	return Spec{
		Name:             h.Name,
		Upstream:         h.Upstream,
		ControlURL:       m.state.Tailnet.ControlURL,
		AuthKey:          key,
		StateDir:         m.baseDir,
		Access:           h.Access,
		HTTPRedirect:     h.HTTPRedirect,
		UpstreamInsecure: h.UpstreamInsecure,
		Ephemeral:        ephemeral,
	}
}

func (m *Manager) newLog(name string) *LogBuffer {
	return NewLogBuffer(filepath.Join(m.baseDir, "logs", name+".log"), name, 2000)
}

func (m *Manager) saveLocked() error {
	if m.state.Version == 0 {
		m.state.Version = model.CurrentVersion
	}
	return m.store.Save(m.state)
}

func (m *Manager) emitStatus(name, sessionID string, st model.Status) {
	cp := st
	m.emit(Event{Type: "status", Name: name, SessionID: sessionID, Phase: st.Phase, Status: &cp, At: time.Now()})
}

func normalizeProfile(p model.TailnetProfile) model.TailnetProfile {
	p.ControlURL = strings.TrimRight(strings.TrimSpace(p.ControlURL), "/")
	p.Provider = strings.TrimSpace(p.Provider)
	p.Name = strings.TrimSpace(p.Name)
	p.MagicDNSSuffix = strings.TrimSpace(p.MagicDNSSuffix)
	return p
}

func normalizeHost(h model.Host) model.Host {
	h.Access = h.Access.Normalize()
	if h.CreatedAt.IsZero() {
		h.CreatedAt = time.Now()
	}
	return h
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
