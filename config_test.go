package main

import (
	"net/netip"
	"reflect"
	"testing"
	"time"
)

func TestParseEnvironment(t *testing.T) {
	got, err := parseEnvironment(map[string]string{
		"RELAY_ID":              "1",
		"BROADCAST_PORT":        "30050",
		"INTERFACES":            " eth0, eth0.100 ",
		"MULTICAST_GROUP":       "239.255.255.250",
		"SPOOF_SOURCE":          "1.1.1.1",
		"TARGET_OVERRIDE":       "255.255.255.255",
		"LOOP_DETECTION_WINDOW": "5s",
		"LEGACY_TTL_DETECTION":  "true",
		"DEBUG":                 "TrUe",
	})
	if err != nil {
		t.Fatalf("parseEnvironment() error = %v", err)
	}

	want := config{
		relayID:        1,
		port:           30050,
		interfaces:     []string{"eth0", "eth0.100"},
		multicast:      []netip.Addr{netip.MustParseAddr("239.255.255.250")},
		spoofSource:    netip.MustParseAddr("1.1.1.1"),
		targetOverride: netip.MustParseAddr("255.255.255.255"),
		loopWindow:     5 * time.Second,
		legacyTTL:      true,
		debug:          true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseEnvironment() = %#v, want %#v", got, want)
	}
}

func TestParseConfigAcceptsRelayCommandLineFlags(t *testing.T) {
	got, err := parseConfig([]string{
		"--id", "1", "--port", "30050",
		"--dev", "eth0", "--dev", "eth0.100",
		"--multicast", "239.255.255.250",
		"-s", "1.1.1.2", "-t", "255.255.255.255", "-d",
		"--loop-window", "5s", "--legacy-ttl-detection",
	})
	if err != nil {
		t.Fatalf("parseConfig() error = %v", err)
	}
	if got.relayID != 1 || got.port != 30050 || len(got.interfaces) != 2 || len(got.multicast) != 1 ||
		!got.debug || got.loopWindow != 5*time.Second || !got.legacyTTL {
		t.Errorf("parseConfig() = %#v, did not preserve command-line options", got)
	}
	if got.spoofSource != spoofLocalSrc || got.targetOverride != globalBroadcast {
		t.Errorf("parseConfig() overrides = (%s, %s), want (%s, %s)",
			got.spoofSource, got.targetOverride, spoofLocalSrc, globalBroadcast)
	}
}

func TestParseConfigRejectsInvalidInput(t *testing.T) {
	valid := []string{"--id", "1", "--port", "30050", "--dev", "eth0", "--dev", "eth1"}
	tests := []struct {
		name string
		args []string
	}{
		{name: "relay ID below range", args: []string{"--id", "0", "--port", "30050", "--dev", "eth0", "--dev", "eth1"}},
		{name: "relay ID above range", args: []string{"--id", "100", "--port", "30050", "--dev", "eth0", "--dev", "eth1"}},
		{name: "zero loop detection window", args: []string{"--id", "1", "--loop-window", "0s", "--port", "30050", "--dev", "eth0", "--dev", "eth1"}},
		{name: "port below range", args: []string{"--id", "1", "--port", "0", "--dev", "eth0", "--dev", "eth1"}},
		{name: "port above range", args: []string{"--id", "1", "--port", "65536", "--dev", "eth0", "--dev", "eth1"}},
		{name: "duplicate interfaces", args: []string{"--id", "1", "--port", "30050", "--dev", "eth0", "--dev", "eth0"}},
		{name: "empty interface", args: []string{"--id", "1", "--port", "30050", "--dev", "eth0", "--dev", " "}},
		{name: "invalid multicast address", args: []string{"--id", "1", "--port", "30050", "--dev", "eth0", "--dev", "eth1", "--multicast", "192.0.2.10"}},
		{name: "IPv6 multicast address", args: []string{"--id", "1", "--port", "30050", "--dev", "eth0", "--dev", "eth1", "--multicast", "ff02::fb"}},
		{name: "invalid source override", args: []string{"--id", "1", "--port", "30050", "--dev", "eth0", "--dev", "eth1", "-s", "2001:db8::1"}},
		{name: "invalid destination override", args: []string{"--id", "1", "--port", "30050", "--dev", "eth0", "--dev", "eth1", "-t", "not-an-ip"}},
		{name: "unexpected positional argument", args: append(append([]string(nil), valid...), "unexpected")},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseConfig(test.args); err == nil {
				t.Fatal("parseConfig() succeeded; want error")
			}
		})
	}
}

func TestParseIPv4(t *testing.T) {
	tests := []struct {
		input   string
		want    netip.Addr
		wantErr bool
	}{
		{input: "192.0.2.1", want: netip.MustParseAddr("192.0.2.1")},
		{input: "2001:db8::1", wantErr: true},
		{input: "invalid", wantErr: true},
	}
	for _, test := range tests {
		t.Run(test.input, func(t *testing.T) {
			got, err := parseIPv4(test.input)
			if test.wantErr {
				if err == nil {
					t.Fatal("parseIPv4() succeeded; want error")
				}
				return
			}
			if err != nil {
				t.Fatalf("parseIPv4() error = %v", err)
			}
			if got != test.want {
				t.Errorf("parseIPv4() = %s, want %s", got, test.want)
			}
		})
	}
}

func TestEnvironmentFromProcessSplitsOnlyAtFirstEquals(t *testing.T) {
	got := environmentFromProcess([]string{
		"RELAY_ID=1",
		"MALFORMED",
		"TOKEN=left=right",
		"RELAY_ID=2",
	})
	want := map[string]string{"RELAY_ID": "2", "TOKEN": "left=right"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("environmentFromProcess() = %#v, want %#v", got, want)
	}
}

func TestParseEnvironmentRequiresRelaySettings(t *testing.T) {
	base := map[string]string{
		"RELAY_ID":       "1",
		"BROADCAST_PORT": "30050",
		"INTERFACES":     "eth0,eth0.100",
	}

	for _, name := range []string{"RELAY_ID", "BROADCAST_PORT", "INTERFACES"} {
		t.Run(name, func(t *testing.T) {
			environment := make(map[string]string, len(base))
			for key, value := range base {
				environment[key] = value
			}
			delete(environment, name)

			if _, err := parseEnvironment(environment); err == nil {
				t.Fatalf("parseEnvironment() succeeded without required %s", name)
			}
		})
	}
}

func TestParseEnvironmentAllowsOptionalSettingsToBeOmitted(t *testing.T) {
	got, err := parseEnvironment(map[string]string{
		"RELAY_ID":       "2",
		"BROADCAST_PORT": "30050",
		"INTERFACES":     "eth0,eth0.100",
	})
	if err != nil {
		t.Fatalf("parseEnvironment() error = %v", err)
	}
	if got.debug || len(got.multicast) != 0 || got.spoofSource.IsValid() || got.targetOverride.IsValid() ||
		got.loopWindow != defaultLoopWindow || got.legacyTTL {
		t.Errorf("optional configuration = %#v, want zero-value options", got)
	}
}

func TestParseEnvironmentRejectsInvalidConfiguration(t *testing.T) {
	tests := []struct {
		name        string
		environment map[string]string
	}{
		{
			name: "relay ID out of range",
			environment: map[string]string{
				"RELAY_ID": "100", "BROADCAST_PORT": "30050", "INTERFACES": "eth0,eth0.100",
			},
		},
		{
			name: "invalid port",
			environment: map[string]string{
				"RELAY_ID": "1", "BROADCAST_PORT": "not-a-port", "INTERFACES": "eth0,eth0.100",
			},
		},
		{
			name: "one interface",
			environment: map[string]string{
				"RELAY_ID": "1", "BROADCAST_PORT": "30050", "INTERFACES": "eth0",
			},
		},
		{
			name: "invalid multicast group",
			environment: map[string]string{
				"RELAY_ID": "1", "BROADCAST_PORT": "30050", "INTERFACES": "eth0,eth0.100",
				"MULTICAST_GROUP": "192.0.2.10",
			},
		},
		{
			name: "invalid loop window",
			environment: map[string]string{
				"RELAY_ID": "1", "BROADCAST_PORT": "30050", "INTERFACES": "eth0,eth0.100",
				"LOOP_DETECTION_WINDOW": "0s",
			},
		},
		{
			name: "invalid legacy TTL setting",
			environment: map[string]string{
				"RELAY_ID": "1", "BROADCAST_PORT": "30050", "INTERFACES": "eth0,eth0.100",
				"LEGACY_TTL_DETECTION": "sometimes",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseEnvironment(test.environment); err == nil {
				t.Fatal("parseEnvironment() succeeded for invalid configuration")
			}
		})
	}
}

func TestParseEnvironmentSupportsMultiplePorts(t *testing.T) {
	got, err := parseEnvironment(map[string]string{
		"RELAY_ID":        "2",
		"BROADCAST_PORTS": "30050, 32410,32412,32413,32414",
		"INTERFACES":      "eth0,eth0.100",
	})
	if err != nil {
		t.Fatalf("parseEnvironment() error = %v", err)
	}

	want := config{
		relayID:    2,
		port:       30050,
		ports:      []int{30050, 32410, 32412, 32413, 32414},
		interfaces: []string{"eth0", "eth0.100"},
		loopWindow: defaultLoopWindow,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("parseEnvironment() = %#v, want %#v", got, want)
	}
}

func TestParseConfigAcceptsRepeatedPortFlags(t *testing.T) {
	got, err := parseConfig([]string{
		"--id", "1", "--port", "30050", "--port", "32410",
		"--dev", "eth0", "--dev", "eth0.100",
	})
	if err != nil {
		t.Fatalf("parseConfig() error = %v", err)
	}
	if got.port != 30050 || !reflect.DeepEqual(got.ports, []int{30050, 32410}) {
		t.Errorf("parsed ports = primary %d, all %v; want primary 30050 and [30050 32410]", got.port, got.ports)
	}
}

func TestParseConfigPreservesBasePrefixedPortFlags(t *testing.T) {
	got, err := parseConfig([]string{
		"--id", "1", "--port", "010", "--port", "0x1f90",
		"--dev", "eth0", "--dev", "eth0.100",
	})
	if err != nil {
		t.Fatalf("parseConfig() error = %v", err)
	}
	if !reflect.DeepEqual(got.ports, []int{8, 8080}) || got.port != 8 {
		t.Errorf("parsed ports = primary %d, all %v; want primary 8 and [8 8080]", got.port, got.ports)
	}
}

func TestParseEnvironmentTreatsPortValuesAsDecimal(t *testing.T) {
	got, err := parseEnvironment(map[string]string{
		"RELAY_ID": "1", "BROADCAST_PORT": "010", "INTERFACES": "eth0,eth0.100",
	})
	if err != nil {
		t.Fatalf("parseEnvironment() error = %v", err)
	}
	if got.port != 10 {
		t.Errorf("parsed environment port = %d, want decimal 10", got.port)
	}
}

func TestParseEnvironmentRejectsInvalidPortLists(t *testing.T) {
	tests := []struct {
		name        string
		environment map[string]string
	}{
		{
			name: "empty item",
			environment: map[string]string{
				"RELAY_ID": "1", "BROADCAST_PORTS": "30050,,32410", "INTERFACES": "eth0,eth0.100",
			},
		},
		{
			name: "duplicate port",
			environment: map[string]string{
				"RELAY_ID": "1", "BROADCAST_PORTS": "30050,32410,30050", "INTERFACES": "eth0,eth0.100",
			},
		},
		{
			name: "both port variables",
			environment: map[string]string{
				"RELAY_ID": "1", "BROADCAST_PORT": "30050", "BROADCAST_PORTS": "32410",
				"INTERFACES": "eth0,eth0.100",
			},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := parseEnvironment(test.environment); err == nil {
				t.Fatal("parseEnvironment() succeeded for invalid port configuration")
			}
		})
	}
}
