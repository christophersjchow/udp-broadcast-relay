package main

import (
	"bytes"
	"fmt"
	"net/netip"
	"syscall"
	"testing"
)

func TestMakeIPv4UDPEncodesRelayDatagram(t *testing.T) {
	got, err := makeIPv4UDP(
		netip.MustParseAddr("192.0.2.1"),
		netip.MustParseAddr("192.0.2.255"),
		40000,
		30050,
		65,
		relayPacketTOS(1),
		[]byte{0xde, 0xad, 0xbe, 0xef},
	)
	if err != nil {
		t.Fatalf("makeIPv4UDP() error = %v", err)
	}

	// Known IPv4/UDP encoding for the values above; the IPv4 header checksum
	// is 0xe217, and a zero UDP checksum is valid for IPv4.
	want := []byte{
		0x45, relayPacketTOS(1), 0x00, 0x20, 0x12, 0x34, 0x00, 0x00, 0x41, 0x11, 0xe2, 0x17,
		192, 0, 2, 1, 192, 0, 2, 255,
		0x9c, 0x40, 0x75, 0x62, 0x00, 0x0c, 0x00, 0x00,
		0xde, 0xad, 0xbe, 0xef,
	}
	if !bytes.Equal(got, want) {
		t.Errorf("makeIPv4UDP() = % x, want % x", got, want)
	}
}

func TestMakeIPv4UDPRejectsInvalidInput(t *testing.T) {
	validSource := netip.MustParseAddr("192.0.2.1")
	validDestination := netip.MustParseAddr("192.0.2.255")
	tests := []struct {
		name        string
		source      netip.Addr
		destination netip.Addr
		sourcePort  int
		destPort    int
		ttl         int
		payload     []byte
	}{
		{name: "IPv6 source", source: netip.MustParseAddr("2001:db8::1"), destination: validDestination, sourcePort: 1, destPort: 2, ttl: 65},
		{name: "IPv6 destination", source: validSource, destination: netip.MustParseAddr("2001:db8::2"), sourcePort: 1, destPort: 2, ttl: 65},
		{name: "zero source port", source: validSource, destination: validDestination, sourcePort: 0, destPort: 2, ttl: 65},
		{name: "source port too large", source: validSource, destination: validDestination, sourcePort: 65536, destPort: 2, ttl: 65},
		{name: "zero destination port", source: validSource, destination: validDestination, sourcePort: 1, destPort: 0, ttl: 65},
		{name: "destination port too large", source: validSource, destination: validDestination, sourcePort: 1, destPort: 65536, ttl: 65},
		{name: "TTL too large", source: validSource, destination: validDestination, sourcePort: 1, destPort: 2, ttl: 256},
		{name: "zero TTL", source: validSource, destination: validDestination, sourcePort: 1, destPort: 2, ttl: 0},
		{name: "payload too large", source: validSource, destination: validDestination, sourcePort: 1, destPort: 2, ttl: 65, payload: make([]byte, maxUDPPayload+1)},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := makeIPv4UDP(test.source, test.destination, test.sourcePort, test.destPort,
				test.ttl, relayPacketTOS(1), test.payload); err == nil {
				t.Fatal("makeIPv4UDP() succeeded for invalid input")
			}
		})
	}
}

func TestMakeIPv4UDAcceptsMaximumPayload(t *testing.T) {
	got, err := makeIPv4UDP(
		netip.MustParseAddr("192.0.2.1"), netip.MustParseAddr("192.0.2.255"),
		1, 2, 64, relayPacketTOS(1), make([]byte, maxUDPPayload),
	)
	if err != nil {
		t.Fatalf("makeIPv4UDP() error = %v", err)
	}
	if len(got) != 65535 {
		t.Errorf("packet length = %d, want 65535", len(got))
	}
}

func TestRelayEchoUsesTOSMarkerAcrossTTLChanges(t *testing.T) {
	tests := []struct {
		name   string
		packet receivedPacket
		want   bool
	}{
		{name: "legacy exact TTL marker", packet: receivedPacket{ttl: 65}, want: true},
		{name: "marked packet after TTL decrement", packet: receivedPacket{ttl: 60, tos: int(relayPacketTOS(1))}, want: true},
		{name: "ordinary high TTL packet", packet: receivedPacket{ttl: 128}, want: false},
		{name: "unmarked different relay TTL", packet: receivedPacket{ttl: 66}, want: false},
		{name: "different relay marker", packet: receivedPacket{ttl: 66, tos: int(relayPacketTOS(2))}, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isRelayEcho(test.packet, 1); got != test.want {
				t.Errorf("isRelayEcho() = %t, want %t", got, test.want)
			}
		})
	}
}

func TestIsReceiveTimeout(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{name: "would block", err: syscall.EAGAIN, want: true},
		{name: "try again", err: syscall.EWOULDBLOCK, want: true},
		{name: "interrupted", err: syscall.EINTR, want: true},
		{name: "wrapped timeout", err: fmt.Errorf("receive: %w", syscall.EAGAIN), want: true},
		{name: "other error", err: syscall.ECONNRESET, want: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := isReceiveTimeout(test.err); got != test.want {
				t.Errorf("isReceiveTimeout(%v) = %t, want %t", test.err, got, test.want)
			}
		})
	}
}
