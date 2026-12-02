package main

import (
	"bufio"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"time"
)

// Errors of the connection set-up. The handler turns them into the error
// codes of the UI and into availability reasons.
var (
	errRequiresEncryption = errors.New("the device requires encryption")
	errPlaintextDevice    = errors.New("the device does not use encryption")
	errInvalidKey         = errors.New("the encryption key is wrong")
	errInvalidPassword    = errors.New("the API password is wrong")
	errBadKeyFormat       = errors.New("the encryption key is not 32 bytes of base64")
	errProtocol           = errors.New("protocol error")
	errWrongDevice        = errors.New("another device answers at this address")
)

// Frame size limits. The encrypted frame length is 16 bits wide.
const (
	maxPlainMessage = 1 << 20
	maxNoiseData    = 0xffff - 4 - noiseTagLen // message data of one encrypted frame
)

// wireConn exchanges whole API messages (type and protobuf payload).
type wireConn interface {
	send(typ uint32, data []byte) error
	recv() (typ uint32, data []byte, err error)
	setReadDeadline(t time.Time) error
	setWriteDeadline(t time.Time) error
	Close() error
}

// plainConn is the unencrypted framing: 0x00, varint length, varint type,
// payload.
type plainConn struct {
	c net.Conn
	r *bufio.Reader
}

func newPlainConn(c net.Conn) *plainConn { return &plainConn{c: c, r: bufio.NewReader(c)} }

func (p *plainConn) send(typ uint32, data []byte) error {
	buf := make([]byte, 0, len(data)+12)
	buf = append(buf, 0)
	buf = binary.AppendUvarint(buf, uint64(len(data)))
	buf = binary.AppendUvarint(buf, uint64(typ))
	buf = append(buf, data...)
	_, err := p.c.Write(buf)
	return err
}

func (p *plainConn) recv() (uint32, []byte, error) {
	pre, err := p.r.ReadByte()
	if err != nil {
		return 0, nil, err
	}
	switch pre {
	case 0:
	case 1:
		return 0, nil, errRequiresEncryption
	default:
		return 0, nil, fmt.Errorf("%w: invalid preamble %#x", errProtocol, pre)
	}
	l, err := binary.ReadUvarint(p.r)
	if err != nil {
		return 0, nil, err
	}
	typ, err := binary.ReadUvarint(p.r)
	if err != nil {
		return 0, nil, err
	}
	if l > maxPlainMessage || typ > 0xffff {
		return 0, nil, fmt.Errorf("%w: message too large", errProtocol)
	}
	data := make([]byte, l)
	if _, err := io.ReadFull(p.r, data); err != nil {
		return 0, nil, err
	}
	return uint32(typ), data, nil
}

func (p *plainConn) setReadDeadline(t time.Time) error  { return p.c.SetReadDeadline(t) }
func (p *plainConn) setWriteDeadline(t time.Time) error { return p.c.SetWriteDeadline(t) }
func (p *plainConn) Close() error                       { return p.c.Close() }

// noiseConn is the encrypted framing: 0x01, 16 bit length, then the
// ChaCha20-Poly1305 ciphertext of (16 bit type, 16 bit length, payload).
type noiseConn struct {
	c          net.Conn
	r          *bufio.Reader
	enc, dec   *cipherState
	serverName string
	serverMAC  string
}

func (n *noiseConn) readFrame() ([]byte, error) {
	var h [3]byte
	if _, err := io.ReadFull(n.r, h[:]); err != nil {
		return nil, err
	}
	switch h[0] {
	case 1:
	case 0:
		return nil, errPlaintextDevice
	default:
		return nil, fmt.Errorf("%w: invalid marker %#x", errProtocol, h[0])
	}
	f := make([]byte, int(h[1])<<8|int(h[2]))
	if _, err := io.ReadFull(n.r, f); err != nil {
		return nil, err
	}
	return f, nil
}

func (n *noiseConn) writeFrame(payload []byte) error {
	buf := make([]byte, 0, len(payload)+3)
	buf = append(buf, 1, byte(len(payload)>>8), byte(len(payload)))
	buf = append(buf, payload...)
	_, err := n.c.Write(buf)
	return err
}

func (n *noiseConn) send(typ uint32, data []byte) error {
	if len(data) > maxNoiseData || typ > 0xffff {
		return fmt.Errorf("%w: message too large", errProtocol)
	}
	pt := make([]byte, 0, len(data)+4)
	pt = append(pt, byte(typ>>8), byte(typ), byte(len(data)>>8), byte(len(data)))
	pt = append(pt, data...)
	return n.writeFrame(n.enc.encrypt(nil, pt))
}

func (n *noiseConn) recv() (uint32, []byte, error) {
	f, err := n.readFrame()
	if err != nil {
		return 0, nil, err
	}
	pt, err := n.dec.decrypt(nil, f)
	if err != nil {
		return 0, nil, err
	}
	if len(pt) < 4 {
		return 0, nil, fmt.Errorf("%w: message too short", errProtocol)
	}
	l := int(pt[2])<<8 | int(pt[3])
	if l > len(pt)-4 {
		return 0, nil, fmt.Errorf("%w: message length", errProtocol)
	}
	return uint32(pt[0])<<8 | uint32(pt[1]), pt[4 : 4+l], nil
}

func (n *noiseConn) setReadDeadline(t time.Time) error  { return n.c.SetReadDeadline(t) }
func (n *noiseConn) setWriteDeadline(t time.Time) error { return n.c.SetWriteDeadline(t) }
func (n *noiseConn) Close() error                       { return n.c.Close() }

// decodeKey decodes the base64 "api encryption key" of the YAML.
func decodeKey(s string) ([]byte, error) {
	k, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(k) != noiseKeyLen {
		return nil, errBadKeyFormat
	}
	return k, nil
}

// noiseClient runs the encryption handshake on c: an empty "hello" frame and
// the first handshake message go out together, the device answers with its
// hello (protocol, name, MAC) and the second handshake message. The caller
// has set the deadlines.
func noiseClient(c net.Conn, psk []byte) (*noiseConn, error) {
	in, err := newInitiator(psk, rand.Reader)
	if err != nil {
		return nil, err
	}
	n := &noiseConn{c: c, r: bufio.NewReader(c)}
	hs := append([]byte{0}, in.message1(psk)...)
	out := []byte{1, 0, 0, 1, byte(len(hs) >> 8), byte(len(hs))} // empty hello frame, handshake frame header
	out = append(out, hs...)
	if _, err := c.Write(out); err != nil {
		return nil, err
	}
	hello, err := n.readFrame()
	if err != nil {
		return nil, err
	}
	if len(hello) == 0 || hello[0] != 1 {
		return nil, fmt.Errorf("%w: unknown encryption protocol", errProtocol)
	}
	// name\0mac\0 follow the protocol byte (the MAC since ESPHome 2025.4)
	parts := strings.Split(string(hello[1:]), "\x00")
	if len(parts) >= 2 {
		n.serverName = parts[0]
	}
	if len(parts) >= 3 {
		n.serverMAC = parts[1]
	}
	reply, err := n.readFrame()
	if err != nil {
		return nil, err
	}
	if len(reply) == 0 {
		return nil, fmt.Errorf("%w: empty handshake reply", errProtocol)
	}
	if reply[0] != 0 {
		if string(reply[1:]) == "Handshake MAC failure" {
			return nil, errInvalidKey
		}
		return nil, fmt.Errorf("%w: handshake refused", errProtocol)
	}
	send, recv, err := in.readMessage2(reply[1:])
	if err != nil {
		if errors.Is(err, errNoiseMAC) {
			return nil, errInvalidKey
		}
		return nil, fmt.Errorf("%w: %v", errProtocol, err)
	}
	n.enc, n.dec = send, recv
	return n, nil
}
