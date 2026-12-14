package main

import (
	"encoding/json"
	"math"
	"strings"
	"testing"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

func infoOf(t *testing.T, m frameMsg) entityInfo {
	t.Helper()
	e, ok, err := decodeInfo(m.typ, m.data)
	if !ok || err != nil {
		t.Fatalf("decode %d: %v", m.typ, err)
	}
	return e
}

func stateOf(t *testing.T, m frameMsg) entityState {
	t.Helper()
	s, ok, err := decodeState(m.typ, m.data)
	if !ok || err != nil {
		t.Fatalf("decode state %d: %v", m.typ, err)
	}
	return s
}

func modelOf(t *testing.T, locale string, msgs ...frameMsg) *model {
	t.Helper()
	var ents []entityInfo
	for _, m := range msgs {
		ents = append(ents, infoOf(t, m))
	}
	return buildModel("esphome-aabbccddee01", deviceInfo{Name: "node1", FriendlyName: "Node One", MAC: "AA:BB:CC:DD:EE:01", Model: "esp32dev"}, ents, locale)
}

func capOf(t *testing.T, m *model, suffix string) pluginsdk.Capability {
	t.Helper()
	for _, c := range m.dev.Capabilities {
		if strings.HasSuffix(c.ExternalID, suffix) {
			return c
		}
	}
	t.Fatalf("no capability %s in %+v", suffix, m.dev.Capabilities)
	return pluginsdk.Capability{}
}

func jsonOf(v map[string]any) string { b, _ := json.Marshal(v); return string(b) }

func TestModelDevice(t *testing.T) {
	m := modelOf(t, "de", entMsg(17, 1, "relay", "Relay", nil))
	d := m.dev
	if d.ExternalID != "esphome-aabbccddee01" || d.Name != "Node One" || d.Manufacturer != "ESPHome" || d.Model != "esp32dev" {
		t.Errorf("device = %+v", d)
	}
	if len(d.Identifiers) != 2 || d.Identifiers[0] != (pluginsdk.Identifier{Kind: "mac", Value: "aa:bb:cc:dd:ee:01"}) {
		t.Errorf("identifiers = %+v", d.Identifiers)
	}
	if deviceIDFor("", "My Node") != "esphome-my_node" {
		t.Error(deviceIDFor("", "My Node"))
	}
}

func TestModelSimpleKinds(t *testing.T) {
	m := modelOf(t, "en",
		entMsg(12, 1, "door", "Door", func(w *writer) { w.str(5, "door") }),
		entMsg(16, 2, "temp", "Temperature", func(w *writer) { w.str(6, "°C").uint(7, 1).str(9, "temperature").uint(10, 1) }),
		entMsg(17, 3, "plug", "Plug", func(w *writer) { w.str(9, "outlet") }),
		entMsg(18, 4, "ts", "Updated", func(w *writer) { w.str(8, "timestamp") }),
		entMsg(49, 5, "offset", "Offset", func(w *writer) { w.float(6, -5).float(7, 5).float(8, 0.5).str(11, "K") }),
		entMsg(52, 6, "mode", "Mode", func(w *writer) { w.str(6, "off").str(6, "boost") }),
		entMsg(61, 7, "restart", "Restart", nil),
		entMsg(58, 8, "bolt", "Bolt", func(w *writer) { w.boolean(9, true) }),
		entMsg(107, 9, "btn", "Button", func(w *writer) { w.str(9, "press").str(9, "long_press") }),
		entMsg(43, 10, "cam", "Camera", nil),
		entMsg(16, 11, "rssi", "RSSI", func(w *writer) { w.uint(13, catDiagnostic) }),
		entMsg(16, 12, "hidden", "Hidden", func(w *writer) { w.boolean(12, true) }),
	)
	cases := []struct {
		suffix, typ, hint string
		diag              bool
	}{
		{"binary_sensor-00000001", pluginsdk.TypeBinarySensor, "door", false},
		{"sensor-00000002", pluginsdk.TypeSensor, "temperature", false},
		{"switch-00000003", pluginsdk.TypeSwitch, "outlet", false},
		{"text_sensor-00000004", pluginsdk.TypeSensor, "timestamp", false},
		{"number-00000005", pluginsdk.TypeNumber, "", false},
		{"select-00000006", pluginsdk.TypeSelect, "", false},
		{"button-00000007", pluginsdk.TypeButton, "", false},
		{"lock-00000008", pluginsdk.TypeLock, "", false},
		{"event-00000009", pluginsdk.TypeEvent, "", false},
		{"camera-0000000a", pluginsdk.TypeCamera, "", false},
		{"sensor-0000000b", pluginsdk.TypeSensor, "", true},
		{"sensor-0000000c", pluginsdk.TypeSensor, "", true},
	}
	for _, c := range cases {
		got := capOf(t, m, c.suffix)
		if got.Type != c.typ || got.DisplayHint != c.hint || got.Diagnostic != c.diag {
			t.Errorf("%s = %+v", c.suffix, got)
		}
	}
	if a := capOf(t, m, "sensor-00000002").Attributes; a["unit"] != "°C" || a["state_class"] != "measurement" {
		t.Errorf("sensor attrs = %v", a)
	}
	if a := capOf(t, m, "number-00000005").Attributes; a["min"] != -5.0 || a["max"] != 5.0 || a["step"] != 0.5 || a["unit"] != "K" {
		t.Errorf("number attrs = %v", a)
	}
	if a := capOf(t, m, "lock-00000008").Attributes; a["unlatch"] != true {
		t.Errorf("lock attrs = %v", a)
	}
	if a := capOf(t, m, "select-00000006").Attributes; a["value_labels"].(map[string]string)["off"] != "Off" {
		t.Errorf("select attrs = %v", a)
	}
	keys := map[string]bool{}
	for _, c := range m.dev.Capabilities {
		if keys[c.Key] || keys[c.ExternalID] {
			t.Errorf("duplicate key or ID %s / %s", c.Key, c.ExternalID)
		}
		keys[c.Key], keys[c.ExternalID] = true, true
	}
	// the device carries a valid combination of type and display type: the
	// ones used here are listed in the core's captypes.go
	for _, c := range m.dev.Capabilities {
		if c.ConfirmsState != controllable[c.Type] {
			t.Errorf("%s confirms_state = %v", c.Key, c.ConfirmsState)
		}
	}
}

func TestModelDuplicateObjectIDsGetUniqueKeys(t *testing.T) {
	m := modelOf(t, "en", entMsg(16, 1, "same", "A", nil), entMsg(16, 2, "same", "B", nil))
	if m.dev.Capabilities[0].Key == m.dev.Capabilities[1].Key {
		t.Error("keys collide")
	}
}

func TestSensorAndOtherStates(t *testing.T) {
	m := modelOf(t, "en",
		entMsg(16, 1, "temp", "T", func(w *writer) { w.uint(7, 1) }),
		entMsg(12, 2, "bin", "B", nil),
		entMsg(49, 3, "num", "N", nil),
		entMsg(52, 4, "sel", "S", func(w *writer) { w.str(6, "a").str(6, "b") }),
		entMsg(18, 5, "txt", "X", nil),
		entMsg(107, 6, "ev", "E", func(w *writer) { w.str(9, "press") }),
		entMsg(58, 7, "lock", "L", nil),
	)
	check := func(msg frameMsg, id string, avail pluginsdk.Availability, want string) {
		t.Helper()
		rep := m.apply(stateOf(t, msg))
		for _, r := range rep {
			if strings.HasSuffix(r.id, id) {
				if r.avail != avail || (want != "" && jsonOf(r.value) != want) {
					t.Errorf("%s = %v %s, want %v %s", id, r.avail, jsonOf(r.value), avail, want)
				}
				return
			}
		}
		t.Errorf("%s: no report in %+v", id, rep)
	}
	check(stateMsg(25, 1, func(w *writer) { w.float(2, 21.4999) }), "sensor-00000001", pluginsdk.Available, `{"value":21.5}`)
	check(stateMsg(25, 1, func(w *writer) { w.float(2, float32(math.NaN())) }), "sensor-00000001", pluginsdk.Unknown, "")
	check(stateMsg(25, 1, func(w *writer) { w.float(2, 1).boolean(3, true) }), "sensor-00000001", pluginsdk.Unknown, "")
	check(stateMsg(21, 2, func(w *writer) { w.boolean(2, true) }), "binary_sensor-00000002", pluginsdk.Available, `{"on":true}`)
	check(stateMsg(21, 2, nil), "binary_sensor-00000002", pluginsdk.Available, `{"on":false}`)
	check(stateMsg(50, 3, func(w *writer) { w.float(2, 3.25) }), "number-00000003", pluginsdk.Available, `{"value":3.25}`)
	check(stateMsg(53, 4, func(w *writer) { w.str(2, "b") }), "select-00000004", pluginsdk.Available, `{"option":"b"}`)
	check(stateMsg(53, 4, func(w *writer) { w.str(2, "zzz") }), "select-00000004", pluginsdk.Unknown, "")
	check(stateMsg(27, 5, func(w *writer) { w.str(2, "hello") }), "text_sensor-00000005", pluginsdk.Available, `{"value":"hello"}`)
	check(stateMsg(108, 6, func(w *writer) { w.str(2, "press") }), "event-00000006", pluginsdk.Available, `{"event":"press","seq":1}`)
	check(stateMsg(108, 6, func(w *writer) { w.str(2, "press") }), "event-00000006", pluginsdk.Available, `{"event":"press","seq":2}`)
	check(stateMsg(59, 7, func(w *writer) { w.uint(2, 1) }), "lock-00000007", pluginsdk.Available, `{"locked":true,"state":"locked"}`)
	check(stateMsg(59, 7, func(w *writer) { w.uint(2, 3) }), "lock-00000007", pluginsdk.Available, `{"state":"jammed"}`)
	check(stateMsg(59, 7, func(w *writer) { w.uint(2, 4) }), "lock-00000007", pluginsdk.Available, `{"state":"locking"}`)
	check(stateMsg(59, 7, func(w *writer) { w.uint(2, 2) }), "lock-00000007", pluginsdk.Available, `{"locked":false,"state":"unlocked"}`)
	if got := m.apply(entityState{Kind: kSensor, Key: 999}); got != nil {
		t.Errorf("unknown entity reported %+v", got)
	}
	if got := m.apply(entityState{Kind: kSwitch, Key: 1}); got != nil {
		t.Errorf("state of the wrong kind reported %+v", got)
	}
}

func TestLightModel(t *testing.T) {
	m := modelOf(t, "en", entMsg(15, 1, "lamp", "Lamp", func(w *writer) {
		w.tag2(12, []byte{3, 11, 35}).float(9, 153).float(10, 500).str(11, "Rainbow")
	}))
	c := capOf(t, m, "light-00000001")
	if c.Attributes["min_kelvin"] != 2000 || c.Attributes["max_kelvin"] != 6536 {
		t.Errorf("attrs = %v", c.Attributes)
	}
	eff := capOf(t, m, "light-00000001-effect")
	if eff.Type != pluginsdk.TypeSelect || eff.Attributes["options"].([]string)[0] != "None" || eff.Name != "Lamp Effect" {
		t.Errorf("effect = %+v", eff)
	}
	rep := m.apply(stateOf(t, stateMsg(24, 1, func(w *writer) {
		w.boolean(2, true).float(3, 0.5).uint(11, 35).float(4, 1).float(5, 0.5).float(6, 0).str(9, "Rainbow")
	})))
	if jsonOf(rep[0].value) != `{"brightness":50,"color":"#ff8000","on":true}` {
		t.Errorf("state = %s", jsonOf(rep[0].value))
	}
	if jsonOf(rep[1].value) != `{"option":"Rainbow"}` {
		t.Errorf("effect state = %s", jsonOf(rep[1].value))
	}
	rep = m.apply(stateOf(t, stateMsg(24, 1, func(w *writer) { w.boolean(2, true).float(3, 1).uint(11, 11).float(8, 250) })))
	if jsonOf(rep[0].value) != `{"brightness":100,"color_temp":4000,"on":true}` {
		t.Errorf("ct state = %s", jsonOf(rep[0].value))
	}
	if jsonOf(rep[1].value) != `{"option":"None"}` {
		t.Errorf("effect state = %s", jsonOf(rep[1].value))
	}
}

func cmdFields(t *testing.T, m *model, id, name string, args map[string]any) (uint32, map[int]field) {
	t.Helper()
	typ, data, err := m.command(m.dev.ExternalID+"/"+id, name, args)
	if err != nil {
		t.Fatalf("%s %s: %v", id, name, err)
	}
	return typ, fieldMap(t, data)
}

func cmdErr(t *testing.T, m *model, id, name string, args map[string]any) string {
	t.Helper()
	_, _, err := m.command(m.dev.ExternalID+"/"+id, name, args)
	if err == nil {
		t.Fatalf("%s %s accepted", id, name)
	}
	return err.(*pluginsdk.Error).Code
}

func TestLightCommands(t *testing.T) {
	m := modelOf(t, "en",
		entMsg(15, 1, "lamp", "Lamp", func(w *writer) { w.tag2(12, []byte{47}).float(9, 153).float(10, 500).str(11, "Rainbow") }),
		entMsg(15, 2, "plain", "Plain", func(w *writer) { w.tag2(12, []byte{1}) }))
	typ, f := cmdFields(t, m, "light-00000001", "turn_on", nil)
	if typ != msgLightCommand || f[1].u32() != 1 || !f[2].bool() || !f[3].bool() {
		t.Errorf("turn_on = %v %+v", typ, f)
	}
	_, f = cmdFields(t, m, "light-00000001", "set_brightness", map[string]any{"value": 40.0})
	if !f[4].bool() || f[5].f32() != 0.4 || !f[3].bool() {
		t.Errorf("set_brightness = %+v", f)
	}
	_, f = cmdFields(t, m, "light-00000001", "set_brightness", map[string]any{"value": 0.0})
	if _, has := f[3]; has || !f[2].bool() {
		t.Errorf("brightness 0 must switch off: %+v", f)
	}
	_, f = cmdFields(t, m, "light-00000001", "set_color_temp", map[string]any{"kelvin": 4000.0})
	if !f[12].bool() || f[13].f32() != 250 {
		t.Errorf("set_color_temp = %+v", f)
	}
	_, f = cmdFields(t, m, "light-00000001", "set_color_temp", map[string]any{"kelvin": 9000.0})
	if f[13].f32() != 153 { // clamped to the device's range
		t.Errorf("clamp = %v", f[13].f32())
	}
	_, f = cmdFields(t, m, "light-00000001", "set_color", map[string]any{"rgb": "#FF8000"})
	if !f[6].bool() || f[7].f32() != 1 || f[9].f32() != 0 || !f[20].bool() {
		t.Errorf("set_color = %+v", f)
	}
	_, f = cmdFields(t, m, "light-00000001-effect", "select_option", map[string]any{"option": "Rainbow"})
	if !f[18].bool() || f[19].str() != "Rainbow" {
		t.Errorf("effect = %+v", f)
	}
	if c := cmdErr(t, m, "light-00000002", "set_brightness", map[string]any{"value": 5.0}); c != "unsupported" {
		t.Error(c)
	}
	if c := cmdErr(t, m, "light-00000002", "set_color", map[string]any{"rgb": "#ff0000"}); c != "unsupported" {
		t.Error(c)
	}
	if c := cmdErr(t, m, "light-00000001", "set_color", map[string]any{"rgb": "red"}); c != "invalid_args" {
		t.Error(c)
	}
	if c := cmdErr(t, m, "light-00000001", "set_brightness", map[string]any{"value": 101.0}); c != "invalid_args" {
		t.Error(c)
	}
	if c := cmdErr(t, m, "light-00000001-effect", "select_option", map[string]any{"option": "Nope"}); c != "invalid_args" {
		t.Error(c)
	}
	if c := cmdErr(t, m, "light-00000001", "explode", nil); c != "invalid_args" {
		t.Error(c)
	}
	if _, _, err := m.command("other/x", "turn_on", nil); err == nil {
		t.Error("foreign capability accepted")
	}
}

func TestSwitchToggleAndButton(t *testing.T) {
	m := modelOf(t, "en", entMsg(17, 1, "sw", "Sw", nil), entMsg(61, 2, "b", "B", nil))
	m.apply(stateOf(t, stateMsg(26, 1, func(w *writer) { w.boolean(2, true) })))
	typ, f := cmdFields(t, m, "switch-00000001", "toggle", nil)
	if typ != msgSwitchCommand {
		t.Fatal(typ)
	}
	if _, on := f[2]; on {
		t.Errorf("toggle of an on switch must turn off: %+v", f)
	}
	_, f = cmdFields(t, m, "switch-00000001", "turn_on", nil)
	if !f[2].bool() {
		t.Error("turn_on")
	}
	if typ, _ := cmdFields(t, m, "button-00000002", "press", nil); typ != msgButtonCommand {
		t.Error(typ)
	}
	if c := cmdErr(t, m, "button-00000002", "turn_on", nil); c != "invalid_args" {
		t.Error(c)
	}
}

func TestFanModel(t *testing.T) {
	m := modelOf(t, "de", entMsg(14, 1, "fan", "Fan", func(w *writer) {
		w.boolean(5, true).boolean(6, true).boolean(7, true).uint(8, 4).str(12, "eco")
	}))
	if capOf(t, m, "fan-00000001-oscillation").Type != pluginsdk.TypeSwitch || capOf(t, m, "fan-00000001-direction").Type != pluginsdk.TypeSelect ||
		capOf(t, m, "fan-00000001-preset").Name != "Fan Voreinstellung" {
		t.Error("fan parts missing")
	}
	rep := m.apply(stateOf(t, stateMsg(23, 1, func(w *writer) { w.boolean(2, true).boolean(3, true).uint(5, 1).uint(6, 3).str(7, "eco") })))
	got := []string{jsonOf(rep[0].value), jsonOf(rep[1].value), jsonOf(rep[2].value), jsonOf(rep[3].value)}
	want := []string{`{"on":true,"percentage":75}`, `{"on":true}`, `{"option":"reverse"}`, `{"option":"eco"}`}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("state %d = %s, want %s", i, got[i], want[i])
		}
	}
	_, f := cmdFields(t, m, "fan-00000001", "set_percentage", map[string]any{"value": 50.0})
	if !f[10].bool() || f[11].v != 2 {
		t.Errorf("set_percentage = %+v", f)
	}
	_, f = cmdFields(t, m, "fan-00000001", "set_percentage", map[string]any{"value": 1.0})
	if f[11].v != 1 {
		t.Errorf("a small percentage must still start the fan: %+v", f)
	}
	_, f = cmdFields(t, m, "fan-00000001", "set_percentage", map[string]any{"value": 0.0})
	if _, on := f[3]; on || !f[2].bool() {
		t.Errorf("0 %% must turn off: %+v", f)
	}
	_, f = cmdFields(t, m, "fan-00000001-direction", "select_option", map[string]any{"option": "reverse"})
	if !f[8].bool() || f[9].v != 1 {
		t.Errorf("direction = %+v", f)
	}
	_, f = cmdFields(t, m, "fan-00000001-oscillation", "turn_on", nil)
	if !f[6].bool() || !f[7].bool() {
		t.Errorf("oscillation = %+v", f)
	}
	_, f = cmdFields(t, m, "fan-00000001-preset", "select_option", map[string]any{"option": "eco"})
	if f[13].str() != "eco" {
		t.Errorf("preset = %+v", f)
	}
}

func TestCoverModel(t *testing.T) {
	m := modelOf(t, "en", entMsg(13, 1, "blind", "Blind", func(w *writer) { w.boolean(6, true).boolean(7, true).boolean(12, true) }),
		entMsg(13, 2, "gate", "Gate", nil))
	rep := m.apply(stateOf(t, stateMsg(22, 1, func(w *writer) { w.float(3, 0.25).float(4, 1).uint(5, 1) })))
	if jsonOf(rep[0].value) != `{"operation":"opening","position":25}` || jsonOf(rep[1].value) != `{"value":100}` {
		t.Errorf("state = %s %s", jsonOf(rep[0].value), jsonOf(rep[1].value))
	}
	_, f := cmdFields(t, m, "cover-00000001", "open", nil)
	if !f[4].bool() || f[5].f32() != 1 {
		t.Errorf("open = %+v", f)
	}
	_, f = cmdFields(t, m, "cover-00000001", "close", nil)
	if !f[4].bool() || f[5].f32() != 0 {
		t.Errorf("close = %+v", f)
	}
	_, f = cmdFields(t, m, "cover-00000001", "stop", nil)
	if !f[8].bool() {
		t.Errorf("stop = %+v", f)
	}
	_, f = cmdFields(t, m, "cover-00000001", "set_position", map[string]any{"value": 30.0})
	if f[5].f32() != 0.3 {
		t.Errorf("set_position = %+v", f)
	}
	_, f = cmdFields(t, m, "cover-00000001-tilt", "set_value", map[string]any{"value": 50.0})
	if !f[6].bool() || f[7].f32() != 0.5 {
		t.Errorf("tilt = %+v", f)
	}
	if c := cmdErr(t, m, "cover-00000002", "set_position", map[string]any{"value": 30.0}); c != "unsupported" {
		t.Error(c)
	}
}

func TestClimateModel(t *testing.T) {
	m := modelOf(t, "de", entMsg(46, 1, "ac", "AC", func(w *writer) {
		w.boolean(5, true).boolean(6, true).tag2(7, []byte{0, 2, 3}).float(8, 16).float(9, 30).float(10, 0.5).boolean(12, true).
			tag2(13, []byte{2, 3}).tag2(14, []byte{0, 1}).str(15, "turbo").tag2(16, []byte{2}).str(17, "party").boolean(22, true).boolean(23, true).float(24, 30).float(25, 70)
	}))
	c := capOf(t, m, "climate-00000001")
	if c.Type != pluginsdk.TypeClimate || c.Attributes["min_temperature"] != 16.0 || c.Attributes["temperature_step"] != 0.5 {
		t.Errorf("climate = %+v", c)
	}
	modes := c.Attributes["modes"].([]string)
	if len(modes) != 3 || modes[1] != "cool" || c.Attributes["mode_labels"].(map[string]string)["heat"] != "Heizen" {
		t.Errorf("modes = %v %v", modes, c.Attributes["mode_labels"])
	}
	for _, sub := range []string{"target_low", "target_high", "humidity", "target_humidity", "fan_mode", "swing_mode", "preset"} {
		capOf(t, m, "climate-00000001-"+sub)
	}
	if o := capOf(t, m, "climate-00000001-fan_mode").Attributes["options"].([]string); len(o) != 3 || o[2] != "turbo" {
		t.Errorf("fan options = %v", o)
	}
	if o := capOf(t, m, "climate-00000001-preset").Attributes["options"].([]string); o[0] != "none" || o[1] != "away" || o[2] != "party" {
		t.Errorf("preset options = %v", o)
	}
	nan := float32(math.NaN())
	rep := m.apply(stateOf(t, stateMsg(47, 1, func(w *writer) {
		w.uint(2, 3).float(3, 21.5).float(4, nan).float(5, 19).float(6, 23).uint(8, 3).uint(9, 3).str(11, "").uint(10, 1).uint(12, 2).float(14, 45).float(15, 50)
	})))
	if jsonOf(rep[0].value) != `{"current_temperature":21.5,"hvac_action":"heating","mode":"heat"}` {
		t.Errorf("main = %s", jsonOf(rep[0].value))
	}
	for _, r := range rep {
		if _, err := json.Marshal(r.value); err != nil {
			t.Errorf("state not encodable (NaN?): %v", err)
		}
	}
	if s := rep[1]; jsonOf(s.value) != `{"value":19}` {
		t.Errorf("low = %s", jsonOf(s.value))
	}
	// commands
	_, f := cmdFields(t, m, "climate-00000001", "set_mode", map[string]any{"mode": "cool"})
	if !f[2].bool() || f[3].v != 2 {
		t.Errorf("set_mode = %+v", f)
	}
	if c := cmdErr(t, m, "climate-00000001", "set_mode", map[string]any{"mode": "dry"}); c != "invalid_args" {
		t.Error(c)
	}
	if c := cmdErr(t, m, "climate-00000001", "set_target_temperature", map[string]any{"value": 20.0}); c != "unsupported" {
		t.Errorf("two point: %s", c)
	}
	_, f = cmdFields(t, m, "climate-00000001-target_low", "set_value", map[string]any{"value": 18.0})
	if !f[6].bool() || f[7].f32() != 18 {
		t.Errorf("low = %+v", f)
	}
	if c := cmdErr(t, m, "climate-00000001-target_high", "set_value", map[string]any{"value": 99.0}); c != "invalid_args" {
		t.Error(c)
	}
	_, f = cmdFields(t, m, "climate-00000001-fan_mode", "select_option", map[string]any{"option": "low"})
	if !f[12].bool() || f[13].v != 3 {
		t.Errorf("fan mode = %+v", f)
	}
	_, f = cmdFields(t, m, "climate-00000001-fan_mode", "select_option", map[string]any{"option": "turbo"})
	if !f[16].bool() || f[17].str() != "turbo" {
		t.Errorf("custom fan mode = %+v", f)
	}
	_, f = cmdFields(t, m, "climate-00000001-preset", "select_option", map[string]any{"option": "none"})
	if !f[18].bool() {
		t.Errorf("preset none = %+v", f)
	}
	_, f = cmdFields(t, m, "climate-00000001-preset", "select_option", map[string]any{"option": "party"})
	if !f[20].bool() || f[21].str() != "party" {
		t.Errorf("custom preset = %+v", f)
	}
	_, f = cmdFields(t, m, "climate-00000001-target_humidity", "set_value", map[string]any{"value": 55.0})
	if !f[22].bool() || f[23].f32() != 55 {
		t.Errorf("humidity = %+v", f)
	}

	single := modelOf(t, "en", entMsg(46, 2, "heater", "Heater", func(w *writer) { w.tag2(7, []byte{0, 3}).float(8, 5).float(9, 30) }))
	_, f = cmdFields(t, single, "climate-00000002", "set_target_temperature", map[string]any{"value": 21.5})
	if !f[4].bool() || f[5].f32() != 21.5 {
		t.Errorf("target = %+v", f)
	}
	if c := cmdErr(t, single, "climate-00000002", "set_target_temperature", map[string]any{"value": 40.0}); c != "invalid_args" {
		t.Error(c)
	}
}

func TestNumberSelectLockCommands(t *testing.T) {
	m := modelOf(t, "en",
		entMsg(49, 1, "n", "N", func(w *writer) { w.float(6, 0).float(7, 10) }),
		entMsg(52, 2, "s", "S", func(w *writer) { w.str(6, "a").str(6, "b") }),
		entMsg(58, 3, "l", "L", func(w *writer) { w.boolean(9, true) }),
		entMsg(58, 4, "plain", "P", nil),
		entMsg(58, 5, "code", "C", func(w *writer) { w.boolean(10, true) }))
	_, f := cmdFields(t, m, "number-00000001", "set_value", map[string]any{"value": 7.5})
	if f[2].f32() != 7.5 {
		t.Errorf("number = %+v", f)
	}
	if c := cmdErr(t, m, "number-00000001", "set_value", map[string]any{"value": 11.0}); c != "invalid_args" {
		t.Error(c)
	}
	if c := cmdErr(t, m, "number-00000001", "set_value", map[string]any{"value": math.NaN()}); c != "invalid_args" {
		t.Error(c)
	}
	if c := cmdErr(t, m, "number-00000001", "set_value", map[string]any{"value": "7"}); c != "invalid_args" {
		t.Error(c)
	}
	_, f = cmdFields(t, m, "select-00000002", "select_option", map[string]any{"option": "b"})
	if f[2].str() != "b" {
		t.Errorf("select = %+v", f)
	}
	_, f = cmdFields(t, m, "lock-00000003", "lock", nil)
	if f[2].v != 1 {
		t.Errorf("lock = %+v", f)
	}
	_, f = cmdFields(t, m, "lock-00000003", "unlock", nil)
	if _, has := f[2]; has {
		t.Errorf("unlock must be the zero value: %+v", f)
	}
	_, f = cmdFields(t, m, "lock-00000003", "open", nil)
	if f[2].v != 2 {
		t.Errorf("open = %+v", f)
	}
	if c := cmdErr(t, m, "lock-00000004", "open", nil); c != "unsupported" {
		t.Error(c)
	}
	if c := cmdErr(t, m, "lock-00000005", "unlock", nil); c != "code_required" {
		t.Error(c)
	}
}

func TestReadOnlyKindsAreDiagnostic(t *testing.T) {
	m := modelOf(t, "de",
		entMsg(55, 1, "siren", "Siren", nil), entMsg(109, 2, "valve", "Valve", nil), entMsg(63, 3, "mp", "MP", nil),
		entMsg(94, 4, "alarm", "Alarm", nil), entMsg(100, 5, "d", "D", nil), entMsg(103, 6, "t", "T", nil),
		entMsg(112, 7, "dt", "DT", nil), entMsg(97, 8, "txt", "Txt", func(w *writer) { w.uint(11, 0) }))
	for _, c := range m.dev.Capabilities {
		if c.Key == "online" {
			continue
		}
		if !c.Diagnostic || c.Type != pluginsdk.TypeSensor {
			t.Errorf("%s = %+v", c.Key, c)
		}
	}
	vals := map[string]frameMsg{
		"siren-00000001":               stateMsg(56, 1, func(w *writer) { w.boolean(2, true) }),
		"valve-00000002":               stateMsg(110, 2, func(w *writer) { w.float(2, 0.5) }),
		"media_player-00000003":        stateMsg(64, 3, func(w *writer) { w.uint(2, 2) }),
		"alarm_control_panel-00000004": stateMsg(95, 4, func(w *writer) { w.uint(2, 9) }),
		"date-00000005":                stateMsg(101, 5, func(w *writer) { w.uint(3, 2026).uint(4, 12).uint(5, 2) }),
		"time-00000006":                stateMsg(104, 6, func(w *writer) { w.uint(3, 7).uint(4, 5).uint(5, 9) }),
		"datetime-00000007":            stateMsg(113, 7, func(w *writer) { w.tag(3, wtFixed32); w.b = append(w.b, 0, 0, 0, 0) }),
		"text-00000008":                stateMsg(98, 8, func(w *writer) { w.str(2, "hi") }),
	}
	want := map[string]string{"siren-00000001": `{"value":"on"}`, "valve-00000002": `{"value":50}`, "media_player-00000003": `{"value":"playing"}`,
		"alarm_control_panel-00000004": `{"value":"triggered"}`, "date-00000005": `{"value":"2026-12-02"}`, "time-00000006": `{"value":"07:05:09"}`,
		"datetime-00000007": `{"value":"1970-01-01T00:00:00Z"}`, "text-00000008": `{"value":"hi"}`}
	for id, msg := range vals {
		rep := m.apply(stateOf(t, msg))
		if len(rep) != 1 || jsonOf(rep[0].value) != want[id] {
			t.Errorf("%s = %+v, want %s", id, rep, want[id])
		}
	}
	if _, _, err := m.command(m.dev.ExternalID+"/siren-00000001", "turn_on", nil); err == nil {
		t.Error("a read-only entity accepted a command")
	}
}

// Security: a password-mode text entity is never modelled, so its state is
// never published; entities without a capability yield nothing.
func TestPasswordTextNeverPublished(t *testing.T) {
	m := modelOf(t, "en",
		entMsg(97, 1, "secret", "Secret", func(w *writer) { w.uint(11, 1) }),
		entMsg(97, 2, "shown", "Shown", func(w *writer) { w.uint(11, 0) }))
	for _, c := range m.dev.Capabilities {
		if strings.Contains(c.ExternalID, "00000001") {
			t.Errorf("password text modelled: %+v", c)
		}
	}
	if len(m.dev.Capabilities) != 2 { // "shown" and the device's "online"
		t.Fatalf("capabilities = %+v", m.dev.Capabilities)
	}
	if got := m.apply(stateOf(t, stateMsg(98, 1, func(w *writer) { w.str(2, "hunter2") }))); got != nil {
		t.Errorf("password state published: %+v", got)
	}
	if got := m.apply(stateOf(t, stateMsg(98, 2, func(w *writer) { w.str(2, "ok") }))); len(got) != 1 {
		t.Errorf("normal text = %+v", got)
	}
	// an entity registered without any capability must not publish either
	m.mu.Lock()
	m.ents[77] = &entityInfo{Kind: kSensor, Key: 77}
	m.mu.Unlock()
	if got := m.apply(entityState{Kind: kSensor, Key: 77, Float: 1}); got != nil {
		t.Errorf("entity without capability published: %+v", got)
	}
}

func TestInitialAndUnavailable(t *testing.T) {
	m := modelOf(t, "en", entMsg(61, 1, "b", "B", nil), entMsg(17, 2, "s", "S", nil), entMsg(43, 3, "c", "C", nil))
	init := m.initial()
	if len(init) != 3 || init[0].avail != pluginsdk.Available { // online + button + camera
		t.Errorf("initial = %+v", init)
	}
	un := m.unavailable(pluginsdk.ReasonNoResponse)
	if len(un) != 4 {
		t.Fatal(un)
	}
	for _, u := range un {
		if strings.HasSuffix(u.id, "device-online") {
			if u.avail != pluginsdk.Available || jsonOf(u.value) != `{"on":false}` {
				t.Errorf("online = %+v", u)
			}
			continue
		}
		if u.avail != pluginsdk.Unavailable || u.reason != "no_response" || u.value != nil {
			t.Errorf("%+v", u)
		}
	}
}

func TestSubDeviceNames(t *testing.T) {
	ents := []entityInfo{infoOf(t, entMsg(17, 1, "s", "Relay", func(w *writer) { w.uint(10, 4) })), infoOf(t, entMsg(17, 2, "t", "", nil))}
	m := buildModel("esphome-x", deviceInfo{Name: "n", FriendlyName: "Node", SubDevices: []subDevice{{ID: 4, Name: "Garage"}}}, ents, "en")
	if m.dev.Capabilities[0].Name != "Garage Relay" || m.dev.Capabilities[1].Name != "Node" {
		t.Errorf("names = %q %q", m.dev.Capabilities[0].Name, m.dev.Capabilities[1].Name)
	}
}

func TestDeviceSensors(t *testing.T) {
	ents := []entityInfo{infoOf(t, entMsg(17, 1, "relay", "Relay", nil))}
	di := deviceInfo{Name: "n", FriendlyName: "Node", Version: "2025.11.0", ProjectVer: "1.2.3"}
	m := buildModel("esphome-x", di, ents, "en")
	on := capOf(t, m, "device-online")
	if on.Key != "online" || on.Type != pluginsdk.TypeBinarySensor || on.DisplayHint != "connectivity" || !on.Diagnostic || on.Name != "Online" {
		t.Errorf("online = %+v", on)
	}
	fw := capOf(t, m, "device-firmware")
	pv := capOf(t, m, "device-project_version")
	if fw.Key != "firmware" || fw.Type != pluginsdk.TypeSensor || !fw.Diagnostic || fw.Attributes["report_on_change"] != true || pv.Key != "project_version" {
		t.Errorf("fw = %+v pv = %+v", fw, pv)
	}
	if capOf(t, m, "switch-00000001").Key != "relay" {
		t.Error("existing key changed")
	}
	got := map[string]string{}
	for _, s := range m.initial() {
		got[s.id[strings.LastIndex(s.id, "/")+1:]] = jsonOf(s.value)
	}
	if got["device-online"] != `{"on":true}` || got["device-firmware"] != `{"value":"2025.11.0"}` || got["device-project_version"] != `{"value":"1.2.3"}` {
		t.Errorf("initial = %v", got)
	}
	// without version data only the online sensor exists
	m2 := buildModel("esphome-x", deviceInfo{Name: "n"}, ents, "de")
	for _, c := range m2.dev.Capabilities {
		if c.Key == "firmware" || c.Key == "project_version" {
			t.Errorf("unexpected %+v", c)
		}
	}
	if capOf(t, m2, "device-online").Name != "Online" || text("de", "firmware") != "Firmware" {
		t.Error("de names")
	}
}

func TestCoverDeviceClassHint(t *testing.T) {
	m := modelOf(t, "en", entMsg(13, 1, "door", "Door", func(w *writer) { w.str(8, "garage") }),
		entMsg(13, 2, "plain", "Plain", nil))
	if h := capOf(t, m, "cover-00000001").DisplayHint; h != "garage" {
		t.Errorf("hint = %q", h)
	}
	c := capOf(t, m, "cover-00000001")
	if c.Attributes["device_class"] != "garage" {
		t.Errorf("device_class dropped: %+v", c.Attributes)
	}
	if h := capOf(t, m, "cover-00000002").DisplayHint; h != "" {
		t.Errorf("hint = %q", h)
	}
}
