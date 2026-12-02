package main

import (
	"math"
	"testing"
)

func fieldMap(t *testing.T, b []byte) map[int]field {
	t.Helper()
	m := map[int]field{}
	if err := fields(b, func(f field) error { m[f.num] = f; return nil }); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestWireRoundTrip(t *testing.T) {
	b := new(writer).uint(1, 300).boolean(2, true).boolean(3, false).fixed32(4, 0xdeadbeef).float(5, 1.5).str(6, "héllo").str(7, "").strAlways(8, "").bytes()
	m := fieldMap(t, b)
	if m[1].v != 300 || !m[2].bool() || m[4].u32() != 0xdeadbeef || m[5].f32() != 1.5 || m[6].str() != "héllo" {
		t.Errorf("fields = %+v", m)
	}
	if _, ok := m[3]; ok {
		t.Error("false boolean written")
	}
	if _, ok := m[7]; ok {
		t.Error("empty string written")
	}
	if f, ok := m[8]; !ok || len(f.raw) != 0 {
		t.Error("strAlways did not write")
	}
}

func TestWireMalformed(t *testing.T) {
	for name, b := range map[string][]byte{
		"truncated varint": {0x08, 0x80},
		"truncated bytes":  {0x0a, 0x05, 'a'},
		"truncated fixed":  {0x0d, 1, 2},
		"field zero":       {0x00, 0x01},
		"group":            {0x0b},
		"huge length":      {0x0a, 0xff, 0xff, 0xff, 0xff, 0x0f},
	} {
		if err := fields(b, func(field) error { return nil }); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// unknown fields are skipped, not errors
	if err := fields(new(writer).uint(99, 1).str(100, "x").bytes(), func(field) error { return nil }); err != nil {
		t.Error(err)
	}
}

func TestPackedEnums(t *testing.T) {
	packed := new(writer).tag2(7, []byte{0, 2, 3, 0xff, 0x01}).bytes()
	var got []uint32
	fields(packed, func(f field) error { got = appendEnums(got, f); return nil })
	if len(got) != 4 || got[0] != 0 || got[3] != 255 {
		t.Errorf("packed = %v", got)
	}
	unpacked := new(writer).uint(7, 3).uint(7, 2).bytes()
	got = nil
	fields(unpacked, func(f field) error { got = appendEnums(got, f); return nil })
	if len(got) != 2 || got[0] != 3 {
		t.Errorf("unpacked = %v", got)
	}
}

func TestDecodeInfoAndState(t *testing.T) {
	// light: legacy fields numbered by declaration, not by kind
	m := entMsg(15, 0x11223344, "lamp", "Lamp", func(w *writer) {
		w.tag2(12, []byte{3, 11}).float(9, 153).float(10, 370).str(11, "Rainbow").boolean(13, true).str(14, "mdi:lamp").uint(15, 2).uint(16, 7)
	})
	e, ok, err := decodeInfo(m.typ, m.data)
	if err != nil || !ok || e.Kind != kLight || e.Key != 0x11223344 || e.ObjectID != "lamp" || len(e.ColorModes) != 2 ||
		e.MinMireds != 153 || e.Effects[0] != "Rainbow" || !e.Disabled || e.Icon != "mdi:lamp" || e.Category != catDiagnostic || e.DeviceID != 7 {
		t.Errorf("light = %+v ok=%v err=%v", e, ok, err)
	}
	// camera numbers disabled/icon the other way round
	m = entMsg(43, 5, "cam", "Cam", func(w *writer) { w.boolean(5, true).str(6, "mdi:cam") })
	if e, _, _ := decodeInfo(m.typ, m.data); !e.Disabled || e.Icon != "mdi:cam" {
		t.Errorf("camera = %+v", e)
	}
	if _, ok, _ := decodeInfo(999, nil); ok {
		t.Error("unknown type accepted")
	}
	s, ok, err := decodeState(24, stateMsg(24, 9, func(w *writer) { w.boolean(2, true).float(3, 0.5).float(8, 250).uint(11, 11) }).data)
	if err != nil || !ok || s.Key != 9 || !s.On || s.Brightness != 0.5 || s.ColorTemp != 250 || s.ColorMode != 11 {
		t.Errorf("state = %+v", s)
	}
	if _, ok, _ := decodeState(1, nil); ok {
		t.Error("hello decoded as state")
	}
	h, _ := decodeHello(new(writer).uint(1, 1).uint(2, 10).str(3, "x").str(4, "n").bytes())
	if h.Major != 1 || h.Minor != 10 || h.Name != "n" {
		t.Errorf("hello = %+v", h)
	}
	di, _ := decodeDeviceInfo(new(writer).str(2, "n").str(3, "AA").tag2(20, new(writer).uint(1, 4).str(2, "Sub").bytes()).bytes())
	if di.Name != "n" || len(di.SubDevices) != 1 || di.SubDevices[0].Name != "Sub" {
		t.Errorf("device info = %+v", di)
	}
	_ = math.Pi
}
