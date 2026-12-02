package main

import (
	"context"
	"encoding/base64"
	"errors"
	"net"
	"strconv"
	"testing"
	"time"
)

func testDial(ctx context.Context, network, addr string) (net.Conn, error) {
	return (&net.Dialer{Timeout: time.Second}).DialContext(ctx, network, addr)
}

func paramsFor(n *fakeNode, key []byte, password string) connParams {
	return connParams{Host: "127.0.0.1", Port: n.port(), Key: key, Password: password}
}

func testKey() []byte { return []byte("0123456789abcdef0123456789abcdef") }

func switchNode(n *fakeNode) {
	n.entities = []frameMsg{entMsg(17, 1, "relay", "Relay", nil)}
	n.states = []frameMsg{stateMsg(26, 1, func(w *writer) { w.boolean(2, true) })}
}

func TestDialPlain(t *testing.T) {
	n := newFakeNode(t, nil)
	switchNode(n)
	cl, err := dialClient(context.Background(), paramsFor(n, nil, ""), "", testDial, fastTiming)
	if err != nil {
		t.Fatal(err)
	}
	if cl.info.Name != "node1" || cl.info.MAC != "AA:BB:CC:DD:EE:01" || len(cl.entities) != 1 || cl.hello.Name != "node1" {
		t.Errorf("client = %+v", cl)
	}
	got := make(chan entityState, 1)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- cl.run(ctx, func(s entityState) { got <- s }) }()
	select {
	case s := <-got:
		if s.Key != 1 || !s.On {
			t.Errorf("state = %+v", s)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("no state")
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("run = %v", err)
	}
	if n.sawType(msgConnectRequest) {
		t.Error("login sent without a password")
	}
}

func TestDialNoise(t *testing.T) {
	n := newFakeNode(t, testKey())
	switchNode(n)
	cl, err := dialClient(context.Background(), paramsFor(n, testKey(), ""), "aa:bb:cc:dd:ee:01", testDial, fastTiming)
	if err != nil {
		t.Fatal(err)
	}
	defer cl.close()
	if cl.info.Name != "node1" || len(cl.entities) != 1 {
		t.Errorf("client = %+v", cl.info)
	}
	// a command travels through the encrypted channel
	if err := cl.send(msgSwitchCommand, new(writer).fixed32(1, 1).boolean(2, true).bytes()); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "command", func() bool { return n.sawType(msgSwitchCommand) })
}

func TestDialKeyErrors(t *testing.T) {
	n := newFakeNode(t, testKey())
	wrong := []byte("ffffffffffffffffffffffffffffffff")
	if _, err := dialClient(context.Background(), paramsFor(n, wrong, ""), "", testDial, fastTiming); !errors.Is(err, errInvalidKey) {
		t.Errorf("wrong key: %v", err)
	}
	if _, err := dialClient(context.Background(), paramsFor(n, nil, ""), "", testDial, fastTiming); !errors.Is(err, errRequiresEncryption) {
		t.Errorf("no key for an encrypted node: %v", err)
	}
	if k, err := decodeKey(base64.StdEncoding.EncodeToString(testKey())); err != nil || string(k) != string(testKey()) {
		t.Error(err)
	}
	for _, bad := range []string{"", "not base64!", base64.StdEncoding.EncodeToString([]byte("short"))} {
		if _, err := decodeKey(bad); !errors.Is(err, errBadKeyFormat) {
			t.Errorf("key %q: %v", bad, err)
		}
	}
}

// Security: a node that answers an encrypted hello by dropping the
// connection is a connection error, never "plaintext device".
func TestEncryptedHelloToPlainNodeIsGenericError(t *testing.T) {
	n := newFakeNode(t, nil)
	_, err := dialClient(context.Background(), paramsFor(n, testKey(), ""), "", testDial, fastTiming)
	if err == nil {
		t.Fatal("connected")
	}
	if errors.Is(err, errPlaintextDevice) || errCodeOf(err) != "unreachable" {
		t.Errorf("err = %v (code %s)", err, errCodeOf(err))
	}
}

func TestPasswordLoginAfterIdentityCheck(t *testing.T) {
	n := newFakeNode(t, nil)
	n.password = "secret"
	switchNode(n)
	if _, err := dialClient(context.Background(), paramsFor(n, nil, "wrong"), "", testDial, fastTiming); !errors.Is(err, errInvalidPassword) {
		t.Errorf("wrong password: %v", err)
	}
	if _, err := dialClient(context.Background(), paramsFor(n, nil, ""), "", testDial, fastTiming); !errors.Is(err, errInvalidPassword) {
		t.Errorf("missing password: %v", err)
	}
	cl, err := dialClient(context.Background(), paramsFor(n, nil, "secret"), "aa:bb:cc:dd:ee:01", testDial, fastTiming)
	if err != nil {
		t.Fatal(err)
	}
	cl.close()
	// order on the wire: device info before the login
	var order []uint32
	for _, m := range n.received() {
		if m.typ == msgDeviceInfoRequest || m.typ == msgConnectRequest {
			order = append(order, m.typ)
		}
	}
	if len(order) < 2 || order[0] != msgDeviceInfoRequest {
		t.Errorf("order = %v", order)
	}
}

// Security: with an expected MAC the password is not sent to a node that
// reports another MAC or none.
func TestIdentityCheckBeforePassword(t *testing.T) {
	for name, mac := range map[string]string{"other": "AA:BB:CC:DD:EE:99", "none": ""} {
		n := newFakeNode(t, nil)
		n.password, n.mac = "secret", mac
		switchNode(n)
		_, err := dialClient(context.Background(), paramsFor(n, nil, "secret"), "aa:bb:cc:dd:ee:01", testDial, fastTiming)
		if !errors.Is(err, errWrongDevice) {
			t.Errorf("%s: err = %v", name, err)
		}
		if n.sawType(msgConnectRequest) {
			t.Errorf("%s: the password was sent to an unverified device", name)
		}
		if errCodeOf(err) != "wrong_device" {
			t.Error(errCodeOf(err))
		}
	}
	// without an expected MAC (adding a device) nothing is checked
	n := newFakeNode(t, nil)
	n.mac = ""
	switchNode(n)
	if cl, err := dialClient(context.Background(), paramsFor(n, nil, ""), "", testDial, fastTiming); err != nil {
		t.Error(err)
	} else {
		cl.close()
	}
}

func TestPingAnswered(t *testing.T) {
	n := newFakeNode(t, nil)
	switchNode(n)
	cl, err := dialClient(context.Background(), paramsFor(n, nil, ""), "", testDial, fastTiming)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go cl.run(ctx, func(entityState) {})
	waitFor(t, "keep-alive ping", func() bool { return n.sawType(msgPingRequest) })
}

func TestRunEndsWhenDeviceDisconnects(t *testing.T) {
	n := newFakeNode(t, nil)
	switchNode(n)
	cl, err := dialClient(context.Background(), paramsFor(n, nil, ""), "", testDial, fastTiming)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cl.run(context.Background(), func(entityState) {}) }()
	n.disconnect()
	select {
	case err := <-done:
		if err == nil {
			t.Error("run ended without error")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("run did not end")
	}
}

func TestDialUnreachableAndTimeout(t *testing.T) {
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	_, err := dialClient(context.Background(), connParams{Host: "127.0.0.1", Port: port}, "", testDial, fastTiming)
	if err == nil || errCodeOf(err) != "unreachable" {
		t.Errorf("closed port: %v", err)
	}
	// a node that accepts but never answers
	silent, _ := net.Listen("tcp", "127.0.0.1:0")
	defer silent.Close()
	go func() {
		for {
			c, err := silent.Accept()
			if err != nil {
				return
			}
			defer c.Close()
		}
	}()
	tm := fastTiming
	tm.setup = 200 * time.Millisecond
	start := time.Now()
	_, err = dialClient(context.Background(), connParams{Host: "127.0.0.1", Port: silent.Addr().(*net.TCPAddr).Port}, "", testDial, tm)
	if err == nil || time.Since(start) > 2*time.Second {
		t.Errorf("silent node: %v after %v", err, time.Since(start))
	}
}

func TestCameraImage(t *testing.T) {
	n := newFakeNode(t, nil)
	n.entities = []frameMsg{entMsg(43, 10, "cam", "Cam", nil)}
	n.image = [][]byte{[]byte("\xff\xd8abc"), []byte("def\xff\xd9")}
	cl, err := dialClient(context.Background(), paramsFor(n, nil, ""), "", testDial, fastTiming)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go cl.run(ctx, func(entityState) {})
	img, err := cl.image(ctx, 10)
	if err != nil || string(img) != "\xff\xd8abcdef\xff\xd9" {
		t.Errorf("image = %q, %v", img, err)
	}
}

func TestPlainFramingLimits(t *testing.T) {
	a, b := net.Pipe()
	go func() {
		// a message announcing 2 MiB
		b.Write([]byte{0, 0x80, 0x80, 0x80, 0x01, 1})
	}()
	p := newPlainConn(a)
	if _, _, err := p.recv(); !errors.Is(err, errProtocol) {
		t.Errorf("err = %v", err)
	}
	a.Close()
	b.Close()
	_ = strconv.Itoa
}
