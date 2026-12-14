// Command plugin-esphome connects HomeSphere to ESPHome nodes over their
// native API (see plugin/plugin.yaml).
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// sink is what the handler reports to (the SDK client).
type sink interface {
	UpsertDevice(pluginsdk.Device) error
	RemoveDevice(extID string) error
	StateWithReason(extCapID string, avail pluginsdk.Availability, reason string, reported any) error
	Logf(level, format string, args ...any)
}

// candidate is an address a node might have moved to.
type candidate struct {
	host string
	port int
}

// link is the connection of one added node: a goroutine that connects,
// reports, reads states and reconnects with backoff.
type link struct {
	mu      sync.Mutex
	rec     storedDevice
	cl      *client
	mdl     *model
	pending *candidate // new address found by mDNS, tried before it is stored
	status  string     // connecting, online, offline
	errCode string     // why it is offline ("" while online)
	info    deviceInfo
	cancel  context.CancelFunc
	done    chan struct{}
}

type handler struct {
	mu         sync.Mutex
	out        sink
	ctx        context.Context
	locale     string
	store      store
	links      map[string]*link
	maxBackoff time.Duration

	// Seams (zero values select the real ones).
	dial    dialFunc
	tm      timing
	base    time.Duration // first reconnect delay
	browse  func(ctx context.Context, timeout time.Duration) ([]found, error)
	browseT time.Duration
}

func main() { pluginsdk.Run("esphome", &handler{}) }

func (h *handler) dialer() dialFunc {
	if h.dial != nil {
		return h.dial
	}
	return guardedDialer().DialContext
}

func (h *handler) timing() timing {
	if h.tm != (timing{}) {
		return h.tm
	}
	return defaultTiming
}

func (h *handler) baseDelay() time.Duration {
	if h.base > 0 {
		return h.base
	}
	return time.Second
}

func (h *handler) Start(ctx context.Context, c *pluginsdk.Client, raw json.RawMessage) error {
	h.mu.Lock()
	h.locale = c.Locale()
	if h.store.dir == "" {
		h.store = store{os.Getenv(pluginsdk.EnvData)}
	}
	h.mu.Unlock()
	return h.start(ctx, c, raw)
}

// start returns at once; the connections come up in their goroutines.
func (h *handler) start(ctx context.Context, out sink, raw json.RawMessage) error {
	cfg, err := parseConfig(raw)
	if err != nil {
		out.Logf("warn", "ESPHome plugin configuration invalid: %v", err)
		cfg = defaultConfig()
	}
	h.mu.Lock()
	h.out, h.ctx = out, ctx
	h.maxBackoff = cfg.maxBackoff()
	h.links = map[string]*link{}
	h.mu.Unlock()
	list, skipped, err := h.store.load()
	if err != nil {
		out.Logf("warn", "reading the added nodes failed: %v", err)
	}
	for _, s := range skipped {
		out.Logf("warn", "skipped a stored node, %s", s)
	}
	for _, rec := range list {
		h.startLink(rec)
	}
	return nil
}

// ConfigChanged applies a new configuration live; an invalid one is rejected.
func (h *handler) ConfigChanged(_ context.Context, raw json.RawMessage) error {
	cfg, err := parseConfig(raw)
	if err != nil {
		return err
	}
	h.mu.Lock()
	h.maxBackoff = cfg.maxBackoff()
	h.mu.Unlock()
	return nil
}

func (h *handler) startLink(rec storedDevice) *link {
	h.mu.Lock()
	ctx := h.ctx
	h.mu.Unlock()
	lctx, cancel := context.WithCancel(ctx)
	l := &link{rec: rec, status: "connecting", cancel: cancel, done: make(chan struct{})}
	h.mu.Lock()
	h.links[rec.ID] = l
	h.mu.Unlock()
	go func() {
		defer close(l.done)
		h.runLink(lctx, l)
	}()
	return l
}

// stopLink ends the link and waits (bounded) for its goroutine.
func (h *handler) stopLink(l *link) {
	l.cancel()
	select {
	case <-l.done:
	case <-time.After(5 * time.Second):
	}
}

// params builds the connection parameters of a record; an unusable key is
// reported as errBadKeyFormat.
func (r storedDevice) params() (connParams, error) {
	p := connParams{Host: r.Host, Port: r.Port, Password: r.Password}
	if strings.TrimSpace(r.Key) != "" {
		k, err := decodeKey(r.Key)
		if err != nil {
			return p, err
		}
		p.Key = k
	}
	return p, nil
}

// errCodeOf names an error for the UI and the logs.
func errCodeOf(err error) string {
	switch {
	case errors.Is(err, errRequiresEncryption):
		return "needs_key"
	case errors.Is(err, errPlaintextDevice):
		return "plaintext"
	case errors.Is(err, errInvalidKey), errors.Is(err, errBadKeyFormat):
		return "invalid_key"
	case errors.Is(err, errInvalidPassword):
		return "invalid_password"
	case errors.Is(err, errNotLocal):
		return "not_local"
	case errors.Is(err, errWrongDevice):
		return "wrong_device"
	case errors.Is(err, errProtocol):
		return "protocol"
	}
	return "unreachable"
}

// runLink keeps one node connected until ctx ends.
func (h *handler) runLink(ctx context.Context, l *link) {
	delay := h.baseDelay()
	fails := 0
	lastCode := ""
	for ctx.Err() == nil {
		connected, err := h.session(ctx, l)
		if ctx.Err() != nil {
			break
		}
		code := "unreachable"
		if err != nil && !errors.Is(err, io.EOF) {
			code = errCodeOf(err)
		}
		l.mu.Lock()
		l.status, l.errCode = "offline", code
		l.mu.Unlock()
		if code != lastCode { // one warning per change, no log spam
			h.out.Logf("warn", "%s (%s) is offline: %s", l.rec.Name, l.rec.Host, code)
			lastCode = code
		}
		if connected {
			delay, fails = h.baseDelay(), 0
		} else {
			fails++
		}
		if !connected && fails >= 2 {
			h.reresolve(ctx, l)
		}
		h.mu.Lock()
		maxD := h.maxBackoff
		h.mu.Unlock()
		wait := delay + time.Duration(rand.Int64N(int64(delay)/5+1)) // up to 20 % jitter
		select {
		case <-ctx.Done():
		case <-time.After(wait):
		}
		if delay *= 2; delay > maxD {
			delay = maxD
		}
		if delay < h.baseDelay() {
			delay = h.baseDelay()
		}
	}
}

// session connects once and serves until the connection ends. connected says
// whether the set-up succeeded.
func (h *handler) session(ctx context.Context, l *link) (connected bool, err error) {
	l.mu.Lock()
	rec := l.rec
	cand := l.pending
	l.pending = nil // tried once
	l.mu.Unlock()
	if cand != nil {
		rec.Host, rec.Port = cand.host, cand.port
	}
	p, err := rec.params()
	if err != nil {
		h.markOffline(l, "invalid_key")
		return false, err
	}
	// The identity check (MAC) runs inside the set-up, before the legacy
	// password is sent; a node that reports no MAC fails it.
	cl, err := dialClient(ctx, p, rec.MAC, h.dialer(), h.timing())
	if err != nil {
		h.markOffline(l, errCodeOf(err))
		return false, err
	}
	if cand != nil { // the new address authenticated: now it is stored
		l.mu.Lock()
		l.rec.Host, l.rec.Port = cand.host, cand.port
		updated := l.rec
		l.mu.Unlock()
		h.out.Logf("info", "%s has a new address", rec.Name)
		_ = h.saveRecord(updated)
	}
	h.mu.Lock()
	locale := h.locale
	h.mu.Unlock()
	mdl := buildModel(rec.ID, cl.info, cl.entities, locale)
	if err := h.out.UpsertDevice(mdl.dev); err != nil {
		cl.close()
		return false, fmt.Errorf("reporting the device failed: %w", err)
	}
	l.mu.Lock()
	l.cl, l.mdl, l.info, l.status, l.errCode = cl, mdl, cl.info, "online", ""
	l.mu.Unlock()
	h.report(mdl.initial())
	err = cl.run(ctx, func(st entityState) { h.report(mdl.apply(st)) })
	l.mu.Lock()
	l.cl = nil
	l.mu.Unlock()
	if ctx.Err() == nil {
		h.report(mdl.unavailable(pluginsdk.ReasonNoResponse))
	} else {
		// Stop, removal or restart: the other capabilities are left to the
		// core, but "online" must not stay on (best effort, the stream may
		// already be closed).
		h.report(mdl.offline())
	}
	return true, err
}

// markOffline records the error and makes a known device unavailable.
func (h *handler) markOffline(l *link, code string) {
	l.mu.Lock()
	mdl := l.mdl
	l.status, l.errCode = "offline", code
	l.mu.Unlock()
	if mdl != nil {
		reason := pluginsdk.ReasonNoResponse
		if code != "unreachable" {
			reason = code
		}
		h.report(mdl.unavailable(reason))
	}
}

func (h *handler) report(list []capState) {
	for _, s := range list {
		if err := h.out.StateWithReason(s.id, s.avail, s.reason, valueOrNil(s.value)); err != nil {
			return
		}
	}
}

func valueOrNil(v map[string]any) any {
	if v == nil {
		return nil
	}
	return v
}

// reresolve looks the node up by name via mDNS: its address may have changed
// (DHCP). A new address is stored.
func (h *handler) reresolve(ctx context.Context, l *link) {
	l.mu.Lock()
	rec := l.rec
	l.mu.Unlock()
	if rec.Name == "" || h.browseFn() == nil {
		return
	}
	if rec.MAC == "" {
		return // without a MAC the node cannot be recognised
	}
	list, _ := h.browseFn()(ctx, h.browseTimeout())
	for _, f := range list {
		if f.Name != rec.Name || (f.Host == rec.Host && f.Port == rec.Port) || f.MAC == "" || !strings.EqualFold(rec.MAC, f.MAC) {
			continue
		}
		// Only a candidate: the next session tries it, and it is stored
		// when that session authenticated.
		l.mu.Lock()
		l.pending = &candidate{host: f.Host, port: f.Port}
		l.mu.Unlock()
		return
	}
}

func (h *handler) browseFn() func(context.Context, time.Duration) ([]found, error) {
	if h.browse != nil {
		return h.browse
	}
	return browseESPHome
}

func (h *handler) browseTimeout() time.Duration {
	if h.browseT > 0 {
		return h.browseT
	}
	return browseTimeout
}

// saveRecord replaces the stored record with the same ID.
func (h *handler) saveRecord(rec storedDevice) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	list, _, err := h.store.load()
	if err != nil {
		return err
	}
	for i := range list {
		if list[i].ID == rec.ID {
			list[i] = rec
			return h.store.save(list)
		}
	}
	return nil
}

// linkOf finds the link a capability belongs to ("<device ID>/...").
func (h *handler) linkOf(extCapID string) *link {
	id, _, _ := strings.Cut(extCapID, "/")
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.links[id]
}

// Command sends a command to the node; its state change comes back as a push.
func (h *handler) Command(_ context.Context, extCapID, name string, args map[string]any) error {
	l := h.linkOf(extCapID)
	if l == nil {
		return pluginsdk.Errorf("invalid_args", "unknown capability")
	}
	l.mu.Lock()
	cl, mdl := l.cl, l.mdl
	l.mu.Unlock()
	if cl == nil || mdl == nil {
		return pluginsdk.ErrUnavailable
	}
	typ, payload, err := mdl.command(extCapID, name, args)
	if err != nil {
		return err
	}
	if err := cl.send(typ, payload); err != nil {
		return pluginsdk.ErrUnavailable
	}
	return nil
}

// Snapshot returns one picture of a camera entity.
func (h *handler) Snapshot(ctx context.Context, extCapID string) ([]byte, string, error) {
	l := h.linkOf(extCapID)
	if l == nil {
		return nil, "", pluginsdk.Errorf("invalid_args", "unknown capability")
	}
	l.mu.Lock()
	cl, mdl := l.cl, l.mdl
	l.mu.Unlock()
	if cl == nil || mdl == nil {
		return nil, "", pluginsdk.ErrUnavailable
	}
	mdl.mu.Lock()
	r, ok := mdl.routes[extCapID]
	mdl.mu.Unlock()
	if !ok || r.kind != kCamera {
		return nil, "", pluginsdk.Errorf("unsupported", "not a camera")
	}
	img, err := cl.image(ctx, r.key)
	if err != nil {
		return nil, "", pluginsdk.Errorf("snapshot_failed", "no image: %v", err)
	}
	return img, "image/jpeg", nil
}
