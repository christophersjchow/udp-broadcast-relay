// Copyright 2026 Christopher Chow. See LICENSE and README.md.

package main

import (
	"flag"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPollInterval   = time.Second
	defaultReceiveTimeout = 100 * time.Millisecond
	maxUDPPayload         = 65507
	ipHeaderLength        = 20
	udpHeaderLength       = 8
	ttlIDOffset           = 64
	defaultLoopWindow     = 2 * time.Second

	// Linux IPv4 socket options and ancillary message types.
	ipHeaderIncluded = 3
	ipPacketInfo     = 8
	ipReceiveTTL     = 12
	ipTTLMessage     = 2
	ipReceiveTOS     = 13
	ipTOSMessage     = 1
	soBindToDevice   = 25
	soReusePort      = 15
)

var (
	globalBroadcast = netip.MustParseAddr("255.255.255.255")
	spoofLocalPort  = netip.MustParseAddr("1.1.1.1")
	spoofLocalSrc   = netip.MustParseAddr("1.1.1.2")
)

type stringList []string

func (values *stringList) String() string { return strings.Join(*values, ",") }

func (values *stringList) Set(value string) error {
	*values = append(*values, value)
	return nil
}

type config struct {
	relayID        int
	port           int
	ports          []int
	interfaces     []string
	multicast      []netip.Addr
	spoofSource    netip.Addr
	targetOverride netip.Addr
	loopWindow     time.Duration
	legacyTTL      bool
	debug          bool
}

func configuredPorts(cfg config) []int {
	if len(cfg.ports) > 0 {
		return cfg.ports
	}
	if cfg.port > 0 {
		return []int{cfg.port}
	}
	return nil
}

func parseConfig(args []string) (config, error) {
	var cfg config
	var ports, devices, groups stringList
	var spoof, target string
	flags := flag.NewFlagSet("udp-broadcast-relay", flag.ContinueOnError)
	flags.SetOutput(os.Stderr)
	flags.IntVar(&cfg.relayID, "id", 0, "relay ID (1-99), used by legacy TTL detection")
	flags.DurationVar(&cfg.loopWindow, "loop-window", defaultLoopWindow, "recent-packet loop detection window")
	flags.BoolVar(&cfg.legacyTTL, "legacy-ttl-detection", false, "also drop packets with this relay's legacy TTL")
	flags.Var(&ports, "port", "UDP port to relay; may be repeated")
	flags.Var(&devices, "dev", "interface to relay on; may be repeated")
	flags.Var(&groups, "multicast", "IPv4 multicast group to join; may be repeated")
	flags.StringVar(&spoof, "s", "", "override forwarded source address")
	flags.StringVar(&target, "t", "", "override forwarded destination address")
	flags.BoolVar(&cfg.debug, "d", false, "enable debug logging")
	if err := flags.Parse(args); err != nil {
		return cfg, err
	}
	if len(flags.Args()) != 0 {
		return cfg, fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	if cfg.relayID < 1 || cfg.relayID > 99 {
		return cfg, fmt.Errorf("relay ID must be between 1 and 99")
	}
	if cfg.loopWindow <= 0 {
		return cfg, fmt.Errorf("loop detection window must be positive")
	}
	if len(ports) == 0 {
		return cfg, fmt.Errorf("at least one --port is required")
	}
	portNumbers := make([]int, 0, len(ports))
	seenPorts := make(map[int]bool, len(ports))
	for _, value := range ports {
		portValue := strings.TrimSpace(value)
		parsedPort, err := strconv.ParseInt(portValue, 0, strconv.IntSize)
		if err != nil {
			return cfg, fmt.Errorf("UDP port %q must be an integer: %w", value, err)
		}
		port := int(parsedPort)
		if port < 1 || port > 65535 {
			return cfg, fmt.Errorf("UDP port must be between 1 and 65535")
		}
		if seenPorts[port] {
			return cfg, fmt.Errorf("UDP ports must be unique")
		}
		seenPorts[port] = true
		portNumbers = append(portNumbers, port)
	}
	if len(devices) < 2 {
		return cfg, fmt.Errorf("at least two --dev interfaces are required")
	}
	seen := make(map[string]bool, len(devices))
	for _, device := range devices {
		device = strings.TrimSpace(device)
		if device == "" || seen[device] {
			return cfg, fmt.Errorf("interface names must be non-empty and unique")
		}
		seen[device] = true
		cfg.interfaces = append(cfg.interfaces, device)
	}
	for _, value := range groups {
		group, err := netip.ParseAddr(value)
		if err != nil || !group.Is4() || !group.IsMulticast() {
			return cfg, fmt.Errorf("invalid IPv4 multicast group %q", value)
		}
		cfg.multicast = append(cfg.multicast, group)
	}
	if spoof != "" {
		address, err := parseIPv4(spoof)
		if err != nil {
			return cfg, fmt.Errorf("invalid source override: %w", err)
		}
		cfg.spoofSource = address
	}
	if target != "" {
		address, err := parseIPv4(target)
		if err != nil {
			return cfg, fmt.Errorf("invalid destination override: %w", err)
		}
		cfg.targetOverride = address
	}
	cfg.port = portNumbers[0]
	if len(portNumbers) > 1 {
		cfg.ports = portNumbers
	}
	return cfg, nil
}

func parseIPv4(value string) (netip.Addr, error) {
	address, err := netip.ParseAddr(value)
	if err != nil || !address.Is4() {
		return netip.Addr{}, fmt.Errorf("%q is not an IPv4 address", value)
	}
	return address, nil
}

func parseEnvironment(environment map[string]string) (config, error) {
	for _, name := range []string{"RELAY_ID", "INTERFACES"} {
		if strings.TrimSpace(environment[name]) == "" {
			return config{}, fmt.Errorf("%s is required", name)
		}
	}
	singlePort := strings.TrimSpace(environment["BROADCAST_PORT"])
	multiplePorts := strings.TrimSpace(environment["BROADCAST_PORTS"])
	if singlePort == "" && multiplePorts == "" {
		return config{}, fmt.Errorf("BROADCAST_PORT or BROADCAST_PORTS is required")
	}
	if singlePort != "" && multiplePorts != "" {
		return config{}, fmt.Errorf("set only one of BROADCAST_PORT or BROADCAST_PORTS")
	}

	relayID, err := strconv.Atoi(strings.TrimSpace(environment["RELAY_ID"]))
	if err != nil {
		return config{}, fmt.Errorf("RELAY_ID must be an integer: %w", err)
	}

	args := []string{"--id", strconv.Itoa(relayID)}
	if window := strings.TrimSpace(environment["LOOP_DETECTION_WINDOW"]); window != "" {
		args = append(args, "--loop-window", window)
	}
	if legacyTTL, exists := environment["LEGACY_TTL_DETECTION"]; exists {
		enabled, err := strconv.ParseBool(strings.TrimSpace(legacyTTL))
		if err != nil {
			return config{}, fmt.Errorf("LEGACY_TTL_DETECTION must be a boolean: %w", err)
		}
		if enabled {
			args = append(args, "--legacy-ttl-detection")
		}
	}
	appendDecimalPort := func(value string) error {
		port, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			return fmt.Errorf("UDP port %q must be an integer: %w", value, err)
		}
		args = append(args, "--port", strconv.Itoa(port))
		return nil
	}
	if multiplePorts != "" {
		for _, value := range strings.Split(multiplePorts, ",") {
			value = strings.TrimSpace(value)
			if value == "" {
				return config{}, fmt.Errorf("BROADCAST_PORTS must be a comma-separated list of UDP ports")
			}
			if err := appendDecimalPort(value); err != nil {
				return config{}, err
			}
		}
	} else {
		if err := appendDecimalPort(singlePort); err != nil {
			return config{}, err
		}
	}
	for _, name := range strings.Split(environment["INTERFACES"], ",") {
		name = strings.TrimSpace(name)
		if name != "" {
			args = append(args, "--dev", name)
		}
	}
	if group := strings.TrimSpace(environment["MULTICAST_GROUP"]); group != "" {
		args = append(args, "--multicast", group)
	}
	if source := strings.TrimSpace(environment["SPOOF_SOURCE"]); source != "" {
		args = append(args, "-s", source)
	}
	if target := strings.TrimSpace(environment["TARGET_OVERRIDE"]); target != "" {
		args = append(args, "-t", target)
	}
	if strings.EqualFold(strings.TrimSpace(environment["DEBUG"]), "true") {
		args = append(args, "-d")
	}
	return parseConfig(args)
}

func environmentFromProcess(entries []string) map[string]string {
	environment := make(map[string]string, len(entries))
	for _, entry := range entries {
		name, value, found := strings.Cut(entry, "=")
		if found {
			environment[name] = value
		}
	}
	return environment
}
