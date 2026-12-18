//go:build !darwin && !linux

package nativestore

import "os"

func takeLease(string) (*os.File, error) { return nil, ErrUnsafe }

func takeRunLease(string) (*os.File, error) { return nil, ErrUnsafe }
