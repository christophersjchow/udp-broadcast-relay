package main

import (
	"bytes"
	"errors"
	"log/slog"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestBuildForwardedPacketAppliesRelayOverrides(t *testing.T) {
	from := interfaceState{
		Name:      "eth0",
		Index:     2,
		IPv4:      netip.MustParseAddr("198.51.100.2"),
		Broadcast: netip.MustParseAddr("198.51.100.255"),
		Ready:     true,
	}
	output := interfaceState{
		Name:      "eth0.100",
		Index:     4,
		IPv4:      netip.MustParseAddr("192.0.2.2"),
		Broadcast: netip.MustParseAddr("192.0.2.255"),
		Ready:     true,
	}
	packet := receivedPacket{
		source:      netip.MustParseAddr("198.51.100.50"),
		sourcePort:  45000,
		destination: globalBroadcast,
		interfaceID: from.Index,
		ttl:         64,
		payload:     []byte{0xde, 0xad, 0xbe, 0xef},
	}

	tests := []struct {
		name            string
		spoofSource     netip.Addr
		targetOverride  netip.Addr
		wantSource      netip.Addr
		wantSourcePort  int
		wantDestination netip.Addr
	}{
		{
			name:       "preserve sender and translate broadcast",
			wantSource: packet.source, wantSourcePort: packet.sourcePort,
			wantDestination: output.Broadcast,
		},
		{
			name:        "special source uses outgoing IP and relay port",
			spoofSource: spoofLocalPort,
			wantSource:  output.IPv4, wantSourcePort: 30050,
			wantDestination: output.Broadcast,
		},
		{
			name:        "special source keeps sender port",
			spoofSource: spoofLocalSrc,
			wantSource:  output.IPv4, wantSourcePort: packet.sourcePort,
			wantDestination: output.Broadcast,
		},
		{
			name:        "explicit source override",
			spoofSource: netip.MustParseAddr("198.51.100.9"),
			wantSource:  netip.MustParseAddr("198.51.100.9"), wantSourcePort: packet.sourcePort,
			wantDestination: output.Broadcast,
		},
		{
			name:           "broadcast target override",
			targetOverride: globalBroadcast,
			wantSource:     packet.source, wantSourcePort: packet.sourcePort,
			wantDestination: output.Broadcast,
		},
		{
			name:           "unicast target override",
			targetOverride: netip.MustParseAddr("203.0.113.9"),
			wantSource:     packet.source, wantSourcePort: packet.sourcePort,
			wantDestination: netip.MustParseAddr("203.0.113.9"),
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			cfg := config{relayID: 1, port: 30050, spoofSource: test.spoofSource, targetOverride: test.targetOverride}
			got, err := buildForwardedPacket(cfg, packet, from, output)
			if err != nil {
				t.Fatalf("buildForwardedPacket() error = %v", err)
			}
			if got.source != test.wantSource || got.sourcePort != test.wantSourcePort || got.destination != test.wantDestination {
				t.Errorf("forwarded packet = (%s:%d -> %s), want (%s:%d -> %s)",
					got.source, got.sourcePort, got.destination,
					test.wantSource, test.wantSourcePort, test.wantDestination)
			}
			if len(got.datagram) < ipHeaderLength+udpHeaderLength || got.datagram[8] != 65 {
				t.Fatalf("forwarded datagram has wrong size or relay TTL: % x", got.datagram)
			}
			if !bytes.Equal(got.datagram[ipHeaderLength+udpHeaderLength:], packet.payload) {
				t.Errorf("forwarded payload = % x, want % x", got.datagram[ipHeaderLength+udpHeaderLength:], packet.payload)
			}
		})
	}
}

func TestBuildForwardedPacketPreservesUnicastDestination(t *testing.T) {
	from := interfaceState{Index: 2, Broadcast: netip.MustParseAddr("198.51.100.255"), Ready: true}
	output := interfaceState{Index: 4, IPv4: netip.MustParseAddr("192.0.2.2"), Broadcast: netip.MustParseAddr("192.0.2.255"), Ready: true}
	packet := receivedPacket{
		source: netip.MustParseAddr("198.51.100.50"), sourcePort: 45000,
		destination: netip.MustParseAddr("198.51.100.20"), interfaceID: from.Index,
		payload: []byte("discovery"),
	}

	got, err := buildForwardedPacket(config{relayID: 1, port: 30050}, packet, from, output)
	if err != nil {
		t.Fatalf("buildForwardedPacket() error = %v", err)
	}
	if got.destination != packet.destination {
		t.Errorf("destination = %s, want original %s", got.destination, packet.destination)
	}
}

func TestForwardSendsOnlyToOtherReadyInterfaces(t *testing.T) {
	states := testReadyInterfaces(4)
	packet := receivedPacket{
		source: netip.MustParseAddr("192.0.2.10"), sourcePort: 54321,
		destination: globalBroadcast, interfaceID: 2, ttl: 64, payload: []byte("hello"),
	}
	senders := []sender{
		{iface: states[0], fd: 2},
		{iface: states[1], fd: 4},
	}
	var sentFDs []int
	var output bytes.Buffer
	tracker := newPacketTracker(defaultLoopWindow)
	forward(slog.New(slog.NewTextHandler(&output, nil)), config{relayID: 1, port: 30050}, packet, states, senders,
		tracker, time.Unix(1, 0), func(fd int, _ []byte, _ netip.Addr) error {
			sentFDs = append(sentFDs, fd)
			return nil
		})
	if len(sentFDs) != 1 || sentFDs[0] != 4 {
		t.Errorf("send calls = %v, want only the other ready interface (fd 4)", sentFDs)
	}
}

func TestForwardIgnoresEchoesAndUnmanagedInterfaces(t *testing.T) {
	states := testReadyInterfaces(4)
	senders := []sender{{iface: states[1], fd: 4}}
	var output bytes.Buffer
	logger := newLogger(&output, true)
	tracker := newPacketTracker(defaultLoopWindow)
	now := time.Unix(1, 0)
	sendCalls := 0
	send := func(int, []byte, netip.Addr) error { sendCalls++; return nil }
	packet := receivedPacket{source: netip.MustParseAddr("192.0.2.10"), sourcePort: 50000,
		destination: globalBroadcast, interfaceID: 2, ttl: 65, payload: []byte("hello")}

	forward(logger, config{relayID: 1, port: 30050, legacyTTL: true}, packet, states, senders, tracker, now, send)
	packet.ttl = 64
	packet.interfaceID = 99
	packet.payload = []byte("unmanaged")
	forward(logger, config{relayID: 1, port: 30050}, packet, states, senders, tracker, now, send)
	if sendCalls != 0 {
		t.Errorf("send calls = %d, want 0 for echo and unmanaged packets", sendCalls)
	}
	if !strings.Contains(output.String(), "relay echo ignored") || !strings.Contains(output.String(), "packet received on unmanaged interface") {
		t.Errorf("logs = %q, want echo and unmanaged-interface messages", output.String())
	}
}

func TestForwardContinuesAfterSendFailure(t *testing.T) {
	states := testReadyInterfaces(4)
	third := states[1]
	third.Name, third.Index = "eth2", 5
	third.IPv4 = netip.MustParseAddr("203.0.113.2")
	third.Broadcast = netip.MustParseAddr("203.0.113.255")
	states = append(states, third)
	senders := []sender{{iface: states[1], fd: 4}, {iface: states[2], fd: 5}}
	packet := receivedPacket{source: netip.MustParseAddr("192.0.2.10"), sourcePort: 54321,
		destination: globalBroadcast, interfaceID: 2, ttl: 64, payload: []byte("hello")}
	var output bytes.Buffer
	var sentFDs []int
	forward(slog.New(slog.NewTextHandler(&output, nil)), config{relayID: 1, port: 30050}, packet, states, senders,
		newPacketTracker(defaultLoopWindow), time.Unix(1, 0), func(fd int, _ []byte, _ netip.Addr) error {
			sentFDs = append(sentFDs, fd)
			if fd == 4 {
				return errors.New("send failed")
			}
			return nil
		})
	if len(sentFDs) != 2 || sentFDs[0] != 4 || sentFDs[1] != 5 {
		t.Errorf("send calls = %v, want [4 5]", sentFDs)
	}
	if !strings.Contains(output.String(), "failed to send packet") {
		t.Errorf("logs = %q, want send failure", output.String())
	}
}

func TestForwardDropsPacketsThatCannotBeBuilt(t *testing.T) {
	from := interfaceState{Name: "eth0", Index: 2, Ready: true}
	outputState := interfaceState{Name: "eth1", Index: 4, Ready: true}
	packet := receivedPacket{source: netip.MustParseAddr("192.0.2.10"), sourcePort: 54321,
		destination: globalBroadcast, interfaceID: 2, ttl: 64, payload: []byte("hello")}
	var output bytes.Buffer
	sendCalls := 0
	forward(slog.New(slog.NewTextHandler(&output, nil)),
		config{relayID: 1, port: 30050, spoofSource: spoofLocalPort}, packet,
		[]interfaceState{from, outputState}, []sender{{iface: outputState, fd: 4}},
		newPacketTracker(defaultLoopWindow), time.Unix(1, 0),
		func(int, []byte, netip.Addr) error { sendCalls++; return nil })
	if sendCalls != 0 || !strings.Contains(output.String(), "could not be built") {
		t.Errorf("send calls/logs = %d/%q, want dropped packet log without send", sendCalls, output.String())
	}
}

func TestForwardTracksPacketsAcrossRelaysDespiteAddressAndTOSChanges(t *testing.T) {
	states := testReadyInterfaces(4)
	packet := receivedPacket{
		source: netip.MustParseAddr("198.51.100.20"), sourcePort: 54321,
		destination: globalBroadcast, interfaceID: states[0].Index, ttl: 64,
		tos: 0xb8, payload: []byte("discovery"),
	}
	now := time.Unix(1, 0)
	originTracker := newPacketTracker(defaultLoopWindow)
	firstRelayTracker := newPacketTracker(defaultLoopWindow)
	var output bytes.Buffer
	firstDatagram := []byte(nil)
	forward(slog.New(slog.NewTextHandler(&output, nil)), config{relayID: 1, port: 30050}, packet,
		states, []sender{{iface: states[1], fd: 4}}, originTracker, now,
		func(_ int, datagram []byte, _ netip.Addr) error {
			firstDatagram = append([]byte(nil), datagram...)
			return nil
		})
	if len(firstDatagram) == 0 {
		t.Fatal("origin relay did not forward the packet")
	}

	packet.source = netip.MustParseAddr("192.0.2.2")
	packet.sourcePort = 30050
	packet.destination = netip.MustParseAddr("192.0.2.255")
	packet.interfaceID = states[1].Index
	packet.ttl = int(firstDatagram[8]) - 1
	packet.tos = 0xba
	var secondDatagram []byte
	forward(slog.New(slog.NewTextHandler(&output, nil)), config{relayID: 2, port: 30050}, packet,
		[]interfaceState{states[1], states[0]}, []sender{{iface: states[0], fd: 2}}, firstRelayTracker, now,
		func(_ int, datagram []byte, _ netip.Addr) error {
			secondDatagram = append([]byte(nil), datagram...)
			return nil
		})
	if len(secondDatagram) == 0 {
		t.Fatal("second relay dropped the first relay's packet")
	}
	if got, want := secondDatagram[1], byte(packet.tos); got != want {
		t.Errorf("forwarded DS-field = %#x, want incoming value %#x", got, want)
	}
	packet.source = netip.MustParseAddr("198.51.100.2")
	packet.sourcePort = 45000
	packet.destination = globalBroadcast
	packet.interfaceID = states[0].Index
	packet.ttl = int(secondDatagram[8]) - 1
	packet.tos = 0xb9
	returnedSends := 0
	forward(slog.New(slog.NewTextHandler(&output, nil)), config{relayID: 1, port: 30050}, packet,
		states, []sender{{iface: states[1], fd: 4}}, originTracker, now.Add(time.Millisecond),
		func(int, []byte, netip.Addr) error {
			returnedSends++
			return nil
		})
	if returnedSends != 0 {
		t.Fatalf("origin relay forwarded its returning packet %d times, want suppression", returnedSends)
	}
	if got, want := secondDatagram[1], byte(0xba); got != want {
		t.Errorf("forwarded DS-field = %#x, want preserved QoS %#x", got, want)
	}
}

func TestForwardRespectsEgressMTU(t *testing.T) {
	states := testReadyInterfaces(4)
	states[1].MTU = 1500
	senders := []sender{{iface: states[1], fd: 4}}
	packet := receivedPacket{
		source: netip.MustParseAddr("192.0.2.10"), sourcePort: 54321,
		destination: globalBroadcast, interfaceID: states[0].Index, ttl: 64,
	}

	tests := []struct {
		name        string
		payloadSize int
		wantSend    bool
	}{
		{name: "packet fits exactly", payloadSize: 1472, wantSend: true},
		{name: "packet exceeds MTU", payloadSize: 1473},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			packet.payload = make([]byte, test.payloadSize)
			var output bytes.Buffer
			sendCalls := 0
			forward(slog.New(slog.NewTextHandler(&output, nil)), config{relayID: 1, port: 30050},
				packet, states, senders, newPacketTracker(defaultLoopWindow), time.Unix(1, 0), func(int, []byte, netip.Addr) error {
					sendCalls++
					return nil
				})
			if (sendCalls == 1) != test.wantSend {
				t.Errorf("send calls = %d, wantSend = %t", sendCalls, test.wantSend)
			}
			if !test.wantSend && !strings.Contains(output.String(), "dropping packet larger than egress MTU") {
				t.Errorf("logs = %q, want MTU drop warning", output.String())
			}
		})
	}
}
