package engine

import (
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/343max/tailgate/internal/config"
	"github.com/343max/tailgate/internal/model"
)

// Spec is everything needed to run one host or ephemeral session.
type Spec struct {
	Name             string
	Upstream         string
	ControlURL       string
	AuthKey          string
	StateDir         string // app support dir; nodes live under <StateDir>/nodes/<Name>
	Access           model.AccessPolicy
	HTTPRedirect     bool
	UpstreamInsecure bool
	Verbose          bool
	Ephemeral        bool
}

// Runtime is one tsnet node and its HTTP listeners.
type Runtime struct {
	spec Spec
	log  *LogBuffer

	mu         sync.Mutex
	phase      model.Phase
	errStr     string
	url        string
	domain     string
	ips        []string
	startedAt  time.Time
	certExpiry time.Time
	certCached bool

	cancel       context.CancelFunc
	onRegistered func(StartResult) error
	gate         *accessGate
	stopped      bool
	stopOne      sync.Once
	done         chan struct{}
	doneOne      sync.Once
}

// StartResult is the information learned during registration.
type StartResult struct {
	Domain          string
	IPs             []string
	Tags            []string
	TailnetName     string
	TailnetStableID string
	MagicDNSSuffix  string
	MagicDNSEnabled bool
	UserID          int64
	UserLogin       string
	UserDisplayName string
	UserAvatarURL   string
	CertExpiry      time.Time
	CertCached      bool
	URL             string
}

func NewRuntime(spec Spec, log *LogBuffer) *Runtime {
	return &Runtime{
		spec:  spec,
		log:   log,
		phase: model.PhaseStopped,
		done:  make(chan struct{}),
	}
}

func (r *Runtime) Spec() Spec { return r.spec }

func (r *Runtime) Start(ctx context.Context, certSem chan struct{}) (StartResult, error) {
	r.setPhase(model.PhaseStarting, "")
	ctx, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	if r.stopped {
		r.mu.Unlock()
		cancel()
		return StartResult{}, context.Canceled
	}
	r.cancel = cancel
	r.mu.Unlock()

	clean := &cleanupList{}

	upstream, err := parseUpstream(r.spec.Upstream)
	if err != nil {
		r.fail(clean, err)
		return StartResult{}, err
	}

	nodeDir := filepath.Join(r.spec.StateDir, "nodes", r.spec.Name)
	lock, err := acquireFileLock(filepath.Join(nodeDir, ".tailgate.lock"))
	if err != nil {
		r.fail(clean, err)
		return StartResult{}, err
	}
	clean.add(func() { releaseFileLock(lock) })

	cfg := &config.Config{
		Name:             r.spec.Name,
		Control:          r.spec.ControlURL,
		AuthKey:          r.spec.AuthKey,
		StateDir:         filepath.Join(r.spec.StateDir, "nodes"),
		HTTPRedirect:     r.spec.HTTPRedirect,
		UpstreamInsecure: r.spec.UpstreamInsecure,
		Verbose:          r.spec.Verbose,
		Ephemeral:        false,
	}
	n, err := startNode(ctx, cfg, r.spec.Verbose, clean)
	if err != nil {
		r.fail(clean, err)
		return StartResult{}, err
	}
	if err := ctx.Err(); err != nil {
		r.fail(clean, err)
		return StartResult{}, err
	}

	domain := strings.TrimSuffix(n.st.Self.DNSName, ".")
	if !strings.HasPrefix(domain, r.spec.Name+".") {
		err := fmt.Errorf("name mismatch: asked for %q, got %q — another node may already hold that name", r.spec.Name, domain)
		r.fail(clean, err)
		return StartResult{}, err
	}
	if len(n.st.CertDomains) == 0 || !slices.Contains(n.st.CertDomains, domain) {
		err := fmt.Errorf("control server did not offer a certificate for %q (CertDomains=%v)", domain, n.st.CertDomains)
		r.fail(clean, err)
		return StartResult{}, err
	}

	var tags []string
	if n.st.Self.Tags != nil {
		tags = n.st.Self.Tags.AsSlice()
	}
	if len(tags) > 0 {
		err := fmt.Errorf("node is tagged (%s); Tailgate requires an untagged personal auth key", strings.Join(tags, ","))
		r.fail(clean, err)
		return StartResult{}, err
	}

	if certSem != nil {
		certSem <- struct{}{}
		defer func() { <-certSem }()
	}
	leaf, cached, _, err := warmCert(ctx, n.lc, n.srv.Dir, domain, r.log.Logf)
	if err != nil {
		r.fail(clean, err)
		return StartResult{}, err
	}
	if err := ctx.Err(); err != nil {
		r.fail(clean, err)
		return StartResult{}, err
	}

	// Capture the tailnet/profile facts as soon as registration succeeds. A
	// certificate failure later must not hide the fact that the key works.
	base := StartResult{
		Domain: domain,
		IPs:    ipsSlice(n.st.Self.TailscaleIPs),
		Tags:   tags,
		URL:    "https://" + domain + "/",
	}
	if n.st.CurrentTailnet != nil {
		base.TailnetName = n.st.CurrentTailnet.Name
		base.TailnetStableID = string(n.st.CurrentTailnet.StableID)
		base.MagicDNSSuffix = n.st.CurrentTailnet.MagicDNSSuffix
		base.MagicDNSEnabled = n.st.CurrentTailnet.MagicDNSEnabled
	}
	base.UserID = int64(n.st.Self.UserID)
	if up, ok := n.st.User[n.st.Self.UserID]; ok {
		base.UserLogin = up.LoginName
		base.UserDisplayName = up.DisplayName
		base.UserAvatarURL = up.ProfilePicURL
	}
	if r.onRegistered != nil {
		if err := r.onRegistered(base); err != nil {
			r.fail(clean, err)
			return StartResult{}, err
		}
	}

	gate := newAccessGate(r.spec.Access, n.st.Self.UserID, n.lc.WhoIs)
	r.gate = gate
	handler := gate.wrap(newReverseProxy(upstream, r.spec.UpstreamInsecure))

	rawLn, err := n.srv.Listen("tcp", ":443")
	if err != nil {
		r.fail(clean, fmt.Errorf("listen :443: %w", err))
		return StartResult{}, err
	}
	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		TLSConfig:         &tls.Config{GetCertificate: n.lc.GetCertificate},
	}
	go func() {
		if err := httpSrv.ServeTLS(rawLn, "", ""); err != nil && err != http.ErrServerClosed {
			r.log.Logf("serve: %v", err)
		}
	}()
	clean.add(func() { _ = httpSrv.Close() })

	if r.spec.HTTPRedirect {
		ln80, err := n.srv.Listen("tcp", ":80")
		if err != nil {
			r.fail(clean, fmt.Errorf("listen :80: %w", err))
			return StartResult{}, err
		}
		redirSrv := &http.Server{
			Handler:           redirectHandler(domain),
			ReadHeaderTimeout: 10 * time.Second,
		}
		go func() {
			if err := redirSrv.Serve(ln80); err != nil && err != http.ErrServerClosed {
				r.log.Logf("redirect: %v", err)
			}
		}()
		clean.add(func() { _ = redirSrv.Close() })
	}

	result := StartResult{
		Domain:     domain,
		IPs:        ipsSlice(n.st.Self.TailscaleIPs),
		Tags:       tags,
		CertExpiry: leaf.NotAfter,
		CertCached: cached,
		URL:        "https://" + domain + "/",
	}
	if n.st.CurrentTailnet != nil {
		result.TailnetName = n.st.CurrentTailnet.Name
		result.TailnetStableID = string(n.st.CurrentTailnet.StableID)
		result.MagicDNSSuffix = n.st.CurrentTailnet.MagicDNSSuffix
		result.MagicDNSEnabled = n.st.CurrentTailnet.MagicDNSEnabled
	}
	result.UserID = int64(n.st.Self.UserID)
	if up, ok := n.st.User[n.st.Self.UserID]; ok {
		result.UserLogin = up.LoginName
		result.UserDisplayName = up.DisplayName
		result.UserAvatarURL = up.ProfilePicURL
	}

	r.mu.Lock()
	r.phase = model.PhaseRunning
	r.domain = domain
	r.url = result.URL
	r.ips = result.IPs
	r.startedAt = time.Now()
	r.certExpiry = leaf.NotAfter
	r.certCached = cached
	r.errStr = ""
	r.mu.Unlock()

	go r.awaitStop(ctx, clean)
	return result, nil
}

func (r *Runtime) awaitStop(ctx context.Context, clean *cleanupList) {
	<-ctx.Done()
	clean.run()
	r.mu.Lock()
	if r.phase != model.PhaseError {
		r.phase = model.PhaseStopped
	}
	r.mu.Unlock()
	r.log.Close()
	r.finish()
}

func (r *Runtime) finish() {
	r.doneOne.Do(func() { close(r.done) })
}

// Wait blocks until cleanup has finished, or ctx is done.
func (r *Runtime) Wait(ctx context.Context) error {
	select {
	case <-r.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *Runtime) fail(clean *cleanupList, err error) {
	clean.run()
	r.mu.Lock()
	r.phase = model.PhaseError
	r.errStr = err.Error()
	r.mu.Unlock()
	r.log.Logf("error: %v", err)
	r.log.Close()
	r.finish()
}

// Stop cancels the runtime and tears down listeners. It is safe to call more
// than once.
func (r *Runtime) Stop() {
	r.stopOne.Do(func() {
		r.mu.Lock()
		r.phase = model.PhaseStopping
		r.stopped = true
		cancel := r.cancel
		r.mu.Unlock()
		if cancel != nil {
			cancel()
			return
		}
		r.log.Close()
		r.finish()
	})
}

// SetAccess hot-applies a new access policy.
func (r *Runtime) SetAccess(policy model.AccessPolicy) {
	r.mu.Lock()
	gate := r.gate
	r.spec.Access = policy
	r.mu.Unlock()
	if gate != nil {
		gate.Set(policy)
	}
}

func (r *Runtime) Status() model.Status {
	r.mu.Lock()
	defer r.mu.Unlock()
	return model.Status{
		Name:       r.spec.Name,
		Phase:      r.phase,
		URL:        r.url,
		Domain:     r.domain,
		IPs:        append([]string(nil), r.ips...),
		Access:     r.spec.Access,
		Ephemeral:  r.spec.Ephemeral,
		Error:      r.errStr,
		StartedAt:  r.startedAt,
		CertExpiry: r.certExpiry,
		CertCached: r.certCached,
	}
}

func (r *Runtime) setPhase(p model.Phase, errStr string) {
	r.mu.Lock()
	r.phase = p
	r.errStr = errStr
	r.mu.Unlock()
}

func ipsSlice(ips []netip.Addr) []string {
	out := make([]string, len(ips))
	for i, ip := range ips {
		out[i] = ip.String()
	}
	return out
}
