package main

import (
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

func errInvalid(msg string) error     { return pluginsdk.Errorf("invalid_args", "%s", msg) }
func errUnsupported(msg string) error { return pluginsdk.Errorf("unsupported", "%s", msg) }

func argNum(args map[string]any, name string) (float64, error) {
	v, ok := args[name].(float64)
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, errInvalid(name + " must be a number")
	}
	return v, nil
}

func argStr(args map[string]any, name string) (string, error) {
	v, ok := args[name].(string)
	if !ok {
		return "", errInvalid(name + " must be a string")
	}
	return v, nil
}

// command turns a HomeSphere command into the API message to send.
func (m *model) command(extCapID, name string, args map[string]any) (uint32, []byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.routes[extCapID]
	if !ok {
		return 0, nil, pluginsdk.Errorf("invalid_args", "unknown capability")
	}
	e := m.ents[r.key]
	st := m.cur[r.key]
	w := new(writer).fixed32(1, e.Key)
	switch r.kind {
	case kSwitch:
		on, err := onOffCommand(name, st.On)
		if err != nil {
			return 0, nil, err
		}
		return msgSwitchCommand, w.boolean(2, on).bytes(), nil
	case kButton:
		if name != "press" {
			return 0, nil, errInvalid("a button only takes press")
		}
		return msgButtonCommand, w.bytes(), nil
	case kNumber:
		return numberCommand(e, name, args, w)
	case kSelect:
		return selectCommand(e.Options, name, args, w, msgSelectCommand)
	case kLock:
		return lockCommand(e, name, w)
	case kLight:
		if r.sub == "effect" {
			opts := append([]string{"None"}, e.Effects...)
			v, err := optionArg(opts, name, args)
			if err != nil {
				return 0, nil, err
			}
			return msgLightCommand, w.boolean(18, true).strAlways(19, v).bytes(), nil
		}
		return lightCommand(e, st, name, args, w)
	case kFan:
		return fanCommand(e, st, r.sub, name, args, w)
	case kCover:
		return coverCommand(e, r.sub, name, args, w)
	case kClimate:
		return climateCommand(e, r.sub, name, args, w)
	}
	return 0, nil, errUnsupported("this entity cannot be controlled")
}

// onOffCommand resolves turn_on, turn_off and toggle.
func onOffCommand(name string, cur bool) (bool, error) {
	switch name {
	case "turn_on":
		return true, nil
	case "turn_off":
		return false, nil
	case "toggle":
		return !cur, nil
	}
	return false, errInvalid("unknown command " + name)
}

func numberCommand(e *entityInfo, name string, args map[string]any, w *writer) (uint32, []byte, error) {
	if name != "set_value" {
		return 0, nil, errInvalid("unknown command " + name)
	}
	v, err := argNum(args, "value")
	if err != nil {
		return 0, nil, err
	}
	if e.Max > e.Min && (v < float64(e.Min) || v > float64(e.Max)) {
		return 0, nil, errInvalid("value out of range")
	}
	return msgNumberCommand, w.float(2, float32(v)).bytes(), nil
}

func optionArg(options []string, name string, args map[string]any) (string, error) {
	if name != "select_option" {
		return "", errInvalid("unknown command " + name)
	}
	v, err := argStr(args, "option")
	if err != nil {
		return "", err
	}
	if !slices.Contains(options, v) {
		return "", errInvalid("option is not offered")
	}
	return v, nil
}

func selectCommand(options []string, name string, args map[string]any, w *writer, typ uint32) (uint32, []byte, error) {
	v, err := optionArg(options, name, args)
	if err != nil {
		return 0, nil, err
	}
	return typ, w.strAlways(2, v).bytes(), nil
}

func lockCommand(e *entityInfo, name string, w *writer) (uint32, []byte, error) {
	if e.RequiresCode {
		return 0, nil, pluginsdk.Errorf("code_required", "this lock needs a code, which HomeSphere cannot send")
	}
	var c uint64
	switch name {
	case "unlock":
		c = 0
	case "lock":
		c = 1
	case "open":
		if !e.SupportsOpen {
			return 0, nil, errUnsupported("this lock cannot open the latch")
		}
		c = 2
	default:
		return 0, nil, errInvalid("unknown command " + name)
	}
	if c == 0 { // proto3 omits the zero value; the command stays valid
		return msgLockCommand, w.bytes(), nil
	}
	return msgLockCommand, w.uint(2, c).bytes(), nil
}

// parseColor reads "#rrggbb".
func parseColor(s string) (r, g, b float32, err error) {
	if len(s) != 7 || s[0] != '#' {
		return 0, 0, 0, errInvalid("rgb must be #rrggbb")
	}
	v, perr := strconv.ParseUint(s[1:], 16, 32)
	if perr != nil {
		return 0, 0, 0, errInvalid("rgb must be #rrggbb")
	}
	return float32(v>>16&0xff) / 255, float32(v>>8&0xff) / 255, float32(v&0xff) / 255, nil
}

func lightCommand(e *entityInfo, st entityState, name string, args map[string]any, w *writer) (uint32, []byte, error) {
	switch name {
	case "turn_on", "turn_off", "toggle":
		on, err := onOffCommand(name, st.On)
		if err != nil {
			return 0, nil, err
		}
		return msgLightCommand, w.boolean(2, true).boolean(3, on).bytes(), nil
	case "set_brightness":
		if !anyMode(e.ColorModes, ccBrightness) {
			return 0, nil, errUnsupported("this light cannot be dimmed")
		}
		v, err := argNum(args, "value")
		if err != nil || v < 0 || v > 100 {
			return 0, nil, errInvalid("value must be 0-100")
		}
		w.boolean(2, true).boolean(3, v > 0)
		if v > 0 {
			w.boolean(4, true).float(5, float32(v/100))
		}
		return msgLightCommand, w.bytes(), nil
	case "set_color_temp":
		if !anyMode(e.ColorModes, ccColorTemp|ccColdWarm) {
			return 0, nil, errUnsupported("this light has no colour temperature")
		}
		k, err := argNum(args, "kelvin")
		if err != nil || k <= 0 {
			return 0, nil, errInvalid("kelvin must be a positive number")
		}
		mired := 1e6 / k
		if e.MinMireds > 0 && e.MaxMireds > e.MinMireds {
			mired = math.Max(float64(e.MinMireds), math.Min(float64(e.MaxMireds), mired))
		}
		return msgLightCommand, w.boolean(2, true).boolean(3, true).boolean(12, true).float(13, float32(mired)).bytes(), nil
	case "set_color":
		if !anyMode(e.ColorModes, ccRGB) {
			return 0, nil, errUnsupported("this light has no colour")
		}
		s, err := argStr(args, "rgb")
		if err != nil {
			return 0, nil, err
		}
		r, g, b, err := parseColor(strings.ToLower(s))
		if err != nil {
			return 0, nil, err
		}
		w.boolean(2, true).boolean(3, true).boolean(20, true).float(21, 1)
		w.boolean(6, true).float(7, r).float(8, g).float(9, b)
		return msgLightCommand, w.bytes(), nil
	}
	return 0, nil, errInvalid("unknown command " + name)
}

func fanCommand(e *entityInfo, st entityState, sub, name string, args map[string]any, w *writer) (uint32, []byte, error) {
	switch sub {
	case "oscillation":
		on, err := onOffCommand(name, st.Oscillating)
		if err != nil {
			return 0, nil, err
		}
		return msgFanCommand, w.boolean(6, true).boolean(7, on).bytes(), nil
	case "direction":
		v, err := optionArg(fanDirections, name, args)
		if err != nil {
			return 0, nil, err
		}
		w.boolean(8, true)
		if v == "reverse" {
			w.uint(9, 1)
		}
		return msgFanCommand, w.bytes(), nil
	case "preset":
		v, err := optionArg(e.PresetModes, name, args)
		if err != nil {
			return 0, nil, err
		}
		return msgFanCommand, w.boolean(12, true).strAlways(13, v).bytes(), nil
	}
	switch name {
	case "turn_on", "turn_off":
		return msgFanCommand, w.boolean(2, true).boolean(3, name == "turn_on").bytes(), nil
	case "set_percentage":
		if !e.Speed || e.SpeedCount <= 0 {
			return 0, nil, errUnsupported("this fan has no speed steps")
		}
		v, err := argNum(args, "value")
		if err != nil || v < 0 || v > 100 {
			return 0, nil, errInvalid("value must be 0-100")
		}
		if v == 0 {
			return msgFanCommand, w.boolean(2, true).bytes(), nil // off
		}
		level := int(math.Round(v / 100 * float64(e.SpeedCount)))
		level = max(1, min(level, int(e.SpeedCount)))
		return msgFanCommand, w.boolean(2, true).boolean(3, true).boolean(10, true).uint(11, uint64(level)).bytes(), nil
	}
	return 0, nil, errInvalid("unknown command " + name)
}

func coverCommand(e *entityInfo, sub, name string, args map[string]any, w *writer) (uint32, []byte, error) {
	if sub == "tilt" {
		if name != "set_value" {
			return 0, nil, errInvalid("unknown command " + name)
		}
		v, err := argNum(args, "value")
		if err != nil || v < 0 || v > 100 {
			return 0, nil, errInvalid("value must be 0-100")
		}
		return msgCoverCommand, w.boolean(6, true).float(7, float32(v/100)).bytes(), nil
	}
	switch name {
	case "open":
		return msgCoverCommand, w.boolean(4, true).float(5, 1).bytes(), nil
	case "close":
		return msgCoverCommand, w.boolean(4, true).float(5, 0).bytes(), nil
	case "stop":
		return msgCoverCommand, w.boolean(8, true).bytes(), nil
	case "set_position":
		if !e.SupportsPosition {
			return 0, nil, errUnsupported("this cover has no position")
		}
		v, err := argNum(args, "value")
		if err != nil || v < 0 || v > 100 {
			return 0, nil, errInvalid("value must be 0-100")
		}
		return msgCoverCommand, w.boolean(4, true).float(5, float32(v/100)).bytes(), nil
	}
	return 0, nil, errInvalid("unknown command " + name)
}

func climateCommand(e *entityInfo, sub, name string, args map[string]any, w *writer) (uint32, []byte, error) {
	temp := func(has, val int) (uint32, []byte, error) {
		v, err := argNum(args, "value")
		if err != nil {
			return 0, nil, err
		}
		if e.MaxTemp > e.MinTemp && (v < float64(e.MinTemp) || v > float64(e.MaxTemp)) {
			return 0, nil, errInvalid("value out of range")
		}
		return msgClimateCommand, w.boolean(has, true).float(val, float32(v)).bytes(), nil
	}
	switch sub {
	case "":
		switch name {
		case "set_mode":
			v, err := argStr(args, "mode")
			if err != nil {
				return 0, nil, err
			}
			i := slices.Index(climateModes, v)
			if i < 0 || !slices.Contains(e.ClimateModes, uint32(i)) {
				return 0, nil, errInvalid("mode is not offered")
			}
			return msgClimateCommand, w.boolean(2, true).uint(3, uint64(i)).bytes(), nil
		case "set_target_temperature":
			if e.TwoPoint {
				return 0, nil, errUnsupported("this thermostat has a temperature range: use the low and high targets")
			}
			return temp(4, 5)
		}
	case "target_low":
		return temp(6, 7)
	case "target_high":
		return temp(8, 9)
	case "target_humidity":
		if name != "set_value" {
			break
		}
		v, err := argNum(args, "value")
		if err != nil {
			return 0, nil, err
		}
		if e.MaxHumidity > e.MinHumidity && (v < float64(e.MinHumidity) || v > float64(e.MaxHumidity)) {
			return 0, nil, errInvalid("value out of range")
		}
		return msgClimateCommand, w.boolean(22, true).float(23, float32(v)).bytes(), nil
	case "fan_mode", "swing_mode", "preset":
		opts := climateOptions(e, sub)
		v, err := optionArg(opts, name, args)
		if err != nil {
			return 0, nil, err
		}
		return climateOptionCommand(e, sub, v, w)
	}
	return 0, nil, errInvalid("unknown command " + name)
}

// climateOptionCommand sends a built-in enum value or, for the device's own
// names, the custom string field.
func climateOptionCommand(e *entityInfo, sub, v string, w *writer) (uint32, []byte, error) {
	var names []string
	var has, enum, hasC, custom int
	switch sub {
	case "fan_mode":
		names, has, enum, hasC, custom = fanModes, 12, 13, 16, 17
	case "swing_mode":
		names, has, enum = swingModes, 14, 15
	default:
		names, has, enum, hasC, custom = presets, 18, 19, 20, 21
	}
	if i := slices.Index(names, v); i >= 0 && !slices.Contains(customNames(e, sub), v) {
		w.boolean(has, true).uint(enum, uint64(i))
		return msgClimateCommand, w.bytes(), nil
	}
	if hasC == 0 {
		return 0, nil, errInvalid("option is not offered")
	}
	return msgClimateCommand, w.boolean(hasC, true).strAlways(custom, v).bytes(), nil
}

func customNames(e *entityInfo, sub string) []string {
	switch sub {
	case "fan_mode":
		return e.CustomFanModes
	case "preset":
		return e.CustomPresets
	}
	return nil
}
