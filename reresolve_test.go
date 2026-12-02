package main

import (
	"context"
	"net"
	"testing"
	"time"
)

func deadPort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

// movedHandler starts a handler for a node whose stored address is dead and
// whose mDNS answer is cand.
func movedHandler(t *testing.T, rec storedDevice, cand found) (*handler, *fakeSink, string) {
	t.Helper()
	dir := t.TempDir()
	out2 := newFakeSink()
	h2 := &handler{store: store{dir}, locale: "en", tm: fastTiming, base: 20 * time.Millisecond,
		dial: testDial, browseT: time.Millisecond,
		browse: func(context.Context, time.Duration) ([]found, error) { return []found{cand}, nil }}
	if err := (store{dir}).save([]storedDevice{rec}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := h2.start(ctx, out2, nil); err != nil {
		t.Fatal(err)
	}
	return h2, out2, dir
}

func storedPort(dir string) int {
	l, _, _ := (store{dir}).load()
	return l[0].Port
}

func TestReresolveStoresAddressOnlyAfterAuthentication(t *testing.T) {
	moved := newFakeNode(t, nil)
	lightNode(moved)
	rec := storedDevice{ID: testID, Name: "node1", Host: "127.0.0.1", Port: deadPort(t), MAC: "aa:bb:cc:dd:ee:01"}
	_, out, dir := movedHandler(t, rec, found{Name: "node1", Host: "127.0.0.1", Port: moved.port(), MAC: "AA:BB:CC:DD:EE:01"})
	waitFor(t, "device at the new address", func() bool { return out.hasDevice(testID) })
	waitFor(t, "address stored", func() bool { return storedPort(dir) == moved.port() })
}

func TestReresolveRequiresMAC(t *testing.T) {
	for name, tc := range map[string]struct {
		rec  storedDevice
		cand func(p int) found
	}{
		"candidate without MAC": {storedDevice{MAC: "aa:bb:cc:dd:ee:01"}, func(p int) found { return found{Name: "node1", Host: "127.0.0.1", Port: p} }},
		"candidate other MAC":   {storedDevice{MAC: "aa:bb:cc:dd:ee:01"}, func(p int) found { return found{Name: "node1", Host: "127.0.0.1", Port: p, MAC: "aa:bb:cc:dd:ee:02"} }},
		"record without MAC":    {storedDevice{}, func(p int) found { return found{Name: "node1", Host: "127.0.0.1", Port: p, MAC: "aa:bb:cc:dd:ee:01"} }},
		"candidate other name":  {storedDevice{MAC: "aa:bb:cc:dd:ee:01"}, func(p int) found { return found{Name: "other", Host: "127.0.0.1", Port: p, MAC: "aa:bb:cc:dd:ee:01"} }},
	} {
		moved := newFakeNode(t, nil)
		lightNode(moved)
		dead := deadPort(t)
		rec := tc.rec
		rec.ID, rec.Name, rec.Host, rec.Port = testID, "node1", "127.0.0.1", dead
		_, out, dir := movedHandler(t, rec, tc.cand(moved.port()))
		time.Sleep(400 * time.Millisecond)
		if out.hasDevice(testID) || storedPort(dir) != dead || len(moved.received()) != 0 {
			t.Errorf("%s: the candidate was used (device=%v port=%d contacted=%d)", name, out.hasDevice(testID), storedPort(dir), len(moved.received()))
		}
	}
}

// A candidate that claims the right MAC in mDNS but is another device (or has
// no MAC) is never stored and never receives the legacy password.
func TestReresolveCandidateMustAuthenticate(t *testing.T) {
	for name, mac := range map[string]string{"other device": "AA:BB:CC:DD:EE:99", "no MAC": ""} {
		spoof := newFakeNode(t, nil)
		spoof.mac, spoof.password = mac, "secret"
		lightNode(spoof)
		dead := deadPort(t)
		rec := storedDevice{ID: testID, Name: "node1", Host: "127.0.0.1", Port: dead, MAC: "aa:bb:cc:dd:ee:01", Password: "secret"}
		_, out, dir := movedHandler(t, rec, found{Name: "node1", Host: "127.0.0.1", Port: spoof.port(), MAC: "aa:bb:cc:dd:ee:01"})
		waitFor(t, "candidate tried", func() bool { return len(spoof.received()) > 0 })
		time.Sleep(200 * time.Millisecond)
		if spoof.sawType(msgConnectRequest) {
			t.Errorf("%s: the password reached an unverified host", name)
		}
		if out.hasDevice(testID) || storedPort(dir) != dead {
			t.Errorf("%s: spoofed address accepted", name)
		}
	}
}

func TestReresolveEncryptedCandidateWithWrongKeyNotStored(t *testing.T) {
	other := newFakeNode(t, []byte("ffffffffffffffffffffffffffffffff"))
	lightNode(other)
	dead := deadPort(t)
	rec := recFor(other, testKey(), "")
	rec.Port = dead
	_, out, dir := movedHandler(t, rec, found{Name: "node1", Host: "127.0.0.1", Port: other.port(), MAC: "aa:bb:cc:dd:ee:01"})
	time.Sleep(500 * time.Millisecond)
	if out.hasDevice(testID) || storedPort(dir) != dead {
		t.Error("an address that did not authenticate was stored")
	}
}
