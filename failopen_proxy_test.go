//go:build windows

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/xhwarp/warp-client/internal/core"
)

// TestFailOpenRestoresHostProxy pins the "代理软件一出问题，所有程序都断线"
// report.
//
// System-proxy capture is all-or-nothing: while WinINET points at the mixed
// port, a dead core takes every program on the machine offline. A repair takes
// tens of seconds, so the guard has to hand the host its own connection back
// first and re-install the proxy once the new tunnel verifies.
//
// The isolation is WARP_CLIENT_HOME plus the machine proxy itself, restored in
// the deferred cleanup.
func TestFailOpenRestoresHostProxy(t *testing.T) {
	home := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", home)

	const port = 17995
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
		t.Skip("proxy write did not take effect (blocked by security software)")
	}

	// A system-proxy session, exactly the shape the guard sees.
	st := clientState{
		Connected: true,
		MixedPort: port,
		CorePID:   1,
	}
	raw, _ := json.Marshal(st)
	if werr := os.WriteFile(filepath.Join(home, "state.json"), raw, 0o644); werr != nil {
		t.Fatal(werr)
	}
	// The snapshot is what fail-open restores. Reuse the real pre-connect one.
	snapRaw, _ := json.Marshal(ours)
	st.ProxySnap = snapRaw

	failOpenHostProxy(st, func(string) {})

	if core.SystemProxyEnabledAt(port) {
		t.Fatal("fail-open left WinINET aimed at the dead mixed port: the whole machine stays offline during the repair")
	}
}

// TestFailOpenLeavesTunAndNoProxyAlone pins the guard rails: a TUN session
// routes without WinINET and a -no-proxy session never owned it, so touching
// the proxy there would break a working configuration.
func TestFailOpenLeavesTunAndNoProxyAlone(t *testing.T) {
	for _, st := range []clientState{
		{TUN: true, MixedPort: 17994, Connected: true},
		{NoProxy: true, MixedPort: 17994, Connected: true},
		{ProxyWarn: "blocked", MixedPort: 17994, Connected: true},
	} {
		var calls int
		failOpenHostProxy(st, func(string) { calls++ })
		if calls != 0 {
			t.Fatalf("fail-open must be silent for %+v", st)
		}
	}
}

// TestWatchdogFailsOpenOnCoreExit pins the same guarantee at the crash site.
// The watchdog used to retire silently when the core died first, leaving
// WinINET pointed at a port that no longer existed until the client's next
// health tick — or forever, if the client was wedged.
func TestWatchdogFailsOpenOnCoreExit(t *testing.T) {
	src, err := os.ReadFile("watchdog.go")
	if err != nil {
		t.Fatal(err)
	}
	body := string(src)
	// The call site, not the definition: a watchdog that defines the helper
	// but never calls it on the core-exit branch is exactly the old bug.
	coreExit := body[strings.Index(body, "if !clientDied {"):]
	if end := strings.Index(coreExit, "client pid"); end > 0 {
		coreExit = coreExit[:end]
	}
	called := false
	for _, line := range strings.Split(coreExit, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "//") {
			continue
		}
		if line == "failOpenIfCoreGone()" {
			called = true
			break
		}
	}
	if !called {
		t.Fatal("the core-exit branch must fail open, not retire silently")
	}
	if !strings.Contains(body, "core.SystemProxyEnabledAt") {
		t.Fatal("fail-open must check that the proxy is still ours before touching it")
	}
}
