package main

import (
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/Code-Sphere-Development/HomeSphere/sdk/go/pluginsdk"
)

// route says which entity (and which part of it) a capability stands for.
type route struct {
	key  uint32
	kind string
	sub  string // "" for the entity's main capability
}

// capState is one state report for the SDK.
type capState struct {
	id     string
	avail  pluginsdk.Availability
	reason string
	value  map[string]any
}

// model is the HomeSphere view of one ESPHome node: the device with its
// capabilities, built from the entity list, and the mapping of states and
// commands between both worlds. It holds no connection.
type model struct {
	locale string
	devID  string
	dev    pluginsdk.Device

	mu     sync.Mutex
	routes map[string]route
	ents   map[uint32]*entityInfo
	cur    map[uint32]entityState // last state per entity (for toggles)
	seq    map[uint32]int         // event counters
	caps   map[uint32][]string    // capability IDs per entity
	subs   map[uint32]string      // sub-device names by ID
	names  map[string]bool        // capability keys in use

	onlineID string            // the device's own "online" capability
	infoVals map[string]string // device-info sensors: capability ID -> text
}

// deviceIDFor is the external device ID: from the MAC address, else the node
// name.
func deviceIDFor(mac, name string) string {
	m := strings.ToLower(strings.NewReplacer(":", "", "-", "").Replace(strings.TrimSpace(mac)))
	if m != "" {
		return "esphome-" + m
	}
	return "esphome-" + sanitize(name)
}

var unsafeKey = regexp.MustCompile(`[^a-z0-9_]+`)

// sanitize reduces s to lower-case letters, digits and underscores.
func sanitize(s string) string {
	s = strings.Trim(unsafeKey.ReplaceAllString(strings.ToLower(s), "_"), "_")
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

func buildModel(devID string, di deviceInfo, ents []entityInfo, locale string) *model {
	m := &model{locale: locale, devID: devID, routes: map[string]route{}, ents: map[uint32]*entityInfo{},
		cur: map[uint32]entityState{}, seq: map[uint32]int{}, caps: map[uint32][]string{}, subs: map[uint32]string{},
		names: map[string]bool{}}
	for _, s := range di.SubDevices {
		m.subs[s.ID] = s.Name
	}
	name := strings.TrimSpace(di.FriendlyName)
	if name == "" {
		name = di.Name
	}
	manu := di.Manufacturer
	if manu == "" {
		manu = "ESPHome"
	}
	model := di.Model
	if model == "" {
		model = di.ProjectName
	}
	m.dev = pluginsdk.Device{ExternalID: devID, Name: name, Manufacturer: manu, Model: model,
		SuggestedArea: di.SuggestedArea}
	if di.MAC != "" {
		m.dev.Identifiers = append(m.dev.Identifiers, pluginsdk.Identifier{Kind: "mac", Value: strings.ToLower(di.MAC)})
	}
	if di.Name != "" {
		m.dev.Identifiers = append(m.dev.Identifiers, pluginsdk.Identifier{Kind: "name", Value: di.Name})
	}
	// Entities in a stable order: by name, then key (the node's list order
	// is the YAML order, which is fine too, but a sort keeps tests simple).
	sorted := append([]entityInfo(nil), ents...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Key < sorted[j].Key })
	for i := range sorted {
		e := sorted[i]
		if _, dup := m.ents[e.Key]; dup {
			continue
		}
		if e.Kind == kText && e.TextMode == 1 {
			continue // a password field is never modelled, so never published
		}
		m.ents[e.Key] = &e
		m.build(&e, di)
	}
	m.addDeviceSensors(di)
	return m
}

// addDeviceSensors adds the diagnostic values of the node itself: whether
// the API connection stands, the ESPHome version and the project version.
// Keys of entities keep their names; a clash gets a "_device" suffix.
func (m *model) addDeviceSensors(di deviceInfo) {
	m.infoVals = map[string]string{}
	attrs := func() map[string]any { return map[string]any{"report_on_change": true} }
	add := func(sub, typ, hint string, a map[string]any) string {
		key := sub
		if m.names[key] {
			key += "_device"
		}
		m.names[key] = true
		id := m.devID + "/device-" + sub
		m.dev.Capabilities = append(m.dev.Capabilities, pluginsdk.Capability{ExternalID: id, Key: key,
			Name: text(m.locale, sub), Type: typ, DisplayHint: hint, Diagnostic: true, Attributes: a})
		return id
	}
	m.onlineID = add("online", pluginsdk.TypeBinarySensor, "connectivity", attrs())
	if v := strings.TrimSpace(di.Version); v != "" {
		m.infoVals[add("firmware", pluginsdk.TypeSensor, "", attrs())] = v
	}
	if v := strings.TrimSpace(di.ProjectVer); v != "" {
		m.infoVals[add("project_version", pluginsdk.TypeSensor, "", attrs())] = v
	}
}

// entityName is the name shown for the entity: its own, else the node's; for
// sub-devices prefixed with the sub-device's name.
func (m *model) entityName(e *entityInfo, di deviceInfo) string {
	n := strings.TrimSpace(e.Name)
	if n == "" {
		n = m.dev.Name
	}
	if sub := m.subs[e.DeviceID]; e.DeviceID != 0 && sub != "" {
		n = sub + " " + n
	}
	return n
}

func (m *model) capID(e *entityInfo, sub string) string {
	id := fmt.Sprintf("%s/%s-%08x", m.devID, e.Kind, e.Key)
	if sub != "" {
		id += "-" + sub
	}
	return id
}

// controllable lists the capability types the device reports back after a
// command.
var controllable = map[string]bool{pluginsdk.TypeSwitch: true, pluginsdk.TypeLight: true, pluginsdk.TypeFan: true,
	pluginsdk.TypeCover: true, pluginsdk.TypeClimate: true, pluginsdk.TypeNumber: true, pluginsdk.TypeSelect: true,
	pluginsdk.TypeLock: true}

// add appends a capability of e (sub names a part such as "oscillation").
func (m *model) add(e *entityInfo, sub, name, typ, hint string, attrs map[string]any) *pluginsdk.Capability {
	id := m.capID(e, sub)
	key := sanitize(e.ObjectID)
	if key == "" {
		key = fmt.Sprintf("%s_%08x", e.Kind, e.Key)
	}
	if sub != "" {
		key += "_" + sub
	}
	if m.names[key] {
		key = fmt.Sprintf("%s_%08x", key, e.Key)
	}
	m.names[key] = true
	if len(attrs) == 0 {
		attrs = nil
	}
	m.dev.Capabilities = append(m.dev.Capabilities, pluginsdk.Capability{ExternalID: id, Key: key, Name: name,
		Type: typ, DisplayHint: hint, ConfirmsState: controllable[typ],
		Diagnostic: e.Category == catDiagnostic || e.Disabled, Attributes: attrs})
	m.routes[id] = route{key: e.Key, kind: e.Kind, sub: sub}
	m.caps[e.Key] = append(m.caps[e.Key], id)
	return &m.dev.Capabilities[len(m.dev.Capabilities)-1]
}

// extra is add for a part next to the main capability: named "<entity> <part>".
func (m *model) extra(e *entityInfo, di deviceInfo, sub, typ, hint string, attrs map[string]any) *pluginsdk.Capability {
	return m.add(e, sub, m.entityName(e, di)+" "+text(m.locale, sub), typ, hint, attrs)
}

// binary_sensor device classes that have a display type.
var binaryHints = map[string]string{
	"connectivity": "connectivity", "door": "door", "garage_door": "door", "window": "window",
	"motion": "motion", "occupancy": "motion", "presence": "motion", "moisture": "water", "smoke": "smoke",
	"carbon_monoxide": "co",
}

var sensorHints = map[string]string{
	"temperature": "temperature", "humidity": "humidity", "battery": "battery",
	"aqi": "air_quality", "pm1": "air_quality", "pm10": "air_quality", "pm25": "air_quality",
	"volatile_organic_compounds": "air_quality", "volatile_organic_compounds_parts": "air_quality",
}

var stateClassNames = map[int]string{1: "measurement", 2: "total_increasing", 3: "total", 4: "measurement_angle"}

// Names of the raw values of the ESPHome enums (the values the capabilities
// report and take; they are shown through value_labels / mode_labels).
var (
	climateModes   = []string{"off", "heat_cool", "cool", "heat", "fan_only", "dry", "auto"}
	climateActions = map[uint32]string{0: "off", 2: "cooling", 3: "heating", 4: "idle", 5: "drying", 6: "fan", 7: "defrosting"}
	fanModes       = []string{"on", "off", "auto", "low", "medium", "high", "middle", "focus", "diffuse", "quiet"}
	swingModes     = []string{"off", "both", "vertical", "horizontal"}
	presets        = []string{"none", "home", "away", "boost", "comfort", "eco", "sleep", "activity"}
	fanDirections  = []string{"forward", "reverse"}
	lockStates     = map[uint32]string{1: "locked", 2: "unlocked", 3: "jammed", 4: "locking", 5: "unlocking", 6: "opening", 7: "open"}
	mediaStates    = map[uint32]string{1: "idle", 2: "playing", 3: "paused", 4: "announcing", 5: "off", 6: "on"}
	alarmStates    = []string{"disarmed", "armed_home", "armed_away", "armed_night", "armed_vacation", "armed_custom_bypass",
		"pending", "arming", "disarming", "triggered"}
	coverOps = []string{"idle", "opening", "closing"}
)

// enumNames resolves the enum values in vals through names (index = value);
// unknown values are skipped.
func enumNames(vals []uint32, names []string) []string {
	var out []string
	for _, v := range vals {
		if int(v) < len(names) && names[v] != "" {
			out = append(out, names[v])
		}
	}
	return out
}

func (m *model) build(e *entityInfo, di deviceInfo) {
	name := m.entityName(e, di)
	switch e.Kind {
	case kBinarySensor:
		m.add(e, "", name, pluginsdk.TypeBinarySensor, binaryHints[e.DeviceClass], nil)
	case kSensor:
		attrs := map[string]any{}
		if e.Unit != "" {
			attrs["unit"] = e.Unit
		}
		if sc := stateClassNames[e.StateClass]; sc != "" {
			attrs["state_class"] = sc
		}
		if e.DeviceClass != "" {
			attrs["device_class"] = e.DeviceClass
		}
		m.add(e, "", name, pluginsdk.TypeSensor, sensorHints[e.DeviceClass], attrs)
	case kTextSensor:
		hint := ""
		if e.DeviceClass == "timestamp" {
			hint = "timestamp"
		}
		m.add(e, "", name, pluginsdk.TypeSensor, hint, nil)
	case kSwitch:
		hint := ""
		if e.DeviceClass == "outlet" {
			hint = "outlet"
		}
		m.add(e, "", name, pluginsdk.TypeSwitch, hint, nil)
	case kLight:
		m.buildLight(e, di, name)
	case kFan:
		m.buildFan(e, di, name)
	case kCover:
		attrs := map[string]any{}
		if e.DeviceClass != "" {
			attrs["device_class"] = e.DeviceClass
		}
		m.add(e, "", name, pluginsdk.TypeCover, e.DeviceClass, attrs)
		if e.SupportsTilt {
			m.extra(e, di, "tilt", pluginsdk.TypeNumber, "", map[string]any{"min": 0, "max": 100, "step": 1, "unit": "%"})
		}
	case kClimate:
		m.buildClimate(e, di, name)
	case kNumber:
		attrs := map[string]any{}
		if e.Max > e.Min {
			attrs["min"], attrs["max"] = f64(e.Min), f64(e.Max)
		}
		if e.Step > 0 {
			attrs["step"] = f64(e.Step)
		}
		if e.Unit != "" {
			attrs["unit"] = e.Unit
		}
		m.add(e, "", name, pluginsdk.TypeNumber, "", attrs)
	case kSelect:
		m.add(e, "", name, pluginsdk.TypeSelect, "", optionAttrs(m.locale, e.Options))
	case kButton:
		m.add(e, "", name, pluginsdk.TypeButton, "", nil)
	case kLock:
		m.add(e, "", name, pluginsdk.TypeLock, "", map[string]any{"unlatch": e.SupportsOpen})
	case kEvent:
		m.add(e, "", name, pluginsdk.TypeEvent, "", map[string]any{"event_types": append([]string(nil), e.Options...)})
	case kCamera:
		m.add(e, "", name, pluginsdk.TypeCamera, "", nil)
	case kText:
		m.add(e, "", name, pluginsdk.TypeSensor, "", nil)
	case kSiren:
		m.add(e, "", name, pluginsdk.TypeSensor, "", labelAttrs(m.locale, []string{"on", "off"}))
	case kMediaPlay:
		m.add(e, "", name, pluginsdk.TypeSensor, "", labelAttrs(m.locale, mediaValues()))
	case kAlarmPanel:
		m.add(e, "", name, pluginsdk.TypeSensor, "", labelAttrs(m.locale, alarmStates))
	case kValve:
		m.add(e, "", name, pluginsdk.TypeSensor, "", map[string]any{"unit": "%"})
	case kDate, kTime:
		m.add(e, "", name, pluginsdk.TypeSensor, "", nil)
	case kDateTime:
		m.add(e, "", name, pluginsdk.TypeSensor, "timestamp", nil)
	}
	// Read-only kinds are diagnostic: raw data of parts the core has no
	// control for (an administrator can enable them).
	switch e.Kind {
	case kSiren, kMediaPlay, kAlarmPanel, kValve, kDate, kTime, kDateTime, kText:
		for i := range m.dev.Capabilities {
			if m.dev.Capabilities[i].ExternalID == m.capID(e, "") {
				m.dev.Capabilities[i].Diagnostic = true
			}
		}
	}
}

func mediaValues() []string {
	out := []string{}
	for i := uint32(0); i < 8; i++ {
		if v := mediaStates[i]; v != "" {
			out = append(out, v)
		}
	}
	return out
}

// optionAttrs is the attribute map of a select: its options and the texts
// of those with a translation.
func optionAttrs(locale string, options []string) map[string]any {
	attrs := map[string]any{"options": append([]string(nil), options...)}
	if l := labelsFor(locale, options); len(l) > 0 {
		attrs["value_labels"] = l
	}
	return attrs
}

// labelAttrs is the attribute map of an enum sensor: the texts of its values.
func labelAttrs(locale string, values []string) map[string]any {
	if l := labelsFor(locale, values); len(l) > 0 {
		return map[string]any{"value_labels": l}
	}
	return nil
}

func f64(f float32) float64 { return roundTo(float64(f), 4) }

func roundTo(v float64, dec int) float64 {
	p := math.Pow10(dec)
	return math.Round(v*p) / p
}

// fin converts f when it is a usable number (ESPHome sends NaN for "unset").
func fin(f float32) (float64, bool) {
	v := float64(f)
	return v, !math.IsNaN(v) && !math.IsInf(v, 0)
}

func limitText(s string) string {
	const max = 1024
	if len(s) <= max {
		return s
	}
	s = s[:max]
	for !utf8.ValidString(s) {
		s = s[:len(s)-1]
	}
	return s
}

// Colour modes are bit sets (ESPHome ColorCapability): on/off 1, brightness
// 2, white 4, colour temperature 8, cold/warm white 16, rgb 32.
const (
	ccBrightness = 2
	ccWhite      = 4
	ccColorTemp  = 8
	ccColdWarm   = 16
	ccRGB        = 32
)

func anyMode(modes []uint32, bits uint32) bool {
	for _, m := range modes {
		if m&bits != 0 {
			return true
		}
	}
	return false
}

func (m *model) buildLight(e *entityInfo, di deviceInfo, name string) {
	attrs := map[string]any{}
	var cm []string
	if anyMode(e.ColorModes, ccBrightness) {
		cm = append(cm, "brightness")
	}
	if anyMode(e.ColorModes, ccColorTemp|ccColdWarm) {
		cm = append(cm, "color_temp")
		if e.MinMireds > 0 && e.MaxMireds > 0 {
			attrs["min_kelvin"] = int(math.Round(1e6 / float64(e.MaxMireds)))
			attrs["max_kelvin"] = int(math.Round(1e6 / float64(e.MinMireds)))
		}
	}
	if anyMode(e.ColorModes, ccRGB) {
		cm = append(cm, "rgb")
	}
	if anyMode(e.ColorModes, ccWhite) {
		cm = append(cm, "white")
	}
	if len(cm) > 0 {
		attrs["color_modes"] = cm
	}
	m.add(e, "", name, pluginsdk.TypeLight, "", attrs)
	if len(e.Effects) > 0 {
		opts := append([]string{"None"}, e.Effects...)
		m.extra(e, di, "effect", pluginsdk.TypeSelect, "", map[string]any{"options": opts})
	}
}

func (m *model) buildFan(e *entityInfo, di deviceInfo, name string) {
	attrs := map[string]any{}
	if e.Speed && e.SpeedCount > 0 {
		attrs["speed_count"] = int(e.SpeedCount)
	}
	m.add(e, "", name, pluginsdk.TypeFan, "", attrs)
	if e.Oscillation {
		m.extra(e, di, "oscillation", pluginsdk.TypeSwitch, "", nil)
	}
	if e.Direction {
		m.extra(e, di, "direction", pluginsdk.TypeSelect, "", optionAttrs(m.locale, fanDirections))
	}
	if len(e.PresetModes) > 0 {
		m.extra(e, di, "preset", pluginsdk.TypeSelect, "", optionAttrs(m.locale, e.PresetModes))
	}
}

// climateOptions are the select options of fan mode, swing mode and preset:
// the built-in names, then the device's own.
func climateOptions(e *entityInfo, sub string) []string {
	switch sub {
	case "fan_mode":
		return append(enumNames(e.FanModes, fanModes), e.CustomFanModes...)
	case "swing_mode":
		return enumNames(e.SwingModes, swingModes)
	case "preset":
		o := enumNames(e.Presets, presets)
		if len(o)+len(e.CustomPresets) > 0 {
			o = append([]string{"none"}, o...)
		}
		return append(o, e.CustomPresets...)
	}
	return nil
}

func (m *model) buildClimate(e *entityInfo, di deviceInfo, name string) {
	modes := enumNames(e.ClimateModes, climateModes)
	if len(modes) == 0 {
		modes = []string{"off"}
	}
	step := f64(e.TempStep)
	if step <= 0 {
		step = 0.5
	}
	attrs := map[string]any{"modes": modes, "mode_labels": labelsFor(m.locale, modes), "temperature_step": step}
	if e.MaxTemp > e.MinTemp {
		attrs["min_temperature"], attrs["max_temperature"] = f64(e.MinTemp), f64(e.MaxTemp)
	}
	m.add(e, "", name, pluginsdk.TypeClimate, "", attrs)
	tempAttrs := func() map[string]any {
		a := map[string]any{"unit": "°C", "step": step}
		if e.MaxTemp > e.MinTemp {
			a["min"], a["max"] = f64(e.MinTemp), f64(e.MaxTemp)
		}
		return a
	}
	if e.TwoPoint {
		m.extra(e, di, "target_low", pluginsdk.TypeNumber, "", tempAttrs())
		m.extra(e, di, "target_high", pluginsdk.TypeNumber, "", tempAttrs())
	}
	if e.CurrentHumidity {
		m.extra(e, di, "humidity", pluginsdk.TypeSensor, "humidity", map[string]any{"unit": "%"})
	}
	if e.TargetHumidity {
		a := map[string]any{"unit": "%", "step": 1}
		if e.MaxHumidity > e.MinHumidity {
			a["min"], a["max"] = f64(e.MinHumidity), f64(e.MaxHumidity)
		}
		m.extra(e, di, "target_humidity", pluginsdk.TypeNumber, "", a)
	}
	for _, sub := range []string{"fan_mode", "swing_mode", "preset"} {
		if opts := climateOptions(e, sub); len(opts) > 0 {
			m.extra(e, di, sub, pluginsdk.TypeSelect, "", optionAttrs(m.locale, opts))
		}
	}
}

// initial gives the reports sent right after the device was reported: what
// has no state message (buttons, cameras, events) is available, the rest
// waits for the states the node sends after the subscription.
func (m *model) initial() []capState {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []capState
	if m.onlineID != "" {
		out = append(out, capState{id: m.onlineID, avail: pluginsdk.Available, value: map[string]any{"on": true}})
	}
	ids := make([]string, 0, len(m.infoVals))
	for id := range m.infoVals {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		out = append(out, capState{id: id, avail: pluginsdk.Available, value: map[string]any{"value": m.infoVals[id]}})
	}
	for _, c := range m.dev.Capabilities {
		switch c.Type {
		case pluginsdk.TypeButton, pluginsdk.TypeCamera, pluginsdk.TypeEvent:
			out = append(out, capState{id: c.ExternalID, avail: pluginsdk.Available})
		}
	}
	return out
}

// unavailable marks every capability unavailable with the reason.
func (m *model) unavailable(reason string) []capState {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]capState, 0, len(m.dev.Capabilities))
	for _, c := range m.dev.Capabilities {
		if c.ExternalID == m.onlineID && m.onlineID != "" {
			// the connection sensor stays readable: it reports "off"
			out = append(out, capState{id: c.ExternalID, avail: pluginsdk.Available, value: map[string]any{"on": false}})
			continue
		}
		out = append(out, capState{id: c.ExternalID, avail: pluginsdk.Unavailable, reason: reason})
	}
	return out
}

// offline is the state of the "online" sensor alone: off.
func (m *model) offline() []capState {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.onlineID == "" {
		return nil
	}
	return []capState{{id: m.onlineID, avail: pluginsdk.Available, value: map[string]any{"on": false}}}
}
