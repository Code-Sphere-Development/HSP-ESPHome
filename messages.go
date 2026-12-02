package main

// Message types (the "id" option of api.proto) and the messages the plugin
// reads and writes.

const (
	msgHelloRequest        = 1
	msgHelloResponse       = 2
	msgConnectRequest      = 3 // password login, removed in ESPHome 2026.1
	msgConnectResponse     = 4
	msgDisconnectRequest   = 5
	msgDisconnectResponse  = 6
	msgPingRequest         = 7
	msgPingResponse        = 8
	msgDeviceInfoRequest   = 9
	msgDeviceInfoResponse  = 10
	msgListEntitiesRequest = 11
	msgListEntitiesDone    = 19
	msgSubscribeStates     = 20

	msgCameraImageResponse = 44
	msgCameraImageRequest  = 45

	msgCoverCommand   = 30
	msgFanCommand     = 31
	msgLightCommand   = 32
	msgSwitchCommand  = 33
	msgClimateCommand = 48
	msgNumberCommand  = 51
	msgSelectCommand  = 54
	msgLockCommand    = 60
	msgButtonCommand  = 62
	msgTextCommand    = 99
)

// API version the plugin speaks (1.10 is what current ESPHome and Home
// Assistant announce; the device answers with its own).
const (
	apiMajor = 1
	apiMinor = 10
)

// Entity kinds.
const (
	kBinarySensor = "binary_sensor"
	kCover        = "cover"
	kFan          = "fan"
	kLight        = "light"
	kSensor       = "sensor"
	kSwitch       = "switch"
	kTextSensor   = "text_sensor"
	kClimate      = "climate"
	kNumber       = "number"
	kSelect       = "select"
	kLock         = "lock"
	kButton       = "button"
	kEvent        = "event"
	kCamera       = "camera"
	kText         = "text"
	// Read-only, shown as diagnostic text sensors.
	kSiren      = "siren"
	kValve      = "valve"
	kMediaPlay  = "media_player"
	kAlarmPanel = "alarm_control_panel"
	kDate       = "date"
	kTime       = "time"
	kDateTime   = "datetime"
)

// listType and stateType map a ListEntities*Response / *StateResponse
// message type to the entity kind.
var listType = map[uint32]string{
	12: kBinarySensor, 13: kCover, 14: kFan, 15: kLight, 16: kSensor, 17: kSwitch, 18: kTextSensor,
	43: kCamera, 46: kClimate, 49: kNumber, 52: kSelect, 55: kSiren, 58: kLock, 61: kButton,
	63: kMediaPlay, 94: kAlarmPanel, 97: kText, 100: kDate, 103: kTime, 107: kEvent, 109: kValve, 112: kDateTime,
}

var stateType = map[uint32]string{
	21: kBinarySensor, 22: kCover, 23: kFan, 24: kLight, 25: kSensor, 26: kSwitch, 27: kTextSensor,
	47: kClimate, 50: kNumber, 53: kSelect, 56: kSiren, 59: kLock, 64: kMediaPlay, 95: kAlarmPanel,
	98: kText, 101: kDate, 104: kTime, 108: kEvent, 110: kValve, 113: kDateTime,
}

// Entity categories.
const (
	catNone       = 0
	catConfig     = 1
	catDiagnostic = 2
)

// helloResponse is the device's answer to HelloRequest.
type helloResponse struct {
	Major, Minor uint32
	ServerInfo   string
	Name         string
}

func encodeHello(clientInfo string) []byte {
	return new(writer).str(1, clientInfo).uint(2, apiMajor).uint(3, apiMinor).bytes()
}

func decodeHello(b []byte) (h helloResponse, err error) {
	err = fields(b, func(f field) error {
		switch {
		case f.num == 1 && f.isVarint():
			h.Major = f.u32()
		case f.num == 2 && f.isVarint():
			h.Minor = f.u32()
		case f.num == 3 && f.isBytes():
			h.ServerInfo = f.str()
		case f.num == 4 && f.isBytes():
			h.Name = f.str()
		}
		return nil
	})
	return h, err
}

func encodeConnect(password string) []byte { return new(writer).str(1, password).bytes() }

// decodeConnect returns whether the password was refused.
func decodeConnect(b []byte) (invalid bool, err error) {
	err = fields(b, func(f field) error {
		if f.num == 1 && f.isVarint() {
			invalid = f.bool()
		}
		return nil
	})
	return invalid, err
}

// subDevice is a sub-device announced by the node (ESPHome 2025.7+).
type subDevice struct {
	ID   uint32
	Name string
}

// deviceInfo is DeviceInfoResponse.
type deviceInfo struct {
	UsesPassword  bool
	Name          string
	MAC           string
	Version       string
	Model         string
	Manufacturer  string
	FriendlyName  string
	SuggestedArea string
	ProjectName   string
	ProjectVer    string
	SubDevices    []subDevice
}

func decodeDeviceInfo(b []byte) (d deviceInfo, err error) {
	err = fields(b, func(f field) error {
		switch {
		case f.num == 1 && f.isVarint():
			d.UsesPassword = f.bool()
		case f.num == 2 && f.isBytes():
			d.Name = f.str()
		case f.num == 3 && f.isBytes():
			d.MAC = f.str()
		case f.num == 4 && f.isBytes():
			d.Version = f.str()
		case f.num == 6 && f.isBytes():
			d.Model = f.str()
		case f.num == 8 && f.isBytes():
			d.ProjectName = f.str()
		case f.num == 9 && f.isBytes():
			d.ProjectVer = f.str()
		case f.num == 12 && f.isBytes():
			d.Manufacturer = f.str()
		case f.num == 13 && f.isBytes():
			d.FriendlyName = f.str()
		case f.num == 16 && f.isBytes():
			d.SuggestedArea = f.str()
		case f.num == 20 && f.isBytes():
			var s subDevice
			if fields(f.raw, func(g field) error {
				switch {
				case g.num == 1 && g.isVarint():
					s.ID = g.u32()
				case g.num == 2 && g.isBytes():
					s.Name = g.str()
				}
				return nil
			}) == nil {
				d.SubDevices = append(d.SubDevices, s)
			}
		}
		return nil
	})
	return d, err
}

// entityInfo is the union of the ListEntities*Response messages: the fields
// every entity has plus those of its kind.
type entityInfo struct {
	Kind        string
	Key         uint32
	ObjectID    string
	Name        string
	Icon        string
	Disabled    bool
	Category    int
	DeviceID    uint32
	DeviceClass string

	// sensor, number
	Unit     string
	Accuracy int32
	// sensor
	StateClass int
	// binary_sensor
	StatusSensor bool
	// cover, valve
	AssumedState                         bool
	SupportsPosition, SupportsTilt, Stop bool
	// fan
	Oscillation, Speed, Direction bool
	SpeedCount                    int32
	PresetModes                   []string
	// light
	ColorModes           []uint32
	MinMireds, MaxMireds float32
	Effects              []string
	// climate
	CurrentTemp, TwoPoint, Action   bool
	ClimateModes                    []uint32
	MinTemp, MaxTemp, TempStep      float32
	FanModes, SwingModes, Presets   []uint32
	CustomFanModes, CustomPresets   []string
	CurrentHumidity, TargetHumidity bool
	MinHumidity, MaxHumidity        float32
	// number
	Min, Max, Step float32
	// select, event
	Options []string // select options, event types
	// lock
	SupportsOpen, RequiresCode bool
	// text
	MinLen, MaxLen uint32
	TextMode       uint32
}

// decodeInfo decodes a ListEntities*Response; ok is false for message types
// that are not entities this plugin knows.
func decodeInfo(typ uint32, b []byte) (e entityInfo, ok bool, err error) {
	kind, ok := listType[typ]
	if !ok {
		return e, false, nil
	}
	e.Kind = kind
	err = fields(b, func(f field) error {
		decodeCommon(&e, f)
		decodeSpecific(&e, f)
		return nil
	})
	return e, true, err
}

// commonField gives the field numbers of the fields every entity has; they
// differ between kinds because api.proto numbers them in declaration order.
type commonField struct{ icon, disabled, category, deviceID, deviceClass int }

var commonFields = map[string]commonField{
	kBinarySensor: {8, 7, 9, 10, 5},
	kCover:        {10, 9, 11, 13, 8},
	kFan:          {10, 9, 11, 13, 0},
	kLight:        {14, 13, 15, 16, 0},
	kSensor:       {5, 12, 13, 14, 9},
	kSwitch:       {5, 7, 8, 10, 9},
	kTextSensor:   {5, 6, 7, 9, 8},
	kClimate:      {19, 18, 20, 26, 0},
	kNumber:       {5, 9, 10, 14, 13},
	kSelect:       {5, 7, 8, 9, 0},
	kLock:         {5, 6, 7, 12, 0},
	kButton:       {5, 6, 7, 9, 8},
	kEvent:        {5, 6, 7, 10, 8},
	kText:         {5, 6, 7, 12, 0},
	kCamera:       {6, 5, 7, 8, 0},
	kSiren:        {5, 6, 10, 11, 0},
	kValve:        {5, 6, 7, 12, 8},
	kMediaPlay:    {5, 6, 7, 10, 0},
	kAlarmPanel:   {5, 6, 7, 11, 0},
	kDate:         {5, 6, 7, 8, 0},
	kTime:         {5, 6, 7, 8, 0},
	kDateTime:     {5, 6, 7, 8, 0},
}

func decodeCommon(e *entityInfo, f field) {
	switch {
	case f.num == 1 && f.isBytes():
		e.ObjectID = f.str()
		return
	case f.num == 2 && f.isFixed32():
		e.Key = f.u32()
		return
	case f.num == 3 && f.isBytes():
		e.Name = f.str()
		return
	}
	c, ok := commonFields[e.Kind]
	if !ok {
		return
	}
	switch f.num {
	case c.icon:
		if f.isBytes() {
			e.Icon = f.str()
		}
	case c.disabled:
		if f.isVarint() {
			e.Disabled = f.bool()
		}
	case c.category:
		if f.isVarint() {
			e.Category = int(f.v)
		}
	case c.deviceID:
		if f.isVarint() {
			e.DeviceID = f.u32()
		}
	case c.deviceClass:
		if f.isBytes() {
			e.DeviceClass = f.str()
		}
	}
}

func decodeSpecific(e *entityInfo, f field) {
	n := f.num
	switch e.Kind {
	case kBinarySensor:
		if n == 6 {
			e.StatusSensor = f.bool()
		}
	case kCover:
		switch n {
		case 5:
			e.AssumedState = f.bool()
		case 6:
			e.SupportsPosition = f.bool()
		case 7:
			e.SupportsTilt = f.bool()
		case 12:
			e.Stop = f.bool()
		}
	case kValve:
		switch n {
		case 9:
			e.AssumedState = f.bool()
		case 10:
			e.SupportsPosition = f.bool()
		case 11:
			e.Stop = f.bool()
		}
	case kFan:
		switch n {
		case 5:
			e.Oscillation = f.bool()
		case 6:
			e.Speed = f.bool()
		case 7:
			e.Direction = f.bool()
		case 8:
			e.SpeedCount = f.i32()
		case 12:
			if f.isBytes() {
				e.PresetModes = append(e.PresetModes, f.str())
			}
		}
	case kLight:
		switch n {
		case 12:
			e.ColorModes = appendEnums(e.ColorModes, f)
		case 9:
			e.MinMireds = f.f32()
		case 10:
			e.MaxMireds = f.f32()
		case 11:
			if f.isBytes() {
				e.Effects = append(e.Effects, f.str())
			}
		}
	case kSensor:
		switch n {
		case 6:
			e.Unit = f.str()
		case 7:
			e.Accuracy = f.i32()
		case 10:
			e.StateClass = int(f.v)
		}
	case kNumber:
		switch n {
		case 6:
			e.Min = f.f32()
		case 7:
			e.Max = f.f32()
		case 8:
			e.Step = f.f32()
		case 11:
			e.Unit = f.str()
		}
	case kSelect:
		if n == 6 && f.isBytes() {
			e.Options = append(e.Options, f.str())
		}
	case kEvent:
		if n == 9 && f.isBytes() {
			e.Options = append(e.Options, f.str())
		}
	case kLock:
		switch n {
		case 9:
			e.SupportsOpen = f.bool()
		case 10:
			e.RequiresCode = f.bool()
		}
	case kText:
		switch n {
		case 8:
			e.MinLen = f.u32()
		case 9:
			e.MaxLen = f.u32()
		case 11:
			e.TextMode = f.u32()
		}
	case kClimate:
		switch n {
		case 5:
			e.CurrentTemp = f.bool()
		case 6:
			e.TwoPoint = f.bool()
		case 7:
			e.ClimateModes = appendEnums(e.ClimateModes, f)
		case 8:
			e.MinTemp = f.f32()
		case 9:
			e.MaxTemp = f.f32()
		case 10:
			e.TempStep = f.f32()
		case 12:
			e.Action = f.bool()
		case 13:
			e.FanModes = appendEnums(e.FanModes, f)
		case 14:
			e.SwingModes = appendEnums(e.SwingModes, f)
		case 15:
			if f.isBytes() {
				e.CustomFanModes = append(e.CustomFanModes, f.str())
			}
		case 16:
			e.Presets = appendEnums(e.Presets, f)
		case 17:
			if f.isBytes() {
				e.CustomPresets = append(e.CustomPresets, f.str())
			}
		case 22:
			e.CurrentHumidity = f.bool()
		case 23:
			e.TargetHumidity = f.bool()
		case 24:
			e.MinHumidity = f.f32()
		case 25:
			e.MaxHumidity = f.f32()
		}
	}
}

// appendEnums reads a repeated enum, packed (proto3 default) or not.
func appendEnums(dst []uint32, f field) []uint32 {
	if f.isVarint() {
		return append(dst, f.u32())
	}
	if !f.isBytes() {
		return dst
	}
	b := f.raw
	for len(b) > 0 {
		var v uint64
		var shift uint
		i := 0
		for ; i < len(b) && i < 10; i++ {
			v |= uint64(b[i]&0x7f) << shift
			shift += 7
			if b[i]&0x80 == 0 {
				i++
				break
			}
		}
		if i == 0 || i > len(b) {
			break
		}
		dst = append(dst, uint32(v))
		b = b[i:]
	}
	return dst
}

// entityState is the union of the *StateResponse messages.
type entityState struct {
	Kind    string
	Key     uint32
	Missing bool
	On      bool    // binary_sensor, switch, fan, light, siren
	Float   float32 // sensor, number, valve position
	Text    string  // text_sensor, select, text, event type
	Enum    uint32  // lock, alarm panel, media player state, cover/valve operation

	// cover
	Position, Tilt float32
	// fan
	Oscillating bool
	FanDir      uint32
	SpeedLevel  int32
	PresetMode  string
	// light
	Brightness, ColorBrightness float32
	ColorMode                   uint32
	Red, Green, Blue, White     float32
	ColorTemp                   float32
	ColdWhite, WarmWhite        float32
	Effect                      string
	// climate
	Mode                       uint32
	CurTemp, TargetTemp        float32
	TargetLow, TargetHigh      float32
	ClimateAction              uint32
	FanMode, SwingMode, Preset uint32
	CustomFan, CustomPreset    string
	CurHumidity, TargetHum     float32
	// media player
	Volume float32
	Muted  bool
	// date, time, datetime
	A, B, C uint32
}

// decodeState decodes a *StateResponse; ok is false for other messages.
func decodeState(typ uint32, b []byte) (s entityState, ok bool, err error) {
	kind, ok := stateType[typ]
	if !ok {
		return s, false, nil
	}
	s.Kind = kind
	err = fields(b, func(f field) error {
		if f.num == 1 && f.isFixed32() {
			s.Key = f.u32()
			return nil
		}
		decodeStateField(&s, f)
		return nil
	})
	return s, true, err
}

func decodeStateField(s *entityState, f field) {
	n := f.num
	switch s.Kind {
	case kBinarySensor:
		switch n {
		case 2:
			s.On = f.bool()
		case 3:
			s.Missing = f.bool()
		}
	case kSwitch, kSiren:
		if n == 2 {
			s.On = f.bool()
		}
		if n == 4 && s.Kind == kSwitch {
			s.Missing = f.bool()
		}
	case kSensor, kNumber:
		switch n {
		case 2:
			s.Float = f.f32()
		case 3:
			s.Missing = f.bool()
		}
	case kTextSensor, kSelect, kText:
		switch n {
		case 2:
			s.Text = f.str()
		case 3:
			s.Missing = f.bool()
		}
	case kEvent:
		if n == 2 {
			s.Text = f.str()
		}
	case kCover:
		switch n {
		case 3:
			s.Position = f.f32()
		case 4:
			s.Tilt = f.f32()
		case 5:
			s.Enum = f.u32()
		}
	case kValve:
		switch n {
		case 2:
			s.Position = f.f32()
		case 3:
			s.Enum = f.u32()
		}
	case kFan:
		switch n {
		case 2:
			s.On = f.bool()
		case 3:
			s.Oscillating = f.bool()
		case 5:
			s.FanDir = f.u32()
		case 6:
			s.SpeedLevel = f.i32()
		case 7:
			s.PresetMode = f.str()
		}
	case kLight:
		switch n {
		case 2:
			s.On = f.bool()
		case 3:
			s.Brightness = f.f32()
		case 4:
			s.Red = f.f32()
		case 5:
			s.Green = f.f32()
		case 6:
			s.Blue = f.f32()
		case 7:
			s.White = f.f32()
		case 8:
			s.ColorTemp = f.f32()
		case 9:
			s.Effect = f.str()
		case 10:
			s.ColorBrightness = f.f32()
		case 11:
			s.ColorMode = f.u32()
		case 12:
			s.ColdWhite = f.f32()
		case 13:
			s.WarmWhite = f.f32()
		}
	case kClimate:
		switch n {
		case 2:
			s.Mode = f.u32()
		case 3:
			s.CurTemp = f.f32()
		case 4:
			s.TargetTemp = f.f32()
		case 5:
			s.TargetLow = f.f32()
		case 6:
			s.TargetHigh = f.f32()
		case 8:
			s.ClimateAction = f.u32()
		case 9:
			s.FanMode = f.u32()
		case 10:
			s.SwingMode = f.u32()
		case 11:
			s.CustomFan = f.str()
		case 12:
			s.Preset = f.u32()
		case 13:
			s.CustomPreset = f.str()
		case 14:
			s.CurHumidity = f.f32()
		case 15:
			s.TargetHum = f.f32()
		case 17:
			s.Missing = f.bool()
		}
	case kLock, kAlarmPanel:
		if n == 2 {
			s.Enum = f.u32()
		}
	case kMediaPlay:
		switch n {
		case 2:
			s.Enum = f.u32()
		case 3:
			s.Volume = f.f32()
		case 4:
			s.Muted = f.bool()
		}
	case kDate:
		switch n {
		case 2:
			s.Missing = f.bool()
		case 3:
			s.A = f.u32()
		case 4:
			s.B = f.u32()
		case 5:
			s.C = f.u32()
		}
	case kTime:
		switch n {
		case 2:
			s.Missing = f.bool()
		case 3:
			s.A = f.u32()
		case 4:
			s.B = f.u32()
		case 5:
			s.C = f.u32()
		}
	case kDateTime:
		switch n {
		case 2:
			s.Missing = f.bool()
		case 3:
			s.A = f.u32()
		}
	}
}
