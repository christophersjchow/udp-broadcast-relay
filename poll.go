// Copyright 2026 Christopher Chow. See LICENSE and README.md.

package main

import (
	"fmt"
	"reflect"
	"syscall"
	"time"
)

func waitForReadable(fileDescriptors []int, timeout time.Duration) ([]int, error) {
	if len(fileDescriptors) == 0 {
		return nil, nil
	}

	var readSet syscall.FdSet
	maxFileDescriptor := -1
	for _, fileDescriptor := range fileDescriptors {
		if err := addFileDescriptor(&readSet, fileDescriptor); err != nil {
			return nil, err
		}
		if fileDescriptor > maxFileDescriptor {
			maxFileDescriptor = fileDescriptor
		}
	}

	selectTimeout := syscall.NsecToTimeval(timeout.Nanoseconds())
	if err := syscall.Select(maxFileDescriptor+1, &readSet, nil, nil, &selectTimeout); err != nil {
		return nil, err
	}

	ready := make([]int, 0, len(fileDescriptors))
	for _, fileDescriptor := range fileDescriptors {
		if fileDescriptorIsSet(&readSet, fileDescriptor) {
			ready = append(ready, fileDescriptor)
		}
	}
	return ready, nil
}

func fileDescriptorBit(set *syscall.FdSet, fileDescriptor int) (reflect.Value, uint64, error) {
	if fileDescriptor < 0 {
		return reflect.Value{}, 0, fmt.Errorf("file descriptor must not be negative")
	}

	words := reflect.ValueOf(set).Elem().FieldByName("Bits")
	if !words.IsValid() || words.Kind() != reflect.Array {
		return reflect.Value{}, 0, fmt.Errorf("unsupported file descriptor set")
	}
	wordType := words.Type().Elem()
	wordWidth := wordType.Bits()
	wordIndex := fileDescriptor / wordWidth
	if wordIndex >= words.Len() {
		return reflect.Value{}, 0, fmt.Errorf("file descriptor %d exceeds select capacity", fileDescriptor)
	}

	return words.Index(wordIndex), uint64(1) << uint(fileDescriptor%wordWidth), nil
}

func addFileDescriptor(set *syscall.FdSet, fileDescriptor int) error {
	word, mask, err := fileDescriptorBit(set, fileDescriptor)
	if err != nil {
		return err
	}

	switch word.Kind() {
	case reflect.Int32, reflect.Int64:
		word.SetInt(word.Int() | int64(mask))
	case reflect.Uint32, reflect.Uint64:
		word.SetUint(word.Uint() | mask)
	default:
		return fmt.Errorf("unsupported file descriptor set word type %s", word.Type())
	}
	return nil
}

func fileDescriptorIsSet(set *syscall.FdSet, fileDescriptor int) bool {
	word, mask, err := fileDescriptorBit(set, fileDescriptor)
	if err != nil {
		return false
	}

	switch word.Kind() {
	case reflect.Int32, reflect.Int64:
		return uint64(word.Int())&mask != 0
	case reflect.Uint32, reflect.Uint64:
		return word.Uint()&mask != 0
	default:
		return false
	}
}
