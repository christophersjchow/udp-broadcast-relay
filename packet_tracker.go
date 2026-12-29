// Copyright 2026 Christopher Chow. See LICENSE and README.md.

package main

import (
	"crypto/sha256"
	"encoding/binary"
	"time"
)

const packetTrackerCapacity = 4096

type packetFingerprint [sha256.Size]byte

type trackedPacket struct {
	fingerprint packetFingerprint
	expiration  time.Time
}

type packetTracker struct {
	window   time.Duration
	capacity int
	entries  map[packetFingerprint]struct{}
	// The window is fixed, so insertion order is also expiration order.
	expirations []trackedPacket
}

func newPacketTracker(window time.Duration) *packetTracker {
	return &packetTracker{
		window:   window,
		capacity: packetTrackerCapacity,
		entries:  make(map[packetFingerprint]struct{}, packetTrackerCapacity),
	}
}

func fingerprintPacket(port int, payload []byte) packetFingerprint {
	hash := sha256.New()
	var portBytes [2]byte
	binary.BigEndian.PutUint16(portBytes[:], uint16(port))
	_, _ = hash.Write(portBytes[:])
	_, _ = hash.Write(payload)
	var fingerprint packetFingerprint
	copy(fingerprint[:], hash.Sum(nil))
	return fingerprint
}

func (tracker *packetTracker) purgeExpired(now time.Time) {
	for len(tracker.expirations) > 0 && !now.Before(tracker.expirations[0].expiration) {
		delete(tracker.entries, tracker.expirations[0].fingerprint)
		tracker.expirations = tracker.expirations[1:]
	}
}

func (tracker *packetTracker) seenOrFull(port int, payload []byte, now time.Time) (seen, full bool) {
	tracker.purgeExpired(now)
	if _, exists := tracker.entries[fingerprintPacket(port, payload)]; exists {
		return true, false
	}
	return false, len(tracker.entries) >= tracker.capacity
}

func (tracker *packetTracker) remember(port int, payload []byte, now time.Time) {
	fingerprint := fingerprintPacket(port, payload)
	if _, exists := tracker.entries[fingerprint]; exists {
		return
	}
	tracker.entries[fingerprint] = struct{}{}
	tracker.expirations = append(tracker.expirations, trackedPacket{fingerprint, now.Add(tracker.window)})
}
