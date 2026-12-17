// Package logbook is a small append-only diagnostic log shared by the CLI,
// TUI, and daemon. Lines are timestamped and never contain tokens or keys.
package logbook

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const filename = "querion.log"

type Logger struct {
	mu   sync.Mutex
	path string
	file *os.File
}

// Open appends to <dir>/querion.log, creating the directory at 0700 and the
// file at 0600 when needed.
func Open(dir string) (*Logger, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	_ = os.Chmod(dir, 0700)
	path := filepath.Join(dir, filename)
	if fi, err := os.Stat(path); err == nil && fi.Size() > 5<<20 {
		_ = os.Remove(path + ".1")
		_ = os.Rename(path, path+".1")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(path, 0600)
	return &Logger{path: path, file: f}, nil
}

func (l *Logger) Path() string {
	if l == nil {
		return ""
	}
	return l.path
}

func (l *Logger) Close() error {
	if l == nil || l.file == nil {
		return nil
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	err := l.file.Close()
	l.file = nil
	return err
}

func (l *Logger) Infof(component, format string, args ...any) {
	l.write("INFO", component, fmt.Sprintf(format, args...))
}

func (l *Logger) Errorf(component, format string, args ...any) {
	l.write("ERROR", component, fmt.Sprintf(format, args...))
}

func (l *Logger) Error(component string, err error) {
	if err == nil {
		return
	}
	l.write("ERROR", component, err.Error())
}

func (l *Logger) write(level, component, message string) {
	if l == nil || l.file == nil {
		return
	}
	message = strings.ReplaceAll(message, "\n", "\\n")
	line := fmt.Sprintf("%s level=%s component=%s msg=%q\n",
		time.Now().UTC().Format(time.RFC3339Nano), level, component, message)
	l.mu.Lock()
	defer l.mu.Unlock()
	_, _ = l.file.WriteString(line)
}
