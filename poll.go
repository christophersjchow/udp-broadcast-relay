// Copyright 2026 Christopher Chow. See LICENSE and README.md.

package main

import (
	"fmt"
	"time"
)

const pollReadableEvent = 0x0001

type pollDescriptor struct {
	fileDescriptor int32
	events         int16
	revents        int16
}

func waitForReadable(fileDescriptors []int, timeout time.Duration) ([]int, error) {
	if len(fileDescriptors) == 0 {
		return nil, nil
	}

	descriptors := make([]pollDescriptor, len(fileDescriptors))
	for index, fileDescriptor := range fileDescriptors {
		if fileDescriptor < 0 || int64(fileDescriptor) > int64(^uint32(0)>>1) {
			return nil, fmt.Errorf("file descriptor %d is outside the supported range", fileDescriptor)
		}
		descriptors[index] = pollDescriptor{fileDescriptor: int32(fileDescriptor), events: pollReadableEvent}
	}

	readyCount, err := pollFileDescriptors(descriptors, pollTimeoutMilliseconds(timeout))
	if err != nil {
		return nil, err
	}

	ready := make([]int, 0, readyCount)
	for _, descriptor := range descriptors {
		if descriptor.revents != 0 {
			ready = append(ready, int(descriptor.fileDescriptor))
		}
	}
	return ready, nil
}

func pollTimeoutMilliseconds(timeout time.Duration) int {
	if timeout <= 0 {
		return 0
	}

	milliseconds := timeout / time.Millisecond
	if timeout%time.Millisecond != 0 {
		milliseconds++
	}
	const maximumPollTimeout = int64(1<<31 - 1)
	if int64(milliseconds) > maximumPollTimeout {
		return int(maximumPollTimeout)
	}
	return int(milliseconds)
}
