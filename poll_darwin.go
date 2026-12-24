// Copyright 2026 Christopher Chow. See LICENSE and README.md.

package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

func pollFileDescriptors(descriptors []pollDescriptor, timeoutMilliseconds int) (int, error) {
	var descriptorPointer unsafe.Pointer
	if len(descriptors) != 0 {
		descriptorPointer = unsafe.Pointer(&descriptors[0])
	}
	ready, _, errno := syscall.Syscall(syscall.SYS_POLL, uintptr(descriptorPointer), uintptr(len(descriptors)), uintptr(timeoutMilliseconds))
	runtime.KeepAlive(descriptors)
	if errno != 0 {
		return 0, errno
	}
	return int(ready), nil
}
