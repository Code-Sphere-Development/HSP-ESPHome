package main

import (
	"encoding/binary"
	"errors"
	"math"
)

// Minimal protobuf wire format (proto3), enough for the ESPHome native API.
// The field numbers come from ESPHome's public api.proto; only the messages
// and fields this plugin uses are implemented. Unknown fields are skipped.

var errWire = errors.New("malformed protobuf message")

// Wire types.
const (
	wtVarint  = 0
	wtFixed64 = 1
	wtBytes   = 2
	wtFixed32 = 5
)

// field is one decoded field: v holds varint and fixed values, raw the
// payload of a length-delimited field.
type field struct {
	num int
	wt  int
	v   uint64
	raw []byte
}

func (f field) bool() bool      { return f.v != 0 }
func (f field) str() string     { return string(f.raw) }
func (f field) f32() float32    { return math.Float32frombits(uint32(f.v)) }
func (f field) u32() uint32     { return uint32(f.v) }
func (f field) i32() int32      { return int32(f.v) }
func (f field) isBytes() bool   { return f.wt == wtBytes }
func (f field) isVarint() bool  { return f.wt == wtVarint }
func (f field) isFixed32() bool { return f.wt == wtFixed32 }

// fields decodes every field of b and calls fn for each; it stops at the
// first error. fn may keep f.raw (a sub-slice of b).
func fields(b []byte, fn func(f field) error) error {
	for len(b) > 0 {
		tag, n := binary.Uvarint(b)
		if n <= 0 || tag>>3 == 0 || tag>>3 > math.MaxInt32 {
			return errWire
		}
		b = b[n:]
		f := field{num: int(tag >> 3), wt: int(tag & 7)}
		switch f.wt {
		case wtVarint:
			v, n := binary.Uvarint(b)
			if n <= 0 {
				return errWire
			}
			f.v, b = v, b[n:]
		case wtFixed64:
			if len(b) < 8 {
				return errWire
			}
			f.v, b = binary.LittleEndian.Uint64(b), b[8:]
		case wtFixed32:
			if len(b) < 4 {
				return errWire
			}
			f.v, b = uint64(binary.LittleEndian.Uint32(b)), b[4:]
		case wtBytes:
			l, n := binary.Uvarint(b)
			if n <= 0 || l > uint64(len(b)-n) {
				return errWire
			}
			f.raw, b = b[n:n+int(l)], b[n+int(l):]
		default:
			return errWire
		}
		if err := fn(f); err != nil {
			return err
		}
	}
	return nil
}

// writer builds a message. Like proto3 it omits zero values for the plain
// setters; the has* helpers always write (they carry presence).
type writer struct{ b []byte }

func (w *writer) tag(num, wt int) { w.b = binary.AppendUvarint(w.b, uint64(num)<<3|uint64(wt)) }

func (w *writer) uint(num int, v uint64) *writer {
	if v != 0 {
		w.tag(num, wtVarint)
		w.b = binary.AppendUvarint(w.b, v)
	}
	return w
}

func (w *writer) boolean(num int, v bool) *writer {
	if v {
		w.uint(num, 1)
	}
	return w
}

func (w *writer) fixed32(num int, v uint32) *writer {
	w.tag(num, wtFixed32) // the entity key: written even when 0
	w.b = binary.LittleEndian.AppendUint32(w.b, v)
	return w
}

func (w *writer) float(num int, v float32) *writer {
	w.tag(num, wtFixed32)
	w.b = binary.LittleEndian.AppendUint32(w.b, math.Float32bits(v))
	return w
}

func (w *writer) str(num int, s string) *writer {
	if s != "" {
		w.tag(num, wtBytes)
		w.b = binary.AppendUvarint(w.b, uint64(len(s)))
		w.b = append(w.b, s...)
	}
	return w
}

// strAlways writes the string even when empty (a command that sets "").
func (w *writer) strAlways(num int, s string) *writer {
	w.tag(num, wtBytes)
	w.b = binary.AppendUvarint(w.b, uint64(len(s)))
	w.b = append(w.b, s...)
	return w
}

func (w *writer) bytes() []byte { return w.b }
