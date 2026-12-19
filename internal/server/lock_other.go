//go:build !unix

package server

import (
	"fmt"
	"os"
)

type startLock struct {
	f *os.File
}

func acquireStartLock(path string) (*startLock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, fmt.Errorf("another querion daemon is running: %w", err)
	}
	return &startLock{f: f}, nil
}

func (l *startLock) release() {
	if l == nil || l.f == nil {
		return
	}
	_ = l.f.Close()
	_ = os.Remove(l.f.Name())
}
