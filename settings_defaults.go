package main

import (
	"flag"
	"strings"
)

// inheritSettingsForRun is the one line the CLI entry point calls. It exists
// so the wiring itself is testable: a test that only called
// applySettingsDefaults would still pass if the CLI forgot to call it, which is
// exactly the bug being fixed.
func inheritSettingsForRun(cmd string, fs *flag.FlagSet, o *options) {
	applySettingsDefaults(cmd, fs, o)
}

// applySettingsDefaults makes a headless `connect` honour the same preferences
// the window uses.
//
// The CLI path used to build options from flag defaults alone, so a connect
// started from a terminal (or from a supervisor script, or by the health guard
// after a restart) rendered a config with proxyMode == "": no GEOSITE,cn split,
// no nameserver-policy, and every lookup sent to 8.8.8.8 through the tunnel.
// The window, which calls clientSettings.apply, rendered the split correctly —
// so the same install behaved differently depending on who pressed connect.
//
// Only values the user did NOT pass on the command line are filled in: an
// explicit -route / -dns / -mixed-port still wins, which keeps every existing
// script and the flag documentation honest.
func applySettingsDefaults(cmd string, fs *flag.FlagSet, o *options) {
	if cmd != "connect" && cmd != "gui" {
		return
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })

	s := loadSettings()

	if !set["route"] && s.ProxyMode != "" {
		o.proxyMode = s.ProxyMode
	}
	// DNS leak protection is what routes resolver queries through the exit and,
	// in TUN mode, hijacks port 53. Leaving it at the flag default while the
	// window had it configured is how a CLI session leaked the ISP resolver.
	if !set["dns-leak"] {
		o.dnsLeak = s.DNSLeak && !s.DNSOff
	}
	if !set["dns"] && !set["no-dns"] {
		o.dns = strings.TrimSpace(s.DNSCustom)
		o.noDNS = s.DNSOff
	}
	if !set["mixed-port"] && s.MixedPort > 0 {
		o.mixedPort = s.MixedPort
	}
	if !set["api-port"] && s.APIPort > 0 {
		o.apiPort = s.APIPort
	}
	if !set["timeout"] && s.TimeoutSec > 0 {
		o.timeoutSec = s.TimeoutSec
	}
	if !set["endpoint-rank"] && s.EndpointRank != "" {
		o.endpointRank = s.EndpointRank
	}
	if !set["ip-stack"] && s.IPStack != "" {
		o.ipStack = s.IPStack
	}
	if !set["cc"] && s.Congestion != "" {
		o.congestion = s.Congestion
	}
	if !set["mtu"] && s.MTU > 0 {
		o.mtu = s.MTU
	}
	if !set["openvpn-region"] && s.OpenVPNRegion != "" {
		o.openvpnRegion = s.OpenVPNRegion
	}
	if !set["openvpn-region"] && s.OpenVPNNode != "" {
		o.openvpnNodePin = s.OpenVPNNode
	}
	if !set["psiphon-region"] && s.PsiphonRegion != "" {
		o.psiphonRegion = s.PsiphonRegion
	}
	// The window's "auto repair" switch is the inverse of the guard opt-out.
	if !set["no-guard"] {
		o.noGuard = !s.AutoRepair
	}
	if !set["tun"] && s.CaptureMode == captureTun {
		o.tunMode = true
	}
}
