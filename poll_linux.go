// Copyright 2026 Christopher Chow. See LICENSE and README.md.

package main

import (
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

func pollFileDescriptors(descriptors []pollDescriptor, timeoutMilliseconds int) (int, error) {
	var descriptorPointer unsafe.Pointer
	if len(descriptors) != 0 {
		descriptorPointer = unsafe.Pointer(&descriptors[0])
	}
	timeout := syscall.NsecToTimespec(int64(timeoutMilliseconds) * int64(time.Millisecond))
	ready, _, errno := syscall.Syscall6(syscall.SYS_PPOLL, uintptr(descriptorPointer), uintptr(len(descriptors)), uintptr(unsafe.Pointer(&timeout)), 0, 0, 0)
	runtime.KeepAlive(descriptors)
	runtime.KeepAlive(&timeout)
	if errno != 0 {
		return 0, errno
	}
	return int(ready), nil
}
