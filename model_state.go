package main

import (
	"fmt"
	"math"
	"time"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// apply maps a state message to the reports of the entity's capabilities. A
// message for an unknown entity yields nothing.
func (m *model) apply(st entityState) []capState {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.ents[st.Key]
	if e == nil || e.Kind != st.Kind || len(m.caps[st.Key]) == 0 {
		return nil // unknown entity, or one without a capability: nothing is published
	}
	m.cur[st.Key] = st
	id := m.capID(e, "")
	one := func(v map[string]any) []capState {
		return []capState{{id: id, avail: pluginsdk.Available, value: v}}
	}
	unknown := func() []capState { return []capState{{id: id, avail: pluginsdk.Unknown}} }
	if st.Missing {
		var out []capState
		for _, c := range m.caps[st.Key] {
			out = append(out, capState{id: c, avail: pluginsdk.Unknown})
		}
		return out
	}
	switch e.Kind {
	case kBinarySensor, kSwitch:
		return one(map[string]any{"on": st.On})
	case kSensor:
		v, ok := fin(st.Float)
		if !ok {
			return unknown()
		}
		dec := int(e.Accuracy)
		if dec < 0 || dec > 6 {
			dec = 6
		}
		return one(map[string]any{"value": roundTo(v, dec)})
	case kTextSensor, kText:
		return one(map[string]any{"value": limitText(st.Text)})
	case kNumber:
		v, ok := fin(st.Float)
		if !ok {
			return unknown()
		}
		return one(map[string]any{"value": f64(float32(v))})
	case kSelect:
		return optionReport(id, e.Options, st.Text)
	case kLight:
		return m.lightStates(e, st)
	case kFan:
		return m.fanStates(e, st)
	case kCover:
		return m.coverStates(e, st)
	case kClimate:
		return m.climateStates(e, st)
	case kLock:
		return one(lockValue(st.Enum))
	case kEvent:
		m.seq[st.Key]++
		return one(map[string]any{"event": st.Text, "seq": m.seq[st.Key]})
	case kSiren:
		return one(map[string]any{"value": onOff(st.On)})
	case kValve:
		v, ok := fin(st.Position)
		if !ok {
			return unknown()
		}
		return one(map[string]any{"value": roundTo(v*100, 0)})
	case kMediaPlay:
		if n := mediaStates[st.Enum]; n != "" {
			return one(map[string]any{"value": n})
		}
		return unknown()
	case kAlarmPanel:
		if int(st.Enum) < len(alarmStates) {
			return one(map[string]any{"value": alarmStates[st.Enum]})
		}
		return unknown()
	case kDate:
		return one(map[string]any{"value": fmt.Sprintf("%04d-%02d-%02d", st.A, st.B, st.C)})
	case kTime:
		return one(map[string]any{"value": fmt.Sprintf("%02d:%02d:%02d", st.A, st.B, st.C)})
	case kDateTime:
		return one(map[string]any{"value": time.Unix(int64(st.A), 0).UTC().Format(time.RFC3339)})
	}
	return nil
}

func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// optionReport reports a select value; one that is not among the options (a
// default the node sends when nothing is set) is unknown.
func optionReport(id string, options []string, v string) []capState {
	for _, o := range options {
		if o == v {
			return []capState{{id: id, avail: pluginsdk.Available, value: map[string]any{"option": v}}}
		}
	}
	return []capState{{id: id, avail: pluginsdk.Unknown}}
}

func lockValue(s uint32) map[string]any {
	name := lockStates[s]
	v := map[string]any{}
	if name != "" {
		v["state"] = name
	}
	switch name {
	case "locked":
		v["locked"] = true
	case "unlocked", "opening", "open":
		v["locked"] = false
	}
	return v
}

func (m *model) lightStates(e *entityInfo, st entityState) []capState {
	v := map[string]any{"on": st.On}
	if anyMode(e.ColorModes, ccBrightness) {
		if b, ok := fin(st.Brightness); ok {
			v["brightness"] = math.Round(b * 100)
		}
	}
	if st.ColorMode&(ccColorTemp|ccColdWarm) != 0 {
		if t, ok := fin(st.ColorTemp); ok && t > 0 {
			v["color_temp"] = math.Round(1e6 / t)
		}
	}
	if st.ColorMode&ccRGB != 0 {
		v["color"] = fmt.Sprintf("#%02x%02x%02x", channel(st.Red), channel(st.Green), channel(st.Blue))
	}
	out := []capState{{id: m.capID(e, ""), avail: pluginsdk.Available, value: v}}
	if len(e.Effects) > 0 {
		eff := st.Effect
		if eff == "" {
			eff = "None"
		}
		out = append(out, optionReport(m.capID(e, "effect"), append([]string{"None"}, e.Effects...), eff)...)
	}
	return out
}

// channel scales a colour component (0..1) to a byte.
func channel(f float32) int {
	v, ok := fin(f)
	if !ok {
		return 0
	}
	return int(math.Round(math.Max(0, math.Min(1, v)) * 255))
}

func (m *model) fanStates(e *entityInfo, st entityState) []capState {
	v := map[string]any{"on": st.On}
	if e.Speed && e.SpeedCount > 0 {
		v["percentage"] = math.Round(math.Min(float64(st.SpeedLevel), float64(e.SpeedCount)) * 100 / float64(e.SpeedCount))
	}
	out := []capState{{id: m.capID(e, ""), avail: pluginsdk.Available, value: v}}
	if e.Oscillation {
		out = append(out, capState{id: m.capID(e, "oscillation"), avail: pluginsdk.Available,
			value: map[string]any{"on": st.Oscillating}})
	}
	if e.Direction && int(st.FanDir) < len(fanDirections) {
		out = append(out, optionReport(m.capID(e, "direction"), fanDirections, fanDirections[st.FanDir])...)
	}
	if len(e.PresetModes) > 0 {
		out = append(out, optionReport(m.capID(e, "preset"), e.PresetModes, st.PresetMode)...)
	}
	return out
}

func (m *model) coverStates(e *entityInfo, st entityState) []capState {
	v := map[string]any{}
	if p, ok := fin(st.Position); ok {
		v["position"] = math.Round(math.Max(0, math.Min(1, p)) * 100)
	}
	if int(st.Enum) < len(coverOps) {
		v["operation"] = coverOps[st.Enum]
	}
	out := []capState{{id: m.capID(e, ""), avail: pluginsdk.Available, value: v}}
	if e.SupportsTilt {
		if t, ok := fin(st.Tilt); ok {
			out = append(out, capState{id: m.capID(e, "tilt"), avail: pluginsdk.Available,
				value: map[string]any{"value": math.Round(math.Max(0, math.Min(1, t)) * 100)}})
		}
	}
	return out
}

func (m *model) climateStates(e *entityInfo, st entityState) []capState {
	v := map[string]any{}
	if int(st.Mode) < len(climateModes) {
		v["mode"] = climateModes[st.Mode]
	}
	if e.CurrentTemp {
		if t, ok := fin(st.CurTemp); ok {
			v["current_temperature"] = roundTo(t, 2)
		}
	}
	if !e.TwoPoint {
		if t, ok := fin(st.TargetTemp); ok {
			v["target_temperature"] = roundTo(t, 2)
		}
	}
	if e.Action {
		if a := climateActions[st.ClimateAction]; a != "" {
			v["hvac_action"] = a
		}
	}
	out := []capState{{id: m.capID(e, ""), avail: pluginsdk.Available, value: v}}
	num := func(sub string, f float32) {
		if t, ok := fin(f); ok {
			out = append(out, capState{id: m.capID(e, sub), avail: pluginsdk.Available,
				value: map[string]any{"value": roundTo(t, 2)}})
		} else {
			out = append(out, capState{id: m.capID(e, sub), avail: pluginsdk.Unknown})
		}
	}
	if e.TwoPoint {
		num("target_low", st.TargetLow)
		num("target_high", st.TargetHigh)
	}
	if e.CurrentHumidity {
		num("humidity", st.CurHumidity)
	}
	if e.TargetHumidity {
		num("target_humidity", st.TargetHum)
	}
	if opts := climateOptions(e, "fan_mode"); len(opts) > 0 {
		val := st.CustomFan
		if val == "" && int(st.FanMode) < len(fanModes) {
			val = fanModes[st.FanMode]
		}
		out = append(out, optionReport(m.capID(e, "fan_mode"), opts, val)...)
	}
	if opts := climateOptions(e, "swing_mode"); len(opts) > 0 {
		val := ""
		if int(st.SwingMode) < len(swingModes) {
			val = swingModes[st.SwingMode]
		}
		out = append(out, optionReport(m.capID(e, "swing_mode"), opts, val)...)
	}
	if opts := climateOptions(e, "preset"); len(opts) > 0 {
		val := st.CustomPreset
		if val == "" && int(st.Preset) < len(presets) {
			val = presets[st.Preset]
		}
		out = append(out, optionReport(m.capID(e, "preset"), opts, val)...)
	}
	return out
}
