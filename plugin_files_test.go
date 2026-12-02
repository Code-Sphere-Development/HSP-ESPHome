package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The core validates the manifest itself (make check runs market pack).
// These tests check what market pack does not: the declared values, the
// configuration schema, the texts and the sandbox rules of the page.

const pageFile = "esphome-page.js"

func readTexts(t *testing.T) map[string]map[string]string {
	t.Helper()
	texts := map[string]map[string]string{}
	for _, lang := range []string{"de", "en"} {
		b, err := os.ReadFile(filepath.Join("plugin", "i18n", lang+".json"))
		if err != nil {
			t.Fatal(err)
		}
		tx := map[string]string{}
		if err := json.Unmarshal(b, &tx); err != nil {
			t.Fatal(err)
		}
		texts[lang] = tx
	}
	return texts
}

func readPage(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("plugin", "ui", pageFile))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestManifest(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("plugin", "plugin.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m := string(raw)
	got := map[string]string{}
	for _, line := range strings.Split(m, "\n") {
		line, _, _ = strings.Cut(line, "#")
		k, v, ok := strings.Cut(line, ":")
		if ok && !strings.HasPrefix(k, " ") {
			got[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	want := map[string]string{"id": "esphome", "name": "{de: ESPHome, en: ESPHome}", "protocol": "1",
		"executable": "plugin-esphome", "config_schema": "schema.json", "translations": "i18n"}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s = %q, want %q", k, got[k], v)
		}
	}
	if !regexp.MustCompile(`^\d+\.\d+\.\d+$`).MatchString(got["version"]) {
		t.Errorf("version %q", got["version"])
	}
	for _, k := range []string{"builtin", "needs", "provides"} {
		if _, ok := got[k]; ok {
			t.Errorf("unexpected %s", k)
		}
	}
	for _, w := range []string{"element: esphome-page", "element: esphome-add-page", "script: ui/esphome-page.js", "add_device:", "page: add"} {
		if !strings.Contains(m, w) {
			t.Errorf("manifest lacks %q", w)
		}
	}
	if n := strings.Count(m, "min: admin"); n != 8 { // 2 pages + 6 actions
		t.Errorf("%d admin-only entries, want 8", n)
	}
	for _, bad := range []string{"min: control", "min: view"} {
		if strings.Contains(m, bad) {
			t.Errorf("manifest has %q", bad)
		}
	}
	for _, a := range []string{"status", "list", "discover", "add", "remove", "set_key"} {
		if !strings.Contains(m, "{id: "+a+", min: admin}") {
			t.Errorf("action %s missing or not admin-only", a)
		}
	}
	if _, err := os.Stat(filepath.Join("plugin", "ui", pageFile)); err != nil {
		t.Error(err)
	}
}

func TestSchema(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("plugin", "schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Type       string   `json:"type"`
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type    string `json:"type"`
			Title   string `json:"title"`
			Default any    `json:"default"`
			Min     *int   `json:"minimum"`
			Max     *int   `json:"maximum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	if s.Type != "object" || len(s.Required) != 0 || len(s.Properties) != 1 {
		t.Errorf("schema = %+v", s)
	}
	p := s.Properties["max_backoff_seconds"]
	if p.Type != "integer" || p.Min == nil || *p.Min != minMaxBackoff || p.Max == nil || *p.Max != maxMaxBackoff || p.Default != float64(defaultMaxBackoff) {
		t.Errorf("max_backoff_seconds = %+v", p)
	}
	for lang, tx := range readTexts(t) {
		if tx[p.Title] == "" {
			t.Errorf("%s: no text for %q", lang, p.Title)
		}
	}
}

func TestTextsComplete(t *testing.T) {
	texts := readTexts(t)
	for k, v := range texts["de"] {
		if v == "" || texts["en"][k] == "" {
			t.Errorf("key %s: de %q, en %q", k, v, texts["en"][k])
		}
	}
	for k := range texts["en"] {
		if texts["de"][k] == "" {
			t.Errorf("key %s missing in de", k)
		}
	}
}

var keyRe = regexp.MustCompile(`'(esphome\.(?:ui|add|val|err)\.[a-z_.]+)'`)

// Every text key the page uses exists in both languages, and no stale keys
// remain (err.*, ui.status.* and config.* are looked up dynamically).
func TestPageTextKeysBothWays(t *testing.T) {
	js := readPage(t)
	used := map[string]bool{}
	for _, m := range keyRe.FindAllStringSubmatch(js, -1) {
		used[m[1]] = true
	}
	if len(used) < 30 {
		t.Fatalf("found only %d keys", len(used))
	}
	for lang, tx := range readTexts(t) {
		for k := range used {
			if tx[k] == "" {
				t.Errorf("%s: no text for %s", lang, k)
			}
		}
		for k := range tx {
			dynamic := strings.HasPrefix(k, "esphome.err.") || strings.HasPrefix(k, "esphome.config.")
			if !used[k] && !dynamic {
				t.Errorf("%s: key %s is not used by the page", lang, k)
			}
		}
	}
}

// Every error code the plugin can return to the page has a text.
func TestErrorCodesHaveTexts(t *testing.T) {
	codes := []string{"needs_key", "invalid_key", "plaintext", "invalid_password", "not_local", "wrong_device", "protocol",
		"unreachable", "duplicate", "too_many", "storage_failed", "not_found", "discovery_failed", "invalid_args"}
	for lang, tx := range readTexts(t) {
		for _, c := range codes {
			if tx["esphome.err."+c] == "" {
				t.Errorf("%s: no text for error %s", lang, c)
			}
		}
	}
	for _, c := range []string{"online", "offline", "connecting"} {
		for lang, tx := range readTexts(t) {
			if tx["esphome.ui.status."+c] == "" {
				t.Errorf("%s: status %s missing", lang, c)
			}
		}
	}
}

// The page runs in a sandboxed iframe (allow-scripts only, opaque origin):
// no form submit, no window.top, no fetch except the guarded text fallback.
func TestPageWorksInSandbox(t *testing.T) {
	js := readPage(t)
	for _, bad := range []string{"createElement('form'", "el('form'", "addEventListener('submit'", "window.top", "window.parent", "parent.", "XMLHttpRequest", "localStorage", "document.cookie", "innerHTML"} {
		if strings.Contains(js, bad) {
			t.Errorf("page uses %q, which does not work in the sandbox", bad)
		}
	}
	if n := strings.Count(js, "fetch("); n != 1 || !strings.Contains(js, "window.origin === 'null'") {
		t.Errorf("%d fetch calls, the only one must be the text fallback guarded against the sandbox", n)
	}
	if !strings.Contains(js, "window.smarthome.t") || strings.Index(js, "window.smarthome.t") > strings.Index(js, "texts[key]") {
		t.Error("window.smarthome.t must be asked before the fallback texts")
	}
	if !strings.Contains(js, "type: 'button'") || !strings.Contains(js, "ev.key === 'Enter'") {
		t.Error("buttons must be type=button and Enter handled by hand")
	}
	if !strings.Contains(js, "window.smarthome.pluginAction(") {
		t.Error("actions must go through pluginAction")
	}
	for _, call := range regexp.MustCompile(`call\('(\w+)'`).FindAllStringSubmatch(js, -1) {
		switch call[1] {
		case "list", "add", "remove", "discover", "set_key":
		default:
			t.Errorf("page calls action %q", call[1])
		}
	}
	// keys typed on the page are password fields
	if !strings.Contains(js, "type: 'password'") {
		t.Error("key fields must be password inputs")
	}
}

func TestNames(t *testing.T) {
	for in, want := range map[string]string{"de": "de", "EN": "en", "en-US": "en", "de_DE": "de", "fr": "de", "": "de"} {
		if got := normalizeLocale(in); got != want {
			t.Errorf("normalizeLocale(%q) = %q, want %q", in, got, want)
		}
	}
	for k := range textDE {
		if textEN[k] == "" {
			t.Errorf("text %s missing in en", k)
		}
	}
	for k := range textEN {
		if textDE[k] == "" {
			t.Errorf("text %s missing in de", k)
		}
	}
	for k := range labelsDE {
		if labelsEN[k] == "" {
			t.Errorf("label %s missing in en", k)
		}
	}
	for k := range labelsEN {
		if labelsDE[k] == "" {
			t.Errorf("label %s missing in de", k)
		}
	}
	if text("en", "tilt") != "Tilt" || text("xx", "tilt") != "Neigung" {
		t.Error("text lookup")
	}
	// every raw value the model uses has a label
	for _, list := range [][]string{climateModes, fanModes, swingModes, presets, fanDirections, alarmStates} {
		for _, v := range list {
			if labelsDE[v] == "" {
				t.Errorf("no label for %s", v)
			}
		}
	}
}

func TestDiscoveryEntry(t *testing.T) {
	if formatMAC("aabbccddee01") != "aa:bb:cc:dd:ee:01" || formatMAC("xyz") != "xyz" {
		t.Error("formatMAC")
	}
}
