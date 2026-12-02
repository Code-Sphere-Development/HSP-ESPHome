package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// ---- a fake ESPHome node on the loopback interface --------------------------

type frameMsg struct {
	typ  uint32
	data []byte
}

type fakeNode struct {
	t        *testing.T
	ln       net.Listener
	key      []byte // nil: plain
	password string // "": no login required
	mac      string // reported in the device info ("" reports none)
	name     string
	entities []frameMsg // ListEntities*Response messages
	states   []frameMsg // sent after SubscribeStates

	mu             sync.Mutex
	got            []frameMsg // received messages in order
	conns          []net.Conn
	closeAll       bool
	image          [][]byte
	dropAfterHello bool
}

func newFakeNode(t *testing.T, key []byte) *fakeNode {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	n := &fakeNode{t: t, ln: ln, key: key, mac: "AA:BB:CC:DD:EE:01", name: "node1"}
	go n.serve()
	t.Cleanup(n.close)
	return n
}

func (n *fakeNode) addr() string { return n.ln.Addr().String() }
func (n *fakeNode) port() int    { return n.ln.Addr().(*net.TCPAddr).Port }

func (n *fakeNode) close() {
	n.ln.Close()
	n.disconnect()
}

// disconnect drops every open connection.
func (n *fakeNode) disconnect() {
	n.mu.Lock()
	defer n.mu.Unlock()
	for _, c := range n.conns {
		c.Close()
	}
	n.conns = nil
}

func (n *fakeNode) received() []frameMsg {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]frameMsg(nil), n.got...)
}

func (n *fakeNode) sawType(typ uint32) bool {
	for _, m := range n.received() {
		if m.typ == typ {
			return true
		}
	}
	return false
}

func (n *fakeNode) lastOf(typ uint32) (frameMsg, bool) {
	l := n.received()
	for i := len(l) - 1; i >= 0; i-- {
		if l[i].typ == typ {
			return l[i], true
		}
	}
	return frameMsg{}, false
}

func (n *fakeNode) serve() {
	for {
		c, err := n.ln.Accept()
		if err != nil {
			return
		}
		n.mu.Lock()
		n.conns = append(n.conns, c)
		n.mu.Unlock()
		go n.handle(c)
	}
}

// fakeTransport is the node's side of a framing.
type fakeTransport interface {
	send(typ uint32, data []byte) error
	recv() (uint32, []byte, error)
}

// plainServer is plainConn from the server's view (same framing).
type plainServer struct{ *plainConn }

// noiseServer is the responder side of the encrypted framing.
type noiseServer struct {
	c        net.Conn
	r        *bufio.Reader
	enc, dec *cipherState
}

func (s *noiseServer) readFrame() ([]byte, error) {
	var h [3]byte
	if _, err := io.ReadFull(s.r, h[:]); err != nil {
		return nil, err
	}
	f := make([]byte, int(h[1])<<8|int(h[2]))
	_, err := io.ReadFull(s.r, f)
	return f, err
}

func (s *noiseServer) writeFrame(p []byte) error {
	_, err := s.c.Write(append([]byte{1, byte(len(p) >> 8), byte(len(p))}, p...))
	return err
}

func (s *noiseServer) send(typ uint32, data []byte) error {
	pt := append([]byte{byte(typ >> 8), byte(typ), byte(len(data) >> 8), byte(len(data))}, data...)
	return s.writeFrame(s.enc.encrypt(nil, pt))
}

func (s *noiseServer) recv() (uint32, []byte, error) {
	f, err := s.readFrame()
	if err != nil {
		return 0, nil, err
	}
	pt, err := s.dec.decrypt(nil, f)
	if err != nil {
		return 0, nil, err
	}
	l := int(pt[2])<<8 | int(pt[3])
	return uint32(pt[0])<<8 | uint32(pt[1]), pt[4 : 4+l], nil
}

// respond runs the responder side of Noise_NNpsk0 (written from the spec,
// independent of the initiator code except for the shared primitives).
func respond(psk, m1 []byte) (m2 []byte, send, recv *cipherState, err error) {
	ss := newSymmetricState(noiseProtocolName)
	ss.mixHash([]byte(noisePrologue))
	ss.mixKeyAndHash(psk)
	ss.mixHash(m1[:32])
	ss.mixKey(m1[:32])
	if _, err := ss.decryptAndHash(m1[32:]); err != nil {
		return nil, nil, nil, err
	}
	var seed [32]byte
	rand.Read(seed[:])
	e, _ := ecdh.X25519().NewPrivateKey(seed[:])
	re, err := ecdh.X25519().NewPublicKey(m1[:32])
	if err != nil {
		return nil, nil, nil, err
	}
	pub := e.PublicKey().Bytes()
	ss.mixHash(pub)
	ss.mixKey(pub)
	dh, _ := e.ECDH(re)
	ss.mixKey(dh)
	m2 = append(append([]byte{}, pub...), ss.encryptAndHash(nil)...)
	k1, k2, err := ss.split()
	return m2, k2, k1, err // responder sends with the second key
}

func (n *fakeNode) handle(c net.Conn) {
	defer c.Close()
	var tr fakeTransport
	if n.key != nil {
		s := &noiseServer{c: c, r: bufio.NewReader(c)}
		if first, err := s.r.Peek(1); err != nil || first[0] == 0 {
			c.Write([]byte{1, 0, 0}) // a plaintext client: the node answers with an encrypted-looking frame
			return
		}
		if _, err := s.readFrame(); err != nil { // the empty hello frame
			return
		}
		hs, err := s.readFrame()
		if err != nil || len(hs) != 49 {
			return
		}
		hello := append(append([]byte{1}, n.name+"\x00"+strings.ToLower(strings.ReplaceAll(n.mac, ":", ""))+"\x00"...), 0)
		s.writeFrame(hello[:len(hello)-1])
		m2, send, recv, err := respond(n.key, hs[1:])
		if err != nil {
			s.writeFrame(append([]byte{1}, "Handshake MAC failure"...))
			return
		}
		s.writeFrame(append([]byte{0}, m2...))
		s.enc, s.dec = send, recv
		tr = s
	} else {
		tr = plainServer{newPlainConn(c)}
		// a plain node receiving 0x01 drops the connection: plainConn.recv does
		// that through errRequiresEncryption.
	}
	for {
		typ, data, err := tr.recv()
		if err != nil {
			return
		}
		n.mu.Lock()
		n.got = append(n.got, frameMsg{typ, data})
		n.mu.Unlock()
		switch typ {
		case msgHelloRequest:
			if n.dropAfterHello {
				return
			}
			tr.send(msgHelloResponse, new(writer).uint(1, 1).uint(2, 10).str(3, "fake").str(4, n.name).bytes())
		case msgConnectRequest:
			var pw string
			fields(data, func(f field) error {
				if f.num == 1 {
					pw = f.str()
				}
				return nil
			})
			tr.send(msgConnectResponse, new(writer).boolean(1, pw != n.password).bytes())
		case msgDeviceInfoRequest:
			w := new(writer).boolean(1, n.password != "").str(2, n.name).str(3, n.mac).str(4, "2025.1.0").str(6, "esp32dev").str(13, "Friendly "+n.name)
			tr.send(msgDeviceInfoResponse, w.bytes())
		case msgListEntitiesRequest:
			for _, m := range n.entities {
				tr.send(m.typ, m.data)
			}
			tr.send(msgListEntitiesDone, nil)
		case msgSubscribeStates:
			for _, m := range n.states {
				tr.send(m.typ, m.data)
			}
		case msgPingRequest:
			tr.send(msgPingResponse, nil)
		case msgCameraImageRequest:
			key := uint32(0)
			for _, m := range n.entities {
				if m.typ == 43 {
					fields(m.data, func(f field) error {
						if f.num == 2 {
							key = f.u32()
						}
						return nil
					})
				}
			}
			for i, chunk := range n.image {
				tr.send(msgCameraImageResponse, new(writer).fixed32(1, key).tag2(2, chunk).boolean(3, i == len(n.image)-1).bytes())
			}
		}
	}
}

// push sends a message to every connection that completed the set-up. Used
// by tests for later state changes; it only works with plain nodes.
func (w *writer) tag2(num int, b []byte) *writer {
	w.tag(num, wtBytes)
	w.b = binary.AppendUvarint(w.b, uint64(len(b)))
	w.b = append(w.b, b...)
	return w
}

// ---- encoders for the node side -------------------------------------------

func entMsg(typ uint32, key uint32, objectID, name string, extra func(w *writer)) frameMsg {
	w := new(writer).str(1, objectID).fixed32(2, key).str(3, name)
	if extra != nil {
		extra(w)
	}
	return frameMsg{typ, w.bytes()}
}

func stateMsg(typ uint32, key uint32, extra func(w *writer)) frameMsg {
	w := new(writer).fixed32(1, key)
	if extra != nil {
		extra(w)
	}
	return frameMsg{typ, w.bytes()}
}

// ---- a recording sink ----------------------------------------------------------

type stateRec struct {
	id     string
	avail  pluginsdk.Availability
	reason string
	value  string // JSON
}

type fakeSink struct {
	mu      sync.Mutex
	devices map[string]pluginsdk.Device
	states  []stateRec
	removed []string
	logs    []string
	upserts int
}

func newFakeSink() *fakeSink { return &fakeSink{devices: map[string]pluginsdk.Device{}} }

func (s *fakeSink) UpsertDevice(d pluginsdk.Device) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.devices[d.ExternalID] = d
	s.upserts++
	return nil
}

func (s *fakeSink) RemoveDevice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.devices, id)
	s.removed = append(s.removed, id)
	return nil
}

func (s *fakeSink) StateWithReason(id string, a pluginsdk.Availability, reason string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.states = append(s.states, stateRec{id, a, reason, string(b)})
	return nil
}

func (s *fakeSink) Logf(level, format string, args ...any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs = append(s.logs, level+": "+sprintf(format, args...))
}

func (s *fakeSink) lastState(id string) (stateRec, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.states) - 1; i >= 0; i-- {
		if s.states[i].id == id {
			return s.states[i], true
		}
	}
	return stateRec{}, false
}

func (s *fakeSink) everything() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	b, _ := json.Marshal(struct {
		D map[string]pluginsdk.Device
		S []stateRec
		L []string
	}{s.devices, s.states, s.logs})
	return string(b)
}

func (s *fakeSink) hasDevice(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, ok := s.devices[id]
	return ok
}

// waitFor polls cond until it holds (2 s).
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

var fastTiming = timing{setup: 2 * time.Second, pingEvery: 100 * time.Millisecond, write: time.Second}

// newTestHandler starts a handler on dir with fast timing and the given
// stored devices.
func newTestHandler(t *testing.T, dir string, list []storedDevice) (*handler, *fakeSink, context.CancelFunc) {
	t.Helper()
	if list != nil {
		if err := (store{dir}).save(list); err != nil {
			t.Fatal(err)
		}
	}
	out := newFakeSink()
	h := &handler{store: store{dir}, locale: "en", tm: fastTiming, base: 20 * time.Millisecond,
		dial:   (&net.Dialer{Timeout: time.Second}).DialContext,
		browse: func(context.Context, time.Duration) ([]found, error) { return nil, nil }}
	ctx, cancel := context.WithCancel(context.Background())
	if err := h.start(ctx, out, nil); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(cancel)
	return h, out, cancel
}

var _ = bytes.Equal
var _ = sha256.Size

func sprintf(format string, args ...any) string { return fmt.Sprintf(format, args...) }
