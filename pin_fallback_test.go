package main

import (
	"strings"
	"testing"
)

// TestPinnedOrFallbackUsesThePinWhenItExists pins the happy path: an explicit
// choice must be honoured exactly, with no rotation to other endpoints.
func TestPinnedOrFallbackUsesThePinWhenItExists(t *testing.T) {
	results := []cachedEndpoint{
		{Endpoint: "1.1.1.1:2408", IP: "1.1.1.1", Working: true},
		{Endpoint: "2.2.2.2:2408", IP: "2.2.2.2", Working: true},
	}
	opts := options{pick: "2.2.2.2:2408"}
	var said []string

	got := pinnedOrFallback(opts, results, func(s string) { said = append(said, s) }, "connect")

	if len(got) != 1 || got[0].Endpoint != "2.2.2.2:2408" {
		t.Fatalf("got %v, want exactly the pinned endpoint", got)
	}
	if len(said) != 0 {
		t.Errorf("a honoured pin must not log a fallback: %v", said)
	}
}

// TestPinnedOrFallbackDegradesOnStalePin is the regression for the 21:42 report:
// a saved pin (8.39.125.141:2408) that the new scan no longer contained failed
// the whole connect with `endpoint ... not in the cached scan`. Three clicks,
// three failures, and only switching protocol — which clears the pin — worked.
//
// A pin is a preference. When the endpoint is gone, the connect has to fall
// back to the ordinary rotation instead of refusing to try anything.
func TestPinnedOrFallbackDegradesOnStalePin(t *testing.T) {
	results := []cachedEndpoint{
		{Endpoint: "1.1.1.1:2408", IP: "1.1.1.1", Working: true},
		{Endpoint: "2.2.2.2:2408", IP: "2.2.2.2", Working: true},
		{Endpoint: "3.3.3.3:2408", IP: "3.3.3.3", Working: false},
	}
	opts := options{pick: "8.39.125.141:2408"}
	var said []string

	got := pinnedOrFallback(opts, results, func(s string) { said = append(said, s) }, "connect")

	if len(got) != 2 {
		t.Fatalf("got %d candidates, want the 2 working endpoints: %v", len(got), got)
	}
	for _, ce := range got {
		if ce.Endpoint == "3.3.3.3:2408" {
			t.Error("a dead endpoint must not enter the candidate list")
		}
	}
	if len(said) != 1 || !strings.Contains(said[0], "改用自动选择") {
		t.Errorf("the fallback must be announced, got %v", said)
	}
}

// TestPinnedOrFallbackEmptyWhenNothingWorks keeps the caller's "rescan once"
// path reachable: no working endpoint means no candidates, which the connect
// loop turns into a fresh scan rather than a hard error.
func TestPinnedOrFallbackEmptyWhenNothingWorks(t *testing.T) {
	results := []cachedEndpoint{
		{Endpoint: "1.1.1.1:2408", IP: "1.1.1.1", Working: false},
	}
	opts := options{pick: "9.9.9.9:2408"}
	got := pinnedOrFallback(opts, results, func(string) {}, "connect")
	if len(got) != 0 {
		t.Fatalf("got %v, want no candidates so the caller rescans", got)
	}
}
