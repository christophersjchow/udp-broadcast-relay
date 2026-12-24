// Copyright 2026 Christopher Chow. See LICENSE and README.md.

package main

import "syscall"

func selectReadable(maxFileDescriptor int, readSet *syscall.FdSet, timeout *syscall.Timeval) error {
	_, err := syscall.Select(maxFileDescriptor, readSet, nil, nil, timeout)
	return err
}
