package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

const testID = "esphome-aabbccddee01"

func recFor(n *fakeNode, key []byte, password string) storedDevice {
	r := storedDevice{ID: testID, Name: "node1", Host: "127.0.0.1", Port: n.port(), MAC: "aa:bb:cc:dd:ee:01", Password: password}
	if key != nil {
		r.Key = base64.StdEncoding.EncodeToString(key)
	}
	return r
}

func lightNode(n *fakeNode) {
	n.entities = []frameMsg{
		entMsg(15, 1, "lamp", "Lamp", func(w *writer) { w.tag2(12, []byte{3}) }),
		entMsg(17, 2, "relay", "Relay", nil),
	}
	n.states = []frameMsg{
		stateMsg(24, 1, func(w *writer) { w.boolean(2, true).float(3, 0.8) }),
		stateMsg(26, 2, func(w *writer) { w.boolean(2, false) }),
	}
}

func TestHandlerReportsDevice(t *testing.T) {
	n := newFakeNode(t, nil)
	lightNode(n)
	_, out, _ := newTestHandler(t, t.TempDir(), []storedDevice{recFor(n, nil, "")})
	lamp := testID + "/light-00000001"
	waitFor(t, "device", func() bool { return out.hasDevice(testID) })
	waitFor(t, "state", func() bool { s, ok := out.lastState(lamp); return ok && s.avail == pluginsdk.Available })
	if s, _ := out.lastState(lamp); s.value != `{"brightness":80,"on":true}` {
		t.Errorf("lamp = %+v", s)
	}
}

func startOne(t *testing.T, n *fakeNode, key []byte, password string) (*handler, *fakeSink) {
	t.Helper()
	h, out, _ := newTestHandler(t, t.TempDir(), []storedDevice{recFor(n, key, password)})
	return h, out
}

func TestCommandAndOffline(t *testing.T) {
	n := newFakeNode(t, nil)
	lightNode(n)
	h, out := startOne(t, n, nil, "")
	lamp := testID + "/light-00000001"
	waitFor(t, "state", func() bool { _, ok := out.lastState(lamp); return ok })
	if err := h.Command(context.Background(), lamp, "turn_off", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "command at the node", func() bool { return n.sawType(msgLightCommand) })
	if err := h.Command(context.Background(), lamp, "set_brightness", map[string]any{"value": 200.0}); err == nil {
		t.Error("invalid command accepted")
	}
	if err := h.Command(context.Background(), "unknown/x", "turn_on", nil); err == nil {
		t.Error("unknown capability accepted")
	}
	// the node goes away: everything unavailable, once
	n.disconnect()
	waitFor(t, "unavailable", func() bool { s, _ := out.lastState(lamp); return s.avail == pluginsdk.Unavailable })
	if s, _ := out.lastState(lamp); s.reason != pluginsdk.ReasonNoResponse {
		t.Errorf("reason = %q", s.reason)
	}
	// ... and comes back by itself with its states
	waitFor(t, "available again", func() bool { s, _ := out.lastState(lamp); return s.avail == pluginsdk.Available })
	l := h.linkOf(lamp)
	waitFor(t, "online", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.status == "online" })
	if err := h.Command(context.Background(), lamp, "turn_on", nil); err != nil {
		t.Errorf("after reconnect: %v", err)
	}
}

func TestOfflineWarnsOncePerChange(t *testing.T) {
	n := newFakeNode(t, nil)
	n.close() // nobody listens: every attempt fails the same way
	_, out := startOne(t, n, nil, "")
	time.Sleep(400 * time.Millisecond) // base delay 20 ms: several attempts
	out.mu.Lock()
	defer out.mu.Unlock()
	warns := 0
	for _, l := range out.logs {
		if strings.HasPrefix(l, "warn:") && strings.Contains(l, "offline") {
			warns++
		}
	}
	if warns != 1 {
		t.Errorf("%d offline warnings: %v", warns, out.logs)
	}
}

func TestUnavailableWithoutKnownDevice(t *testing.T) {
	n := newFakeNode(t, testKey())
	lightNode(n)
	wrong := []byte("ffffffffffffffffffffffffffffffff")
	h, _ := startOne(t, n, wrong, "")
	l := h.linkOf(testID + "/x")
	waitFor(t, "invalid key", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.errCode == "invalid_key" })
	list := h.actionList()
	if len(list) != 1 || list[0].Status != "offline" || list[0].Error != "invalid_key" {
		t.Errorf("list = %+v", list)
	}
}

func TestSecretsNeverLeak(t *testing.T) {
	n := newFakeNode(t, testKey())
	lightNode(n)
	key := base64.StdEncoding.EncodeToString(testKey())
	h, out := startOne(t, n, testKey(), "")
	waitFor(t, "device", func() bool { return out.hasDevice(testID) })
	// a wrong key and a password node produce errors and logs, too
	n2 := newFakeNode(t, nil)
	n2.password = "hunter2-password"
	lightNode(n2)
	res, err := h.Action(context.Background(), "add", mustJSON(map[string]any{"host": "127.0.0.1", "port": n2.port(), "password": "wrong-password-value"}))
	if err == nil {
		t.Fatalf("added with a wrong password: %s", res)
	}
	list, _ := h.Action(context.Background(), "list", nil)
	all := out.everything() + string(list) + err.Error()
	for _, secret := range []string{key, string(testKey()), "hunter2-password", "wrong-password-value"} {
		if strings.Contains(all, secret) {
			t.Errorf("secret %q leaked", secret)
		}
	}
	disc, _ := h.Action(context.Background(), "discover", nil)
	if strings.Contains(string(disc), key) {
		t.Error("discover leaks the key")
	}
}

func mustJSON(v any) json.RawMessage { b, _ := json.Marshal(v); return b }

func call(t *testing.T, h *handler, action string, payload any) (map[string]any, error) {
	t.Helper()
	b, err := h.Action(context.Background(), action, mustJSON(payload))
	if err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m, nil
}

func codeOf(err error) string {
	if e, ok := err.(*pluginsdk.Error); ok {
		return e.Code
	}
	return "?"
}

func TestActionAddRemoveList(t *testing.T) {
	n := newFakeNode(t, nil)
	lightNode(n)
	dir := t.TempDir()
	h, out, _ := newTestHandler(t, dir, nil)
	res, err := call(t, h, "add", map[string]any{"host": "127.0.0.1", "port": n.port()})
	if err != nil {
		t.Fatal(err)
	}
	if res["id"] != testID || res["name"] != "Friendly node1" {
		t.Errorf("add = %v", res)
	}
	waitFor(t, "device", func() bool { return out.hasDevice(testID) })
	if _, err := call(t, h, "add", map[string]any{"host": "127.0.0.1", "port": n.port()}); codeOf(err) != "duplicate" {
		t.Errorf("duplicate: %v", err)
	}
	// persisted: a new handler on the same directory brings the device back
	list, _, err := (store{dir}).load()
	if err != nil || len(list) != 1 || list[0].ID != testID || list[0].MAC != "aa:bb:cc:dd:ee:01" {
		t.Errorf("stored = %+v, %v", list, err)
	}
	if fi, err := os.Stat(filepath.Join(dir, storeFile)); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v %v", fi.Mode(), err)
	}
	waitFor(t, "online", func() bool {
		l, _ := call(t, h, "list", nil)
		d := l["devices"].([]any)
		return d[0].(map[string]any)["status"] == "online"
	})
	l, _ := call(t, h, "list", nil)
	d := l["devices"].([]any)[0].(map[string]any)
	if d["entities"] != 2.0 || d["encrypted"] != false || d["version"] != "2025.1.0" {
		t.Errorf("list entry = %v", d)
	}
	st, _ := call(t, h, "status", nil)
	if st["devices"] != 1.0 {
		t.Errorf("status = %v", st)
	}
	if _, err := call(t, h, "remove", map[string]any{"id": "nope"}); codeOf(err) != "not_found" {
		t.Errorf("remove unknown: %v", err)
	}
	if _, err := call(t, h, "remove", map[string]any{"id": testID}); err != nil {
		t.Fatal(err)
	}
	if out.hasDevice(testID) || len(out.removed) != 1 {
		t.Errorf("removed = %v", out.removed)
	}
	list, _, _ = (store{dir}).load()
	if len(list) != 0 {
		t.Errorf("stored after remove = %+v", list)
	}
	if _, err := h.Action(context.Background(), "bogus", nil); codeOf(err) != "unknown_action" {
		t.Error(err)
	}
}

func TestActionAddValidation(t *testing.T) {
	h, _, _ := newTestHandler(t, t.TempDir(), nil)
	for name, p := range map[string]any{
		"empty host": map[string]any{"host": ""},
		"bad host":   map[string]any{"host": "bad host!"},
		"zone":       map[string]any{"host": "fe80::1%eth0"},
		"port":       map[string]any{"host": "127.0.0.1", "port": 70000},
		"unknown":    map[string]any{"host": "127.0.0.1", "extra": 1},
		"long key":   map[string]any{"host": "127.0.0.1", "key": strings.Repeat("a", 300)},
	} {
		if _, err := call(t, h, "add", p); codeOf(err) != "invalid_args" {
			t.Errorf("%s: %v", name, err)
		}
	}
	for _, ok := range []string{"192.168.1.5", "esp32.local", "node-1", "fd00::1", "a_b.example"} {
		if !validHost(ok) {
			t.Errorf("%s rejected", ok)
		}
	}
}

func TestActionAddKeyErrors(t *testing.T) {
	enc := newFakeNode(t, testKey())
	lightNode(enc)
	plain := newFakeNode(t, nil)
	lightNode(plain)
	dir := t.TempDir()
	h, _, _ := newTestHandler(t, dir, nil)
	key := base64.StdEncoding.EncodeToString(testKey())
	wrong := base64.StdEncoding.EncodeToString([]byte("ffffffffffffffffffffffffffffffff"))

	if _, err := call(t, h, "add", map[string]any{"host": "127.0.0.1", "port": enc.port()}); codeOf(err) != "needs_key" {
		t.Errorf("no key: %v", err)
	}
	if _, err := call(t, h, "add", map[string]any{"host": "127.0.0.1", "port": enc.port(), "key": wrong}); codeOf(err) != "invalid_key" {
		t.Errorf("wrong key: %v", err)
	}
	if _, err := call(t, h, "add", map[string]any{"host": "127.0.0.1", "port": enc.port(), "key": "not-a-key"}); codeOf(err) != "invalid_key" {
		t.Errorf("malformed key: %v", err)
	}
	// security: a key for a plain node is NOT silently dropped: the error
	// comes back and nothing is stored
	if _, err := call(t, h, "add", map[string]any{"host": "127.0.0.1", "port": plain.port(), "key": key}); err == nil {
		t.Error("a node was added with a key it does not use")
	} else if c := codeOf(err); c != "unreachable" && c != "plaintext" {
		t.Errorf("key for a plain node: %s", c)
	}
	if list, _, _ := (store{dir}).load(); len(list) != 0 {
		t.Errorf("stored after failures = %+v", list)
	}
	res, err := call(t, h, "add", map[string]any{"host": "127.0.0.1", "port": enc.port(), "key": key})
	if err != nil || res["encrypted"] != true {
		t.Fatalf("add with key: %v %v", res, err)
	}
	list, _, _ := (store{dir}).load()
	if len(list) != 1 || list[0].Key != key {
		t.Errorf("stored = %+v", list)
	}
}

func TestActionSetKey(t *testing.T) {
	n := newFakeNode(t, testKey())
	lightNode(n)
	wrong := []byte("ffffffffffffffffffffffffffffffff")
	dir := t.TempDir()
	h, out, _ := newTestHandler(t, dir, []storedDevice{recFor(n, wrong, "")})
	l := h.linkOf(testID + "/x")
	waitFor(t, "invalid key", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.errCode == "invalid_key" })
	if _, err := call(t, h, "set_key", map[string]any{"id": testID, "key": base64.StdEncoding.EncodeToString(wrong)}); codeOf(err) != "invalid_key" {
		t.Errorf("wrong again: %v", err)
	}
	if list, _, _ := (store{dir}).load(); list[0].Key != base64.StdEncoding.EncodeToString(wrong) {
		t.Error("a key that did not work was stored")
	}
	good := base64.StdEncoding.EncodeToString(testKey())
	if _, err := call(t, h, "set_key", map[string]any{"id": testID, "key": good}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "device after the key was fixed", func() bool { return out.hasDevice(testID) })
	if list, _, _ := (store{dir}).load(); list[0].Key != good {
		t.Error("the new key was not stored")
	}
	// removing a key deliberately for a plain node is possible and explicit
	if _, err := call(t, h, "set_key", map[string]any{"id": "nope", "key": good}); codeOf(err) != "not_found" {
		t.Error(err)
	}
}

func TestActionDiscover(t *testing.T) {
	n := newFakeNode(t, nil)
	lightNode(n)
	h, _, _ := newTestHandler(t, t.TempDir(), []storedDevice{recFor(n, nil, "")})
	h.browse = func(context.Context, time.Duration) ([]found, error) {
		return []found{
			{Name: "zeta", Host: "192.168.1.9", Port: 6053, Encrypted: true},
			{Name: "node1", Host: "192.168.1.5", Port: 6053, MAC: "AA:BB:CC:DD:EE:01"},
			{Name: "alpha", FriendlyName: "Alpha", Host: "192.168.1.7", Port: 6053},
		}, nil
	}
	b, err := h.Action(context.Background(), "discover", nil)
	if err != nil {
		t.Fatal(err)
	}
	var res struct{ Devices []discoveredEntry }
	json.Unmarshal(b, &res)
	if len(res.Devices) != 3 || !res.Devices[1].Added && res.Devices[1].Name == "node1" {
		t.Errorf("devices = %+v", res.Devices)
	}
	added := map[string]bool{}
	for _, d := range res.Devices {
		added[d.Name] = d.Added
	}
	if !added["node1"] || added["zeta"] || added["alpha"] {
		t.Errorf("added = %v", added)
	}
	h.browse = func(context.Context, time.Duration) ([]found, error) { return nil, os.ErrClosed }
	if _, err := h.Action(context.Background(), "discover", nil); codeOf(err) != "discovery_failed" {
		t.Errorf("failing search: %v", err)
	}
}

func TestListSortedByName(t *testing.T) {
	h, _, _ := newTestHandler(t, t.TempDir(), []storedDevice{
		{ID: "esphome-3", Name: "Zeta", Host: "127.0.0.1", Port: 1},
		{ID: "esphome-1", Name: "alpha", Host: "127.0.0.1", Port: 1},
		{ID: "esphome-2", Name: "Beta", Host: "127.0.0.1", Port: 1}})
	var names []string
	for _, e := range h.actionList() {
		names = append(names, e.Name)
	}
	if strings.Join(names, ",") != "alpha,Beta,Zeta" {
		t.Errorf("order = %v", names)
	}
}

func TestStoreRoundTripAndSkips(t *testing.T) {
	dir := t.TempDir()
	s := store{dir}
	if l, sk, err := s.load(); l != nil || sk != nil || err != nil {
		t.Error("missing file must be empty")
	}
	in := []storedDevice{{ID: "b", Name: "B", Host: "h", Port: 6053, Key: "k"}, {ID: "a", Name: "A", Host: "h2", Port: 6053, Password: "p"}}
	if err := s.save(in); err != nil {
		t.Fatal(err)
	}
	got, _, err := s.load()
	if err != nil || len(got) != 2 || got[0].ID != "a" || got[1].Key != "k" || got[0].Password != "p" {
		t.Errorf("loaded = %+v %v", got, err)
	}
	os.WriteFile(filepath.Join(dir, storeFile), []byte(`{"devices":[{"id":"x","host":"h"},{"id":"x","host":"h"},{"host":"h"},{"id":"y","host":""},{"id":"z","host":"h","port":99999}]}`), 0o600)
	got, skipped, _ := s.load()
	if len(got) != 2 || len(skipped) != 3 || got[1].Port != defaultPort {
		t.Errorf("got %+v skipped %v", got, skipped)
	}
	os.WriteFile(filepath.Join(dir, storeFile), []byte("{"), 0o600)
	if _, _, err := s.load(); err == nil {
		t.Error("invalid JSON accepted")
	}
	if (store{}).save(nil) == nil {
		t.Error("save without a directory")
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("temporary file left: %s", e.Name())
		}
	}
}

func TestConfig(t *testing.T) {
	if c, err := parseConfig(nil); err != nil || c.MaxBackoffSeconds != 60 {
		t.Error(c, err)
	}
	if c, err := parseConfig([]byte(`{"max_backoff_seconds": 30}`)); err != nil || c.maxBackoff() != 30*time.Second {
		t.Error(c, err)
	}
	for _, bad := range []string{`{"max_backoff_seconds": 1}`, `{"max_backoff_seconds": 601}`, `{"x":1}`, `[`} {
		if _, err := parseConfig([]byte(bad)); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	h, _, _ := newTestHandler(t, t.TempDir(), nil)
	if err := h.ConfigChanged(context.Background(), []byte(`{"max_backoff_seconds": 9}`)); err != nil || h.maxBackoff != 9*time.Second {
		t.Error(err)
	}
	if err := h.ConfigChanged(context.Background(), []byte(`{"max_backoff_seconds": 1}`)); err == nil || h.maxBackoff != 9*time.Second {
		t.Error("invalid config must keep the running one")
	}
}

func TestSnapshotThroughHandler(t *testing.T) {
	n := newFakeNode(t, nil)
	n.entities = []frameMsg{entMsg(43, 10, "cam", "Cam", nil)}
	n.image = [][]byte{[]byte("jpegdata")}
	h, _ := startOne(t, n, nil, "")
	id := testID + "/camera-0000000a"
	l := h.linkOf(id)
	waitFor(t, "online", func() bool { l.mu.Lock(); defer l.mu.Unlock(); return l.status == "online" })
	img, ct, err := h.Snapshot(context.Background(), id)
	if err != nil || string(img) != "jpegdata" || ct != "image/jpeg" {
		t.Errorf("snapshot = %q %s %v", img, ct, err)
	}
	if _, _, err := h.Snapshot(context.Background(), testID+"/sensor-1"); err == nil {
		t.Error("not a camera")
	}
}

// A stop (context cancel) must not leave "online" on.
func TestOnlineOffAfterContextCancel(t *testing.T) {
	n := newFakeNode(t, nil)
	lightNode(n)
	h, out, cancel := newTestHandler(t, t.TempDir(), []storedDevice{recFor(n, nil, "")})
	online := testID + "/device-online"
	waitFor(t, "online on", func() bool { s, ok := out.lastState(online); return ok && s.value == `{"on":true}` })
	cancel()
	waitFor(t, "online off", func() bool { s, _ := out.lastState(online); return s.value == `{"on":false}` })
	_ = h
}
