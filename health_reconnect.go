package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// ---------------------------------------------------------------------------
// Reconnect after a repair that ran out of options.
//
// giveUp used to be the end of the story: the guard stopped the core, restored
// the system proxy and told the user to click connect again. Every VPN Gate
// outage therefore cost a manual click, and an unattended machine (a box left
// running overnight, or a supervisor script with no UI) simply stayed offline.
//
// The retry belongs here rather than inside repairOnce: repairOnce rotates
// within one session's cached endpoints, while this re-runs a full connect,
// which re-scans and can find endpoints the cache never had. It is deliberately
// bounded and backs off, so a machine with no network does not spin.
// ---------------------------------------------------------------------------

const (
	reconnectMaxAttempts = 5
	reconnectBaseDelay   = 20 * time.Second
	reconnectMaxDelay    = 3 * time.Minute
	// userStopMarker records that a human ended the session on purpose. The
	// auto-reconnect must never fight that: "disconnect" and "the relay died"
	// both leave connected:false in state.json, and only this file tells them
	// apart.
	userStopMarker = "user-disconnect"
)

func userStopPath() (string, error) {
	d, err := appDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(d, userStopMarker), nil
}

// markUserDisconnect is called by disconnect. A later connect clears it.
func markUserDisconnect() {
	p, err := userStopPath()
	if err != nil {
		return
	}
	_ = os.WriteFile(p, []byte("1\n"), 0o600)
}

func clearUserDisconnect() {
	p, err := userStopPath()
	if err != nil {
		return
	}
	_ = os.Remove(p)
}

func userDisconnected() bool {
	p, err := userStopPath()
	if err != nil {
		return false
	}
	_, serr := os.Stat(p)
	return serr == nil
}

// autoReconnectEnabled reports whether the user asked for hands-off recovery.
// The window's "auto repair" switch is the same one that enables the guard, so
// turning that off also turns this off - a user who disabled auto repair does
// not expect a background reconnect either.
func autoReconnectEnabled() bool {
	return loadSettings().AutoRepair
}

// isHandshakeTimeout reports whether a repair error means the underlay could
// not carry the tunnel at all. The relay rotation is pointless in that case:
// every relay would fail the same way, and the base endpoint is the suspect.
func isHandshakeTimeout(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "握手超时") ||
		strings.Contains(strings.ToLower(msg), "handshake") &&
			strings.Contains(strings.ToLower(msg), "timeout")
}

// reconnectArgs rebuilds the dead session's shape as CLI flags. It is split out
// of reconnectAfterGiveUp so the shape is testable: a reconnect that drops
// -psiphon or -openvpn still "works" and silently changes the exit to plain
// WARP, which nobody notices until they check their IP.
func reconnectArgs(st clientState) []string {
	args := []string{"connect"}
	if st.Proto != "" {
		args = append(args, "-p", st.Proto)
	}
	// The exit is the half a reconnect is most likely to lose: a WARP-only
	// rebuild looks connected and silently swaps the user's Psiphon/VPN Gate
	// egress back to Cloudflare. Both switches are replayed; the relay pin and
	// the Psiphon region come back from settings inside connect.
	switch {
	case st.OpenVPNMode:
		args = append(args, "-openvpn")
		if st.OpenVPNRegion != "" {
			args = append(args, "-openvpn-region", st.OpenVPNRegion)
		}
	case st.PsiphonMode:
		args = append(args, "-psiphon")
		if st.PsiphonRegion != "" {
			args = append(args, "-psiphon-region", st.PsiphonRegion)
		}
	}
	if st.TUN {
		args = append(args, "-tun")
	}
	if st.ProxyMode != "" {
		args = append(args, "-route", st.ProxyMode)
	}
	if st.MixedPort > 0 {
		args = append(args, "-mixed-port", itoa(int64(st.MixedPort)))
	}
	if st.APIPort > 0 {
		args = append(args, "-api-port", itoa(int64(st.APIPort)))
	}
	if st.NoProxy {
		args = append(args, "-no-proxy")
	}
	// The session that just failed should not be preferred: force a rescan so
	// the retry can pick an endpoint the dead one's cache would have excluded.
	args = append(args, "-scan-now")
	return args
}

// reconnectAfterGiveUp re-runs connect with the same shape of session that
// just died. It returns true when a new session came up.
//
// It reuses the CLI entry point on purpose: a reconnect has to go through
// scanning, endpoint verification and the same render/verify gate as a manual
// connect, otherwise a "recovered" tunnel is one the client never proved it can
// carry traffic with.
func reconnectAfterGiveUp(ctx context.Context, st clientState, logf func(string)) bool {
	if !autoReconnectEnabled() {
		return false
	}
	if userDisconnected() {
		logf("会话已由用户断开，不自动重连")
		return false
	}
	exe, err := os.Executable()
	if err != nil {
		logf(fmt.Sprintf("自动重连失败：无法定位程序：%v", err))
		return false
	}
	args := reconnectArgs(st)

	delay := reconnectBaseDelay
	for attempt := 1; attempt <= reconnectMaxAttempts; attempt++ {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(delay):
		}
		// A user who disconnected during the backoff wins over the retry.
		if userDisconnected() {
			logf("用户已断开，取消自动重连")
			return false
		}
		logf(fmt.Sprintf("自动重连（第 %d/%d 次）…", attempt, reconnectMaxAttempts))
		cmd := exec.Command(exe, args...)
		hideGuard(cmd)
		cmd.Stdout = nil
		cmd.Stderr = nil
		if err := cmd.Start(); err != nil {
			logf(fmt.Sprintf("自动重连启动失败：%v", err))
		} else {
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case <-ctx.Done():
				return false
			case werr := <-done:
				if cur, cerr := loadState(); cerr == nil && cur.Connected && cur.CorePID > 0 {
					logf("自动重连成功：" + cur.Endpoint)
					return true
				}
				if werr != nil {
					logf(fmt.Sprintf("自动重连失败：%v", werr))
				} else {
					logf("自动重连未建立可用会话")
				}
			}
		}
		delay *= 2
		if delay > reconnectMaxDelay {
			delay = reconnectMaxDelay
		}
	}
	logf(fmt.Sprintf("自动重连 %d 次均失败，需要手动点「连接」", reconnectMaxAttempts))
	return false
}
