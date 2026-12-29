// Copyright 2026 Christopher Chow. See LICENSE and README.md.

package main

import (
	"bytes"
	"log/slog"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestPacketTrackerKeysOnPortAndPayloadAndExpires(t *testing.T) {
	now := time.Unix(1, 0)
	tracker := newPacketTracker(time.Second)
	tracker.remember(30050, []byte("discovery"), now)

	if seen, full := tracker.seenOrFull(30050, []byte("discovery"), now.Add(time.Second-time.Nanosecond)); !seen || full {
		t.Errorf("packet before expiry = seen %t, full %t; want seen", seen, full)
	}
	for _, test := range []struct {
		port    int
		payload string
	}{
		{port: 32410, payload: "discovery"},
		{port: 30050, payload: "different"},
	} {
		if seen, _ := tracker.seenOrFull(test.port, []byte(test.payload), now.Add(time.Millisecond)); seen {
			t.Errorf("port/payload (%d, %q) matched a different packet", test.port, test.payload)
		}
	}
	if seen, full := tracker.seenOrFull(30050, []byte("discovery"), now.Add(time.Second)); seen || full {
		t.Errorf("packet at expiry = seen %t, full %t; want expired and available", seen, full)
	}
}

func TestPacketTrackerExpiresOnlyDueEntries(t *testing.T) {
	now := time.Unix(1, 0)
	tracker := newPacketTracker(time.Second)
	tracker.remember(30050, []byte("first"), now)
	tracker.remember(30050, []byte("second"), now.Add(time.Millisecond))
	tracker.remember(30050, []byte("first"), now.Add(2*time.Millisecond))

	if seen, _ := tracker.seenOrFull(30050, []byte("second"), now.Add(time.Second)); !seen {
		t.Error("unexpired packet was removed with an expired one")
	}
	if len(tracker.entries) != 1 || len(tracker.expirations) != 1 {
		t.Errorf("entries/expirations = %d/%d, want 1/1", len(tracker.entries), len(tracker.expirations))
	}
	if seen, _ := tracker.seenOrFull(30050, []byte("second"), now.Add(time.Second+time.Millisecond)); seen {
		t.Error("packet at expiry was still tracked")
	}
	if len(tracker.entries) != 0 || len(tracker.expirations) != 0 {
		t.Errorf("entries/expirations = %d/%d, want 0/0", len(tracker.entries), len(tracker.expirations))
	}
}

func TestPacketTrackerSaturationDropsNewPacket(t *testing.T) {
	now := time.Unix(1, 0)
	tracker := newPacketTracker(time.Second)
	tracker.capacity = 1
	tracker.remember(30050, []byte("existing"), now)
	states := testReadyInterfaces(4)
	packet := receivedPacket{
		source: netip.MustParseAddr("192.0.2.10"), sourcePort: 54321,
		destination: globalBroadcast, interfaceID: states[0].Index, ttl: 64,
		payload: []byte("new"),
	}
	var output bytes.Buffer
	sends := 0
	forward(slog.New(slog.NewTextHandler(&output, nil)), config{relayID: 1, port: 30050},
		packet, states, []sender{{iface: states[1], fd: 4}}, tracker, now,
		func(int, []byte, netip.Addr) error { sends++; return nil })
	if sends != 0 {
		t.Errorf("sends = %d, want packet dropped when tracking cache is full", sends)
	}
	if !strings.Contains(output.String(), "loop detection cache full; dropping packet") {
		t.Errorf("logs = %q, want cache saturation warning", output.String())
	}
}

func TestForwardPreservesQoSAndLegacyTTLIsOptIn(t *testing.T) {
	states := testReadyInterfaces(4)
	packet := receivedPacket{
		source: netip.MustParseAddr("192.0.2.10"), sourcePort: 54321,
		destination: globalBroadcast, interfaceID: states[0].Index, ttl: 65,
		tos: 0xb8, payload: []byte("ordinary EF packet"),
	}
	now := time.Unix(1, 0)
	sends := 0
	var sentTOS byte
	send := func(_ int, datagram []byte, _ netip.Addr) error {
		sends++
		sentTOS = datagram[1]
		return nil
	}

	forward(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)), config{relayID: 1, port: 30050},
		packet, states, []sender{{iface: states[1], fd: 4}}, newPacketTracker(defaultLoopWindow), now, send)
	if sends != 1 || sentTOS != 0xb8 {
		t.Errorf("default forwarding sends/TOS = %d/%#x, want 1/0xb8", sends, sentTOS)
	}

	sends = 0
	forward(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
		config{relayID: 1, port: 30050, legacyTTL: true},
		packet, states, []sender{{iface: states[1], fd: 4}}, newPacketTracker(defaultLoopWindow), now, send)
	if sends != 1 {
		t.Errorf("legacy TTL mode sends = %d, want marker-bearing packet forwarded", sends)
	}

	packet.tos = 0x82
	sends = 0
	forward(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
		config{relayID: 1, port: 30050, legacyTTL: true},
		packet, states, []sender{{iface: states[1], fd: 4}}, newPacketTracker(defaultLoopWindow), now, send)
	if sends != 1 {
		t.Errorf("legacy TTL mode sends = %d, want packet marked by another relay forwarded", sends)
	}

	packet.tos = 0
	sends = 0
	forward(slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)),
		config{relayID: 1, port: 30050, legacyTTL: true},
		packet, states, []sender{{iface: states[1], fd: 4}}, newPacketTracker(defaultLoopWindow), now, send)
	if sends != 0 {
		t.Errorf("legacy TTL mode sends = %d, want unmarked exact-TTL packet suppressed", sends)
	}
}
