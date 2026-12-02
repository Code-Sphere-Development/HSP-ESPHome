package main

import (
	"bytes"
	"encoding/hex"
	"testing"
)

// Known-answer test: the vectors come from the python "noiseprotocol"
// package (the one aioesphomeapi uses) with fixed ephemeral keys, psk
// 00 01 .. 1f, and the ESPHome prologue.
const (
	katM1   = "7b4e909bbe7ffe44c465a220037d608ee35897d31ef972f07f74892cb0f73f13d1bc1a38b6793685dc7e2ffdf8ea0933"
	katM2   = "0faa684ed28867b97f4a6a2dee5df8ce974e76b7018e3f22a1c4cf2678570f207336b95933b321b1ae86673f689f5c9f"
	katR2I  = "b12f5798e835ed609e4e37a30fb0a34f1ebd216b8db26066900f16ba304fad6a15"
	katI2R  = "6048e4b82277d32d57fabae62c1dc27a6597d2ce9350e858da7f0558a005cb42e1"
	katR2I2 = "347444ceeff59718fc4d67d519b3fe0516e899002ecb"
)

func katPSK() []byte {
	k := make([]byte, 32)
	for i := range k {
		k[i] = byte(i)
	}
	return k
}

func TestNoiseKnownAnswer(t *testing.T) {
	in, err := newInitiator(katPSK(), bytes.NewReader(bytes.Repeat([]byte{0x11}, 32)))
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(in.message1(katPSK())); got != katM1 {
		t.Fatalf("message 1 = %s\nwant       %s", got, katM1)
	}
	m2, _ := hex.DecodeString(katM2)
	send, recv, err := in.readMessage2(m2)
	if err != nil {
		t.Fatal(err)
	}
	if got := hex.EncodeToString(send.encrypt(nil, []byte("hello from client"))); got != katI2R {
		t.Errorf("initiator->responder = %s, want %s", got, katI2R)
	}
	ct, _ := hex.DecodeString(katR2I)
	if pt, err := recv.decrypt(nil, ct); err != nil || string(pt) != "hello from device" {
		t.Errorf("responder->initiator = %q, %v", pt, err)
	}
	ct, _ = hex.DecodeString(katR2I2)
	if pt, err := recv.decrypt(nil, ct); err != nil || string(pt) != "second" {
		t.Errorf("second message = %q, %v (counter must advance)", pt, err)
	}
}

func TestNoiseWrongKey(t *testing.T) {
	other := bytes.Repeat([]byte{7}, 32)
	in, _ := newInitiator(other, bytes.NewReader(bytes.Repeat([]byte{0x11}, 32)))
	in.message1(other)
	m2, _ := hex.DecodeString(katM2) // answered with the other key
	if _, _, err := in.readMessage2(m2); err != errNoiseMAC {
		t.Errorf("err = %v, want errNoiseMAC", err)
	}
}

func TestNoiseBadInput(t *testing.T) {
	if _, err := newInitiator(make([]byte, 31), bytes.NewReader(make([]byte, 64))); err == nil {
		t.Error("short key accepted")
	}
	in, _ := newInitiator(katPSK(), bytes.NewReader(bytes.Repeat([]byte{0x11}, 32)))
	in.message1(katPSK())
	if _, _, err := in.readMessage2(make([]byte, 10)); err == nil {
		t.Error("short reply accepted")
	}
	// all-zero public key: the DH result is all zero and must be refused
	if _, _, err := in.readMessage2(make([]byte, 48)); err == nil {
		t.Error("low-order point accepted")
	}
}
