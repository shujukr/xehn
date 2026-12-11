package main

import (
	"os"
	"strings"
	"testing"
	"time"
)

// TestProxyTakebackNeverExpires pins the regression behind the 2025-12-10
// 21:57 report ("守护没有成功，隧道还是断了").
//
// The guard used to allow exactly two take-backs of the host proxy and then, on
// the next tick, conclude "系统代理被其它程序占用" and call giveUp — which stops
// the core and restores the proxy. The tunnel was fine the whole time; the
// guard itself was the outage. A live session must never be torn down just
// because another Clash-family client owns WinINET.
func TestProxyTakebackNeverExpires(t *testing.T) {
	now := time.Now()
	// The first few grabs are immediate.
	for i := 0; i < proxyTakebackLimit; i++ {
		if !proxyTakebackDue(i, time.Time{}, now) {
			t.Fatalf("take-back %d must be immediate", i+1)
		}
	}
	// Budget spent: it must go quiet for a while, not forever.
	if proxyTakebackDue(proxyTakebackLimit, now, now.Add(time.Second)) {
		t.Fatal("a spent budget must wait out proxyRetakeInterval")
	}
	// ... and then try again. This is the half that used to be missing.
	if !proxyTakebackDue(proxyTakebackLimit, now, now.Add(proxyRetakeInterval)) {
		t.Fatal("the guard must retry the proxy after the slow interval, not give up for good")
	}
	if !proxyTakebackDue(proxyTakebackLimit+5, now, now.Add(10*proxyRetakeInterval)) {
		t.Fatal("no number of losses may permanently disable the retry")
	}
	// A zero lastTry (fresh guard, state restored) must not look like "just
	// tried" and stall the very first retry.
	if !proxyTakebackDue(proxyTakebackLimit, time.Time{}, now) {
		t.Fatal("a guard with no recorded attempt must retry immediately")
	}
}

// TestReconnectKeepsExitShape pins the second half of the same bug: the
// reconnect re-ran connect without the exit switches, so a Psiphon or VPN Gate
// session came back as plain WARP. The IP change was silent — the tunnel looked
// healthy and simply was not the one the user configured.
func TestReconnectKeepsExitShape(t *testing.T) {
	psiphon := reconnectArgs(clientState{
		Proto: "wg", PsiphonMode: true, PsiphonRegion: "SG",
		MixedPort: 7890, APIPort: 9090, ProxyMode: "bypass",
	})
	assertHasFlag(t, psiphon, "-psiphon")
	assertHasFlagValue(t, psiphon, "-psiphon-region", "SG")
	assertHasFlag(t, psiphon, "-scan-now")
	assertHasFlagValue(t, psiphon, "-route", "bypass")
	assertHasFlagValue(t, psiphon, "-mixed-port", "7890")

	openvpn := reconnectArgs(clientState{
		Proto: "awg", OpenVPNMode: true, OpenVPNRegion: "JP",
	})
	assertHasFlag(t, openvpn, "-openvpn")
	assertHasFlagValue(t, openvpn, "-openvpn-region", "JP")
	// The two exits are mutually exclusive: V2 wins in connect, so a reconnect
	// must not ask for both.
	assertLacksFlag(t, openvpn, "-psiphon")

	plain := reconnectArgs(clientState{Proto: "wg"})
	assertLacksFlag(t, plain, "-psiphon")
	assertLacksFlag(t, plain, "-openvpn")
}

func assertHasFlag(t *testing.T, args []string, flag string) {
	t.Helper()
	for _, a := range args {
		if a == flag {
			return
		}
	}
	t.Fatalf("%q missing from %v", flag, args)
}

func assertLacksFlag(t *testing.T, args []string, flag string) {
	t.Helper()
	for _, a := range args {
		if a == flag {
			t.Fatalf("%q must not be present in %v", flag, args)
		}
	}
}

func assertHasFlagValue(t *testing.T, args []string, flag, want string) {
	t.Helper()
	for i, a := range args {
		if a == flag {
			if i+1 >= len(args) || args[i+1] != want {
				t.Fatalf("%q must be followed by %q, got %v", flag, want, args)
			}
			return
		}
	}
	t.Fatalf("%q missing from %v", flag, args)
}

// TestReconnectSurvivesGiveUp documents the control flow that keeps the guard
// alive after a successful reconnect: giveUpAndMaybeReconnect reports it, and
// the loop continues instead of returning. Returning used to end the process,
// so the first recovered tunnel had no watcher at all.
func TestReconnectSurvivesGiveUp(t *testing.T) {
	raw, err := os.ReadFile("health.go")
	if err != nil {
		t.Fatalf("read health.go: %v", err)
	}
	src := string(raw)
	if !strings.Contains(src, "func giveUpAndMaybeReconnect(logf func(string)) bool") {
		t.Fatal("giveUpAndMaybeReconnect must report whether it recovered")
	}
	if !strings.Contains(src, "if giveUpAndMaybeReconnect(logf) {") {
		t.Fatal("the guard loop must branch on the reconnect result")
	}
}
