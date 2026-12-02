package main

import (
	"net"
	"testing"

	"github.com/hashicorp/mdns"
)

func TestEntryToFound(t *testing.T) {
	f, ok := entryToFound(&mdns.ServiceEntry{Name: "living-room._esphomelib._tcp.local.", AddrV4: net.ParseIP("192.168.1.20"), Port: 6053,
		InfoFields: []string{"friendly_name=Living Room", "version=2025.1.0", "mac=aabbccddee01", "board=esp32dev", "api_encryption=Noise_NNpsk0_25519_ChaChaPoly_SHA256"}})
	if !ok || f.Name != "living-room" || f.Host != "192.168.1.20" || f.MAC != "aa:bb:cc:dd:ee:01" || !f.Encrypted || f.FriendlyName != "Living Room" || f.Board != "esp32dev" {
		t.Errorf("found = %+v ok=%v", f, ok)
	}
	f, ok = entryToFound(&mdns.ServiceEntry{Name: "plain._esphomelib._tcp.local.", AddrV4: net.ParseIP("10.0.0.2")})
	if !ok || f.Encrypted || f.Port != defaultPort {
		t.Errorf("plain = %+v", f)
	}
	if _, ok := entryToFound(&mdns.ServiceEntry{Name: "x._esphomelib._tcp.local."}); ok {
		t.Error("entry without an address accepted")
	}
	if _, ok := entryToFound(&mdns.ServiceEntry{Name: "x", AddrV6: net.ParseIP("fe80::1")}); ok {
		t.Error("link-local IPv6 accepted")
	}
}

func TestSortFound(t *testing.T) {
	l := sortFound([]found{{Name: "b", Host: "1.1.1.2", Port: 6053}, {Name: "z", FriendlyName: "Alpha", Host: "1.1.1.3", Port: 6053},
		{Name: "a", Host: "1.1.1.4", Port: 6053}, {Name: "a2", Host: "1.1.1.4", Port: 6053}})
	if len(l) != 3 || l[0].Name != "a" || l[1].FriendlyName != "Alpha" || l[2].Name != "b" {
		t.Errorf("sorted = %+v", l)
	}
}

func TestGuardedDialerRefusesPublicAddresses(t *testing.T) {
	for ip, want := range map[string]bool{"192.168.1.1": true, "10.1.2.3": true, "172.16.0.1": true, "127.0.0.1": true, "169.254.1.1": true,
		"fd00::1": true, "8.8.8.8": false, "1.1.1.1": false, "2001:4860:4860::8888": false} {
		if got := isLocalIP(net.ParseIP(ip)); got != want {
			t.Errorf("isLocalIP(%s) = %v", ip, got)
		}
	}
	d := guardedDialer()
	if err := d.Control("tcp", "8.8.8.8:6053", nil); err != errNotLocal {
		t.Errorf("public address: %v", err)
	}
	if err := d.Control("tcp", "192.168.1.5:6053", nil); err != nil {
		t.Errorf("private address: %v", err)
	}
	if err := d.Control("tcp", "nonsense", nil); err == nil {
		t.Error("malformed address accepted")
	}
	if errCodeOf(errNotLocal) != "not_local" {
		t.Error("code")
	}
}
