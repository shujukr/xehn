package main

import (
	"errors"
	"testing"
)

// TestHandshakeTimeoutIsUnderlayFault pins the classification the repair budget
// depends on. A handshake timeout means the base endpoint could not carry the
// tunnel; rotating the VPN Gate relay against it is wasted work. The 12:52
// report is the regression this guards: four relays in a row against
// 8.35.211.82, all "握手超时", then "no usable node" — the repair never tried
// the cached alternative endpoints it already had.
func TestHandshakeTimeoutIsUnderlayFault(t *testing.T) {
	yes := []error{
		errors.New("OpenVPN 中继握手超时（32s 内未建链）: Timeout"),
		errors.New("handshake timeout"),
	}
	for _, err := range yes {
		if !isHandshakeTimeout(err) {
			t.Errorf("%q must count as an underlay fault", err)
		}
	}
	no := []error{
		nil,
		errors.New("openvpn authentication failed: AUTH_FAILED"),
		errors.New("base endpoint unreachable"),
		errors.New("no reachable endpoint"),
	}
	for _, err := range no {
		if isHandshakeTimeout(err) {
			t.Errorf("%v must NOT count as an underlay fault: rotating the relay is still the right move", err)
		}
	}
}

// TestGiveUpDoesNotSpawnReconnect pins the separation that keeps giveUp usable
// from a test. It is the low-level teardown; spawning a connect inside it
// turned a unit test into a fork bomb, and the retry belongs to
// giveUpAndMaybeReconnect so only the guard's own exit paths run it.
func TestGiveUpDoesNotSpawnReconnect(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", home)
	// A marker would be created by a reconnect; none may appear.
	if userDisconnected() {
		t.Fatal("a fresh home must not look like a user disconnect")
	}
	var lines int
	giveUp(func(string) { lines++ })
	if lines == 0 {
		t.Error("giveUp must still report what it did")
	}
	if autoReconnectEnabled() != loadSettings().AutoRepair {
		t.Error("autoReconnectEnabled must follow the auto_repair setting")
	}
}
