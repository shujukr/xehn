package main

import (
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// cliHome prepares a portable home that has both a settings file and the geo
// data the split renderer insists on. geoHome() alone would move the home and
// drop the settings this test is about.
func cliHome(t *testing.T, s clientSettings) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("WARP_CLIENT_HOME", home)
	dir := filepath.Join(home, "core")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	blob := make([]byte, 1024*1024)
	for _, n := range []string{"geosite.dat", "geoip.metadb"} {
		if err := os.WriteFile(filepath.Join(dir, n), blob, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := saveSettings(s); err != nil {
		t.Fatalf("save settings: %v", err)
	}
}

// newConnectFlagSet builds the same flag set `xehn connect` parses, so the
// test exercises the real registration rather than a hand-made subset.
func newConnectFlagSet(o *options) *flag.FlagSet {
	fs := flag.NewFlagSet("connect", flag.ContinueOnError)
	setupConnectFlags(fs, o)
	return fs
}

// TestConnectCLIInheritsSplitPreset is the regression for the split that only
// existed in the window.
//
// The CLI used to build its options from flag defaults alone, so proxyMode was
// "". routeRules emits no GEOSITE,cn split for that value, and writeDNSAndTun
// emits no nameserver-policy — the result was a global-proxy config that sent
// every mainland name to 8.8.8.8 through the tunnel. Measured on the shipped
// binary: baidu.com resolved to 103.235.47.188 (Hong Kong) with the same
// settings.json that made the window resolve it to 180.101.49.44.
func TestConnectCLIInheritsSplitPreset(t *testing.T) {
	cliHome(t, clientSettings{
		ProxyMode:   modeBypass,
		DNSLeak:     true,
		MixedPort:   7890,
		APIPort:     9090,
		CaptureMode: captureProxy,
	})

	var o options
	fs := newConnectFlagSet(&o)
	if err := fs.Parse(nil); err != nil {
		t.Fatalf("parse: %v", err)
	}
	inheritSettingsForRun("connect", fs, &o)

	if o.proxyMode != modeBypass {
		t.Fatalf("proxyMode=%q, want %q: the CLI must use the preset the window saved", o.proxyMode, modeBypass)
	}
	if !o.dnsLeak {
		t.Error("dnsLeak must follow settings.json, otherwise a CLI session leaks the ISP resolver")
	}

	cfg, err := renderClientConfig(o, cachedEndpoint{Endpoint: "1.2.3.4:2408"}, protoRun{kind: kindAWG})
	if err != nil {
		t.Fatalf("render: %v", err)
	}
	out := string(cfg)
	for _, need := range []string{
		`"geosite:cn"`,
		"GEOSITE,cn,DIRECT",
		"GEOIP,CN,DIRECT",
	} {
		if !strings.Contains(out, need) {
			t.Errorf("bypass config from the CLI is missing %q:\n%s", need, out)
		}
	}
	if !strings.Contains(out, "https://223.6.6.6/dns-query") {
		t.Errorf("mainland resolver must be encrypted DoH, not plaintext 223.5.5.5:\n%s", out)
	}
	if strings.Contains(out, `"geosite:cn": 223.5.5.5`) {
		t.Error("plaintext mainland resolver leaks to ISP DNS hijacking")
	}
}

// TestConnectCLIFlagsWinOverSettings: an explicit flag is a user instruction
// for this run, and must not be overwritten by the saved preference.
func TestConnectCLIFlagsWinOverSettings(t *testing.T) {
	cliHome(t, clientSettings{ProxyMode: modeBypass, MixedPort: 7890, APIPort: 9090})

	var o options
	fs := newConnectFlagSet(&o)
	if err := fs.Parse([]string{"-route", modeGlobal, "-mixed-port", "18080"}); err != nil {
		t.Fatalf("parse: %v", err)
	}
	inheritSettingsForRun("connect", fs, &o)

	if o.proxyMode != modeGlobal {
		t.Errorf("proxyMode=%q, want %q: -route must win over settings.json", o.proxyMode, modeGlobal)
	}
	if o.mixedPort != 18080 {
		t.Errorf("mixedPort=%d, want 18080: -mixed-port must win over settings.json", o.mixedPort)
	}
}

// TestScanDoesNotInheritRoutingPreset: scan has no session to route, and
// silently applying a preset there would change endpoint selection.
func TestScanDoesNotInheritRoutingPreset(t *testing.T) {
	cliHome(t, clientSettings{ProxyMode: modeBypass})

	var o options
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	setupScanFlags(fs, &o)
	if err := fs.Parse(nil); err != nil {
		t.Fatalf("parse: %v", err)
	}
	inheritSettingsForRun("scan", fs, &o)
	if o.proxyMode != "" {
		t.Errorf("scan picked up proxyMode=%q; settings are for sessions only", o.proxyMode)
	}
}
