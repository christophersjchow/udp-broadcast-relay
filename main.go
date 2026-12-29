// Copyright 2026 Christopher Chow. See LICENSE and README.md.

package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/netip"
	"os"
	"os/signal"
	"reflect"
	"runtime"
	"syscall"
	"time"
)

func run(cfg config, logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runWithRuntime(ctx, cfg, logger, systemRelayRuntime())
}

type portReceiver struct {
	port int
	fd   int
}

func closePortReceivers(runtime relayRuntime, receivers []portReceiver) {
	for _, receiver := range receivers {
		_ = runtime.closeReceiver(receiver.fd)
	}
}

type relayRuntime struct {
	readInterfaceStates func([]string) ([]interfaceState, bool)
	openReceiver        func(config, []interfaceState) (int, error)
	openSenders         func([]interfaceState) ([]sender, error)
	waitForReadable     func([]int, time.Duration) ([]int, error)
	readPacket          func(int) (receivedPacket, error)
	closeReceiver       func(int) error
	closeSenders        func([]sender)
	sendPacket          func(int, []byte, netip.Addr) error
	now                 func() time.Time
	sleep               func(time.Duration)
}

func systemRelayRuntime() relayRuntime {
	return relayRuntime{
		readInterfaceStates: readInterfaceStates,
		openReceiver:        openReceiver,
		openSenders:         openSenders,
		waitForReadable:     waitForReadable,
		readPacket:          readPacket,
		closeReceiver:       syscall.Close,
		closeSenders:        closeSenders,
		sendPacket:          sendPacket,
		now:                 time.Now,
		sleep:               time.Sleep,
	}
}

func runWithRuntime(ctx context.Context, cfg config, logger *slog.Logger, runtime relayRuntime) error {
	if runtime.waitForReadable == nil {
		runtime.waitForReadable = func(fileDescriptors []int, _ time.Duration) ([]int, error) {
			return fileDescriptors, nil
		}
	}
	var receivers []portReceiver
	var senders []sender
	var current []interfaceState
	currentReady := false
	applied := false
	nextPoll := time.Time{}
	tracker := newPacketTracker(cfg.loopWindow)
	defer func() {
		closePortReceivers(runtime, receivers)
		runtime.closeSenders(senders)
	}()

	refresh := func() bool {
		states, ready := runtime.readInterfaceStates(cfg.interfaces)
		if !shouldRefreshInterfaces(current, states, currentReady, ready, applied) {
			return false
		}
		if !reflect.DeepEqual(states, current) || ready != currentReady || !applied {
			logger.Info("interface state changed", "interfaces", states, "ready", ready)
		}

		runtime.closeSenders(senders)
		senders = nil
		groups := states
		if !ready {
			groups = nil
		}
		newReceivers := make([]portReceiver, 0, len(configuredPorts(cfg)))
		for _, port := range configuredPorts(cfg) {
			receiverConfig := cfg
			receiverConfig.port = port
			newReceiver, err := runtime.openReceiver(receiverConfig, groups)
			if err != nil {
				closePortReceivers(runtime, newReceivers)
				logger.Error("could not refresh receive socket", "error", err.Error(), "port", port, "interfaces", states)
				current, currentReady, applied = states, ready, false
				return false
			}
			newReceivers = append(newReceivers, portReceiver{port: port, fd: newReceiver})
		}
		if ready {
			newSenders, openErr := runtime.openSenders(states)
			if openErr != nil {
				closePortReceivers(runtime, newReceivers)
				logger.Error("could not open raw sockets for ready interfaces", "error", openErr.Error(), "interfaces", states)
				current, currentReady, applied = states, ready, false
				return false
			}
			senders = newSenders
		}
		oldReceivers := receivers
		receivers = newReceivers
		closePortReceivers(runtime, oldReceivers)
		current, currentReady, applied = states, ready, true
		if ready {
			logger.Info("relay ready", "interfaces", states)
		} else {
			logger.Info("waiting for configured interfaces", "interfaces", states)
		}
		return true
	}

	logger.Info("starting UDP broadcast relay", "ports", configuredPorts(cfg), "interfaces", cfg.interfaces)
	for {
		select {
		case <-ctx.Done():
			return nil
		default:
		}
		if runtime.now().After(nextPoll) {
			refresh()
			nextPoll = runtime.now().Add(defaultPollInterval)
		}
		if len(receivers) == 0 {
			runtime.sleep(100 * time.Millisecond)
			continue
		}

		fileDescriptors := make([]int, 0, len(receivers))
		for _, receiver := range receivers {
			fileDescriptors = append(fileDescriptors, receiver.fd)
		}
		readyFileDescriptors, err := runtime.waitForReadable(fileDescriptors, defaultReceiveTimeout)
		if err != nil {
			if isReceiveTimeout(err) {
				continue
			}
			logger.Error("waiting for receive sockets failed", "error", err.Error())
			runtime.sleep(100 * time.Millisecond)
			continue
		}
		for _, fileDescriptor := range readyFileDescriptors {
			select {
			case <-ctx.Done():
				return nil
			default:
			}
			var receiver portReceiver
			found := false
			for _, candidate := range receivers {
				if candidate.fd == fileDescriptor {
					receiver = candidate
					found = true
					break
				}
			}
			if !found {
				continue
			}
			packet, err := runtime.readPacket(fileDescriptor)
			if err != nil {
				if isReceiveTimeout(err) || errors.Is(err, errInvalidPacket) {
					continue
				}
				logger.Error("receive failed", "error", err.Error(), "port", receiver.port)
				runtime.sleep(100 * time.Millisecond)
				break
			}
			if !applied || !currentReady {
				continue
			}
			refreshed := false
			if _, found := managedInterface(current, packet.interfaceID); !found {
				// A new ifindex on an incoming configured VLAN is the symptom that
				// used to be discarded forever. Refresh immediately, then handle this
				// datagram against the new interface snapshot.
				refreshed = refresh()
			}
			if applied && currentReady {
				receiverConfig := cfg
				receiverConfig.port = receiver.port
				forward(logger, receiverConfig, packet, current, senders, tracker, runtime.now(), runtime.sendPacket)
			}
			if refreshed {
				break
			}
		}
	}
}

func main() {
	os.Exit(runMain(os.Args[1:], os.Environ(), runtime.GOOS, os.Stdout))
}

func runMain(args, environment []string, goos string, output io.Writer) int {
	logger := newLogger(output, false)
	if goos != "linux" {
		logger.Error("this relay requires Linux", "platform", goos)
		return 1
	}

	var cfg config
	var err error
	if len(args) > 0 {
		cfg, err = parseConfig(args)
	} else {
		cfg, err = parseEnvironment(environmentFromProcess(environment))
	}
	if err != nil {
		logger.Error("configuration error", "error", err.Error())
		return 2
	}
	logger = newLogger(output, cfg.debug)
	if err := run(cfg, logger); err != nil {
		logger.Error("relay stopped", "error", err.Error())
		return 1
	}
	return 0
}
