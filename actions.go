package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/netip"
	"regexp"
	"sort"
	"strings"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

func errArgs(msg string) error { return pluginsdk.Errorf("invalid_args", "%s", msg) }

// strictJSON decodes an object and rejects unknown fields.
func strictJSON(b []byte, v any) error {
	if len(bytes.TrimSpace(b)) == 0 {
		b = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(v)
}

// Action implements the actions of the UI pages (all admin-only, see
// plugin.yaml): status, list, discover, add, remove, set_key.
func (h *handler) Action(ctx context.Context, action string, payload json.RawMessage) (json.RawMessage, error) {
	var (
		res any
		err error
	)
	switch action {
	case "status":
		res = map[string]any{"devices": len(h.snapshotLinks())}
	case "list":
		res = map[string]any{"devices": h.actionList()}
	case "discover":
		res, err = h.actionDiscover(ctx)
	case "add":
		res, err = h.actionAdd(ctx, payload)
	case "remove":
		res, err = h.actionRemove(payload)
	case "set_key":
		res, err = h.actionSetKey(ctx, payload)
	default:
		return nil, pluginsdk.Errorf("unknown_action", "unknown action %q", action)
	}
	if err != nil {
		return nil, err
	}
	return json.Marshal(res)
}

func (h *handler) snapshotLinks() []*link {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := make([]*link, 0, len(h.links))
	for _, l := range h.links {
		out = append(out, l)
	}
	return out
}

// listEntry is a node in the overview. It never carries key or password.
type listEntry struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Host      string `json:"host"`
	Port      int    `json:"port"`
	MAC       string `json:"mac"`
	Model     string `json:"model"`
	Version   string `json:"version"`
	Encrypted bool   `json:"encrypted"`
	Status    string `json:"status"` // connecting, online, offline
	Error     string `json:"error"`  // code while offline
	Entities  int    `json:"entities"`
}

// actionList returns the added nodes sorted by name (then ID).
func (h *handler) actionList() []listEntry {
	out := []listEntry{}
	for _, l := range h.snapshotLinks() {
		l.mu.Lock()
		e := listEntry{ID: l.rec.ID, Name: l.rec.Name, Host: l.rec.Host, Port: l.rec.Port, MAC: l.rec.MAC,
			Encrypted: strings.TrimSpace(l.rec.Key) != "", Status: l.status, Error: l.errCode,
			Model: l.info.Model, Version: l.info.Version}
		if l.mdl != nil {
			e.Entities = len(l.mdl.ents)
			if n := l.mdl.dev.Name; n != "" {
				e.Name = n
			}
		}
		l.mu.Unlock()
		out = append(out, e)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out
}

type discoveredEntry struct {
	found
	Added bool `json:"added"`
}

// actionDiscover browses the LAN by mDNS and marks the nodes already added.
func (h *handler) actionDiscover(ctx context.Context) (any, error) {
	list, err := h.browseFn()(ctx, h.browseTimeout())
	if err != nil && len(list) == 0 && ctx.Err() == nil {
		return nil, pluginsdk.Errorf("discovery_failed", "the search failed")
	}
	macs, hosts := map[string]bool{}, map[string]bool{}
	for _, l := range h.snapshotLinks() {
		l.mu.Lock()
		if l.rec.MAC != "" {
			macs[strings.ToLower(l.rec.MAC)] = true
		}
		hosts[l.rec.Host] = true
		l.mu.Unlock()
	}
	out := make([]discoveredEntry, 0, len(list))
	for _, f := range list {
		out = append(out, discoveredEntry{found: f,
			Added: (f.MAC != "" && macs[strings.ToLower(f.MAC)]) || hosts[f.Host]})
	}
	return map[string]any{"devices": out}, nil
}

var hostRe = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?(\.[A-Za-z0-9_]([A-Za-z0-9_-]{0,61}[A-Za-z0-9_])?)*$`)

// validHost accepts an IP address (no zone) or a host name.
func validHost(s string) bool {
	if s == "" || len(s) > 253 {
		return false
	}
	if a, err := netip.ParseAddr(s); err == nil {
		return a.Zone() == ""
	}
	return hostRe.MatchString(s)
}

type addPayload struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Key      string `json:"key"`
	Password string `json:"password"`
}

func (p *addPayload) normalize() error {
	p.Host = strings.TrimSuffix(strings.TrimSpace(p.Host), ".")
	if !validHost(p.Host) {
		return errArgs("invalid host")
	}
	if p.Port == 0 {
		p.Port = defaultPort
	}
	if p.Port < 1 || p.Port > 65535 {
		return errArgs("invalid port")
	}
	p.Key = strings.TrimSpace(p.Key)
	if len(p.Key) > 200 || len(p.Password) > 200 {
		return errArgs("value too long")
	}
	return nil
}

// probe connects once with the given settings to learn what the node is and
// to check key and password. A key that was given for a node that turns out
// to be unencrypted is dropped (usedKey false). The error is a plugin error
// with the UI's code.
func (h *handler) probe(ctx context.Context, rec storedDevice) (info deviceInfo, usedKey bool, err error) {
	p, err := rec.params()
	if err != nil {
		return info, false, pluginsdk.Errorf(errCodeOf(err), "%s", errCodeOf(err))
	}
	cl, err := dialClient(ctx, p, h.dialer(), h.timing())
	if err != nil && p.Key != nil && errCodeOf(err) == "plaintext" {
		p.Key = nil
		cl, err = dialClient(ctx, p, h.dialer(), h.timing())
	}
	if err != nil {
		return info, false, pluginsdk.Errorf(errCodeOf(err), "%s", errCodeOf(err))
	}
	cl.close()
	return cl.info, p.Key != nil, nil
}

func (h *handler) actionAdd(ctx context.Context, payload json.RawMessage) (any, error) {
	var in addPayload
	if err := strictJSON(payload, &in); err != nil {
		return nil, errArgs("invalid payload")
	}
	if err := in.normalize(); err != nil {
		return nil, err
	}
	rec := storedDevice{Host: in.Host, Port: in.Port, Key: in.Key, Password: in.Password}
	info, usedKey, err := h.probe(ctx, rec)
	if err != nil {
		return nil, err
	}
	rec.Name, rec.MAC = info.Name, strings.ToLower(info.MAC)
	rec.ID = deviceIDFor(info.MAC, info.Name)
	if !usedKey {
		rec.Key = ""
	}
	if rec.Name == "" {
		rec.Name = rec.Host
	}
	h.mu.Lock()
	list, _, lerr := h.store.load()
	if lerr != nil {
		h.mu.Unlock()
		return nil, pluginsdk.Errorf("storage_failed", "saving failed")
	}
	for _, d := range list {
		if d.ID == rec.ID {
			h.mu.Unlock()
			return nil, pluginsdk.Errorf("duplicate", "already added")
		}
	}
	if len(list) >= maxDevices {
		h.mu.Unlock()
		return nil, pluginsdk.Errorf("too_many", "too many nodes")
	}
	list = append(list, rec)
	sortDevices(list)
	serr := h.store.save(list)
	h.mu.Unlock()
	if serr != nil {
		h.out.Logf("warn", "saving the added nodes failed: %v", serr)
		return nil, pluginsdk.Errorf("storage_failed", "saving failed")
	}
	h.startLink(rec)
	name := info.FriendlyName
	if name == "" {
		name = rec.Name
	}
	return map[string]any{"id": rec.ID, "name": name, "host": rec.Host, "encrypted": rec.Key != ""}, nil
}

func (h *handler) actionRemove(payload json.RawMessage) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := strictJSON(payload, &in); err != nil || in.ID == "" {
		return nil, errArgs("invalid payload")
	}
	h.mu.Lock()
	l := h.links[in.ID]
	h.mu.Unlock()
	if l == nil {
		return nil, pluginsdk.Errorf("not_found", "not found")
	}
	h.stopLink(l)
	h.mu.Lock()
	delete(h.links, in.ID)
	list, _, err := h.store.load()
	if err == nil {
		kept := list[:0]
		for _, d := range list {
			if d.ID != in.ID {
				kept = append(kept, d)
			}
		}
		err = h.store.save(kept)
	}
	h.mu.Unlock()
	if err != nil {
		h.out.Logf("warn", "saving the added nodes failed: %v", err)
		return nil, pluginsdk.Errorf("storage_failed", "saving failed")
	}
	if err := h.out.RemoveDevice(in.ID); err != nil {
		h.out.Logf("warn", "removing a device failed: %v", err)
	}
	return map[string]any{"id": in.ID}, nil
}

// actionSetKey replaces key and password of a node (for a node whose key was
// changed); the new values are tried first and stored only when they work.
func (h *handler) actionSetKey(ctx context.Context, payload json.RawMessage) (any, error) {
	var in struct {
		ID       string `json:"id"`
		Key      string `json:"key"`
		Password string `json:"password"`
	}
	if err := strictJSON(payload, &in); err != nil || in.ID == "" {
		return nil, errArgs("invalid payload")
	}
	in.Key = strings.TrimSpace(in.Key)
	if len(in.Key) > 200 || len(in.Password) > 200 {
		return nil, errArgs("value too long")
	}
	h.mu.Lock()
	l := h.links[in.ID]
	h.mu.Unlock()
	if l == nil {
		return nil, pluginsdk.Errorf("not_found", "not found")
	}
	l.mu.Lock()
	rec := l.rec
	l.mu.Unlock()
	rec.Key, rec.Password = in.Key, in.Password
	info, usedKey, err := h.probe(ctx, rec)
	if err != nil {
		return nil, err
	}
	if !strings.EqualFold(info.MAC, rec.MAC) && rec.MAC != "" {
		return nil, pluginsdk.Errorf("wrong_device", "another device answers")
	}
	if !usedKey {
		rec.Key = ""
	}
	if err := h.saveRecord(rec); err != nil {
		return nil, pluginsdk.Errorf("storage_failed", "saving failed")
	}
	h.stopLink(l)
	h.startLink(rec)
	return map[string]any{"id": rec.ID}, nil
}
