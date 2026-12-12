//go:build windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/xhwarp/warp-client/internal/core"
)

// TestRestoreHostProxyAfterRepair pins the 2026-12-12 overnight report.
//
// Timeline from the log: 02:02:47 fail-open switched the host proxy off so the
// machine could keep browsing while the tunnel was rebuilt. 02:02:59 the
// Psiphon sidecar came back and the data plane answered. And then nothing — the
// proxy stayed off for six hours, because none of the repair paths except
// startAndVerify re-installed it.
//
// From a browser that is indistinguishable from "the VPN broke": every page
// went out directly while the window still said 已连接.
func TestRestoreHostProxyAfterRepair(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", home)

	const port = 17991
	before := core.ReadProxySnapshot()
	if before == nil {
		t.Skip("no proxy snapshot available")
	}
	defer func() { _ = core.UnsetSystemProxy(before) }()

	// fail-open left the machine with no proxy at all.
	if err := core.ClearSystemProxy(); err != nil {
		t.Skipf("cannot write the system proxy on this machine: %v", err)
	}
	if core.SystemProxyEnabledAt(port) {
		t.Fatal("precondition: the proxy must be off")
	}

	st := clientState{Connected: true, MixedPort: port, CorePID: 1}
	restoreHostProxyAfterRepair(st, func(string) {})

	if !core.SystemProxyEnabledAt(port) {
		t.Fatal("a verified repair must put the host proxy back; otherwise a working tunnel looks like a dead internet")
	}
}

// TestRestoreHostProxyLeavesForeignProxyAlone pins the boundary: a proxy that
// points at another client belongs to that client, and re-installing ours would
// start the tug-of-war this guard was fixed to stop.
func TestRestoreHostProxyLeavesForeignProxyAlone(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", home)

	const ours = 17990
	const foreign = 17989
	before := core.ReadProxySnapshot()
	if before == nil {
		t.Skip("no proxy snapshot available")
	}
	defer func() { _ = core.UnsetSystemProxy(before) }()

	if _, err := core.SetSystemProxy(foreign); err != nil {
		t.Skipf("cannot write the system proxy on this machine: %v", err)
	}
	if !core.SystemProxyEnabledAt(foreign) {
		t.Skip("proxy write did not take effect")
	}

	restoreHostProxyAfterRepair(clientState{Connected: true, MixedPort: ours}, func(string) {})

	if core.SystemProxyEnabledAt(ours) {
		t.Fatal("restore must not steal a proxy another client owns")
	}
	if !core.SystemProxyEnabledAt(foreign) {
		t.Fatal("restore must leave the foreign proxy untouched")
	}
}

// TestFailOpenReportsOwnership pins the signal that lets the guard tell "the
// user turned the proxy off" from "we turned it off for a repair". Without it
// the next tick adopted the user-decision branch and never took the proxy back.
func TestFailOpenReportsOwnership(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", home)

	const port = 17988
	before := core.ReadProxySnapshot()
	if before == nil {
		t.Skip("no proxy snapshot available")
	}
	defer func() { _ = core.UnsetSystemProxy(before) }()

	ours, err := core.SetSystemProxy(port)
	if err != nil {
		t.Skipf("cannot write the system proxy on this machine: %v", err)
	}
	if !core.SystemProxyEnabledAt(port) {
		t.Skip("proxy write did not take effect")
	}

	snapRaw, _ := json.Marshal(ours)
	st := clientState{Connected: true, MixedPort: port, CorePID: 1, ProxySnap: snapRaw}
	if werr := os.WriteFile(filepath.Join(home, "state.json"), []byte(`{"connected":true}`), 0o644); werr != nil {
		t.Fatal(werr)
	}

	if !failOpenHostProxy(st, func(string) {}) {
		t.Fatal("fail-open that removed the proxy must report that it did")
	}
	if core.SystemProxyEnabledAt(port) {
		t.Fatal("fail-open did not actually remove the proxy")
	}
	// A second call has nothing to do and must say so, or the guard keeps
	// resetting its take-back budget forever.
	if failOpenHostProxy(st, func(string) {}) {
		t.Fatal("fail-open must report false when the proxy was already off")
	}
}

// TestFailOpenSilentForTunAndNoProxy keeps the guard rails that existed before
// this change: those sessions never owned WinINET.
func TestFailOpenSilentForTunAndNoProxy(t *testing.T) {
	for _, st := range []clientState{
		{TUN: true, MixedPort: 17987},
		{NoProxy: true, MixedPort: 17987},
		{ProxyWarn: "blocked", MixedPort: 17987},
	} {
		if failOpenHostProxy(st, func(string) {}) {
			t.Fatalf("fail-open must do nothing for %+v", st)
		}
	}
}
