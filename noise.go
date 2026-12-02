package main

import (
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"io"

	"golang.org/x/crypto/chacha20poly1305"
)

// Noise_NNpsk0_25519_ChaChaPoly_SHA256, the handshake of the ESPHome API
// encryption (Noise Protocol Framework revision 34), implemented here for
// the initiator side only:
//
//	NNpsk0:
//	  -> psk, e
//	  <- e, ee
//
// ESPHome uses the prologue "NoiseAPIInit\0\0" and the 32 byte "api
// encryption key" (base64 in the YAML) as the pre-shared key.

const (
	noiseProtocolName = "Noise_NNpsk0_25519_ChaChaPoly_SHA256"
	noisePrologue     = "NoiseAPIInit\x00\x00"
	noiseKeyLen       = 32
	noiseTagLen       = 16
)

var errNoiseMAC = errors.New("noise: authentication failed")

// cipherState is a ChaCha20-Poly1305 key with the message counter as nonce.
type cipherState struct {
	aead cipher.AEAD
	n    uint64
}

func newCipherState(key []byte) (*cipherState, error) {
	a, err := chacha20poly1305.New(key)
	if err != nil {
		return nil, err
	}
	return &cipherState{aead: a}, nil
}

// nonce is 32 zero bits followed by the counter, little endian.
func (c *cipherState) nonce() []byte {
	var n [12]byte
	binary.LittleEndian.PutUint64(n[4:], c.n)
	return n[:]
}

func (c *cipherState) encrypt(ad, plain []byte) []byte {
	out := c.aead.Seal(nil, c.nonce(), plain, ad)
	c.n++
	return out
}

func (c *cipherState) decrypt(ad, ct []byte) ([]byte, error) {
	out, err := c.aead.Open(nil, c.nonce(), ct, ad)
	if err != nil {
		return nil, errNoiseMAC
	}
	c.n++
	return out, nil
}

// symmetricState is the running handshake hash and chaining key; before the
// first MixKey it has no cipher key and encrypts nothing.
type symmetricState struct {
	ck, h [sha256.Size]byte
	cs    *cipherState
}

func newSymmetricState(name string) *symmetricState {
	s := &symmetricState{}
	if len(name) <= sha256.Size {
		copy(s.h[:], name)
	} else {
		s.h = sha256.Sum256([]byte(name))
	}
	s.ck = s.h
	return s
}

func (s *symmetricState) mixHash(data []byte) {
	h := sha256.New()
	h.Write(s.h[:])
	h.Write(data)
	h.Sum(s.h[:0])
}

// hkdf is the Noise HKDF with HMAC-SHA256 and 2 or 3 outputs.
func hkdf(ck, ikm []byte, outputs int) (o1, o2, o3 []byte) {
	mac := func(key []byte, parts ...[]byte) []byte {
		m := hmac.New(sha256.New, key)
		for _, p := range parts {
			m.Write(p)
		}
		return m.Sum(nil)
	}
	tmp := mac(ck, ikm)
	o1 = mac(tmp, []byte{1})
	o2 = mac(tmp, o1, []byte{2})
	if outputs == 3 {
		o3 = mac(tmp, o2, []byte{3})
	}
	return o1, o2, o3
}

func (s *symmetricState) setKey(k []byte) {
	cs, err := newCipherState(k) // k is 32 bytes: cannot fail
	if err != nil {
		panic(err)
	}
	s.cs = cs
}

func (s *symmetricState) mixKey(ikm []byte) {
	ck, k, _ := hkdf(s.ck[:], ikm, 2)
	copy(s.ck[:], ck)
	s.setKey(k)
}

func (s *symmetricState) mixKeyAndHash(ikm []byte) {
	ck, th, k := hkdf(s.ck[:], ikm, 3)
	copy(s.ck[:], ck)
	s.mixHash(th)
	s.setKey(k)
}

func (s *symmetricState) encryptAndHash(plain []byte) []byte {
	if s.cs == nil {
		s.mixHash(plain)
		return plain
	}
	ct := s.cs.encrypt(s.h[:], plain)
	s.mixHash(ct)
	return ct
}

func (s *symmetricState) decryptAndHash(ct []byte) ([]byte, error) {
	if s.cs == nil {
		s.mixHash(ct)
		return ct, nil
	}
	plain, err := s.cs.decrypt(s.h[:], ct)
	if err != nil {
		return nil, err
	}
	s.mixHash(ct)
	return plain, nil
}

// split derives the two transport keys: the first one encrypts what the
// initiator sends.
func (s *symmetricState) split() (send, recv *cipherState, err error) {
	k1, k2, _ := hkdf(s.ck[:], nil, 2)
	if send, err = newCipherState(k1); err != nil {
		return nil, nil, err
	}
	if recv, err = newCipherState(k2); err != nil {
		return nil, nil, err
	}
	return send, recv, nil
}

// initiator is the client side of the handshake.
type initiator struct {
	ss *symmetricState
	e  *ecdh.PrivateKey
}

// newInitiator starts a handshake with the 32 byte pre-shared key. rand
// supplies the ephemeral key (crypto/rand in production).
func newInitiator(psk []byte, rand io.Reader) (*initiator, error) {
	if len(psk) != noiseKeyLen {
		return nil, errors.New("noise: the key must have 32 bytes")
	}
	var seed [32]byte
	if _, err := io.ReadFull(rand, seed[:]); err != nil {
		return nil, err
	}
	e, err := ecdh.X25519().NewPrivateKey(seed[:])
	if err != nil {
		return nil, err
	}
	ss := newSymmetricState(noiseProtocolName)
	ss.mixHash([]byte(noisePrologue))
	return &initiator{ss: ss, e: e}, nil
}

// message1 is "psk, e" with an empty payload: 32 + 16 bytes.
func (i *initiator) message1(psk []byte) []byte {
	i.ss.mixKeyAndHash(psk)
	pub := i.e.PublicKey().Bytes()
	i.ss.mixHash(pub)
	i.ss.mixKey(pub)
	return append(append([]byte{}, pub...), i.ss.encryptAndHash(nil)...)
}

// readMessage2 handles "e, ee" and returns the transport ciphers.
func (i *initiator) readMessage2(msg []byte) (send, recv *cipherState, err error) {
	if len(msg) != 32+noiseTagLen {
		return nil, nil, errors.New("noise: handshake reply has the wrong length")
	}
	re, err := ecdh.X25519().NewPublicKey(msg[:32])
	if err != nil {
		return nil, nil, err
	}
	i.ss.mixHash(msg[:32])
	i.ss.mixKey(msg[:32])
	dh, err := i.e.ECDH(re)
	if err != nil {
		return nil, nil, err
	}
	i.ss.mixKey(dh)
	if _, err := i.ss.decryptAndHash(msg[32:]); err != nil {
		return nil, nil, err
	}
	return i.ss.split()
}
