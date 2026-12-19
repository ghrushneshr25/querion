//go:build unix

package server

import (
	"fmt"
	"os"
	"syscall"
)

type startLock struct {
	f *os.File
}

func acquireStartLock(path string) (*startLock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("another querion daemon is running: %w", err)
	}
	return &startLock{f: f}, nil
}

func (l *startLock) release() {
	if l == nil || l.f == nil {
		return
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
}
