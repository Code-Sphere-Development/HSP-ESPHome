package main

import "strings"

// defaultLocale is used when the core sends no or an unknown language.
const defaultLocale = "de"

// normalizeLocale reduces the system language sent by the core ("de", "en",
// perhaps "de-DE") to a supported one; anything else becomes "de".
func normalizeLocale(locale string) string {
	l := strings.ToLower(strings.TrimSpace(locale))
	if i := strings.IndexAny(l, "-_"); i > 0 {
		l = l[:i]
	}
	if l == "de" || l == "en" {
		return l
	}
	return defaultLocale
}

// Names of the capabilities the plugin adds next to an entity's main one.
var textDE = map[string]string{
	"oscillation": "Oszillation", "direction": "Richtung", "preset": "Voreinstellung", "fan_mode": "Lüfterstufe",
	"swing_mode": "Schwenken", "effect": "Effekt", "tilt": "Neigung", "target_low": "Zieltemperatur unten",
	"target_high": "Zieltemperatur oben", "humidity": "Luftfeuchtigkeit", "target_humidity": "Ziel-Luftfeuchtigkeit",
	"status": "Status", "camera": "Kamera",
	"online": "Online", "firmware": "Firmware", "project_version": "Projektversion",
}

var textEN = map[string]string{
	"oscillation": "Oscillation", "direction": "Direction", "preset": "Preset", "fan_mode": "Fan mode",
	"swing_mode": "Swing", "effect": "Effect", "tilt": "Tilt", "target_low": "Target temperature low",
	"target_high": "Target temperature high", "humidity": "Humidity", "target_humidity": "Target humidity",
	"status": "Status", "camera": "Camera",
	"online": "Online", "firmware": "Firmware", "project_version": "Project version",
}

// text returns the name with the given key in the locale (normalized here).
func text(locale, key string) string {
	if normalizeLocale(locale) == "en" {
		return textEN[key]
	}
	return textDE[key]
}

// Display texts of raw values, per locale (value_labels / mode_labels).
var labelsDE = map[string]string{
	// climate modes
	"off": "Aus", "heat_cool": "Heizen/Kühlen", "cool": "Kühlen", "heat": "Heizen", "fan_only": "Nur Lüfter",
	"dry": "Entfeuchten", "auto": "Automatik",
	// fan modes
	"on": "An", "low": "Niedrig", "medium": "Mittel", "high": "Hoch", "middle": "Mitte", "focus": "Fokus",
	"diffuse": "Diffus", "quiet": "Leise",
	// swing
	"both": "Beide", "vertical": "Vertikal", "horizontal": "Horizontal",
	// presets
	"none": "Keine", "home": "Zuhause", "away": "Abwesend", "boost": "Boost", "comfort": "Komfort", "eco": "Eco",
	"sleep": "Schlafen", "activity": "Aktivität",
	// fan direction
	"forward": "Vorwärts", "reverse": "Rückwärts",
	// media player, alarm panel, siren
	"idle": "Bereit", "playing": "Spielt", "paused": "Pausiert", "announcing": "Ansage",
	"disarmed": "Unscharf", "armed_home": "Scharf (zu Hause)", "armed_away": "Scharf (abwesend)",
	"armed_night": "Scharf (Nacht)", "armed_vacation": "Scharf (Urlaub)", "armed_custom_bypass": "Scharf (Ausnahmen)",
	"pending": "Wartet", "arming": "Wird scharf", "disarming": "Wird unscharf", "triggered": "Ausgelöst",
}

var labelsEN = map[string]string{
	"off": "Off", "heat_cool": "Heat/Cool", "cool": "Cool", "heat": "Heat", "fan_only": "Fan only",
	"dry": "Dry", "auto": "Auto",
	"on": "On", "low": "Low", "medium": "Medium", "high": "High", "middle": "Middle", "focus": "Focus",
	"diffuse": "Diffuse", "quiet": "Quiet",
	"both": "Both", "vertical": "Vertical", "horizontal": "Horizontal",
	"none": "None", "home": "Home", "away": "Away", "boost": "Boost", "comfort": "Comfort", "eco": "Eco",
	"sleep": "Sleep", "activity": "Activity",
	"forward": "Forward", "reverse": "Reverse",
	"idle": "Idle", "playing": "Playing", "paused": "Paused", "announcing": "Announcing",
	"disarmed": "Disarmed", "armed_home": "Armed (home)", "armed_away": "Armed (away)",
	"armed_night": "Armed (night)", "armed_vacation": "Armed (vacation)", "armed_custom_bypass": "Armed (bypass)",
	"pending": "Pending", "arming": "Arming", "disarming": "Disarming", "triggered": "Triggered",
}

// labelsFor maps each raw value in raw to its text; values without a text
// (device-specific custom modes) are left out and shown as they are.
func labelsFor(locale string, raw []string) map[string]string {
	src := labelsDE
	if normalizeLocale(locale) == "en" {
		src = labelsEN
	}
	out := map[string]string{}
	for _, r := range raw {
		if l, ok := src[r]; ok {
			out[r] = l
		}
	}
	return out
}
