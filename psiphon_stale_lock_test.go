//go:build windows

package main

import (
	"os"
	"strings"
	"testing"
)

// psiphonFuncBody returns the body of fn from a source file, CRLF-normalised so the
// slice works on a Windows checkout (core.autocrlf=true).
func psiphonFuncBody(t *testing.T, file, signature string) string {
	t.Helper()
	body := strings.ReplaceAll(readSource(t, file), "\r\n", "\n")
	start := strings.Index(body, signature)
	if start < 0 {
		t.Fatalf("%s is gone from %s", signature, file)
	}
	rest := body[start+len(signature):]
	// The function ends at the first closing brace that starts a line at column
	// zero. Matching "\n}\n" is wrong here: an inner if-block closes that way
	// too, and these bodies contain several.
	for i := 0; i < len(rest); i++ {
		if rest[i] == '\n' && i+2 < len(rest) && rest[i+1] == '}' && rest[i+2] == '\n' {
			return rest[:i]
		}
	}
	return rest
}

// TestRestartPsiphonSweepsUnrecordedOrphans pins the 2026-12-12 08:24 failure.
//
// A Psiphon sidecar started at 02:02 outlived the state file that described it
// (psiphon_pid was empty). Six hours later a connect tried to start a new one;
// psiphon-tunnel-core's exclusive bolt lock on the datastore made the new
// process exit immediately, and the log said:
//
//	psiphon socks not ready: psiphon process exited before SOCKS was ready
//
// which reads as a network fault. The repair now sweeps by image path, because
// the pid it needs is exactly the thing that was missing.
func TestRestartPsiphonSweepsUnrecordedOrphans(t *testing.T) {
	// restartPsiphon must not depend on the recorded pid alone.
	fn := psiphonFuncBody(t, "psiphon_health.go", "func restartPsiphon(")

	if !strings.Contains(fn, "killStalePsiphon(") {
		t.Error("restartPsiphon must sweep unrecorded Psiphon processes before launching; " +
			"otherwise an orphan keeps the bolt datastore lock and the new sidecar exits instantly")
	}
	if !strings.Contains(fn, "cleanup") && !strings.Contains(fn, "清理") {
		t.Error("restartPsiphon should say when it reaped an orphan, so the log explains the recovery")
	}
}

// TestStopRecordedPsiphonSweepsByImage pins the same guarantee on the teardown
// path: a recorded pid of 0 used to return early and leave every stray alive.
func TestStopRecordedPsiphonSweepsByImage(t *testing.T) {
	fn := psiphonFuncBody(t, "health.go", "func stopRecordedPsiphon(")

	if strings.Contains(fn, "if st.PsiphonPID <= 0 {\n\t\treturn nil\n\t}") {
		t.Fatal("stopRecordedPsiphon returns early when the pid is unknown, leaving an orphan holding the datastore lock")
	}
	if !strings.Contains(fn, "KillStaleCores(") {
		t.Error("stopRecordedPsiphon must sweep by image path, not only by the recorded pid")
	}
}

// TestPsiphonStartReapsBeforeTakingTheLock pins the last line of defence: every
// launch goes through Start, so a sweep there cannot be bypassed by a caller
// that forgot it.
func TestPsiphonStartReapsBeforeTakingTheLock(t *testing.T) {
	fn := psiphonFuncBody(t, "psiphon.go", "func (p *Psiphon) Start(")

	if !strings.Contains(fn, "killStalePsiphon(") {
		t.Error("Start must reap a stale sidecar before launching: the bolt lock is taken at process start, " +
			"so the failure looks like a dead tunnel")
	}
	// The sweep has to come before the config is written / the process started.
	kill := strings.Index(fn, "killStalePsiphon(")
	launch := strings.Index(fn, "exec.CommandContext")
	if launch >= 0 && kill > launch {
		t.Error("the stale sweep must run before the process is launched")
	}
}

// TestPsiphonLaunchesShareOneDataRoot documents why the sweep is needed at all:
// every launch points psiphon.exe at the same -dataRootDirectory, so the bolt
// lock is shared between sessions.
func TestPsiphonLaunchesShareOneDataRoot(t *testing.T) {
	body := readSource(t, "psiphon.go")
	if !strings.Contains(body, `"-dataRootDirectory"`) {
		t.Fatal("psiphon is no longer launched with an explicit data root; the lock reasoning needs re-checking")
	}
	if !strings.Contains(body, "DataRootDirectory") {
		t.Fatal("the generated config no longer names DataRootDirectory")
	}
	_ = os.Getenv
}
