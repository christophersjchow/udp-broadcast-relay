// Copyright 2026 Christopher Chow. See LICENSE and README.md.

package main

import (
	"reflect"
	"syscall"
	"testing"
	"time"
)

func TestWaitForReadableReturnsOnlyReadyDescriptors(t *testing.T) {
	var idlePipe, readyPipe [2]int
	if err := syscall.Pipe(idlePipe[:]); err != nil {
		t.Fatalf("create idle pipe: %v", err)
	}
	t.Cleanup(func() { closeTestFileDescriptor(t, idlePipe[0]) })
	t.Cleanup(func() { closeTestFileDescriptor(t, idlePipe[1]) })
	if err := syscall.Pipe(readyPipe[:]); err != nil {
		t.Fatalf("create ready pipe: %v", err)
	}
	t.Cleanup(func() { closeTestFileDescriptor(t, readyPipe[0]) })
	t.Cleanup(func() { closeTestFileDescriptor(t, readyPipe[1]) })
	if _, err := syscall.Write(readyPipe[1], []byte("packet")); err != nil {
		t.Fatalf("write ready pipe: %v", err)
	}

	got, err := waitForReadable([]int{idlePipe[0], readyPipe[0]}, time.Second)
	if err != nil {
		t.Fatalf("waitForReadable() error = %v", err)
	}
	if want := []int{readyPipe[0]}; !reflect.DeepEqual(got, want) {
		t.Errorf("waitForReadable() = %v, want %v", got, want)
	}
}

func closeTestFileDescriptor(t *testing.T, fileDescriptor int) {
	t.Helper()
	if err := syscall.Close(fileDescriptor); err != nil {
		t.Errorf("close file descriptor %d: %v", fileDescriptor, err)
	}
}

func TestWaitForReadableAcceptsNoDescriptors(t *testing.T) {
	got, err := waitForReadable(nil, time.Second)
	if err != nil {
		t.Fatalf("waitForReadable() error = %v", err)
	}
	if len(got) != 0 {
		t.Errorf("waitForReadable() = %v, want no ready descriptors", got)
	}
}

func TestWaitForReadableSupportsHighFileDescriptors(t *testing.T) {
	const selectCapacity = 1024
	var fillerDescriptors []int
	t.Cleanup(func() {
		for _, fileDescriptor := range fillerDescriptors {
			_ = syscall.Close(fileDescriptor)
		}
	})
	for {
		fileDescriptor, err := syscall.Open("/dev/null", syscall.O_RDONLY, 0)
		if err != nil {
			t.Skipf("could not allocate a descriptor above select capacity: %v", err)
		}
		fillerDescriptors = append(fillerDescriptors, fileDescriptor)
		if fileDescriptor > selectCapacity {
			break
		}
	}

	var pipe [2]int
	if err := syscall.Pipe(pipe[:]); err != nil {
		t.Fatalf("create high-descriptor pipe: %v", err)
	}
	t.Cleanup(func() { _ = syscall.Close(pipe[0]) })
	t.Cleanup(func() { _ = syscall.Close(pipe[1]) })
	if pipe[0] <= selectCapacity {
		t.Fatalf("pipe read descriptor = %d, want > %d", pipe[0], selectCapacity)
	}
	if _, err := syscall.Write(pipe[1], []byte("ready")); err != nil {
		t.Fatalf("write pipe: %v", err)
	}

	got, err := waitForReadable([]int{pipe[0]}, time.Second)
	if err != nil {
		t.Fatalf("waitForReadable() error = %v", err)
	}
	if !reflect.DeepEqual(got, []int{pipe[0]}) {
		t.Errorf("waitForReadable() = %v, want [%d]", got, pipe[0])
	}
}
