package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"time"
)

const (
	defaultMaxBackoff = 60
	minMaxBackoff     = 5
	maxMaxBackoff     = 600
)

// config is the plugin configuration (plugin/schema.json).
type config struct {
	MaxBackoffSeconds int `json:"max_backoff_seconds"`
}

func defaultConfig() config { return config{MaxBackoffSeconds: defaultMaxBackoff} }

func (c config) maxBackoff() time.Duration { return time.Duration(c.MaxBackoffSeconds) * time.Second }

// parseConfig reads and validates the configuration; empty means defaults.
func parseConfig(raw json.RawMessage) (config, error) {
	c := defaultConfig()
	if len(bytes.TrimSpace(raw)) == 0 {
		return c, nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var in struct {
		MaxBackoffSeconds *int `json:"max_backoff_seconds"`
	}
	if err := dec.Decode(&in); err != nil {
		return c, fmt.Errorf("configuration is not valid: %w", err)
	}
	if in.MaxBackoffSeconds != nil {
		v := *in.MaxBackoffSeconds
		if v < minMaxBackoff || v > maxMaxBackoff {
			return c, fmt.Errorf("max_backoff_seconds must be between %d and %d", minMaxBackoff, maxMaxBackoff)
		}
		c.MaxBackoffSeconds = v
	}
	return c, nil
}
