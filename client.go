package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Timing of a connection; tests shorten it.
type timing struct {
	setup     time.Duration // dial and the set-up exchange (hello .. subscribe)
	pingEvery time.Duration // keep-alive: the device is silent for 3x this long -> dead
	write     time.Duration // one write
}

var defaultTiming = timing{setup: 15 * time.Second, pingEvery: 20 * time.Second, write: 10 * time.Second}

// maxEntities bounds what a device may announce.
const maxEntities = 2000

// dialFunc opens the TCP connection (net.Dialer in production).
type dialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// connParams says where and how to connect. A nil Key means plain text.
type connParams struct {
	Host     string
	Port     int
	Key      []byte
	Password string
}

func (p connParams) addr() string { return net.JoinHostPort(p.Host, strconv.Itoa(p.Port)) }

// client is one open API connection after the set-up exchange.
type client struct {
	conn wireConn
	tm   timing

	wmu sync.Mutex // writes

	hello    helloResponse
	info     deviceInfo
	entities []entityInfo

	imgMu   sync.Mutex // one camera request at a time
	imgLock sync.Mutex // guards the fields below
	imgBuf  []byte
	imgDone chan []byte
	imgKey  uint32
}

// dialClient connects and runs the whole set-up: hello, device info, the
// identity check (expectMAC, when given, must match the MAC the device
// reports; a device that reports none fails the check), optional password,
// entity list and the state subscription. The password is sent only after
// the identity check. On success the device
// starts sending states; run reads them.
func dialClient(ctx context.Context, p connParams, expectMAC string, dial dialFunc, tm timing) (*client, error) {
	ctx, cancel := context.WithTimeout(ctx, tm.setup)
	defer cancel()
	nc, err := dial(ctx, "tcp", p.addr())
	if err != nil {
		return nil, err
	}
	// The deadline also bounds every read and write of the set-up.
	deadline := time.Now().Add(tm.setup)
	_ = nc.SetDeadline(deadline)
	stop := context.AfterFunc(ctx, func() { nc.Close() })
	defer stop()

	var wc wireConn
	if p.Key != nil {
		n, err := noiseClient(nc, p.Key)
		if err != nil {
			nc.Close()
			return nil, err // EOF or a reset during the handshake is a plain connection error
		}
		wc = n
	} else {
		wc = newPlainConn(nc)
	}
	c := &client{conn: wc, tm: tm}
	if err := c.setup(p, expectMAC); err != nil {
		wc.Close()
		if ctx.Err() != nil {
			err = ctx.Err()
		}
		return nil, err
	}
	_ = nc.SetDeadline(time.Time{})
	return c, nil
}

func (c *client) send(typ uint32, data []byte) error {
	c.wmu.Lock()
	defer c.wmu.Unlock()
	_ = c.conn.setWriteDeadline(time.Now().Add(c.tm.write))
	return c.conn.send(typ, data)
}

// handleCommon answers what any message loop must answer; it reports whether
// m was such a message.
func (c *client) handleCommon(typ uint32) (handled bool, err error) {
	switch typ {
	case msgPingRequest:
		return true, c.send(msgPingResponse, nil)
	case msgPingResponse:
		return true, nil
	case msgDisconnectRequest:
		_ = c.send(msgDisconnectResponse, nil)
		return true, io.EOF
	case msgDisconnectResponse:
		return true, io.EOF
	}
	return false, nil
}

// await reads messages until fn reports done.
func (c *client) await(fn func(typ uint32, data []byte) (done bool, err error)) error {
	for {
		typ, data, err := c.conn.recv()
		if err != nil {
			return err
		}
		if handled, err := c.handleCommon(typ); err != nil {
			return err
		} else if handled {
			continue
		}
		if done, err := fn(typ, data); err != nil || done {
			return err
		}
	}
}

func (c *client) setup(p connParams, expectMAC string) error {
	if err := c.send(msgHelloRequest, encodeHello("HomeSphere")); err != nil {
		return err
	}
	if err := c.await(func(typ uint32, data []byte) (bool, error) {
		if typ != msgHelloResponse {
			return false, nil
		}
		h, err := decodeHello(data)
		c.hello = h
		return true, err
	}); err != nil {
		return err
	}
	if err := c.send(msgDeviceInfoRequest, nil); err != nil {
		return err
	}
	if err := c.await(func(typ uint32, data []byte) (bool, error) {
		if typ != msgDeviceInfoResponse {
			return false, nil
		}
		d, err := decodeDeviceInfo(data)
		c.info = d
		return true, err
	}); err != nil {
		return err
	}
	if expectMAC != "" && !strings.EqualFold(strings.TrimSpace(expectMAC), strings.TrimSpace(c.info.MAC)) {
		return errWrongDevice // also when the device reports no MAC: fail closed
	}
	if c.info.UsesPassword && p.Password == "" {
		return errInvalidPassword
	}
	if p.Password != "" {
		if err := c.send(msgConnectRequest, encodeConnect(p.Password)); err != nil {
			return err
		}
		if err := c.await(func(typ uint32, data []byte) (bool, error) {
			if typ != msgConnectResponse {
				return false, nil
			}
			bad, err := decodeConnect(data)
			if err == nil && bad {
				err = errInvalidPassword
			}
			return true, err
		}); err != nil {
			return err
		}
	}
	if err := c.send(msgListEntitiesRequest, nil); err != nil {
		return err
	}
	if err := c.await(func(typ uint32, data []byte) (bool, error) {
		if typ == msgListEntitiesDone {
			return true, nil
		}
		e, ok, err := decodeInfo(typ, data)
		if err != nil || !ok {
			return false, nil // an entity this plugin cannot read is left out
		}
		if len(c.entities) >= maxEntities {
			return false, fmt.Errorf("%w: too many entities", errProtocol)
		}
		c.entities = append(c.entities, e)
		return false, nil
	}); err != nil {
		return err
	}
	return c.send(msgSubscribeStates, nil)
}

// run reads states until the connection ends or ctx is cancelled and calls
// onState for each. It sends keep-alive pings. The returned error says why
// the connection ended (io.EOF: the device said goodbye).
func (c *client) run(ctx context.Context, onState func(entityState)) error {
	stop := context.AfterFunc(ctx, func() { c.conn.Close() })
	defer stop()
	defer c.conn.Close()

	pingDone := make(chan struct{})
	defer close(pingDone)
	go func() {
		t := time.NewTicker(c.tm.pingEvery)
		defer t.Stop()
		for {
			select {
			case <-pingDone:
				return
			case <-t.C:
				if err := c.send(msgPingRequest, nil); err != nil {
					c.conn.Close()
					return
				}
			}
		}
	}()

	for {
		_ = c.conn.setReadDeadline(time.Now().Add(3 * c.tm.pingEvery))
		typ, data, err := c.conn.recv()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return err
		}
		if handled, err := c.handleCommon(typ); err != nil {
			return err
		} else if handled {
			continue
		}
		if typ == msgCameraImageResponse {
			c.cameraChunk(data)
			continue
		}
		if st, ok, err := decodeState(typ, data); ok && err == nil {
			onState(st)
		}
	}
}

func (c *client) close() { c.conn.Close() }

// maxImage is the largest camera image accepted.
const maxImage = 4 << 20

func (c *client) cameraChunk(data []byte) {
	var key uint32
	var chunk []byte
	var done bool
	if fields(data, func(f field) error {
		switch {
		case f.num == 1 && f.isFixed32():
			key = f.u32()
		case f.num == 2 && f.isBytes():
			chunk = f.raw
		case f.num == 3 && f.isVarint():
			done = f.bool()
		}
		return nil
	}) != nil {
		return
	}
	c.imgLock.Lock()
	defer c.imgLock.Unlock()
	if c.imgDone == nil || key != c.imgKey {
		return // nobody asked (ESPHome keeps streaming for a while)
	}
	if len(c.imgBuf)+len(chunk) > maxImage {
		c.imgBuf = nil
		c.imgDone <- nil
		c.imgDone = nil
		return
	}
	c.imgBuf = append(c.imgBuf, chunk...)
	if done {
		c.imgDone <- c.imgBuf
		c.imgDone, c.imgBuf = nil, nil
	}
}

// image asks the camera for one picture.
func (c *client) image(ctx context.Context, key uint32) ([]byte, error) {
	c.imgMu.Lock()
	defer c.imgMu.Unlock()
	ch := make(chan []byte, 1)
	c.imgLock.Lock()
	c.imgDone, c.imgKey, c.imgBuf = ch, key, nil
	c.imgLock.Unlock()
	defer func() {
		c.imgLock.Lock()
		c.imgDone, c.imgBuf = nil, nil
		c.imgLock.Unlock()
	}()
	if err := c.send(msgCameraImageRequest, new(writer).boolean(1, true).bytes()); err != nil {
		return nil, err
	}
	select {
	case img := <-ch:
		if len(img) == 0 {
			return nil, errors.New("no image")
		}
		return img, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-time.After(8 * time.Second):
		return nil, errors.New("camera did not answer")
	}
}
