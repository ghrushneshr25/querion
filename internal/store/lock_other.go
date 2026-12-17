//go:build !unix

package store

import (
	"fmt"
	"os"
	"time"
)

type fileLock struct {
	path string
	f    *os.File
}

func newFileLock(path string) (*fileLock, error) {
	return &fileLock{path: path}, nil
}

func (l *fileLock) Lock() error {
	deadline := time.Now().Add(10 * time.Second)
	for {
		f, err := os.OpenFile(l.path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
		if err == nil {
			l.f = f
			return nil
		}
		if !os.IsExist(err) {
			return err
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("lock store: timed out waiting for %s", l.path)
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func (l *fileLock) Unlock() error {
	if l.f == nil {
		return nil
	}
	err := l.f.Close()
	_ = os.Remove(l.path)
	return err
}
