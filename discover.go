package main

import (
	"context"
	"errors"
	"io"
	"log"
	"net"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/hashicorp/mdns"
)

const (
	defaultPort   = 6053
	esphomeSvc    = "_esphomelib._tcp"
	browseTimeout = 4 * time.Second
)

// found is a node seen by mDNS.
type found struct {
	Name         string `json:"name"` // node name (hostname)
	FriendlyName string `json:"friendly_name"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	MAC          string `json:"mac"`
	Version      string `json:"version"`
	Board        string `json:"board"`
	Encrypted    bool   `json:"encrypted"`
}

// entryToFound reads an mDNS service entry. The TXT record carries mac,
// version, board, friendly_name and, when the API is encrypted,
// api_encryption.
func entryToFound(e *mdns.ServiceEntry) (found, bool) {
	var f found
	switch {
	case len(e.AddrV4) > 0:
		f.Host = e.AddrV4.String()
	case len(e.AddrV6) > 0 && !e.AddrV6.IsLinkLocalUnicast():
		f.Host = e.AddrV6.String() // link-local addresses need a zone: not usable
	default:
		return f, false
	}
	f.Port = e.Port
	if f.Port <= 0 || f.Port > 65535 {
		f.Port = defaultPort
	}
	f.Name = e.Name
	if i := strings.Index(f.Name, "."+esphomeSvc); i > 0 {
		f.Name = f.Name[:i]
	}
	f.Name = strings.ReplaceAll(f.Name, `\.`, ".")
	for _, kv := range e.InfoFields {
		k, v, ok := strings.Cut(kv, "=")
		if !ok {
			continue
		}
		switch strings.ToLower(k) {
		case "mac":
			f.MAC = formatMAC(v)
		case "version":
			f.Version = v
		case "board":
			f.Board = v
		case "friendly_name":
			f.FriendlyName = v
		case "api_encryption":
			f.Encrypted = v != ""
		}
	}
	if f.Name == "" {
		return f, false
	}
	return f, true
}

// formatMAC turns "aabbccddeeff" into "aa:bb:cc:dd:ee:ff"; anything else is
// returned as is.
func formatMAC(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) != 12 {
		return s
	}
	var parts []string
	for i := 0; i < 12; i += 2 {
		parts = append(parts, s[i:i+2])
	}
	return strings.Join(parts, ":")
}

// browseESPHome finds nodes by mDNS (_esphomelib._tcp) within the timeout.
func browseESPHome(ctx context.Context, timeout time.Duration) ([]found, error) {
	entries := make(chan *mdns.ServiceEntry, 32)
	errc := make(chan error, 1)
	go func() {
		p := mdns.DefaultParams(esphomeSvc)
		p.Entries, p.Timeout = entries, timeout
		p.DisableIPv6 = true
		p.Logger = log.New(io.Discard, "", 0)
		errc <- mdns.Query(p)
		close(entries)
	}()
	var list []found
	for {
		select {
		case <-ctx.Done():
			return sortFound(list), ctx.Err()
		case e, ok := <-entries:
			if !ok {
				return sortFound(list), <-errc
			}
			if f, ok := entryToFound(e); ok {
				list = append(list, f)
			}
		}
	}
}

// sortFound sorts by display name, then host, and drops repeated hosts.
func sortFound(l []found) []found {
	label := func(f found) string {
		if f.FriendlyName != "" {
			return strings.ToLower(f.FriendlyName)
		}
		return strings.ToLower(f.Name)
	}
	sort.SliceStable(l, func(i, j int) bool {
		if a, b := label(l[i]), label(l[j]); a != b {
			return a < b
		}
		return l[i].Host < l[j].Host
	})
	out := make([]found, 0, len(l))
	seen := map[string]bool{}
	for _, f := range l {
		k := f.Host + ":" + strconv.Itoa(f.Port)
		if seen[k] {
			continue
		}
		seen[k] = true
		out = append(out, f)
	}
	return out
}

var errNotLocal = errors.New("the address is not in a private network")

// isLocalIP says whether ip is on a private network: the plugin talks only to
// devices in the home network (private, unique local, link-local, loopback).
func isLocalIP(ip net.IP) bool {
	return ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast()
}

// guardedDialer connects only to local addresses; the check runs on the
// resolved address, so a host name cannot lead elsewhere.
func guardedDialer() *net.Dialer {
	return &net.Dialer{
		Timeout: 8 * time.Second,
		Control: func(_, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			if ip := net.ParseIP(host); ip == nil || !isLocalIP(ip) {
				return errNotLocal
			}
			return nil
		},
	}
}
